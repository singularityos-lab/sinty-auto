package pb

import (
	"encoding/binary"
	"errors"
	"math"
)

var ErrTruncated = errors.New("pb: truncated message")

const (
	wireVarint = 0
	wire64     = 1
	wireBytes  = 2
	wire32     = 5
)

type Writer struct{ b []byte }

func (w *Writer) Bytes() []byte { return w.b }

func (w *Writer) key(field int, wire int) {
	w.b = binary.AppendUvarint(w.b, uint64(field)<<3|uint64(wire))
}

func (w *Writer) Uint(field int, v uint64) *Writer {
	w.key(field, wireVarint)
	w.b = binary.AppendUvarint(w.b, v)
	return w
}

func (w *Writer) Int(field int, v int64) *Writer { return w.Uint(field, uint64(v)) }

func (w *Writer) Bool(field int, v bool) *Writer {
	if v {
		return w.Uint(field, 1)
	}
	return w.Uint(field, 0)
}

func (w *Writer) Raw(field int, v []byte) *Writer {
	w.key(field, wireBytes)
	w.b = binary.AppendUvarint(w.b, uint64(len(v)))
	w.b = append(w.b, v...)
	return w
}

func (w *Writer) String(field int, v string) *Writer { return w.Raw(field, []byte(v)) }

func (w *Writer) Message(field int, m *Writer) *Writer { return w.Raw(field, m.Bytes()) }

func (w *Writer) Float(field int, v float32) *Writer {
	w.key(field, wire32)
	w.b = binary.LittleEndian.AppendUint32(w.b, math.Float32bits(v))
	return w
}

type Field struct {
	Num   int
	Wire  int
	Value uint64
	Data  []byte
}

func (f Field) Int() int64      { return int64(f.Value) }
func (f Field) Bool() bool      { return f.Value != 0 }
func (f Field) String() string  { return string(f.Data) }
func (f Field) Float() float32  { return math.Float32frombits(uint32(f.Value)) }
func (f Field) Fields() []Field { m, _ := Parse(f.Data); return m }

func Parse(b []byte) ([]Field, error) {
	var out []Field
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return out, ErrTruncated
		}
		b = b[n:]
		f := Field{Num: int(key >> 3), Wire: int(key & 7)}
		switch f.Wire {
		case wireVarint:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return out, ErrTruncated
			}
			f.Value, b = v, b[n:]
		case wire64:
			if len(b) < 8 {
				return out, ErrTruncated
			}
			f.Value, b = binary.LittleEndian.Uint64(b), b[8:]
		case wire32:
			if len(b) < 4 {
				return out, ErrTruncated
			}
			f.Value, b = uint64(binary.LittleEndian.Uint32(b)), b[4:]
		case wireBytes:
			l, n := binary.Uvarint(b)
			if n <= 0 || uint64(len(b)-n) < l {
				return out, ErrTruncated
			}
			f.Data, b = b[n:n+int(l)], b[n+int(l):]
		default:
			return out, errors.New("pb: unsupported wire type")
		}
		out = append(out, f)
	}
	return out, nil
}

type Message []Field

func Decode(b []byte) (Message, error) {
	f, err := Parse(b)
	return Message(f), err
}

func (m Message) Get(num int) (Field, bool) {
	for i := len(m) - 1; i >= 0; i-- {
		if m[i].Num == num {
			return m[i], true
		}
	}
	return Field{}, false
}

func (m Message) Has(num int) bool {
	_, ok := m.Get(num)
	return ok
}

func (m Message) All(num int) []Field {
	var out []Field
	for _, f := range m {
		if f.Num == num {
			out = append(out, f)
		}
	}
	return out
}

func (m Message) Int(num int) int64 {
	f, _ := m.Get(num)
	return f.Int()
}

func (m Message) Bool(num int) bool {
	f, _ := m.Get(num)
	return f.Bool()
}

func (m Message) String(num int) string {
	f, _ := m.Get(num)
	return f.String()
}

func (m Message) Sub(num int) Message {
	f, ok := m.Get(num)
	if !ok {
		return nil
	}
	sub, _ := Decode(f.Data)
	return sub
}

func (m Message) Subs(num int) []Message {
	var out []Message
	for _, f := range m.All(num) {
		sub, _ := Decode(f.Data)
		out = append(out, sub)
	}
	return out
}
