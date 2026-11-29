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
