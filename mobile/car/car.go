package car

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/headunit"
	"github.com/singularityos-lab/sinty-auto/internal/identity"
	"github.com/singularityos-lab/sinty-auto/internal/trust"
	"github.com/singularityos-lab/sinty-auto/internal/usbhost"
	"github.com/singularityos-lab/sinty-auto/internal/wireless"
)

const (
	StateWaiting   = "waiting"
	StatePairing   = "pairing"
	StateConnected = "connected"
	StateRefused   = "refused"
	StateEnded     = "ended"

	TouchDown        = aap.TouchDown
	TouchUp          = aap.TouchUp
	TouchMove        = aap.TouchMove
	TouchPointerDown = aap.TouchPointerDown
	TouchPointerUp   = aap.TouchPointerUp

	StreamMedia    = aap.StreamMedia
	StreamGuidance = aap.StreamGuidance
	StreamSystem   = aap.StreamSystem

	KeyBack      = aap.KeycodeBack
	KeyHome      = aap.KeycodeHome
	KeyEnter     = aap.KeycodeDpadCenter
	KeyVoice     = aap.KeycodeSearch
	KeyCall      = aap.KeycodeCall
	KeyEndCall   = aap.KeycodeEndCall
	KeyPlayPause = aap.KeycodeMediaPlayPause
	KeyNext      = aap.KeycodeMediaNext
	KeyPrevious  = aap.KeycodeMediaPrev

	TrustOfficial = trust.Official
	TrustOpen     = trust.Open
)

const quiet = 45 * time.Second

type Host interface {
	Log(line string)
	State(state string, detail string)
	Video(data []byte)
	Audio(stream int, pcm []byte)
	Microphone(open bool)
	ConfirmPairing(code string, name string) bool
}

type Stream interface {
	Read(max int) ([]byte, error)
	Write(data []byte) error
	Close()
}

type Options struct {
	Width     int
	Height    int
	Density   int
	StateDir  string
	TrustMode string
	RootsPEM  string
	Make      string
	Model     string
}

type Receiver struct {
	host   Host
	opt    Options
	paired *trust.Store
	roots  *x509.CertPool

	mu       sync.Mutex
	refused  map[string]time.Time
	unit     *headunit.Unit
	listener net.Listener
	mode     string
	night    bool
}

func NewReceiver(host Host, opt *Options) (*Receiver, error) {
	if host == nil || opt == nil || opt.StateDir == "" {
		return nil, errors.New("a host and a state directory are required")
	}
	r := &Receiver{host: host, opt: *opt, refused: map[string]time.Time{}, mode: trust.Open, paired: trust.OpenStore(filepath.Join(opt.StateDir, "phones.json"))}
	if opt.TrustMode == trust.Official {
		r.mode = trust.Official
	}
	if opt.RootsPEM != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(opt.RootsPEM)) {
			return nil, errors.New("the Sinty root certificates cannot be read")
		}
		r.roots = pool
	}
	if _, err := identity.Resolve(opt.StateDir, filepath.Join(opt.StateDir, "device"), r.name()); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Receiver) name() string {
	if r.opt.Model != "" {
		return r.opt.Model
	}
	return "Sinty Car"
}

func (r *Receiver) logf(format string, a ...any) { r.host.Log(fmt.Sprintf(format, a...)) }

type sink struct{ r *Receiver }

func (s sink) Video(data []byte)            { s.r.host.Video(data) }
func (s sink) Audio(stream int, pcm []byte) { s.r.host.Audio(stream, pcm) }
func (s sink) Microphone(open bool)         { s.r.host.Microphone(open) }
func (s sink) Cluster(line string)          {}
func (s sink) TurnImage(png []byte)         {}

func (r *Receiver) session(rw io.ReadWriter) error {
	id, err := identity.Resolve(r.opt.StateDir, filepath.Join(r.opt.StateDir, "device"), r.name())
	if err != nil {
		return err
	}
	r.mu.Lock()
	mode, night := r.mode, r.night
	r.mu.Unlock()
	policy := trust.Policy{Mode: mode, Roots: r.roots, Paired: r.paired, Local: id.Certificate.Certificate[0], Confirm: func(code, name string) bool {
		r.mu.Lock()
		last, recent := r.refused[code]
		r.mu.Unlock()
		if recent && time.Since(last) < quiet {
			r.logf("pairing with %q, code %s: refused a moment ago, not asking again yet", name, code)
			return false
		}
		r.host.State(StatePairing, code+" "+name)
		ok := r.host.ConfirmPairing(code, name)
		r.logf("pairing with %q, code %s: confirmed=%v", name, code, ok)
		if !ok {
			r.mu.Lock()
			r.refused[code] = time.Now()
			r.mu.Unlock()
		}
		return ok
	}}
	maker := r.opt.Make
	if maker == "" {
		maker = "Sinty"
	}
	u := headunit.New(rw, headunit.Config{
		Width: r.opt.Width, Height: r.opt.Height, Density: r.opt.Density, Certificate: id.Certificate,
		Maker: headunit.Maker{Make: maker, Model: r.name(), Year: strconv.Itoa(time.Now().Year()), Serial: trust.Fingerprint(id.Certificate.Certificate[0])[:16], Display: r.name()},
		Sink:  sink{r}, Authorize: policy.Authorize, Logf: r.logf,
	}, nil)
	r.mu.Lock()
	if r.unit != nil {
		r.mu.Unlock()
		return errors.New("a phone is already connected")
	}
	r.unit = u
	r.mu.Unlock()
	go func() {
		<-u.Ready()
		r.host.State(StateConnected, "")
		if night {
			u.Sensor(aap.SensorNightMode, "on")
		}
	}()
	err = u.Run()
	r.mu.Lock()
	r.unit = nil
	r.mu.Unlock()
	var refusal trust.Refusal
	switch {
	case errors.As(err, &refusal):
		r.host.State(StateRefused, refusal.Error())
	case err != nil:
		r.host.State(StateEnded, err.Error())
	default:
		r.host.State(StateEnded, "")
	}
	return err
}

type streamRW struct{ s Stream }

func (s streamRW) Read(p []byte) (int, error) {
	b, err := s.s.Read(len(p))
	if err != nil {
		return 0, err
	}
	return copy(p, b), nil
}

func (s streamRW) Write(p []byte) (int, error) {
	if err := s.s.Write(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (r *Receiver) ServeUSB(fd int, descriptors []byte) (bool, error) {
	own, err := syscall.Dup(fd)
	if err != nil {
		return false, err
	}
	d := usbhost.Attach(uintptr(own), descriptors)
	if !d.IsAccessory() {
		defer d.Close()
		id := usbhost.Strings{Manufacturer: "Android", Model: "Android Auto", Description: "Sinty Car", Version: "2.0.1", URI: "https://sinty.dev", Serial: "SINTY-CAR"}
		return d.Switch(id, r.logf)
	}
	l, err := d.Link(r.logf)
	if err != nil {
		d.Close()
		return false, err
	}
	defer l.Close()
	return false, r.session(l)
}

func (r *Receiver) Listen(port int) error {
	if port == 0 {
		port = wireless.DefaultPort
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.listener != nil {
		r.mu.Unlock()
		ln.Close()
		return nil
	}
	r.listener = ln
	r.mu.Unlock()
	r.host.State(StateWaiting, ln.Addr().String())
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wireless.Tune(c)
			r.logf("phone reached us over the network from %s", c.RemoteAddr())
			go func() {
				defer c.Close()
				if err := r.session(c); err != nil {
					r.logf("session ended: %v", err)
				}
			}()
		}
	}()
	return nil
}

func (r *Receiver) Offer(link Stream, ssid, psk, bssid, ip string, port int) {
	closed := wireless.Offer(streamRW{link}, wireless.Access{SSID: ssid, PSK: psk, BSSID: bssid, IP: ip, Port: port}, r.logf)
	<-closed
	link.Close()
}

func (r *Receiver) current() *headunit.Unit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unit
}

func (r *Receiver) Touch(action, index, count, x0, y0, x1, y1 int) {
	u := r.current()
	if u == nil {
		return
	}
	pts := [][2]int{{x0, y0}}
	if count > 1 {
		pts = append(pts, [2]int{x1, y1})
	}
	u.Touch(action, index, pts)
}

func (r *Receiver) Key(code int, down bool) {
	if u := r.current(); u != nil {
		u.Key(code, down)
	}
}

func (r *Receiver) Rotary(delta int) {
	if u := r.current(); u != nil {
		u.Rotate(delta)
	}
}

func (r *Receiver) Night(on bool) {
	r.mu.Lock()
	r.night = on
	u := r.unit
	r.mu.Unlock()
	if u != nil {
		arg := "off"
		if on {
			arg = "on"
		}
		u.Sensor(aap.SensorNightMode, arg)
	}
}

func (r *Receiver) Voice(pcm []byte) {
	if u := r.current(); u != nil {
		u.Microphone(pcm)
	}
}

func (r *Receiver) Disconnect() {
	if u := r.current(); u != nil {
		u.Leave()
	}
}

func (r *Receiver) Stop() {
	r.Disconnect()
	r.mu.Lock()
	if r.listener != nil {
		r.listener.Close()
		r.listener = nil
	}
	r.mu.Unlock()
}

func (r *Receiver) SetTrustMode(mode string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if mode == trust.Official {
		r.mode = trust.Official
	} else {
		r.mode = trust.Open
	}
}

func (r *Receiver) HasSintyRoots() bool { return r.roots != nil }

func (r *Receiver) Paired() string {
	raw, _ := json.Marshal(r.paired.List())
	return string(raw)
}

func (r *Receiver) Forget(fingerprint string) error { return r.paired.Remove(fingerprint) }

func (r *Receiver) InstallDeviceCertificate(certPEM, keyPEM string) error {
	return identity.ImportAs(filepath.Join(r.opt.StateDir, "device"), "device", []byte(certPEM), []byte(keyPEM))
}

func ServiceUUID() string { return wireless.ServiceUUID }
