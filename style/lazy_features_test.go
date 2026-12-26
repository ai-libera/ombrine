package style

import (
	"testing"

	"browser/css"
	"browser/html"
)

func TestLazyFeaturesOnColdLoad(t *testing.T) {
	t.Run("cold_load_defers_features_until_first_mutation", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>
			.box { color: rgb(0, 0, 255); }
			.active .box { color: rgb(255, 0, 0); }
		</style><body><div id=w class=wrap><div class=box id=b>x</div></div></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		// Cold load with no mutations must defer RuleFeatureSet building.
		if len(r.featCache) != 0 {
			t.Errorf("expected empty featCache after cold load, got %d entries", len(r.featCache))
		}

		// SheetInEffect must still answer accurately without forcing a build.
		if len(r.authorSheets) == 0 || !r.SheetInEffect(r.authorSheets[0]) {
			t.Errorf("SheetInEffect returned false for active sheet before first mutation")
		}
		if len(r.featCache) != 0 {
			t.Errorf("SheetInEffect unexpectedly forced eager feature building (%d entries)", len(r.featCache))
		}

		// First DOM mutation triggers lazy feature build and invalidates accurately.
		w := doc.GetElementByID("w")
		b := doc.GetElementByID("b")
		w.SetAttribute("class", "wrap active")
		if len(r.featCache) == 0 {
			t.Errorf("expected featCache populated after first mutation")
		}
		if got := r.Style(b).Color; got != (css.Color{R: 255, G: 0, B: 0, A: 255}) {
			t.Errorf("after adding .active: .box color = %v, want red", got)
		}
	})

	t.Run("cross_element_has_builds_features_accurately", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>
			.wrap:has(.flag) .target { color: rgb(0, 128, 0); }
			.target { color: rgb(0, 0, 255); }
		</style><body><div id=w class=wrap><div class=target id=tg>y</div></div></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		w := doc.GetElementByID("w")
		tg := doc.GetElementByID("tg")
		flag := doc.CreateElement("span")
		flag.SetAttribute("class", "flag")
		w.AppendChild(flag)
		if got := r.Style(tg).Color; got != (css.Color{R: 0, G: 128, B: 0, A: 255}) {
			t.Errorf("after appending .flag: .target color = %v, want green", got)
		}
	})

	t.Run("tracking_ensures_features_while_dirty", func(t *testing.T) {
		doc := html.ParseString(`<!DOCTYPE html><style>.a { color: red; }</style><body><div class=box id=b>x</div></body>`, html.ParseOptions{})
		r := newFullyTracked(doc)
		styleAll(doc, r)

		// Establish incremental tracking (r.incr=true, r.fs.full=false).
		doc.GetElementByID("b").SetAttribute("data-init", "1")
		styleAll(doc, r)
		if !r.tracking() {
			t.Fatalf("expected tracking()=true on normal sheet")
		}

		// Now attach a sheet nested deeper than maxRuleDepth+8 so
		// RuleFeatureSet sets full=true when features are built, and sync
		// via collectSheets() which leaves featsDirty=true with stale r.fs.full=false.
		inner := css.Rule(&css.StyleRule{
			SelectorText: ".box",
			Selectors:    mustSel(t, ".box"),
		})
		for i := 0; i < 45; i++ {
			inner = &css.MediaRule{Rules: []css.Rule{inner}}
		}
		r.SetExtraSheets([]*css.Stylesheet{{Rules: []css.Rule{inner}}})
		styleAll(doc, r)

		if !r.featsDirty {
			t.Fatalf("expected featsDirty=true after collectSheets")
		}
		if r.tracking() {
			t.Errorf("tracking() returned true while featsDirty=true for a sheet requiring full invalidation")
		}
	})
}

func mustSel(t *testing.T, s string) css.SelectorList {
	t.Helper()
	sl, err := css.ParseSelector(s)
	if err != nil {
		t.Fatalf("ParseSelector(%q): %v", s, err)
	}
	return sl
}
