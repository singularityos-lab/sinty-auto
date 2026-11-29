package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/singularityos-lab/sinty-auto/internal/bt"
	"github.com/singularityos-lab/sinty-auto/internal/mapsvc"
	"github.com/singularityos-lab/sinty-auto/internal/obex"
	"github.com/singularityos-lab/sinty-auto/internal/pbap"
)

const (
	phoneBook    = 0x112f
	messages     = 0x1132
	gateway      = 0x111f
	notifyUUID   = "00001133-0000-1000-8000-00805f9b34fb"
	audioSource  = "0000110a-0000-1000-8000-00805f9b34fb"
	mediaPlayer  = "org.bluez.MediaPlayer1"
	typePhone    = "x-bt/phonebook"
	typeListing  = "x-bt/MAP-msg-listing"
	typeMessage  = "x-bt/message"
	typeRegister = "x-bt/MAP-NotificationRegistration"
)

type car struct {
	bus   *dbus.Conn
	local string
	phone string
	dev   dbus.ObjectPath
}

func refused(err error) bool {
	var s obex.StatusError
	return errors.As(err, &s) && s.Code == obex.Unauthorized
}

func (c *car) phoneBook() error {
	f, err := bt.Dial(c.local, c.phone, bt.Short(phoneBook))
	if err != nil {
		return err
	}
	defer f.Close()
	o, err := obex.Dial(f, pbap.Target)
	if refused(err) {
		log.Printf("phone book: the phone refused access, it must be allowed on the phone first")
		return nil
	}
	if err != nil {
		return err
	}
	defer o.Close()
	for _, name := range []string{"telecom/pb.vcf", "telecom/cch.vcf", "telecom/mch.vcf"} {
		_, body, err := o.Get(obex.Headers{obex.Name(name), obex.Type(typePhone)})
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		cards := pbap.ParseCards(string(body))
		log.Printf("phone book %s: %d entries, %d bytes", name, len(cards), len(body))
		for _, card := range cards {
			if card.Label() == "" && len(card.Phones) == 0 {
				continue
			}
			numbers := []string{}
			for _, p := range card.Phones {
				numbers = append(numbers, p.Value)
			}
			log.Printf("  %s %s", card.Label(), strings.Join(numbers, ", "))
		}
	}
	return nil
}

var handleAttr = regexp.MustCompile(`handle="([0-9A-Fa-f]+)"`)
var subjectAttr = regexp.MustCompile(`subject="([^"]*)"`)

func (c *car) messages(reply string, wait time.Duration) error {
	events := make(chan string, 4)
	err := bt.Serve(c.bus, "/carkit/notifications", notifyUUID, nil, func(peer bt.Peer, f *os.File) {
		defer f.Close()
		obex.Serve(f, mapsvc.NotifyTarget, obex.HandlerFunc(func(r obex.Request) obex.Response {
			if r.Op == obex.OpPut {
				events <- string(r.Body)
			}
			return obex.Response{Code: obex.Success}
		}))
	})
	if err != nil {
		return err
	}
	f, err := bt.Dial(c.local, c.phone, bt.Short(messages))
	if err != nil {
		return err
	}
	defer f.Close()
	o, err := obex.Dial(f, mapsvc.Target)
	if refused(err) {
		log.Printf("messages: the phone refused access, it must be allowed on the phone first")
		return nil
	}
	if err != nil {
		return err
	}
	defer o.Close()
	for _, folder := range []string{"telecom", "msg"} {
		if err := o.SetPath(folder, false); err != nil {
			return fmt.Errorf("folder %s: %w", folder, err)
		}
	}
	_, body, err := o.Get(obex.Headers{obex.Name("inbox"), obex.Type(typeListing)})
	if err != nil {
		return fmt.Errorf("inbox listing: %w", err)
	}
	handles := handleAttr.FindAllStringSubmatch(string(body), -1)
	log.Printf("messages: inbox lists %d messages", len(handles))
	for _, s := range subjectAttr.FindAllStringSubmatch(string(body), -1) {
		log.Printf("  %s", s[1])
	}
	if len(handles) > 0 {
		_, msg, err := o.Get(obex.Headers{obex.Name(handles[0][1]), obex.Type(typeMessage)})
		if err != nil {
			return fmt.Errorf("message %s: %w", handles[0][1], err)
		}
		number, text, err := mapsvc.Decode(string(msg))
		if err != nil {
			return err
		}
		log.Printf("messages: read %q from %s", text, number)
		if reply != "" {
			out := mapsvc.Encode(mapsvc.Message{Number: number, Text: reply})
			hs, err := o.Put(obex.Headers{obex.Name("outbox"), obex.Type(typeMessage)}, []byte(out))
			if err != nil {
				return fmt.Errorf("reply: %w", err)
			}
			log.Printf("messages: reply %q to %s accepted as %s", reply, number, hs.Text(obex.HdrName))
		}
	}
	on := new(obex.ParamWriter).U8(0x0e, 1)
	if _, err := o.Put(obex.Headers{obex.Type(typeRegister), obex.AppParams(on.Bytes())}, []byte{0x30}); err != nil {
		return fmt.Errorf("notification registration: %w", err)
	}
	log.Printf("messages: waiting %s for a new message", wait)
	select {
	case e := <-events:
		log.Printf("messages: the phone announced %s", strings.Join(strings.Fields(e), " "))
		if h := handleAttr.FindStringSubmatch(e); h != nil {
			if _, msg, err := o.Get(obex.Headers{obex.Name(h[1]), obex.Type(typeMessage)}); err == nil {
				number, text, _ := mapsvc.Decode(string(msg))
				log.Printf("messages: new message %q from %s", text, number)
			}
		}
	case <-time.After(wait):
		log.Printf("messages: no new message arrived")
	}
	return nil
}

func (c *car) player() (dbus.ObjectPath, map[string]dbus.Variant, bool) {
	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}
	if err := c.bus.Object("org.bluez", "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs); err != nil {
		return "", nil, false
	}
	for path, ifs := range objs {
		if p, ok := ifs[mediaPlayer]; ok && strings.HasPrefix(string(path), string(c.dev)+"/") {
			return path, p, true
		}
	}
	return "", nil, false
}

func describe(p map[string]dbus.Variant) string {
	status, _ := p["Status"].Value().(string)
	track, _ := p["Track"].Value().(map[string]dbus.Variant)
	title, _ := track["Title"].Value().(string)
	artist, _ := track["Artist"].Value().(string)
	album, _ := track["Album"].Value().(string)
	return fmt.Sprintf("%s: %q by %q on %q", status, title, artist, album)
}

func (c *car) media() error {
	if err := c.bus.Object("org.bluez", c.dev).Call("org.bluez.Device1.ConnectProfile", 0, audioSource).Err; err != nil {
		log.Printf("media: audio stream: %v", err)
	}
	var path dbus.ObjectPath
	for i := 0; i < 40; i++ {
		if p, props, ok := c.player(); ok {
			if t, _ := props["Track"].Value().(map[string]dbus.Variant); len(t) > 0 {
				path = p
				log.Printf("media: %s", describe(props))
				break
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	if path == "" {
		return errors.New("media: the phone offered no player with a track")
	}
	for _, cmd := range []string{"Pause", "Play", "Next"} {
		if err := c.bus.Object("org.bluez", path).Call(mediaPlayer+"."+cmd, 0).Err; err != nil {
			return fmt.Errorf("media %s: %w", cmd, err)
		}
		time.Sleep(2 * time.Second)
		if _, props, ok := c.player(); ok {
			log.Printf("media: after %s, %s", strings.ToLower(cmd), describe(props))
		}
	}
	return nil
}

type handsFree struct {
	f     *os.File
	lines chan string
}

func (h *handsFree) send(cmd string) {
	log.Printf("hands-free > %s", cmd)
	h.f.WriteString(cmd + "\r")
}

func (h *handsFree) until(want string, wait time.Duration) (string, bool) {
	deadline := time.After(wait)
	for {
		select {
		case l, ok := <-h.lines:
			if !ok {
				return "", false
			}
			if strings.HasPrefix(l, want) {
				return l, true
			}
			if l == "ERROR" && want == "OK" {
				return l, false
			}
		case <-deadline:
			return "", false
		}
	}
}

func (c *car) call(dial string, ring, talk time.Duration) error {
	accept, stop, err := bt.ListenSCO(c.local)
	if err != nil {
		return fmt.Errorf("voice link: %w", err)
	}
	defer stop()
	var voice atomic.Int64
	go func() {
		for {
			s, err := accept()
			if err != nil {
				log.Printf("hands-free: voice link: %v", err)
				return
			}
			log.Printf("hands-free: voice link opened by the phone")
			go func() {
				defer s.Close()
				buf := make([]byte, 1024)
				for {
					n, err := s.Read(buf)
					if err != nil {
						return
					}
					voice.Add(int64(n))
					s.Write(buf[:n])
				}
			}()
		}
	}()
	f, err := bt.Dial(c.local, c.phone, bt.Short(gateway))
	if err != nil {
		return err
	}
	defer f.Close()
	h := &handsFree{f: f, lines: make(chan string, 64)}
	go func() {
		defer close(h.lines)
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if l := strings.TrimSpace(sc.Text()); l != "" {
				log.Printf("hands-free < %s", l)
				h.lines <- l
			}
		}
	}()
	for _, cmd := range []string{"AT+BRSF=20", "AT+CIND=?", "AT+CIND?", "AT+CMER=3,0,0,1", "AT+CLIP=1", "AT+COPS=3,0", "AT+COPS?"} {
		h.send(cmd)
		if _, ok := h.until("OK", 5*time.Second); !ok {
			return fmt.Errorf("hands-free: the phone did not accept %s", cmd)
		}
	}
	log.Printf("hands-free: service level connection established")
	if ring > 0 {
		if _, ok := h.until("RING", ring); !ok {
			return errors.New("hands-free: no incoming call arrived")
		}
		if l, ok := h.until("+CLIP", 5*time.Second); ok {
			log.Printf("hands-free: incoming call %s", strings.TrimPrefix(l, "+CLIP: "))
		}
		h.send("ATA")
		if _, ok := h.until("OK", 5*time.Second); !ok {
			return errors.New("hands-free: answering failed")
		}
		time.Sleep(talk)
		h.send("AT+CLCC")
		h.until("OK", 5*time.Second)
		h.send("AT+CHUP")
		if _, ok := h.until("OK", 5*time.Second); !ok {
			return errors.New("hands-free: hanging up failed")
		}
		log.Printf("hands-free: incoming call answered and ended from the car, %d voice bytes received", voice.Load())
	}
	if dial != "" {
		time.Sleep(2 * time.Second)
		voice.Store(0)
		h.send("ATD" + dial + ";")
		if _, ok := h.until("OK", 5*time.Second); !ok {
			return errors.New("hands-free: dialling failed")
		}
		time.Sleep(talk)
		h.send("AT+CHUP")
		if _, ok := h.until("OK", 5*time.Second); !ok {
			return errors.New("hands-free: hanging up failed")
		}
		log.Printf("hands-free: call to %s placed and ended from the car, %d voice bytes received", dial, voice.Load())
	}
	time.Sleep(time.Second)
	return nil
}

func main() {
	adapter := flag.String("adapter", "hci1", "adapter that plays the car")
	phoneAdapter := flag.String("phone-adapter", "hci0", "local adapter of the phone, to learn its address")
	phone := flag.String("phone", "", "address of the phone")
	steps := flag.String("steps", "agent,pair,phonebook,messages,media,call", "what the car does, in order")
	reply := flag.String("reply", "Sto guidando, ti richiamo", "text sent back to the first inbox message")
	dial := flag.String("dial", "", "number dialled from the car after the incoming call")
	ring := flag.Duration("ring", 60*time.Second, "how long to wait for an incoming call")
	talk := flag.Duration("talk", 5*time.Second, "how long each call lasts")
	wait := flag.Duration("wait", 30*time.Second, "how long to wait for a new message")
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	log.SetPrefix("car: ")

	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		log.Fatal(err)
	}
	c := &car{bus: bus, phone: *phone}
	if c.local, err = bt.AdapterAddress(bus, *adapter); err != nil {
		log.Fatal(err)
	}
	if c.phone == "" {
		if c.phone, err = bt.AdapterAddress(bus, *phoneAdapter); err != nil {
			log.Fatal(err)
		}
	}
	c.dev = bt.DevicePath(*adapter, c.phone)
	failed := false
	for _, step := range strings.Split(*steps, ",") {
		var err error
		switch step {
		case "agent":
			err = bt.AcceptEveryPairing(bus, "/carkit/agent")
		case "pair":
			for _, name := range []string{*adapter, *phoneAdapter} {
				bt.MakeVisible(bus, name)
			}
			if _, err = bt.Pair(bus, *adapter, c.phone); err == nil {
				log.Printf("paired with phone %s", c.phone)
			}
		case "phonebook":
			err = c.phoneBook()
		case "messages":
			err = c.messages(*reply, *wait)
		case "media":
			err = c.media()
		case "call":
			err = c.call(*dial, *ring, *talk)
		default:
			err = fmt.Errorf("unknown step %q", step)
		}
		if err != nil {
			failed = true
			log.Printf("%s failed: %v", step, err)
		}
	}
	if failed {
		os.Exit(1)
	}
}
