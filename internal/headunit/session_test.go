package headunit

import (
	"net"
	"testing"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/identity"
	"github.com/singularityos-lab/sinty-auto/internal/phone"
)

func TestSessionWithPhone(t *testing.T) {
	pc, err := identity.Load(t.TempDir(), "Sinty")
	if err != nil {
		t.Fatal(err)
	}
	hc, err := identity.Load(t.TempDir(), "Test Head Unit")
	if err != nil {
		t.Fatal(err)
	}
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
	done := make(chan error, 1)
	go func() { done <- phone.Run(a, phone.Config{Name: "Sinty", Certificate: pc, Logf: t.Logf}, nil) }()
	u := New(b, Config{Width: 800, Height: 480, Certificate: hc, Logf: t.Logf}, nil)
	go func() {
		<-u.Ready()
		time.Sleep(300 * time.Millisecond)
		u.Leave()
	}()
	if err := u.Run(); err != nil {
		t.Fatalf("head unit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("phone: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("phone did not end the session")
	}
}
