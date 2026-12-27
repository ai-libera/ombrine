package style

import (
	"strings"
	"testing"

	"browser/html"
)

// BenchmarkChatStyle measures a full style pass over a fixed message history.
// Keep parsed sheets and the rule index warm but rebuild every computed style.
func BenchmarkChatStyle(b *testing.B) {
	const row = `<article class="message"><img class="avatar"><div class="body">
		<header><strong class="name">Kai</strong><time>12:34</time></header>
		<p>Hello <span class="mention">@Jo</span></p>
		<footer><button class="reaction">+1</button></footer></div></article>`
	doc := html.ParseString(`<!doctype html><style>
		:root { --accent: #5271db; font-size: 15px }
		.feed { display: flex; flex-direction: column; color: #24242a }
		.message { display: flex; gap: .75rem; padding: 6px 12px }
		.avatar { width: 36px; height: 36px; border-radius: 50% }
		.body { flex: 1; min-width: 0 }
		.message header { display: flex; align-items: baseline }
		.name, .mention { color: var(--accent) }
		.message time { margin-left: .5em; font-size: .8rem; opacity: .7 }
		.message p { margin: 4px 0; line-height: 1.4 }
		.reaction { padding: 2px 6px; border: 1px solid #ddd }
	</style><main class="feed">`+strings.Repeat(row, 300)+`</main>`, html.ParseOptions{})
	nodes, err := doc.QuerySelectorAll(".feed *")
	if err != nil || len(nodes) != 3000 {
		b.Fatalf("got %d message elements, error %v", len(nodes), err)
	}
	r := NewResolver(doc)
	r.Engine.NoMatchCache = true
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.InvalidateStyles()
		for _, n := range nodes {
			r.Style(n)
		}
	}
}
