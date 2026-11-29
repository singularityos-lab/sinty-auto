package obex

import (
	"bytes"
	"net"
	"testing"
)

func TestTransfersLargerThanOnePacket(t *testing.T) {
	a, b := net.Pipe()
	target := []byte("0123456789abcdef")
	big := bytes.Repeat([]byte("vcard"), 40000)
	var pushed []byte
	done := make(chan error, 1)
	go func() {
		done <- Serve(b, target, HandlerFunc(func(r Request) Response {
			switch r.Op {
			case OpGet:
				if r.Headers.TypeName() != "x-bt/phonebook" || r.Headers.Text(HdrName) != "telecom/pb.vcf" {
					return Response{Code: NotFound}
				}
				return Response{Code: Success, Headers: Headers{AppParams([]byte{8, 2, 0, 3})}, Body: big}
			case OpPut:
				pushed = r.Body
				return Response{Code: Success, Headers: Headers{Name("0000000000000007")}}
			case OpSetPath:
				if r.Headers.Text(HdrName) == "missing" {
					return Response{Code: NotFound}
				}
				return Response{Code: Success}
			}
			return Response{Code: NotImplemented}
		}))
	}()
	if _, err := Dial(a, []byte("another service")); err == nil {
		t.Fatal("a connection to the wrong service was accepted")
	}
	c, err := Dial(a, target)
	if err != nil {
		t.Fatal(err)
	}
	hs, body, err := c.Get(Headers{Name("telecom/pb.vcf"), Type("x-bt/phonebook")})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, big) {
		t.Fatalf("body of %d bytes arrived as %d", len(big), len(body))
	}
	if p := ParseParams(hs.Bytes(HdrAppParams)); p.Uint(8, 0) != 3 {
		t.Fatalf("application parameters %v", p)
	}
	if _, _, err := c.Get(Headers{Name("nothing"), Type("x-bt/phonebook")}); err != (StatusError{NotFound}) {
		t.Fatalf("missing object: %v", err)
	}
	out, err := c.Put(Headers{Name("outbox"), Type("x-bt/message")}, big)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pushed, big) || out.Text(HdrName) != "0000000000000007" {
		t.Fatalf("pushed %d bytes, handle %q", len(pushed), out.Text(HdrName))
	}
	if err := c.SetPath("telecom", false); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPath("missing", false); err != (StatusError{NotFound}) {
		t.Fatalf("missing folder: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHeadersRoundTrip(t *testing.T) {
	in := Headers{Name("Città/è"), Type("x-bt/vcard"), Connection(42), {ID: 0x97, Num: 1}, Name("")}
	out, err := decodeHeaders(encodeHeaders(in))
	if err != nil {
		t.Fatal(err)
	}
	if out.Text(HdrName) != "Città/è" || out.TypeName() != "x-bt/vcard" || len(out) != 5 || out[2].Num != 42 || out[3].Num != 1 {
		t.Fatalf("%+v", out)
	}
	if _, err := decodeHeaders([]byte{HdrName, 0, 9, 0}); err == nil {
		t.Fatal("a truncated header was accepted")
	}
}
