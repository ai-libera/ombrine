package webdriver

import (
	"context"
	"strings"
	"time"

	"browser/engine"
	"browser/platform"
)

const findScript = `
let [root,using,value]=arguments;
root=root||document;
let nodes;
if(using==="css selector") nodes=root.querySelectorAll(value);
else if(using==="tag name") nodes=root.getElementsByTagName(value);
else if(using==="xpath"){
 let r=document.evaluate(value,root,null,7,null);
 nodes=[];
 for(let i=0;i<Math.min(4096,r.snapshotLength);i++) nodes.push(r.snapshotItem(i));
}else nodes=Array.from(root.querySelectorAll("a")).filter(a=>using==="link text"?a.innerText.trim()===value:a.innerText.includes(value));
return Array.from(nodes).slice(0,4096);
`

func (s *session) find(ctx context.Context, t *window, root any, many bool, b object) (any, *fault) {
	using, _ := b["using"].(string)
	value, ok := b["value"].(string)
	if !ok || len(value) > 65536 {
		return nil, invalid("invalid selector")
	}
	switch using {
	case "css selector", "tag name", "link text", "partial link text", "xpath":
	default:
		return nil, invalid("unsupported locator")
	}
	deadline := time.Now().Add(s.duration("implicit"))
	for {
		v, f := s.script(ctx, t, findScript, []any{root, using, value}, false)
		if f != nil {
			if f.code == "javascript error" {
				f.code = "invalid selector"
			}
			return nil, f
		}
		a, ok := v.([]any)
		if !ok {
			return nil, &fault{"invalid selector", "invalid result"}
		}
		if len(a) > 0 || !time.Now().Before(deadline) {
			if many {
				return a, nil
			}
			if len(a) == 0 {
				return nil, &fault{"no such element", "element not found"}
			}
			return a[0], nil
		}
		select {
		case <-ctx.Done():
			return nil, timeout
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (t *window) center(ctx context.Context, id, op string) (int, int, *fault) {
	ref, ok := strings.CutPrefix(id, t.id+"-")
	stale := &fault{"stale element reference", "element no longer available"}
	if !ok {
		return 0, 0, stale
	}
	width, height := t.w, t.h
	var x, y int
	var f *fault
	if !t.page.Do(ctx, func(d *engine.Doc) {
		n, err := d.AgentResolve(ref)
		if err != nil || n.OwnerDocument != d.Document() {
			f = stale
			return
		}
		e := d.AgentScrollIntoView(n)
		r := e.Rect
		x = int((max(0, r.Min.X) + min(float64(width), r.Max.X)) / 2)
		y = int((max(0, r.Min.Y) + min(float64(height), r.Max.Y)) / 2)
		if !e.InViewport || op != "" && !e.Enabled || op == "value" && !d.AgentFocus(n) {
			f = &fault{"element not interactable", "cannot interact with element"}
			return
		}
		if op == "click" && !n.Contains(d.AgentHitTest(float64(x), float64(y))) {
			f = &fault{"element click intercepted", "another element covers the center"}
		}
	}) {
		return 0, 0, timeout
	}
	return x, y, f
}
func (s *session) element(ctx context.Context, t *window, method, path string, b object) (any, *fault) {
	if path == "element/active" && method == "GET" {
		return s.script(ctx, t, "return document.activeElement", nil, false)
	}
	var root any
	if rest, ok := strings.CutPrefix(path, "element/"); ok {
		id, op, _ := strings.Cut(rest, "/")
		root = object{engine.WebDriverElement: id}
		path = op
		if method == "POST" && (op == "click" || op == "value") {
			x, y, f := t.center(ctx, id, op)
			if f != nil {
				return nil, f
			}
			if op == "click" {
				for _, kind := range []platform.MouseKind{platform.MouseMove, platform.MouseDown, platform.MouseUp} {
					ev := platform.MouseEvent{X: x, Y: y, Kind: kind}
					if kind == platform.MouseDown {
						ev.Buttons = 1
					}
					t.page.SendInput(ev)
				}
				return nil, s.wait(ctx, t.page)
			}
			text, ok := b["text"].(string)
			if !ok || len(text) > 8192 {
				return nil, invalid("invalid text")
			}
			return nil, sendKeys(ctx, t.page, text)
		}
		if method == "GET" {
			key, arg, _ := strings.Cut(op, "/")
			expr := map[string]string{"text": "e.innerText", "name": "e.localName", "rect": "e.getBoundingClientRect().toJSON()", "attribute": "e.getAttribute(k)", "property": "e[k]", "enabled": "!e.disabled", "selected": "!!(e.checked||e.selected)", "css": "getComputedStyle(e).getPropertyValue(k)"}[key]
			if expr != "" {
				return s.script(ctx, t, "let [e,k]=arguments;return "+expr, []any{root, arg}, false)
			}
		}
	}
	if method == "POST" && (path == "element" || path == "elements") {
		return s.find(ctx, t, root, path == "elements", b)
	}
	return nil, unknown
}
