package phone

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/pb"
	"github.com/singularityos-lab/sinty-auto/internal/trust"
)

type AuthError struct{ Status int64 }

func (e AuthError) Error() string {
	return "the head unit refused the phone: " + trust.Reason(e.Status)
}

type UntrustedError struct{ Cause error }

func (e UntrustedError) Error() string { return "the head unit is not trusted: " + e.Cause.Error() }

func (e UntrustedError) Unwrap() error { return e.Cause }

type Config struct {
	Name        string
	Certificate tls.Certificate
	Authorize   func(chain [][]byte) error
	Video       VideoSource
	Audio       AudioSource
	Input       InputSink
	Mic         MicSink
	Sensors     SensorSink
	Feeds       Feeds
	Events      Events
	Logf        func(format string, args ...any)
}

type kind int

const (
	kindUnknown kind = iota
	kindSensors
	kindVideo
	kindAudio
	kindInput
	kindMic
	kindBluetooth
	kindNav
	kindMediaStatus
	kindPhoneStatus
)

type service struct {
	id       uint8
	kind     kind
	open     bool
	stream   int
	audio    AudioFormat
	modes    []VideoMode
	sensors  []int
	keycodes []int
	touchW   int
	touchH   int
	session  int32
	unacked  int
	window   int
	acked    *sync.Cond
	stop     chan struct{}
	stopOnce sync.Once
}

type Session struct {
	cfg      Config
	link     *aap.Link
	mu       sync.Mutex
	services map[uint8]*service
	hu       HeadUnit
	mode     VideoMode
	done     chan struct{}
	peerSum  [32]byte
	wg       sync.WaitGroup
}

func (s *Session) logf(format string, args ...any) {
	if s.cfg.Logf != nil {
		s.cfg.Logf(format, args...)
	} else {
		log.Printf(format, args...)
	}
}

func Run(rw io.ReadWriter, cfg Config, trace func(string, aap.Message)) error {
	s := &Session{cfg: cfg, link: aap.NewLink(rw), services: map[uint8]*service{}, done: make(chan struct{})}
	s.link.Trace = trace
	err := s.run()
	close(s.done)
	s.mu.Lock()
	for _, svc := range s.services {
		s.wake(svc)
	}
	s.mu.Unlock()
	s.wg.Wait()
	if cfg.Video != nil {
		cfg.Video.Stop()
	}
	if cfg.Events != nil {
		cfg.Events.Disconnected(err)
	}
	return err
}

func (s *Session) PeerFingerprint() [32]byte { return s.peerSum }

func (s *Session) send(ch uint8, id uint16, body []byte) error {
	return s.link.Send(aap.Message{Channel: ch, ID: id, Body: body, Encrypted: true})
}

func (s *Session) sendControl(ch uint8, id uint16, body []byte) error {
	return s.link.Send(aap.Message{Channel: ch, ID: id, Body: body, Encrypted: true, Control: ch != aap.ControlChannel})
}

func (s *Session) run() error {
	m, err := s.link.Receive()
	if err != nil {
		return err
	}
	if m.ID != aap.MsgVersionRequest || len(m.Body) < 4 {
		return fmt.Errorf("expected a version request, got %v", m)
	}
	major, minor := binary.BigEndian.Uint16(m.Body), binary.BigEndian.Uint16(m.Body[2:])
	status := uint16(0)
	if major != 1 {
		status = 0xffff
	}
	reply := binary.BigEndian.AppendUint16(nil, 1)
	reply = binary.BigEndian.AppendUint16(reply, minor)
	reply = binary.BigEndian.AppendUint16(reply, status)
	if err := s.link.Send(aap.Message{ID: aap.MsgVersionResponse, Body: reply}); err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("unsupported protocol %d.%d", major, minor)
	}
	s.logf("head unit protocol %d.%d", major, minor)
	tcfg := &tls.Config{
		Certificates: []tls.Certificate{s.cfg.Certificate},
		ClientAuth:   tls.RequestClientCert,
		MinVersion:   tls.VersionTLS12,
		MaxVersion:   tls.VersionTLS12,
	}
	if err := s.link.Handshake(tcfg, false); err != nil {
		return fmt.Errorf("TLS handshake: %w", err)
	}
	if certs := s.link.PeerCertificates(); len(certs) > 0 {
		s.peerSum = sha256.Sum256(certs[0])
	}
	if s.cfg.Authorize != nil {
		if err := s.cfg.Authorize(s.link.PeerCertificates()); err != nil {
			return UntrustedError{err}
		}
	}
	m, err = s.link.Receive()
	if err != nil {
		return err
	}
	if m.ID != aap.MsgAuthComplete {
		return fmt.Errorf("expected the authentication result, got %v", m)
	}
	auth, _ := pb.Decode(m.Body)
	if st := auth.Int(1); st != 0 {
		return AuthError{Status: st}
	}
	s.logf("head unit accepted the phone")
	req := new(pb.Writer).String(4, s.cfg.Name).String(5, s.cfg.Name)
	if err := s.send(aap.ControlChannel, aap.MsgDiscoveryRequest, req.Bytes()); err != nil {
		return err
	}
	for {
		m, err := s.link.Receive()
		if err != nil {
			return err
		}
		if err := s.dispatch(m); err != nil {
			if errors.Is(err, errBye) {
				return nil
			}
			return err
		}
	}
}

var errBye = errors.New("head unit ended the session")

func (s *Session) dispatch(m aap.Message) error {
	if m.Channel == aap.ControlChannel {
		return s.control(m)
	}
	s.mu.Lock()
	svc := s.services[m.Channel]
	s.mu.Unlock()
	if svc == nil {
		s.logf("message on unknown channel %v", m)
		return nil
	}
	if m.Control && m.ID == aap.MsgChannelOpenReply {
		r, _ := pb.Decode(m.Body)
		if r.Int(1) != 0 {
			s.logf("channel %d refused with %d", svc.id, r.Int(1))
			return nil
		}
		svc.open = true
		return s.opened(svc)
	}
	switch svc.kind {
	case kindVideo, kindAudio:
		return s.media(svc, m)
	case kindInput:
		return s.input(svc, m)
	case kindMic:
		return s.mic(svc, m)
	case kindSensors:
		return s.sensor(svc, m)
	case kindNav, kindMediaStatus, kindPhoneStatus:
		s.logf("status channel %d: %v", svc.id, m)
	}
	return nil
}

func (s *Session) control(m aap.Message) error {
	body, _ := pb.Decode(m.Body)
	switch m.ID {
	case aap.MsgDiscoveryResponse:
		return s.discovered(body)
	case aap.MsgPingRequest:
		return s.send(aap.ControlChannel, aap.MsgPingResponse, new(pb.Writer).Int(1, body.Int(1)).Bytes())
	case aap.MsgPingResponse:
		return nil
	case aap.MsgAudioFocusRequest:
		state := aap.FocusStateGain
		switch body.Int(1) {
		case aap.FocusGainTransient:
			state = aap.FocusStateGainTransient
		case aap.FocusGainTransientMayDuck:
			state = aap.FocusStateGainTransient
		case aap.FocusRelease:
			state = aap.FocusStateLoss
		}
		if s.cfg.Events != nil {
			s.cfg.Events.AudioFocus(int(body.Int(1)), state != aap.FocusStateLoss)
		}
		return s.send(aap.ControlChannel, aap.MsgAudioFocusReply, new(pb.Writer).Int(1, int64(state)).Bool(2, false).Bytes())
	case aap.MsgNavFocusRequest:
		return s.send(aap.ControlChannel, aap.MsgNavFocusResponse, new(pb.Writer).Int(1, aap.VideoProjected).Bytes())
	case aap.MsgVoiceSession:
		if s.cfg.Events != nil {
			s.cfg.Events.VoiceSession(body.Int(1) == 1)
		}
		return nil
	case aap.MsgByeRequest:
		s.send(aap.ControlChannel, aap.MsgByeResponse, nil)
		return errBye
	case aap.MsgByeResponse:
		return errBye
	}
	s.logf("unhandled control message %v", m)
	return nil
}

func (s *Session) discovered(r pb.Message) error {
	s.hu = HeadUnit{
		Make:     r.String(2),
		Model:    r.String(3),
		Year:     r.String(4),
		Name:     r.String(14),
		Software: r.String(10),
	}
	s.logf("head unit %s %s (%s)", s.hu.Make, s.hu.Model, s.hu.Name)
	var order []*service
	for _, d := range r.Subs(1) {
		svc := &service{id: uint8(d.Int(1)), stop: make(chan struct{})}
		svc.acked = sync.NewCond(&s.mu)
		switch {
		case d.Has(2):
			svc.kind = kindSensors
			for _, sen := range d.Sub(2).Subs(1) {
				svc.sensors = append(svc.sensors, int(sen.Int(1)))
			}
		case d.Has(3):
			sink := d.Sub(3)
			if sink.Int(2) != 0 || len(sink.Subs(3)) > 0 {
				svc.kind = kindAudio
				svc.stream = int(sink.Int(2))
				if a := sink.Subs(3); len(a) > 0 {
					svc.audio = AudioFormat{Rate: int(a[0].Int(1)), Bits: int(a[0].Int(2)), Channels: int(a[0].Int(3))}
				}
			} else {
				svc.kind = kindVideo
				for i, v := range sink.Subs(4) {
					w, h := resolution(int(v.Int(1)))
					fps := 30
					if v.Int(2) == aap.Rate60 {
						fps = 60
					}
					svc.modes = append(svc.modes, VideoMode{Width: w, Height: h, FPS: fps, Density: int(v.Int(5)), Index: i})
				}
			}
		case d.Has(4):
			in := d.Sub(4)
			svc.kind = kindInput
			for _, k := range in.All(1) {
				svc.keycodes = append(svc.keycodes, int(k.Int()))
			}
			if ts := in.Subs(2); len(ts) > 0 {
				svc.touchW, svc.touchH = int(ts[0].Int(1)), int(ts[0].Int(2))
			}
		case d.Has(5):
			svc.kind = kindMic
			if a := d.Sub(5).Sub(2); a != nil {
				svc.audio = AudioFormat{Rate: int(a.Int(1)), Bits: int(a.Int(2)), Channels: int(a.Int(3))}
			}
		case d.Has(6):
			svc.kind = kindBluetooth
		case d.Has(8):
			svc.kind = kindNav
		case d.Has(9):
			svc.kind = kindMediaStatus
		case d.Has(10):
			svc.kind = kindPhoneStatus
		}
		if svc.kind == kindUnknown {
			continue
		}
		s.mu.Lock()
		s.services[svc.id] = svc
		s.mu.Unlock()
		order = append(order, svc)
	}
	for _, svc := range order {
		req := new(pb.Writer).Int(1, 0).Int(2, int64(svc.id))
		if err := s.sendControl(svc.id, aap.MsgChannelOpen, req.Bytes()); err != nil {
			return err
		}
	}
	return nil
}

func resolution(code int) (int, int) {
	switch code {
	case aap.Res1280x720:
		return 1280, 720
	case aap.Res1920x1080:
		return 1920, 1080
	case 4:
		return 2560, 1440
	case 5:
		return 3840, 2160
	case 6:
		return 720, 1280
	case 7:
		return 1080, 1920
	}
	return 800, 480
}

func (s *Session) opened(svc *service) error {
	switch svc.kind {
	case kindVideo:
		return s.send(svc.id, aap.MediaSetup, new(pb.Writer).Int(1, aap.CodecH264BP).Bytes())
	case kindAudio:
		return s.send(svc.id, aap.MediaSetup, new(pb.Writer).Int(1, aap.CodecPCM).Bytes())
	case kindInput:
		w := new(pb.Writer)
		for _, k := range svc.keycodes {
			w.Int(1, int64(k))
		}
		return s.send(svc.id, aap.KeyBindRequest, w.Bytes())
	case kindSensors:
		for _, t := range svc.sensors {
			if err := s.send(svc.id, aap.SensorRequest, new(pb.Writer).Int(1, int64(t)).Int(2, 0).Bytes()); err != nil {
				return err
			}
		}
	case kindNav:
		s.wg.Add(1)
		go s.feedNav(svc)
	case kindMediaStatus:
		s.wg.Add(1)
		go s.feedMedia(svc)
	case kindPhoneStatus:
		s.wg.Add(1)
		go s.feedCalls(svc)
	case kindMic:
		s.logf("microphone channel %d ready, %d Hz", svc.id, svc.audio.Rate)
		if s.cfg.Mic != nil {
			s.cfg.Mic.MicrophoneReady(svc.audio, s.OpenMicrophone)
		}
	}
	return nil
}

func (s *Session) media(svc *service, m aap.Message) error {
	body, _ := pb.Decode(m.Body)
	switch m.ID {
	case aap.MediaConfig:
		if body.Int(1) != aap.SetupReady {
			s.logf("channel %d not ready: %d", svc.id, body.Int(1))
			return nil
		}
		svc.window = int(body.Int(2))
		if svc.window <= 0 {
			svc.window = 1
		}
		index := 0
		if idx := body.All(3); len(idx) > 0 {
			index = int(idx[0].Int())
		}
		if svc.kind == kindVideo {
			return s.startVideo(svc, index)
		}
		return s.startAudio(svc)
	case aap.MediaAck:
		s.mu.Lock()
		n := int(body.Int(2))
		if n <= 0 {
			n = 1
		}
		svc.unacked -= n
		if svc.unacked < 0 {
			svc.unacked = 0
		}
		svc.acked.Broadcast()
		s.mu.Unlock()
	case aap.VideoFocusReq:
		mode := aap.VideoProjected
		if body.Int(2) == aap.VideoNative {
			mode = aap.VideoNative
		}
		if mode == aap.VideoProjected && s.cfg.Video != nil {
			s.cfg.Video.KeyFrame()
		}
		return s.send(svc.id, aap.VideoFocusNotify, new(pb.Writer).Int(1, int64(mode)).Bool(2, false).Bytes())
	case aap.VideoFocusNotify:
		if body.Int(1) == aap.VideoProjected && s.cfg.Video != nil {
			s.cfg.Video.KeyFrame()
		}
	default:
		s.logf("media channel %d: %v", svc.id, m)
	}
	return nil
}

func (s *Session) startVideo(svc *service, index int) error {
	if s.cfg.Video == nil || len(svc.modes) == 0 {
		return nil
	}
	if index >= len(svc.modes) {
		index = 0
	}
	mode := svc.modes[index]
	s.mode = mode
	if err := s.send(svc.id, aap.MediaStart, new(pb.Writer).Int(1, 0).Int(2, int64(index)).Bytes()); err != nil {
		return err
	}
	packets, err := s.cfg.Video.Start(mode)
	if err != nil {
		return err
	}
	if err := s.send(svc.id, aap.VideoFocusNotify, new(pb.Writer).Int(1, aap.VideoProjected).Bool(2, true).Bytes()); err != nil {
		return err
	}
	if s.cfg.Events != nil {
		s.cfg.Events.Connected(s.hu, mode)
	}
	s.wg.Add(1)
	go s.stream(svc, packets)
	return nil
}

func (s *Session) startAudio(svc *service) error {
	if s.cfg.Audio == nil {
		return nil
	}
	packets, err := s.cfg.Audio.Start(svc.stream, svc.audio)
	if err != nil {
		return err
	}
	if err := s.send(svc.id, aap.MediaStart, new(pb.Writer).Int(1, 0).Int(2, 0).Bytes()); err != nil {
		return err
	}
	s.wg.Add(1)
	go s.stream(svc, packets)
	return nil
}

func (s *Session) wake(svc *service) {
	svc.stopOnce.Do(func() { close(svc.stop) })
	svc.acked.Broadcast()
}

func (s *Session) stream(svc *service, packets <-chan Packet) {
	defer s.wg.Done()
	for {
		select {
		case <-s.done:
			return
		case <-svc.stop:
			return
		case p, ok := <-packets:
			if !ok {
				return
			}
			if p.Config {
				if err := s.send(svc.id, aap.MediaCodecConfig, p.Data); err != nil {
					return
				}
				continue
			}
			s.mu.Lock()
			for svc.unacked >= svc.window {
				select {
				case <-s.done:
					s.mu.Unlock()
					return
				default:
				}
				svc.acked.Wait()
			}
			svc.unacked++
			s.mu.Unlock()
			body := binary.BigEndian.AppendUint64(nil, uint64(p.Time/time.Microsecond))
			body = append(body, p.Data...)
			if err := s.send(svc.id, aap.MediaData, body); err != nil {
				return
			}
		}
	}
}

func (s *Session) input(svc *service, m aap.Message) error {
	body, _ := pb.Decode(m.Body)
	switch m.ID {
	case aap.KeyBindResponse:
		if body.Int(1) != 0 {
			s.logf("head unit refused key bindings: %d", body.Int(1))
		}
	case aap.InputReport:
		if s.cfg.Input == nil {
			return nil
		}
		if t := body.Sub(3); t != nil {
			var ptrs []Pointer
			for _, p := range t.Subs(1) {
				ptrs = append(ptrs, Pointer{X: int(p.Int(1)), Y: int(p.Int(2)), ID: int(p.Int(3))})
			}
			if action := int(t.Int(3)); action != aap.TouchMove && len(ptrs) > 0 {
				s.logf("touch action %d at %d,%d", action, ptrs[0].X, ptrs[0].Y)
			}
			s.cfg.Input.Touch(int(t.Int(3)), int(t.Int(2)), ptrs)
		}
		if k := body.Sub(4); k != nil {
			for _, key := range k.Subs(1) {
				if key.Bool(2) {
					s.logf("key %d pressed", key.Int(1))
				}
				s.cfg.Input.Key(int(key.Int(1)), key.Bool(2), key.Bool(4))
			}
		}
		if r := body.Sub(6); r != nil {
			for _, rel := range r.Subs(1) {
				if rel.Int(1) == aap.KeycodeRotary {
					s.logf("knob turned by %d", int32(rel.Int(2)))
					s.cfg.Input.Rotary(int(int32(rel.Int(2))))
				}
			}
		}
	}
	return nil
}

func (s *Session) mic(svc *service, m aap.Message) error {
	switch m.ID {
	case aap.MicResponse:
		body, _ := pb.Decode(m.Body)
		s.logf("microphone response %d", body.Int(1))
	case aap.MediaData:
		if len(m.Body) < 8 {
			return nil
		}
		if s.cfg.Mic != nil {
			s.cfg.Mic.Microphone(svc.audio, m.Body[8:])
		}
		return s.send(svc.id, aap.MediaAck, new(pb.Writer).Int(1, int64(svc.session)).Int(2, 1).Bytes())
	}
	return nil
}

func (s *Session) OpenMicrophone(open bool) error {
	s.mu.Lock()
	var svc *service
	for _, c := range s.services {
		if c.kind == kindMic && c.open {
			svc = c
		}
	}
	s.mu.Unlock()
	if svc == nil {
		return errors.New("the head unit has no microphone")
	}
	s.logf("microphone %s", map[bool]string{true: "opened", false: "closed"}[open])
	return s.send(svc.id, aap.MicRequest, new(pb.Writer).Bool(1, open).Bool(2, false).Bool(3, true).Int(4, 1).Bytes())
}

func (s *Session) sensor(svc *service, m aap.Message) error {
	body, _ := pb.Decode(m.Body)
	switch m.ID {
	case aap.SensorResponse:
		if body.Int(1) != 0 {
			s.logf("sensor request refused: %d", body.Int(1))
		}
	case aap.SensorBatch:
		if s.cfg.Sensors == nil {
			return nil
		}
		for _, l := range body.Subs(1) {
			s.cfg.Sensors.Location(float64(int32(l.Int(2)))/1e7, float64(int32(l.Int(3)))/1e7, float64(l.Int(4))/1e3)
		}
		for _, sp := range body.Subs(3) {
			s.cfg.Sensors.Speed(float64(int32(sp.Int(1))) / 1e3)
		}
		for _, n := range body.Subs(10) {
			s.cfg.Sensors.NightMode(n.Bool(1))
		}
		for _, d := range body.Subs(13) {
			s.cfg.Sensors.DrivingStatus(int(d.Int(1)))
		}
	}
	return nil
}

func (s *Session) feedNav(svc *service) {
	defer s.wg.Done()
	if s.cfg.Feeds.Nav == nil {
		return
	}
	for {
		select {
		case <-s.done:
			return
		case u, ok := <-s.cfg.Feeds.Nav:
			if !ok {
				return
			}
			if u.Active != nil {
				st := 2
				if *u.Active {
					st = 1
				}
				s.send(svc.id, aap.NavStatus, new(pb.Writer).Int(1, int64(st)).Bytes())
			}
			if t := u.Turn; t != nil {
				w := new(pb.Writer).String(1, t.Road).Int(2, int64(t.Side)).Int(3, int64(t.Event))
				if len(t.Image) > 0 {
					w.Raw(4, t.Image)
				}
				w.Int(5, int64(t.TurnNumber)).Int(6, int64(t.TurnAngle))
				s.send(svc.id, aap.NavTurn, w.Bytes())
			}
			if d := u.Distance; d != nil {
				s.send(svc.id, aap.NavDistance, new(pb.Writer).Int(1, int64(d.Meters)).Int(2, int64(d.Seconds)).Int(3, int64(d.Display)).Int(4, int64(d.Unit)).Bytes())
			}
		}
	}
}

func (s *Session) feedMedia(svc *service) {
	defer s.wg.Done()
	if s.cfg.Feeds.Media == nil {
		return
	}
	for {
		select {
		case <-s.done:
			return
		case u, ok := <-s.cfg.Feeds.Media:
			if !ok {
				return
			}
			s.send(svc.id, aap.MediaStatusState, new(pb.Writer).Int(1, int64(u.State)).String(2, u.Source).Int(3, int64(u.Position)).Bytes())
			w := new(pb.Writer).String(1, u.Song).String(2, u.Artist).String(3, u.Album)
			if len(u.Art) > 0 {
				w.Raw(4, u.Art)
			}
			w.Int(6, int64(u.Duration))
			s.send(svc.id, aap.MediaStatusMetadata, w.Bytes())
		}
	}
}

func (s *Session) feedCalls(svc *service) {
	defer s.wg.Done()
	if s.cfg.Feeds.Calls == nil {
		return
	}
	for {
		select {
		case <-s.done:
			return
		case u, ok := <-s.cfg.Feeds.Calls:
			if !ok {
				return
			}
			w := new(pb.Writer)
			for _, c := range u.Calls {
				w.Message(1, new(pb.Writer).Int(1, int64(c.State)).Int(2, int64(c.Duration)).String(3, c.Number).String(4, c.Name))
			}
			w.Int(2, int64(u.Signal))
			s.send(svc.id, aap.PhoneStatus, w.Bytes())
		}
	}
}
