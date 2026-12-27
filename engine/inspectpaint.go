package engine

import (
	"fmt"
	"image"
	"strings"
)

// These are the regions the page loop repainted or recomposited, before
// pixel comparison with the last frame. Do not copy pixels, touch compositor
// buffers, or consume the UI's damage. Keep the last few frames with work
// so a no-op frame cannot erase the change a developer wants to see.
const (
	inspectPaintFrames = 6
	inspectPaintRects  = 12
)

type inspectPaintFrame struct {
	seq, w, h, scroll, count int
	partial                  bool
	fallback                 string
	rects                    [inspectPaintRects]image.Rectangle
}

// Owned by a top document, never shared across tabs or navigations.
// A skipped/superseded frame has no present call and is simply overwritten.
type inspectPaintLog struct {
	next                          inspectPaintFrame
	history                       [inspectPaintFrames]inspectPaintFrame
	head, total, tiled, unchanged int
	fallbacks                     map[string]int
}

func (ds *docState) beginInspectPaint() {
	if ds.inspectPaint == nil {
		if ds.p.cfg.Inspect == nil || ds.parent != nil || agentInternal(ds) {
			return
		}
		ds.inspectPaint = &inspectPaintLog{}
	}
	f := &ds.inspectPaint.next
	f.partial, f.count, f.scroll, f.fallback = false, 0, 0, ""
}

func (l *inspectPaintLog) regions(devs []image.Rectangle, scroll int) {
	if l == nil {
		return
	}
	l.next.partial, l.next.scroll, l.next.count = true, scroll, len(devs)
	copy(l.next.rects[:], devs)
}

func (l *inspectPaintLog) present(w, h int) {
	if l == nil || w <= 0 || h <= 0 {
		return
	}
	l.total++
	f := &l.next
	if f.fallback == "" {
		l.tiled++
	} else {
		if l.fallbacks == nil {
			l.fallbacks = make(map[string]int)
		}
		if len(l.fallbacks) < 32 || l.fallbacks[f.fallback] > 0 {
			l.fallbacks[f.fallback]++
		}
	}
	if f.partial && f.count == 0 && f.scroll == 0 {
		l.unchanged++
		return
	}
	f.seq, f.w, f.h = l.total, w, h
	if !f.partial {
		f.rects[0], f.count = image.Rect(0, 0, w, h), 1
	}
	l.history[l.head] = *f
	l.head = (l.head + 1) % inspectPaintFrames
}

type inspectDamageView struct {
	history                  []inspectPaintFrame
	Frames                   []int
	Selected, Width, Height  int
	Seq, W, H, Scroll, Count int
	Full, Limited            bool
	Fallback                 string
	Rects                    []inspectDamageRect
	Text                     string
}

type inspectDamageRect struct {
	X, Y, W, H int
	Label      string
}

func (l *inspectPaintLog) damage(seq int) (v inspectDamageView) {
	if l == nil {
		return
	}
	history := make([]inspectPaintFrame, 0, inspectPaintFrames)
	for i := range inspectPaintFrames {
		f := &l.history[(l.head+inspectPaintFrames-1-i)%inspectPaintFrames]
		if f.seq == 0 {
			break
		}
		history = append(history, *f)
	}
	return inspectFrameDamage(history, seq)
}

// Choose from the history the user actually saw. A busy renderer can
// replace all six frames before a click reaches the page loop.
func inspectFrameDamage(history []inspectPaintFrame, seq int) (v inspectDamageView) {
	v.history = history
	for i := range history {
		f := &history[i]
		v.Frames = append(v.Frames, f.seq)
		if f.seq == seq {
			v.Selected = seq
		}
		if v.Seq != 0 && f.seq != seq {
			continue
		}
		v.Seq, v.W, v.H, v.Scroll, v.Count = f.seq, f.w, f.h, f.scroll, f.count
		v.Full, v.Limited = !f.partial, f.count > len(f.rects)
		v.Fallback = agentClean(f.fallback, 128)
		scale := min(168/float64(f.w), 84/float64(f.h))
		v.Width, v.Height = max(1, int(float64(f.w)*scale)), max(1, int(float64(f.h)*scale))
		v.Rects = nil
		var text []string
		for _, r := range f.rects[:min(f.count, len(f.rects))] {
			r = r.Intersect(image.Rect(0, 0, f.w, f.h))
			if r.Empty() {
				continue
			}
			label := fmt.Sprintf("(%d, %d) %d × %d", r.Min.X, r.Min.Y, r.Dx(), r.Dy())
			x, y := int(float64(r.Min.X)*scale), int(float64(r.Min.Y)*scale)
			v.Rects = append(v.Rects, inspectDamageRect{min(v.Width-1, x), min(v.Height-1, y),
				max(1, int(float64(r.Dx())*scale)), max(1, int(float64(r.Dy())*scale)), label})
			text = append(text, label)
		}
		v.Text = strings.Join(text, " · ")
	}
	return v
}

const inspectDamageHTML = `
{{with .Damage}}
{{if .Seq}}
<div class="damage">
<div class="viewport" style="width:{{.Width}}px;height:{{.Height}}px" aria-hidden="true">{{range .Rects}}<span title="{{.Label}}" style="left:{{.X}}px;top:{{.Y}}px;width:{{.W}}px;height:{{.H}}px"></span>{{end}}</div>
<div class="regions">
<strong>{{T "inspectpage.invalidations" "Repaint regions"}} · #{{.Seq}}</strong> · {{.W}} × {{.H}} {{T "inspectpage.device_px" "device pixels"}}
{{if .Fallback}} · {{T "inspectpage.direct" "Direct paint"}} ({{.Fallback}}){{else}} · {{T "inspectpage.tiled" "Tiled"}}{{end}}
{{if .Scroll}} · ΔY {{.Scroll}}{{end}}
<div class="mono">{{if .Full}}{{T "inspectpage.full_frame" "Full frame"}}{{else}}{{.Text}}{{if .Limited}} … ({{.Count}}){{end}}{{end}}</div>
<div class="bar">{{T "inspectpage.recent_frames" "Recent repaints"}}
<button class="link" name="frame" value="0" type="submit">{{T "inspectpage.latest" "Latest"}}</button>
{{$seq:=.Seq}}{{range .Frames}}<button class="link" name="frame" value="{{.}}" type="submit"{{if eq $seq .}} aria-current="true"{{end}}>#{{.}}</button>{{end}}</div>
</div></div>
{{if .Selected}}<p class="hint">{{T "inspectpage.frame_scope" "The selected repaint changes the region map. Commands belong to the displayed snapshot."}}</p>{{end}}
{{else}}<p class="hint">{{T "inspectpage.no_repaints" "No page-loop repaints recorded for this document."}}</p>{{end}}
{{end}}
`
