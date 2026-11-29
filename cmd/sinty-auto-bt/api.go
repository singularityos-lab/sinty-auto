package main

import (
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"github.com/singularityos-lab/sinty-auto/internal/access"
)

const (
	apiName  = "dev.sinty.Auto.Car"
	apiPath  = dbus.ObjectPath("/dev/sinty/Auto/Car")
	apiIface = "dev.sinty.Auto.Car1"
)

type api struct {
	conn   *dbus.Conn
	grants *access.Store
}

type row struct {
	Address  string
	Name     string
	Contacts string
	Messages string
}

func (a *api) List() ([]row, *dbus.Error) {
	var out []row
	for _, g := range a.grants.List() {
		out = append(out, row{g.Address, g.Name, g.Contacts, g.Messages})
	}
	return out, nil
}

func (a *api) SetAccess(address, kind, state string) *dbus.Error {
	if kind != access.Contacts && kind != access.Messages {
		return dbus.MakeFailedError(errKind)
	}
	if err := a.grants.Set(address, kind, state); err != nil {
		return dbus.MakeFailedError(err)
	}
	a.conn.Emit(apiPath, apiIface+".Changed")
	return nil
}

func (a *api) Forget(address string) *dbus.Error {
	if err := a.grants.Forget(address); err != nil {
		return dbus.MakeFailedError(err)
	}
	a.conn.Emit(apiPath, apiIface+".Changed")
	return nil
}

func (a *api) request(address, kind string) {
	name := ""
	for _, g := range a.grants.List() {
		if g.Address == address {
			name = g.Name
		}
	}
	a.conn.Emit(apiPath, apiIface+".AccessRequested", address, name, kind)
	a.conn.Emit(apiPath, apiIface+".Changed")
}

type kindError struct{}

func (kindError) Error() string { return "access is granted for contacts or messages" }

var errKind = kindError{}

func export(conn *dbus.Conn, grants *access.Store) (*api, error) {
	a := &api{conn: conn, grants: grants}
	if err := conn.Export(a, apiPath, apiIface); err != nil {
		return nil, err
	}
	node := &introspect.Node{Name: string(apiPath), Interfaces: []introspect.Interface{introspect.IntrospectData, {
		Name:    apiIface,
		Methods: introspect.Methods(a),
		Signals: []introspect.Signal{
			{Name: "AccessRequested", Args: []introspect.Arg{{Name: "address", Type: "s"}, {Name: "name", Type: "s"}, {Name: "kind", Type: "s"}}},
			{Name: "Changed"},
		},
	}}}
	if err := conn.Export(introspect.NewIntrospectable(node), apiPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return nil, err
	}
	if _, err := conn.RequestName(apiName, dbus.NameFlagDoNotQueue); err != nil {
		return nil, err
	}
	return a, nil
}
