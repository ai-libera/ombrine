package style

import (
	"fmt"
	"strings"
	"testing"

	"browser/css"
	"browser/html"
)

func TestReinheritWithUnrelatedStyleQuery(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html><style>
		.themed { color: rgb(0, 0, 255); }
		.reftarget { color: rgb(0, 0, 0); }
		.item { padding: 2px; }
		@container style(--theme: dark) {
			.themed { color: rgb(255, 0, 0); }
		}
		@container style(--mode: var(--ref)) {
			.reftarget { color: rgb(0, 128, 0); }
		}
	</style><body><div id=wrap style="--theme: light; --mode: a; --ref: b; --scroll-y: 0px"><div class=themed id=t>t</div><div class=reftarget id=rt>rt</div>`)
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&sb, `<div class=item id=k%d>item</div>`, i)
	}
	sb.WriteString(`</div></body>`)

	doc := html.ParseString(sb.String(), html.ParseOptions{})
	r := newFullyTracked(doc)
	styleAll(doc, r)

	wrap := doc.GetElementByID("wrap")
	themed := doc.GetElementByID("t")
	reftarget := doc.GetElementByID("rt")
	k0 := doc.GetElementByID("k0")

	if got := r.Style(themed).Color; got != (css.Color{R: 0, G: 0, B: 255, A: 255}) {
		t.Fatalf("initial .themed color = %v, want blue", got)
	}
	k0Before := r.Style(k0)

	// Changing --scroll-y (unrelated to any @container style() query) must
	// rebase children in place without recomputing all 60 items.
	h0, m0 := r.Engine.MatchCacheStats()
	wrap.SetAttribute("style", "--theme: light; --mode: a; --ref: b; --scroll-y: 42px")
	styleAll(doc, r)
	h1, m1 := r.Engine.MatchCacheStats()
	computes := (h1 + m1) - (h0 + m0)
	if computes > 5 {
		t.Errorf("changing unrelated --scroll-y triggered %d computes (want <= 5; custom-property rebase was disabled by unrelated @container style())", computes)
	}
	if r.Style(k0) != k0Before {
		t.Errorf("k0 style pointer changed on unrelated custom property rebase")
	}

	// Changing --theme (queried by @container style(--theme: dark)) MUST
	// recompute .themed and turn it red.
	wrap.SetAttribute("style", "--theme: dark; --mode: a; --ref: b; --scroll-y: 42px")
	styleAll(doc, r)
	if got := r.Style(themed).Color; got != (css.Color{R: 255, G: 0, B: 0, A: 255}) {
		t.Errorf("after --theme: dark, .themed color = %v, want red", got)
	}

	// Changing --ref (referenced via var(--ref) inside style(--mode: var(--ref)))
	// MUST recompute .reftarget and turn it green.
	wrap.SetAttribute("style", "--theme: dark; --mode: a; --ref: a; --scroll-y: 42px")
	styleAll(doc, r)
	if got := r.Style(reftarget).Color; got != (css.Color{R: 0, G: 128, B: 0, A: 255}) {
		t.Errorf("after --ref: a, .reftarget color = %v, want green", got)
	}
}

func TestReinheritWithUserSheetStyleQuery(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html><style>
		.card { color: rgb(0, 0, 255); }
		.reftarget { color: rgb(0, 0, 0); }
		.item { padding: 2px; }
	</style><body><div id=wrap style="--theme: light; --mode: a; --ref: b; --scroll-y: 0px"><div class=card id=c>c</div><div class=reftarget id=rt>rt</div>`)
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&sb, `<div class=item id=k%d>item</div>`, i)
	}
	sb.WriteString(`</div></body>`)

	doc := html.ParseString(sb.String(), html.ParseOptions{})
	r := newFullyTracked(doc)
	userSheet := css.ParseStylesheet(`
		@container style(--theme: dark) {
			.card { color: rgb(255, 255, 255) !important; }
		}
		@media all {
			@container style(--mode: var(--ref)) {
				.reftarget { color: rgb(0, 128, 0) !important; }
			}
		}
	`, "", css.OriginUser)
	r.Engine.SetUserSheets([]*css.Stylesheet{userSheet})
	styleAll(doc, r)

	wrap := doc.GetElementByID("wrap")
	card := doc.GetElementByID("c")
	reftarget := doc.GetElementByID("rt")
	k0 := doc.GetElementByID("k0")

	if got := r.Style(card).Color; got != (css.Color{R: 0, G: 0, B: 255, A: 255}) {
		t.Fatalf("initial .card color = %v, want blue", got)
	}
	k0Before := r.Style(k0)

	// Changing --scroll-y (unrelated to any user @container style() query)
	// must still rebase children in place without recomputing all 60 items.
	h0, m0 := r.Engine.MatchCacheStats()
	wrap.SetAttribute("style", "--theme: light; --mode: a; --ref: b; --scroll-y: 42px")
	styleAll(doc, r)
	h1, m1 := r.Engine.MatchCacheStats()
	if computes := (h1 + m1) - (h0 + m0); computes > 5 {
		t.Errorf("changing unrelated --scroll-y triggered %d computes (want <= 5)", computes)
	}
	if r.Style(k0) != k0Before {
		t.Errorf("k0 style pointer changed on unrelated custom property rebase")
	}

	// Changing --theme (queried by @container style() in a user stylesheet)
	// MUST recompute .card and turn it white.
	wrap.SetAttribute("style", "--theme: dark; --mode: a; --ref: b; --scroll-y: 42px")
	styleAll(doc, r)
	if got := r.Style(card).Color; got != (css.Color{R: 255, G: 255, B: 255, A: 255}) {
		t.Errorf("after --theme: dark, .card color = %v, want white", got)
	}

	// Changing --ref (referenced via var(--ref) inside nested @media/@container
	// in a user stylesheet) MUST recompute .reftarget and turn it green.
	wrap.SetAttribute("style", "--theme: dark; --mode: a; --ref: a; --scroll-y: 42px")
	styleAll(doc, r)
	if got := r.Style(reftarget).Color; got != (css.Color{R: 0, G: 128, B: 0, A: 255}) {
		t.Errorf("after --ref: a, .reftarget color = %v, want green", got)
	}
}
