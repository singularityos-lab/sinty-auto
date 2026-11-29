package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/headunit"
)

type files struct {
	dir  string
	mu   sync.Mutex
	open map[string]*os.File
	unit *headunit.Unit
	mic  bool
}

func newFiles(dir string) (*files, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &files{dir: dir, open: map[string]*os.File{}}, nil
}

func (f *files) write(name string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.open[name]
	if out == nil {
		var err error
		if out, err = os.Create(filepath.Join(f.dir, name)); err != nil {
			return
		}
		f.open[name] = out
	}
	out.Write(data)
}

func (f *files) Video(data []byte) { f.write("projection.h264", data) }

func (f *files) Audio(stream int, pcm []byte) {
	name := map[int]string{aap.StreamMedia: "media-48k-stereo.pcm", aap.StreamGuidance: "guidance-16k.pcm", aap.StreamSystem: "system-16k.pcm"}[stream]
	if name != "" {
		f.write(name, pcm)
	}
}

func (f *files) Cluster(line string) { f.write("cluster.log", []byte(line+"\n")) }

func (f *files) TurnImage(png []byte) {
	os.WriteFile(filepath.Join(f.dir, "cluster-turn.png"), png, 0o644)
}

func (f *files) Microphone(open bool) {
	f.mu.Lock()
	start := open && !f.mic
	f.mic = open
	unit := f.unit
	f.mu.Unlock()
	if start && unit != nil {
		go f.speak(unit)
	}
}

func (f *files) speak(unit *headunit.Unit) {
	tone := make([]byte, 16000/50*2)
	for i := 0; i < len(tone)/2; i++ {
		v := int16(-6000)
		if (i/20)%2 == 0 {
			v = 6000
		}
		binary.LittleEndian.PutUint16(tone[2*i:], uint16(v))
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for range tick.C {
		f.mu.Lock()
		on := f.mic
		f.mu.Unlock()
		if !on || unit.Microphone(tone) != nil {
			return
		}
	}
}

func (f *files) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, out := range f.open {
		out.Close()
		delete(f.open, name)
	}
	f.mic = false
}

func (f *files) attach(unit *headunit.Unit) {
	f.mu.Lock()
	f.unit = unit
	f.mu.Unlock()
}
