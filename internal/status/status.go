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
	props *prop.Properties
}

func Export() (*Service, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	s := &Service{}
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
