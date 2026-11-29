package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/godbus/dbus/v5"

	"github.com/singularityos-lab/sinty-auto/internal/access"
	"github.com/singularityos-lab/sinty-auto/internal/avrcp"
	"github.com/singularityos-lab/sinty-auto/internal/bt"
	"github.com/singularityos-lab/sinty-auto/internal/mapsvc"
	"github.com/singularityos-lab/sinty-auto/internal/obex"
	"github.com/singularityos-lab/sinty-auto/internal/pbap"
)

const (
	phoneBookUUID = "0000112f-0000-1000-8000-00805f9b34fb"
	messagesUUID  = "00001132-0000-1000-8000-00805f9b34fb"
	notifyService = 0x1133
)

func dir(env, fallback string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}

type notifier struct {
	mu    sync.Mutex
	links map[string]*obex.Client
	files map[string]*os.File
}

func (n *notifier) set(peer bt.Peer, on bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if old, ok := n.links[peer.Address]; ok {
		old.Close()
		n.files[peer.Address].Close()
		delete(n.links, peer.Address)
		delete(n.files, peer.Address)
	}
	if !on {
		return
	}
	f, err := bt.Dial(peer.Local, peer.Address, bt.Short(notifyService))
	if err != nil {
		log.Printf("message notifications to %s: %v", peer.Address, err)
		return
	}
	c, err := obex.Dial(f, mapsvc.NotifyTarget)
	if err != nil {
		f.Close()
		log.Printf("message notifications to %s: %v", peer.Address, err)
		return
	}
	n.links[peer.Address], n.files[peer.Address] = c, f
	log.Printf("message notifications to %s are on", peer.Address)
}

func (n *notifier) announce(handle string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for addr, c := range n.links {
		hs := obex.Headers{obex.Type("x-bt/MAP-event-report"), obex.AppParams(mapsvc.EventParams())}
		if _, err := c.Put(hs, mapsvc.EventReport("NewMessage", handle, "inbox")); err != nil {
			log.Printf("message notification to %s: %v", addr, err)
			n.files[addr].Close()
			delete(n.links, addr)
			delete(n.files, addr)
			continue
		}
		log.Printf("new message announced to %s", addr)
	}
}

func deviceName(system *dbus.Conn, peer bt.Peer) string {
	v, err := system.Object("org.bluez", peer.Device).GetProperty("org.bluez.Device1.Alias")
	if err != nil {
		return ""
	}
	s, _ := v.Value().(string)
	return s
}

func main() {
	data := dir("XDG_DATA_HOME", ".local/share")
	state := filepath.Join(dir("XDG_STATE_HOME", ".local/state"), "sinty-auto")
	contacts := flag.String("contacts", filepath.Join(data, "singularity", "contacts"), "folder of vCard files")
	calls := flag.String("calls", filepath.Join(data, "singularity-phone", "calls.json"), "call history file")
	adapter := flag.String("adapter", "", "offer media controls on this adapter only, every adapter when empty")
	flag.Parse()
	log.SetFlags(0)
	log.SetPrefix("sinty-auto-bt: ")

	system, err := dbus.ConnectSystemBus()
	if err != nil {
		log.Fatal(err)
	}
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		log.Fatal(err)
	}
	grants := access.Open(filepath.Join(state, "car-access.json"))
	api, err := export(session, grants)
	if err != nil {
		log.Fatal(err)
	}
	allowed := func(peer bt.Peer, kind string) bool {
		switch grants.State(peer.Address, deviceName(system, peer), kind) {
		case access.Allow:
			return true
		case access.Ask:
			api.request(peer.Address, kind)
		}
		return false
	}

	book := pbap.Files{Contacts: *contacts, CallLog: *calls}
	err = bt.Serve(system, "/dev/sinty/auto/phonebook", phoneBookUUID, nil, func(peer bt.Peer, f *os.File) {
		defer f.Close()
		if !allowed(peer, access.Contacts) {
			log.Printf("%s was refused the phone book", peer.Address)
			obex.Refuse(f, obex.Unauthorized)
			return
		}
		log.Printf("%s opened the phone book", peer.Address)
		if err := obex.Serve(f, pbap.Target, &pbap.Session{Source: book, Logf: log.Printf}); err != nil {
			log.Printf("phone book session with %s: %v", peer.Address, err)
		}
	})
	if err != nil {
		log.Fatal(err)
	}

	modem := mapsvc.NewModem(system, state)
	handles := &mapsvc.Handles{}
	notes := &notifier{links: map[string]*obex.Client{}, files: map[string]*os.File{}}
	err = bt.Serve(system, "/dev/sinty/auto/messages", messagesUUID, nil, func(peer bt.Peer, f *os.File) {
		defer f.Close()
		if !allowed(peer, access.Messages) {
			log.Printf("%s was refused the messages", peer.Address)
			obex.Refuse(f, obex.Unauthorized)
			return
		}
		log.Printf("%s opened the messages", peer.Address)
		s := &mapsvc.Session{Store: modem, Handles: handles, Logf: log.Printf, OnNotify: func(on bool) { go notes.set(peer, on) }}
		if err := obex.Serve(f, mapsvc.Target, s); err != nil {
			log.Printf("message session with %s: %v", peer.Address, err)
		}
		notes.set(peer, false)
	})
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		for m := range modem.Arrivals() {
			notes.announce(handles.For(m.ID))
		}
	}()

	if _, err := avrcp.Start(session, system, *adapter, log.Printf); err != nil {
		log.Fatal(err)
	}
	log.Printf("serving the phone book, messages and media controls to paired cars")
	select {}
}
