package bt

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

const sdpPSM = 1

func Address(s string) ([6]byte, error) {
	var a [6]byte
	raw, err := hex.DecodeString(strings.ReplaceAll(s, ":", ""))
	if err != nil || len(raw) != 6 {
		return a, fmt.Errorf("bad address %q", s)
	}
	copy(a[:], raw)
	return a, nil
}

func reversed(a [6]byte) [6]byte {
	var r [6]byte
	for i := range a {
		r[i] = a[5-i]
	}
	return r
}

func UUID(s string) []byte {
	raw, _ := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	return raw
}

func Short(n uint16) []byte { return []byte{byte(n >> 8), byte(n)} }

func bindLocal(fd int, local string, l2 bool) error {
	if local == "" {
		return nil
	}
	l, err := Address(local)
	if err != nil {
		return err
	}
	if l2 {
		return unix.Bind(fd, &unix.SockaddrL2{Addr: l})
	}
	return unix.Bind(fd, &unix.SockaddrRFCOMM{Addr: reversed(l)})
}

func Channel(local, addr string, uuid []byte) (uint8, error) {
	a, err := Address(addr)
	if err != nil {
		return 0, err
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_SEQPACKET, unix.BTPROTO_L2CAP)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	tv := unix.Timeval{Sec: 10}
	unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv)
	if err := bindLocal(fd, local, true); err != nil {
		return 0, err
	}
	if err := unix.Connect(fd, &unix.SockaddrL2{PSM: sdpPSM, Addr: a}); err != nil {
		return 0, fmt.Errorf("service discovery on %s: %w", addr, err)
	}
	var pattern []byte
	switch len(uuid) {
	case 2:
		pattern = append([]byte{0x35, 0x03, 0x19}, uuid...)
	case 16:
		pattern = append([]byte{0x35, 0x11, 0x1c}, uuid...)
	default:
		return 0, errors.New("a service is named by a 16 or 128 bit identifier")
	}
	params := append(pattern, 0xff, 0xff, 0x35, 0x03, 0x09, 0x00, 0x04)
	var all []byte
	cont := []byte{0}
	for tid := uint16(1); tid < 16; tid++ {
		p := append(append([]byte{}, params...), cont...)
		req := []byte{0x06, byte(tid >> 8), byte(tid), byte(len(p) >> 8), byte(len(p))}
		if _, err := unix.Write(fd, append(req, p...)); err != nil {
			return 0, err
		}
		buf := make([]byte, 4096)
		n, err := unix.Read(fd, buf)
		if err != nil {
			return 0, fmt.Errorf("service discovery on %s: %w", addr, err)
		}
		buf = buf[:n]
		if n < 7 || buf[0] != 0x07 {
			return 0, fmt.Errorf("service discovery on %s: unexpected reply %x", addr, buf)
		}
		count := int(binary.BigEndian.Uint16(buf[5:7]))
		if 7+count >= n {
			return 0, errors.New("short service discovery reply")
		}
		all = append(all, buf[7:7+count]...)
		cont = buf[7+count:]
		if cont[0] == 0 {
			break
		}
	}
	i := bytes.Index(all, []byte{0x19, 0x00, 0x03, 0x08})
	if i < 0 || i+4 >= len(all) {
		return 0, ErrNoService
	}
	return all[i+4], nil
}

var ErrNoService = errors.New("the device does not offer the service")

func DialChannel(local, addr string, ch uint8) (*os.File, error) {
	a, err := Address(addr)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_STREAM, unix.BTPROTO_RFCOMM)
	if err != nil {
		return nil, err
	}
	if err := bindLocal(fd, local, false); err != nil {
		unix.Close(fd)
		return nil, err
	}
	if err := unix.Connect(fd, &unix.SockaddrRFCOMM{Addr: reversed(a), Channel: ch}); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("rfcomm %s channel %d: %w", addr, ch, err)
	}
	return os.NewFile(uintptr(fd), addr), nil
}

func Dial(local, addr string, uuid []byte) (*os.File, error) {
	ch, err := Channel(local, addr, uuid)
	if err != nil {
		return nil, err
	}
	return DialChannel(local, addr, ch)
}
