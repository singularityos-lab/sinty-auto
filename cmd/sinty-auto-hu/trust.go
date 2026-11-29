package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log"
	"os"
	"path/filepath"

	"github.com/singularityos-lab/sinty-auto/internal/trust"
)

func loadRoots(path string) (*x509.CertPool, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(raw) {
		return nil, errors.New(path + " holds no certificate")
	}
	return pool, nil
}

func policyFor(mode, roots, state, pairing string, cert tls.Certificate) (trust.Policy, error) {
	pool, err := loadRoots(roots)
	if err != nil {
		return trust.Policy{}, err
	}
	p := trust.Policy{Mode: mode, Roots: pool, Paired: trust.OpenStore(filepath.Join(state, "paired.json"))}
	if len(cert.Certificate) > 0 {
		p.Local = cert.Certificate[0]
	}
	p.Confirm = func(code, name string) bool {
		log.Printf("pairing request from %q, code %s: %s", name, code, pairing)
		return pairing == "accept"
	}
	return p, nil
}
