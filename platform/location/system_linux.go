//go:build linux && !android

package location

import (
	"browser/platform/internal/ptypes"
	"context"
	"errors"
	"math"
	"os"
	"strings"
	"time"

	"browser/internal/brand"
	"browser/platform/internal/dbus"
	"browser/platform/internal/xdgportal"
)

type linuxProvider struct{}

func init() { desktop = linuxProvider{} }

var slots = make(chan struct{}, 8)

func (linuxProvider) StartLocation(precise, high bool, report func(Fix, int)) func() {
	select {
	case slots <- struct{}{}:
	default:
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer func() { <-slots }()
		defer cancel()
		level := uint32(4) // city
		if precise {
			level = 6
			if high {
				level = 8
			}
		}
		receive := func(props map[string]dbus.Variant) {
			if f, ok := decodeFix(props); ok && ctx.Err() == nil {
				report(f, 0)
			}
		}
		_, err := os.Stat("/.flatpak-info")
		if err == nil || os.Getenv("SNAP") != "" || os.Getenv("FLATPAK_ID") != "" {
			err = xdgportal.WatchLocation(ctx, portalAccuracy(precise, high), receive)
		} else {
			err = geoClue(ctx, level, receive)
		}
		if ctx.Err() == nil {
			report(Fix{}, locationErrorCode(err))
		}
	}()
	return cancel
}

func decodeFix(props map[string]dbus.Variant) (Fix, bool) {
	lat, a := props["Latitude"].Value.(float64)
	lon, b := props["Longitude"].Value.(float64)
	acc, c := props["Accuracy"].Value.(float64)
	f := Fix{Latitude: lat, Longitude: lon, Accuracy: acc, Timestamp: time.Now().UnixMilli()}
	if ts, ok := props["Timestamp"].Value.(dbus.Struct); ok && len(ts) == 2 {
		sec, _ := ts[0].(uint64)
		us, _ := ts[1].(uint64)
		if sec > 0 && sec < 1e11 && us < 1e6 {
			f.Timestamp = int64(sec*1000 + us/1000)
		}
	}
	if v, ok := props["Altitude"].Value.(float64); ok && v > -math.MaxFloat64 {
		f.Altitude = &v
	}
	if v, ok := props["Speed"].Value.(float64); ok && v >= 0 {
		f.Speed = &v
	}
	if v, ok := props["Heading"].Value.(float64); ok && v >= 0 {
		f.Heading = &v
	}
	return f, a && b && c && f.Valid()
}

func geoClue(ctx context.Context, level uint32, receive func(map[string]dbus.Variant)) error {
	const dest = "org.freedesktop.GeoClue2"
	const client = dest + ".Client"
	const props = "org.freedesktop.DBus.Properties"
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := dbus.Dial(setup, "unix:path=/run/dbus/system_bus_socket", nil)
	if err != nil {
		return err
	}
	defer c.Close()
	m, err := c.Call(setup, dest, "/org/freedesktop/GeoClue2/Manager", dest+".Manager", "GetClient", "")
	if err != nil || len(m.Body) != 1 {
		return err
	}
	path, ok := m.Body[0].(dbus.ObjectPath)
	if !ok {
		return err
	}
	for k, v := range map[string]any{"DesktopId": brand.AppID, "RequestedAccuracyLevel": level} {
		if _, err = c.Call(setup, dest, path, props, "Set", "ssv", client, k, dbus.MakeVariant(v)); err != nil {
			return err
		}
	}
	sub, err := c.Subscribe(setup, dbus.MatchRule{Sender: dest, Path: path, Interface: client, Member: "LocationUpdated"})
	if err != nil {
		return err
	}
	defer sub.Close()
	start, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	if _, err = c.Call(start, dest, path, client, "Start", ""); err != nil {
		return err
	}
	defer func() {
		end, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		_, _ = c.Call(end, dest, path, client, "Stop", "")
	}()
	for {
		select {
		case <-ctx.Done():
			return err
		case m, ok := <-sub.C():
			if !ok {
				return err
			}
			if len(m.Body) != 2 {
				continue
			}
			loc, ok := m.Body[1].(dbus.ObjectPath)
			if !ok || loc == "/" {
				continue
			}
			read, done := context.WithTimeout(ctx, 5*time.Second)
			msg, err := c.Call(read, dest, loc, props, "GetAll", "s", dest+".Location")
			done()
			if err != nil || len(msg.Body) != 1 {
				return err
			}
			entries, _ := msg.Body[0].([]dbus.DictEntry)
			if len(entries) > 64 {
				return err
			}
			values := map[string]dbus.Variant{}
			for _, entry := range entries {
				k, _ := entry.Key.(string)
				values[k], _ = entry.Value.(dbus.Variant)
			}
			receive(values)
		}
	}
}

func portalAccuracy(precise, high bool) uint32 {
	if !precise {
		return 3
	}
	if high {
		return 5
	}
	return 4
}

func locationErrorCode(err error) int {
	var remote *dbus.Error
	if errors.Is(err, ptypes.ErrCaptureDenied) || errors.As(err, &remote) && (strings.HasSuffix(remote.Name, ".AccessDenied") || strings.HasSuffix(remote.Name, ".NotAuthorized")) {
		return 1
	}
	return 2
}
