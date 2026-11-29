package trust

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func der(t *testing.T, certPEM []byte) []byte {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("no certificate")
	}
	return block.Bytes
}

func authority(t *testing.T, name string) (*x509.Certificate, []byte, []byte) {
	certPEM, keyPEM, err := NewAuthority(name, 10, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseCert(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	return c, certPEM, keyPEM
}

func issued(t *testing.T, name string, ca *x509.Certificate, caKeyPEM []byte, days int) []byte {
	csr, _, err := NewRequest(name)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ParseKey(caKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	certPEM, err := Issue(csr, ca, key, days)
	if err != nil {
		t.Fatal(err)
	}
	return der(t, certPEM)
}

func status(t *testing.T, err error, want int64) {
	t.Helper()
	if got := Status(err); got != want {
		t.Fatalf("status %d (%v), want %d", got, err, want)
	}
}

func TestOfficialChain(t *testing.T) {
	root, _, rootKey := authority(t, "Sinty Car Root")
	makerCSR, makerKey, err := NewRequest("Radio Maker")
	if err != nil {
		t.Fatal(err)
	}
	maker, err := IssueAuthority(makerCSR, root, mustKey(t, rootKey), 5)
	if err != nil {
		t.Fatal(err)
	}
	makerCert, _ := ParseCert(maker)
	phone := issued(t, "Sinty Phone", makerCert, makerKey, 365)
	other, _, otherKey := authority(t, "Somebody Else")
	stranger := issued(t, "Phone", other, otherKey, 365)
	roots := x509.NewCertPool()
	roots.AddCert(root)
	p := Policy{Mode: Official, Roots: roots}
	status(t, p.Authorize([][]byte{phone, der(t, maker)}), Accepted)
	status(t, p.Authorize([][]byte{phone}), NotSinty)
	status(t, p.Authorize([][]byte{stranger}), NotSinty)
	status(t, p.Authorize(nil), Invalid)
	status(t, p.Authorize([][]byte{[]byte("junk")}), Invalid)
	late := p
	late.Now = func() time.Time { return time.Now().AddDate(2, 0, 0) }
	err = late.Authorize([][]byte{phone, der(t, maker)})
	status(t, err, Invalid)
	var r Refusal
	if !errors.As(err, &r) || r.Detail == "" {
		t.Fatalf("an expired certificate must say when it expired: %v", err)
	}
	status(t, Policy{Mode: Official}.Authorize([][]byte{phone, der(t, maker)}), NotSinty)
}

func mustKey(t *testing.T, keyPEM []byte) *ecdsa.PrivateKey {
	key, err := ParseKey(keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestOpenPairing(t *testing.T) {
	ca, _, caKey := authority(t, "Self")
	phone := issued(t, "Sinty Phone", ca, caKey, 365)
	radio := issued(t, "Radio", ca, caKey, 365)
	path := filepath.Join(t.TempDir(), "paired.json")
	asked := 0
	shown := ""
	p := Policy{Mode: Open, Paired: OpenStore(path), Local: radio, Confirm: func(code, name string) bool {
		asked++
		shown = code
		return name == "Sinty Phone" && asked > 1
	}}
	status(t, p.Authorize([][]byte{phone}), NotPaired)
	status(t, p.Authorize([][]byte{phone}), Accepted)
	if len(shown) != 6 || shown != Code(phone, radio) || shown == Code(phone, phone) {
		t.Fatalf("pairing code %q", shown)
	}
	status(t, p.Authorize([][]byte{phone}), Accepted)
	if asked != 2 {
		t.Fatalf("a paired phone was asked again: %d", asked)
	}
	again := Policy{Mode: Open, Paired: OpenStore(path), Local: radio}
	status(t, again.Authorize([][]byte{phone}), Accepted)
	status(t, again.Authorize([][]byte{radio}), NotPaired)
	rows := again.Paired.List()
	if len(rows) != 1 || rows[0].Name != "Sinty Phone" {
		t.Fatalf("%+v", rows)
	}
	if err := again.Paired.Remove(rows[0].Fingerprint); err != nil {
		t.Fatal(err)
	}
	status(t, Policy{Mode: Open, Paired: OpenStore(path), Local: radio}.Authorize([][]byte{phone}), NotPaired)
	status(t, Policy{Mode: Official, Paired: again.Paired}.Authorize([][]byte{phone}), NotSinty)
}
