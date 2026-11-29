package wireless

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/godbus/dbus/v5"

	"github.com/singularityos-lab/sinty-auto/internal/bt"
)

const (
	bluez        = "org.bluez"
	deviceIface1 = "org.bluez.Device1"
)

type HeadUnit struct {
	Path    dbus.ObjectPath
	Address string
	Name    string
	Local   string
}

type Bluetooth struct {
	conn    *dbus.Conn
	adapter string
}

func NewBluetooth(adapter string) (*Bluetooth, error) {
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	return &Bluetooth{conn: c, adapter: adapter}, nil
}

func (b *Bluetooth) Changes() <-chan *dbus.Signal {
	ch := make(chan *dbus.Signal, 16)
	b.conn.AddMatchSignal(dbus.WithMatchSender(bluez), dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchArg(0, deviceIface1))
	b.conn.AddMatchSignal(dbus.WithMatchSender(bluez), dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"), dbus.WithMatchMember("InterfacesAdded"))
	b.conn.Signal(ch)
	return ch
}

func (b *Bluetooth) HeadUnits() []HeadUnit {
	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}
	if err := b.conn.Object(bluez, "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs); err != nil {
		return nil
	}
	local := map[dbus.ObjectPath]string{}
	for path, ifs := range objs {
		if a, ok := ifs["org.bluez.Adapter1"]; ok {
			addr, _ := a["Address"].Value().(string)
			local[path] = addr
		}
	}
	var out []HeadUnit
	for path, ifs := range objs {
		d, ok := ifs[deviceIface1]
		if !ok {
			continue
		}
		if p, _ := d["Paired"].Value().(bool); !p {
			continue
		}
		connected, _ := d["Connected"].Value().(bool)
		offers := false
		uuids, _ := d["UUIDs"].Value().([]string)
		for _, u := range uuids {
			if strings.EqualFold(u, ServiceUUID) {
				offers = true
			}
		}
		if !connected && !offers {
			continue
		}
		addr, _ := d["Address"].Value().(string)
		parent, _ := d["Adapter"].Value().(dbus.ObjectPath)
		if b.adapter != "" && parent != dbus.ObjectPath("/org/bluez/"+b.adapter) {
			continue
		}
		name, _ := d["Alias"].Value().(string)
		out = append(out, HeadUnit{Path: path, Address: addr, Name: name, Local: local[parent]})
	}
	return out
}

func Dial(local, addr string) (*os.File, error) {
	f, err := bt.Dial(local, addr, bt.UUID(ServiceUUID))
	if errors.Is(err, bt.ErrNoService) {
		return nil, fmt.Errorf("%s offers no Android Auto wireless service", addr)
	}
	return f, err
}
