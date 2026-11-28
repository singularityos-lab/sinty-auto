package wireless

import (
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/pb"
)

type Session func(conn net.Conn)

func Bootstrap(rfcomm io.ReadWriter, wifi *Wifi, logf func(string, ...any)) (net.Conn, error) {
	var hostIP string
	port := DefaultPort
	var network Network
	for {
		m, err := Read(rfcomm)
		if err != nil {
			return nil, err
		}
		body, _ := pb.Decode(m.Body)
		switch m.ID {
		case MsgVersionRequest:
			Write(rfcomm, MsgVersionReply, new(pb.Writer).Int(1, 1).Int(2, 0).Bytes())
		case MsgStartRequest:
			hostIP = body.String(1)
			if p := int(body.Int(2)); p > 0 {
				port = p
			}
			logf("head unit waits at %s:%d", hostIP, port)
			if err := Write(rfcomm, MsgInfoRequest, nil); err != nil {
				return nil, err
			}
		case MsgInfoResponse:
			network = Network{SSID: body.String(1), Key: body.String(2), BSSID: body.String(3)}
			if sec := body.Int(4); sec != 0 && sec != SecurityWPA2Personal {
				return nil, fmt.Errorf("head unit network uses unsupported security %d", sec)
			}
			logf("joining the head unit network %q", network.SSID)
			ip, err := wifi.Join(network, 30*time.Second)
			if err != nil {
				Write(rfcomm, MsgConnectStatus, new(pb.Writer).Int(1, -1).Bytes())
				return nil, err
			}
			logf("joined %q as %s", network.SSID, ip)
			Write(rfcomm, MsgStartResponse, new(pb.Writer).String(1, ip.String()).Int(2, int64(port)).Int(3, 0).Bytes())
			Write(rfcomm, MsgConnectStatus, new(pb.Writer).Int(1, 0).Bytes())
			if hostIP == "" {
				return nil, fmt.Errorf("head unit sent no address")
			}
			var c net.Conn
			for i := 0; i < 20; i++ {
				c, err = net.DialTimeout("tcp", net.JoinHostPort(hostIP, strconv.Itoa(port)), 3*time.Second)
				if err == nil {
					return c, nil
				}
				time.Sleep(500 * time.Millisecond)
			}
			return nil, fmt.Errorf("reach head unit at %s:%d: %w", hostIP, port, err)
		default:
			logf("wireless message %d ignored", m.ID)
		}
	}
}

func Serve(adapter string, session Session) {
	bt, err := NewBluetooth(adapter)
	if err != nil {
		log.Printf("wireless: bluetooth: %v", err)
		return
	}
	wifi, err := NewWifi()
	if err != nil {
		log.Printf("wireless: network manager: %v", err)
		return
	}
	log.Printf("wireless: waiting for paired head units")
	failed := map[string]time.Time{}
	changes := bt.Changes()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		for _, hu := range bt.HeadUnits() {
			if t, ok := failed[hu.Address]; ok && time.Since(t) < time.Minute {
				continue
			}
			log.Printf("wireless: looking for Android Auto on %s (%s)", hu.Name, hu.Address)
			link, err := Dial(hu.Local, hu.Address)
			if err != nil {
				if !retryLater(err) {
					failed[hu.Address] = time.Now()
				}
				log.Printf("wireless: %s: %v", hu.Address, err)
				continue
			}
			log.Printf("wireless: head unit %s (%s) connected over Bluetooth", hu.Name, hu.Address)
			conn, err := Bootstrap(link, wifi, log.Printf)
			if err != nil {
				log.Printf("wireless: %v", err)
				failed[hu.Address] = time.Now()
			} else {
				session(conn)
				conn.Close()
				log.Printf("wireless: session with %s ended", hu.Address)
			}
			link.Close()
			wifi.Leave()
		}
		select {
		case <-changes:
			time.Sleep(500 * time.Millisecond)
			for len(changes) > 0 {
				<-changes
			}
		case <-tick.C:
		}
	}
}
