package feeds

import (
	"log"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/singularityos-lab/sinty-auto/internal/phone"
)

const (
	navName  = "dev.sinty.Navigation1"
	navPath  = "/dev/sinty/Navigation1"
	mprisPre = "org.mpris.MediaPlayer2."
	mprisObj = "/org/mpris/MediaPlayer2"
	player   = "org.mpris.MediaPlayer2.Player"
	mmName   = "org.freedesktop.ModemManager1"
	mmRoot   = "/org/freedesktop/ModemManager1"
	mmCall   = "org.freedesktop.ModemManager1.Call"
	propsIf  = "org.freedesktop.DBus.Properties"
	maxArt   = 256 << 10
)

const (
	turnSlight     = 3
	turnTurn       = 4
	turnUTurn      = 6
	turnRoundabout = 13
	turnStraight   = 14
	turnArrive     = 19
	sideLeft       = 1
	sideRight      = 2
	sideNone       = 3
	unitMeters     = 1
	unitKilometers = 2
	playStopped    = 1
	playPlaying    = 2
	playPaused     = 3
	callActive     = 1
	callHeld       = 2
	callIncoming   = 4
)

type Watcher struct {
	Nav   chan phone.NavUpdate
	Media chan phone.MediaUpdate
	Calls chan phone.CallUpdate

	mu      sync.Mutex
	session *dbus.Conn
	system  *dbus.Conn
	nav     map[string]dbus.Variant
	players map[string]map[string]dbus.Variant
	calls   map[dbus.ObjectPath]map[string]dbus.Variant
	started map[dbus.ObjectPath]time.Time
}

func New() *Watcher {
	return &Watcher{
		Nav:     make(chan phone.NavUpdate, 8),
		Media:   make(chan phone.MediaUpdate, 8),
		Calls:   make(chan phone.CallUpdate, 8),
		nav:     map[string]dbus.Variant{},
		players: map[string]map[string]dbus.Variant{},
		calls:   map[dbus.ObjectPath]map[string]dbus.Variant{},
		started: map[dbus.ObjectPath]time.Time{},
	}
}

func (w *Watcher) Feeds() phone.Feeds {
	return phone.Feeds{Nav: w.Nav, Media: w.Media, Calls: w.Calls}
}

func offer[T any](ch chan T, v T) {
	select {
	case ch <- v:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- v:
		default:
		}
	}
}

func (w *Watcher) Start() error {
	s, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	w.session = s
	s.AddMatchSignal(dbus.WithMatchInterface(propsIf), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchObjectPath(navPath))
	s.AddMatchSignal(dbus.WithMatchInterface(propsIf), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchObjectPath(mprisObj))
	s.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"))
	sig := make(chan *dbus.Signal, 32)
	s.Signal(sig)
	go w.loop(sig)
	if sys, err := dbus.ConnectSystemBus(); err == nil {
		w.system = sys
		sys.AddMatchSignal(dbus.WithMatchSender(mmName))
		ssig := make(chan *dbus.Signal, 32)
		sys.Signal(ssig)
		go w.loop(ssig)
	} else {
		log.Printf("feeds: no system bus, calls are not mirrored: %v", err)
	}
	w.Refresh()
	return nil
}

func (w *Watcher) Refresh() {
	w.loadNav()
	w.loadPlayers()
	w.loadCalls()
	w.pushNav()
	w.pushMedia()
	w.pushCalls()
}

func (w *Watcher) loop(sig chan *dbus.Signal) {
	for s := range sig {
		switch {
		case s.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(s.Body) == 3:
			name, _ := s.Body[0].(string)
			if name == navName {
				w.loadNav()
				w.pushNav()
			} else if strings.HasPrefix(name, mprisPre) {
				w.loadPlayers()
				w.pushMedia()
			}
		case s.Path == navPath && s.Name == propsIf+".PropertiesChanged":
			if ch, ok := s.Body[1].(map[string]dbus.Variant); ok {
				w.mu.Lock()
				for k, v := range ch {
					w.nav[k] = v
				}
				w.mu.Unlock()
				w.pushNav()
			}
		case s.Path == mprisObj && s.Name == propsIf+".PropertiesChanged":
			w.loadPlayers()
			w.pushMedia()
		case strings.HasPrefix(string(s.Path), mmRoot):
			w.loadCalls()
			w.pushCalls()
		}
	}
}

func (w *Watcher) loadNav() {
	props := map[string]dbus.Variant{}
	w.session.Object(navName, navPath).Call(propsIf+".GetAll", 0, navName).Store(&props)
	w.mu.Lock()
	w.nav = props
	w.mu.Unlock()
}

func str(m map[string]dbus.Variant, k string) string {
	if v, ok := m[k]; ok {
		if s, ok := v.Value().(string); ok {
			return s
		}
	}
	return ""
}

func num(m map[string]dbus.Variant, k string) float64 {
	if v, ok := m[k]; ok {
		switch x := v.Value().(type) {
		case float64:
			return x
		case int64:
			return float64(x)
		case uint64:
			return float64(x)
		case int32:
			return float64(x)
		case uint32:
			return float64(x)
		}
	}
	return 0
}

func flag(m map[string]dbus.Variant, k string) bool {
	if v, ok := m[k]; ok {
		b, _ := v.Value().(bool)
		return b
	}
	return false
}

func maneuver(name string) (event, side int) {
	switch name {
	case "turn-left":
		return turnTurn, sideLeft
	case "turn-right":
		return turnTurn, sideRight
	case "slight-left":
		return turnSlight, sideLeft
	case "slight-right":
		return turnSlight, sideRight
	case "u-turn":
		return turnUTurn, sideNone
	case "roundabout":
		return turnRoundabout, sideNone
	case "arrive":
		return turnArrive, sideNone
	}
	return turnStraight, sideNone
}

func (w *Watcher) pushNav() {
	w.mu.Lock()
	n := w.nav
	w.mu.Unlock()
	active := flag(n, "Active")
	u := phone.NavUpdate{Active: &active}
	if active {
		ev, side := maneuver(str(n, "Maneuver"))
		road := str(n, "Street")
		if road == "" {
			road = str(n, "Instruction")
		}
		u.Turn = &phone.NavTurn{Road: road, Side: side, Event: ev}
		m := num(n, "ManeuverDistance")
		d := &phone.NavDistance{Meters: int(m)}
		if m < 1000 {
			d.Display, d.Unit = int(m*1000), unitMeters
		} else {
			d.Display, d.Unit = int(m), unitKilometers
		}
		u.Distance = d
	}
	offer(w.Nav, u)
}

func (w *Watcher) loadPlayers() {
	var names []string
	w.session.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names)
	players := map[string]map[string]dbus.Variant{}
	for _, n := range names {
		if !strings.HasPrefix(n, mprisPre) {
			continue
		}
		props := map[string]dbus.Variant{}
		if err := w.session.Object(n, mprisObj).Call(propsIf+".GetAll", 0, player).Store(&props); err == nil {
			players[n] = props
		}
	}
	w.mu.Lock()
	w.players = players
	w.mu.Unlock()
}

func art(uri string) []byte {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return nil
	}
	st, err := os.Stat(u.Path)
	if err != nil || st.Size() > maxArt {
		return nil
	}
	b, _ := os.ReadFile(u.Path)
	return b
}

func (w *Watcher) pushMedia() {
	w.mu.Lock()
	var names []string
	for n := range w.players {
		names = append(names, n)
	}
	sort.Strings(names)
	var pick map[string]dbus.Variant
	pickName := ""
	for _, n := range names {
		p := w.players[n]
		if pick == nil || (str(p, "PlaybackStatus") == "Playing" && str(pick, "PlaybackStatus") != "Playing") {
			pick, pickName = p, n
		}
	}
	w.mu.Unlock()
	u := phone.MediaUpdate{State: playStopped}
	if pick != nil {
		switch str(pick, "PlaybackStatus") {
		case "Playing":
			u.State = playPlaying
		case "Paused":
			u.State = playPaused
		}
		u.Source = strings.TrimPrefix(pickName, mprisPre)
		u.Position = int(num(pick, "Position") / 1e6)
		if mv, ok := pick["Metadata"]; ok {
			if md, ok := mv.Value().(map[string]dbus.Variant); ok {
				u.Song = str(md, "xesam:title")
				u.Album = str(md, "xesam:album")
				if v, ok := md["xesam:artist"]; ok {
					if a, ok := v.Value().([]string); ok {
						u.Artist = strings.Join(a, ", ")
					}
				}
				u.Duration = int(num(md, "mpris:length") / 1e6)
				u.Art = art(str(md, "mpris:artUrl"))
			}
		}
	}
	offer(w.Media, u)
}

func (w *Watcher) loadCalls() {
	if w.system == nil {
		return
	}
	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}
	if err := w.system.Object(mmName, mmRoot).Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs); err != nil {
		return
	}
	calls := map[dbus.ObjectPath]map[string]dbus.Variant{}
	for path, ifs := range objs {
		if c, ok := ifs[mmCall]; ok {
			calls[path] = c
		}
	}
	w.mu.Lock()
	w.calls = calls
	w.mu.Unlock()
}

func (w *Watcher) pushCalls() {
	w.mu.Lock()
	defer w.mu.Unlock()
	u := phone.CallUpdate{Signal: 4}
	for path, c := range w.calls {
		st := 0
		switch int(num(c, "State")) {
		case 1, 2, 4:
			st = callActive
		case 5:
			st = callHeld
		case 3, 6:
			st = callIncoming
		default:
			delete(w.started, path)
			continue
		}
		if st == callActive {
			if _, ok := w.started[path]; !ok {
				w.started[path] = time.Now()
			}
		}
		dur := 0
		if t, ok := w.started[path]; ok {
			dur = int(time.Since(t).Seconds())
		}
		u.Calls = append(u.Calls, phone.Call{State: st, Duration: dur, Number: str(c, "Number")})
	}
	offer(w.Calls, u)
}
