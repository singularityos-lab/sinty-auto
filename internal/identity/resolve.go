package identity

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	Generated = "generated"
	Device    = "device"
	User      = "user"
)

type Identity struct {
	Certificate tls.Certificate
	Source      string
	Leaf        *x509.Certificate
}

func pair(dir, base string) (string, string) {
	return filepath.Join(dir, base+".crt"), filepath.Join(dir, base+".key")
}

func load(certPath, keyPath, source string) (Identity, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return Identity{}, err
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return Identity{}, err
	}
	return Identity{Certificate: cert, Source: source, Leaf: leaf}, nil
}

func Resolve(dir, deviceDir, name string) (Identity, error) {
	if c, k := pair(dir, "user"); exists(c) {
		id, err := load(c, k, User)
		if err != nil {
			return Identity{}, fmt.Errorf("imported certificate: %w", err)
		}
		return id, nil
	}
	if deviceDir != "" {
		if c, k := pair(deviceDir, "device"); exists(c) {
			id, err := load(c, k, Device)
			if err != nil {
				return Identity{}, fmt.Errorf("device certificate: %w", err)
			}
			return id, nil
		}
	}
	if _, err := Load(dir, name); err != nil {
		return Identity{}, err
	}
	c, k := pair(dir, "phone")
	return load(c, k, Generated)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func Check(certPEM, keyPEM []byte, now time.Time) (*x509.Certificate, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("the certificate and the key do not form a pair: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, err
	}
	if now.Before(leaf.NotBefore) {
		return nil, errors.New("the certificate is not valid before " + leaf.NotBefore.UTC().Format("2006-01-02"))
	}
	if now.After(leaf.NotAfter) {
		return nil, errors.New("the certificate expired on " + leaf.NotAfter.UTC().Format("2006-01-02"))
	}
	return leaf, nil
}

func Import(dir string, certPEM, keyPEM []byte) error {
	return ImportAs(dir, "user", certPEM, keyPEM)
}

func ImportAs(dir, base string, certPEM, keyPEM []byte) error {
	if _, err := Check(certPEM, keyPEM, time.Now()); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	c, k := pair(dir, base)
	if err := os.WriteFile(k, keyPEM, 0o600); err != nil {
		return err
	}
	return os.WriteFile(c, certPEM, 0o644)
}

func Forget(dir string) error {
	c, k := pair(dir, "user")
	for _, p := range []string{c, k} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
