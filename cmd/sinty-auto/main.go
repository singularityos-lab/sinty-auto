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
	"github.com/singularityos-lab/sinty-auto/internal/phone"
	"github.com/singularityos-lab/sinty-auto/internal/trust"
	"github.com/singularityos-lab/sinty-auto/internal/wireless"
)

func main() {
	listen := flag.String("listen", "", "TCP address to wait for a head unit on")
	connect := flag.String("connect", "", "address of a head unit already reachable on the network")
	usb := flag.String("usb", "", "socket of the USB accessory link")
	wl := flag.Bool("wireless", false, "reach head units over Bluetooth and Wi-Fi")
	btAdapter := flag.String("bt-adapter", "", "Bluetooth adapter for head units, all when empty")
	state := flag.String("state", defaultState(), "directory for the phone identity")
	trace := flag.Bool("trace", false, "log every protocol message")
	castBin := flag.String("cast", "sinty-cast", "output capture encoder")
	audioBin := flag.String("audio", "sinty-cast-audio", "audio endpoint for the car")
	device := flag.String("device-identity", "/etc/sinty-auto", "directory of the certificate the manufacturer provisioned")
	roots := flag.String("roots", "/usr/share/sinty-auto/roots.pem", "PEM file of the Sinty root certificates")
	pairing := flag.String("pairing", "ask", "answer to an unknown head unit: ask the user, accept or refuse")
	flag.Parse()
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
	keeper := newGuard(*state, *device, *roots, *pairing, svc.status)
	cfg := phone.Config{
		Name:    "Sinty",
		Video:   svc.video,
		Audio:   svc.audio,
		Input:   svc.input,
		Mic:     svc.mic,
		Sensors: svc.sensors,
		Feeds:   svc.feeds(),
		Events:  svc,
		Logf:    log.Printf,
	}
	serve := func(c net.Conn) (refused bool) {
		defer c.Close()
		id, err := keeper.identity()
		if err != nil {
			log.Printf("no usable identity: %v", err)
			svc.status.Refused(err.Error())
			return true
		}
		session := cfg
		session.Certificate = id.Certificate
		session.Authorize = keeper.policy(id.Certificate.Certificate[0]).Authorize
		log.Printf("presenting the %s certificate %q", id.Source, trust.Name(id.Leaf))
		err = phone.Run(c, session, tr)
		var auth phone.AuthError
		var untrusted phone.UntrustedError
		switch {
		case errors.As(err, &auth), errors.As(err, &untrusted):
			log.Printf("session refused: %v", err)
			svc.status.Refused(err.Error())
			return true
		default:
			log.Printf("session ended: %v", err)
			svc.status.Refused("")
		}
		return false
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
	if *connect != "" {
		go func() {
			wait := time.Second
			for {
				c, err := net.DialTimeout("tcp", *connect, 10*time.Second)
				if err != nil {
					time.Sleep(wait)
					wait = min(wait*2, 30*time.Second)
					continue
				}
				wait = time.Second
				wireless.Tune(c)
				log.Printf("reached the head unit at %s", *connect)
				if serve(c) {
					time.Sleep(time.Minute)
				}
				time.Sleep(time.Second)
			}
		}()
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
