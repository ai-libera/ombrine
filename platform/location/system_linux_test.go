//go:build linux && !android

package location

import (
	"browser/platform/internal/dbus"
	"browser/platform/internal/dbus/dbustest"
	"bufio"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestLocationDecode(t *testing.T) {
	props := map[string]dbus.Variant{"Latitude": dbus.MakeVariant(45.0), "Longitude": dbus.MakeVariant(-2.0), "Accuracy": dbus.MakeVariant(50.0), "Heading": dbus.MakeVariant(-1.0)}
	if f, ok := decodeFix(props); !ok || f.Heading != nil || f.Longitude != -2 {
		t.Fatal(f)
	}
	props["Latitude"] = dbus.MakeVariant(91.0)
	if _, ok := decodeFix(props); ok {
		t.Fatal("out of range")
	}
}

func TestPortalAccuracy(t *testing.T) {
	for _, c := range []struct {
		precise, high bool
		want          uint32
	}{{false, false, 3}, {false, true, 3}, {true, false, 4}, {true, true, 5}} {
		if got := portalAccuracy(c.precise, c.high); got != c.want {
			t.Fatalf("got %d want %d", got, c.want)
		}
	}
}

func TestLocationErrorCode(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{nil, 2}, {&dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}, 1},
		{&dbus.Error{Name: "org.freedesktop.GeoClue2.Error.NotAuthorized"}, 1},
		{&dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}, 2},
	} {
		if got := locationErrorCode(tc.err); got != tc.code {
			t.Errorf("%v: got %d want %d", tc.err, got, tc.code)
		}
	}
}

func locationPortalAuth(agree bool) func(r *bufio.Reader, w io.Writer) error {
	return func(r *bufio.Reader, w io.Writer) error {
		if nul, err := r.ReadByte(); err != nil || nul != 0 {
			return fmt.Errorf("no NUL")
		}
		if line, err := r.ReadString('\n'); err != nil || !strings.HasPrefix(line, "AUTH EXTERNAL ") {
			return fmt.Errorf("bad auth %q %v", line, err)
		}
		io.WriteString(w, "OK 0123456789abcdef0123456789abcdef\r\n")
		line, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		if line == "NEGOTIATE_UNIX_FD\r\n" {
			if agree {
				io.WriteString(w, "AGREE_UNIX_FD\r\n")
			} else {
				io.WriteString(w, "ERROR\r\n")
			}
			if line, err = r.ReadString('\n'); err != nil {
				return err
			}
		}
		if line != "BEGIN\r\n" {
			return fmt.Errorf("expected BEGIN, got %q", line)
		}
		return nil
	}
}

func TestLocationSandboxPortal(t *testing.T) {
	for _, tc := range []struct {
		precise, high bool
		want          uint32
	}{{false, false, 3}, {false, true, 3}, {true, false, 4}, {true, true, 5}} {
		bus := dbustest.New(t)
		bus.SetAuth(locationPortalAuth(false))
		t.Setenv("SNAP", "test")
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", bus.Addr)
		seen := make(chan uint32, 1)
		bus.Handle("org.freedesktop.portal.Location", "CreateSession", func(p *dbustest.Peer, m *dbus.Message) {
			for _, entry := range m.Body[0].([]dbus.DictEntry) {
				if entry.Key == "accuracy" {
					seen <- entry.Value.(dbus.Variant).Value.(uint32)
				}
			}
			p.ReplyError(m, "org.freedesktop.DBus.Error.AccessDenied", "denied")
		})
		codes := make(chan int, 1)
		stop := (linuxProvider{}).StartLocation(tc.precise, tc.high, func(_ Fix, code int) { codes <- code })
		if stop == nil {
			t.Fatal("no provider")
		}
		select {
		case code := <-codes:
			if code != 1 {
				t.Errorf("denial code %d", code)
			}
		case <-time.After(5 * time.Second):
			stop()
			t.Fatal("portal timed out")
		}
		stop()
		select {
		case got := <-seen:
			if got != tc.want {
				t.Errorf("portal accuracy %d want %d", got, tc.want)
			}
		default:
			t.Fatal("portal received no accuracy")
		}
	}
}
