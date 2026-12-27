//go:build linux

package perfbench

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"browser/contentblock"
	"browser/js"
	"browser/netload"
)

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func testArchive() *Archive {
	a := &Archive{Site: "t", URL: "https://example.test/"}
	a.Add(&Entry{Method: "GET", URL: "https://example.test/", Status: 200,
		Header: http.Header{"Content-Type": {"text/html"}}, Body: []byte("<!DOCTYPE html><p>hi")})
	a.Add(&Entry{Method: "GET", URL: "https://example.test/s?k=dentifrice&ts=1&crid=A", Status: 200, Body: []byte("search")})
	a.Add(&Entry{Method: "GET", URL: "https://example.test/s?k=other&ts=1", Status: 200, Body: []byte("other")})
	a.Add(&Entry{Method: "GET", URL: "https://example.test/app.js", Status: 200,
		Header: http.Header{"Content-Type": {"text/javascript"}}, Body: []byte("var x=1")})
	return a
}

func TestArchiveLookup(t *testing.T) {
	a := testArchive()
	if e, exact := a.LookupExact("GET", mustURL(t, "https://example.test/#frag")); e == nil || !exact {
		t.Fatalf("fragment should be ignored: %v %v", e, exact)
	}
	// volatile params differ: the entry sharing the most params wins
	e, exact := a.LookupExact("GET", mustURL(t, "https://example.test/s?k=dentifrice&ts=99&crid=B"))
	if e == nil || exact || string(e.Body) != "search" {
		t.Fatalf("fuzzy match: %v %v", e, exact)
	}
	if e := a.Lookup("HEAD", mustURL(t, "https://example.test/app.js")); e == nil {
		t.Fatal("HEAD should fall back to GET")
	}
	if e := a.Lookup("GET", mustURL(t, "https://example.test/missing")); e != nil {
		t.Fatalf("unexpected match %v", e.URL)
	}
	if e := a.Lookup("POST", mustURL(t, "https://example.test/")); e != nil {
		t.Fatal("methods must not mix")
	}
}

func TestArchiveSaveLoad(t *testing.T) {
	a := testArchive()
	p := filepath.Join(t.TempDir(), "t.zip")
	if err := a.Save(p); err != nil {
		t.Fatal(err)
	}
	b, err := LoadArchive(p)
	if err != nil {
		t.Fatal(err)
	}
	if b.Len() != a.Len() {
		t.Fatalf("len %d, want %d", b.Len(), a.Len())
	}
	if e := b.Lookup("GET", mustURL(t, "https://example.test/app.js")); e == nil || string(e.Body) != "var x=1" {
		t.Fatalf("body lost: %v", e)
	}
	// garbage must fail cleanly
	bad := filepath.Join(t.TempDir(), "bad.zip")
	os.WriteFile(bad, []byte("PK\x03\x04garbage"), 0o600)
	if _, err := LoadArchive(bad); err == nil {
		t.Fatal("garbage archive loaded")
	}
}

func TestDecodeBody(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte("hello"))
	zw.Close()
	got, err := decodeBody("gzip", buf.Bytes())
	if err != nil || string(got) != "hello" {
		t.Fatalf("gzip: %q %v", got, err)
	}
	if _, err := decodeBody("gzip", []byte("not gzip")); err == nil {
		t.Fatal("bad gzip accepted")
	}
}

func TestInjectFirst(t *testing.T) {
	const s = "<script>X</script>"
	for _, c := range []struct{ in, want string }{
		{"<!DOCTYPE html><html>", "<!DOCTYPE html>" + s + "<html>"},
		{"<html>", s + "<html>"},
		{"\xef\xbb\xbf<html>", "\xef\xbb\xbf" + s + "<html>"},
		{`{"json":1}`, `{"json":1}`},
		{"", ""},
	} {
		if got := string(injectFirst([]byte(c.in), s)); got != c.want {
			t.Errorf("injectFirst(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if js := determinismJS(0); !strings.Contains(js, "Math.random") {
		t.Fatal("determinism script lacks the seeded Math.random")
	}
}

func TestReplayServer(t *testing.T) {
	ca, err := LoadOrCreateCA(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(testArchive(), ca)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetMode(ModeReplay, "")
	s.ResetStats()
	tlsAddr := s.TLSAddr()
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, tlsAddr)
		},
		TLSClientConfig: &tls.Config{RootCAs: ca.Pool()},
	}}
	get := func(u string) (int, string) {
		resp, err := c.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	code, body := get("https://example.test/")
	if code != 200 || !strings.Contains(body, "Math.random") || !strings.Contains(body, "<p>hi") {
		t.Fatalf("html: %d %q", code, body)
	}
	if code, body := get("https://example.test/app.js"); code != 200 || body != "var x=1" {
		t.Fatalf("js: %d %q", code, body)
	}
	if code, _ := get("https://example.test/nothing"); code != 404 {
		t.Fatalf("miss: %d", code)
	}
	st := s.ResetStats()
	if st.Requests != 3 || st.Exact != 2 || st.Misses != 1 || len(st.Missed) != 1 {
		t.Fatalf("stats %+v", st)
	}
}

func spin(d time.Duration) int {
	n := 0
	for end := time.Now().Add(d); time.Now().Before(end); {
		n++
	}
	return n
}

func TestProfilePhases(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cpu.pprof")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		t.Skip("cpu profiler busy:", err)
	}
	pprof.Do(context.Background(), pprof.Labels("task", "timers"), func(context.Context) { spin(300 * time.Millisecond) })
	pprof.StopCPUProfile()
	f.Close()
	st, err := analyzeProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	labelled := 0.0
	for k, v := range st.spanPh {
		if strings.HasPrefix(k, "timers/") {
			labelled += v
		}
	}
	if labelled < st.total/2 {
		t.Fatalf("task label lost: %v of %.0f ms", st.spanPh, st.total)
	}
	ph, err := profilePhases(p)
	if err != nil {
		t.Fatal(err)
	}
	total := 0.0
	for _, v := range ph {
		total += v
	}
	if total < 50 {
		t.Fatalf("profile total %.0f ms, phases %v", total, ph)
	}
	// truncated or garbage profiles must fail without panicking
	b, _ := os.ReadFile(p)
	for _, bad := range [][]byte{b[:len(b)/2], []byte("\x1f\x8bjunk"), {0xff, 0xff, 0xff}} {
		q := filepath.Join(t.TempDir(), "bad.pprof")
		os.WriteFile(q, bad, 0o600)
		profilePhases(q)
	}
}

func TestClassify(t *testing.T) {
	go1 := []struct {
		f    profFunc
		want int
	}{
		{profFunc{"browser/css.(*Engine).Resolve", "css/x.go"}, phStyle},
		{profFunc{"browser/layout.(*Box).layout", "layout/block.go"}, phLayout},
		{profFunc{"browser/layout.paintBox", "layout/paint.go"}, phPaint},
		{profFunc{"browser/js/syntax.(*Parser).parse", ""}, phCompile},
		{profFunc{"browser/js.(*Runtime).call", ""}, phExec},
		{profFunc{"runtime.gcDrain", ""}, phGC},
		{profFunc{"browser/gfx/text.Shape", ""}, phNone},
	}
	for _, c := range go1 {
		if got, _ := classifyGoFrame(c.f); got != c.want {
			t.Errorf("classifyGoFrame(%s) = %d, want %d", c.f.name, got, c.want)
		}
	}
	for name, want := range map[string]int{"UpdateLayoutTree": phStyle, "V8.GC_SCAVENGER": phGC, "v8.compile": phCompile, "Layout": phLayout, "Unknown": phNone} {
		if got := classifyChrome(name); got != want {
			t.Errorf("classifyChrome(%s) = %d, want %d", name, got, want)
		}
	}
}

func TestPercentile(t *testing.T) {
	if p := percentile([]float64{5, 1, 3, 2, 4}, 50); p != 3 {
		t.Fatalf("p50 = %v", p)
	}
	if p := percentile(nil, 95); p >= 0 {
		t.Fatalf("empty p95 = %v", p)
	}
}

func TestMedian(t *testing.T) {
	if m := median([]float64{10, 20}); m != 15 {
		t.Fatalf("median of two = %v", m)
	}
	if m := median([]float64{3, 1, 2}); m != 2 {
		t.Fatalf("median = %v", m)
	}
}

// A script terminated by the engine's time or memory limit counts as a page
// error, so FailOnError steps give up instead of waiting for a result that
// never comes.
func TestConsoleTerminatedIsError(t *testing.T) {
	od := &oursDriver{token: "\x01pb-x:", waiters: map[string]chan string{}}
	od.console("warn", "something odd")
	od.console("log", "Script terminated: not really")
	if n := od.errorCount(); n != 0 {
		t.Fatalf("errors = %d, want 0", n)
	}
	od.console("warn", "Script terminated: time limit exceeded")
	od.console("error", "Uncaught TypeError: x is not a function")
	if n := od.errorCount(); n != 2 || !strings.Contains(od.errorAt(0), "time limit") {
		t.Fatalf("errors = %d (%q), want 2", n, od.errorAt(0))
	}
}

func TestPerfbenchContentBlockerEnv(t *testing.T) {
	cbDir := t.TempDir()
	s := contentblock.New(contentblock.Options{Dir: cbDir})
	ch := s.WaitRebuilt()
	if err := s.SetUserRules("||ads.example.test^\n"); err != nil {
		t.Fatal(err)
	}
	<-ch
	s.Close()

	a := &Archive{Site: "cb", URL: "https://example.test/"}
	a.Add(&Entry{Method: "GET", URL: "https://example.test/", Status: 200,
		Header: http.Header{"Content-Type": {"text/html"}},
		Body:   []byte(`<!doctype html><script src="https://ads.example.test/ad.js"></script><script src="https://example.test/ok.js"></script>`)})
	a.Add(&Entry{Method: "GET", URL: "https://ads.example.test/ad.js", Status: 200,
		Header: http.Header{"Content-Type": {"text/javascript"}}, Body: []byte(`window.adLoaded=1;`)})
	a.Add(&Entry{Method: "GET", URL: "https://example.test/ok.js", Status: 200,
		Header: http.Header{"Content-Type": {"text/javascript"}}, Body: []byte(`window.okLoaded=1;`)})
	ca, err := LoadOrCreateCA(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(a, ca)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.SetMode(ModeReplay, "")

	sc := Scenario{Name: "cb", Steps: []Step{
		{Name: "load", Do: "load", URL: "https://example.test/", NoQuiet: true},
		{Name: "wait", Do: "waitjs", Text: `window.okLoaded===1`, Timeout: 10 * time.Second},
		{Name: "check", Do: "evaljs", Text: `({ad: !!window.adLoaded, ok: !!window.okLoaded})`},
	}}
	opts := defaultRunOpts()
	opts.IdleWindow = 0
	// Control: without PERFBENCH_CONTENTBLOCK both scripts load.
	t.Setenv("PERFBENCH_CONTENTBLOCK", "")
	resNoCB := childRun(childConfig{
		Scenario: sc,
		TLSAddr:  srv.TLSAddr(),
		HTTPAddr: srv.HTTPAddr(),
		CAPEM:    ca.CertPEM,
		Opts:     opts,
	})
	if resNoCB.Error != "" {
		t.Fatalf("childRun without blocker error: %s", resNoCB.Error)
	}
	if len(resNoCB.Steps) < 3 || string(resNoCB.Steps[2].Value) != `{"ad":true,"ok":true}` {
		t.Fatalf("without blocker got %q, want {\"ad\":true,\"ok\":true}", string(resNoCB.Steps[2].Value))
	}

	// With PERFBENCH_CONTENTBLOCK set, ads.example.test is blocked.
	t.Setenv("PERFBENCH_CONTENTBLOCK", cbDir)
	res := childRun(childConfig{
		Scenario: sc,
		TLSAddr:  srv.TLSAddr(),
		HTTPAddr: srv.HTTPAddr(),
		CAPEM:    ca.CertPEM,
		Opts:     opts,
	})
	if res.Error != "" {
		t.Fatalf("childRun error: %s", res.Error)
	}
	if len(res.Steps) < 3 || string(res.Steps[2].Value) != `{"ad":false,"ok":true}` {
		t.Fatalf("contentblock env check got %q (steps=%+v), want {\"ad\":false,\"ok\":true}", string(res.Steps[2].Value), res.Steps)
	}
}

func TestOpenContentBlockerWaitsForStaleRebuild(t *testing.T) {
	// Directory has lists.json + lists/easylist.txt but no engine.bin (same as
	// an outdated cache after a formatVersion or starterList bump).
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	var list bytes.Buffer
	for i := 0; i < 8000; i++ {
		fmt.Fprintf(&list, "||filler-%05d.invalid^\n", i)
	}
	list.WriteString("||ads.example.test^\n")
	sum := sha256.Sum256(list.Bytes())
	if err := os.WriteFile(filepath.Join(dir, "lists", "easylist.txt"), list.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"easylist":{"sha256":%q}}`, hex.EncodeToString(sum[:]))
	if err := os.WriteFile(filepath.Join(dir, "lists.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}

	cb := openContentBlocker(dir)
	defer cb.Close()
	if st := cb.Status(); st.Building {
		t.Fatalf("contentblock still rebuilding after openContentBlocker")
	}
	target := mustURL(t, "https://ads.example.test/ad.js")
	req := &netload.Request{
		URL:       target,
		Initiator: mustURL(t, "https://example.test/"),
		Dest:      netload.DestScript,
	}
	if !cb.Block(context.Background(), req, target, netload.BlockFetch) {
		t.Fatalf("ads.example.test not blocked immediately after openContentBlocker (stale/missing engine.bin)")
	}
}

func TestScoreboardCompScrollColumn(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{Root: dir, RunDir: dir, Runs: 3}
	step := []StepResult{{Name: "load", Do: "load", Quiet: 100, MainCPU: 50, ProcCPU: 60}}
	res := &Results{
		Started: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
		Scenarios: []ScenarioResult{
			{
				Scenario: "scrolled", Category: "test",
				Runs: []RunResult{
					// fractions: 3/4 (75%), 1/2 (50%), 4/4 (100%) -> median 75%
					{Browser: "ours", Scenario: "scrolled", Run: 1, Steps: step, CompScrolls: 3, DeclinedScrolls: 1},
					{Browser: "ours", Scenario: "scrolled", Run: 2, Steps: step, CompScrolls: 1, DeclinedScrolls: 1},
					{Browser: "ours", Scenario: "scrolled", Run: 3, Steps: step, CompScrolls: 4, DeclinedScrolls: 0},
					{Browser: "chromium", Scenario: "scrolled", Run: 1, Steps: step},
				},
			},
			{
				Scenario: "noscroll", Category: "test",
				Runs: []RunResult{
					{Browser: "ours", Scenario: "noscroll", Run: 1, Steps: step},
					{Browser: "chromium", Scenario: "noscroll", Run: 1, Steps: step},
				},
			},
		},
	}
	if err := WriteScoreboard(cfg, res); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "scoreboard.md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(b)
	if !strings.Contains(md, "| scroll p95 ours | Chr | comp scroll |") {
		t.Fatalf("scoreboard.md missing 'comp scroll' column:\n%s", md)
	}
	if !strings.Contains(md, "| scrolled | test |") || !strings.Contains(md, "| – | – | 75% |") {
		t.Fatalf("scoreboard.md missing expected 75%% comp scroll for scrolled:\n%s", md)
	}
	if !strings.Contains(md, "| noscroll | test |") {
		t.Fatalf("scoreboard.md missing noscroll row:\n%s", md)
	}
}

func TestMotionMarkScoresAndProcessDataError(t *testing.T) {
	runJS := func(t *testing.T, setup string) json.RawMessage {
		t.Helper()
		rt := js.New()
		if _, err := rt.RunScript("setup.js", "var window=globalThis;"+setup); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.RunScript("start.js", motionMarkStartJS); err != nil {
			t.Fatal(err)
		}
		v, err := rt.RunScript("result.js", "JSON.stringify("+motionMarkResultJS+")")
		if err != nil {
			t.Fatal(err)
		}
		return json.RawMessage(rt.ToGoString(v))
	}

	// 1. Successful run with ES6 class ScoreCalculator (global lexical binding,
	// not on window) and lazy score/results getters matching MotionMark results.js.
	rawOK := runJS(t, `
		var Strings = { json: { results: { iterations: "iterationsResults", tests: "testsResults" }, score: "score" } };
		class ScoreCalculator {
			constructor() { this._results = null; }
			_processData() {
				this._results = {
					score: 42.5,
					iterationsResults: [{ testsResults: { MotionMark: { Suits: { score: 31.2 }, Multiply: { score: 58.1 } } } }]
				};
			}
			get score() { if (!this._results) this._processData(); return this._results.score; }
			get results() { if (!this._results) this._processData(); return this._results.iterationsResults; }
		}
		if (window.ScoreCalculator !== undefined) throw new Error("expected lexical class binding");
		var sc = new ScoreCalculator();
		window.benchmarkController = {
			benchmarkDefaultParameters: {},
			runnerClient: { scoreCalculator: sc },
			showResults: function() { void this.runnerClient.scoreCalculator.score; },
			startBenchmark: function() { this.showResults(); }
		};
	`)
	score, tests, errS := parseMotionMarkResult(rawOK, "")
	if errS != "" || score != 42.5 || tests["Suits"] != 31.2 || tests["Multiply"] != 58.1 {
		t.Fatalf("ok result: score=%v tests=%v err=%q (raw=%s)", score, tests, errS, rawOK)
	}
	rows := motionMarkRows(score, 100.0, errS, "", tests, map[string]float64{"Multiply": 200.0, "Suits": 150.0})
	if len(rows) != 3 || rows[0].Name != "score (10 s per test)" || rows[1].Name != "Multiply" || rows[2].Name != "Suits" {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[1].Ours != 58.1 || rows[1].Chromium != 200.0 || rows[2].Ours != 31.2 || rows[2].Chromium != 150.0 {
		t.Fatalf("per-test values wrong: %+v", rows)
	}

	// 2. Exception thrown inside _processData on an ES6 class outside showResults
	// (e.g. caught earlier) is still captured by the prototype wrapper.
	rawErr := runJS(t, `
		var Strings = { json: { results: { iterations: "iterationsResults", tests: "testsResults" }, score: "score" } };
		class ScoreCalculator {
			constructor() { this._results = null; }
			_processData() {
				this._results = { iterationsResults: [] };
				throw new TypeError("samples not iterable");
			}
			get score() { if (!this._results) this._processData(); return this._results.score; }
			get results() { if (!this._results) this._processData(); return this._results.iterationsResults; }
		}
		var sc = new ScoreCalculator();
		window.benchmarkController = {
			benchmarkDefaultParameters: {},
			runnerClient: { scoreCalculator: sc },
			showResults: function() {},
			startBenchmark: function() {
				try { sc._processData(); } catch (e) {}
				this.showResults();
			}
		};
	`)
	score, _, errS = parseMotionMarkResult(rawErr, "")
	if score >= 0 || errS != "no score: samples not iterable" {
		t.Fatalf("error result: score=%v err=%q (raw=%s)", score, errS, rawErr)
	}

	// 3. Lazy get score() throws during motionMarkResultJS itself (after populating
	// partial test results): result script must not throw uncaught, must record the
	// error, and must preserve partial per-test scores.
	rawLazyErr := runJS(t, `
		var Strings = { json: { results: { iterations: "iterationsResults", tests: "testsResults" }, score: "score" } };
		class ScoreCalculator {
			constructor() { this._results = null; }
			_processData() {
				this._results = {
					iterationsResults: [{ testsResults: { MotionMark: { Suits: { score: 19.5 } } } }]
				};
				throw new TypeError("lazy score boom");
			}
			get score() { if (!this._results) this._processData(); return this._results.score; }
			get results() { if (!this._results) this._processData(); return this._results.iterationsResults; }
		}
		var sc = new ScoreCalculator();
		window.benchmarkController = {
			benchmarkDefaultParameters: {},
			runnerClient: { scoreCalculator: sc },
			showResults: function() {},
			startBenchmark: function() { this.showResults(); }
		};
	`)
	score, tests, errS = parseMotionMarkResult(rawLazyErr, "")
	if score >= 0 || errS != "no score: lazy score boom" || tests["Suits"] != 19.5 {
		t.Fatalf("lazy getter error result: score=%v tests=%v err=%q (raw=%s)", score, tests, errS, rawLazyErr)
	}
}
