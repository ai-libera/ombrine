package layout

import (
	"strings"
	"testing"
)

// Break segments of one text item on a line merge into one fragment, but
// only up to maxMergedFragBytes: caret, selection and find highlight
// queries scan a fragment's glyphs per endpoint, so a hostile very wide
// line made of many words must not become a single huge fragment (find
// highlighting 1,000 matches on such a line took seconds).
func TestMergedFragmentBounded(t *testing.T) {
	p := layoutHTML(t, `<div id="a">one two three four</div>`, 800, 600)
	if fs := textFrags(p, "a"); len(fs) != 1 {
		t.Errorf("short line: %d fragments, want 1 merged", len(fs))
	}

	const words = 16000
	p = layoutHTML(t, `<div id="a" style="width:10000000px">`+strings.Repeat("a ", words)+`</div>`, 800, 600)
	fs := textFrags(p, "a")
	if len(fs) < 2*words/maxMergedFragBytes {
		t.Fatalf("wide line: %d fragments, want at least %d", len(fs), 2*words/maxMergedFragBytes)
	}
	end := -1
	for i, fr := range fs {
		if n := int(fr.end - fr.start); n > maxMergedFragBytes {
			t.Fatalf("fragment %d covers %d bytes, cap %d", i, n, maxMergedFragBytes)
		}
		if end >= 0 && int(fr.start) != end {
			t.Fatalf("fragment %d starts at %d, previous ended at %d", i, fr.start, end)
		}
		end = int(fr.end)
	}

	// Find highlighting over the wide line still covers every match.
	ms, _ := p.tr.FindText("a", FindTextOptions{})
	if len(ms) == 0 {
		t.Fatal("no find matches")
	}
	for _, m := range ms {
		p.tr.Highlights = append(p.tr.Highlights, Highlight{StartNode: m.StartNode, StartOffset: m.StartOffset, EndNode: m.EndNode, EndOffset: m.EndOffset})
	}
	p.tr.HighlightGen = 1
	if rs := p.tr.HighlightRects(); len(rs) != len(ms) {
		t.Errorf("%d highlight rects for %d matches", len(rs), len(ms))
	}
}
