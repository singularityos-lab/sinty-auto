package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/singularityos-lab/sinty-auto/mobile/car"
)

type shell struct {
	sink    *files
	pairing string
	mu      sync.Mutex
	state   string
	changed chan struct{}
}

func (s *shell) Log(line string) { log.Print(line) }

func (s *shell) State(state, detail string) {
	log.Printf("state %s %s", state, detail)
	s.mu.Lock()
	s.state = state
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *shell) Video(data []byte)            { s.sink.Video(data) }
func (s *shell) Audio(stream int, pcm []byte) { s.sink.Audio(stream, pcm) }
func (s *shell) Microphone(open bool)         { log.Printf("microphone open=%v", open) }

func (s *shell) ConfirmPairing(code, name string) bool {
	log.Printf("pairing request from %q, code %s: %s", name, code, s.pairing)
	return s.pairing == "accept"
}

func (s *shell) wait(state string, limit time.Duration) bool {
	deadline := time.After(limit)
	for {
		s.mu.Lock()
		now := s.state
		s.mu.Unlock()
		if now == state {
			return true
		}
		select {
		case <-s.changed:
		case <-deadline:
			return false
		}
	}
}

func usbDevices() []string {
	var out []string
	entries, _ := os.ReadDir("/sys/bus/usb/devices")
	for _, e := range entries {
		dir := filepath.Join("/sys/bus/usb/devices", e.Name())
		class, err := os.ReadFile(filepath.Join(dir, "bDeviceClass"))
		if err != nil || strings.TrimSpace(string(class)) == "09" {
			continue
		}
		bus, _ := os.ReadFile(filepath.Join(dir, "busnum"))
		dev, _ := os.ReadFile(filepath.Join(dir, "devnum"))
		b, _ := strconv.Atoi(strings.TrimSpace(string(bus)))
		d, _ := strconv.Atoi(strings.TrimSpace(string(dev)))
		out = append(out, fmt.Sprintf("/dev/bus/usb/%03d/%03d", b, d))
	}
	return out
}

func runReceiver(w, h int, state, out, mode, roots, pairing, script string) error {
	sink, err := newFiles(out)
	if err != nil {
		return err
	}
	defer sink.close()
	host := &shell{sink: sink, pairing: pairing, changed: make(chan struct{}, 1)}
	opt := &car.Options{Width: w, Height: h, StateDir: state, TrustMode: mode, Make: "Sinty", Model: "Receiver Core"}
	if roots != "" {
		raw, err := os.ReadFile(roots)
		if err != nil {
			return err
		}
		opt.RootsPEM = string(raw)
	}
	r, err := car.NewReceiver(host, opt)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(40 * time.Second)
		for time.Now().Before(deadline) {
			for _, path := range usbDevices() {
				f, err := os.OpenFile(path, os.O_RDWR, 0)
				if err != nil {
					continue
				}
				desc := make([]byte, 4096)
				n, _ := f.ReadAt(desc, 0)
				log.Printf("handing %s to the receiver as an open descriptor", path)
				switched, err := r.ServeUSB(int(f.Fd()), desc[:n])
				f.Close()
				if switched {
					log.Printf("the phone left to come back in accessory mode")
					time.Sleep(time.Second)
					continue
				}
				if err != nil || host.wait(car.StateEnded, 0) || host.wait(car.StateRefused, 0) {
					done <- err
					return
				}
			}
			time.Sleep(300 * time.Millisecond)
		}
		done <- fmt.Errorf("no phone answered in accessory mode")
	}()
	if script != "" && host.wait(car.StateConnected, 60*time.Second) {
		f, err := os.Open(script)
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			w := strings.Fields(sc.Text())
			if len(w) == 0 || strings.HasPrefix(w[0], "#") {
				continue
			}
			n := func(i int) int {
				if i < len(w) {
					v, _ := strconv.Atoi(w[i])
					return v
				}
				return 0
			}
			log.Printf("command: %s", strings.Join(w, " "))
			switch w[0] {
			case "wait":
				time.Sleep(time.Duration(n(1)) * time.Millisecond)
			case "tap":
				r.Touch(car.TouchDown, 0, 1, n(1), n(2), 0, 0)
				time.Sleep(60 * time.Millisecond)
				r.Touch(car.TouchUp, 0, 1, n(1), n(2), 0, 0)
			case "rotate":
				r.Rotary(n(1))
			case "key":
				r.Key(n(1), true)
				r.Key(n(1), false)
			case "night":
				r.Night(len(w) > 1 && w[1] == "on")
			case "bye":
				r.Disconnect()
			}
		}
		f.Close()
	}
	return <-done
}
