package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/headunit"
	"github.com/singularityos-lab/sinty-auto/internal/identity"
	"github.com/singularityos-lab/sinty-auto/internal/trust"
	"github.com/singularityos-lab/sinty-auto/internal/usbhost"
	"github.com/singularityos-lab/sinty-auto/internal/wireless"
)

func main() {
	addr := flag.String("connect", "127.0.0.1:5277", "phone address")
	usb := flag.Bool("usb", false, "find the phone on USB and switch it to accessory mode")
	size := flag.String("size", "1280x720", "display size")
	out := flag.String("out", "hu-out", "directory for received video, audio and cluster data")
	state := flag.String("state", "hu-state", "directory for the head unit identity")
	script := flag.String("script", "", "command file, - for standard input")
	wl := flag.Bool("wireless", false, "reach the phone over Bluetooth and our access point")
	wc := wirelessConfig{port: wireless.DefaultPort}
	flag.StringVar(&wc.adapter, "adapter", "hci1", "Bluetooth adapter of the head unit")
	flag.StringVar(&wc.phoneAdapter, "phone-adapter", "hci0", "Bluetooth adapter of the phone to pair with")
	flag.StringVar(&wc.ip, "ap-ip", "192.168.50.1", "address of the head unit on its access point")
	flag.StringVar(&wc.ssid, "ssid", "SintyCar", "access point name")
	flag.StringVar(&wc.psk, "psk", "", "access point passphrase")
	flag.StringVar(&wc.iface, "ap-iface", "wlan1", "access point interface")
	sessions := flag.Int("sessions", 1, "wireless sessions to serve before leaving")
	trace := flag.Bool("trace", false, "log every protocol message")
	mode := flag.String("trust", trust.Open, "who may connect: official for Sinty issued certificates only, open for paired phones")
	roots := flag.String("roots", "", "PEM file of the Sinty root certificates")
	accept := flag.String("pairing", "accept", "answer to a pairing request: accept or refuse")
	receiver := flag.Bool("receiver", false, "run the receiver core the Android app embeds, handing it USB devices as open descriptors")
	flag.Parse()
	var w, h int
	if _, err := fmt.Sscanf(*size, "%dx%d", &w, &h); err != nil {
		log.Fatalf("bad size %q", *size)
	}
	if *receiver {
		if err := runReceiver(w, h, *state, *out, *mode, *roots, *accept, *script); err != nil {
			log.Fatalf("receiver: %v", err)
		}
		log.Printf("session ended: <nil>")
		return
	}
	cert, err := identity.Load(*state, "Sinty Test Head Unit")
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
	sink, err := newFiles(*out)
	if err != nil {
		log.Fatal(err)
	}
	policy, err := policyFor(*mode, *roots, *state, *accept, cert)
	if err != nil {
		log.Fatal(err)
	}
	cfg := headunit.Config{
		Width: w, Height: h, Certificate: cert, Sink: sink, Logf: log.Printf, Authorize: policy.Authorize,
		Maker: headunit.Maker{Make: "Sinty", Model: "Test Head Unit", Year: "2026", Serial: "sinty-hu", Display: "Sinty Test Head Unit"},
	}
	commands := func() io.ReadCloser {
		switch *script {
		case "":
			return nil
		case "-":
			return os.Stdin
		}
		f, err := os.Open(*script)
		if err != nil {
			log.Fatal(err)
		}
		return f
	}
	session := func(rw io.ReadWriter) error {
		u := headunit.New(rw, cfg, tr)
		sink.attach(u)
		defer sink.close()
		if c := commands(); c != nil {
			go play(u, c)
		}
		return u.Run()
	}
	var conn io.ReadWriter
	if *wl {
		w, err := dialWireless(wc)
		if err != nil {
			log.Fatal(err)
		}
		for i := 0; i < *sessions; i++ {
			c, err := w.next()
			if err != nil {
				log.Fatal(err)
			}
			err = session(c)
			c.Close()
			log.Printf("session %d ended: %v", i+1, err)
		}
		return
	} else if *usb {
		c, err := usbhost.Connect(usbhost.Strings{Manufacturer: "Android", Model: "Android Auto", Description: "Android Auto", Version: "2.0.1", URI: "https://sinty.dev", Serial: "HU-SINTY-TEST"}, log.Printf, 30*time.Second)
		if err != nil {
			log.Fatal(err)
		}
		conn = c
	} else {
		c, err := net.Dial("tcp", *addr)
		if err != nil {
			log.Fatal(err)
		}
		conn = c
	}
	err = session(conn)
	log.Printf("session ended: %v", err)
}
