package aoa

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	evBind    = 0
	evUnbind  = 1
	evEnable  = 2
	evDisable = 3
	evSetup   = 4
	evSuspend = 5
	evResume  = 6

	reqGetProtocol = 51
	reqSendString  = 52
	reqStart       = 53
	protocol       = 2
)

type Identity struct {
	Manufacturer string
	Model        string
	Description  string
	Version      string
	URI          string
	Serial       string
}

type Device struct {
	Gadget  *Gadget
	Logf    func(string, ...any)
	Stream  func(rw io.ReadWriteCloser, host Identity)
	ep0     *os.File
	strings [6]string
	mode    bool
	mu      sync.Mutex
	active  *bulk
}

type bulk struct {
	in, out *os.File
	once    sync.Once
}

func (b *bulk) Read(p []byte) (int, error)  { return b.out.Read(p) }
func (b *bulk) Write(p []byte) (int, error) { return b.in.Write(p) }
func (b *bulk) Close() error {
	b.once.Do(func() {
		b.in.Close()
		b.out.Close()
	})
	return nil
}

func (d *Device) logf(format string, args ...any) {
	if d.Logf != nil {
		d.Logf(format, args...)
	}
}

func (d *Device) Run() error {
	g := d.Gadget
	if err := g.Create(); err != nil {
		return err
	}
	defer g.Remove()
	ep0, err := os.OpenFile(filepath.Join(g.Mount, "ep0"), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	d.ep0 = ep0
	if _, err := ep0.Write(Descriptors()); err != nil {
		return fmt.Errorf("write descriptors: %w", err)
	}
	if _, err := ep0.Write(Strings()); err != nil {
		return fmt.Errorf("write strings: %w", err)
	}
	if err := g.Bind(); err != nil {
		return fmt.Errorf("bind %s: %w", g.udc, err)
	}
	d.logf("waiting for a head unit on USB port %s", g.udc)
	buf := make([]byte, 12*4)
	for {
		n, err := ep0.Read(buf)
		if err == io.EOF || (err == nil && n == 0) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if err != nil {
			return err
		}
		for off := 0; off+12 <= n; off += 12 {
			if err := d.event(buf[off : off+12]); err != nil {
				return err
			}
		}
	}
}

func (d *Device) Shutdown() {
	d.mode = false
	d.stop()
	if d.ep0 != nil {
		d.ep0.Close()
	}
	d.Gadget.Remove()
}

func (d *Device) event(ev []byte) error {
	switch ev[8] {
	case evSetup:
		return d.setup(ev[0], ev[1], binary.LittleEndian.Uint16(ev[2:]), binary.LittleEndian.Uint16(ev[4:]), binary.LittleEndian.Uint16(ev[6:]))
	case evEnable:
		if d.mode {
			d.start()
		}
	case evDisable, evUnbind:
		d.stop()
	}
	return nil
}

func (d *Device) stall() {
	d.ep0.Read(nil)
}

func (d *Device) setup(reqType, req byte, value, index, length uint16) error {
	if reqType&0x60 != 0x40 {
		d.logf("unhandled control request type %#x request %d", reqType, req)
		if reqType&0x80 != 0 {
			d.ep0.Write(nil)
		} else {
			d.ep0.Read(nil)
		}
		return nil
	}
	switch req {
	case reqGetProtocol:
		out := make([]byte, 2)
		binary.LittleEndian.PutUint16(out, protocol)
		if int(length) < len(out) {
			out = out[:length]
		}
		_, err := d.ep0.Write(out)
		d.logf("head unit asks for the accessory protocol")
		return err
	case reqSendString:
		data := make([]byte, length)
		n, err := d.ep0.Read(data)
		if err != nil {
			return err
		}
		s := string(data[:n])
		for len(s) > 0 && s[len(s)-1] == 0 {
			s = s[:len(s)-1]
		}
		if int(index) < len(d.strings) {
			d.strings[index] = s
		}
		return nil
	case reqStart:
		d.ep0.Read(nil)
		id := d.identity()
		d.logf("head unit %s %s starts accessory mode", id.Manufacturer, id.Model)
		d.mode = true
		go func() {
			if err := d.Gadget.SetAccessory(true); err != nil {
				d.logf("switch to accessory mode: %v", err)
			}
		}()
		return nil
	}
	if reqType&0x80 != 0 {
		d.ep0.Write(nil)
	} else {
		d.ep0.Read(make([]byte, length))
	}
	return nil
}

func (d *Device) identity() Identity {
	s := d.strings
	return Identity{Manufacturer: s[0], Model: s[1], Description: s[2], Version: s[3], URI: s[4], Serial: s[5]}
}

func (d *Device) start() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active != nil {
		return
	}
	in, err := os.OpenFile(filepath.Join(d.Gadget.Mount, "ep1"), os.O_WRONLY, 0)
	if err != nil {
		d.logf("open ep1: %v", err)
		return
	}
	out, err := os.OpenFile(filepath.Join(d.Gadget.Mount, "ep2"), os.O_RDONLY, 0)
	if err != nil {
		in.Close()
		d.logf("open ep2: %v", err)
		return
	}
	b := &bulk{in: in, out: out}
	d.active = b
	d.logf("accessory link up")
	go func() {
		d.Stream(b, d.identity())
		b.Close()
		d.mu.Lock()
		if d.active == b {
			d.active = nil
		}
		d.mu.Unlock()
	}()
}

func (d *Device) stop() {
	d.mu.Lock()
	b := d.active
	d.active = nil
	d.mu.Unlock()
	if b != nil {
		b.Close()
		d.logf("accessory link down")
		if d.mode {
			d.mode = false
			go d.Gadget.SetAccessory(false)
		}
	}
}
