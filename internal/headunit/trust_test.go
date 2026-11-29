package headunit

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/identity"
	"github.com/singularityos-lab/sinty-auto/internal/phone"
	"github.com/singularityos-lab/sinty-auto/internal/trust"
)

type authority struct {
	cert    *x509.Certificate
	certPEM []byte
	keyPEM  []byte
}

func newAuthority(t *testing.T, name string, parent *authority) *authority {
	t.Helper()
	var pc *x509.Certificate
	var pk = []byte(nil)
	if parent != nil {
		pc, pk = parent.cert, parent.keyPEM
	}
	var certPEM, keyPEM []byte
	var err error
	if pc != nil {
		key, kerr := trust.ParseKey(pk)
		if kerr != nil {
			t.Fatal(kerr)
		}
		certPEM, keyPEM, err = trust.NewAuthority(name, 5, pc, key)
	} else {
		certPEM, keyPEM, err = trust.NewAuthority(name, 5, nil, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	c, err := trust.ParseCert(certPEM)
	if err != nil {
		t.Fatal(err)
	}
	return &authority{cert: c, certPEM: certPEM, keyPEM: keyPEM}
}

func (a *authority) issue(t *testing.T, name string, days int, chain ...[]byte) tls.Certificate {
	t.Helper()
	csr, key, err := trust.NewRequest(name)
	if err != nil {
		t.Fatal(err)
	}
	caKey, err := trust.ParseKey(a.keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	certPEM, err := trust.Issue(csr, a.cert, caKey, days)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chain {
		certPEM = append(certPEM, c...)
	}
	cert, err := tls.X509KeyPair(certPEM, key)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func selfSigned(t *testing.T, name string) tls.Certificate {
	t.Helper()
	c, err := identity.Load(t.TempDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func session(t *testing.T, phoneCert, unitCert tls.Certificate, phonePolicy, unitPolicy trust.Policy) (phoneErr, unitErr error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	b, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	a, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	defer b.Close()
	phonePolicy.Local, unitPolicy.Local = phoneCert.Certificate[0], unitCert.Certificate[0]
	done := make(chan error, 1)
	go func() {
		done <- phone.Run(a, phone.Config{Name: "Sinty", Certificate: phoneCert, Authorize: phonePolicy.Authorize}, nil)
	}()
	u := New(b, Config{Width: 800, Height: 480, Certificate: unitCert, Authorize: unitPolicy.Authorize}, nil)
	go func() {
		select {
		case <-u.Ready():
			time.Sleep(100 * time.Millisecond)
			u.Leave()
		case <-time.After(3 * time.Second):
			b.Close()
		}
	}()
	unitErr = u.Run()
	if unitErr != nil {
		b.Close()
	}
	select {
	case phoneErr = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the phone did not end the session")
	}
	return phoneErr, unitErr
}

func yes(string, string) bool { return true }
func no(string, string) bool  { return false }

func TestTrustModes(t *testing.T) {
	root := newAuthority(t, "Sinty Car Root", nil)
	maker := newAuthority(t, "Radio Maker", root)
	roots := x509.NewCertPool()
	roots.AddCert(root.cert)
	officialPhone := maker.issue(t, "Sinty Phone", 365, maker.certPEM)
	officialUnit := maker.issue(t, "Maker Radio", 365, maker.certPEM)
	plainPhone, plainUnit := selfSigned(t, "Sinty"), selfSigned(t, "Generic Radio")
	stranger := newAuthority(t, "Somebody Else", nil)
	foreignPhone := stranger.issue(t, "Imported", 365)
	store := func() *trust.Store { return trust.OpenStore(filepath.Join(t.TempDir(), "paired.json")) }

	t.Run("official accepts a Sinty chain on both sides", func(t *testing.T) {
		pe, ue := session(t, officialPhone, officialUnit, trust.Policy{Mode: trust.Official, Roots: roots}, trust.Policy{Mode: trust.Official, Roots: roots})
		if pe != nil || ue != nil {
			t.Fatalf("phone %v, unit %v", pe, ue)
		}
	})
	t.Run("official refuses a certificate outside the Sinty chain", func(t *testing.T) {
		for name, cert := range map[string]tls.Certificate{"self signed": plainPhone, "another authority": foreignPhone} {
			pe, ue := session(t, cert, officialUnit, trust.Policy{Mode: trust.Open, Paired: store(), Confirm: yes, Roots: roots}, trust.Policy{Mode: trust.Official, Roots: roots})
			var auth phone.AuthError
			if !errors.As(pe, &auth) || auth.Status != trust.NotSinty || !strings.Contains(pe.Error(), "the certificate was not issued by Sinty") {
				t.Fatalf("%s: phone %v", name, pe)
			}
			if ue == nil || !strings.Contains(ue.Error(), "the certificate was not issued by Sinty") {
				t.Fatalf("%s: unit %v", name, ue)
			}
		}
	})
	t.Run("an official phone refuses a radio outside the Sinty chain", func(t *testing.T) {
		pe, _ := session(t, officialPhone, plainUnit, trust.Policy{Mode: trust.Official, Roots: roots}, trust.Policy{Mode: trust.Open, Paired: store(), Confirm: yes})
		var untrusted phone.UntrustedError
		if !errors.As(pe, &untrusted) || trust.Status(pe) != trust.NotSinty {
			t.Fatalf("phone %v", pe)
		}
	})
	t.Run("open pairs once the code is confirmed on both sides", func(t *testing.T) {
		phoneStore, unitStore := store(), store()
		var phoneCode, unitCode string
		pe, ue := session(t, plainPhone, plainUnit,
			trust.Policy{Mode: trust.Open, Paired: phoneStore, Confirm: func(code, name string) bool { phoneCode = code; return true }},
			trust.Policy{Mode: trust.Open, Paired: unitStore, Confirm: func(code, name string) bool { unitCode = code; return true }})
		if pe != nil || ue != nil {
			t.Fatalf("phone %v, unit %v", pe, ue)
		}
		if len(phoneCode) != 6 || phoneCode != unitCode {
			t.Fatalf("the two sides showed %q and %q", phoneCode, unitCode)
		}
		pe, ue = session(t, plainPhone, plainUnit, trust.Policy{Mode: trust.Open, Paired: phoneStore, Confirm: no}, trust.Policy{Mode: trust.Open, Paired: unitStore, Confirm: no})
		if pe != nil || ue != nil {
			t.Fatalf("a paired phone was asked again: phone %v, unit %v", pe, ue)
		}
		for _, p := range unitStore.List() {
			unitStore.Remove(p.Fingerprint)
		}
		pe, _ = session(t, plainPhone, plainUnit, trust.Policy{Mode: trust.Open, Paired: phoneStore, Confirm: no}, trust.Policy{Mode: trust.Open, Paired: unitStore, Confirm: no})
		var auth phone.AuthError
		if !errors.As(pe, &auth) || auth.Status != trust.NotPaired {
			t.Fatalf("after revoking on the radio: %v", pe)
		}
	})
	t.Run("open refuses an unpaired phone", func(t *testing.T) {
		pe, ue := session(t, plainPhone, plainUnit, trust.Policy{Mode: trust.Open, Paired: store(), Confirm: yes}, trust.Policy{Mode: trust.Open, Paired: store(), Confirm: no})
		var auth phone.AuthError
		if !errors.As(pe, &auth) || auth.Status != trust.NotPaired || !strings.Contains(pe.Error(), "this device is not paired with the other one") {
			t.Fatalf("phone %v", pe)
		}
		if ue == nil {
			t.Fatal("the radio accepted an unpaired phone")
		}
	})
	t.Run("an imported certificate from another authority pairs like any other on an open radio", func(t *testing.T) {
		pe, ue := session(t, foreignPhone, plainUnit, trust.Policy{Mode: trust.Open, Paired: store(), Confirm: yes}, trust.Policy{Mode: trust.Open, Paired: store(), Confirm: yes})
		if pe != nil || ue != nil {
			t.Fatalf("phone %v, unit %v", pe, ue)
		}
	})
	t.Run("an expired certificate is refused as not valid", func(t *testing.T) {
		later := func() time.Time { return time.Now().AddDate(2, 0, 0) }
		pe, _ := session(t, officialPhone, officialUnit, trust.Policy{Mode: trust.Official, Roots: roots}, trust.Policy{Mode: trust.Official, Roots: roots, Now: later})
		var auth phone.AuthError
		if !errors.As(pe, &auth) || auth.Status != trust.Invalid || !strings.Contains(pe.Error(), "the certificate is not valid") {
			t.Fatalf("phone %v", pe)
		}
	})
}
