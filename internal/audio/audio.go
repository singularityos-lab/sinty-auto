package audio

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/phone"
)

type endpoint struct {
	name        string
	description string
	makeDefault bool
}

var endpoints = map[int]endpoint{
	aap.StreamMedia:    {"sinty-auto-media", "Car speakers", true},
	aap.StreamGuidance: {"sinty-auto-guidance", "Car speakers (navigation)", false},
	aap.StreamSystem:   {"sinty-auto-system", "Car speakers (alerts)", false},
}

const (
	micName = "sinty-auto-mic"
	sinkKey = "default.configured.audio.sink"
	srcKey  = "default.configured.audio.source"
)

type sink struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
}

type Router struct {
	Binary       string
	OnMicrophone func(open bool)

	mu       sync.Mutex
	sinks    map[int]*sink
	mic      *exec.Cmd
	micIn    io.WriteCloser
	restored map[string]string
}

func (r *Router) binary() string {
	if r.Binary != "" {
		return r.Binary
	}
	return "sinty-cast-audio"
}

func readDefault(key string) string {
	out, err := exec.Command("pw-metadata", "-n", "default", "0", key).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		i := strings.Index(line, "value:'")
		if i < 0 {
			continue
		}
		v := line[i+7:]
		if j := strings.Index(v, "'"); j >= 0 {
			return v[:j]
		}
	}
	return ""
}

func writeDefault(key, value string) {
	var err error
	if value == "" {
		err = exec.Command("pw-metadata", "-n", "default", "-d", "0", key).Run()
	} else {
		err = exec.Command("pw-metadata", "-n", "default", "0", key, value, "Spa:String:JSON").Run()
	}
	if err != nil {
		log.Printf("audio: default %s: %v", key, err)
	}
}

func nodeValue(name string) string {
	b, _ := json.Marshal(map[string]string{"name": name})
	return string(b)
}

func (r *Router) redirect(key, node string) {
	if r.restored == nil {
		r.restored = map[string]string{}
	}
	if _, saved := r.restored[key]; !saved {
		r.restored[key] = readDefault(key)
	}
	writeDefault(key, nodeValue(node))
}

func (r *Router) restore(key string) {
	if old, ok := r.restored[key]; ok {
		writeDefault(key, old)
		delete(r.restored, key)
	}
}

func (r *Router) Start(stream int, format phone.AudioFormat) (<-chan phone.Packet, error) {
	ep, ok := endpoints[stream]
	if !ok {
		return nil, fmt.Errorf("no endpoint for audio stream %d", stream)
	}
	r.Stop(stream)
	cmd := exec.Command(r.binary(), "sink", "--name", ep.name, "--description", ep.description,
		"--rate", fmt.Sprint(format.Rate), "--channels", fmt.Sprint(format.Channels))
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", r.binary(), err)
	}
	r.mu.Lock()
	if r.sinks == nil {
		r.sinks = map[int]*sink{}
	}
	r.sinks[stream] = &sink{cmd: cmd, stdin: stdin}
	if ep.makeDefault {
		r.redirect(sinkKey, ep.name)
	}
	r.mu.Unlock()
	frame := format.Channels * format.Bits / 8
	chunk := format.Rate / 50 * frame
	out := make(chan phone.Packet, 8)
	go func() {
		defer close(out)
		var sent int64
		for {
			buf := make([]byte, chunk)
			if _, err := io.ReadFull(stdout, buf); err != nil {
				cmd.Wait()
				return
			}
			out <- phone.Packet{Time: time.Duration(sent) * time.Second / time.Duration(format.Rate), Data: buf}
			sent += int64(chunk / frame)
		}
	}()
	return out, nil
}

func (r *Router) Stop(stream int) {
	r.mu.Lock()
	s := r.sinks[stream]
	delete(r.sinks, stream)
	if ep, ok := endpoints[stream]; ok && ep.makeDefault && s != nil {
		r.restore(sinkKey)
	}
	r.mu.Unlock()
	if s != nil {
		s.stdin.Close()
		s.cmd.Process.Kill()
	}
}

func (r *Router) MicrophoneReady(format phone.AudioFormat, open func(bool) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeMic()
	cmd := exec.Command(r.binary(), "source", "--name", micName, "--description", "Car microphone",
		"--rate", fmt.Sprint(format.Rate), "--channels", fmt.Sprint(format.Channels))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	state, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		log.Printf("audio: microphone: %v", err)
		return
	}
	r.mic, r.micIn = cmd, in
	r.redirect(srcKey, micName)
	go func() {
		lines := bufio.NewScanner(state)
		for lines.Scan() {
			switch lines.Text() {
			case "streaming":
				open(true)
				r.notify(true)
			case "idle":
				open(false)
				r.notify(false)
			}
		}
	}()
}

func (r *Router) notify(on bool) {
	if r.OnMicrophone != nil {
		r.OnMicrophone(on)
	}
}

func (r *Router) Microphone(format phone.AudioFormat, pcm []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.micIn != nil {
		r.micIn.Write(pcm)
	}
}

func (r *Router) closeMic() {
	if r.mic == nil {
		return
	}
	r.micIn.Close()
	r.mic.Process.Kill()
	r.mic.Wait()
	r.mic, r.micIn = nil, nil
	r.restore(srcKey)
}

func (r *Router) Close() {
	for _, s := range []int{aap.StreamMedia, aap.StreamGuidance, aap.StreamSystem} {
		r.Stop(s)
	}
	r.mu.Lock()
	r.closeMic()
	r.mu.Unlock()
}
