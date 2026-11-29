package status

import (
	"log"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
	"github.com/singularityos-lab/sinty-auto/internal/phone"
)

const (
	Name  = "dev.sinty.Auto1"
	Path  = "/dev/sinty/Auto1"
	Iface = "dev.sinty.Auto1"
)

type Service struct {
	mu    sync.Mutex
	conn  *dbus.Conn
	props *prop.Properties
}

type Controller interface {
	ConfirmPairing(code string) bool
	RejectPairing()
	Paired() [][]string
	Forget(fingerprint string) error
	ImportCertificate(certPEM, keyPEM string) error
	RemoveCertificate() error
	SetTrustMode(mode string) error
}

type control struct{ c Controller }

func failed(err error) *dbus.Error {
	if err == nil {
		return nil
	}
	return dbus.NewError(Iface+".Error", []any{err.Error()})
}

func (c control) ConfirmPairing(code string) (bool, *dbus.Error) {
	return c.c.ConfirmPairing(code), nil
}
func (c control) RejectPairing() *dbus.Error            { c.c.RejectPairing(); return nil }
func (c control) Paired() ([][]string, *dbus.Error)     { return c.c.Paired(), nil }
func (c control) Forget(fingerprint string) *dbus.Error { return failed(c.c.Forget(fingerprint)) }
func (c control) ImportCertificate(cert, key string) *dbus.Error {
	return failed(c.c.ImportCertificate(cert, key))
}
func (c control) RemoveCertificate() *dbus.Error       { return failed(c.c.RemoveCertificate()) }
func (c control) SetTrustMode(mode string) *dbus.Error { return failed(c.c.SetTrustMode(mode)) }

func (s *Service) Control(c Controller) {
	if s == nil {
		return
	}
	obj := control{c}
	s.conn.Export(obj, Path, Iface)
	node := &introspect.Node{Name: Path, Interfaces: []introspect.Interface{
		introspect.IntrospectData, prop.IntrospectData,
		{Name: Iface, Properties: s.props.Introspection(Iface), Methods: introspect.Methods(obj), Signals: []introspect.Signal{{Name: "PairedChanged"}}},
	}}
	s.conn.Export(introspect.NewIntrospectable(node), Path, "org.freedesktop.DBus.Introspectable")
}

func (s *Service) Pairing(code, name string) {
	s.set("PairingName", name)
	s.set("PairingCode", code)
}

func (s *Service) Identity(source, name, ends string) {
	s.set("Identity", source)
	s.set("IdentityName", name)
	s.set("IdentityEnds", ends)
}

func (s *Service) TrustMode(mode string) { s.set("TrustMode", mode) }

func (s *Service) Refused(reason string) { s.set("LastRefusal", reason) }

func (s *Service) PairedChanged() {
	if s != nil {
		s.conn.Emit(Path, Iface+".PairedChanged")
	}
}

func Export() (*Service, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	s := &Service{conn: conn}
	ro := func(v any) *prop.Prop { return &prop.Prop{Value: v, Writable: false, Emit: prop.EmitTrue} }
	s.props, err = prop.Export(conn, Path, prop.Map{Iface: {
		"Connected":    ro(false),
		"HeadUnit":     ro(""),
		"Width":        ro(int32(0)),
		"Height":       ro(int32(0)),
		"NightMode":    ro(false),
		"Driving":      ro(false),
		"Speed":        ro(float64(0)),
		"Latitude":     ro(float64(0)),
		"Longitude":    ro(float64(0)),
		"Accuracy":     ro(float64(0)),
		"Microphone":   ro(false),
		"VoiceSession": ro(false),
		"MediaAudio":   ro(false),
		"PairingCode":  ro(""),
		"PairingName":  ro(""),
		"Identity":     ro(""),
		"IdentityName": ro(""),
		"IdentityEnds": ro(""),
		"TrustMode":    ro(""),
		"LastRefusal":  ro(""),
	}})
	if err != nil {
		return nil, err
	}
	node := &introspect.Node{Name: Path, Interfaces: []introspect.Interface{
		introspect.IntrospectData, prop.IntrospectData,
		{Name: Iface, Properties: s.props.Introspection(Iface)},
	}}
	conn.Export(introspect.NewIntrospectable(node), Path, "org.freedesktop.DBus.Introspectable")
	reply, err := conn.RequestName(Name, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		log.Printf("status: %s is taken, state is not published", Name)
	}
	return s, nil
}

func (s *Service) set(name string, v any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.props.SetMust(Iface, name, v)
}

func (s *Service) Connected(hu phone.HeadUnit, mode phone.VideoMode) {
	label := hu.Name
	if label == "" {
		label = hu.Make + " " + hu.Model
	}
	s.set("HeadUnit", label)
	s.set("Width", int32(mode.Width))
	s.set("Height", int32(mode.Height))
	s.set("Connected", true)
}

func (s *Service) Disconnected() {
	s.set("Connected", false)
	s.set("HeadUnit", "")
	s.set("Driving", false)
	s.set("Speed", float64(0))
	s.set("Microphone", false)
	s.set("VoiceSession", false)
}

func (s *Service) Microphone(open bool)    { s.set("Microphone", open) }
func (s *Service) VoiceSession(on bool)    { s.set("VoiceSession", on) }
func (s *Service) MediaAudio(granted bool) { s.set("MediaAudio", granted) }

func (s *Service) NightMode(night bool) { s.set("NightMode", night) }

func (s *Service) DrivingStatus(status int) { s.set("Driving", status != 0) }

func (s *Service) Location(lat, lon float64, accuracy float64) {
	s.set("Latitude", lat)
	s.set("Longitude", lon)
	s.set("Accuracy", accuracy)
}

func (s *Service) Speed(metersPerSecond float64) { s.set("Speed", metersPerSecond) }
