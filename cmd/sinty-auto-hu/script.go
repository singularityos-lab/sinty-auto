package main

import (
	"bufio"
	"io"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/singularityos-lab/sinty-auto/internal/aap"
	"github.com/singularityos-lab/sinty-auto/internal/headunit"
)

func play(u *headunit.Unit, script io.Reader) {
	<-u.Ready()
	sc := bufio.NewScanner(script)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		n := func(i int) int {
			if i < len(f) {
				v, _ := strconv.Atoi(f[i])
				return v
			}
			return 0
		}
		arg := ""
		if len(f) > 1 {
			arg = f[1]
		}
		log.Printf("command: %s", strings.Join(f, " "))
		var err error
		switch f[0] {
		case "wait":
			time.Sleep(time.Duration(n(1)) * time.Millisecond)
		case "tap":
			if err = u.Touch(aap.TouchDown, 0, [][2]int{{n(1), n(2)}}); err == nil {
				time.Sleep(60 * time.Millisecond)
				err = u.Touch(aap.TouchUp, 0, [][2]int{{n(1), n(2)}})
			}
		case "drag":
			x0, y0, x1, y1 := n(1), n(2), n(3), n(4)
			err = u.Touch(aap.TouchDown, 0, [][2]int{{x0, y0}})
			for i := 1; i <= 10 && err == nil; i++ {
				time.Sleep(16 * time.Millisecond)
				err = u.Touch(aap.TouchMove, 0, [][2]int{{x0 + (x1-x0)*i/10, y0 + (y1-y0)*i/10}})
			}
			if err == nil {
				err = u.Touch(aap.TouchUp, 0, [][2]int{{x1, y1}})
			}
		case "rotate":
			err = u.Rotate(n(1))
		case "key":
			if err = u.Key(n(1), true); err == nil {
				err = u.Key(n(1), false)
			}
		case "night":
			err = u.Sensor(aap.SensorNightMode, arg)
		case "drive":
			err = u.Sensor(aap.SensorDrivingStatus, arg)
		case "speed":
			err = u.Sensor(aap.SensorSpeed, arg)
		case "voice":
			if err = u.Key(aap.KeycodeSearch, true); err == nil {
				err = u.Key(aap.KeycodeSearch, false)
			}
		case "bye":
			u.Leave()
			return
		}
		if err != nil {
			log.Printf("command failed: %v", err)
			return
		}
	}
}
