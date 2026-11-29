package pbap

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Phone struct {
	Kind  string
	Value string
}

type Card struct {
	Given  string
	Family string
	Full   string
	Org    string
	Phones []Phone
	Emails []string
}

func (c Card) Label() string {
	if c.Full != "" {
		return c.Full
	}
	return strings.TrimSpace(c.Given + " " + c.Family)
}

type Call struct {
	Number   string
	Incoming bool
	Answered bool
	Started  time.Time
}

type Source interface {
	Cards() []Card
	Calls() []Call
}

type Files struct {
	Contacts string
	CallLog  string
}

func (f Files) Cards() []Card {
	entries, err := os.ReadDir(f.Contacts)
	if err != nil {
		return nil
	}
	var out []Card
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".vcf") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(f.Contacts, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, ParseCards(string(raw))...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Label()) < strings.ToLower(out[j].Label())
	})
	return out
}

func (f Files) Calls() []Call {
	raw, err := os.ReadFile(f.CallLog)
	if err != nil {
		return nil
	}
	var rows []struct {
		Number   string `json:"number"`
		Incoming bool   `json:"incoming"`
		Answered bool   `json:"answered"`
		Started  int64  `json:"started"`
	}
	if json.Unmarshal(raw, &rows) != nil {
		return nil
	}
	out := make([]Call, 0, len(rows))
	for _, r := range rows {
		if r.Number == "" {
			continue
		}
		out = append(out, Call{Number: r.Number, Incoming: r.Incoming, Answered: r.Answered, Started: time.Unix(r.Started, 0)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out
}

func unfold(text string) []string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if (strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t")) && len(lines) > 0 {
			lines[len(lines)-1] += l[1:]
			continue
		}
		lines = append(lines, l)
	}
	return lines
}

func unescape(s string) string {
	r := strings.NewReplacer(`\n`, " ", `\N`, " ", `\,`, ",", `\;`, ";", `\\`, `\`)
	return r.Replace(s)
}

func splitParts(s string) []string {
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			cur.WriteByte(s[i])
			cur.WriteByte(s[i+1])
			i++
			continue
		}
		if s[i] == ';' {
			parts = append(parts, unescape(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	return append(parts, unescape(cur.String()))
}

func phoneKind(params []string) string {
	kind := ""
	for _, p := range params {
		p = strings.ToUpper(strings.TrimPrefix(strings.ToUpper(p), "TYPE="))
		for _, t := range strings.Split(p, ",") {
			switch t {
			case "CELL", "HOME", "WORK", "FAX":
				if kind == "" || t == "CELL" {
					kind = t
				}
			}
		}
	}
	return kind
}

func ParseCards(text string) []Card {
	var out []Card
	var cur *Card
	for _, line := range unfold(text) {
		i := strings.IndexByte(line, ':')
		if i < 0 {
			continue
		}
		head, value := line[:i], line[i+1:]
		params := strings.Split(head, ";")
		name := strings.ToUpper(params[0])
		if j := strings.LastIndexByte(name, '.'); j >= 0 {
			name = name[j+1:]
		}
		switch name {
		case "BEGIN":
			if strings.EqualFold(value, "VCARD") {
				cur = &Card{}
			}
		case "END":
			if cur != nil && strings.EqualFold(value, "VCARD") {
				out = append(out, *cur)
				cur = nil
			}
		}
		if cur == nil {
			continue
		}
		switch name {
		case "FN":
			cur.Full = unescape(value)
		case "N":
			p := splitParts(value)
			cur.Family = p[0]
			if len(p) > 1 {
				cur.Given = p[1]
			}
		case "ORG":
			cur.Org = splitParts(value)[0]
		case "TEL":
			if v := strings.TrimSpace(value); v != "" {
				cur.Phones = append(cur.Phones, Phone{Kind: phoneKind(params[1:]), Value: v})
			}
		case "EMAIL":
			if v := strings.TrimSpace(value); v != "" {
				cur.Emails = append(cur.Emails, v)
			}
		}
	}
	return out
}

func escape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, ";", `\;`, "\r\n", " ", "\n", " ")
	return r.Replace(s)
}

func (c Card) Encode(v30 bool, extra string) string {
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\r\n")
	if v30 {
		b.WriteString("VERSION:3.0\r\n")
	} else {
		b.WriteString("VERSION:2.1\r\n")
	}
	text := func(prop, value string) {
		if v30 {
			fmt.Fprintf(&b, "%s:%s\r\n", prop, value)
		} else {
			fmt.Fprintf(&b, "%s;CHARSET=UTF-8:%s\r\n", prop, value)
		}
	}
	text("N", escape(c.Family)+";"+escape(c.Given)+";;;")
	text("FN", escape(c.Label()))
	if c.Org != "" {
		text("ORG", escape(c.Org))
	}
	for _, p := range c.Phones {
		switch {
		case p.Kind == "":
			fmt.Fprintf(&b, "TEL:%s\r\n", p.Value)
		case v30:
			fmt.Fprintf(&b, "TEL;TYPE=%s:%s\r\n", p.Kind, p.Value)
		default:
			fmt.Fprintf(&b, "TEL;%s:%s\r\n", p.Kind, p.Value)
		}
	}
	for _, e := range c.Emails {
		if v30 {
			fmt.Fprintf(&b, "EMAIL;TYPE=INTERNET:%s\r\n", e)
		} else {
			fmt.Fprintf(&b, "EMAIL;INTERNET:%s\r\n", e)
		}
	}
	b.WriteString(extra)
	b.WriteString("END:VCARD\r\n")
	return b.String()
}

func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func SameNumber(a, b string) bool {
	a, b = digits(a), digits(b)
	if a == "" || b == "" {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) < 7 {
		return a == b
	}
	return strings.HasSuffix(b, a)
}
