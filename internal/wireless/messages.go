package wireless

import (
	"encoding/binary"
	"fmt"
	"io"
)

const (
	ServiceUUID = "4de17a00-52cb-11e6-bdf4-0800200c9a66"

	MsgStartRequest   = 1
	MsgInfoRequest    = 2
	MsgInfoResponse   = 3
	MsgVersionRequest = 4
	MsgVersionReply   = 5
	MsgConnectStatus  = 6
	MsgStartResponse  = 7

	SecurityWPA2Personal = 8
	DefaultPort          = 5288
)

type Message struct {
	ID   uint16
	Body []byte
}

func Read(r io.Reader) (Message, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Message{}, err
	}
	n := binary.BigEndian.Uint16(hdr[0:2])
	m := Message{ID: binary.BigEndian.Uint16(hdr[2:4]), Body: make([]byte, n)}
	if _, err := io.ReadFull(r, m.Body); err != nil {
		return Message{}, err
	}
	return m, nil
}

func Write(w io.Writer, id uint16, body []byte) error {
	if len(body) > 0xffff {
		return fmt.Errorf("message %d too long", id)
	}
	out := make([]byte, 4, 4+len(body))
	binary.BigEndian.PutUint16(out[0:2], uint16(len(body)))
	binary.BigEndian.PutUint16(out[2:4], id)
	_, err := w.Write(append(out, body...))
	return err
}
