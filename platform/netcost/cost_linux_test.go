//go:build !android

package netcost

import (
	"testing"

	"browser/platform/internal/dbus"
	"browser/platform/internal/dbus/dbustest"
)

func TestNetworkManagerMetered(t *testing.T) {
	bus := dbustest.New(t)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", bus.Addr)
	for _, tc := range []struct {
		value any
		want  bool
	}{{uint32(0), false}, {uint32(1), true}, {uint32(2), false}, {uint32(3), true}, {uint32(4), false}, {"yes", false}} {
		bus.Handle("org.freedesktop.DBus.Properties", "Get", func(p *dbustest.Peer, m *dbus.Message) {
			if m.Path != "/org/freedesktop/NetworkManager" || len(m.Body) != 2 || m.Body[0] != "org.freedesktop.NetworkManager" || m.Body[1] != "Metered" {
				t.Errorf("unexpected property request: %v", m)
			}
			p.Reply(m, "v", dbus.MakeVariant(tc.value))
		})
		if got := desktopMetered(t.Context()); got != tc.want {
			t.Errorf("Metered %v: got %v", tc.value, got)
		}
	}
}
