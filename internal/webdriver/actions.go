package webdriver

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"browser/engine"
	"browser/platform"
)

type mouseState struct{ x, y, buttons int }

type input struct {
	mice     map[string]*mouseState
	mods     platform.Mods
	held     []string
	contacts []contact
}

var special = map[string]string{
	"\ue003": "Backspace",
	"\ue004": "Tab",
	"\ue006": "Enter",
	"\ue007": "Enter",
	"\ue008": "Shift",
	"\ue009": "Control",
	"\ue00a": "Alt",
	"\ue00c": "Escape",
	"\ue00d": " ",
	"\ue00e": "PageUp",
	"\ue00f": "PageDown",
	"\ue010": "End",
	"\ue011": "Home",
	"\ue012": "ArrowLeft",
	"\ue013": "ArrowUp",
	"\ue014": "ArrowRight",
	"\ue015": "ArrowDown",
	"\ue016": "Insert",
	"\ue017": "Delete",
	"\ue03d": "Meta", "\n": "Enter", "\t": "Tab",
}
var modifiers = map[string]platform.Mods{"Shift": platform.ModShift, "Control": platform.ModCtrl, "Alt": platform.ModAlt, "Meta": platform.ModMeta}

func (i *input) key(p *engine.Page, v string, down bool) *fault {
	if utf8.RuneCountInString(v) != 1 {
		return invalid("expected one key")
	}
	key := special[v]
	if key == "" {
		key = v
	}
	mod := modifiers[key]
	repeat := false
	for j, k := range i.held {
		if k == v {
			if !down {
				i.held = append(i.held[:j], i.held[j+1:]...)
			}
			repeat = true
			break
		}
	}
	if down {
		if !repeat {
			if len(i.held) >= 128 {
				return invalid("too many pressed keys")
			}
			i.held = append(i.held, v)
		}
		i.mods |= mod
	} else {
		if !repeat {
			return nil
		}
		i.mods &^= mod
	}
	code := key
	if mod != 0 {
		code += "Left"
	} else if key == " " {
		code = "Space"
	} else if len(key) == 1 {
		upper := strings.ToUpper(key)
		if upper >= "A" && upper <= "Z" {
			code = "Key" + upper
			if i.mods.Shift() {
				key = upper
			}
		} else if key >= "0" && key <= "9" {
			code = "Digit" + key
		}
	}
	ev := platform.KeyEvent{Down: down, Key: key, Code: code, Mods: i.mods, Repeat: down && repeat}
	if down && utf8.RuneCountInString(key) == 1 && !i.mods.Ctrl() && !i.mods.Meta() && !i.mods.Alt() {
		ev.Text = key
	}
	p.SendInput(ev)
	return nil
}

var masks = []int{1, 4, 2, 8, 16}

func (i *mouseState) send(p *engine.Page, kind platform.MouseKind, button int, mods platform.Mods) {
	if kind == platform.MouseDown {
		i.buttons |= masks[button]
	} else if kind == platform.MouseUp {
		i.buttons &^= masks[button]
	}
	p.SendInput(platform.MouseEvent{X: i.x, Y: i.y, Button: button, Buttons: i.buttons, Mods: mods, Kind: kind})
}
func (i *input) release(p *engine.Page) {
	if len(i.contacts) > 0 {
		p.SendInput(platform.TouchEvent{Phase: platform.TouchCancel, Changed: -1})
	}
	for _, mouse := range i.mice {
		for b, m := range masks {
			if mouse.buttons&m != 0 {
				mouse.send(p, platform.MouseUp, b, i.mods)
			}
		}
	}
	for j := len(i.held) - 1; j >= 0; j-- {
		i.key(p, i.held[j], false)
	}
	*i = input{}
}
func sendKeys(ctx context.Context, p *engine.Page, text string) *fault {
	var i input
	defer i.release(p)
	for _, r := range text {
		if r == '\ue000' {
			i.release(p)
			continue
		}
		v := string(r)
		if f := i.key(p, v, true); f != nil {
			return f
		}
		if modifiers[special[v]] == 0 {
			i.key(p, v, false)
		}
		if !p.Do(ctx, func(*engine.Doc) {}) {
			return timeout
		}
	}
	return nil
}

type source struct {
	id, kind, tool string
	steps          []any
}

func (s *session) actions(ctx context.Context, t *window, b object) *fault {
	raw, ok := b["actions"].([]any)
	if !ok || len(raw) > 64 {
		return invalid("invalid action sources")
	}
	sources := []source{}
	ticks, total := 0, 0
	seen := map[string]bool{}
	for _, v := range raw {
		m, _ := v.(object)
		id, _ := m["id"].(string)
		kind, _ := m["type"].(string)
		steps, ok := m["actions"].([]any)
		total += len(steps)
		if !ok || total > 8192 || len(steps) > 4096 || seen[id] || id == "" || kind != "key" && kind != "pointer" && kind != "wheel" && kind != "none" {
			return invalid("invalid action source")
		}
		tool := "mouse"
		if params, ok := m["parameters"].(object); ok && params["pointerType"] != nil {
			tool, _ = params["pointerType"].(string)
			if tool != "mouse" && tool != "touch" && tool != "pen" {
				return invalid("invalid pointer type")
			}
		}
		if len(id) > 256 {
			return invalid("source id too long")
		}
		seen[id] = true
		sources = append(sources, source{id, kind, tool, steps})
		ticks = max(ticks, len(steps))
	}
	for j := 0; j < ticks; j++ {
		delay := 0
		for _, src := range sources {
			if j >= len(src.steps) {
				continue
			}
			a, _ := src.steps[j].(object)
			if v, has := a["duration"]; has {
				n, ok := number(v, 0, 60000)
				if !ok {
					return invalid("invalid duration")
				}
				delay = max(delay, n)
			}
			if f := t.perform(ctx, src, a); f != nil {
				return f
			}
		}
		if !t.page.Do(ctx, func(*engine.Doc) {}) {
			return timeout
		}
		if delay > 0 {
			select {
			case <-ctx.Done():
				return timeout
			case <-time.After(time.Duration(delay) * time.Millisecond):
			}
		}
	}
	return nil
}

func (t *window) perform(ctx context.Context, src source, a object) *fault {
	kind := src.kind
	typ, _ := a["type"].(string)
	if typ == "pause" {
		return nil
	}
	i := &t.input
	var mouse *mouseState
	if kind == "pointer" && src.tool == "mouse" {
		if i.mice == nil {
			i.mice = make(map[string]*mouseState)
		}
		mouse = i.mice[src.id]
		if mouse == nil {
			if len(i.mice) >= 64 {
				return invalid("too many pointer sources")
			}
			mouse = new(mouseState)
			i.mice[src.id] = mouse
		}
	}
	switch kind + " " + typ {
	case "key keyDown", "key keyUp":
		v, _ := a["value"].(string)
		return i.key(t.page, v, typ == "keyDown")
	case "pointer pointerDown", "pointer pointerUp":
		b, ok := number(a["button"], 0, 4)
		if !ok {
			return invalid("invalid button")
		}
		if src.tool != "mouse" {
			return i.contact(t.page, src, typ, 0, 0)
		}
		k := platform.MouseDown
		if typ == "pointerUp" {
			k = platform.MouseUp
		}
		mouse.send(t.page, k, b, i.mods)
	case "pointer pointerMove", "wheel scroll":
		x, ok := number(a["x"], -100000, 100000)
		y, valid := number(a["y"], -100000, 100000)
		if !ok || !valid {
			return invalid("invalid coordinates")
		}
		if origin, ok := a["origin"].(object); ok {
			id, _ := origin[engine.WebDriverElement].(string)
			cx, cy, f := t.center(ctx, id, "")
			if f != nil {
				return f
			}
			x += cx
			y += cy
		} else if a["origin"] == "pointer" && kind == "pointer" {
			if src.tool == "mouse" {
				x += mouse.x
				y += mouse.y
			} else {
				for _, c := range i.contacts {
					if c.id == src.id {
						x += int(c.point.X)
						y += int(c.point.Y)
					}
				}
			}
		} else if a["origin"] != nil && a["origin"] != "viewport" {
			return invalid("invalid origin")
		}
		if x < 0 || y < 0 || x >= t.w || y >= t.h {
			return &fault{"move target out of bounds", "outside viewport"}
		}
		if kind == "wheel" {
			dx, ok := number(a["deltaX"], -1000000, 1000000)
			dy, valid := number(a["deltaY"], -1000000, 1000000)
			if !ok || !valid {
				return invalid("invalid delta")
			}
			t.page.SendInput(platform.WheelEvent{X: x, Y: y, DX: float64(dx), DY: float64(dy), Mods: i.mods})
		} else {
			if src.tool != "mouse" {
				return i.contact(t.page, src, typ, x, y)
			}
			mouse.x, mouse.y = x, y
			mouse.send(t.page, platform.MouseMove, 0, i.mods)
		}
	default:
		return invalid("unsupported action")
	}
	return nil
}

// A touch packet carries every active contact, including the one being lifted.
type contact struct {
	id        string
	point     platform.TouchPoint
	down, tap bool
}

func (i *input) contact(p *engine.Page, src source, typ string, x, y int) *fault {
	idx := 0
	for idx < len(i.contacts) && i.contacts[idx].id != src.id {
		idx++
	}
	if idx == len(i.contacts) {
		if idx >= platform.MaxTouchPoints {
			return invalid("too many touch sources")
		}
		tool := platform.ToolFinger
		if src.tool == "pen" {
			tool = platform.ToolStylus
		}
		i.contacts = append(i.contacts, contact{id: src.id, point: platform.TouchPoint{ID: idx, Tool: tool, Pressure: 1}})
	}
	c := &i.contacts[idx]
	ev := platform.TouchEvent{Mods: i.mods, Changed: -1, Time: time.Now().UnixMilli()}
	switch typ {
	case "pointerMove":
		c.point.X, c.point.Y = float64(x), float64(y)
		c.tap = false
		if !c.down {
			return nil
		}
		ev.Phase = platform.TouchMove
	case "pointerDown":
		if c.down {
			return nil
		}
		c.down, c.tap = true, true
		ev.Phase = platform.TouchStart
	case "pointerUp":
		if !c.down {
			return nil
		}
		ev.Phase = platform.TouchEnd
	}
	for j, v := range i.contacts {
		if v.down {
			if j == idx && ev.Phase != platform.TouchMove {
				ev.Changed = len(ev.Points)
			}
			ev.Points = append(ev.Points, v.point)
		}
	}
	if len(ev.Points) > 1 {
		for j := range i.contacts {
			i.contacts[j].tap = false
		}
	}
	p.SendInput(ev)
	if typ == "pointerUp" {
		c.down = false
		if c.tap {
			p.Tap(int(c.point.X), int(c.point.Y), i.mods)
		}
	}
	return nil
}
