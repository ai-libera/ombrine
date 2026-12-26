package html

import (
	"strconv"
	"strings"
	"testing"

	"browser/dom"
)

func TestDocumentWritePauseForScript(t *testing.T) {
	// Models HTML §13.2.6.4.7 and oracle case js/document-write-external-script:
	// an external parser-blocking script written via document.write pauses the
	// parser until the writing script returns, then runs at the top level
	// before any markup written after it is parsed.
	var p *Parser
	var log []string
	src := `<!DOCTYPE html><body><script id="dwo">outer</script><script id="next">next</script></body>`
	p = NewParser(ParseOptions{
		ScriptingEnabled: true,
		OnScript: func(s *dom.Node) {
			id := s.ID()
			switch id {
			case "dwo":
				if p.ScriptNestingLevel() != 1 {
					t.Errorf("dwo nesting = %d, want 1", p.ScriptNestingLevel())
				}
				log = append(log, "dwo:start")
				p.DocumentWrite(`<script id="dwext" src="ext.js"></script>`)
				log = append(log, "dwo:afterWriteScript:paused="+strconv.FormatBool(p.Paused()))
				p.DocumentWrite(`<p id="after">after</p>`)
				hasAfter := p.Document().GetElementByID("after") != nil
				log = append(log, "dwo:afterParsed="+strconv.FormatBool(hasAfter))
				log = append(log, "dwo:end")
			case "dwext":
				if p.ScriptNestingLevel() != 2 {
					t.Errorf("dwext nesting = %d, want 2", p.ScriptNestingLevel())
				}
				log = append(log, "dwext:prepared")
				p.PauseForScript(func() {
					if p.ScriptNestingLevel() != 1 {
						t.Errorf("dwext run nesting = %d, want 1", p.ScriptNestingLevel())
					}
					if p.Paused() {
						t.Errorf("dwext ran while Paused() == true")
					}
					if !p.InsertionPoint() {
						t.Errorf("dwext ran without an active insertion point")
					}
					hasAfter := p.Document().GetElementByID("after") != nil
					log = append(log, "dwext:run:afterParsed="+strconv.FormatBool(hasAfter))
					p.DocumentWrite(`<b id="fromext">ok</b>`)
				})
			case "next":
				hasAfter := p.Document().GetElementByID("after") != nil
				hasExt := p.Document().GetElementByID("fromext") != nil
				log = append(log, "next:after="+strconv.FormatBool(hasAfter)+":fromext="+strconv.FormatBool(hasExt))
			}
		},
	})
	p.Write(src)
	p.Close()

	wantLog := strings.Join([]string{
		"dwo:start",
		"dwext:prepared",
		"dwo:afterWriteScript:paused=true",
		"dwo:afterParsed=false",
		"dwo:end",
		"dwext:run:afterParsed=false",
		"next:after=true:fromext=true",
	}, "|")
	if got := strings.Join(log, "|"); got != wantLog {
		t.Fatalf("event order:\n got  %s\n want %s", got, wantLog)
	}
	wantBody := `<body><script id="dwo">outer</script><script id="dwext" src="ext.js"></script><b id="fromext">ok</b><p id="after">after</p><script id="next">next</script></body>`
	if got := Serialize(p.Document().Body()); got != wantBody {
		t.Fatalf("body DOM:\n got  %s\n want %s", got, wantBody)
	}
}

func TestDocumentWritePauseTrailingMarkupInSameWrite(t *testing.T) {
	var p *Parser
	var tailSeenInOuter, tailSeenInExt bool
	p = NewParser(ParseOptions{
		ScriptingEnabled: true,
		OnScript: func(s *dom.Node) {
			switch s.ID() {
			case "dwo":
				p.DocumentWrite(`<script id="ext" src="a.js"></script><p id="tail">t</p>`)
				tailSeenInOuter = p.Document().GetElementByID("tail") != nil
			case "ext":
				p.PauseForScript(func() {
					tailSeenInExt = p.Document().GetElementByID("tail") != nil
					p.DocumentWrite(`<i id="before-tail">i</i>`)
				})
			}
		},
	})
	p.Write(`<!DOCTYPE html><body><script id="dwo"></script></body>`)
	p.Close()
	if tailSeenInOuter || tailSeenInExt {
		t.Fatalf("trailing markup parsed too early: outer=%v ext=%v", tailSeenInOuter, tailSeenInExt)
	}
	want := `<body><script id="dwo"></script><script id="ext" src="a.js"></script><i id="before-tail">i</i><p id="tail">t</p></body>`
	if got := Serialize(p.Document().Body()); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestDocumentWritePauseNestedAndChained(t *testing.T) {
	// 3-level nesting: dwo -> inline -> ext1, and ext1 writes ext2.
	var p *Parser
	var order []string
	p = NewParser(ParseOptions{
		ScriptingEnabled: true,
		OnScript: func(s *dom.Node) {
			switch s.ID() {
			case "dwo":
				order = append(order, "dwo:in")
				p.DocumentWrite(`<script id="inl"></script><p id="p-outer">o</p>`)
				order = append(order, "dwo:out")
			case "inl":
				order = append(order, "inl:in")
				p.DocumentWrite(`<script id="ext1" src="1.js"></script><p id="p-inner">i</p>`)
				order = append(order, "inl:out")
			case "ext1":
				p.PauseForScript(func() {
					order = append(order, "ext1:run")
					p.DocumentWrite(`<script id="ext2" src="2.js"></script><span id="s2">2</span>`)
				})
			case "ext2":
				p.PauseForScript(func() {
					order = append(order, "ext2:run")
					p.DocumentWrite(`<u id="u2">u</u>`)
				})
			}
		},
	})
	p.Write(`<!DOCTYPE html><body><script id="dwo"></script></body>`)
	p.Close()

	wantOrder := "dwo:in,inl:in,inl:out,dwo:out,ext1:run,ext2:run"
	if got := strings.Join(order, ","); got != wantOrder {
		t.Fatalf("order = %s, want %s", got, wantOrder)
	}
	wantBody := `<body><script id="dwo"></script><script id="inl"></script><script id="ext1" src="1.js"></script><script id="ext2" src="2.js"></script><u id="u2">u</u><span id="s2">2</span><p id="p-inner">i</p><p id="p-outer">o</p></body>`
	if got := Serialize(p.Document().Body()); got != wantBody {
		t.Fatalf("body:\n got  %s\n want %s", got, wantBody)
	}
}

func TestExplicitPauseResumeWithWriteAndClose(t *testing.T) {
	var p *Parser
	p = NewParser(ParseOptions{
		ScriptingEnabled: true,
		OnScript: func(s *dom.Node) {
			if s.ID() == "s1" {
				p.Pause()
			}
		},
	})
	p.Write(`<!DOCTYPE html><body><script id="s1"></script><p id="p1">1</p>`)
	if !p.Paused() {
		t.Fatal("expected Paused() == true")
	}
	if p.Document().GetElementByID("p1") != nil {
		t.Fatal("p1 parsed while paused")
	}
	p.Write(`<p id="p2">2</p></body>`)
	p.Close()
	if p.Document().ReadyState != "loading" {
		t.Fatalf("ReadyState = %q while paused after Close, want loading", p.Document().ReadyState)
	}
	if p.Document().GetElementByID("p2") != nil {
		t.Fatal("p2 parsed while paused")
	}
	p.Resume()
	if p.Paused() {
		t.Fatal("still paused after Resume")
	}
	if p.Document().ReadyState != "interactive" {
		t.Fatalf("ReadyState = %q after Resume, want interactive", p.Document().ReadyState)
	}
	if p.Document().GetElementByID("p1") == nil || p.Document().GetElementByID("p2") == nil {
		t.Fatal("buffered elements missing after Resume")
	}
}

func TestPauseForScriptLimits(t *testing.T) {
	var p *Parser
	calls := 0
	var again func()
	again = func() {
		calls++
		if calls > maxPausedScripts {
			t.Error("unbounded chain")
			return
		}
		if p.PauseForScript(again) != (calls < maxPausedScripts) {
			t.Error("unexpected queue result")
		}
	}
	p = NewParser(ParseOptions{ScriptingEnabled: true, OnScript: func(*dom.Node) {
		if p.PauseForScript(nil) || p.Paused() {
			t.Error("nil callback paused parser")
		}
		p.PauseForScript(again)
	}})
	p.Write("<script></script><p id=end>")
	p.Close()
	if calls != maxPausedScripts || p.Paused() || p.Document().ReadyState != "interactive" || p.Document().GetElementByID("end") == nil {
		t.Fatalf("calls=%d paused=%v state=%s", calls, p.Paused(), p.Document().ReadyState)
	}
}

func TestPauseForScriptInterrupt(t *testing.T) {
	var p *Parser
	p = NewParser(ParseOptions{ScriptingEnabled: true, Interrupt: func() bool { return true }, OnScript: func(*dom.Node) {
		p.PauseForScript(func() { t.Error("ran interrupted callback") })
	}})
	p.Write("<script></script><p id=end>")
	p.Close()
	if p.Aborted() != ErrInterrupted || p.Paused() || p.Document().ReadyState != "interactive" || p.Document().GetElementByID("end") != nil {
		t.Fatal("interrupted parser failed to stop and finish")
	}
}

func TestPauseForScriptManualResume(t *testing.T) {
	var p *Parser
	calls := 0
	p = NewParser(ParseOptions{ScriptingEnabled: true, OnScript: func(*dom.Node) {
		p.PauseForScript(func() { calls++; p.Pause() })
		p.PauseForScript(func() { calls++ })
	}})
	p.Write("<script></script><p id=end>")
	p.Close()
	if calls != 1 || !p.Paused() || p.Document().GetElementByID("end") != nil {
		t.Fatal("manual pause lost")
	}
	p.Resume()
	if calls != 2 || p.Paused() || p.Document().GetElementByID("end") == nil || p.Document().ReadyState != "interactive" {
		t.Fatal("pending script or close lost")
	}
}
