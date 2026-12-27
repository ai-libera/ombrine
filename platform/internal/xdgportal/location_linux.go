package xdgportal

import (
	"context"
	"time"

	"browser/platform/internal/dbus"
)

// WatchLocation owns a dedicated connection. Closing it also drops the
// session when the user cancels during a portal prompt.
func WatchLocation(ctx context.Context, accuracy uint32, fix func(map[string]dbus.Variant)) error {
	const iface = "org.freedesktop.portal.Location"
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := DialPortal(setup)
	if err != nil {
		return err
	}
	defer c.Close()
	m, err := c.Call(setup, portalDest, portalPath, iface, "CreateSession", "a{sv}", map[string]dbus.Variant{
		"session_handle_token": dbus.MakeVariant(newToken()),
		"accuracy":             dbus.MakeVariant(accuracy),
	})
	if err != nil || len(m.Body) != 1 {
		return err
	}
	handle, ok := m.Body[0].(dbus.ObjectPath)
	if !ok {
		return err
	}
	sub, err := c.Subscribe(setup, dbus.MatchRule{Sender: portalDest, Path: portalPath, Interface: iface, Member: "LocationUpdated"})
	if err != nil {
		return err
	}
	defer sub.Close()
	_, err = portalRequest(ctx, c, 2*time.Minute, iface, "Start", func(token string) (dbus.Signature, []any) {
		return "osa{sv}", []any{handle, "", map[string]dbus.Variant{"handle_token": dbus.MakeVariant(token)}}
	})
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return err
		case m, ok := <-sub.C():
			if !ok {
				return err
			}
			if len(m.Body) == 2 && m.Body[0] == handle {
				fix(variantMap(m.Body[1]))
			}
		}
	}
}
