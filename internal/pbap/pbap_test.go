package pbap

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/singularityos-lab/sinty-auto/internal/obex"
)

func fixture(t *testing.T) Files {
	dir := t.TempDir()
	cards := filepath.Join(dir, "contacts")
	os.MkdirAll(cards, 0o700)
	os.WriteFile(filepath.Join(cards, "a.vcf"), []byte("BEGIN:VCARD\r\nVERSION:3.0\r\nN:Rossi;Giulia;;;\r\nFN:Giulia Rossi\r\nTEL;TYPE=CELL:+39 333 123 4567\r\nEMAIL;TYPE=INTERNET:giulia@example.org\r\nORG:Officina\\; Rossi\r\nEND:VCARD\r\n"), 0o600)
	os.WriteFile(filepath.Join(cards, "b.vcf"), []byte("BEGIN:VCARD\nVERSION:3.0\nN:Bianchi;Luca\nFN:Luca\n  Bianchi\nitem1.TEL;TYPE=WORK,VOICE:0212345678\nEND:VCARD\n"), 0o600)
	log := filepath.Join(dir, "calls.json")
	os.WriteFile(log, []byte(`[{"number":"3331234567","incoming":true,"answered":false,"started":1795900000},{"number":"0212345678","incoming":false,"answered":true,"started":1795800000},{"number":"+44123","incoming":true,"answered":true,"started":1795700000}]`), 0o600)
	return Files{Contacts: cards, CallLog: log}
}

func client(t *testing.T, src Source) *obex.Client {
	a, b := net.Pipe()
	go obex.Serve(b, Target, &Session{Source: src})
	c, err := obex.Dial(a, Target)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPhoneBook(t *testing.T) {
	c := client(t, fixture(t))
	_, body, err := c.Get(obex.Headers{obex.Name("telecom/pb.vcf"), obex.Type("x-bt/phonebook")})
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Count(text, "BEGIN:VCARD") != 3 || !strings.Contains(text, "VERSION:2.1") {
		t.Fatalf("phone book:\n%s", text)
	}
	for _, want := range []string{"N;CHARSET=UTF-8:Rossi;Giulia;;;", "TEL;CELL:+39 333 123 4567", "FN;CHARSET=UTF-8:Luca Bianchi", "TEL;WORK:0212345678", `ORG;CHARSET=UTF-8:Officina\; Rossi`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	p3 := new(obex.ParamWriter).U8(tagFormat, 1).U16(tagMaxCount, 1).U16(tagOffset, 1)
	_, body, err = c.Get(obex.Headers{obex.Name("telecom/pb.vcf"), obex.Type("x-bt/phonebook"), obex.AppParams(p3.Bytes())})
	if err != nil {
		t.Fatal(err)
	}
	if text := string(body); strings.Count(text, "BEGIN:VCARD") != 1 || !strings.Contains(text, "VERSION:3.0") || !strings.Contains(text, "TEL;TYPE=CELL:") {
		t.Fatalf("window:\n%s", text)
	}
	size := new(obex.ParamWriter).U16(tagMaxCount, 0)
	hs, body, err := c.Get(obex.Headers{obex.Name("telecom/pb.vcf"), obex.Type("x-bt/phonebook"), obex.AppParams(size.Bytes())})
	if err != nil || len(body) != 0 || obex.ParseParams(hs.Bytes(obex.HdrAppParams)).Uint(tagSize, 0) != 3 {
		t.Fatalf("size query: %v %q %v", err, body, hs)
	}
	if _, _, err := c.Get(obex.Headers{obex.Name("SIM1/telecom/pb.vcf"), obex.Type("x-bt/phonebook")}); err != (obex.StatusError{Code: obex.NotFound}) {
		t.Fatalf("SIM phone book: %v", err)
	}
}

func TestCallHistoryNamesKnownNumbers(t *testing.T) {
	c := client(t, fixture(t))
	get := func(name string) string {
		_, body, err := c.Get(obex.Headers{obex.Name(name), obex.Type("x-bt/phonebook")})
		if err != nil {
			t.Fatal(name, err)
		}
		return string(body)
	}
	missed := get("telecom/mch.vcf")
	if strings.Count(missed, "BEGIN:VCARD") != 1 || !strings.Contains(missed, "Giulia Rossi") || !strings.Contains(missed, "X-IRMC-CALL-DATETIME;MISSED:") {
		t.Fatalf("missed calls:\n%s", missed)
	}
	if all := get("telecom/cch.vcf"); strings.Count(all, "BEGIN:VCARD") != 3 || !strings.Contains(all, "X-IRMC-CALL-DATETIME;DIALED:") || !strings.Contains(all, "X-IRMC-CALL-DATETIME;RECEIVED:") {
		t.Fatalf("combined history:\n%s", all)
	}
}

func TestListingAndEntries(t *testing.T) {
	c := client(t, fixture(t))
	if err := c.SetPath("telecom", false); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPath("sim", false); err == nil {
		t.Fatal("an unknown folder was entered")
	}
	if err := c.SetPath("pb", false); err != nil {
		t.Fatal(err)
	}
	_, body, err := c.Get(obex.Headers{obex.Name(""), obex.Type("x-bt/vcard-listing")})
	if err != nil {
		t.Fatal(err)
	}
	if text := string(body); !strings.Contains(text, `<card handle="1.vcf" name="Rossi;Giulia"/>`) || !strings.Contains(text, `<card handle="2.vcf" name="Bianchi;Luca"/>`) {
		t.Fatalf("listing:\n%s", text)
	}
	q := new(obex.ParamWriter).U8(tagSearchAttr, 1).Put(tagSearch, []byte("0212"))
	_, body, err = c.Get(obex.Headers{obex.Name(""), obex.Type("x-bt/vcard-listing"), obex.AppParams(q.Bytes())})
	if err != nil || strings.Count(string(body), "<card ") != 1 || !strings.Contains(string(body), "Bianchi") {
		t.Fatalf("search by number: %v\n%s", err, body)
	}
	_, body, err = c.Get(obex.Headers{obex.Name("2.vcf"), obex.Type("x-bt/vcard")})
	if err != nil || !strings.Contains(string(body), "Luca Bianchi") {
		t.Fatalf("entry: %v\n%s", err, body)
	}
	if _, _, err := c.Get(obex.Headers{obex.Name("9.vcf"), obex.Type("x-bt/vcard")}); err == nil {
		t.Fatal("a missing entry was served")
	}
	if err := c.SetPath("", true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPath("cch", false); err != nil {
		t.Fatal(err)
	}
}

func TestSameNumber(t *testing.T) {
	if !SameNumber("+39 333 123 4567", "3331234567") || SameNumber("112", "3331234112") || SameNumber("", "") {
		t.Fatal("number matching")
	}
}
