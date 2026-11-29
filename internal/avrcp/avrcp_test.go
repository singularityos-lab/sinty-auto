package avrcp

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func state(s string) map[string]dbus.Variant {
	return map[string]dbus.Variant{"PlaybackStatus": dbus.MakeVariant(s)}
}

func TestPick(t *testing.T) {
	found := map[string]map[string]dbus.Variant{"org.mpris.MediaPlayer2.b": state("Paused"), "org.mpris.MediaPlayer2.a": state("Paused")}
	if got := pick(found, ""); got != "org.mpris.MediaPlayer2.a" {
		t.Fatalf("no player playing: %q", got)
	}
	if got := pick(found, "org.mpris.MediaPlayer2.b"); got != "org.mpris.MediaPlayer2.b" {
		t.Fatalf("paused current player must stay: %q", got)
	}
	found["org.mpris.MediaPlayer2.a"] = state("Playing")
	if got := pick(found, "org.mpris.MediaPlayer2.b"); got != "org.mpris.MediaPlayer2.a" {
		t.Fatalf("the playing player must win: %q", got)
	}
	if got := pick(map[string]map[string]dbus.Variant{}, "gone"); got != "" {
		t.Fatalf("no players: %q", got)
	}
}
