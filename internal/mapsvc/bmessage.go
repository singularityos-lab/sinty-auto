package mapsvc

import (
	"errors"
	"fmt"
	"strings"
)

func Encode(m Message) string {
	status, box := "READ", "sent"
	if m.Incoming {
		box = "inbox"
		if !m.Read {
			status = "UNREAD"
		}
	}
	body := "BEGIN:MSG\r\n" + m.Text + "\r\nEND:MSG\r\n"
	card := "BEGIN:VCARD\r\nVERSION:2.1\r\nN:\r\nTEL:" + m.Number + "\r\nEND:VCARD\r\n"
	var b strings.Builder
	fmt.Fprintf(&b, "BEGIN:BMSG\r\nVERSION:1.0\r\nSTATUS:%s\r\nTYPE:SMS_GSM\r\nFOLDER:telecom/msg/%s\r\n", status, box)
	if m.Incoming {
		b.WriteString(card)
	}
	b.WriteString("BEGIN:BENV\r\n")
	if !m.Incoming {
		b.WriteString(card)
	}
	fmt.Fprintf(&b, "BEGIN:BBODY\r\nCHARSET:UTF-8\r\nLENGTH:%d\r\n%sEND:BBODY\r\nEND:BENV\r\nEND:BMSG\r\n", len(body), body)
	return b.String()
}

func Decode(raw string) (number, text string, err error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	env := strings.Index(raw, "BEGIN:BENV")
	if env < 0 {
		return "", "", errors.New("the message has no envelope")
	}
	tel := func(part string) string {
		for _, line := range strings.Split(part, "\n") {
			if head, value, ok := strings.Cut(line, ":"); ok && strings.HasPrefix(strings.ToUpper(head), "TEL") {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}
	if number = tel(raw[env:]); number == "" {
		number = tel(raw[:env])
	}
	start := strings.Index(raw, "BEGIN:MSG\n")
	end := strings.LastIndex(raw, "\nEND:MSG")
	if number == "" || start < 0 || end < start+len("BEGIN:MSG") {
		return "", "", errors.New("the message has no recipient or no text")
	}
	if end > start+len("BEGIN:MSG") {
		text = raw[start+len("BEGIN:MSG\n") : end]
	}
	if text == "" {
		return "", "", errors.New("the message is empty")
	}
	return number, text, nil
}
