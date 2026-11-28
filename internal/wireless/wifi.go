package wireless

import (
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	nmName      = "org.freedesktop.NetworkManager"
	nmPath      = "/org/freedesktop/NetworkManager"
	nmIface     = "org.freedesktop.NetworkManager"
	deviceIface = "org.freedesktop.NetworkManager.Device"
	activeIface = "org.freedesktop.NetworkManager.Connection.Active"
	deviceWifi  = 2
	activated   = 2
	deactivated = 4
)

type Network struct {
	SSID  string
	Key   string
	BSSID string
}

type Wifi struct {
	conn    *dbus.Conn
	active  dbus.ObjectPath
	profile dbus.ObjectPath
}

func NewWifi() (*Wifi, error) {
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	return &Wifi{conn: c}, nil
}

func (w *Wifi) device() (dbus.ObjectPath, error) {
	var devices []dbus.ObjectPath
	if err := w.conn.Object(nmName, nmPath).Call(nmIface+".GetDevices", 0).Store(&devices); err != nil {
		return "", err
	}
	for _, d := range devices {
		v, err := w.conn.Object(nmName, d).GetProperty(deviceIface + ".DeviceType")
		if err != nil {
			continue
		}
		if t, _ := v.Value().(uint32); t == deviceWifi {
			return d, nil
		}
	}
	return "", errors.New("no Wi-Fi device")
}

func (w *Wifi) Join(n Network, timeout time.Duration) (net.IP, error) {
	dev, err := w.device()
	if err != nil {
		return nil, err
	}
	settings := map[string]map[string]dbus.Variant{
		"connection": {
			"id":          dbus.MakeVariant("Android Auto " + n.SSID),
			"type":        dbus.MakeVariant("802-11-wireless"),
			"autoconnect": dbus.MakeVariant(false),
		},
		"802-11-wireless": {
			"ssid": dbus.MakeVariant([]byte(n.SSID)),
			"mode": dbus.MakeVariant("infrastructure"),
		},
		"802-11-wireless-security": {
			"key-mgmt": dbus.MakeVariant("wpa-psk"),
			"psk":      dbus.MakeVariant(n.Key),
		},
		"ipv4": {"method": dbus.MakeVariant("auto")},
		"ipv6": {"method": dbus.MakeVariant("ignore")},
	}
	var profile, active dbus.ObjectPath
	if err := w.conn.Object(nmName, nmPath).Call(nmIface+".AddAndActivateConnection", 0, settings, dev, dbus.ObjectPath("/")).Store(&profile, &active); err != nil {
		return nil, fmt.Errorf("join %s: %w", n.SSID, err)
	}
	w.active = active
	w.profile = profile
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		v, err := w.conn.Object(nmName, active).GetProperty(activeIface + ".State")
		if err == nil {
			st, _ := v.Value().(uint32)
			if st == activated {
				return w.address(dev), nil
			}
			if st == deactivated {
				w.Leave()
				return nil, fmt.Errorf("join %s: connection failed", n.SSID)
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	w.Leave()
	return nil, fmt.Errorf("join %s: timed out", n.SSID)
}

func (w *Wifi) address(dev dbus.ObjectPath) net.IP {
	v, err := w.conn.Object(nmName, dev).GetProperty(deviceIface + ".Interface")
	if err != nil {
		return nil
	}
	name, _ := v.Value().(string)
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
			return ipn.IP
		}
	}
	return nil
}

func (w *Wifi) Leave() {
	if w.active != "" {
		w.conn.Object(nmName, nmPath).Call(nmIface+".DeactivateConnection", 0, w.active)
		w.active = ""
	}
	if w.profile != "" {
		w.conn.Object(nmName, w.profile).Call("org.freedesktop.NetworkManager.Settings.Connection.Delete", 0)
		w.profile = ""
	}
}
