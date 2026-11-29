package access

import (
	"path/filepath"
	"testing"
)

func TestGrantsPersistPerDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "car-access.json")
	s := Open(path)
	if got := s.State("00:aa:01:01:00:01", "Fiat 500", Contacts); got != Ask {
		t.Fatalf("an unknown car starts as %q", got)
	}
	if err := s.Set("00:AA:01:01:00:01", Contacts, Allow); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("00:AA:01:01:00:01", Messages, "whatever"); err != nil {
		t.Fatal(err)
	}
	again := Open(path)
	rows := again.List()
	if len(rows) != 1 || rows[0].Name != "Fiat 500" || rows[0].Contacts != Allow || rows[0].Messages != Ask {
		t.Fatalf("%+v", rows)
	}
	if again.State("00:AA:01:01:00:02", "", Messages) != Ask || again.State("00:AA:01:01:00:01", "", Contacts) != Allow {
		t.Fatal("grants leaked between devices")
	}
	if err := again.Forget("00:aa:01:01:00:01"); err != nil {
		t.Fatal(err)
	}
	if Open(path).State("00:AA:01:01:00:01", "", Contacts) != Ask {
		t.Fatal("a forgotten car kept its grant")
	}
}
