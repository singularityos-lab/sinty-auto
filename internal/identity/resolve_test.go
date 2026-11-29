package identity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/trust"
)

func TestImportedCertificateWins(t *testing.T) {
	dir, device := t.TempDir(), t.TempDir()
	id, err := Resolve(dir, device, "Sinty")
	if err != nil || id.Source != Generated {
		t.Fatalf("%v %q", err, id.Source)
	}
	caPEM, caKeyPEM, err := trust.NewAuthority("Somebody", 1, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := trust.ParseCert(caPEM)
	caKey, _ := trust.ParseKey(caKeyPEM)
	csr, key, err := trust.NewRequest("My Phone")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := trust.Issue(csr, ca, caKey, 30)
	if err != nil {
		t.Fatal(err)
	}
	_, other, _ := trust.NewRequest("Other")
	if err := Import(dir, cert, other); err == nil || !strings.Contains(err.Error(), "do not form a pair") {
		t.Fatalf("a mismatched key was imported: %v", err)
	}
	if err := Import(dir, []byte("not a certificate"), key); err == nil {
		t.Fatal("junk was imported")
	}
	if _, err := Check(cert, key, time.Now().AddDate(0, 0, 31)); err == nil || !strings.Contains(err.Error(), "expired on") {
		t.Fatalf("an expired certificate passed: %v", err)
	}
	if id, _ := Resolve(dir, device, "Sinty"); id.Source != Generated {
		t.Fatalf("a refused import changed the identity to %q", id.Source)
	}
	os.WriteFile(filepath.Join(device, "device.crt"), cert, 0o644)
	os.WriteFile(filepath.Join(device, "device.key"), key, 0o600)
	if id, err := Resolve(dir, device, "Sinty"); err != nil || id.Source != Device || id.Leaf.Subject.CommonName != "My Phone" {
		t.Fatalf("%v %+v", err, id.Source)
	}
	if err := Import(dir, cert, key); err != nil {
		t.Fatal(err)
	}
	if id, err := Resolve(dir, device, "Sinty"); err != nil || id.Source != User {
		t.Fatalf("%v %q", err, id.Source)
	}
	if err := Forget(dir); err != nil {
		t.Fatal(err)
	}
	if id, _ := Resolve(dir, device, "Sinty"); id.Source != Device {
		t.Fatalf("after forgetting: %q", id.Source)
	}
}
