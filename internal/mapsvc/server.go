package mapsvc

import (
	"fmt"
	"html"
	"strings"
	"sync"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/obex"
)

var (
	Target       = []byte{0xbb, 0x58, 0x2b, 0x40, 0x42, 0x0c, 0x11, 0xdb, 0xb0, 0xde, 0x08, 0x00, 0x20, 0x0c, 0x9a, 0x66}
	NotifyTarget = []byte{0xbb, 0x58, 0x2b, 0x41, 0x42, 0x0c, 0x11, 0xdb, 0xb0, 0xde, 0x08, 0x00, 0x20, 0x0c, 0x9a, 0x66}
)

const (
	tagMaxCount     = 0x01
	tagOffset       = 0x02
	tagNewMessage   = 0x0d
	tagNotify       = 0x0e
	tagInstance     = 0x0f
	tagListingSize  = 0x12
	tagSubjectLen   = 0x13
	tagStatusKind   = 0x17
	tagStatusValue  = 0x18
	tagTime         = 0x19
	subjectFallback = 40
)

type Message struct {
	ID       string
	Number   string
	Text     string
	Time     time.Time
	Incoming bool
	Read     bool
}

type Store interface {
	Messages() []Message
	Send(number, text string) (string, error)
	SetRead(id string, read bool)
	Delete(id string) error
}

type Handles struct {
	mu   sync.Mutex
	byID map[string]uint64
	ids  map[uint64]string
	next uint64
}

func (h *Handles) For(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.byID == nil {
		h.byID, h.ids = map[string]uint64{}, map[uint64]string{}
	}
	n, ok := h.byID[id]
	if !ok {
		h.next++
		n = h.next
		h.byID[id], h.ids[n] = n, id
	}
	return fmt.Sprintf("%016X", n)
}

func (h *Handles) Lookup(handle string) (string, bool) {
	var n uint64
	if _, err := fmt.Sscanf(handle, "%X", &n); err != nil {
		return "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	id, ok := h.ids[n]
	return id, ok
}

type Session struct {
	Store    Store
	Handles  *Handles
	Logf     func(string, ...any)
	OnNotify func(on bool)
	path     []string
}

func (s *Session) logf(format string, a ...any) {
	if s.Logf != nil {
		s.Logf(format, a...)
	}
}

func fail(code byte) obex.Response { return obex.Response{Code: code} }

var boxes = []string{"inbox", "outbox", "sent", "deleted", "draft"}

func isBox(name string) bool {
	for _, b := range boxes {
		if b == name {
			return true
		}
	}
	return false
}

func (s *Session) Handle(r obex.Request) obex.Response {
	switch r.Op {
	case obex.OpSetPath:
		return s.setPath(r)
	case obex.OpGet:
		return s.get(r)
	case obex.OpPut:
		return s.put(r)
	}
	return fail(obex.NotImplemented)
}

func valid(path []string) bool {
	want := []string{"telecom", "msg"}
	for i, p := range path {
		switch {
		case i < 2 && p != want[i]:
			return false
		case i == 2 && !isBox(p):
			return false
		case i > 2:
			return false
		}
	}
	return true
}

func (s *Session) setPath(r obex.Request) obex.Response {
	next := append([]string{}, s.path...)
	if r.Flags&0x01 != 0 {
		if len(next) == 0 {
			return fail(obex.NotFound)
		}
		next = next[:len(next)-1]
	}
	name := strings.ToLower(r.Headers.Text(obex.HdrName))
	if _, has := r.Headers.Find(obex.HdrName); has && name == "" && r.Flags&0x01 == 0 {
		next = nil
	}
	if name != "" {
		next = append(next, name)
	}
	if !valid(next) {
		return fail(obex.NotFound)
	}
	s.path = next
	return obex.Response{Code: obex.Success}
}

func (s *Session) box(name string) (string, bool) {
	parts := append([]string{}, s.path...)
	for _, p := range strings.Split(strings.ToLower(name), "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 3 && valid(parts) {
		return parts[2], true
	}
	return "", false
}

func (s *Session) in(box string) []Message {
	var out []Message
	for _, m := range s.Store.Messages() {
		if box == "inbox" && m.Incoming || box == "sent" && !m.Incoming {
			out = append(out, m)
		}
	}
	return out
}

func stamp(t time.Time) string { return t.Local().Format("20060102T150405") }

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func clip(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func (s *Session) get(r obex.Request) obex.Response {
	p := obex.ParseParams(r.Headers.Bytes(obex.HdrAppParams))
	name := r.Headers.Text(obex.HdrName)
	switch r.Headers.TypeName() {
	case "x-obex/folder-listing":
		var names []string
		switch len(s.path) {
		case 0:
			names = []string{"telecom"}
		case 1:
			names = []string{"msg"}
		case 2:
			names = boxes
		}
		var b strings.Builder
		b.WriteString("<?xml version=\"1.0\"?>\r\n<!DOCTYPE folder-listing SYSTEM \"obex-folder-listing.dtd\">\r\n<folder-listing version=\"1.0\">\r\n")
		for _, n := range names {
			fmt.Fprintf(&b, "<folder name=\"%s\"/>\r\n", n)
		}
		b.WriteString("</folder-listing>\r\n")
		return obex.Response{Code: obex.Success, Body: []byte(b.String())}
	case "x-bt/MAP-msg-listing":
		box, ok := s.box(name)
		if !ok {
			return fail(obex.NotFound)
		}
		all := s.in(box)
		unread := byte(0)
		for _, m := range all {
			if m.Incoming && !m.Read {
				unread = 1
			}
		}
		w := new(obex.ParamWriter).U8(tagNewMessage, unread).Put(tagTime, []byte(stamp(time.Now()))).U16(tagListingSize, uint16(len(all)))
		hs := obex.Headers{obex.AppParams(w.Bytes())}
		max := int(p.Uint(tagMaxCount, 1024))
		if max == 0 {
			return obex.Response{Code: obex.Success, Headers: hs}
		}
		off := int(p.Uint(tagOffset, 0))
		if off > len(all) {
			off = len(all)
		}
		all = all[off:]
		if max < len(all) {
			all = all[:max]
		}
		subject := int(p.Uint(tagSubjectLen, subjectFallback))
		var b strings.Builder
		b.WriteString("<?xml version=\"1.0\"?>\r\n<MAP-msg-listing version=\"1.0\">\r\n")
		for _, m := range all {
			from, to := m.Number, ""
			if !m.Incoming {
				from, to = "", m.Number
			}
			fmt.Fprintf(&b, "<msg handle=\"%s\" subject=\"%s\" datetime=\"%s\" sender_addressing=\"%s\" recipient_addressing=\"%s\" type=\"SMS_GSM\" size=\"%d\" text=\"yes\" reception_status=\"complete\" attachment_size=\"0\" priority=\"no\" read=\"%s\" sent=\"%s\" protected=\"no\"/>\r\n",
				s.Handles.For(m.ID), html.EscapeString(clip(m.Text, subject)), stamp(m.Time), html.EscapeString(from), html.EscapeString(to), len(m.Text), yes(m.Read || !m.Incoming), yes(!m.Incoming))
		}
		b.WriteString("</MAP-msg-listing>\r\n")
		s.logf("message listing %s: %d messages sent", box, len(all))
		return obex.Response{Code: obex.Success, Headers: hs, Body: []byte(b.String())}
	case "x-bt/message":
		id, ok := s.Handles.Lookup(name)
		if !ok {
			return fail(obex.NotFound)
		}
		for _, m := range s.Store.Messages() {
			if m.ID == id {
				s.Store.SetRead(id, true)
				return obex.Response{Code: obex.Success, Body: []byte(Encode(m))}
			}
		}
		return fail(obex.NotFound)
	}
	return fail(obex.BadRequest)
}

func (s *Session) put(r obex.Request) obex.Response {
	p := obex.ParseParams(r.Headers.Bytes(obex.HdrAppParams))
	name := r.Headers.Text(obex.HdrName)
	switch r.Headers.TypeName() {
	case "x-bt/MAP-NotificationRegistration":
		on := p.Uint(tagNotify, 0) == 1
		s.logf("notifications requested: %v", on)
		if s.OnNotify != nil {
			s.OnNotify(on)
		}
		return obex.Response{Code: obex.Success}
	case "x-bt/messageStatus":
		id, ok := s.Handles.Lookup(name)
		if !ok {
			return fail(obex.NotFound)
		}
		value := p.Uint(tagStatusValue, 0) == 1
		if p.Uint(tagStatusKind, 0) == 0 {
			s.Store.SetRead(id, value)
			return obex.Response{Code: obex.Success}
		}
		if !value {
			return fail(obex.NotImplemented)
		}
		if err := s.Store.Delete(id); err != nil {
			s.logf("delete %s: %v", id, err)
			return fail(obex.ServiceUnavailable)
		}
		return obex.Response{Code: obex.Success}
	case "x-bt/MAP-messageUpdate":
		return obex.Response{Code: obex.Success}
	case "x-bt/message":
		if box, ok := s.box(name); !ok || box != "outbox" {
			return fail(obex.NotAcceptable)
		}
		number, text, err := Decode(string(r.Body))
		if err != nil {
			s.logf("pushed message refused: %v", err)
			return fail(obex.BadRequest)
		}
		id, err := s.Store.Send(number, text)
		if err != nil {
			s.logf("send to %s: %v", number, err)
			return fail(obex.ServiceUnavailable)
		}
		s.logf("message to %s handed to the modem", number)
		return obex.Response{Code: obex.Success, Headers: obex.Headers{obex.Name(s.Handles.For(id))}}
	}
	return fail(obex.BadRequest)
}

func EventReport(kind, handle, box string) []byte {
	return []byte(fmt.Sprintf("<MAP-event-report version=\"1.0\">\r\n<event type=\"%s\" handle=\"%s\" folder=\"telecom/msg/%s\" msg_type=\"SMS_GSM\"/>\r\n</MAP-event-report>\r\n", kind, handle, box))
}

func EventParams() []byte { return new(obex.ParamWriter).U8(tagInstance, 0).Bytes() }
