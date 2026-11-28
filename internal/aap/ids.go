package aap

const (
	MediaData        = 0x0000
	MediaCodecConfig = 0x0001
	MediaSetup       = 0x8000
	MediaStart       = 0x8001
	MediaStop        = 0x8002
	MediaConfig      = 0x8003
	MediaAck         = 0x8004
	MicRequest       = 0x8005
	MicResponse      = 0x8006
	VideoFocusReq    = 0x8007
	VideoFocusNotify = 0x8008

	InputReport     = 0x8001
	KeyBindRequest  = 0x8002
	KeyBindResponse = 0x8003
	InputFeedback   = 0x8004

	SensorRequest  = 0x8001
	SensorResponse = 0x8002
	SensorBatch    = 0x8003
	SensorError    = 0x8004

	NavClusterStart = 0x8001
	NavClusterStop  = 0x8002
	NavStatus       = 0x8003
	NavTurn         = 0x8004
	NavDistance     = 0x8005

	MediaStatusState    = 0x8001
	MediaStatusInput    = 0x8002
	MediaStatusMetadata = 0x8003

	PhoneStatus      = 0x8001
	PhoneStatusInput = 0x8002
)

const (
	CodecPCM     = 1
	CodecAACLC   = 2
	CodecH264BP  = 3
	CodecAACADTS = 4
	CodecVP9     = 5
)

const (
	StreamGuidance  = 1
	StreamSystem    = 2
	StreamMedia     = 3
	StreamTelephony = 4
)

const (
	Res800x480   = 1
	Res1280x720  = 2
	Res1920x1080 = 3
	Rate60       = 1
	Rate30       = 2
)

const (
	SensorLocation      = 1
	SensorCompass       = 2
	SensorSpeed         = 3
	SensorNightMode     = 10
	SensorDrivingStatus = 13
)

const (
	TouchDown        = 0
	TouchUp          = 1
	TouchMove        = 2
	TouchPointerDown = 5
	TouchPointerUp   = 6
)

const (
	KeycodeRotary         = 65536
	KeycodeHome           = 3
	KeycodeBack           = 4
	KeycodeCall           = 5
	KeycodeEndCall        = 6
	KeycodeDpadUp         = 19
	KeycodeDpadDown       = 20
	KeycodeDpadLeft       = 21
	KeycodeDpadRight      = 22
	KeycodeDpadCenter     = 23
	KeycodeMedia          = 209
	KeycodeNavigation     = 65538
	KeycodeTel            = 65539
	KeycodeSearch         = 84
	KeycodeMediaPlayPause = 85
	KeycodeMediaNext      = 87
	KeycodeMediaPrev      = 88
)

const (
	FocusGain                 = 1
	FocusGainTransient        = 2
	FocusGainTransientMayDuck = 3
	FocusRelease              = 4

	FocusStateGain                  = 1
	FocusStateGainTransient         = 2
	FocusStateLoss                  = 3
	FocusStateLossTransientCanDuck  = 4
	FocusStateLossTransient         = 5
	FocusStateGainMediaOnly         = 6
	FocusStateGainTransientGuidance = 7
)

const (
	SetupWait  = 1
	SetupReady = 2

	VideoProjected = 1
	VideoNative    = 2
)
