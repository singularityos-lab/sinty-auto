package aap

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	MsgVersionRequest    = 0x0001
	MsgVersionResponse   = 0x0002
	MsgHandshake         = 0x0003
	MsgAuthComplete      = 0x0004
	MsgDiscoveryRequest  = 0x0005
	MsgDiscoveryResponse = 0x0006
	MsgChannelOpen       = 0x0007
	MsgChannelOpenReply  = 0x0008
	MsgPingRequest       = 0x000b
	MsgPingResponse      = 0x000c
	MsgNavFocusRequest   = 0x000d
	MsgNavFocusResponse  = 0x000e
	MsgByeRequest        = 0x000f
	MsgByeResponse       = 0x0010
	MsgVoiceSession      = 0x0011
	MsgAudioFocusRequest = 0x0012
	MsgAudioFocusReply   = 0x0013
)

const ControlChannel = 0

var ErrHandshake = errors.New("aap: unexpected message during the TLS handshake")

type Message struct {
	Channel   uint8
	Control   bool
	Encrypted bool
	ID        uint16
	Body      []byte
}

func (m Message) String() string {
	return fmt.Sprintf("ch=%d id=%#04x control=%v enc=%v len=%d", m.Channel, m.ID, m.Control, m.Encrypted, len(m.Body))
}

type Link struct {
	rw      io.ReadWriter
	wmu     sync.Mutex
	partial map[uint8]*partial
	tls     *tls.Conn
	pipe    *recordPipe
	Trace   func(dir string, m Message)
}

type partial struct {
	flags uint8
	data  []byte
}

func NewLink(rw io.ReadWriter) *Link {
	return &Link{rw: rw, partial: map[uint8]*partial{}}
}

func (l *Link) Secure() bool { return l.tls != nil && l.pipe.done }

func (l *Link) Close() {
	if c, ok := l.rw.(io.Closer); ok {
		c.Close()
	}
}

func (l *Link) writeFrames(ch uint8, flags uint8, total int, chunks [][]byte) error {
	var buf bytes.Buffer
	for i, chunk := range chunks {
		f := Frame{Channel: ch, Flags: flags, Payload: chunk}
		if i == 0 {
			f.Flags |= FlagFirst
		}
		if i == len(chunks)-1 {
			f.Flags |= FlagLast
		}
		if f.First() && !f.Last() {
			f.Total = uint32(total)
		}
		buf.Write(f.Encode())
	}
	_, err := l.rw.Write(buf.Bytes())
	return err
}

func split(data []byte) [][]byte {
	var chunks [][]byte
	for len(data) > MaxFramePayload {
		chunks = append(chunks, data[:MaxFramePayload])
		data = data[MaxFramePayload:]
	}
	return append(chunks, data)
}

func (l *Link) Send(m Message) error {
	plain := make([]byte, 2+len(m.Body))
	binary.BigEndian.PutUint16(plain, m.ID)
	copy(plain[2:], m.Body)
	flags := uint8(0)
	if m.Control {
		flags |= FlagControl
	}
	l.wmu.Lock()
	defer l.wmu.Unlock()
	if l.Trace != nil {
		l.Trace("send", m)
	}
	if !m.Encrypted {
		return l.writeFrames(m.Channel, flags, len(plain), split(plain))
	}
	if !l.Secure() {
		return errors.New("aap: encrypted send before the handshake finished")
	}
	chunks := split(plain)
	sealed := make([][]byte, len(chunks))
	for i, chunk := range chunks {
		if _, err := l.tls.Write(chunk); err != nil {
			return err
		}
		sealed[i] = l.pipe.takeOut()
	}
	return l.writeFrames(m.Channel, flags|FlagEncrypted, len(plain), sealed)
}

func (l *Link) readFrame() (Frame, error) {
	return ReadFrame(l.rw)
}

func (l *Link) open(f Frame) ([]byte, error) {
	if !f.Encrypted() {
		return f.Payload, nil
	}
	if !l.Secure() {
		return nil, errors.New("aap: encrypted frame before the handshake finished")
	}
	records, err := countRecords(f.Payload)
	if err != nil {
		return nil, err
	}
	l.pipe.push(f.Payload)
	var out []byte
	buf := make([]byte, MaxFramePayload+2048)
	for i := 0; i < records; i++ {
		n, err := l.tls.Read(buf)
		if err != nil {
			return nil, err
		}
		out = append(out, buf[:n]...)
	}
	return out, nil
}

func countRecords(b []byte) (int, error) {
	n := 0
	for len(b) > 0 {
		if len(b) < 5 {
			return 0, errors.New("aap: truncated TLS record")
		}
		size := int(binary.BigEndian.Uint16(b[3:5]))
		if len(b) < 5+size {
			return 0, errors.New("aap: truncated TLS record")
		}
		b = b[5+size:]
		n++
	}
	return n, nil
}

func (l *Link) Receive() (Message, error) {
	for {
		f, err := l.readFrame()
		if err != nil {
			return Message{}, err
		}
		data, err := l.open(f)
		if err != nil {
			return Message{}, err
		}
		p := l.partial[f.Channel]
		if f.First() {
			p = &partial{flags: f.Flags}
			l.partial[f.Channel] = p
		} else if p == nil {
			return Message{}, fmt.Errorf("aap: continuation frame without a start on channel %d", f.Channel)
		}
		p.data = append(p.data, data...)
		if len(p.data) > maxMessage {
			return Message{}, ErrFrameTooLarge
		}
		if !f.Last() {
			continue
		}
		delete(l.partial, f.Channel)
		if len(p.data) < 2 {
			return Message{}, errors.New("aap: message without an id")
		}
		m := Message{
			Channel:   f.Channel,
			Control:   p.flags&FlagControl != 0,
			Encrypted: p.flags&FlagEncrypted != 0,
			ID:        binary.BigEndian.Uint16(p.data),
			Body:      p.data[2:],
		}
		if l.Trace != nil {
			l.Trace("recv", m)
		}
		return m, nil
	}
}

func (l *Link) Handshake(cfg *tls.Config, client bool) error {
	l.pipe = &recordPipe{link: l}
	if client {
		l.tls = tls.Client(l.pipe, cfg)
	} else {
		l.tls = tls.Server(l.pipe, cfg)
	}
	if err := l.tls.Handshake(); err != nil {
		return err
	}
	l.pipe.flush()
	l.pipe.done = true
	return nil
}

func (l *Link) PeerCertificates() [][]byte {
	if l.tls == nil {
		return nil
	}
	var out [][]byte
	for _, c := range l.tls.ConnectionState().PeerCertificates {
		out = append(out, c.Raw)
	}
	return out
}

type recordPipe struct {
	link *Link
	in   bytes.Buffer
	out  bytes.Buffer
	done bool
	err  error
}

func (p *recordPipe) push(b []byte) { p.in.Write(b) }

func (p *recordPipe) takeOut() []byte {
	b := append([]byte(nil), p.out.Bytes()...)
	p.out.Reset()
	return b
}

func (p *recordPipe) flush() error {
	if p.out.Len() == 0 {
		return nil
	}
	body := p.takeOut()
	plain := make([]byte, 2+len(body))
	binary.BigEndian.PutUint16(plain, MsgHandshake)
	copy(plain[2:], body)
	if p.link.Trace != nil {
		p.link.Trace("send", Message{Channel: ControlChannel, ID: MsgHandshake, Body: body})
	}
	return p.link.writeFrames(ControlChannel, 0, len(plain), split(plain))
}

func (p *recordPipe) Read(b []byte) (int, error) {
	if p.in.Len() > 0 {
		return p.in.Read(b)
	}
	if p.done {
		return 0, errors.New("aap: TLS asked for data the frame did not carry")
	}
	if err := p.flush(); err != nil {
		return 0, err
	}
	m, err := p.link.Receive()
	if err != nil {
		return 0, err
	}
	if m.Channel != ControlChannel || m.ID != MsgHandshake {
		return 0, fmt.Errorf("%w: %v", ErrHandshake, m)
	}
	p.in.Write(m.Body)
	return p.in.Read(b)
}

func (p *recordPipe) Write(b []byte) (int, error) {
	p.out.Write(b)
	return len(b), nil
}

func (p *recordPipe) Close() error                     { return nil }
func (p *recordPipe) LocalAddr() net.Addr              { return pipeAddr{} }
func (p *recordPipe) RemoteAddr() net.Addr             { return pipeAddr{} }
func (p *recordPipe) SetDeadline(time.Time) error      { return nil }
func (p *recordPipe) SetReadDeadline(time.Time) error  { return nil }
func (p *recordPipe) SetWriteDeadline(time.Time) error { return nil }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "aap" }
func (pipeAddr) String() string  { return "aap" }
