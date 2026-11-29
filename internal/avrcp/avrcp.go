package avrcp

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	bluez     = "org.bluez"
	mprisPre  = "org.mpris.MediaPlayer2."
	mprisObj  = "/org/mpris/MediaPlayer2"
	playerIf  = "org.mpris.MediaPlayer2.Player"
	propsIf   = "org.freedesktop.DBus.Properties"
	localPath = dbus.ObjectPath("/dev/sinty/auto/player")
)

var forwarded = []string{"xesam:title", "xesam:artist", "xesam:album", "xesam:genre", "mpris:length", "xesam:trackNumber"}

type Bridge struct {
	Logf func(string, ...any)

	mu       sync.Mutex
	session  *dbus.Conn
	system   *dbus.Conn
	props    *prop.Properties
	players  map[string]map[string]dbus.Variant
	current  string
	status   string
	track    string
	only     string
	adapters map[dbus.ObjectPath]bool
}

func (b *Bridge) logf(format string, a ...any) {
	if b.Logf != nil {
		b.Logf(format, a...)
	}
}

type remote struct{ b *Bridge }

func (r remote) call(method string) *dbus.Error {
	r.b.mu.Lock()
	name := r.b.current
	r.b.mu.Unlock()
	r.b.logf("car asked to %s", strings.ToLower(method))
	if name == "" {
		return nil
	}
	if err := r.b.session.Object(name, mprisObj).Call(playerIf+"."+method, 0).Err; err != nil {
		r.b.logf("%s on %s: %v", method, name, err)
	}
	return nil
}

func (r remote) Play() *dbus.Error      { return r.call("Play") }
func (r remote) Pause() *dbus.Error     { return r.call("Pause") }
func (r remote) PlayPause() *dbus.Error { return r.call("PlayPause") }
func (r remote) Stop() *dbus.Error      { return r.call("Stop") }
func (r remote) Next() *dbus.Error      { return r.call("Next") }
func (r remote) Previous() *dbus.Error  { return r.call("Previous") }

func Start(session, system *dbus.Conn, adapter string, logf func(string, ...any)) (*Bridge, error) {
	b := &Bridge{Logf: logf, only: adapter, status: "Stopped", track: fmt.Sprint(map[string]dbus.Variant{}), session: session, system: system, players: map[string]map[string]dbus.Variant{}, adapters: map[dbus.ObjectPath]bool{}}
	if err := system.Export(remote{b}, localPath, playerIf); err != nil {
		return nil, err
	}
	props, err := prop.Export(system, localPath, prop.Map{playerIf: {
		"PlaybackStatus": {Value: "Stopped", Emit: prop.EmitTrue},
		"Metadata":       {Value: map[string]dbus.Variant{}, Emit: prop.EmitTrue},
		"Position":       {Value: int64(0), Emit: prop.EmitFalse},
		"CanControl":     {Value: true, Emit: prop.EmitTrue},
		"CanPlay":        {Value: true, Emit: prop.EmitTrue},
		"CanPause":       {Value: true, Emit: prop.EmitTrue},
		"CanGoNext":      {Value: true, Emit: prop.EmitTrue},
		"CanGoPrevious":  {Value: true, Emit: prop.EmitTrue},
	}})
	if err != nil {
		return nil, err
	}
	b.props = props
	sessionSig := make(chan *dbus.Signal, 32)
	session.AddMatchSignal(dbus.WithMatchInterface(propsIf), dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchObjectPath(mprisObj))
	session.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg0Namespace("org.mpris.MediaPlayer2"))
	session.Signal(sessionSig)
	systemSig := make(chan *dbus.Signal, 32)
	system.AddMatchSignal(dbus.WithMatchSender(bluez), dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"), dbus.WithMatchMember("InterfacesAdded"))
	system.Signal(systemSig)
	b.reload()
	b.register()
	go func() {
		for {
			select {
			case s, ok := <-sessionSig:
				if !ok {
					return
				}
				if s.Name == "org.freedesktop.DBus.NameOwnerChanged" || len(s.Body) > 0 && s.Body[0] == playerIf {
					b.reload()
				}
			case s, ok := <-systemSig:
				if !ok {
					return
				}
				if s.Name == "org.freedesktop.DBus.ObjectManager.InterfacesAdded" {
					b.register()
				}
			}
		}
	}()
	return b, nil
}

func (b *Bridge) register() {
	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}
	if err := b.system.Object(bluez, "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs); err != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for path, ifs := range objs {
		if _, ok := ifs["org.bluez.Media1"]; !ok || b.adapters[path] {
			continue
		}
		if b.only != "" && path != dbus.ObjectPath("/org/bluez/"+b.only) {
			continue
		}
		initial := map[string]dbus.Variant{}
		for _, k := range []string{"PlaybackStatus", "Metadata", "Position", "CanControl", "CanPlay", "CanPause", "CanGoNext", "CanGoPrevious"} {
			if v, err := b.props.Get(playerIf, k); err == nil {
				initial[k] = v
			}
		}
		if err := b.system.Object(bluez, path).Call("org.bluez.Media1.RegisterPlayer", 0, localPath, initial).Err; err != nil {
			b.logf("media player on %s: %v", path, err)
			continue
		}
		b.adapters[path] = true
		b.logf("media controls offered on %s", path)
	}
}

func (b *Bridge) reload() {
	var names []string
	if err := b.session.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
		return
	}
	found := map[string]map[string]dbus.Variant{}
	for _, n := range names {
		if !strings.HasPrefix(n, mprisPre) {
			continue
		}
		var all map[string]dbus.Variant
		if err := b.session.Object(n, mprisObj).Call(propsIf+".GetAll", 0, playerIf).Store(&all); err == nil {
			found[n] = all
		}
	}
	b.mu.Lock()
	b.players = found
	b.current = pick(found, b.current)
	status, meta, pos := "Stopped", map[string]dbus.Variant{}, int64(0)
	if p, ok := found[b.current]; ok {
		if s, ok := p["PlaybackStatus"].Value().(string); ok {
			status = s
		}
		if m, ok := p["Metadata"].Value().(map[string]dbus.Variant); ok {
			for _, k := range forwarded {
				if v, ok := m[k]; ok {
					meta[k] = v
				}
			}
		}
		switch v := p["Position"].Value().(type) {
		case int64:
			pos = v
		case uint64:
			pos = int64(v)
		}
	}
	title, _ := meta["xesam:title"].Value().(string)
	track := fmt.Sprint(meta)
	statusChanged, trackChanged := status != b.status, track != b.track
	b.status, b.track = status, track
	b.mu.Unlock()
	if !statusChanged && !trackChanged {
		return
	}
	b.logf("%s: %q", strings.ToLower(status), title)
	b.props.SetMust(playerIf, "Position", pos)
	if trackChanged {
		b.props.SetMust(playerIf, "Metadata", meta)
	}
	if statusChanged {
		b.props.SetMust(playerIf, "PlaybackStatus", status)
	}
}

func pick(found map[string]map[string]dbus.Variant, current string) string {
	names := make([]string, 0, len(found))
	for n := range found {
		names = append(names, n)
	}
	sort.Strings(names)
	playing := func(n string) bool {
		s, _ := found[n]["PlaybackStatus"].Value().(string)
		return s == "Playing"
	}
	if _, ok := found[current]; ok && playing(current) {
		return current
	}
	for _, n := range names {
		if playing(n) {
			return n
		}
	}
	if _, ok := found[current]; ok {
		return current
	}
	if len(names) > 0 {
		return names[0]
	}
	return ""
}
