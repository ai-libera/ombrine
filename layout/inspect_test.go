package layout

import (
	"math"
	"strings"
	"testing"

	"browser/css"
	"browser/internal/geom"
)

func TestInspectBoxes(t *testing.T) {
	p := layoutHTML(t, reset+`<style>#x::before { content:"X" }</style><div id=x>before<div id=y style="width:60px;height:24px;transform:translateX(12px)">inside</div>after</div><ul><li>one</li></ul>`, 300, 200)
	tr := p.tr
	y := p.doc.GetElementByID("y")
	window := tr.InspectBoxesFor(y, 2)
	if window.Match <= window.Offset || window.Match > window.Offset+len(window.Rows) || window.Offset == 0 || window.Limited {
		t.Fatalf("window %+v", window)
	}
	row := window.Rows[window.Match-window.Offset-1]
	if row.Kind != "block" || row.Node != y || !row.HasRect || row.Rect.Min.X != 0 || row.Rect.W() != 60 || row.Rect.H() != 24 || row.Other == 0 {
		t.Fatalf("box %+v", row)
	}
	command := tr.InspectPaint(row.Other-1, 1).Rows[0]
	if command.Node != y || command.Other != row.ID || command.Rect != row.Rect || !strings.Contains(command.Detail, "matrix(") {
		t.Fatalf("paint link %+v", command)
	}
	all := tr.InspectBoxes(0, 128)
	anon, marker, pseudo, text := false, false, false, false
	for i, r := range all.Rows {
		if r.ID != i+1 || r.Parent >= r.ID || r.Parent > 0 && all.Rows[r.Parent-1].Depth+1 != r.Depth {
			t.Fatalf("parent of %+v", r)
		}
		anon = anon || r.Anonymous && r.Kind == "block" && r.Model != nil
		marker = marker || strings.Contains(r.Detail, "::marker")
		pseudo = pseudo || strings.Contains(r.Detail, "::before")
		text = text || r.Kind == "text" && r.Node == y && r.HasRect && !r.Rect.Empty()
	}
	if !anon || !marker || !pseudo || !text {
		t.Fatalf("missing generated content: %+v", all)
	}
}

func TestInspectUsedBoxModel(t *testing.T) {
	p := layoutHTML(t, reset+`<div id=card style="display:inline-block;width:80px;height:53px;padding:3px 4px 5px 6px;border:2px solid;margin:7px 8px 9px 10px"></div>`, 300, 200)
	card := p.doc.GetElementByID("card")
	got := p.tr.InspectBoxesFor(card, 1)
	if len(got.Rows) != 1 || got.Match == 0 || got.Rows[0].Model == nil {
		t.Fatal(got)
	}
	r := got.Rows[0]
	want := InspectBoxModel{Margin: [4]float64{7, 8, 9, 10}, Border: [4]float64{2, 2, 2, 2},
		Padding: [4]float64{3, 4, 5, 6}, Width: 80, Height: 53}
	if *r.Model != want || r.Rect.W() != 94 || r.Rect.H() != 65 {
		t.Errorf("model=%+v rect=%+v", *r.Model, r.Rect)
	}
	r.Model.Width = 999
	if again := p.tr.InspectBoxesFor(card, 1).Rows[0].Model; *again != want {
		t.Errorf("modified live box: %+v", again)
	}
}

func TestInspectPaint(t *testing.T) {
	p := layoutHTML(t, reset+`<div style="width:150px;height:50px;overflow:hidden;border-radius:4px">
 <div id=x style="opacity:.5;filter:blur(2px);mix-blend-mode:multiply;width:80px">
 <div id=y style="opacity:.4;height:60px;background:orange"></div></div></div>`, 300, 200)
	tr := p.tr
	x, y := p.doc.GetElementByID("x"), p.doc.GetElementByID("y")
	all := tr.InspectPaint(0, 128)
	if all.Total != len(tr.dl.items) || all.Pending || all.Layers != 0 {
		t.Fatalf("unexpected list %+v", all)
	}
	wx := tr.InspectPaintFor(x, 1)
	if len(wx.Rows) != 1 || wx.Match == 0 || wx.Match != wx.Offset+1 {
		t.Fatalf("window %+v", wx)
	}
	r := wx.Rows[0]
	if r.Kind != "push" || !strings.Contains(r.Detail, "opacity=0.5") || !strings.Contains(r.Detail, "filter=blur(2px)") || !strings.Contains(r.Detail, "blend=multiply") {
		t.Fatalf("effects: %+v", r)
	}
	if len(r.Clips) == 0 || r.Clips[0].Kind != "overflow rounded" || r.Clips[0].Rect.W() != 150 || r.Clips[0].Rect.H() != 50 {
		t.Fatalf("clips: %+v", r)
	}
	wy := tr.InspectPaintFor(y, 1)
	if len(wy.Rows) != 1 || wy.Rows[0].Kind != "push" || wy.Rows[0].Parent != r.ID || wy.Rows[0].Depth != r.Depth+1 {
		t.Fatalf("missing outer effect on page boundary: %+v", wy)
	}
	pop := false
	for _, cmd := range all.Rows {
		if cmd.Kind == "pop" && cmd.Parent == r.ID && !cmd.HasRect && cmd.Node == x {
			pop = true
		}
	}
	if !pop {
		t.Fatalf("missing group end: %+v", all)
	}
}

func TestInspectLayerPlan(t *testing.T) {
	p := layoutHTML(t, reset+`<div style="height:600px;background:red"></div><div style="position:fixed;top:0;width:10px;height:50px;background:blue"></div>`, 300, 200)
	tr := p.tr
	view := geom.RectXYWH(0, 0, 300, 200)
	layers, ok := tr.PaintLayers(view, 0, 200)
	if !ok || len(layers) < 2 {
		t.Fatalf("missing test layers: %s", tr.SplitFailure())
	}
	plan := tr.split.plan
	gen := tr.paintGen
	got := tr.InspectPaint(0, 128)
	if got.Layers != len(layers) || tr.split.plan != plan || tr.paintGen != gen {
		t.Fatal("plan or paint generation changed")
	}
	for i, row := range got.Rows {
		want := 0
		for l, mask := range plan.in {
			if mask[i] {
				want = l + 1
			}
		}
		if row.Layer != want {
			t.Errorf("item %d got layer %d, want %d", i, row.Layer, want)
		}
	}
	tr.split.gen--
	if tr.InspectPaint(0, 128).Layers != 0 {
		t.Error("stale plan was reported")
	}
}

func TestInspectPassive(t *testing.T) {
	p := layoutHTML(t, reset+`<iframe id=frame srcdoc="SENSITIVE"></iframe><input type=password value="SENSITIVE"><div>SENSITIVE</div>`, 300, 200)
	other := layoutHTML(t, reset+`<div id=secret></div>`, 100, 100)
	tr := p.tr
	foreign := other.doc.GetElementByID("secret")
	p.doc.InterruptHook = func() bool { t.Fatal("unexpected page callback"); return true }
	for _, view := range []InspectPage{tr.InspectBoxesFor(foreign, 100), tr.InspectPaintFor(foreign, 100)} {
		if view.Match != 0 {
			t.Fatal("found foreign node")
		}
		for _, row := range view.Rows {
			if strings.Contains(row.Detail, "SENSITIVE") || row.Node != nil && row.Node.OwnerDocument != p.doc {
				t.Fatalf("leaked data: %+v", row)
			}
		}
	}
	if inspectFilters([]css.FilterFunc{{Kind: css.FilterURL, URL: "SENSITIVE"}}) != "url(…)" {
		t.Fatal("filter URL leaked")
	}
	old, gen := tr.dl, tr.paintGen
	tr.dlLazy = true
	if got := tr.InspectPaint(0, 128); !got.Pending || len(got.Rows) > 0 {
		t.Fatal("read stale list")
	}
	for _, row := range tr.InspectBoxes(0, 128).Rows {
		if row.Other != 0 {
			t.Fatal("stale command link")
		}
	}
	if !tr.dlLazy || tr.dl != old || tr.paintGen != gen || tr.split.plan != nil {
		t.Fatal("inspection triggered paint work")
	}
}

func TestInspectBounds(t *testing.T) {
	tr := &Tree{Root: &Box{}, dl: &displayList{items: make([]ditem, inspectMaxItems+1)}}
	b := &Box{}
	for i := 0; i < inspectMaxItems; i++ {
		tr.Root.Kids = append(tr.Root.Kids, b)
	}
	for _, view := range []InspectPage{tr.InspectBoxes(math.MaxInt, math.MaxInt), tr.InspectPaint(math.MaxInt, math.MaxInt)} {
		if !view.Limited || view.Total != inspectMaxItems || len(view.Rows) != inspectMaxRows || view.Offset+len(view.Rows) != view.Total {
			t.Fatalf("unbounded result: total=%d offset=%d count=%d", view.Total, view.Offset, len(view.Rows))
		}
	}
	tr.Root.Kids = []*Box{tr.Root}
	if view := tr.InspectBoxes(-1, 1); !view.Limited || view.Offset != 0 || view.Total > maxBoxDepth+65 {
		t.Fatal("depth limit missing")
	}
	c := &clipNode{}
	c.parent = c
	tr.dl.items[0].clip = c
	if got := tr.InspectPaint(0, 1).Rows[0]; len(got.Clips) != inspectMaxClips {
		t.Fatal("clip limit missing")
	}
	for _, tree := range []*Tree{nil, {}, {consumed: true}} {
		if !tree.InspectPaint(0, 0).Pending || len(tree.InspectBoxes(0, 0).Rows) > 0 {
			t.Fatal("unexpected rows")
		}
	}
}

func TestInspectPaintInputs(t *testing.T) {
	p := layoutHTML(t, reset+`<div id="card" style="
		background:linear-gradient(red,blue),url(https://img.example/SECRET) #ffcc80;
		border:2px solid #123456;outline:1px dashed red;box-shadow:0 0 2px black;
		font-size:19px;color:#112233;text-shadow:1px 1px red">
	  <span style="background:#10203080">SECRET</span>
	</div>`, 300, 200)
	var box, inline, outline, text string
	for _, r := range p.tr.InspectPaint(0, 128).Rows {
		if strings.Contains(r.Detail, "SECRET") || strings.Contains(r.Detail, "img.example") {
			t.Fatalf("copied text or image URL: %+v", r)
		}
		switch r.Kind {
		case "box":
			if r.Node == p.doc.GetElementByID("card") {
				box = r.Detail
			}
		case "inline-box":
			inline += r.Detail
		case "outline":
			outline += r.Detail
		case "text":
			text += r.Detail
		}
	}
	for _, want := range []string{"background=#ffcc80", "layers=linear-gradient, image", "box-shadow=1", "border=2px solid #123456"} {
		if !strings.Contains(box, want) {
			t.Errorf("missing %q in box %q", want, box)
		}
	}
	if !strings.Contains(inline, "background=#10203080") ||
		!strings.Contains(outline, "1px dashed #ff0000") ||
		!strings.Contains(text, "19px #112233") || !strings.Contains(text, "text-shadow=1") {
		t.Errorf("inline=%q outline=%q text=%q", inline, outline, text)
	}
}
