package input

import (
	"log"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/phone"
	"github.com/singularityos-lab/sinty-auto/internal/projection"
)

const (
	keyTab       = 15
	keyUp        = 103
	keyLeft      = 105
	keyRight     = 106
	keyDown      = 108
	keyEnter     = 28
	keyLeftShift = 42
	keyBack      = 158
	keyNextSong  = 163
	keyPlayPause = 164
	keyPrevSong  = 165
	keyPhone     = 169
	keyHomePage  = 172
	keySearch    = 217
	keyHangup    = 446
)

var keys = map[int]uint32{
	aap.KeycodeBack:           keyBack,
	aap.KeycodeHome:           keyHomePage,
	aap.KeycodeDpadCenter:     keyEnter,
	aap.KeycodeDpadUp:         keyUp,
	aap.KeycodeDpadDown:       keyDown,
	aap.KeycodeDpadLeft:       keyLeft,
	aap.KeycodeDpadRight:      keyRight,
	aap.KeycodeSearch:         keySearch,
	aap.KeycodeCall:           keyPhone,
	aap.KeycodeEndCall:        keyHangup,
	aap.KeycodeMediaPlayPause: keyPlayPause,
	aap.KeycodeMediaNext:      keyNextSong,
	aap.KeycodeMediaPrev:      keyPrevSong,
}

type Sink struct {
	Output func() *projection.Output
}

func (s Sink) out() *projection.Output {
	if s.Output == nil {
		return nil
	}
	return s.Output()
}

func (s Sink) Touch(action int, index int, pointers []phone.Pointer) {
	o := s.out()
	if o == nil || len(pointers) == 0 {
		return
	}
	kind := projection.TouchMotion
	var sel []phone.Pointer
	switch action {
	case aap.TouchDown, aap.TouchPointerDown:
		kind = projection.TouchDown
	case aap.TouchUp, aap.TouchPointerUp:
		kind = projection.TouchUp
	case aap.TouchMove:
		sel = pointers
	default:
		return
	}
	if sel == nil {
		if index < 0 || index >= len(pointers) {
			index = 0
		}
		sel = pointers[index : index+1]
	}
	ids := make([]int32, len(sel))
	xs := make([]int32, len(sel))
	ys := make([]int32, len(sel))
	for i, p := range sel {
		ids[i], xs[i], ys[i] = int32(p.ID), int32(p.X), int32(p.Y)
	}
	if err := o.Touch(kind, ids, xs, ys); err != nil {
		log.Printf("touch: %v", err)
	}
}

func (s Sink) press(o *projection.Output, code uint32) {
	o.Key(code, true)
	o.Key(code, false)
}

func (s Sink) Key(code int, down bool, longPress bool) {
	o := s.out()
	if o == nil {
		return
	}
	k, ok := keys[code]
	if !ok {
		return
	}
	if err := o.Key(k, down); err != nil {
		log.Printf("key: %v", err)
	}
}

func (s Sink) Rotary(delta int) {
	o := s.out()
	if o == nil {
		return
	}
	for ; delta > 0; delta-- {
		s.press(o, keyTab)
	}
	for ; delta < 0; delta++ {
		o.Key(keyLeftShift, true)
		s.press(o, keyTab)
		o.Key(keyLeftShift, false)
	}
}
