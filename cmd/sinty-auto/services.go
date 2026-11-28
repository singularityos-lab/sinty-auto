package main

import (
	"log"

	"github.com/singularityos-lab/sinty-auto/internal/phone"
)

type services struct {
	video   phone.VideoSource
	audio   phone.AudioSource
	input   phone.InputSink
	mic     phone.MicSink
	sensors phone.SensorSink
	nav     chan phone.NavUpdate
	media   chan phone.MediaUpdate
	calls   chan phone.CallUpdate
}

func newServices() *services {
	return &services{
		nav:   make(chan phone.NavUpdate, 8),
		media: make(chan phone.MediaUpdate, 8),
		calls: make(chan phone.CallUpdate, 8),
	}
}

func (s *services) feeds() phone.Feeds {
	return phone.Feeds{Nav: s.nav, Media: s.media, Calls: s.calls}
}

func (s *services) Connected(hu phone.HeadUnit, mode phone.VideoMode) {
	log.Printf("projecting to %s %s at %dx%d", hu.Make, hu.Model, mode.Width, mode.Height)
}

func (s *services) Disconnected(err error) {}

func (s *services) AudioFocus(stream int, granted bool) {
	log.Printf("audio focus %d granted=%v", stream, granted)
}

func (s *services) VoiceSession(active bool) {
	log.Printf("voice session active=%v", active)
}
