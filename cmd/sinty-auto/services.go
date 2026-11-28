package main

import (
	"log"

	"github.com/singularityos-lab/sinty-auto/internal/audio"
	"github.com/singularityos-lab/sinty-auto/internal/cast"
	"github.com/singularityos-lab/sinty-auto/internal/feeds"
	"github.com/singularityos-lab/sinty-auto/internal/input"
	"github.com/singularityos-lab/sinty-auto/internal/phone"
	"github.com/singularityos-lab/sinty-auto/internal/status"
)

type services struct {
	router  *audio.Router
	video   phone.VideoSource
	audio   phone.AudioSource
	input   phone.InputSink
	mic     phone.MicSink
	sensors phone.SensorSink
	watch   *feeds.Watcher
	status  *status.Service
}

func newServices(castBinary, audioBinary string) *services {
	src := &cast.Source{Binary: castBinary, Name: "car-aa", FormFactor: "car", Logf: log.Printf}
	st, err := status.Export()
	if err != nil {
		log.Printf("status: %v", err)
	}
	router := &audio.Router{Binary: audioBinary, OnMicrophone: st.Microphone}
	return &services{
		status:  st,
		sensors: st,
		router:  router,
		video:   src,
		audio:   router,
		mic:     router,
		input:   input.Sink{Output: src.Output},
		watch:   feeds.New(),
	}
}

func (s *services) feeds() phone.Feeds {
	if err := s.watch.Start(); err != nil {
		log.Printf("feeds: %v", err)
	}
	return s.watch.Feeds()
}

func (s *services) Connected(hu phone.HeadUnit, mode phone.VideoMode) {
	log.Printf("projecting to %s %s at %dx%d", hu.Make, hu.Model, mode.Width, mode.Height)
	s.watch.Refresh()
	s.status.Connected(hu, mode)
}

func (s *services) Disconnected(err error) {
	s.router.Close()
	s.status.Disconnected()
}

func (s *services) AudioFocus(stream int, granted bool) {
	log.Printf("audio focus %d granted=%v", stream, granted)
	s.status.MediaAudio(granted)
}

func (s *services) VoiceSession(active bool) {
	log.Printf("voice session active=%v", active)
	s.status.VoiceSession(active)
}
