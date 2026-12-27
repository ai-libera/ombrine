package engine

import (
	"math"
	"net/url"
	"strconv"
	"sync/atomic"
)

// A preview belongs to the inspector that enabled it. Only the inspected
// page loop changes layout. Closing the inspector cancels queued actions.
type inspectResponsiveSession struct {
	page   *Page
	gen    uint64
	closed atomic.Bool
}

type inspectResponsive struct {
	Available, Active, Touch bool
	Width, Height            int
}

func (r inspectResponsive) signature(h *fnvHash) {
	h.bool(r.Available, r.Active, r.Touch)
	h.int(int64(r.Width))
	h.int(int64(r.Height))
}

func (ds *docState) inspectResponsiveSnapshot() inspectResponsive {
	p := ds.p
	if ds.parent != nil || p.vv.on || ds.pdf != nil || agentInternal(ds) {
		return inspectResponsive{}
	}
	vp := ds.viewport()
	return inspectResponsive{Available: true, Active: p.responsive.owner != nil, Touch: p.responsive.touch, Width: int(math.Round(vp.W)), Height: int(math.Round(vp.H))}
}

func (st *inspectDoc) clearResponsive() {
	s := st.responsive
	if s == nil {
		return
	}
	st.responsive = nil
	s.closed.Store(true)
	p := s.page
	p.post("internal-page", func() {
		if p.responsive.owner == s {
			p.restoreResponsive()
		}
	})
}

func (st *inspectDoc) responsiveAction(tgt InspectTarget, q url.Values) {
	if tgt == nil || !st.snap.Responsive.Available || st.snap.Internal || !st.snap.Answered {
		return
	}
	p := tgt.Page()
	if p == nil || p != st.snap.page {
		return
	}
	r := st.snap.Responsive
	w, h := r.Width, r.Height
	switch lastValue(q["cmd"]) {
	case "restore":
		st.clearResponsive()
		return
	case "phone":
		w, h = 390, 844
	case "tablet":
		w, h = 768, 1024
	case "laptop":
		w, h = 1366, 768
	case "rotate":
		if !r.Active {
			return
		}
		w, h = h, w
	case "touch":
		if !r.Active {
			return
		}
		r.Touch = !r.Touch
	case "apply", "":
		w, _ = strconv.Atoi(lastValue(q["width"]))
		h, _ = strconv.Atoi(lastValue(q["height"]))
	default:
		return
	}
	if w < 160 || w > 2560 || h < 160 || h > 2560 {
		return
	}
	s := st.responsive
	if s == nil || s.page != p || s.gen != st.snap.gen {
		st.clearResponsive()
		s = &inspectResponsiveSession{page: p, gen: st.snap.gen}
		st.responsive = s
	}
	p.post("internal-page", func() {
		if s.closed.Load() || p.cur == nil || p.cur.gen != s.gen || !p.cur.inspectResponsiveSnapshot().Available {
			return
		}
		v := &p.responsive
		if v.owner == nil {
			v.winW, v.winH = p.devW, p.devH
		}
		touchChanged := v.touch != r.Touch
		v.owner, v.width, v.height, v.touch = s, w, h, r.Touch
		if touchChanged {
			p.responsiveTouchChanged(v.touch)
		}
		p.fitResponsive()
	})
}

func (ds *docState) responsiveTouch() bool {
	// A new document can be constructed before install restores the window.
	v := &ds.p.responsive
	return v.touch && v.owner != nil && ds.top().gen == v.owner.gen
}

// Preserve the actual window size across dock drags, zoom changes and
// OS resizes. Paint at a fitting scale so input stays in frame pixels.
type responsiveViewport struct {
	owner                     *inspectResponsiveSession
	winW, winH, width, height int
	touch                     bool
	frame                     atomic.Pointer[responsiveFrame]
}

type responsiveFrame struct {
	w, h  int
	touch bool
}

// ResponsivePreview returns the active preview's bounds in device pixels
// and whether to send mouse drags as touch input. A zero width means off.
func (p *Page) ResponsivePreview() (w, h int, touch bool) {
	if f := p.responsive.frame.Load(); f != nil {
		return f.w, f.h, f.touch
	}
	return 0, 0, false
}

func (p *Page) fitResponsive() {
	v := &p.responsive
	p.dpr = min(p.pageDPR, float64(v.winW)/float64(v.width), float64(v.winH)/float64(v.height))
	p.devW = max(1, int(math.Round(float64(v.width)*p.dpr)))
	p.devH = max(1, int(math.Round(float64(v.height)*p.dpr)))
	v.frame.Store(&responsiveFrame{p.devW, p.devH, v.touch})
	p.responsiveChanged()
}

func (p *Page) restoreResponsive() {
	v := &p.responsive
	if v.owner == nil {
		return
	}
	if v.touch {
		p.responsiveTouchChanged(false)
	}
	v.owner, v.touch = nil, false
	p.devW, p.devH, p.dpr = v.winW, v.winH, p.pageDPR
	v.frame.Store(nil)
	p.responsiveChanged()
}

func (p *Page) responsiveTouchChanged(on bool) {
	for _, ds := range p.allDocs() {
		if w, ok := ds.win.(*webWindow); ok && !w.Closed() {
			w.SetTouchPreview(on)
		}
	}
}

func (p *Page) responsiveChanged() {
	p.comp.invalidate()
	for _, ds := range p.allDocs() {
		ds.viewportChanged()
	}
	p.invalidate()
}

const inspectResponsiveTab = `<button type="submit" name="view" value="responsive"{{if eq .View "responsive"}} class="on" aria-current="page"{{end}}>{{T "inspectpage.responsive" "Responsive"}}</button>`

const inspectResponsivePanel = `{{if eq .View "responsive"}}<section id="responsive">
{{if .Responsive.Available}}
<form class="bar" method="post" action="about:inspect">
<input type="hidden" name="op" value="responsive"><input type="hidden" name="document" value="{{.Document}}">
<button type="submit" name="cmd" value="phone">{{T "inspectpage.phone" "Phone"}} · 390 × 844</button>
<button type="submit" name="cmd" value="tablet">{{T "inspectpage.tablet" "Tablet"}} · 768 × 1024</button>
<button type="submit" name="cmd" value="laptop">{{T "inspectpage.laptop" "Laptop"}} · 1366 × 768</button>
{{if .Responsive.Active}}<button type="submit" name="cmd" value="rotate">{{T "inspectpage.rotate" "Rotate"}}</button>
<button type="submit" name="cmd" value="touch" aria-pressed="{{.Responsive.Touch}}">{{if .Responsive.Touch}}{{T "inspectpage.mouse" "Use mouse"}}{{else}}{{T "inspectpage.touch" "Simulate touch"}}{{end}}</button>
<button type="submit" name="cmd" value="restore">{{T "inspectpage.restore_view" "Restore window size"}}</button>{{end}}
</form>
<form class="bar" method="post" action="about:inspect">
<input type="hidden" name="op" value="responsive"><input type="hidden" name="document" value="{{.Document}}">
<label>{{T "inspectpage.vw" "Width"}} <input style="width:72px" name="width" type="number" min="160" max="2560" value="{{.Responsive.Width}}" required></label>
<label>{{T "inspectpage.vh" "Height"}} <input style="width:72px" name="height" type="number" min="160" max="2560" value="{{.Responsive.Height}}" required></label>
<button type="submit" name="cmd" value="apply">{{T "inspectpage.resize" "Resize"}}</button>
<strong>{{.Responsive.Width}} × {{.Responsive.Height}} CSS px</strong></form>
<p class="hint">{{T "inspectpage.fit_hint" "Choose 160–2560 CSS pixels per side. The preview fits the window and resets on navigation."}}</p>
{{else}}<p class="note">{{T "inspectpage.preview_off" "Preview is available for web pages in desktop windows."}}</p>{{end}}
</section>{{end}}`
