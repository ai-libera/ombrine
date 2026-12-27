package webdriver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"image"
	"image/png"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"browser/engine"
	"browser/gfx/text"
	"browser/netload"
	"browser/platform"
	"browser/profile"
)

const platformName = runtime.GOOS

type window struct {
	id         string
	page       *engine.Page
	x, y, w, h int
	input      input
}

func (t *window) rect() object { return object{"x": t.x, "y": t.y, "width": t.w, "height": t.h} }

type session struct {
	id, current string
	prof        *profile.Profile
	loader      *netload.Loader
	fonts       *text.FontDB
	timeouts    map[string]int
	mu          sync.Mutex // page callbacks may open or close a window
	windows     []*window
	closed      bool
	closing     int
}

func newSession() *session {
	prof := profile.OpenInMemory()
	return &session{id: rand.Text(), prof: prof, loader: prof.NewLoader(), fonts: text.NewFontDB(), timeouts: map[string]int{"script": 30000, "pageLoad": 300000, "implicit": 0}}
}
func (s *session) open(r *engine.NewTabRequest) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || len(s.windows)+s.closing >= 8 || r != nil && r.Sandbox.On {
		if r != nil && r.Popup != nil {
			r.Popup.Discard()
		}
		return ""
	}
	t := &window{id: rand.Text(), w: 1280, h: 800}
	t.page = engine.NewPage(engine.Config{
		Width: t.w, Height: t.h, Profile: s.prof, Loader: s.loader, Fonts: s.fonts,
		WebDriver: true, ScriptingEnabled: true, NoSmoothScroll: true,
		OnConsole:     func(string, string) {},
		OnFrame:       func(*image.RGBA, image.Rectangle) {},
		OnNewTab:      func(req engine.NewTabRequest) { s.open(&req) },
		OnScriptClose: func() { go s.remove(t) },
	})
	s.windows = append(s.windows, t)
	if r != nil {
		t.page.NavigateNewTab(*r)
	}
	return t.id
}
func (s *session) remove(t *window) {
	s.mu.Lock()
	for i, v := range s.windows {
		if v == t {
			copy(s.windows[i:], s.windows[i+1:])
			s.windows[len(s.windows)-1] = nil
			s.windows = s.windows[:len(s.windows)-1]
			s.closing++
			s.mu.Unlock()
			closePages([]*engine.Page{t.page})
			s.mu.Lock()
			s.closing--
			s.mu.Unlock()
			return
		}
	}
	s.mu.Unlock()
}
func closePages(pages []*engine.Page) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	engine.ClosePages(ctx, pages)
}
func (s *session) close() {
	s.mu.Lock()
	s.closed = true
	var pages []*engine.Page
	for _, t := range s.windows {
		pages = append(pages, t.page)
	}
	s.windows = nil
	s.mu.Unlock()
	closePages(pages)
	s.loader.CloseIdleConnections()
	s.prof.Close()
}
func (s *session) handles() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := []string{}
	for _, t := range s.windows {
		ids = append(ids, t.id)
	}
	return ids
}
func (s *session) window() *window {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.windows {
		if t.id == s.current {
			return t
		}
	}
	return nil
}
func number(v any, lo, hi int) (int, bool) {
	f, ok := v.(float64)
	return int(f), ok && f >= float64(lo) && f <= float64(hi) && float64(int(f)) == f
}
func (s *session) configure(b object) bool {
	for k, v := range b {
		if _, ok := s.timeouts[k]; !ok {
			return false
		}
		if k == "script" && v == nil {
			continue
		}
		if _, ok := number(v, 0, 600000); !ok {
			return false
		}
	}
	for k, v := range b {
		n, ok := number(v, 0, 600000)
		if !ok {
			n = 600000
		}
		s.timeouts[k] = n
	}
	return true
}
func (s *session) duration(k string) time.Duration {
	return time.Duration(s.timeouts[k]) * time.Millisecond
}

func (s *session) command(ctx context.Context, method, path string, b object) (any, *fault) {
	cmd := method + " " + path
	switch cmd {
	case "GET timeouts":
		return s.timeouts, nil
	case "POST timeouts":
		if !s.configure(b) {
			return nil, invalid("invalid timeout")
		}
		return nil, nil
	case "GET window/handles":
		return s.handles(), nil
	case "POST window":
		for _, id := range s.handles() {
			if b["handle"] == id {
				s.current = id
				return nil, nil
			}
		}
		return nil, noWindow
	}
	t := s.window()
	if t == nil {
		return nil, noWindow
	}
	p := t.page
	switch cmd {
	case "GET window":
		return t.id, nil
	case "POST window/new":
		id := s.open(nil)
		if id == "" {
			return nil, &fault{"unknown error", "window limit reached"}
		}
		return object{"type": "tab", "handle": id}, nil
	case "DELETE window":
		s.remove(t)
		return s.handles(), nil
	case "GET window/rect":
		return t.rect(), nil
	case "POST window/rect":
		x, y, w, h := t.x, t.y, t.w, t.h
		for k, dst := range map[string]*int{"width": &w, "height": &h, "x": &x, "y": &y} {
			if v := b[k]; v != nil {
				n, ok := number(v, -32768, 32768)
				if !ok {
					return nil, invalid("invalid rectangle")
				}
				*dst = n
			}
		}
		if w < 1 || h < 1 || w > 4096 || h > 4096 || w*h > 4194304 {
			return nil, invalid("viewport too large or empty")
		}
		t.x, t.y, t.w, t.h = x, y, w, h
		p.SendInput(platform.ResizeEvent{W: w, H: h})
		if !p.Do(ctx, func(*engine.Doc) {}) {
			return nil, timeout
		}
		return t.rect(), nil
	case "POST url", "POST back", "POST forward", "POST refresh":
		switch path {
		case "url":
			raw, _ := b["url"].(string)
			u, err := url.Parse(raw)
			if err != nil || !(raw == "about:blank" || u.Scheme == "data" || (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "") {
				return nil, invalid("unsupported URL")
			}
			p.Navigate(raw)
		case "back":
			p.Back()
		case "forward":
			p.Forward()
		case "refresh":
			p.Reload()
		}
		return nil, s.wait(ctx, p)
	case "GET url", "GET title":
		var info engine.AgentInfo
		if !p.Do(ctx, func(d *engine.Doc) { info = d.AgentInfo() }) {
			return nil, timeout
		}
		if path == "url" {
			return info.URL, nil
		}
		return info.Title, nil
	case "GET source":
		return s.script(ctx, t, "return document.documentElement.outerHTML", nil, false)
	case "POST execute/sync", "POST execute/async":
		body, ok := b["script"].(string)
		args, valid := b["args"].([]any)
		if !ok || !valid {
			return nil, invalid("expected script and args")
		}
		return s.script(ctx, t, body, args, path == "execute/async")
	case "GET screenshot":
		img, err := p.Snapshot(false)
		var buf bytes.Buffer
		if err != nil || img == nil || png.Encode(&buf, img) != nil {
			return nil, &fault{"unable to capture screen", "snapshot failed"}
		}
		return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
	case "POST frame":
		if b["id"] != nil {
			return nil, &fault{"no such frame", "only top-level contexts supported"}
		}
		return nil, nil
	case "POST frame/parent":
		return nil, nil
	case "POST actions":
		return nil, s.actions(ctx, t, b)
	case "DELETE actions":
		t.input.release(p)
		return nil, nil
	}
	if path == "cookie" || strings.HasPrefix(path, "cookie/") {
		return s.cookies(ctx, t, method, path, b)
	}
	if path == "element" || path == "elements" || strings.HasPrefix(path, "element/") {
		return s.element(ctx, t, method, path, b)
	}
	return nil, unknown
}

// Wait for load, not network idle. Test pages can animate and fetch forever.
func (s *session) wait(ctx context.Context, p *engine.Page) *fault {
	ctx, cancel := context.WithTimeout(ctx, s.duration("pageLoad"))
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			p.Stop()
			return timeout
		case <-tick.C:
			var ready bool
			if !p.Do(ctx, func(d *engine.Doc) { i := d.AgentInfo(); ready = i.URL != "" && !i.Loading && i.PendingURL == "" }) {
				p.Stop()
				return timeout
			}
			if ready {
				return nil
			}
		}
	}
}
