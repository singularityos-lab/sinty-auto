package bt

import (
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

type acceptAll struct{}

func (acceptAll) Release() *dbus.Error                                       { return nil }
func (acceptAll) RequestPinCode(dbus.ObjectPath) (string, *dbus.Error)       { return "0000", nil }
func (acceptAll) DisplayPinCode(dbus.ObjectPath, string) *dbus.Error         { return nil }
func (acceptAll) RequestPasskey(dbus.ObjectPath) (uint32, *dbus.Error)       { return 0, nil }
func (acceptAll) DisplayPasskey(dbus.ObjectPath, uint32, uint16) *dbus.Error { return nil }
func (acceptAll) RequestConfirmation(dbus.ObjectPath, uint32) *dbus.Error    { return nil }
func (acceptAll) RequestAuthorization(dbus.ObjectPath) *dbus.Error           { return nil }
func (acceptAll) AuthorizeService(dbus.ObjectPath, string) *dbus.Error       { return nil }
func (acceptAll) Cancel() *dbus.Error                                        { return nil }

func AcceptEveryPairing(bus *dbus.Conn, path dbus.ObjectPath) error {
	bus.Export(acceptAll{}, path, "org.bluez.Agent1")
	am := bus.Object(bluez, "/org/bluez")
	if err := am.Call("org.bluez.AgentManager1.RegisterAgent", 0, path, "NoInputNoOutput").Err; err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	am.Call("org.bluez.AgentManager1.RequestDefaultAgent", 0, path)
	return nil
}

func AdapterAddress(bus *dbus.Conn, name string) (string, error) {
	v, err := bus.Object(bluez, dbus.ObjectPath("/org/bluez/"+name)).GetProperty("org.bluez.Adapter1.Address")
	if err != nil {
		return "", err
	}
	s, _ := v.Value().(string)
	return s, nil
}

func MakeVisible(bus *dbus.Conn, name string) error {
	o := bus.Object(bluez, dbus.ObjectPath("/org/bluez/"+name))
	for _, p := range []string{"Powered", "Pairable", "Discoverable"} {
		if err := o.SetProperty("org.bluez.Adapter1."+p, dbus.MakeVariant(true)); err != nil {
			return fmt.Errorf("%s %s: %w", name, p, err)
		}
	}
	return nil
}

func DevicePath(adapter, addr string) dbus.ObjectPath {
	return dbus.ObjectPath(fmt.Sprintf("/org/bluez/%s/dev_%s", adapter, strings.ReplaceAll(addr, ":", "_")))
}

func Pair(bus *dbus.Conn, adapter, addr string) (dbus.ObjectPath, error) {
	ad := bus.Object(bluez, dbus.ObjectPath("/org/bluez/"+adapter))
	ad.Call("org.bluez.Adapter1.SetDiscoveryFilter", 0, map[string]dbus.Variant{"Transport": dbus.MakeVariant("bredr")})
	if err := ad.Call("org.bluez.Adapter1.StartDiscovery", 0).Err; err != nil {
		return "", fmt.Errorf("discovery: %w", err)
	}
	dev := DevicePath(adapter, addr)
	for i := 0; i < 100; i++ {
		if _, err := bus.Object(bluez, dev).GetProperty("org.bluez.Device1.Address"); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	ad.Call("org.bluez.Adapter1.StopDiscovery", 0)
	err := bus.Object(bluez, dev).Call("org.bluez.Device1.Pair", 0).Err
	bus.Object(bluez, dev).SetProperty("org.bluez.Device1.Trusted", dbus.MakeVariant(true))
	return dev, err
}
