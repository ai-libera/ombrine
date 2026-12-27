package engine

import (
	"fmt"
	"strings"
	"testing"

	"browser/platform"
)

// Autoscrolling of selection drags (selscroll.go). The pointer rests past
// the edge in all of these: one move, then rendering steps scroll.

// selLines is n lines of 20px, "line 0 end" and so on.
func selLines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "<div>line %d end</div>", i)
	}
	return b.String()
}

func (tp *testPage) selScrolling() bool {
	on := false
	tp.do(func(d *Doc) { on = d.ds.in.selScroll.on })
	return on
}

func TestSelectionAutoscrollPage(t *testing.T) {
	tp := loadPage(t, selLines(300))
	tp.moveSync(20, 50, 0)
	tp.mouseAt(platform.MouseDown, 20, 50, 1)
	tp.moveSync(60, 640, 1)
	tp.waitFor("scrolling down", func(d *Doc) bool { return d.ds.scrollY > 200 })
	var sel string
	tp.do(func(d *Doc) { sel = d.Document().Selection().String() })
	if !strings.Contains(sel, "line 35 end") {
		t.Errorf("the selection did not follow: it ends with %q", sel[max(0, len(sel)-40):])
	}
	// back inside: it stops, with the button still held
	tp.moveSync(60, 300, 1)
	if tp.selScrolling() {
		t.Error("scrolls with the pointer inside")
	}
	// past the top edge: back up to the start, where it stops by itself
	tp.moveSync(60, -300, 1)
	tp.waitFor("scrolling up", func(d *Doc) bool { return d.ds.scrollY == 0 && !d.ds.in.selScroll.on })
	// the release ends it
	tp.moveSync(60, 640, 1)
	tp.waitFor("scrolling down again", func(d *Doc) bool { return d.ds.scrollY > 0 })
	tp.mouseAt(platform.MouseUp, 60, 640, 0)
	if tp.selScrolling() {
		t.Error("scrolls after the release")
	}
	tp.idle()
}

// Inside the window's edge zone only a drag towards the edge scrolls.
func TestSelectionAutoscrollEdgeZone(t *testing.T) {
	tp := loadPage(t, selLines(300))
	tp.moveSync(20, 590, 0)
	tp.mouseAt(platform.MouseDown, 20, 590, 1)
	tp.moveSync(70, 591, 1)
	if tp.selScrolling() {
		t.Error("a drag along the last line scrolls")
	}
	tp.mouseAt(platform.MouseUp, 70, 591, 0)
	tp.moveSync(20, 300, 0)
	tp.mouseAt(platform.MouseDown, 20, 300, 1)
	tp.moveSync(70, 597, 1)
	tp.waitFor("scrolling", func(d *Doc) bool { return d.ds.scrollY > 40 })
	tp.mouseAt(platform.MouseUp, 70, 597, 0)
	tp.idle()
}

func TestSelectionAutoscrollContainer(t *testing.T) {
	tp := loadPage(t, `<div id=box style="height:100px;overflow:auto">`+selLines(300)+`</div><p>after</p>`+selLines(100))
	tp.moveSync(20, 30, 0)
	tp.mouseAt(platform.MouseDown, 20, 30, 1)
	tp.moveSync(20, 140, 1)
	var sel string
	tp.waitFor("the box scrolling", func(d *Doc) bool {
		_, y := d.ds.layoutTree().ScrollPosition(d.ds.doc.GetElementByID("box"))
		sel = d.Document().Selection().String()
		return y > 100
	})
	if strings.Contains(sel, "after") {
		t.Error("the selection left the box while it scrolls")
	}
	if !strings.Contains(sel, "line 8 end") {
		t.Errorf("the selection did not follow: %q", sel)
	}
	tp.mouseAt(platform.MouseUp, 20, 140, 0)
	tp.idle()
	wantJS(t, tp, "scrollY", "0")
}

func TestSelectionAutoscrollTextarea(t *testing.T) {
	tp := loadPage(t, `<textarea id=ta style="`+taStyle+`;padding:0;height:60px">`+strings.Repeat("abc\n", 100)+`</textarea>`+selLines(100))
	tp.moveSync(2, 10, 0)
	tp.mouseAt(platform.MouseDown, 2, 10, 1)
	tp.moveSync(2, 100, 1)
	tp.waitFor("the textarea scrolling", func(d *Doc) bool {
		_, y := d.ds.layoutTree().ScrollPosition(d.ds.doc.GetElementByID("ta"))
		return y > 100
	})
	tp.mouseAt(platform.MouseUp, 2, 100, 0)
	tp.idle()
	wantJS(t, tp, "ta.selectionStart", "0")
	wantJS(t, tp, "ta.selectionEnd>=24", "true") // past the 6th line
	wantJS(t, tp, "scrollY", "0")
}
