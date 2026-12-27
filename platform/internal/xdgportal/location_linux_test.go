package xdgportal

import (
	"browser/platform/internal/dbus"
	"browser/platform/internal/dbus/dbustest"
	"browser/platform/internal/ptypes"
	"context"
	"errors"
	"testing"
	"time"
)

func TestLocationPortalAccuracy(t *testing.T) {
	for _, accuracy := range []uint32{3, 4, 5} {
		bus := dbustest.New(t)
		bus.SetAuth(fdAuth(false))
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", bus.Addr)
		seen := make(chan uint32, 1)
		bus.Handle("org.freedesktop.portal.Location", "CreateSession", func(p *dbustest.Peer, m *dbus.Message) {
			seen <- variantMap(m.Body[0])["accuracy"].Value.(uint32)
			p.Reply(m, "o", dbus.ObjectPath("/location/session"))
		})
		bus.Handle("org.freedesktop.portal.Location", "Start", func(p *dbustest.Peer, m *dbus.Message) {
			respond(p, m, token(m, 2), 1, nil)
		})
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := WatchLocation(ctx, accuracy, func(map[string]dbus.Variant) { t.Error("fix after denial") })
		cancel()
		if !errors.Is(err, ptypes.ErrCaptureDenied) {
			t.Fatalf("denial: %v", err)
		}
		select {
		case got := <-seen:
			if got != accuracy {
				t.Fatalf("accuracy %d want %d", got, accuracy)
			}
		default:
			t.Fatal("no session")
		}
	}
}
