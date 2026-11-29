package mapsvc

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/obex"
)

type memory struct {
	list []Message
	sent [][2]string
}

func (m *memory) Messages() []Message { return m.list }

func (m *memory) Send(number, text string) (string, error) {
	if number == "000" {
		return "", errors.New("no service")
	}
	m.sent = append(m.sent, [2]string{number, text})
	m.list = append(m.list, Message{ID: "out1", Number: number, Text: text, Time: time.Now()})
	return "out1", nil
}

func (m *memory) SetRead(id string, read bool) {
	for i := range m.list {
		if m.list[i].ID == id {
			m.list[i].Read = read
		}
	}
}

func (m *memory) Delete(id string) error {
	for i := range m.list {
		if m.list[i].ID == id {
			m.list = append(m.list[:i], m.list[i+1:]...)
			return nil
		}
	}
	return errors.New("gone")
}

func TestMessageAccess(t *testing.T) {
	store := &memory{list: []Message{
		{ID: "a", Number: "+393331234567", Text: "Arrivo tra 10 minuti <ok>", Time: time.Unix(1795900000, 0), Incoming: true},
		{ID: "b", Number: "+390212345678", Text: "Va bene", Time: time.Unix(1795900100, 0)},
	}}
	notify := []bool{}
	a, b := net.Pipe()
	go obex.Serve(b, Target, &Session{Store: store, Handles: &Handles{}, OnNotify: func(on bool) { notify = append(notify, on) }})
	c, err := obex.Dial(a, Target)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"telecom", "msg"} {
		if err := c.SetPath(f, false); err != nil {
			t.Fatal(f, err)
		}
	}
	_, body, err := c.Get(obex.Headers{obex.Type("x-obex/folder-listing")})
	if err != nil || !strings.Contains(string(body), `<folder name="inbox"/>`) {
		t.Fatalf("folders: %v\n%s", err, body)
	}
	hs, body, err := c.Get(obex.Headers{obex.Name("inbox"), obex.Type("x-bt/MAP-msg-listing")})
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Count(text, "<msg ") != 1 || !strings.Contains(text, `handle="0000000000000001"`) || !strings.Contains(text, `subject="Arrivo tra 10 minuti &lt;ok&gt;"`) || !strings.Contains(text, `read="no"`) {
		t.Fatalf("listing:\n%s", text)
	}
	p := obex.ParseParams(hs.Bytes(obex.HdrAppParams))
	if p.Uint(tagNewMessage, 0) != 1 || p.Uint(tagListingSize, 0) != 1 {
		t.Fatalf("listing parameters %v", p)
	}
	_, body, err = c.Get(obex.Headers{obex.Name("0000000000000001"), obex.Type("x-bt/message")})
	if err != nil {
		t.Fatal(err)
	}
	if text := string(body); !strings.Contains(text, "STATUS:UNREAD") || !strings.Contains(text, "TEL:+393331234567") || !strings.Contains(text, "BEGIN:MSG\r\nArrivo tra 10 minuti <ok>\r\nEND:MSG") || !strings.Contains(text, "LENGTH:47\r\n") {
		t.Fatalf("message:\n%s", text)
	}
	if !store.list[0].Read {
		t.Fatal("reading a message must mark it read")
	}
	push := "BEGIN:BMSG\r\nVERSION:1.0\r\nSTATUS:UNREAD\r\nTYPE:SMS_GSM\r\nFOLDER:telecom/msg/outbox\r\nBEGIN:BENV\r\nBEGIN:VCARD\r\nVERSION:2.1\r\nN:Luca\r\nTEL:+390212345678\r\nEND:VCARD\r\nBEGIN:BBODY\r\nCHARSET:UTF-8\r\nLENGTH:38\r\nBEGIN:MSG\r\nSto guidando\r\nti richiamo\r\nEND:MSG\r\nEND:BBODY\r\nEND:BENV\r\nEND:BMSG\r\n"
	out, err := c.Put(obex.Headers{obex.Name("outbox"), obex.Type("x-bt/message")}, []byte(push))
	if err != nil {
		t.Fatal(err)
	}
	if len(store.sent) != 1 || store.sent[0] != [2]string{"+390212345678", "Sto guidando\nti richiamo"} || out.Text(obex.HdrName) == "" {
		t.Fatalf("sent %v handle %q", store.sent, out.Text(obex.HdrName))
	}
	if _, err := c.Put(obex.Headers{obex.Name("inbox"), obex.Type("x-bt/message")}, []byte(push)); err == nil {
		t.Fatal("a message was pushed into the inbox")
	}
	if _, err := c.Put(obex.Headers{obex.Name("outbox"), obex.Type("x-bt/message")}, []byte("BEGIN:BMSG\r\nBEGIN:BENV\r\nTEL:1\r\nBEGIN:MSG\r\nEND:MSG\r\n")); err == nil {
		t.Fatal("an empty message was accepted")
	}
	on := new(obex.ParamWriter).U8(tagNotify, 1)
	if _, err := c.Put(obex.Headers{obex.Type("x-bt/MAP-NotificationRegistration"), obex.AppParams(on.Bytes())}, []byte{0x30}); err != nil || len(notify) != 1 || !notify[0] {
		t.Fatalf("notification registration: %v %v", err, notify)
	}
	del := new(obex.ParamWriter).U8(tagStatusKind, 1).U8(tagStatusValue, 1)
	if _, err := c.Put(obex.Headers{obex.Name("0000000000000001"), obex.Type("x-bt/messageStatus"), obex.AppParams(del.Bytes())}, []byte{0x30}); err != nil {
		t.Fatal(err)
	}
	if len(store.list) != 2 || store.list[0].ID != "b" {
		t.Fatalf("after delete: %+v", store.list)
	}
}

func TestEncodeDecode(t *testing.T) {
	for _, incoming := range []bool{false, true} {
		m := Message{ID: "x", Number: "+39333", Text: "Ciao è tardi", Incoming: incoming}
		number, text, err := Decode(Encode(m))
		if err != nil || number != "+39333" || text != "Ciao è tardi" {
			t.Fatalf("incoming=%v: %q %q %v", incoming, number, text, err)
		}
	}
}
