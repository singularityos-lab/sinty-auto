package aap

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	FlagFirst     = 0x01
	FlagLast      = 0x02
	FlagControl   = 0x04
	FlagEncrypted = 0x08

	MaxFramePayload = 0x4000
)

var ErrFrameTooLarge = errors.New("aap: message larger than the protocol allows")

const maxMessage = 1 << 24

type Frame struct {
	Channel uint8
	Flags   uint8
	Total   uint32
	Payload []byte
}

func (f Frame) First() bool     { return f.Flags&FlagFirst != 0 }
func (f Frame) Last() bool      { return f.Flags&FlagLast != 0 }
func (f Frame) Encrypted() bool { return f.Flags&FlagEncrypted != 0 }

func ReadFrame(r io.Reader) (Frame, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return Frame{}, err
	}
	f := Frame{Channel: head[0], Flags: head[1]}
	size := int(binary.BigEndian.Uint16(head[2:]))
	if f.First() && !f.Last() {
		var total [4]byte
		if _, err := io.ReadFull(r, total[:]); err != nil {
			return Frame{}, err
		}
		f.Total = binary.BigEndian.Uint32(total[:])
		if f.Total > maxMessage {
			return Frame{}, ErrFrameTooLarge
		}
	}
	f.Payload = make([]byte, size)
	if _, err := io.ReadFull(r, f.Payload); err != nil {
		return Frame{}, err
	}
	return f, nil
}

func (f Frame) Encode() []byte {
	extra := 0
	if f.First() && !f.Last() {
		extra = 4
	}
	out := make([]byte, 4+extra+len(f.Payload))
	out[0] = f.Channel
	out[1] = f.Flags
	binary.BigEndian.PutUint16(out[2:], uint16(len(f.Payload)))
	if extra == 4 {
		binary.BigEndian.PutUint32(out[4:], f.Total)
	}
	copy(out[4+extra:], f.Payload)
	return out
}

func (f Frame) String() string {
	return fmt.Sprintf("ch=%d flags=%#02x len=%d total=%d", f.Channel, f.Flags, len(f.Payload), f.Total)
}
