package wireless

import (
	"io"

	"github.com/singularityos-lab/sinty-auto/internal/pb"
)

type Access struct {
	SSID  string
	PSK   string
	BSSID string
	IP    string
	Port  int
}

func Offer(link io.ReadWriter, n Access, logf func(string, ...any)) <-chan struct{} {
	if n.Port == 0 {
		n.Port = DefaultPort
	}
	Write(link, MsgStartRequest, new(pb.Writer).String(1, n.IP).Int(2, int64(n.Port)).Bytes())
	logf("sent start request %s:%d", n.IP, n.Port)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			m, err := Read(link)
			if err != nil {
				return
			}
			body, _ := pb.Decode(m.Body)
			switch m.ID {
			case MsgInfoRequest:
				logf("phone asks for the network")
				Write(link, MsgInfoResponse, new(pb.Writer).String(1, n.SSID).String(2, n.PSK).String(3, n.BSSID).Int(4, SecurityWPA2Personal).Int(5, 1).Bytes())
			case MsgStartResponse:
				logf("phone joined as %s port %d status %d", body.String(1), body.Int(2), body.Int(3))
			case MsgConnectStatus:
				logf("phone connect status %d", int32(body.Int(1)))
			default:
				logf("wireless message %d", m.ID)
			}
		}
	}()
	return closed
}
