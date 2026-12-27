package engine

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"browser/js"
)

func TestInspectSourcesCapture(t *testing.T) {
	t.Parallel()
	const inline = `window.fromInline = 10; document.currentScript.remove();`
	const external = `window.fromExternal = 20;`
	const mod = `import {x} from "./dep.js"; window.fromModule = x;`
	const dep = `export const x = 30;`
	server := newServer(t, map[string]string{
		"/": `<!doctype html><script>` + inline + `</script><script src="/test.js"></script>
   <script type="application/json">"inert"</script>
   <script src="/missing.js"></script>
   <script type="module">` + mod + `</script>
   <script type="module" src="/dep.js"></script>
   <iframe src="/frame"></iframe>`,
		"/test.js": external, "/dep.js": dep,
		"/frame": `<script>window.fromFrame = 40;</script>`,
	})
	tp := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	tp.load(server.URL + "/")
	if got := evalJS(tp, "fromInline + fromExternal + fromModule"); got != "60" {
		t.Fatalf("scripts: %s", got)
	}
	before := server.requests()
	tp.do(func(d *Doc) {
		entries, omitted := inspectSources(d)
		if omitted || len(entries) != 4 {
			t.Errorf("wrong sources: %+v, omitted=%v", entries, omitted)
			return
		}
		for i, want := range []struct {
			name, text     string
			inline, module bool
		}{
			{"/", inline, true, false}, {"/test.js", external, false, false},
			{"/#inline-module-1", mod, true, true}, {"/dep.js", dep, false, true},
		} {
			got := entries[i]
			id := js.DebugSourceID(server.URL+want.name, want.text)
			if want.module {
				id = js.DebugModuleSourceID(server.URL+want.name, want.text)
			}
			if got.Name != server.URL+want.name || got.Text != want.text || got.Inline != want.inline || got.Module != want.module || got.Size != len(want.text) || got.Truncated || got.SourceID != id {
				t.Errorf("source %d: %+v, want %+v", i, got, want)
			}
		}
		entries[0].Text = "changed"
		again, _ := inspectSources(d)
		if again[0].Text != inline {
			t.Error("snapshot aliases live source list")
		}
	})
	if after := server.requests(); !slices.Equal(before, after) {
		t.Fatalf("inspection made requests: %v -> %v", before, after)
	}
}

func TestInspectSourcesClassicAndModule(t *testing.T) {
	t.Parallel()
	const src = "let count = 0;\ncount++;"
	server := newServer(t, map[string]string{
		"/":        `<!doctype html><script src="/dual.js"></script><script type="module" src="/dual.js"></script>`,
		"/dual.js": src,
	})
	tp := newWebPage(t, func(c *Config) { c.Inspect = fakeInspectHost{} })
	tp.load(server.URL + "/")
	tp.do(func(d *Doc) {
		entries, _ := inspectSources(d)
		if len(entries) != 2 || entries[0].Module || !entries[1].Module || entries[0].SourceID == entries[1].SourceID {
			t.Errorf("expected separate classic and module sources: %+v", entries)
			return
		}
		rt := scriptRuntime(d.ds)
		classic := rt.DebugBytecode(entries[0].SourceID, src, 0, 0)
		module := rt.DebugBytecode(entries[1].SourceID, src, 0, 0)
		if !classic.Found || !module.Found || slices.Equal(classic.Rows, module.Rows) {
			t.Errorf("expected listings for both script goals: classic=%+v module=%+v", classic, module)
		}
		st := inspectDoc{snap: inspectSnap{
			Sources: entries,
			Steps:   []js.DebugStep{{SourceID: entries[1].SourceID, Line: 2}},
		}}
		if id := st.traceScript(); id != 2 {
			t.Errorf("module trace selected source %d, want 2", id)
		}
	})
}

func TestInspectNoHost(t *testing.T) {
	t.Parallel()
	server := newServer(t, map[string]string{
		"/": `<script>window.runs=1</script><script src="/next.js"></script>
<script type=module>window.runs++</script><main>Example</main>`,
		"/next.js": "window.runs++",
	})
	tp := newWebPage(t)
	tp.load(server.URL + "/")
	wantJS(t, tp, "runs", "3")
	tp.do(func(d *Doc) {
		ds := d.ds
		// Also exercise the path for precompiled scripts, where the engine
		// calls rememberSource directly instead of passing text to the VM.
		ds.rememberSource("precompiled.js", "1 + 1", false, false)
		if ds.sources.entries != nil || ds.sources.bytes != 0 || ds.inspectPaint != nil {
			t.Error("recorded inspector data without an inspection host")
		}
		if rt := scriptRuntime(ds); rt == nil || rt.DebugBytecodeBytes() != 0 {
			t.Error("expected a running interpreter without a bytecode archive")
		}
	})
}

func TestInspectSourcesBounds(t *testing.T) {
	t.Parallel()
	ds := &docState{scripting: true, p: &Page{cfg: Config{Inspect: fakeInspectHost{}}}}
	d := &Doc{ds: ds}
	long := strings.Repeat("x", inspectSourceBytes-1) + "語"
	for range 8 {
		ds.rememberSource("a", long, true, false)
	}
	entries, omitted := inspectSources(d)
	if !omitted || len(entries) == 0 || ds.sources.bytes > inspectSourceTotal {
		t.Fatalf("len=%d omitted=%t bytes=%d", len(entries), omitted, ds.sources.bytes)
	}
	for _, s := range entries {
		if len(s.Text) > inspectSourceBytes || !utf8.ValidString(s.Text) || !s.Truncated || s.Size != len(long) || s.SourceID != ([32]byte{}) {
			t.Fatalf("bad truncation: len=%d size=%d", len(s.Text), s.Size)
		}
	}
	ds.sources = inspectSourceLog{}
	for range inspectSourceCount + 1 {
		ds.rememberSource(strings.Repeat("語", inspectSourceName), "x", false, false)
	}
	entries, omitted = inspectSources(d)
	if !omitted || len(entries) != inspectSourceCount {
		t.Fatalf("len=%d omitted=%t", len(entries), omitted)
	}
	if s := entries[0]; len(s.Name) > inspectSourceName || !utf8.ValidString(s.Name) || s.SourceID != ([32]byte{}) {
		t.Error("bad name truncation")
	}
}
