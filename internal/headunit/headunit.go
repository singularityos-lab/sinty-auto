package headunit

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/pb"
)

const (
	chSensors     = 1
	chVideo       = 2
	chMedia       = 3
	chGuidance    = 4
	chSystem      = 5
	chInput       = 6
	chMic         = 7
	chNav         = 8
	chMediaStatus = 9
	chPhone       = 10
)

type Config struct {
	Width       int
	Height      int
	Out         string
	Certificate tls.Certificate
	Commands    io.Reader
	Logf        func(string, ...any)
}

type Unit struct {
	leaving  atomic.Bool
	farewell chan struct{}
	cfg      Config
	link     *aap.Link
	mu       sync.Mutex
	video    *os.File
	audio    map[uint8]*os.File
	cluster  *os.File
	frames   int
	start    time.Time
	opened   map[uint8]bool
	ready    chan struct{}
	once     sync.Once
	micOn    bool
}

func resolutionCode(w, h int) int64 {
	switch {
	case w >= 1920:
		return aap.Res1920x1080
	case w >= 1280:
		return aap.Res1280x720
	}
	return aap.Res800x480
}

func Run(rw io.ReadWriter, cfg Config, trace func(string, aap.Message)) error {
	if err := os.MkdirAll(cfg.Out, 0o755); err != nil {
		return err
	}
	u := &Unit{cfg: cfg, link: aap.NewLink(rw), audio: map[uint8]*os.File{}, opened: map[uint8]bool{}, ready: make(chan struct{}), start: time.Now()}
	u.link.Trace = trace
	defer u.close()
	return u.run()
}

func (u *Unit) logf(format string, args ...any) {
	if u.cfg.Logf != nil {
		u.cfg.Logf(format, args...)
	}
}

func (u *Unit) close() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.video != nil {
		u.video.Close()
	}
	for _, f := range u.audio {
		f.Close()
	}
	if u.cluster != nil {
		u.cluster.Close()
	}
}

func (u *Unit) send(ch uint8, id uint16, w *pb.Writer) error {
	var body []byte
	if w != nil {
		body = w.Bytes()
	}
	return u.link.Send(aap.Message{Channel: ch, ID: id, Body: body, Encrypted: true, Control: ch != 0 && (id == aap.MsgChannelOpen || id == aap.MsgChannelOpenReply)})
}

func (u *Unit) run() error {
	req := binary.BigEndian.AppendUint16(nil, 1)
	req = binary.BigEndian.AppendUint16(req, 7)
	if err := u.link.Send(aap.Message{ID: aap.MsgVersionRequest, Body: req}); err != nil {
		return err
	}
	m, err := u.link.Receive()
	if err != nil {
		return err
	}
	if m.ID != aap.MsgVersionResponse || len(m.Body) < 6 || binary.BigEndian.Uint16(m.Body[4:]) != 0 {
		return fmt.Errorf("the phone refused protocol 1.7: %v", m)
	}
	tcfg := &tls.Config{
		Certificates:       []tls.Certificate{u.cfg.Certificate},
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS12,
		MaxVersion:         tls.VersionTLS12,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("the phone sent no certificate")
			}
			c, err := x509.ParseCertificate(raw[0])
			if err != nil {
				return err
			}
			for _, o := range c.Subject.Organization {
				if o == "CarService" {
					return nil
				}
			}
			return fmt.Errorf("invalid peer certificate name %v", c.Subject.Organization)
		},
	}
	if err := u.link.Handshake(tcfg, true); err != nil {
		return fmt.Errorf("TLS handshake: %w", err)
	}
	if err := u.link.Send(aap.Message{ID: aap.MsgAuthComplete, Body: new(pb.Writer).Int(1, 0).Bytes()}); err != nil {
		return err
	}
	u.logf("phone authenticated")
	errs := make(chan error, 2)
	u.farewell = make(chan struct{})
	go func() { errs <- u.commands() }()
	go func() {
		for {
			m, err := u.link.Receive()
			if err != nil {
				if u.leaving.Load() {
					err = nil
				}
				errs <- err
				return
			}
			if m.Channel == 0 && m.ID == aap.MsgByeResponse && u.leaving.Load() {
				close(u.farewell)
				errs <- nil
				return
			}
			if err := u.dispatch(m); err != nil {
				errs <- err
				return
			}
		}
	}()
	return <-errs
}

func (u *Unit) discovery() *pb.Writer {
	w := new(pb.Writer)
	svc := func(id int, field int, inner *pb.Writer) {
		w.Message(1, new(pb.Writer).Int(1, int64(id)).Message(field, inner))
	}
	sensors := new(pb.Writer)
	for _, t := range []int{aap.SensorDrivingStatus, aap.SensorNightMode, aap.SensorLocation, aap.SensorSpeed} {
		sensors.Message(1, new(pb.Writer).Int(1, int64(t)))
	}
	svc(chSensors, 2, sensors)
	video := new(pb.Writer).Int(1, aap.CodecH264BP).
		Message(4, new(pb.Writer).Int(1, resolutionCode(u.cfg.Width, u.cfg.Height)).Int(2, aap.Rate30).Int(3, 0).Int(4, 0).Int(5, 160))
	svc(chVideo, 3, video)
	audio := func(stream, rate, channels int) *pb.Writer {
		return new(pb.Writer).Int(1, aap.CodecPCM).Int(2, int64(stream)).
			Message(3, new(pb.Writer).Int(1, int64(rate)).Int(2, 16).Int(3, int64(channels)))
	}
	svc(chMedia, 3, audio(aap.StreamMedia, 48000, 2))
	svc(chGuidance, 3, audio(aap.StreamGuidance, 16000, 1))
	svc(chSystem, 3, audio(aap.StreamSystem, 16000, 1))
	input := new(pb.Writer)
	for _, k := range []int{aap.KeycodeRotary, aap.KeycodeDpadCenter, aap.KeycodeBack, aap.KeycodeHome, aap.KeycodeSearch, aap.KeycodeCall, aap.KeycodeEndCall, aap.KeycodeMediaPlayPause, aap.KeycodeMediaNext, aap.KeycodeMediaPrev} {
		input.Int(1, int64(k))
	}
	input.Message(2, new(pb.Writer).Int(1, int64(u.cfg.Width)).Int(2, int64(u.cfg.Height)))
	svc(chInput, 4, input)
	svc(chMic, 5, new(pb.Writer).Int(1, aap.CodecPCM).Message(2, new(pb.Writer).Int(1, 16000).Int(2, 16).Int(3, 1)))
	svc(chNav, 8, new(pb.Writer).Int(1, 500).Int(2, 1))
	svc(chMediaStatus, 9, new(pb.Writer))
	svc(chPhone, 10, new(pb.Writer))
	w.String(2, "Sinty").String(3, "Test Head Unit").String(4, "2026").String(5, "sinty-hu").Int(6, 0).
		String(7, "Sinty").String(8, "Test Head Unit").String(9, "1").String(10, "1.0").String(14, "Sinty Test Head Unit")
	return w
}

func (u *Unit) dispatch(m aap.Message) error {
	body, _ := pb.Decode(m.Body)
	if m.Channel == 0 {
		switch m.ID {
		case aap.MsgDiscoveryRequest:
			u.logf("phone %q asks for our services", body.String(4))
			return u.send(0, aap.MsgDiscoveryResponse, u.discovery())
		case aap.MsgPingRequest:
			return u.send(0, aap.MsgPingResponse, new(pb.Writer).Int(1, body.Int(1)))
		case aap.MsgAudioFocusReply:
			u.logf("audio focus state %d", body.Int(1))
		case aap.MsgNavFocusResponse:
			u.logf("navigation focus %d", body.Int(1))
		case aap.MsgByeRequest:
			u.send(0, aap.MsgByeResponse, nil)
			return io.EOF
		default:
			u.logf("control %v", m)
		}
		return nil
	}
	if m.Control && m.ID == aap.MsgChannelOpen {
		u.mu.Lock()
		u.opened[m.Channel] = true
		all := len(u.opened) == 10
		u.mu.Unlock()
		u.logf("channel %d open", m.Channel)
		if all {
			u.once.Do(func() { close(u.ready) })
		}
		return u.send(m.Channel, aap.MsgChannelOpenReply, new(pb.Writer).Int(1, 0))
	}
	switch m.Channel {
	case chVideo, chMedia, chGuidance, chSystem:
		return u.mediaSink(m, body)
	case chInput:
		if m.ID == aap.KeyBindRequest {
			u.logf("phone listens to %d keys", len(body.All(1)))
			return u.send(chInput, aap.KeyBindResponse, new(pb.Writer).Int(1, 0))
		}
	case chSensors:
		if m.ID == aap.SensorRequest {
			if err := u.send(chSensors, aap.SensorResponse, new(pb.Writer).Int(1, 0)); err != nil {
				return err
			}
			return u.sendSensor(int(body.Int(1)), "")
		}
	case chMic:
		switch m.ID {
		case aap.MicRequest:
			open := body.Bool(1)
			u.logf("phone %s the microphone", map[bool]string{true: "opens", false: "closes"}[open])
			if err := u.send(chMic, aap.MicResponse, new(pb.Writer).Int(1, 0).Int(2, 0)); err != nil {
				return err
			}
			u.mu.Lock()
			start := open && !u.micOn
			u.micOn = open
			u.mu.Unlock()
			if start {
				go u.speak()
			}
		case aap.MediaAck:
		}
	case chNav:
		return u.clusterLine(m, body)
	case chMediaStatus:
		switch m.ID {
		case aap.MediaStatusState:
			u.clusterf("media state=%d source=%q position=%ds", body.Int(1), body.String(2), body.Int(3))
		case aap.MediaStatusMetadata:
			art := ""
			if f, ok := body.Get(4); ok {
				art = fmt.Sprintf(" art=%dB", len(f.Data))
			}
			u.clusterf("media %q by %q on %q duration=%ds%s", body.String(1), body.String(2), body.String(3), body.Int(6), art)
		}
	case chPhone:
		if m.ID == aap.PhoneStatus {
			for _, c := range body.Subs(1) {
				u.clusterf("call state=%d number=%q name=%q duration=%ds", c.Int(1), c.String(3), c.String(4), c.Int(2))
			}
			if len(body.Subs(1)) == 0 {
				u.clusterf("call idle")
			}
		}
	}
	return nil
}

func (u *Unit) mediaSink(m aap.Message, body pb.Message) error {
	switch m.ID {
	case aap.MediaSetup:
		u.logf("channel %d setup codec %d", m.Channel, body.Int(1))
		return u.send(m.Channel, aap.MediaConfig, new(pb.Writer).Int(1, aap.SetupReady).Int(2, 4).Int(3, 0))
	case aap.MediaStart:
		u.logf("channel %d started", m.Channel)
		if m.Channel == chVideo {
			return u.send(chVideo, aap.VideoFocusNotify, new(pb.Writer).Int(1, aap.VideoProjected).Bool(2, false))
		}
	case aap.MediaStop:
		u.logf("channel %d stopped", m.Channel)
	case aap.MediaCodecConfig:
		return u.write(m.Channel, m.Body)
	case aap.MediaData:
		if len(m.Body) < 8 {
			return nil
		}
		if err := u.write(m.Channel, m.Body[8:]); err != nil {
			return err
		}
		if m.Channel == chVideo {
			u.mu.Lock()
			u.frames++
			n := u.frames
			u.mu.Unlock()
			if n == 1 || n%30 == 0 {
				u.logf("video frames received: %d", n)
			}
		}
		return u.send(m.Channel, aap.MediaAck, new(pb.Writer).Int(1, 0).Int(2, 1))
	case aap.VideoFocusNotify:
		u.logf("phone video focus %d", body.Int(1))
	}
	return nil
}

func (u *Unit) write(ch uint8, data []byte) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	var err error
	if ch == chVideo {
		if u.video == nil {
			if u.video, err = os.Create(filepath.Join(u.cfg.Out, "projection.h264")); err != nil {
				return err
			}
		}
		_, err = u.video.Write(data)
		return err
	}
	f := u.audio[ch]
	if f == nil {
		name := map[uint8]string{chMedia: "media-48k-stereo.pcm", chGuidance: "guidance-16k.pcm", chSystem: "system-16k.pcm"}[ch]
		if f, err = os.Create(filepath.Join(u.cfg.Out, name)); err != nil {
			return err
		}
		u.audio[ch] = f
	}
	_, err = f.Write(data)
	return err
}

func (u *Unit) clusterf(format string, args ...any) {
	line := fmt.Sprintf("%8.3f ", time.Since(u.start).Seconds()) + fmt.Sprintf(format, args...)
	u.logf("cluster: %s", line)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.cluster == nil {
		u.cluster, _ = os.Create(filepath.Join(u.cfg.Out, "cluster.log"))
	}
	if u.cluster != nil {
		fmt.Fprintln(u.cluster, line)
	}
}

func (u *Unit) clusterLine(m aap.Message, body pb.Message) error {
	switch m.ID {
	case aap.NavStatus:
		u.clusterf("navigation %s", map[int64]string{1: "active", 2: "inactive"}[body.Int(1)])
	case aap.NavTurn:
		img := ""
		if f, ok := body.Get(4); ok {
			img = fmt.Sprintf(" image=%dB", len(f.Data))
			os.WriteFile(filepath.Join(u.cfg.Out, "cluster-turn.png"), f.Data, 0o644)
		}
		u.clusterf("turn event=%d side=%d road=%q angle=%d%s", body.Int(3), body.Int(2), body.String(1), body.Int(6), img)
	case aap.NavDistance:
		u.clusterf("distance %dm in %ds", body.Int(1), body.Int(2))
	}
	return nil
}

func (u *Unit) sendSensor(kind int, arg string) error {
	w := new(pb.Writer)
	switch kind {
	case aap.SensorNightMode:
		w.Message(10, new(pb.Writer).Bool(1, arg == "on"))
	case aap.SensorDrivingStatus:
		st := int64(0)
		if arg == "moving" {
			st = 31
		}
		w.Message(13, new(pb.Writer).Int(1, st))
	case aap.SensorLocation:
		w.Message(1, new(pb.Writer).Int(1, time.Now().Unix()).Int(2, int64(int32(454642110))).Int(3, int64(int32(91906010))).Int(4, 5000))
	case aap.SensorSpeed:
		v := int64(0)
		if arg != "" {
			n, _ := strconv.Atoi(arg)
			v = int64(n) * 1000
		}
		w.Message(3, new(pb.Writer).Int(1, v))
	default:
		return nil
	}
	return u.send(chSensors, aap.SensorBatch, w)
}

func (u *Unit) touch(action, index int, pts [][2]int) error {
	t := new(pb.Writer)
	for i, p := range pts {
		t.Message(1, new(pb.Writer).Int(1, int64(p[0])).Int(2, int64(p[1])).Int(3, int64(i)))
	}
	t.Int(2, int64(index)).Int(3, int64(action))
	r := new(pb.Writer).Uint(1, uint64(time.Now().UnixNano()/1000)).Message(3, t)
	return u.send(chInput, aap.InputReport, r)
}

func (u *Unit) key(code int, down bool) error {
	k := new(pb.Writer).Message(1, new(pb.Writer).Int(1, int64(code)).Bool(2, down).Int(3, 0).Bool(4, false))
	return u.send(chInput, aap.InputReport, new(pb.Writer).Uint(1, uint64(time.Now().UnixNano()/1000)).Message(4, k))
}

func (u *Unit) rotate(delta int) error {
	r := new(pb.Writer).Message(1, new(pb.Writer).Int(1, aap.KeycodeRotary).Int(2, int64(int32(delta))))
	return u.send(chInput, aap.InputReport, new(pb.Writer).Uint(1, uint64(time.Now().UnixNano()/1000)).Message(6, r))
}

func (u *Unit) speak() {
	tone := make([]byte, 16000/50*2)
	for i := 0; i < len(tone)/2; i++ {
		v := int16(0)
		if (i/20)%2 == 0 {
			v = 6000
		} else {
			v = -6000
		}
		binary.LittleEndian.PutUint16(tone[2*i:], uint16(v))
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for range tick.C {
		u.mu.Lock()
		on := u.micOn
		u.mu.Unlock()
		if !on {
			return
		}
		body := binary.BigEndian.AppendUint64(nil, uint64(time.Now().UnixNano()/1000))
		if err := u.link.Send(aap.Message{Channel: chMic, ID: aap.MediaData, Body: append(body, tone...), Encrypted: true}); err != nil {
			return
		}
	}
}

func (u *Unit) commands() error {
	if u.cfg.Commands == nil {
		select {}
	}
	<-u.ready
	sc := bufio.NewScanner(u.cfg.Commands)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		n := func(i int) int {
			if i < len(f) {
				v, _ := strconv.Atoi(f[i])
				return v
			}
			return 0
		}
		u.logf("command: %s", strings.Join(f, " "))
		var err error
		switch f[0] {
		case "wait":
			time.Sleep(time.Duration(n(1)) * time.Millisecond)
		case "tap":
			if err = u.touch(aap.TouchDown, 0, [][2]int{{n(1), n(2)}}); err == nil {
				time.Sleep(60 * time.Millisecond)
				err = u.touch(aap.TouchUp, 0, [][2]int{{n(1), n(2)}})
			}
		case "drag":
			x0, y0, x1, y1 := n(1), n(2), n(3), n(4)
			err = u.touch(aap.TouchDown, 0, [][2]int{{x0, y0}})
			for i := 1; i <= 10 && err == nil; i++ {
				time.Sleep(16 * time.Millisecond)
				err = u.touch(aap.TouchMove, 0, [][2]int{{x0 + (x1-x0)*i/10, y0 + (y1-y0)*i/10}})
			}
			if err == nil {
				err = u.touch(aap.TouchUp, 0, [][2]int{{x1, y1}})
			}
		case "rotate":
			err = u.rotate(n(1))
		case "key":
			if err = u.key(n(1), true); err == nil {
				err = u.key(n(1), false)
			}
		case "night":
			err = u.sendSensor(aap.SensorNightMode, f[1])
		case "drive":
			err = u.sendSensor(aap.SensorDrivingStatus, f[1])
		case "speed":
			err = u.sendSensor(aap.SensorSpeed, f[1])
		case "voice":
			err = u.key(aap.KeycodeSearch, true)
			if err == nil {
				err = u.key(aap.KeycodeSearch, false)
			}
		case "bye":
			u.leaving.Store(true)
			u.send(0, aap.MsgByeRequest, new(pb.Writer).Int(1, 1))
			select {
			case <-u.farewell:
			case <-time.After(2 * time.Second):
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
	select {}
}
