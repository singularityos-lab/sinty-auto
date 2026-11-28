package wireless

import (
	"bytes"
	"testing"
)

func TestFraming(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, MsgInfoResponse, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if got := buf.Bytes(); !bytes.Equal(got, []byte{0, 3, 0, 3, 'a', 'b', 'c'}) {
		t.Fatalf("frame %x", got)
	}
	m, err := Read(&buf)
	if err != nil || m.ID != MsgInfoResponse || string(m.Body) != "abc" {
		t.Fatalf("read %v %v", m, err)
	}
	if err := Write(&buf, 1, make([]byte, 0x10000)); err == nil {
		t.Fatal("oversized message accepted")
	}
}

func TestAddress(t *testing.T) {
	a, err := bdaddr("00:AA:01:02:03:04")
	if err != nil || a != [6]byte{0x00, 0xaa, 0x01, 0x02, 0x03, 0x04} {
		t.Fatalf("%x %v", a, err)
	}
	if r := reversed(a); r != [6]byte{0x04, 0x03, 0x02, 0x01, 0xaa, 0x00} {
		t.Fatalf("reversed %x", r)
	}
	if _, err := bdaddr("nope"); err == nil {
		t.Fatal("bad address accepted")
	}
	if len(serviceUUID()) != 16 {
		t.Fatal("service uuid")
	}
}
