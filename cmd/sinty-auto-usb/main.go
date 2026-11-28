package main

import (
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/singularityos-lab/sinty-auto/internal/aoa"
)

func serial() string {
	b, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return "sinty"
	}
	s := strings.TrimSpace(string(b))
	if len(s) > 16 {
		s = s[:16]
	}
	return s
}

func main() {
	socket := flag.String("socket", "/run/sinty-auto/usb.sock", "socket the car session connects to")
	compositor := flag.String("compositor", "labwc", "process whose owner may take the link")
	flag.Parse()
	b := &aoa.Bridge{Path: *socket, Compositor: *compositor, Logf: log.Printf}
	if err := b.Listen(); err != nil {
		log.Fatal(err)
	}
	g := aoa.NewGadget()
	g.Serial = serial()
	d := &aoa.Device{Gadget: g, Logf: log.Printf, Stream: b.Serve}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sig
		d.Shutdown()
		os.Exit(0)
	}()
	if err := d.Run(); err != nil {
		log.Print(err)
		if errors.Is(err, aoa.ErrNoPort) {
			os.Exit(3)
		}
		os.Exit(1)
	}
}
