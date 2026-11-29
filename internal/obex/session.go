package obex

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

type Request struct {
	Op      byte
	Flags   byte
	Headers Headers
	Body    []byte
}

type Response struct {
	Code    byte
	Headers Headers
	Body    []byte
}

type Handler interface {
	Handle(Request) Response
}

type HandlerFunc func(Request) Response

func (f HandlerFunc) Handle(r Request) Response { return f(r) }

func requestPrefix(code byte) int {
	switch code {
	case OpConnect:
		return 4
	case OpSetPath:
		return 2
	}
	return 0
}

func Serve(rw io.ReadWriter, target []byte, h Handler) error {
	max := minPacket
	var pending *Request
	var out *Response
	sent := 0
	for {
		p, err := readPacket(rw, requestPrefix)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		switch p.code {
		case OpConnect:
			if t := p.headers.Bytes(HdrTarget); !bytes.Equal(t, target) {
				if err := writePacket(rw, ServiceUnavailable, connectPrefix(MaxPacket), nil); err != nil {
					return err
				}
				continue
			}
			max = int(p.prefix[2])<<8 | int(p.prefix[3])
			if max < minPacket {
				max = minPacket
			}
			if max > MaxPacket {
				max = MaxPacket
			}
			if err := writePacket(rw, Success, connectPrefix(MaxPacket), Headers{Connection(1), Who(target)}); err != nil {
				return err
			}
		case OpDisconnect:
			return writePacket(rw, Success, nil, nil)
		case OpAbort:
			pending, out = nil, nil
			if err := writePacket(rw, Success, nil, nil); err != nil {
				return err
			}
		case OpSetPath:
			r := h.Handle(Request{Op: OpSetPath, Flags: p.prefix[0], Headers: p.headers})
			if err := writePacket(rw, r.Code, nil, r.Headers); err != nil {
				return err
			}
		case OpPut, OpPut | Final:
			if pending == nil || pending.Op != OpPut {
				pending = &Request{Op: OpPut}
			}
			absorb(pending, p.headers)
			if p.code&Final == 0 {
				if err := writePacket(rw, Continue, nil, nil); err != nil {
					return err
				}
				continue
			}
			r := h.Handle(*pending)
			pending = nil
			if err := writePacket(rw, r.Code, nil, r.Headers); err != nil {
				return err
			}
		case OpGet, OpGet | Final:
			if out == nil {
				if pending == nil || pending.Op != OpGet {
					pending = &Request{Op: OpGet}
				}
				absorb(pending, p.headers)
				if p.code&Final == 0 {
					if err := writePacket(rw, Continue, nil, nil); err != nil {
						return err
					}
					continue
				}
				r := h.Handle(*pending)
				pending = nil
				if r.Code != Success {
					if err := writePacket(rw, r.Code, nil, r.Headers); err != nil {
						return err
					}
					continue
				}
				out, sent = &r, 0
			}
			hs := Headers{}
			if sent == 0 {
				hs = append(hs, out.Headers...)
			}
			room := max - 3 - len(encodeHeaders(hs)) - 3
			if room < 16 {
				return fmt.Errorf("obex: response headers leave no room in %d byte packets", max)
			}
			rest := out.Body[sent:]
			if len(rest) > room {
				hs = append(hs, Header{ID: HdrBody, Bytes: rest[:room]})
				sent += room
				if err := writePacket(rw, Continue, nil, hs); err != nil {
					return err
				}
				continue
			}
			hs = append(hs, Header{ID: HdrEndOfBody, Bytes: rest})
			out = nil
			if err := writePacket(rw, Success, nil, hs); err != nil {
				return err
			}
		default:
			if err := writePacket(rw, NotImplemented, nil, nil); err != nil {
				return err
			}
		}
	}
}

func Refuse(rw io.ReadWriter, code byte) error {
	if _, err := readPacket(rw, requestPrefix); err != nil {
		return err
	}
	return writePacket(rw, code, connectPrefix(minPacket), nil)
}

func absorb(r *Request, hs Headers) {
	for _, h := range hs {
		switch h.ID {
		case HdrBody, HdrEndOfBody:
			r.Body = append(r.Body, h.Bytes...)
		default:
			r.Headers = append(r.Headers, h)
		}
	}
}

type Client struct {
	rw   io.ReadWriter
	max  int
	conn uint32
	has  bool
}

type StatusError struct{ Code byte }

func (e StatusError) Error() string { return fmt.Sprintf("obex: peer answered 0x%02x", e.Code) }

func responsePrefix(connecting bool) func(byte) int {
	return func(byte) int {
		if connecting {
			return 4
		}
		return 0
	}
}

func Dial(rw io.ReadWriter, target []byte) (*Client, error) {
	c := &Client{rw: rw, max: minPacket}
	if err := writePacket(rw, OpConnect, connectPrefix(MaxPacket), Headers{Target(target)}); err != nil {
		return nil, err
	}
	p, err := readPacket(rw, responsePrefix(true))
	if err != nil {
		return nil, err
	}
	if p.code != Success {
		return nil, StatusError{p.code}
	}
	c.max = int(p.prefix[2])<<8 | int(p.prefix[3])
	if c.max < minPacket {
		c.max = minPacket
	}
	if id, ok := p.headers.Find(HdrConnectionID); ok {
		c.conn, c.has = id.Num, true
	}
	return c, nil
}

func (c *Client) lead(hs Headers) Headers {
	if !c.has {
		return hs
	}
	return append(Headers{Connection(c.conn)}, hs...)
}

func (c *Client) Get(hs Headers) (Headers, []byte, error) {
	if err := writePacket(c.rw, OpGet|Final, nil, c.lead(hs)); err != nil {
		return nil, nil, err
	}
	var got Request
	for {
		p, err := readPacket(c.rw, responsePrefix(false))
		if err != nil {
			return nil, nil, err
		}
		absorb(&got, p.headers)
		switch p.code {
		case Continue:
			if err := writePacket(c.rw, OpGet|Final, nil, nil); err != nil {
				return nil, nil, err
			}
		case Success:
			return got.Headers, got.Body, nil
		default:
			return nil, nil, StatusError{p.code}
		}
	}
}

func (c *Client) Put(hs Headers, body []byte) (Headers, error) {
	hs = c.lead(hs)
	for {
		room := c.max - 3 - len(encodeHeaders(hs)) - 3
		if room < 16 {
			return nil, errors.New("obex: request headers leave no room for the body")
		}
		last := len(body) <= room
		code, id := byte(OpPut), byte(HdrBody)
		chunk := body
		if last {
			code, id = OpPut|Final, HdrEndOfBody
		} else {
			chunk = body[:room]
		}
		if err := writePacket(c.rw, code, nil, append(hs, Header{ID: id, Bytes: chunk})); err != nil {
			return nil, err
		}
		p, err := readPacket(c.rw, responsePrefix(false))
		if err != nil {
			return nil, err
		}
		if last {
			if p.code != Success {
				return nil, StatusError{p.code}
			}
			return p.headers, nil
		}
		if p.code != Continue {
			return nil, StatusError{p.code}
		}
		body, hs = body[room:], nil
	}
}

func (c *Client) SetPath(name string, up bool) error {
	flags := byte(0x02)
	if up {
		flags |= 0x01
	}
	hs := Headers{}
	if !up {
		hs = append(hs, Name(name))
	}
	if err := writePacket(c.rw, OpSetPath, []byte{flags, 0}, c.lead(hs)); err != nil {
		return err
	}
	p, err := readPacket(c.rw, responsePrefix(false))
	if err != nil {
		return err
	}
	if p.code != Success {
		return StatusError{p.code}
	}
	return nil
}

func (c *Client) Close() error {
	if err := writePacket(c.rw, OpDisconnect, nil, c.lead(nil)); err != nil {
		return err
	}
	_, err := readPacket(c.rw, responsePrefix(false))
	return err
}
