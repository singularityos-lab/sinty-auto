package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/singularityos-lab/sinty-auto/internal/pb"
	"github.com/singularityos-lab/sinty-auto/internal/wireless"
)

type agent struct{}

func (agent) Release() *dbus.Error                                       { return nil }
func (agent) RequestPinCode(dbus.ObjectPath) (string, *dbus.Error)       { return "0000", nil }
func (agent) DisplayPinCode(dbus.ObjectPath, string) *dbus.Error         { return nil }
func (agent) RequestPasskey(dbus.ObjectPath) (uint32, *dbus.Error)       { return 0, nil }
func (agent) DisplayPasskey(dbus.ObjectPath, uint32, uint16) *dbus.Error { return nil }
func (agent) RequestConfirmation(dbus.ObjectPath, uint32) *dbus.Error    { return nil }
func (agent) RequestAuthorization(dbus.ObjectPath) *dbus.Error           { return nil }
func (agent) AuthorizeService(dbus.ObjectPath, string) *dbus.Error       { return nil }
func (agent) Cancel() *dbus.Error                                        { return nil }

type serverProfile struct{ links chan *os.File }

func (p serverProfile) NewConnection(dev dbus.ObjectPath, fd dbus.UnixFD, props map[string]dbus.Variant) *dbus.Error {
	log.Printf("phone %s opened the wireless channel", dev)
	p.links <- os.NewFile(uintptr(fd), string(dev))
	return nil
}
func (serverProfile) RequestDisconnection(dbus.ObjectPath) *dbus.Error { return nil }
func (serverProfile) Release() *dbus.Error                             { return nil }

type wirelessConfig struct {
	adapter, phoneAdapter, ip, ssid, psk, iface string
	port                                        int
}

func adapterAddress(bus *dbus.Conn, name string) (string, error) {
	v, err := bus.Object("org.bluez", dbus.ObjectPath("/org/bluez/"+name)).GetProperty("org.bluez.Adapter1.Address")
	if err != nil {
		return "", err
	}
	s, _ := v.Value().(string)
	return s, nil
}

func ready(bus *dbus.Conn, name string) {
	o := bus.Object("org.bluez", dbus.ObjectPath("/org/bluez/"+name))
	for _, p := range []string{"Powered", "Pairable", "Discoverable"} {
		if err := o.SetProperty("org.bluez.Adapter1."+p, dbus.MakeVariant(true)); err != nil {
			log.Printf("%s %s: %v", name, p, err)
		}
	}
}

type wirelessUnit struct {
	cfg   wirelessConfig
	bus   *dbus.Conn
	links chan *os.File
	ln    net.Listener
}

func dialWireless(c wirelessConfig) (*wirelessUnit, error) {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	bus.Export(agent{}, "/hu/agent", "org.bluez.Agent1")
	am := bus.Object("org.bluez", "/org/bluez")
	if err := am.Call("org.bluez.AgentManager1.RegisterAgent", 0, dbus.ObjectPath("/hu/agent"), "NoInputNoOutput").Err; err != nil {
		return nil, fmt.Errorf("agent: %w", err)
	}
	am.Call("org.bluez.AgentManager1.RequestDefaultAgent", 0, dbus.ObjectPath("/hu/agent"))
	sp := serverProfile{links: make(chan *os.File, 1)}
	bus.Export(sp, "/hu/profile", "org.bluez.Profile1")
	opts := map[string]dbus.Variant{
		"Name":    dbus.MakeVariant("Android Auto Wireless"),
		"Role":    dbus.MakeVariant("server"),
		"Channel": dbus.MakeVariant(uint16(8)),
	}
	if err := am.Call("org.bluez.ProfileManager1.RegisterProfile", 0, dbus.ObjectPath("/hu/profile"), wireless.ServiceUUID, opts).Err; err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	ready(bus, c.adapter)
	ready(bus, c.phoneAdapter)
	ln, err := net.Listen("tcp", net.JoinHostPort(c.ip, strconv.Itoa(c.port)))
	if err != nil {
		return nil, err
	}
	phone, err := adapterAddress(bus, c.phoneAdapter)
	if err != nil {
		return nil, err
	}
	ad := bus.Object("org.bluez", dbus.ObjectPath("/org/bluez/"+c.adapter))
	ad.Call("org.bluez.Adapter1.SetDiscoveryFilter", 0, map[string]dbus.Variant{"Transport": dbus.MakeVariant("bredr")})
	if err := ad.Call("org.bluez.Adapter1.StartDiscovery", 0).Err; err != nil {
		return nil, fmt.Errorf("discovery: %w", err)
	}
	dev := dbus.ObjectPath(fmt.Sprintf("/org/bluez/%s/dev_%s", c.adapter, replaceColons(phone)))
	for i := 0; i < 100; i++ {
		if _, err := bus.Object("org.bluez", dev).GetProperty("org.bluez.Device1.Address"); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	ad.Call("org.bluez.Adapter1.StopDiscovery", 0)
	log.Printf("pairing with phone %s", phone)
	if err := bus.Object("org.bluez", dev).Call("org.bluez.Device1.Pair", 0).Err; err != nil {
		log.Printf("pair: %v", err)
	}
	bus.Object("org.bluez", dev).SetProperty("org.bluez.Device1.Trusted", dbus.MakeVariant(true))
	return &wirelessUnit{cfg: c, bus: bus, links: sp.links, ln: ln}, nil
}

func (w *wirelessUnit) next() (net.Conn, error) {
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := w.attempt(time.Until(deadline))
		if err == nil {
			return conn, nil
		}
		log.Printf("attempt failed: %v", err)
	}
	return nil, fmt.Errorf("phone never reached us")
}

type accepted struct {
	conn net.Conn
	err  error
}

func (w *wirelessUnit) attempt(wait time.Duration) (net.Conn, error) {
	c := w.cfg
	var link *os.File
	select {
	case link = <-w.links:
	case <-time.After(wait):
		return nil, fmt.Errorf("phone never opened the wireless channel")
	}
	bssid := ""
	if ifc, err := net.InterfaceByName(c.iface); err == nil {
		bssid = ifc.HardwareAddr.String()
	}
	wireless.Write(link, wireless.MsgStartRequest, new(pb.Writer).String(1, c.ip).Int(2, int64(c.port)).Bytes())
	log.Printf("sent start request %s:%d", c.ip, c.port)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			m, err := wireless.Read(link)
			if err != nil {
				return
			}
			body, _ := pb.Decode(m.Body)
			switch m.ID {
			case wireless.MsgInfoRequest:
				log.Printf("phone asks for the network")
				wireless.Write(link, wireless.MsgInfoResponse, new(pb.Writer).String(1, c.ssid).String(2, c.psk).String(3, bssid).Int(4, wireless.SecurityWPA2Personal).Int(5, 1).Bytes())
			case wireless.MsgStartResponse:
				log.Printf("phone joined as %s port %d status %d", body.String(1), body.Int(2), body.Int(3))
			case wireless.MsgConnectStatus:
				log.Printf("phone connect status %d", int32(body.Int(1)))
			default:
				log.Printf("wireless message %d", m.ID)
			}
		}
	}()
	got := make(chan accepted, 1)
	w.ln.(*net.TCPListener).SetDeadline(time.Now().Add(60 * time.Second))
	go func() {
		conn, err := w.ln.Accept()
		got <- accepted{conn, err}
	}()
	select {
	case a := <-got:
		if a.err != nil {
			link.Close()
			return nil, a.err
		}
		wireless.Tune(a.conn)
		log.Printf("phone reached us over Wi-Fi from %s", a.conn.RemoteAddr())
		return a.conn, nil
	case <-closed:
		w.ln.(*net.TCPListener).SetDeadline(time.Now())
		if a := <-got; a.err == nil {
			a.conn.Close()
		}
		link.Close()
		return nil, fmt.Errorf("phone closed the wireless channel before reaching us")
	}
}

func replaceColons(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] == ':' {
			b[i] = '_'
		}
	}
	return string(b)
}
