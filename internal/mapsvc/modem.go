package mapsvc

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	mmName      = "org.freedesktop.ModemManager1"
	mmRoot      = "/org/freedesktop/ModemManager1"
	mmMessaging = "org.freedesktop.ModemManager1.Modem.Messaging"
	mmSms       = "org.freedesktop.ModemManager1.Sms"
	pduDeliver  = 1
	stateRecv   = 3
)

type Modem struct {
	conn  *dbus.Conn
	state string

	mu   sync.Mutex
	read map[string]bool
}

func NewModem(conn *dbus.Conn, stateDir string) *Modem {
	m := &Modem{conn: conn, state: filepath.Join(stateDir, "read-messages.json"), read: map[string]bool{}}
	if raw, err := os.ReadFile(m.state); err == nil {
		var ids []string
		if json.Unmarshal(raw, &ids) == nil {
			for _, id := range ids {
				m.read[id] = true
			}
		}
	}
	return m
}

func (m *Modem) modem() (dbus.ObjectPath, bool) {
	objs := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{}
	if err := m.conn.Object(mmName, mmRoot).Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs); err != nil {
		return "", false
	}
	var paths []string
	for p, ifs := range objs {
		if _, ok := ifs[mmMessaging]; ok {
			paths = append(paths, string(p))
		}
	}
	if len(paths) == 0 {
		return "", false
	}
	sort.Strings(paths)
	return dbus.ObjectPath(paths[0]), true
}

func (m *Modem) load(path dbus.ObjectPath) (Message, bool) {
	var all map[string]dbus.Variant
	if err := m.conn.Object(mmName, path).Call("org.freedesktop.DBus.Properties.GetAll", 0, mmSms).Store(&all); err != nil {
		return Message{}, false
	}
	msg := Message{ID: string(path)}
	msg.Number, _ = all["Number"].Value().(string)
	msg.Text, _ = all["Text"].Value().(string)
	if pdu, _ := all["PduType"].Value().(uint32); pdu == pduDeliver {
		msg.Incoming = true
	} else if st, _ := all["State"].Value().(uint32); st == stateRecv {
		msg.Incoming = true
	}
	if ts, _ := all["Timestamp"].Value().(string); ts != "" {
		msg.Time, _ = time.Parse(time.RFC3339, ts)
	}
	m.mu.Lock()
	msg.Read = m.read[msg.ID]
	m.mu.Unlock()
	return msg, msg.Number != ""
}

func (m *Modem) Messages() []Message {
	modem, ok := m.modem()
	if !ok {
		return nil
	}
	var paths []dbus.ObjectPath
	if err := m.conn.Object(mmName, modem).Call(mmMessaging+".List", 0).Store(&paths); err != nil {
		return nil
	}
	var out []Message
	for _, p := range paths {
		if msg, ok := m.load(p); ok {
			out = append(out, msg)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

func (m *Modem) Send(number, text string) (string, error) {
	modem, ok := m.modem()
	if !ok {
		return "", errors.New("no modem can send messages")
	}
	var path dbus.ObjectPath
	props := map[string]dbus.Variant{"number": dbus.MakeVariant(number), "text": dbus.MakeVariant(text)}
	if err := m.conn.Object(mmName, modem).Call(mmMessaging+".Create", 0, props).Store(&path); err != nil {
		return "", err
	}
	if err := m.conn.Object(mmName, path).Call(mmSms+".Send", 0).Err; err != nil {
		return "", err
	}
	return string(path), nil
}

func (m *Modem) SetRead(id string, read bool) {
	m.mu.Lock()
	if m.read[id] == read {
		m.mu.Unlock()
		return
	}
	if read {
		m.read[id] = true
	} else {
		delete(m.read, id)
	}
	ids := make([]string, 0, len(m.read))
	for k := range m.read {
		ids = append(ids, k)
	}
	m.mu.Unlock()
	sort.Strings(ids)
	raw, _ := json.Marshal(ids)
	os.MkdirAll(filepath.Dir(m.state), 0o700)
	os.WriteFile(m.state, raw, 0o600)
}

func (m *Modem) Delete(id string) error {
	modem, ok := m.modem()
	if !ok {
		return errors.New("no modem holds messages")
	}
	return m.conn.Object(mmName, modem).Call(mmMessaging+".Delete", 0, dbus.ObjectPath(id)).Err
}

func (m *Modem) Arrivals() <-chan Message {
	out := make(chan Message, 8)
	sig := make(chan *dbus.Signal, 16)
	m.conn.AddMatchSignal(dbus.WithMatchSender(mmName), dbus.WithMatchInterface(mmMessaging), dbus.WithMatchMember("Added"))
	m.conn.Signal(sig)
	go func() {
		for s := range sig {
			if s.Name != mmMessaging+".Added" || len(s.Body) < 2 {
				continue
			}
			path, _ := s.Body[0].(dbus.ObjectPath)
			if received, _ := s.Body[1].(bool); !received {
				continue
			}
			for i := 0; i < 20; i++ {
				if msg, ok := m.load(path); ok && msg.Text != "" {
					select {
					case out <- msg:
					default:
					}
					break
				}
				time.Sleep(250 * time.Millisecond)
			}
		}
	}()
	return out
}
