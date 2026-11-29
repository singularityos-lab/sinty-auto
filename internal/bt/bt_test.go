package bt

import "testing"

func TestAddress(t *testing.T) {
	a, err := Address("00:AA:01:02:03:04")
	if err != nil {
		t.Fatal(err)
	}
	if r := reversed(a); r != [6]byte{0x04, 0x03, 0x02, 0x01, 0xaa, 0x00} {
		t.Fatalf("reversed address %x", r)
	}
	if _, err := Address("nope"); err == nil {
		t.Fatal("a malformed address was accepted")
	}
	if len(UUID("4de17a00-52cb-11e6-bdf4-0800200c9a66")) != 16 {
		t.Fatal("a 128 bit identifier must decode to 16 bytes")
	}
}
