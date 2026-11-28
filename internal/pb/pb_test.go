package pb

import "testing"

func TestRoundTrip(t *testing.T) {
	inner := new(Writer).String(1, "car").Int(2, 7)
	b := new(Writer).Int(1, 300).Bool(2, true).String(3, "Sinty").Message(4, inner).Float(5, 1.5).Int(6, -1).Bytes()
	m, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if m.Int(1) != 300 || !m.Bool(2) || m.String(3) != "Sinty" {
		t.Fatalf("scalars: %d %v %q", m.Int(1), m.Bool(2), m.String(3))
	}
	if s := m.Sub(4); s.String(1) != "car" || s.Int(2) != 7 {
		t.Fatalf("nested: %q %d", s.String(1), s.Int(2))
	}
	if f, ok := m.Get(5); !ok || f.Float() != 1.5 {
		t.Fatalf("float: %v", f)
	}
	if int32(m.Int(6)) != -1 {
		t.Fatalf("negative: %d", m.Int(6))
	}
	if m.Has(9) {
		t.Fatal("field 9 should be absent")
	}
}

func TestRepeated(t *testing.T) {
	b := new(Writer).Int(1, 1).Int(1, 2).Int(1, 3).Bytes()
	m, _ := Decode(b)
	if n := len(m.All(1)); n != 3 {
		t.Fatalf("got %d values", n)
	}
}
