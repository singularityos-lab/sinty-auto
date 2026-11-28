package phone

import "time"

type Packet struct {
	Config bool
	Time   time.Duration
	Data   []byte
}

type VideoMode struct {
	Width   int
	Height  int
	FPS     int
	Density int
	Index   int
}

type VideoSource interface {
	Start(mode VideoMode) (<-chan Packet, error)
	KeyFrame()
	Stop()
}

type AudioFormat struct {
	Rate     int
	Bits     int
	Channels int
}

type AudioSource interface {
	Start(stream int, format AudioFormat) (<-chan Packet, error)
	Stop(stream int)
}

type Pointer struct {
	X  int
	Y  int
	ID int
}

type InputSink interface {
	Touch(action int, index int, pointers []Pointer)
	Key(code int, down bool, longPress bool)
	Rotary(delta int)
}

type MicSink interface {
	MicrophoneReady(format AudioFormat, open func(bool) error)
	Microphone(format AudioFormat, pcm []byte)
}

type SensorSink interface {
	NightMode(night bool)
	DrivingStatus(status int)
	Location(lat, lon float64, accuracy float64)
	Speed(metersPerSecond float64)
}

type NavTurn struct {
	Road       string
	Side       int
	Event      int
	Image      []byte
	TurnNumber int
	TurnAngle  int
}

type NavDistance struct {
	Meters  int
	Seconds int
	Display int
	Unit    int
}

type NavUpdate struct {
	Active   *bool
	Turn     *NavTurn
	Distance *NavDistance
}

type MediaUpdate struct {
	State    int
	Source   string
	Position int
	Song     string
	Artist   string
	Album    string
	Art      []byte
	Duration int
}

type Call struct {
	State    int
	Duration int
	Number   string
	Name     string
}

type CallUpdate struct {
	Calls  []Call
	Signal int
}

type Feeds struct {
	Nav   <-chan NavUpdate
	Media <-chan MediaUpdate
	Calls <-chan CallUpdate
}

type HeadUnit struct {
	Make     string
	Model    string
	Year     string
	Name     string
	Software string
}

type Events interface {
	Connected(hu HeadUnit, mode VideoMode)
	Disconnected(err error)
	AudioFocus(stream int, granted bool)
	VoiceSession(active bool)
}
