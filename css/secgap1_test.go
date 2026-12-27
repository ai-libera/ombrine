package css

import (
	"slices"
	"strings"
	"testing"
)

func TestURLRefs(t *testing.T) {
	src := `
		.plain { color: red; font-size: 12px; }
		.bg { background-image: url("img/a.png"); }
		@media screen {
			.m { mask-image: URL('../b.svg'); }
			.nest { & > span { list-style-image: url(c.gif); } }
		}
		@supports (display: grid) {
			@layer base {
				.s { content: url("https://cdn.example/d.webp"); }
			}
		}
	`
	sh := ParseStylesheet(src, "https://site.example/css/app.css", OriginAuthor)
	got := sh.URLRefs(64)
	want := []string{
		"https://site.example/css/img/a.png",
		"https://site.example/b.svg",
		"https://site.example/css/c.gif",
		"https://cdn.example/d.webp",
	}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("URLRefs missing %q; got %v", w, got)
		}
	}
	if limited := sh.URLRefs(2); len(limited) != 2 {
		t.Errorf("URLRefs(2) returned %d items: %v", len(limited), limited)
	}
	// Deeply nested media rules must terminate cleanly without panicking.
	deep := strings.Repeat("@media all { ", 100) + ".x { background: url(x.png); }" + strings.Repeat(" }", 100)
	_ = ParseStylesheet(deep, "https://site.example/a.css", OriginAuthor).URLRefs(16)
}
