package access

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const (
	Contacts = "contacts"
	Messages = "messages"

	Ask   = "ask"
	Allow = "allow"
	Deny  = "deny"
)

type Grant struct {
	Address  string `json:"address"`
	Name     string `json:"name"`
	Contacts string `json:"contacts"`
	Messages string `json:"messages"`
}

type Store struct {
	path string
	mu   sync.Mutex
	rows map[string]*Grant
}

func Open(path string) *Store {
	s := &Store{path: path, rows: map[string]*Grant{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	var rows []Grant
	if json.Unmarshal(raw, &rows) == nil {
		for i := range rows {
			g := rows[i]
			g.Address = strings.ToUpper(g.Address)
			g.Contacts, g.Messages = known(g.Contacts), known(g.Messages)
			s.rows[g.Address] = &g
		}
	}
	return s
}

func known(v string) string {
	if v == Allow || v == Deny {
		return v
	}
	return Ask
}

func (s *Store) row(addr, name string) *Grant {
	addr = strings.ToUpper(addr)
	g, ok := s.rows[addr]
	if !ok {
		g = &Grant{Address: addr, Contacts: Ask, Messages: Ask}
		s.rows[addr] = g
	}
	if name != "" {
		g.Name = name
	}
	return g
}

func (s *Store) save() error {
	rows := make([]Grant, 0, len(s.rows))
	for _, g := range s.rows {
		rows = append(rows, *g)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Address < rows[j].Address })
	raw, err := json.MarshalIndent(rows, "", "  ")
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

func (s *Store) State(addr, name, kind string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	fresh := s.rows[strings.ToUpper(addr)] == nil
	g := s.row(addr, name)
	if fresh {
		s.save()
	}
	if kind == Messages {
		return g.Messages
	}
	return g.Contacts
}

func (s *Store) Set(addr, kind, state string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.row(addr, "")
	switch kind {
	case Contacts:
		g.Contacts = known(state)
	case Messages:
		g.Messages = known(state)
	}
	return s.save()
}

func (s *Store) Forget(addr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.rows, strings.ToUpper(addr))
	return s.save()
}

func (s *Store) List() []Grant {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]Grant, 0, len(s.rows))
	for _, g := range s.rows {
		rows = append(rows, *g)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Address < rows[j].Address })
	return rows
}
