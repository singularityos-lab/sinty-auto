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
	function         = "ffs.aoa"
)

var ErrNoPort = errors.New("no free USB device port")

type Gadget struct {
	Root   string
	UDCDir string
	Name   string
	Mount  string
	Serial string
	Model  string
	udc    string
	made   bool
}

func NewGadget() *Gadget {
	return &Gadget{
		Root:   "/sys/kernel/config/usb_gadget",
		UDCDir: "/sys/class/udc",
		Name:   "sinty",
		Mount:  "/run/sinty-auto/ffs",
		Model:  "Sinty",
	}
}

func (g *Gadget) dir(parts ...string) string {
	return filepath.Join(append([]string{g.Root, g.Name}, parts...)...)
}

func write(path, value string) error {
	return os.WriteFile(path, []byte(value), 0o644)
}

func read(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func (g *Gadget) port() (string, error) {
	entries, err := os.ReadDir(g.UDCDir)
	if err != nil || len(entries) == 0 {
		return "", fmt.Errorf("%w: this computer has no USB port that can act as a device", ErrNoPort)
	}
	if own := read(g.dir("UDC")); own != "" {
		return own, nil
	}
	busy := map[string]bool{}
	gadgets, _ := os.ReadDir(g.Root)
	for _, e := range gadgets {
		if e.Name() != g.Name {
			busy[read(filepath.Join(g.Root, e.Name(), "UDC"))] = true
		}
	}
	for _, e := range entries {
		if !busy[e.Name()] {
			return e.Name(), nil
		}
	}
	return "", fmt.Errorf("%w: %s is used by another gadget", ErrNoPort, entries[0].Name())
}

func (g *Gadget) links() []string {
	entries, _ := os.ReadDir(g.dir("configs", "c.1"))
	var out []string
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			out = append(out, e.Name())
		}
	}
	return out
}

func (g *Gadget) Create() error {
	syscall.Unmount(g.Mount, syscall.MNT_DETACH)
	port, err := g.port()
	if err != nil {
		return err
	}
	g.udc = port
	if _, err := os.Stat(g.dir()); errors.Is(err, os.ErrNotExist) {
		g.made = true
	}
	steps := []struct{ path, value string }{
		{g.dir("configs", "c.1", "MaxPower"), "500"},
	}
	if g.made {
		steps = append([]struct{ path, value string }{
			{g.dir("idVendor"), normalVendor},
			{g.dir("idProduct"), normalProduct},
			{g.dir("bcdDevice"), "0x0100"},
			{g.dir("bcdUSB"), "0x0200"},
			{g.dir("strings", "0x409", "manufacturer"), "Sinty"},
			{g.dir("strings", "0x409", "product"), g.Model},
			{g.dir("strings", "0x409", "serialnumber"), g.Serial},
			{g.dir("configs", "c.1", "strings", "0x409", "configuration"), "Sinty"},
		}, steps...)
	}
	for _, s := range steps {
		if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
			return err
		}
		if err := write(s.path, s.value); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(g.dir("functions", function), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(g.Mount, 0o700); err != nil {
		return err
	}
	return syscall.Mount("aoa", g.Mount, "functionfs", 0, "")
}

func (g *Gadget) Bind() error {
	g.Unbind()
	others := []string{}
	for _, l := range g.links() {
		if l != function {
			others = append(others, l)
		}
	}
	for _, l := range append(others, function) {
		os.Remove(g.dir("configs", "c.1", l))
	}
	for _, l := range append([]string{function}, others...) {
		if err := os.Symlink(g.dir("functions", l), g.dir("configs", "c.1", l)); err != nil {
			return err
		}
	}
	var err error
	for i := 0; i < 50; i++ {
		if err = write(g.dir("UDC"), g.udc); err == nil || !errors.Is(err, syscall.EBUSY) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func (g *Gadget) Unbind() {
	if read(g.dir("UDC")) != "" {
		write(g.dir("UDC"), "\n")
	}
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
		if err = write(g.dir("UDC"), g.udc); err == nil || !errors.Is(err, syscall.EBUSY) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func (g *Gadget) Remove() {
	if _, err := os.Stat(g.dir()); err != nil {
		syscall.Unmount(g.Mount, syscall.MNT_DETACH)
		return
	}
	g.Unbind()
	os.Remove(g.dir("configs", "c.1", function))
	syscall.Unmount(g.Mount, syscall.MNT_DETACH)
	os.Remove(g.dir("functions", function))
	write(g.dir("idVendor"), normalVendor)
	write(g.dir("idProduct"), normalProduct)
	if len(g.links()) > 0 {
		write(g.dir("UDC"), g.udc)
		return
	}
	entries, _ := os.ReadDir(g.dir("functions"))
	if len(entries) > 0 {
		return
	}
	os.Remove(g.dir("configs", "c.1", "strings", "0x409"))
	os.Remove(g.dir("configs", "c.1"))
	os.Remove(g.dir("strings", "0x409"))
	os.Remove(g.dir())
}
