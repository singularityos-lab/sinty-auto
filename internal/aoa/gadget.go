package aoa

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	normalVendor     = "0x1d6b"
	normalProduct    = "0x0104"
	accessoryVendor  = "0x18d1"
	accessoryProduct = "0x2d00"
)

type Gadget struct {
	Root   string
	UDCDir string
	Name   string
	Mount  string
	Serial string
	Model  string
	udc    string
}

func NewGadget() *Gadget {
	return &Gadget{
		Root:   "/sys/kernel/config/usb_gadget",
		UDCDir: "/sys/class/udc",
		Name:   "sinty-auto",
		Mount:  "/run/sinty-auto/ffs",
		Model:  "Sinty",
	}
}

var ErrNoPort = errors.New("no free USB device port")

func (g *Gadget) dir(parts ...string) string {
	return filepath.Join(append([]string{g.Root, g.Name}, parts...)...)
}

func write(path, value string) error {
	return os.WriteFile(path, []byte(value), 0o644)
}

func (g *Gadget) freePort() (string, error) {
	entries, err := os.ReadDir(g.UDCDir)
	if err != nil || len(entries) == 0 {
		return "", fmt.Errorf("%w: this computer has no USB port that can act as a device", ErrNoPort)
	}
	busy := map[string]bool{}
	gadgets, _ := os.ReadDir(g.Root)
	for _, e := range gadgets {
		if e.Name() == g.Name {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(g.Root, e.Name(), "UDC")); err == nil {
			busy[strings.TrimSpace(string(b))] = true
		}
	}
	for _, e := range entries {
		if !busy[e.Name()] {
			return e.Name(), nil
		}
	}
	return "", fmt.Errorf("%w: %s is used by another gadget", ErrNoPort, entries[0].Name())
}

func (g *Gadget) Create() error {
	g.Remove()
	port, err := g.freePort()
	if err != nil {
		return err
	}
	g.udc = port
	steps := []struct{ path, value string }{
		{g.dir("idVendor"), normalVendor},
		{g.dir("idProduct"), normalProduct},
		{g.dir("bcdDevice"), "0x0100"},
		{g.dir("bcdUSB"), "0x0200"},
		{g.dir("strings", "0x409", "manufacturer"), "Sinty"},
		{g.dir("strings", "0x409", "product"), g.Model},
		{g.dir("strings", "0x409", "serialnumber"), g.Serial},
		{g.dir("configs", "c.1", "strings", "0x409", "configuration"), "Android Auto"},
		{g.dir("configs", "c.1", "MaxPower"), "500"},
	}
	for _, s := range steps {
		if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
			return err
		}
		if err := write(s.path, s.value); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(g.dir("functions", "ffs.aoa"), 0o755); err != nil {
		return err
	}
	if err := os.Symlink(g.dir("functions", "ffs.aoa"), g.dir("configs", "c.1", "ffs.aoa")); err != nil {
		return err
	}
	if err := os.MkdirAll(g.Mount, 0o700); err != nil {
		return err
	}
	return syscall.Mount("aoa", g.Mount, "functionfs", 0, "")
}

func (g *Gadget) Bind() error {
	return write(g.dir("UDC"), g.udc)
}

func (g *Gadget) Unbind() {
	write(g.dir("UDC"), "\n")
}

func (g *Gadget) SetAccessory(on bool) error {
	vendor, product := normalVendor, normalProduct
	if on {
		vendor, product = accessoryVendor, accessoryProduct
	}
	g.Unbind()
	if err := write(g.dir("idVendor"), vendor); err != nil {
		return err
	}
	if err := write(g.dir("idProduct"), product); err != nil {
		return err
	}
	var err error
	for i := 0; i < 50; i++ {
		if err = g.Bind(); err == nil || !errors.Is(err, syscall.EBUSY) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func (g *Gadget) Remove() {
	if _, err := os.Stat(g.dir()); err != nil {
		syscall.Unmount(g.Mount, 0)
		return
	}
	g.Unbind()
	os.Remove(g.dir("configs", "c.1", "ffs.aoa"))
	syscall.Unmount(g.Mount, 0)
	os.Remove(g.dir("configs", "c.1", "strings", "0x409"))
	os.Remove(g.dir("configs", "c.1"))
	os.Remove(g.dir("functions", "ffs.aoa"))
	os.Remove(g.dir("strings", "0x409"))
	os.Remove(g.dir())
}
