package bt

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

type sockaddrSCO struct {
	family uint16
	addr   [6]byte
}

func ListenSCO(local string) (func() (*os.File, error), func(), error) {
	a, err := Address(local)
	if err != nil {
		return nil, nil, err
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_SEQPACKET, unix.BTPROTO_SCO)
	if err != nil {
		return nil, nil, err
	}
	sa := sockaddrSCO{family: unix.AF_BLUETOOTH, addr: reversed(a)}
	if _, _, e := syscall.Syscall(syscall.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(&sa)), unsafe.Sizeof(sa)); e != 0 {
		unix.Close(fd)
		return nil, nil, e
	}
	if err := unix.Listen(fd, 1); err != nil {
		unix.Close(fd)
		return nil, nil, err
	}
	accept := func() (*os.File, error) {
		for {
			n, _, e := syscall.Syscall(syscall.SYS_ACCEPT, uintptr(fd), 0, 0)
			if e == syscall.EINTR {
				continue
			}
			if e != 0 {
				return nil, e
			}
			return os.NewFile(n, "sco"), nil
		}
	}
	return accept, func() { unix.Close(fd) }, nil
}
