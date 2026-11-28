package aoa

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Bridge struct {
	Path       string
	Compositor string
	Logf       func(string, ...any)
	waiting    chan *net.UnixConn
	once       sync.Once
}

func (b *Bridge) logf(format string, args ...any) {
	if b.Logf != nil {
		b.Logf(format, args...)
	}
}

func desktopUser(compositor string) (uint32, bool) {
	procs, _ := os.ReadDir("/proc")
	for _, p := range procs {
		if _, err := strconv.Atoi(p.Name()); err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join("/proc", p.Name(), "comm"))
		if err != nil || strings.TrimSpace(string(comm)) != compositor {
			continue
		}
		var st syscall.Stat_t
		if syscall.Stat(filepath.Join("/proc", p.Name()), &st) == nil {
			return st.Uid, true
		}
	}
	return 0, false
}

func peerUID(c *net.UnixConn) (uint32, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var serr error
	raw.Control(func(fd uintptr) {
		cred, serr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if serr != nil {
		return 0, serr
	}
	return cred.Uid, nil
}

func (b *Bridge) Listen() error {
	b.waiting = make(chan *net.UnixConn, 1)
	os.MkdirAll(filepath.Dir(b.Path), 0o755)
	os.Remove(b.Path)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: b.Path, Net: "unix"})
	if err != nil {
		return err
	}
	os.Chmod(b.Path, 0o666)
	go func() {
		for {
			c, err := l.AcceptUnix()
			if err != nil {
				return
			}
			uid, err := peerUID(c)
			want, ok := desktopUser(b.Compositor)
			if err != nil || !ok || (uid != want && uid != 0) {
				b.logf("refused a client that does not own the desktop (uid %d)", uid)
				c.Close()
				continue
			}
			select {
			case old := <-b.waiting:
				old.Close()
			default:
			}
			b.waiting <- c
		}
	}()
	return nil
}

func (b *Bridge) Serve(link io.ReadWriteCloser, host Identity) {
	var c *net.UnixConn
	select {
	case c = <-b.waiting:
	case <-time.After(30 * time.Second):
		b.logf("no car session is listening, closing the link from %s", host.Model)
		return
	}
	b.logf("car session joined the link from %s %s", host.Manufacturer, host.Model)
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(c, link)
		done <- struct{}{}
	}()
	go func() {
		io.Copy(link, c)
		done <- struct{}{}
	}()
	<-done
	c.Close()
	link.Close()
}
