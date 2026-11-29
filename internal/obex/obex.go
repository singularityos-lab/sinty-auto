package obex

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"unicode/utf16"
)

const (
	OpConnect    = 0x80
	OpDisconnect = 0x81
	OpPut        = 0x02
	OpGet        = 0x03
	OpSetPath    = 0x85
	OpAbort      = 0xff
	Final        = 0x80

	Continue           = 0x90
	Success            = 0xa0
	BadRequest         = 0xc0
	Unauthorized       = 0xc1
	Forbidden          = 0xc3
	NotFound           = 0xc4
	NotAcceptable      = 0xc6
	PreconditionFailed = 0xcc
	NotImplemented     = 0xd1
	ServiceUnavailable = 0xd3

	HdrName         = 0x01
	HdrType         = 0x42
	HdrLength       = 0xc3
	HdrTarget       = 0x46
	HdrBody         = 0x48
	HdrEndOfBody    = 0x49
	HdrWho          = 0x4a
	HdrAppParams    = 0x4c
	HdrConnectionID = 0xcb

	MaxPacket = 0xfffe
	minPacket = 255
)

type Header struct {
	ID    byte
	Bytes []byte
	Text  string
	Num   uint32
}

type Headers []Header

func (h Headers) Find(id byte) (Header, bool) {
	for _, x := range h {
		if x.ID == id {
			return x, true
		}
	}
	return Header{}, false
}

func (h Headers) Text(id byte) string {
	x, _ := h.Find(id)
	return x.Text
}

func (h Headers) Bytes(id byte) []byte {
	x, _ := h.Find(id)
	return x.Bytes
}

func (h Headers) TypeName() string {
	b := h.Bytes(HdrType)
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return string(b)
}

func Name(s string) Header      { return Header{ID: HdrName, Text: s} }
func Type(s string) Header      { return Header{ID: HdrType, Bytes: append([]byte(s), 0)} }
func Target(b []byte) Header    { return Header{ID: HdrTarget, Bytes: b} }
func Who(b []byte) Header       { return Header{ID: HdrWho, Bytes: b} }
func AppParams(b []byte) Header { return Header{ID: HdrAppParams, Bytes: b} }
func Connection(n uint32) Header {
	return Header{ID: HdrConnectionID, Num: n}
}

func encodeHeaders(hs Headers) []byte {
	var out []byte
	for _, h := range hs {
		switch h.ID >> 6 {
		case 0:
			var text []byte
			if h.Text != "" {
				for _, u := range utf16.Encode([]rune(h.Text)) {
					text = binary.BigEndian.AppendUint16(text, u)
				}
				text = append(text, 0, 0)
			}
			out = append(out, h.ID)
			out = binary.BigEndian.AppendUint16(out, uint16(3+len(text)))
			out = append(out, text...)
		case 1:
			out = append(out, h.ID)
			out = binary.BigEndian.AppendUint16(out, uint16(3+len(h.Bytes)))
			out = append(out, h.Bytes...)
		case 2:
			out = append(out, h.ID, byte(h.Num))
		default:
			out = append(out, h.ID)
			out = binary.BigEndian.AppendUint32(out, h.Num)
		}
	}
	return out
}

func decodeHeaders(b []byte) (Headers, error) {
	var out Headers
	for len(b) > 0 {
		id := b[0]
		switch id >> 6 {
		case 0, 1:
			if len(b) < 3 {
				return nil, errors.New("obex: short header")
			}
			n := int(binary.BigEndian.Uint16(b[1:3]))
			if n < 3 || n > len(b) {
				return nil, errors.New("obex: bad header length")
			}
			body := b[3:n]
			h := Header{ID: id}
			if id>>6 == 0 {
				u := make([]uint16, 0, len(body)/2)
				for i := 0; i+1 < len(body); i += 2 {
					c := binary.BigEndian.Uint16(body[i:])
					if c == 0 {
						break
					}
					u = append(u, c)
				}
				h.Text = string(utf16.Decode(u))
			} else {
				h.Bytes = append([]byte{}, body...)
			}
			out = append(out, h)
			b = b[n:]
		case 2:
			if len(b) < 2 {
				return nil, errors.New("obex: short header")
			}
			out = append(out, Header{ID: id, Num: uint32(b[1])})
			b = b[2:]
		default:
			if len(b) < 5 {
				return nil, errors.New("obex: short header")
			}
			out = append(out, Header{ID: id, Num: binary.BigEndian.Uint32(b[1:5])})
			b = b[5:]
		}
	}
	return out, nil
}

type packet struct {
	code    byte
	prefix  []byte
	headers Headers
}

func readPacket(r io.Reader, prefixFor func(code byte) int) (packet, error) {
	var head [3]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return packet{}, err
	}
	n := int(binary.BigEndian.Uint16(head[1:]))
	if n < 3 {
		return packet{}, errors.New("obex: bad packet length")
	}
	body := make([]byte, n-3)
	if _, err := io.ReadFull(r, body); err != nil {
		return packet{}, err
	}
	p := packet{code: head[0]}
	skip := prefixFor(head[0])
	if skip > len(body) {
		return packet{}, errors.New("obex: short packet")
	}
	p.prefix = body[:skip]
	hs, err := decodeHeaders(body[skip:])
	if err != nil {
		return packet{}, err
	}
	p.headers = hs
	return p, nil
}

func writePacket(w io.Writer, code byte, prefix []byte, hs Headers) error {
	body := append(append([]byte{}, prefix...), encodeHeaders(hs)...)
	if len(body)+3 > MaxPacket {
		return fmt.Errorf("obex: packet of %d bytes is too large", len(body)+3)
	}
	out := []byte{code}
	out = binary.BigEndian.AppendUint16(out, uint16(3+len(body)))
	_, err := w.Write(append(out, body...))
	return err
}

func connectPrefix(max int) []byte {
	return []byte{0x10, 0x00, byte(max >> 8), byte(max)}
}

type Params map[byte][]byte

func ParseParams(b []byte) Params {
	out := Params{}
	for len(b) >= 2 {
		n := int(b[1])
		if 2+n > len(b) {
			break
		}
		out[b[0]] = b[2 : 2+n]
		b = b[2+n:]
	}
	return out
}

func (p Params) Uint(tag byte, def uint32) uint32 {
	v, ok := p[tag]
	if !ok {
		return def
	}
	var n uint32
	for _, c := range v {
		n = n<<8 | uint32(c)
	}
	return n
}

type ParamWriter struct{ buf []byte }

func (w *ParamWriter) Bytes() []byte { return w.buf }

func (w *ParamWriter) Put(tag byte, v []byte) *ParamWriter {
	w.buf = append(append(w.buf, tag, byte(len(v))), v...)
	return w
}

func (w *ParamWriter) U8(tag, v byte) *ParamWriter { return w.Put(tag, []byte{v}) }

func (w *ParamWriter) U16(tag byte, v uint16) *ParamWriter {
	return w.Put(tag, []byte{byte(v >> 8), byte(v)})
}
