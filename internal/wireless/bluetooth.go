package wireless

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const (
	bluez        = "org.bluez"
	deviceIface1 = "org.bluez.Device1"
	sdpPSM       = 1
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

func bdaddr(s string) ([6]byte, error) {
	var a [6]byte
	raw, err := hex.DecodeString(strings.ReplaceAll(s, ":", ""))
	if err != nil || len(raw) != 6 {
		return a, fmt.Errorf("bad address %q", s)
	}
	copy(a[:], raw)
	return a, nil
}

func reversed(a [6]byte) [6]byte {
	var r [6]byte
	for i := range a {
		r[i] = a[5-i]
	}
	return r
}

func serviceUUID() []byte {
	raw, _ := hex.DecodeString(strings.ReplaceAll(ServiceUUID, "-", ""))
	return raw
}

func bindLocal(fd int, local string, sa unix.Sockaddr) error {
	if local == "" {
		return nil
	}
	l, err := bdaddr(local)
	if err != nil {
		return err
	}
	switch sa.(type) {
	case *unix.SockaddrL2:
		return unix.Bind(fd, &unix.SockaddrL2{Addr: l})
	default:
		return unix.Bind(fd, &unix.SockaddrRFCOMM{Addr: reversed(l)})
	}
}

func Channel(local, addr string) (uint8, error) {
	a, err := bdaddr(addr)
	if err != nil {
		return 0, err
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_SEQPACKET, unix.BTPROTO_L2CAP)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	tv := unix.Timeval{Sec: 10}
	unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv)
	if err := bindLocal(fd, local, &unix.SockaddrL2{}); err != nil {
		return 0, err
	}
	if err := unix.Connect(fd, &unix.SockaddrL2{PSM: sdpPSM, Addr: a}); err != nil {
		return 0, fmt.Errorf("service discovery on %s: %w", addr, err)
	}
	pattern := append([]byte{0x35, 0x11, 0x1c}, serviceUUID()...)
	params := append(pattern, 0xff, 0xff, 0x35, 0x03, 0x09, 0x00, 0x04)
	var all []byte
	cont := []byte{0}
	for tid := uint16(1); tid < 16; tid++ {
		p := append(append([]byte{}, params...), cont...)
		req := []byte{0x06, byte(tid >> 8), byte(tid), byte(len(p) >> 8), byte(len(p))}
		if _, err := unix.Write(fd, append(req, p...)); err != nil {
			return 0, err
		}
		buf := make([]byte, 4096)
		n, err := unix.Read(fd, buf)
		if err != nil {
			return 0, fmt.Errorf("service discovery on %s: %w", addr, err)
		}
		buf = buf[:n]
		if n < 7 || buf[0] != 0x07 {
			return 0, fmt.Errorf("service discovery on %s: unexpected reply %x", addr, buf)
		}
		count := int(binary.BigEndian.Uint16(buf[5:7]))
		if 7+count >= n {
			return 0, errors.New("short service discovery reply")
		}
		all = append(all, buf[7:7+count]...)
		cont = buf[7+count:]
		if cont[0] == 0 {
			break
		}
	}
	i := bytes.Index(all, []byte{0x19, 0x00, 0x03, 0x08})
	if i < 0 || i+4 >= len(all) {
		return 0, fmt.Errorf("%s offers no Android Auto wireless service", addr)
	}
	return all[i+4], nil
}

func Dial(local, addr string) (*os.File, error) {
	ch, err := Channel(local, addr)
	if err != nil {
		return nil, err
	}
	a, _ := bdaddr(addr)
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_STREAM, unix.BTPROTO_RFCOMM)
	if err != nil {
		return nil, err
	}
	if err := bindLocal(fd, local, &unix.SockaddrRFCOMM{}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	if err := unix.Connect(fd, &unix.SockaddrRFCOMM{Addr: reversed(a), Channel: ch}); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("rfcomm %s channel %d: %w", addr, ch, err)
	}
	return os.NewFile(uintptr(fd), addr), nil
}

func retryLater(err error) bool {
	return errors.Is(err, unix.EHOSTDOWN) || errors.Is(err, unix.ETIMEDOUT) || errors.Is(err, unix.ECONNREFUSED)
}
