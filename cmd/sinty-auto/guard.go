package main

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/identity"
	"github.com/singularityos-lab/sinty-auto/internal/status"
	"github.com/singularityos-lab/sinty-auto/internal/trust"
)

type guard struct {
	state   string
	device  string
	answer  string
	roots   *x509.CertPool
	paired  *trust.Store
	status  *status.Service
	mu      sync.Mutex
	mode    string
	code    string
	pending chan bool
}

type settings struct {
	TrustMode string `json:"trust_mode"`
}

func newGuard(state, device, rootsPath, answer string, st *status.Service) *guard {
	g := &guard{state: state, device: device, answer: answer, status: st, mode: trust.Open, paired: trust.OpenStore(filepath.Join(state, "head-units.json"))}
	if raw, err := os.ReadFile(rootsPath); err == nil {
		pool := x509.NewCertPool()
		if pool.AppendCertsFromPEM(raw) {
			g.roots = pool
		}
	}
	if raw, err := os.ReadFile(filepath.Join(state, "settings.json")); err == nil {
		var s settings
		if json.Unmarshal(raw, &s) == nil && s.TrustMode == trust.Official {
			g.mode = trust.Official
		}
	}
	st.TrustMode(g.mode)
	st.Control(g)
	g.describe()
	return g
}

func (g *guard) identity() (identity.Identity, error) {
	return identity.Resolve(g.state, g.device, "Sinty")
}

func (g *guard) describe() {
	id, err := g.identity()
	if err != nil {
		log.Printf("identity: %v", err)
		g.status.Identity("", err.Error(), "")
		return
	}
	g.status.Identity(id.Source, trust.Name(id.Leaf), id.Leaf.NotAfter.UTC().Format("2006-01-02"))
}

func (g *guard) policy(local []byte) trust.Policy {
	g.mu.Lock()
	mode := g.mode
	g.mu.Unlock()
	return trust.Policy{Mode: mode, Roots: g.roots, Paired: g.paired, Local: local, Confirm: g.confirm}
}

func (g *guard) confirm(code, name string) bool {
	switch g.answer {
	case "accept":
		log.Printf("pairing with head unit %q, code %s: accepted", name, code)
		g.status.PairedChanged()
		return true
	case "refuse":
		log.Printf("pairing with head unit %q, code %s: refused", name, code)
		return false
	}
	g.mu.Lock()
	g.code, g.pending = code, make(chan bool, 1)
	pending := g.pending
	g.mu.Unlock()
	g.status.Pairing(code, name)
	log.Printf("pairing with head unit %q, code %s: waiting for the user", name, code)
	ok := false
	select {
	case ok = <-pending:
	case <-time.After(2 * time.Minute):
	}
	g.mu.Lock()
	g.code, g.pending = "", nil
	g.mu.Unlock()
	g.status.Pairing("", "")
	if ok {
		defer g.status.PairedChanged()
	}
	return ok
}

func (g *guard) ConfirmPairing(code string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil || code != g.code {
		return false
	}
	select {
	case g.pending <- true:
	default:
	}
	return true
}

func (g *guard) RejectPairing() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending != nil {
		select {
		case g.pending <- false:
		default:
		}
	}
}

func (g *guard) Paired() [][]string {
	out := [][]string{}
	for _, p := range g.paired.List() {
		out = append(out, []string{p.Fingerprint, p.Name, p.Added.Format(time.RFC3339)})
	}
	return out
}

func (g *guard) Forget(fingerprint string) error {
	defer g.status.PairedChanged()
	return g.paired.Remove(fingerprint)
}

func (g *guard) ImportCertificate(certPEM, keyPEM string) error {
	if err := identity.Import(g.state, []byte(certPEM), []byte(keyPEM)); err != nil {
		log.Printf("certificate import refused: %v", err)
		return err
	}
	log.Printf("the user imported a certificate, it replaces the phone identity")
	g.describe()
	return nil
}

func (g *guard) RemoveCertificate() error {
	err := identity.Forget(g.state)
	g.describe()
	return err
}

func (g *guard) SetTrustMode(mode string) error {
	if mode != trust.Official && mode != trust.Open {
		return errors.New("the trust mode is official or open")
	}
	raw, _ := json.Marshal(settings{TrustMode: mode})
	if err := os.MkdirAll(g.state, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(g.state, "settings.json"), raw, 0o600); err != nil {
		return err
	}
	g.mu.Lock()
	g.mode = mode
	g.mu.Unlock()
	g.status.TrustMode(mode)
	return nil
}
