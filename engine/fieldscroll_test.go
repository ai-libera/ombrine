package engine

import (
	"strconv"
	"strings"
	"testing"
)

const fieldScrollText = "The quick brown fox jumps over the lazy dog. "

// jsFloat evaluates expr on tp and parses the number it returns.
func jsFloat(t *testing.T, tp *testPage, expr string) float64 {
	t.Helper()
	s := evalJS(tp, expr)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatalf("%s = %s, not a number", expr, s)
	}
	return v
}

// A textarea reports the height of its wrapped text in scrollHeight, and
// keeps its outer size when the text starts to overflow: the scrollbar
// takes its room from the content box.
func TestTextareaScrollHeight(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<textarea id=a rows=4 cols=30 style="letter-spacing:3px"></textarea>`)
	tp.idle()
	w0 := jsFloat(t, tp, "a.offsetWidth")
	h0 := jsFloat(t, tp, "a.offsetHeight")
	cw0 := jsFloat(t, tp, "a.clientWidth")
	tp.click("a")
	tp.typeText(strings.Repeat(fieldScrollText, 4))
	tp.idle()
	sh, ch := jsFloat(t, tp, "a.scrollHeight"), jsFloat(t, tp, "a.clientHeight")
	if sh <= ch*2 {
		t.Errorf("scrollHeight %v for clientHeight %v: the text is not measured", sh, ch)
	}
	if w, h := jsFloat(t, tp, "a.offsetWidth"), jsFloat(t, tp, "a.offsetHeight"); w != w0 || h != h0 {
		t.Errorf("offset size %vx%v after overflow, %vx%v before", w, h, w0, h0)
	}
	if cw := jsFloat(t, tp, "a.clientWidth"); cw > cw0 {
		t.Errorf("clientWidth %v after overflow, %v before", cw, cw0)
	}
}

// A message box that sets its height to its scrollHeight on input grows
// with its text.
func TestTextareaAutoGrow(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<textarea id=b rows=1 cols=30 style="overflow:hidden;resize:none"
 oninput="this.style.height='auto';this.style.height=this.scrollHeight+'px'"></textarea>`)
	tp.idle()
	h0 := jsFloat(t, tp, "b.offsetHeight")
	tp.click("b")
	tp.typeText(strings.Repeat(fieldScrollText, 4))
	tp.idle()
	if h := jsFloat(t, tp, "b.offsetHeight"); h < 3*h0 {
		t.Errorf("offsetHeight %v after typing four lines' worth, %v before", h, h0)
	}
	if sh, ch := jsFloat(t, tp, "b.scrollHeight"), jsFloat(t, tp, "b.clientHeight"); sh > ch+1 {
		t.Errorf("scrollHeight %v > clientHeight %v after growing", sh, ch)
	}
}

// Typing past the bottom of a textarea scrolls it so that the caret stays
// in its content box.
func TestTextareaScrollCaret(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<textarea id=a rows=3 cols=20></textarea>`)
	tp.idle()
	tp.click("a")
	tp.typeText(strings.Repeat(fieldScrollText, 4))
	tp.idle()
	if st := jsFloat(t, tp, "a.scrollTop"); st <= 0 {
		t.Errorf("scrollTop %v after typing past the bottom", st)
	}
	tp.do(func(d *Doc) {
		n := d.ds.doc.GetElementByID("a")
		g, ok := d.ds.fieldGeometry(n)
		if !ok {
			t.Fatal("no field geometry")
		}
		r := d.ds.syncEdit(n)
		c := d.ds.caretRect(n, g, r, len(r))
		if c.Min.Y < g.content.Min.Y-1 || c.Max.Y > g.content.Max.Y+1 {
			t.Errorf("caret %v outside the content box %v", c, g.content)
		}
	})
}

// The caret of a field with letter-spacing stands after the spaced glyphs.
func TestFieldCaretLetterSpacing(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<input id=p value="abcdef" style="width:300px;font-size:16px">
<input id=s value="abcdef" style="width:300px;font-size:16px;letter-spacing:6px">`)
	tp.idle()
	var plain, spaced float64
	tp.do(func(d *Doc) {
		width := func(id string) float64 {
			n := d.ds.doc.GetElementByID(id)
			g, ok := d.ds.fieldGeometry(n)
			if !ok {
				t.Fatalf("#%s: no field geometry", id)
			}
			r := []rune(n.Value())
			return d.ds.caretRect(n, g, r, len(r)).Min.X - d.ds.caretRect(n, g, r, 0).Min.X
		}
		plain, spaced = width("p"), width("s")
	})
	if d := spaced - plain; d < 6*6-2 || d > 6*6+2 {
		t.Errorf("caret advance %v with letter-spacing 6px, %v without: want 36 more", spaced, plain)
	}
}
