package usbhost

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	ioctlControl = 0xC0185500
	ioctlBulk    = 0xC0185502
	ioctlClaim   = 0x8004550F
	accVendor    = 0x18d1
)

type ctrl struct {
	reqType uint8
	req     uint8
	value   uint16
	index   uint16
	length  uint16
	timeout uint32
	data    uintptr
}

type bulkReq struct {
	ep      uint32
	length  uint32
	timeout uint32
	_       uint32
	data    uintptr
}

type Device struct {
	f    *os.File
	Path string
	desc []byte
}

func Attach(fd uintptr, descriptors []byte) *Device {
	return &Device{f: os.NewFile(fd, "usb"), Path: "usb", desc: descriptors}
}

func (d *Device) descriptors() ([]byte, error) {
	if d.desc != nil {
		return d.desc, nil
	}
	return os.ReadFile(d.Path)
}

func (d *Device) IsAccessory() bool {
	raw, err := d.descriptors()
	if err != nil || len(raw) < 12 {
		return false
	}
	vendor := uint16(raw[8]) | uint16(raw[9])<<8
	product := uint16(raw[10]) | uint16(raw[11])<<8
	return vendor == accVendor && (product == 0x2d00 || product == 0x2d01)
}

func (d *Device) Switch(id Strings, logf func(string, ...any)) (bool, error) {
	ver := make([]byte, 2)
	n, err := d.Control(0xC0, 51, 0, 0, ver)
	if err != nil || n != 2 || ver[0] == 0 {
		return false, nil
	}
	logf("device speaks accessory protocol %d", ver[0])
	for idx, s := range []string{id.Manufacturer, id.Model, id.Description, id.Version, id.URI, id.Serial} {
		if _, err := d.Control(0x40, 52, 0, uint16(idx), append([]byte(s), 0)); err != nil {
			return false, fmt.Errorf("send string %d: %w", idx, err)
		}
	}
	if _, err := d.Control(0x40, 53, 0, 0, nil); err != nil {
		return false, fmt.Errorf("start accessory mode: %w", err)
	}
	logf("asked the phone to switch to accessory mode")
	return true, nil
}

func (d *Device) Link(logf func(string, ...any)) (*Link, error) {
	a, err := d.accessory()
	if err != nil {
		return nil, err
	}
	iface := uint32(a.iface)
	if _, err := d.ioctl(ioctlClaim, unsafe.Pointer(&iface)); err != nil {
		return nil, fmt.Errorf("claim accessory interface: %w", err)
	}
	logf("phone in accessory mode at %s, interface %d, endpoints %#02x %#02x", d.Path, a.iface, a.in, a.out)
	return &Link{d: d, in: a.in, out: a.out, buf: make([]byte, 16384)}, nil
}

type info struct {
	vendor, product uint16
	bus, dev        int
	class           bool
}

func readHex(dir, name string) uint16 {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	v, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 16, 16)
	return uint16(v)
}

func readInt(dir, name string) int {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	v, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return v
}

func scan() []info {
	var out []info
	entries, _ := os.ReadDir("/sys/bus/usb/devices")
	for _, e := range entries {
		dir := filepath.Join("/sys/bus/usb/devices", e.Name())
		if _, err := os.Stat(filepath.Join(dir, "idVendor")); err != nil {
			continue
		}
		i := info{vendor: readHex(dir, "idVendor"), product: readHex(dir, "idProduct"), bus: readInt(dir, "busnum"), dev: readInt(dir, "devnum")}
		if readHex(dir, "bDeviceClass") == 9 {
			continue
		}
		out = append(out, i)
	}
	return out
}

func open(i info) (*Device, error) {
	p := fmt.Sprintf("/dev/bus/usb/%03d/%03d", i.bus, i.dev)
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &Device{f: f, Path: p}, nil
}

func (d *Device) ioctl(req uintptr, arg unsafe.Pointer) (int, error) {
	r, _, errno := syscall.Syscall(syscall.SYS_IOCTL, d.f.Fd(), req, uintptr(arg))
	if errno != 0 {
		return 0, errno
	}
	return int(r), nil
}

func (d *Device) Control(reqType, req uint8, value, index uint16, data []byte) (int, error) {
	c := ctrl{reqType: reqType, req: req, value: value, index: index, length: uint16(len(data)), timeout: 2000}
	if len(data) > 0 {
		c.data = uintptr(unsafe.Pointer(&data[0]))
	}
	return d.ioctl(ioctlControl, unsafe.Pointer(&c))
}

func (d *Device) bulk(ep uint8, data []byte) (int, error) {
	b := bulkReq{ep: uint32(ep), length: uint32(len(data)), timeout: 0, data: uintptr(unsafe.Pointer(&data[0]))}
	for {
		n, err := d.ioctl(ioctlBulk, unsafe.Pointer(&b))
		if err == syscall.EINTR {
			continue
		}
		return n, err
	}
}

func (d *Device) Close() error { return d.f.Close() }

type Link struct {
	d   *Device
	in  uint8
	out uint8
	buf []byte
	pos int
	end int
}

type accessory struct {
	iface   uint8
	in, out uint8
}

func (d *Device) accessory() (accessory, error) {
	raw, err := d.descriptors()
	if err != nil {
		return accessory{}, err
	}
	var a accessory
	found, inside := false, false
	for i := 0; i+2 <= len(raw); {
		n, kind := int(raw[i]), raw[i+1]
		if n < 2 || i+n > len(raw) {
			break
		}
		switch {
		case kind == 4 && n >= 9:
			inside = !found && raw[i+5] == 0xff && raw[i+6] == 0xff && raw[i+3] == 0
			if inside {
				a.iface = raw[i+2]
			}
		case kind == 5 && n >= 7 && inside && raw[i+3]&3 == 2:
			if raw[i+2]&0x80 != 0 {
				a.in = raw[i+2]
			} else {
				a.out = raw[i+2]
			}
			if a.in != 0 && a.out != 0 {
				found, inside = true, false
			}
		}
		i += n
	}
	if !found {
		return accessory{}, errors.New("no accessory interface with bulk endpoints")
	}
	return a, nil
}

func (l *Link) Read(p []byte) (int, error) {
	if l.pos == l.end {
		n, err := l.d.bulk(l.in, l.buf)
		if err != nil {
			return 0, err
		}
		l.pos, l.end = 0, n
		if n == 0 {
			return 0, nil
		}
	}
	n := copy(p, l.buf[l.pos:l.end])
	l.pos += n
	return n, nil
}

func (l *Link) Write(p []byte) (int, error) {
	total := 0
	for total < len(p) {
		chunk := p[total:]
		if len(chunk) > 16384 {
			chunk = chunk[:16384]
		}
		n, err := l.d.bulk(l.out, chunk)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

func (l *Link) Close() error { return l.d.Close() }

type Strings struct {
	Manufacturer, Model, Description, Version, URI, Serial string
}

func Connect(id Strings, logf func(string, ...any), timeout time.Duration) (*Link, error) {
	deadline := time.Now().Add(timeout)
	switched := map[string]bool{}
	for time.Now().Before(deadline) {
		for _, i := range scan() {
			if i.vendor == accVendor && (i.product == 0x2d00 || i.product == 0x2d01) {
				d, err := open(i)
				if err != nil {
					continue
				}
				l, err := d.Link(logf)
				if err != nil {
					d.Close()
					return nil, err
				}
				return l, nil
			}
			key := fmt.Sprintf("%d-%d", i.bus, i.dev)
			if switched[key] {
				continue
			}
			d, err := open(i)
			if err != nil {
				continue
			}
			_, err = d.Switch(id, logf)
			d.Close()
			if err != nil {
				return nil, err
			}
			switched[key] = true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil, errors.New("no phone answered in accessory mode")
}
