// Package webdriver serves a single local WebDriver Classic session.
package webdriver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"browser/engine"
	"golang.org/x/net/netutil"
)

type object = map[string]any
type fault struct{ code, msg string }

func invalid(msg string) *fault { return &fault{"invalid argument", msg} }

var unknown = &fault{"unknown command", "unsupported command"}
var timeout = &fault{"timeout", "command timed out"}
var noWindow = &fault{"no such window", "window is closed"}

type driver struct {
	host, prefix string
	busy         atomic.Bool
	active       atomic.Pointer[engine.Page]
	session      *session
}

// Serve writes the capability URL only to the launching client.
func Serve(ctx context.Context, out io.Writer, display func(*engine.Page)) error {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	d := &driver{host: l.Addr().String(), prefix: "/" + rand.Text() + "/"}
	srv := &http.Server{Handler: d, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 12 * time.Minute, MaxHeaderBytes: 16384, BaseContext: func(net.Listener) context.Context { return ctx }}
	if _, err = fmt.Fprintf(out, "http://%s%s\n", d.host, d.prefix); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(netutil.LimitListener(l, 16)) }()
	tick := time.NewTicker(time.Second / 30)
	defer tick.Stop()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if srv.Shutdown(shutdown) != nil {
			srv.Close()
		}
		if d.busy.CompareAndSwap(false, true) {
			d.end()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			return err
		case <-tick.C:
			if display != nil {
				display(d.active.Load())
			}
		}
	}
}

func (d *driver) end() {
	d.active.Store(nil)
	if d.session != nil {
		d.session.close()
		d.session = nil
	}
}

func (d *driver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Host != d.host || r.URL.IsAbs() || r.Header.Values("Origin") != nil || r.Header.Values("Referer") != nil || r.Header.Values("Sec-Fetch-Mode") != nil {
		http.NotFound(w, r)
		return
	}
	n := len(d.prefix)
	if n == 0 || len(r.URL.Path) < n || subtle.ConstantTimeCompare([]byte(r.URL.Path[:n]), []byte(d.prefix)) != 1 {
		http.NotFound(w, r)
		return
	}
	path := r.URL.Path[n:]
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if !d.busy.CompareAndSwap(false, true) {
		respond(w, nil, &fault{"unknown error", "command in progress"})
		return
	}
	defer d.busy.Store(false)
	ctx, cancel := context.WithTimeout(r.Context(), 11*time.Minute)
	defer cancel()
	b := object{}
	if r.Method == "POST" {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if err != nil || json.Unmarshal(raw, &b) != nil || b == nil {
			respond(w, nil, invalid("expected a JSON object up to 2 MiB"))
			return
		}
	}
	val, f := d.route(ctx, r.Method, path, b)
	respond(w, val, f)
}
func respond(w http.ResponseWriter, v any, f *fault) {
	if f != nil {
		status := 500
		switch f.code {
		case "invalid argument", "invalid selector", "element not interactable", "element click intercepted":
			status = 400
		case "unknown command", "invalid session id", "no such window", "no such element", "stale element reference", "no such cookie", "no such frame":
			status = 404
		}
		w.WriteHeader(status)
		v = object{"error": f.code, "message": f.msg, "stacktrace": ""}
	}
	_ = json.NewEncoder(w).Encode(object{"value": v})
}

func (d *driver) route(ctx context.Context, method, path string, b object) (any, *fault) {
	if method == "GET" && path == "status" {
		return object{"ready": d.session == nil, "message": "Ombrine"}, nil
	}
	if method == "POST" && path == "session" {
		if d.session != nil {
			return nil, &fault{"session not created", "session already active"}
		}
		caps, ok := b["capabilities"].(object)
		if !ok {
			return nil, invalid("capabilities required")
		}
		opts, f := match(caps)
		if f != nil {
			return nil, f
		}
		s := newSession()
		if v, ok := opts["timeouts"]; ok {
			t, ok := v.(object)
			if !ok || !s.configure(t) {
				s.close()
				return nil, invalid("invalid timeouts")
			}
		}
		s.current = s.open(nil)
		d.session = s
		d.active.Store(s.window().page)
		return object{"sessionId": s.id, "capabilities": object{"browserName": "ombrine", "platformName": platformName, "setWindowRect": true, "pageLoadStrategy": "normal", "acceptInsecureCerts": false, "timeouts": s.timeouts, "proxy": object{}, "strictFileInteractability": false, "unhandledPromptBehavior": "dismiss and notify"}}, nil
	}
	id, cmd, _ := strings.Cut(strings.TrimPrefix(path, "session/"), "/")
	s := d.session
	if !strings.HasPrefix(path, "session/") || s == nil || id != s.id {
		return nil, &fault{"invalid session id", "unknown session"}
	}
	if method == "DELETE" && cmd == "" {
		d.end()
		return nil, nil
	}
	val, f := s.command(ctx, method, cmd, b)
	if len(s.handles()) == 0 {
		d.end()
	} else if t := s.window(); t != nil {
		d.active.Store(t.page)
	} else {
		d.active.Store(nil)
	}
	return val, f
}

func match(caps object) (object, *fault) {
	common := object{}
	if v, has := caps["alwaysMatch"]; has {
		var ok bool
		common, ok = v.(object)
		if !ok {
			return nil, invalid("invalid alwaysMatch")
		}
	}
	list := []any{object{}}
	if v, has := caps["firstMatch"]; has {
		var ok bool
		list, ok = v.([]any)
		if !ok || len(list) == 0 || len(list) > 128 {
			return nil, invalid("invalid firstMatch")
		}
	}
	for _, item := range list {
		opts, ok := item.(object)
		if !ok {
			return nil, invalid("invalid capabilities")
		}
		for k, v := range common {
			if _, dup := opts[k]; dup {
				return nil, invalid("duplicate capability")
			}
			opts[k] = v
		}
		if n := opts["browserName"]; n != nil && n != "ombrine" {
			continue
		}
		if n := opts["platformName"]; n != nil && n != platformName && n != "any" {
			continue
		}
		if v := opts["pageLoadStrategy"]; v != nil && v != "normal" {
			continue
		}
		if opts["acceptInsecureCerts"] == true || opts["webSocketUrl"] == true {
			continue
		}
		return opts, nil
	}
	return nil, &fault{"session not created", "no matching capabilities"}
}

func (s *session) script(ctx context.Context, t *window, body string, args []any, async bool) (any, *fault) {
	ctx, cancel := context.WithTimeout(ctx, s.duration("script"))
	defer cancel()
	raw, err := t.page.WebDriverScript(ctx, t.id+"-", body, args, async)
	if errors.Is(err, engine.ErrStaleElement) {
		return nil, &fault{"stale element reference", err.Error()}
	}
	if ctx.Err() != nil {
		return nil, &fault{"script timeout", "script did not complete"}
	}
	if err != nil {
		return nil, &fault{"javascript error", err.Error()}
	}
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		return nil, &fault{"javascript error", "cannot clone result"}
	}
	return value, nil
}
