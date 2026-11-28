package cast

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/phone"
	"github.com/singularityos-lab/sinty-auto/internal/projection"
)

const (
	flagKey    = 1
	flagConfig = 2
)

type Source struct {
	Binary     string
	Name       string
	FormFactor string
	Logf       func(string, ...any)

	mu     sync.Mutex
	out    *projection.Output
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	frames chan phone.Packet
}

func (s *Source) Output() *projection.Output {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out
}

func (s *Source) Start(mode phone.VideoMode) (<-chan phone.Packet, error) {
	s.Stop()
	fps := mode.FPS
	if fps <= 0 {
		fps = 30
	}
	out, err := projection.Create(s.Name, mode.Width, mode.Height, fps*1000, s.FormFactor)
	if err != nil {
		return nil, err
	}
	bin := s.Binary
	if bin == "" {
		bin = "sinty-cast"
	}
	cmd := exec.Command(bin, "--output", out.Output, "--fps", fmt.Sprint(fps))
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		out.Release()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		out.Release()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		out.Release()
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	frames := make(chan phone.Packet, 4)
	s.mu.Lock()
	s.out, s.cmd, s.stdin, s.frames = out, cmd, stdin, frames
	s.mu.Unlock()
	if s.Logf != nil {
		s.Logf("projecting on %s at %dx%d", out.Output, out.Width, out.Height)
	}
	go s.read(bufio.NewReaderSize(stdout, 1<<20), frames, cmd)
	return frames, nil
}

func (s *Source) read(r *bufio.Reader, frames chan phone.Packet, cmd *exec.Cmd) {
	defer close(frames)
	var hdr [13]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			break
		}
		n := binary.BigEndian.Uint32(hdr[0:4])
		pts := binary.BigEndian.Uint64(hdr[4:12])
		data := make([]byte, n)
		if _, err := io.ReadFull(r, data); err != nil {
			break
		}
		frames <- phone.Packet{Config: hdr[12]&flagConfig != 0, Time: time.Duration(pts) * time.Microsecond, Data: data}
	}
	cmd.Wait()
}

func (s *Source) KeyFrame() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stdin != nil {
		s.stdin.Write([]byte("k"))
	}
}

func (s *Source) Stop() {
	s.mu.Lock()
	out, cmd, stdin := s.out, s.cmd, s.stdin
	s.out, s.cmd, s.stdin = nil, nil, nil
	s.mu.Unlock()
	if stdin != nil {
		stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Kill()
	}
	if out != nil {
		out.Release()
	}
}
