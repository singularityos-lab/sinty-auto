package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"log"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/identity"
	"github.com/singularityos-lab/sinty-auto/internal/phone"
	"github.com/singularityos-lab/sinty-auto/internal/wireless"
)

func main() {
	listen := flag.String("listen", "", "TCP address to wait for a head unit on")
	usb := flag.String("usb", "", "socket of the USB accessory link")
	wl := flag.Bool("wireless", false, "reach head units over Bluetooth and Wi-Fi")
	btAdapter := flag.String("bt-adapter", "", "Bluetooth adapter for head units, all when empty")
	state := flag.String("state", defaultState(), "directory for the phone identity")
	trace := flag.Bool("trace", false, "log every protocol message")
	castBin := flag.String("cast", "sinty-cast", "output capture encoder")
	audioBin := flag.String("audio", "sinty-cast-audio", "audio endpoint for the car")
	flag.Parse()
	cert, err := identity.Load(*state, "Sinty")
	if err != nil {
		log.Fatal(err)
	}
	var tr func(string, aap.Message)
	if *trace {
		tr = func(dir string, m aap.Message) {
			b := m.Body
			if len(b) > 32 {
				b = b[:32]
			}
			log.Printf("%s %v %s", dir, m, hex.EncodeToString(b))
		}
	}
	svc := newServices(*castBin, *audioBin)
	cfg := phone.Config{
		Name:        "Sinty",
		Certificate: cert,
		Video:       svc.video,
		Audio:       svc.audio,
		Input:       svc.input,
		Mic:         svc.mic,
		Sensors:     svc.sensors,
		Feeds:       svc.feeds(),
		Events:      svc,
		Logf:        log.Printf,
	}
	serve := func(c net.Conn) {
		err := phone.Run(c, cfg, tr)
		var auth phone.AuthError
		if errors.As(err, &auth) {
			log.Printf("head unit refused the phone certificate: %v", err)
		} else {
			log.Printf("session ended: %v", err)
		}
		c.Close()
	}
	if *usb != "" {
		go func() {
			wait := time.Second
			for {
				c, err := net.Dial("unix", *usb)
				if err != nil {
					time.Sleep(wait)
					wait = min(wait*2, time.Minute)
					continue
				}
				wait = time.Second
				log.Printf("waiting for a head unit on USB")
				serve(c)
			}
		}()
	}
	if *wl {
		go wireless.Serve(*btAdapter, func(c net.Conn) { serve(c) })
	}
	if *listen == "" {
		select {}
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("waiting for a head unit on %s", ln.Addr())
	for {
		c, err := ln.Accept()
		if err != nil {
			log.Fatal(err)
		}
		serve(c)
	}
}

func defaultState() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "sinty-auto")
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".local", "state", "sinty-auto")
	}
	return "sinty-auto"
}
