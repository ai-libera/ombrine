//go:build !android

package netcost

import (
	"context"
	"os"

	"browser/platform/internal/dbus"
)

func desktopMetered(ctx context.Context) bool {
	address := os.Getenv("DBUS_SYSTEM_BUS_ADDRESS")
	if address == "" {
		address = "unix:path=/run/dbus/system_bus_socket;unix:path=/var/run/dbus/system_bus_socket"
	}
	const nm = "org.freedesktop.NetworkManager"
	c, err := dbus.Dial(ctx, address, &dbus.Options{MaxMessageSize: 64 << 10})
	if err != nil {
		return false
	}
	defer c.Close()
	// Ask the current owner directly so a cost query cannot start
	// NetworkManager on a system managed by another service.
	const bus = "org.freedesktop.DBus"
	r, err := c.Call(ctx, bus, "/org/freedesktop/DBus", bus, "GetNameOwner", "s", nm)
	if err != nil || len(r.Body) != 1 {
		return false
	}
	owner, _ := r.Body[0].(string)
	if len(owner) < 2 || owner[0] != ':' {
		return false
	}
	reply, err := c.Call(ctx, owner, "/org/freedesktop/NetworkManager",
		"org.freedesktop.DBus.Properties", "Get", "ss", nm, "Metered")
	if err != nil || len(reply.Body) != 1 {
		return false
	}
	v, _ := reply.Body[0].(dbus.Variant)
	cost, _ := v.Value.(uint32)
	return cost == 1 || cost == 3 // NM_METERED_YES or NM_METERED_GUESS_YES
}
