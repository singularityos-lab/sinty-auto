package bt

import (
	"fmt"
	"os"
	"syscall"

	"github.com/godbus/dbus/v5"
)

const bluez = "org.bluez"

type Peer struct {
	Device  dbus.ObjectPath
	Address string
	Local   string
}

type profile struct {
	conn   *dbus.Conn
	accept func(Peer, *os.File)
}

func (p *profile) Release() *dbus.Error { return nil }

func (p *profile) RequestDisconnection(dbus.ObjectPath) *dbus.Error { return nil }

func (p *profile) NewConnection(device dbus.ObjectPath, fd dbus.UnixFD, _ map[string]dbus.Variant) *dbus.Error {
	peer := Peer{Device: device}
	dev := p.conn.Object(bluez, device)
	if v, err := dev.GetProperty("org.bluez.Device1.Address"); err == nil {
		peer.Address, _ = v.Value().(string)
	}
	if v, err := dev.GetProperty("org.bluez.Device1.Adapter"); err == nil {
		if adapter, ok := v.Value().(dbus.ObjectPath); ok {
			if a, err := p.conn.Object(bluez, adapter).GetProperty("org.bluez.Adapter1.Address"); err == nil {
				peer.Local, _ = a.Value().(string)
			}
		}
	}
	syscall.SetNonblock(int(fd), false)
	go p.accept(peer, os.NewFile(uintptr(fd), string(device)))
	return nil
}

func Serve(conn *dbus.Conn, path dbus.ObjectPath, uuid string, options map[string]dbus.Variant, accept func(Peer, *os.File)) error {
	if err := conn.Export(&profile{conn: conn, accept: accept}, path, "org.bluez.Profile1"); err != nil {
		return err
	}
	if options == nil {
		options = map[string]dbus.Variant{}
	}
	options["Role"] = dbus.MakeVariant("server")
	if err := conn.Object(bluez, "/org/bluez").Call("org.bluez.ProfileManager1.RegisterProfile", 0, path, uuid, options).Err; err != nil {
		return fmt.Errorf("register %s: %w", uuid, err)
	}
	return nil
}
