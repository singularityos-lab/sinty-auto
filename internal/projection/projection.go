package projection

import (
	"fmt"

	"github.com/godbus/dbus/v5"
)

const (
	busName = "dev.sinty.Projection1"
	path    = "/dev/sinty/Projection1"
	iface   = "dev.sinty.Projection1"
)

const (
	TouchDown   = 0
	TouchMotion = 1
	TouchUp     = 2
	TouchCancel = 3
)

type Output struct {
	conn   *dbus.Conn
	obj    dbus.BusObject
	Name   string
	Output string
	Width  int
	Height int
}

func Create(name string, width, height, refreshMHz int, formFactor string) (*Output, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("session bus: %w", err)
	}
	o := &Output{conn: conn, obj: conn.Object(busName, path), Name: name}
	var w, h int32
	err = o.obj.Call(iface+".CreateOutput", 0, name, int32(width), int32(height), int32(refreshMHz), formFactor).Store(&o.Output, &w, &h)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("create projection %s: %w", name, err)
	}
	o.Width, o.Height = int(w), int(h)
	return o, nil
}

func (o *Output) SetMode(width, height, refreshMHz int) error {
	return o.obj.Call(iface+".SetMode", 0, o.Name, int32(width), int32(height), int32(refreshMHz)).Err
}

func (o *Output) MapTouch(device string) error {
	return o.obj.Call(iface+".MapTouch", 0, o.Name, device).Err
}

func (o *Output) Touch(action int, ids, xs, ys []int32) error {
	return o.obj.Call(iface+".Touch", 0, o.Name, uint32(action), ids, xs, ys).Err
}

func (o *Output) Key(code uint32, pressed bool) error {
	return o.obj.Call(iface+".Key", 0, o.Name, code, pressed).Err
}

func (o *Output) Release() {
	o.obj.Call(iface+".Release", 0, o.Name)
	o.conn.Close()
}
