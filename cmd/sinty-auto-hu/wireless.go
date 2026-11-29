package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/singularityos-lab/sinty-auto/internal/bt"
	"github.com/singularityos-lab/sinty-auto/internal/pb"
	"github.com/singularityos-lab/sinty-auto/internal/wireless"
)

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
	if err := bt.AcceptEveryPairing(bus, "/hu/agent"); err != nil {
		return nil, err
	}
	am := bus.Object("org.bluez", "/org/bluez")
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
	for _, name := range []string{c.adapter, c.phoneAdapter} {
		if err := bt.MakeVisible(bus, name); err != nil {
			log.Print(err)
		}
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(c.ip, strconv.Itoa(c.port)))
	if err != nil {
		return nil, err
	}
	phone, err := bt.AdapterAddress(bus, c.phoneAdapter)
	if err != nil {
		return nil, err
	}
	log.Printf("pairing with phone %s", phone)
	if _, err := bt.Pair(bus, c.adapter, phone); err != nil {
		log.Printf("pair: %v", err)
	}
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
