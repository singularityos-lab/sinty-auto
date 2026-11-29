package pbap

import (
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/singularityos-lab/sinty-auto/internal/obex"
)

var Target = []byte{0x79, 0x61, 0x35, 0xf0, 0xf0, 0xc5, 0x11, 0xd8, 0x09, 0x66, 0x08, 0x00, 0x20, 0x0c, 0x9a, 0x66}

const (
	tagOrder      = 0x01
	tagSearch     = 0x02
	tagSearchAttr = 0x03
	tagMaxCount   = 0x04
	tagOffset     = 0x05
	tagFormat     = 0x07
	tagSize       = 0x08
	tagNewMissed  = 0x09
)

var folders = map[string]bool{"pb": true, "ich": true, "och": true, "mch": true, "cch": true}

type Session struct {
	Source Source
	Logf   func(string, ...any)
	path   []string
}

func (s *Session) logf(format string, a ...any) {
	if s.Logf != nil {
		s.Logf(format, a...)
	}
}

func fail(code byte) obex.Response { return obex.Response{Code: code} }

func (s *Session) Handle(r obex.Request) obex.Response {
	switch r.Op {
	case obex.OpSetPath:
		return s.setPath(r)
	case obex.OpGet:
		return s.get(r)
	}
	return fail(obex.NotImplemented)
}

func (s *Session) setPath(r obex.Request) obex.Response {
	if r.Flags&0x01 != 0 {
		if len(s.path) == 0 {
			return fail(obex.NotFound)
		}
		s.path = s.path[:len(s.path)-1]
	}
	name := r.Headers.Text(obex.HdrName)
	if _, has := r.Headers.Find(obex.HdrName); has && name == "" && r.Flags&0x01 == 0 {
		s.path = nil
		return obex.Response{Code: obex.Success}
	}
	if name == "" {
		return obex.Response{Code: obex.Success}
	}
	next := append(append([]string{}, s.path...), name)
	ok := len(next) == 1 && next[0] == "telecom" || len(next) == 2 && next[0] == "telecom" && folders[next[1]]
	if !ok {
		return fail(obex.NotFound)
	}
	s.path = next
	return obex.Response{Code: obex.Success}
}

func (s *Session) folder(name string) (string, bool) {
	parts := append([]string{}, s.path...)
	for _, p := range strings.Split(name, "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 2 && parts[0] == "telecom" && folders[parts[1]] {
		return parts[1], true
	}
	return "", false
}

type entry struct {
	handle int
	name   string
	vcard  func(v30 bool) string
	phones []string
}

func (s *Session) entries(folder string) []entry {
	cards := s.Source.Cards()
	if folder == "pb" {
		out := []entry{{handle: 0, name: ";", vcard: func(v30 bool) string { return Card{}.Encode(v30, "") }}}
		for i, c := range cards {
			c := c
			e := entry{handle: i + 1, name: c.Family + ";" + c.Given, vcard: func(v30 bool) string { return c.Encode(v30, "") }}
			if c.Family == "" && c.Given == "" {
				e.name = c.Label() + ";"
			}
			for _, p := range c.Phones {
				e.phones = append(e.phones, p.Value)
			}
			out = append(out, e)
		}
		return out
	}
	var out []entry
	for _, call := range s.Source.Calls() {
		kind := "DIALED"
		switch {
		case call.Incoming && call.Answered:
			kind = "RECEIVED"
		case call.Incoming:
			kind = "MISSED"
		}
		want := map[string]string{"ich": "RECEIVED", "och": "DIALED", "mch": "MISSED"}[folder]
		if want != "" && want != kind {
			continue
		}
		card := Card{Phones: []Phone{{Value: call.Number}}}
		for _, c := range cards {
			for _, p := range c.Phones {
				if SameNumber(p.Value, call.Number) {
					card.Given, card.Family, card.Full = c.Given, c.Family, c.Full
				}
			}
		}
		stamp := fmt.Sprintf("X-IRMC-CALL-DATETIME;%s:%s\r\n", kind, call.Started.Format("20060102T150405"))
		name := card.Family + ";" + card.Given
		if card.Label() == "" {
			name = call.Number + ";"
		}
		out = append(out, entry{handle: len(out) + 1, name: name, phones: []string{call.Number}, vcard: func(v30 bool) string { return card.Encode(v30, stamp) }})
	}
	return out
}

func window(all []entry, p obex.Params) []entry {
	off := int(p.Uint(tagOffset, 0))
	max := int(p.Uint(tagMaxCount, 65535))
	if off > len(all) {
		off = len(all)
	}
	all = all[off:]
	if max < len(all) {
		all = all[:max]
	}
	return all
}

func (s *Session) sizeOnly(folder string, all []entry) obex.Response {
	w := new(obex.ParamWriter).U16(tagSize, uint16(len(all)))
	if folder == "mch" {
		w.U8(tagNewMissed, 0)
	}
	return obex.Response{Code: obex.Success, Headers: obex.Headers{obex.AppParams(w.Bytes())}}
}

func (s *Session) get(r obex.Request) obex.Response {
	p := obex.ParseParams(r.Headers.Bytes(obex.HdrAppParams))
	name := r.Headers.Text(obex.HdrName)
	v30 := p.Uint(tagFormat, 0) == 1
	switch r.Headers.TypeName() {
	case "x-bt/phonebook":
		folder, ok := s.absolute(name)
		if !ok {
			return fail(obex.NotFound)
		}
		all := s.entries(folder)
		if p.Uint(tagMaxCount, 65535) == 0 {
			return s.sizeOnly(folder, all)
		}
		var b strings.Builder
		for _, e := range window(all, p) {
			b.WriteString(e.vcard(v30))
		}
		s.logf("phone book %s: %d entries sent", folder, len(window(all, p)))
		return obex.Response{Code: obex.Success, Body: []byte(b.String())}
	case "x-bt/vcard-listing":
		folder, ok := s.folder(name)
		if !ok {
			return fail(obex.NotFound)
		}
		all := s.entries(folder)
		if p.Uint(tagMaxCount, 65535) == 0 {
			return s.sizeOnly(folder, all)
		}
		if q := strings.ToLower(string(p[tagSearch])); q != "" {
			byNumber := p.Uint(tagSearchAttr, 0) == 1
			var kept []entry
			for _, e := range all {
				hit := !byNumber && strings.Contains(strings.ToLower(e.name), q)
				for _, n := range e.phones {
					hit = hit || byNumber && strings.Contains(n, q)
				}
				if hit {
					kept = append(kept, e)
				}
			}
			all = kept
		}
		var b strings.Builder
		b.WriteString("<?xml version=\"1.0\"?>\r\n<!DOCTYPE vcard-listing SYSTEM \"vcard-listing.dtd\">\r\n<vCard-listing version=\"1.0\">\r\n")
		for _, e := range window(all, p) {
			fmt.Fprintf(&b, "<card handle=\"%d.vcf\" name=\"%s\"/>\r\n", e.handle, html.EscapeString(e.name))
		}
		b.WriteString("</vCard-listing>\r\n")
		return obex.Response{Code: obex.Success, Body: []byte(b.String())}
	case "x-bt/vcard":
		folder, ok := s.folder("")
		if !ok {
			return fail(obex.NotFound)
		}
		n, err := strconv.Atoi(strings.TrimSuffix(strings.ToLower(name), ".vcf"))
		if err != nil {
			return fail(obex.NotFound)
		}
		for _, e := range s.entries(folder) {
			if e.handle == n {
				return obex.Response{Code: obex.Success, Body: []byte(e.vcard(v30))}
			}
		}
		return fail(obex.NotFound)
	}
	return fail(obex.BadRequest)
}

func (s *Session) absolute(name string) (string, bool) {
	name = strings.TrimSuffix(strings.ToLower(name), ".vcf")
	if rest, ok := strings.CutPrefix(name, "telecom/"); ok && folders[rest] {
		return rest, true
	}
	return "", false
}
