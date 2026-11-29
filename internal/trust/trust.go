package trust

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	Accepted  = 0
	NotPaired = 1
	NotSinty  = 2
	Invalid   = 3
)

const (
	Official = "official"
	Open     = "open"
)

func Reason(status int64) string {
	switch status {
	case Accepted:
		return "accepted"
	case NotPaired:
		return "this device is not paired with the other one"
	case NotSinty:
		return "the certificate was not issued by Sinty"
	case Invalid:
		return "the certificate is not valid"
	}
	return fmt.Sprintf("refused with status %d", status)
}

type Refusal struct {
	Status int64
	Detail string
}

func (r Refusal) Error() string {
	if r.Detail == "" {
		return Reason(r.Status)
	}
	return Reason(r.Status) + ": " + r.Detail
}

func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func Code(a, b []byte) string {
	x, y := sha256.Sum256(a), sha256.Sum256(b)
	first, second := x[:], y[:]
	if bytes.Compare(first, second) > 0 {
		first, second = second, first
	}
	sum := sha256.Sum256(append(append([]byte("sinty car pairing"), first...), second...))
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[:4])%1000000)
}

type Peer struct {
	Fingerprint string    `json:"fingerprint"`
	Name        string    `json:"name"`
	Added       time.Time `json:"added"`
}

type Store struct {
	path string
	mu   sync.Mutex
	rows map[string]Peer
}

func OpenStore(path string) *Store {
	s := &Store{path: path, rows: map[string]Peer{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	var rows []Peer
	if json.Unmarshal(raw, &rows) == nil {
		for _, p := range rows {
			if p.Fingerprint != "" {
				s.rows[p.Fingerprint] = p
			}
		}
	}
	return s
}

func (s *Store) list() []Peer {
	rows := make([]Peer, 0, len(s.rows))
	for _, p := range s.rows {
		rows = append(rows, p)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Added.Before(rows[j].Added) })
	return rows
}

func (s *Store) save() error {
	raw, err := json.MarshalIndent(s.list(), "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".new"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) Has(fingerprint string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.rows[fingerprint]
	return ok
}

func (s *Store) Add(fingerprint, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[fingerprint] = Peer{Fingerprint: fingerprint, Name: name, Added: time.Now().UTC().Truncate(time.Second)}
	return s.save()
}

func (s *Store) Remove(fingerprint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rows, fingerprint)
	return s.save()
}

func (s *Store) List() []Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list()
}

type Policy struct {
	Mode    string
	Roots   *x509.CertPool
	Paired  *Store
	Local   []byte
	Confirm func(code, name string) bool
	Now     func() time.Time
}

func (p Policy) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func Name(c *x509.Certificate) string {
	if c.Subject.CommonName != "" {
		return c.Subject.CommonName
	}
	return c.Subject.String()
}

func (p Policy) chain(leaf *x509.Certificate, rest [][]byte) error {
	if p.Roots == nil {
		return errors.New("this build carries no Sinty root certificate")
	}
	pool := x509.NewCertPool()
	for _, der := range rest {
		if c, err := x509.ParseCertificate(der); err == nil {
			pool.AddCert(c)
		}
	}
	_, err := leaf.Verify(x509.VerifyOptions{Roots: p.Roots, Intermediates: pool, CurrentTime: p.now(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
	return err
}

func (p Policy) Authorize(raw [][]byte) error {
	if len(raw) == 0 {
		return Refusal{Invalid, "no certificate was presented"}
	}
	leaf, err := x509.ParseCertificate(raw[0])
	if err != nil {
		return Refusal{Invalid, err.Error()}
	}
	now := p.now()
	if now.Before(leaf.NotBefore) {
		return Refusal{Invalid, "it is not valid before " + leaf.NotBefore.UTC().Format("2006-01-02")}
	}
	if now.After(leaf.NotAfter) {
		return Refusal{Invalid, "it expired on " + leaf.NotAfter.UTC().Format("2006-01-02")}
	}
	chainErr := p.chain(leaf, raw[1:])
	if chainErr == nil {
		return nil
	}
	if p.Mode != Open {
		return Refusal{NotSinty, chainErr.Error()}
	}
	fp := Fingerprint(raw[0])
	if p.Paired != nil && p.Paired.Has(fp) {
		return nil
	}
	if p.Confirm == nil || p.Paired == nil {
		return Refusal{NotPaired, ""}
	}
	if !p.Confirm(Code(p.Local, raw[0]), Name(leaf)) {
		return Refusal{NotPaired, "the pairing code was not confirmed"}
	}
	if err := p.Paired.Add(fp, Name(leaf)); err != nil {
		return Refusal{NotPaired, err.Error()}
	}
	return nil
}

func Status(err error) int64 {
	var r Refusal
	if errors.As(err, &r) {
		return r.Status
	}
	if err != nil {
		return Invalid
	}
	return Accepted
}
