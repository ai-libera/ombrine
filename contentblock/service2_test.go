package contentblock

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"browser/internal/appdirs"
	"browser/netload"
	"browser/profile"
)

// TestLoaderRedirectAndRemoveParam: a $redirect rule answers the request
// locally (nothing dialled), a $removeparam rule makes the loader request
// the cleaned URL; both appear in the page's log.
func TestLoaderRedirectAndRemoveParam(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.RequestURI())
		mu.Unlock()
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	port := itoa(srv.Listener.Addr().(*net.TCPAddr).Port)
	var dials atomic.Int64
	s := New(Options{})
	b := NewBuilder()
	b.AddList("x", []byte("||ga.test^$script,redirect=google-analytics_analytics.js\n$removeparam=utm_source\n||plain.test^\n"))
	s.eng.Store(b.Build())
	l := &netload.Loader{Blocker: s, AllowPrivateNetwork: true}
	l.LookupIP = func(ctx context.Context, host string) ([]netipAddr, error) {
		dials.Add(1)
		return loopback(), nil
	}
	top := mustURL("http://page.test/")
	pg := s.NewPage(top, nil)
	ctx := WithPage(context.Background(), pg)
	u := mustURL("http://www.ga.test:" + port + "/analytics.js")
	resp, err := l.Fetch(ctx, netload.Request{URL: u, Dest: netload.DestScript, Initiator: top, TopLevel: top})
	if err != nil {
		t.Fatal(err)
	}
	if dials.Load() != 0 || !strings.Contains(string(resp.Body), "hitCallback") || resp.ContentType != "application/javascript" {
		t.Fatalf("redirect: dials %d type %q body %.40q", dials.Load(), resp.ContentType, resp.Body)
	}
	if resp.URL.String() != u.String() {
		t.Errorf("redirected response URL %s", resp.URL)
	}
	// an image cannot be answered by a script resource: plain block
	if _, err := l.Fetch(ctx, netload.Request{URL: mustURL("http://plain.test:" + port + "/a.png"), Dest: netload.DestImage, Initiator: top, TopLevel: top}); err == nil {
		t.Error("plain rule did not block")
	}
	clean := mustURL("http://fine.test:" + port + "/p?utm_source=news&id=7")
	resp, err = l.Fetch(ctx, netload.Request{URL: clean, Dest: netload.DestImage, Initiator: top, TopLevel: top})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := strings.Join(seen, " ")
	mu.Unlock()
	if got != "/p?id=7" || resp.URL.RawQuery != "id=7" {
		t.Errorf("removeparam: server saw %q, response URL %s", got, resp.URL)
	}
	// navigations too (no page yet)
	nav := mustURL("http://fine.test:" + port + "/article?utm_source=x")
	resp, err = l.Fetch(context.Background(), netload.Request{URL: nav, Dest: netload.DestDocument})
	if err != nil || resp.URL.RawQuery != "" {
		t.Errorf("navigation removeparam: %v %v", err, resp.URL)
	}
	log, n := pg.Log()
	if n < 3 || len(log) != int(n) {
		t.Fatalf("log: %d entries (%d)", len(log), n)
	}
	var acts []string
	for _, e := range log {
		acts = append(acts, e.Action.String()+":"+e.List)
	}
	want := "redirected:x blocked:x parameters removed:x"
	if strings.Join(acts, " ") != want {
		t.Errorf("log actions %q, want %q", strings.Join(acts, " "), want)
	}
	if log[0].Rule != "||ga.test^$script" || log[0].Redirect != "google-analytics_analytics.js" {
		t.Errorf("log[0] %+v", log[0])
	}
	if log[2].NewURL != "http://fine.test:"+port+"/p?id=7" || log[2].Rule != "$removeparam=utm_source" {
		t.Errorf("log[2] %+v", log[2])
	}
	if s.PageByID(pg.ID()) != pg || s.PageByID(pg.ID()+1) != nil {
		t.Error("PageByID")
	}
}

// TestLoaderRemoveParamRewrittenStillBlocked verifies that the second
// Decide pass after a $removeparam rewrite still blocks (and logs) a
// rewritten URL that matches a blocking rule, while an allowed rewrite
// logs only "parameters removed" (never a duplicate "allowed").
func TestLoaderRemoveParamRewrittenStillBlocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	port := itoa(srv.Listener.Addr().(*net.TCPAddr).Port)
	s := New(Options{})
	b := NewBuilder()
	b.AddList("x", []byte("$removeparam=utm_source\n||bad.test:"+port+"/hit|\n"))
	s.eng.Store(b.Build())
	l := &netload.Loader{Blocker: s, AllowPrivateNetwork: true}
	l.LookupIP = func(ctx context.Context, host string) ([]netipAddr, error) { return loopback(), nil }
	top := mustURL("http://page.test/")
	pg := s.NewPage(top, nil)
	ctx := WithPage(context.Background(), pg)
	// Removing utm_source produces http://bad.test:<port>/hit which matches ||bad.test:<port>/hit|.
	if _, err := l.Fetch(ctx, netload.Request{
		URL: mustURL("http://bad.test:" + port + "/hit?utm_source=1"), Dest: netload.DestScript, Initiator: top, TopLevel: top,
	}); err == nil {
		t.Fatal("rewritten URL matching block rule was not blocked")
	}
	log, _ := pg.Log()
	var acts []string
	for _, e := range log {
		acts = append(acts, e.Action.String())
	}
	want := "parameters removed|blocked"
	if strings.Join(acts, "|") != want {
		t.Errorf("log actions %q, want %q", strings.Join(acts, "|"), want)
	}
}

func TestPageLogBounded(t *testing.T) {
	s := New(Options{})
	pg := s.NewPage(mustURL("https://site.test/"), nil)
	for i := 0; i < maxLogEntries+50; i++ {
		pg.record(LogEntry{URL: "https://x.test/" + itoa(i+1) + strings.Repeat("a", 3000)})
	}
	log, n := pg.Log()
	if len(log) != maxLogEntries || n != maxLogEntries+50 {
		t.Fatalf("len %d n %d", len(log), n)
	}
	if !strings.HasPrefix(log[0].URL, "https://x.test/51a") || len(log[0].URL) != maxLogURL {
		t.Errorf("oldest kept %q…", log[0].URL[:20])
	}
}

func TestUserRules(t *testing.T) {
	dir := t.TempDir()
	s := New(Options{Dir: dir})
	pageReq := func(s *Service, raw string) bool {
		return blocks(s, raw, netload.DestScript, "https://news.test/")
	}
	if pageReq(s, "https://mine.test/x.js") {
		t.Fatal("blocked before the rule exists")
	}
	ch := s.WaitRebuilt()
	if err := s.AddUserRule("||mine.test^"); err != nil {
		t.Fatal(err)
	}
	<-ch
	if !pageReq(s, "https://mine.test/x.js") {
		t.Fatal("user rule not applied")
	}
	d := s.Engine().Check(&Request{URL: "https://mine.test/x.js", Type: TypeScript})
	if s.Engine().RuleList(d) != UserListID {
		t.Errorf("list %q", s.Engine().RuleList(d))
	}
	// adding it again changes nothing; the file holds it
	if err := s.AddUserRule("||mine.test^"); err != nil || s.UserRules() != "||mine.test^" {
		t.Errorf("rules %q", s.UserRules())
	}
	b, _ := os.ReadFile(filepath.Join(dir, userFile))
	if string(b) != "||mine.test^\n" {
		t.Errorf("file %q", b)
	}
	// a new service (next start) loads them; the cached engine includes them
	s2 := New(Options{Dir: dir})
	if s2.UserRules() != "||mine.test^" || !pageReq(s2, "https://mine.test/x.js") {
		t.Error("user rules not reloaded")
	}
	// a private window reads them but never writes
	s3 := New(Options{ReadOnlyDir: dir})
	if !pageReq(s3, "https://mine.test/x.js") {
		t.Error("private window lacks the user rules")
	}
	ch = s3.WaitRebuilt()
	s3.SetUserRules("")
	<-ch
	if pageReq(s3, "https://mine.test/x.js") {
		t.Error("private window kept a removed rule")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, userFile)); string(b) != "||mine.test^\n" {
		t.Errorf("private window wrote the file: %q", b)
	}
	if err := s.SetUserRules(strings.Repeat("||a.test^\n", MaxUserRuleLines+1)); err != ErrUserRulesTooLarge {
		t.Errorf("too large: %v", err)
	}
}

func TestCheckRules(t *testing.T) {
	text := "! my rules\n||ads.test^\r\nexample.com##.ad\n##.a:has-text(x)\n##+js(set, a, 1)\n||x.test^$csp=foo\n" +
		"||y.test^$redirect=nope.js\n/a(?=b)/\n##a{color:red}\n*\n||z.test^$domain=a..b\n\n" +
		"google.*##.ad\n||w.test^$removeparam=utm_source\n"
	got := CheckRules(text)
	want := []RuleStatus{RuleComment, RuleOK, RuleOK, RuleUnsupported, RuleUnsupported, RuleUnsupported,
		RuleUnsupported, RuleUnsupported, RuleError, RuleError, RuleError, RuleComment, RuleOK, RuleOK}
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d", len(got), len(want))
	}
	for i, g := range got {
		if g.Status != want[i] {
			t.Errorf("line %d %q: status %d (%s), want %d", g.Line, g.Text, g.Status, g.Message, want[i])
		}
		if (g.Status == RuleError || g.Status == RuleUnsupported) && g.Message == "" {
			t.Errorf("line %d: no message", g.Line)
		}
	}
	if d, sel, ok := CosmeticSelector("example.com##div.ad > img"); !ok || d != "example.com" || sel != "div.ad > img" {
		t.Errorf("CosmeticSelector: %q %q %v", d, sel, ok)
	}
	for _, bad := range []string{"example.com#@#.ad", "##.a:has-text(x)", "##a{}", "||a.test^"} {
		if _, _, ok := CosmeticSelector(bad); ok {
			t.Errorf("CosmeticSelector accepted %q", bad)
		}
	}
}

// CB-8: a list update is parsed before it is stored: no rules, or fewer
// than half the stored copy's, keeps the stored list; every redirect hop
// of a download must be https.
func TestListUpdateRefusals(t *testing.T) {
	var big strings.Builder
	big.WriteString("! Title: big\n")
	for i := 0; i < 300; i++ {
		big.WriteString("||ads" + itoa(i+1) + ".test^\n")
	}
	ff := newFake()
	ff.body[listURL("easylist")] = big.String()
	s := New(Options{Fetch: ff.fetch})
	s.updateDue(context.Background())
	stat := func() ListStatus {
		for _, l := range s.Status().Lists {
			if l.ID == "easylist" {
				return l
			}
		}
		return ListStatus{}
	}
	if l := stat(); l.Network != 300 || l.Error != "" {
		t.Fatalf("first download: %+v", l)
	}
	for _, body := range []string{"! only comments\n! nothing else\n", "||ads1.test^\n||ads2.test^\n"} {
		ff.body[listURL("easylist")] = body
		s.UpdateNow()
		s.updateDue(context.Background())
		if l := stat(); l.Network != 300 || l.Error == "" {
			t.Errorf("update %q accepted: %+v", body[:12], l)
		}
	}
	if !blocks(s, "https://ads299.test/x.js", netload.DestScript, "https://news.example/") {
		t.Error("stored list lost")
	}
	hs := func(s string) *url.URL { u, _ := url.Parse(s); return u }
	if err := checkListResponse(&netload.Response{Status: 200, URL: hs("https://a.test/l.txt"),
		URLList: []*url.URL{hs("https://a.test/x"), hs("http://b.test/y"), hs("https://a.test/l.txt")}}); err == nil {
		t.Error("cleartext hop accepted")
	}
	if err := checkListResponse(&netload.Response{Status: 200, URL: hs("https://a.test/l.txt"),
		URLList: []*url.URL{hs("https://a.test/x"), hs("https://a.test/l.txt")}}); err != nil {
		t.Error(err)
	}
}

// CB-5: a private window's blocker has its own policy, "Proceed"
// exceptions and pages; it reads the regular profile's filters and
// writes nothing.
func TestNewPrivate(t *testing.T) {
	dir := t.TempDir()
	reg := New(Options{Dir: dir, Rules: "||blocked.test^$document\n||ads.test^\n"})
	if err := reg.SetUserRules("||mine.test^"); err != nil {
		t.Fatal(err)
	}
	<-reg.WaitRebuilt()
	prof := profile.OpenPrivate(profile.DefaultPrefs(), nil)
	priv, stop := reg.NewPrivate(prof)
	defer stop()
	if priv == reg {
		t.Fatal("shared service")
	}
	if !blocks(priv, "https://mine.test/x.js", netload.DestScript, "https://news.example/") ||
		!blocks(priv, "https://ads.test/x.js", netload.DestScript, "https://news.example/") {
		t.Error("private blocker lacks the regular rules")
	}
	priv.AllowDocument("blocked.test")
	if reg.DocumentFilter(hsURL("https://blocked.test/")) == "" {
		t.Error("private Proceed leaked into the regular blocker")
	}
	pg := priv.NewPage(hsURL("https://news.example/"), nil)
	if reg.PageByID(pg.ID()) != nil && reg.PageByID(pg.ID()) == pg {
		t.Error("private page registered in the regular blocker")
	}
	if err := priv.SetUserRules("||other.test^"); err == nil {
		if _, err := os.Stat(filepath.Join(dir, userFile)); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, userFile))
		if strings.Contains(string(b), "other.test") {
			t.Error("private window wrote the user's filters")
		}
	}
	// its policy follows the private profile's prefs only
	_ = prof.Prefs().Update(func(p *profile.Prefs) { p.ContentBlocking = false })
	waitFor(t, "private policy", func() bool { return !priv.Policy().Enabled })
	if !reg.Policy().Enabled {
		t.Error("private prefs changed the regular policy")
	}
}

func hsURL(s string) *url.URL { u, _ := url.Parse(s); return u }

// TestNewForProfileLegacyFallback verifies that a private window opened
// before the first regular launch after an upgrade falls back to an
// unmigrated legacy profile's contentblock directory (read-only) and
// never follows a symlinked legacy profile directory.
func TestNewForProfileLegacyFallback(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_DATA_HOME", base)
	t.Setenv("HOME", base)
	t.Setenv("LOCALAPPDATA", base)

	defDir, err := profile.DefaultDir()
	if err != nil {
		t.Skip(err)
	}
	if !strings.HasPrefix(defDir, base) {
		t.Skipf("DefaultDir %q not rooted in temp dir %q", defDir, base)
	}
	olds := appdirs.LegacyProfileDirs()
	if len(olds) == 0 {
		t.Skip("no legacy profile dirs on this platform")
	}
	legacyCB := filepath.Join(olds[0], DirName)
	reg := New(Options{Dir: legacyCB})
	if err := reg.SetUserRules("||legacy-ad.test^"); err != nil {
		t.Fatal(err)
	}
	<-reg.WaitRebuilt()
	reg.Close()

	priv := profile.OpenPrivate(profile.DefaultPrefs(), nil)
	defer priv.Close()
	svc, cancel := NewForProfile(priv, nil)
	defer func() { cancel(); svc.Close() }()
	if svc.Status().Storage != "read-only" {
		t.Fatalf("storage = %q, want read-only", svc.Status().Storage)
	}
	if !blocks(svc, "https://legacy-ad.test/x.js", netload.DestScript, "https://news.example/") {
		t.Fatal("private NewForProfile did not load filters from unmigrated legacy profile")
	}

	// Once the new default profile directory exists, legacy is not used.
	if err := os.MkdirAll(defDir, 0o700); err != nil {
		t.Fatal(err)
	}
	svc2, cancel2 := NewForProfile(priv, nil)
	defer func() { cancel2(); svc2.Close() }()
	if blocks(svc2, "https://legacy-ad.test/x.js", netload.DestScript, "https://news.example/") {
		t.Fatal("legacy dir used even after new default profile dir exists")
	}

	// Symlinked legacy profile directory must never be followed.
	if runtime.GOOS != "windows" {
		base2 := t.TempDir()
		t.Setenv("XDG_DATA_HOME", base2)
		t.Setenv("HOME", base2)
		olds2 := appdirs.LegacyProfileDirs()
		if len(olds2) > 0 && strings.HasPrefix(olds2[0], base2) {
			if err := os.MkdirAll(filepath.Dir(olds2[0]), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(olds[0], olds2[0]); err != nil {
				t.Fatal(err)
			}
			svc3, cancel3 := NewForProfile(priv, nil)
			defer func() { cancel3(); svc3.Close() }()
			if blocks(svc3, "https://legacy-ad.test/x.js", netload.DestScript, "https://news.example/") {
				t.Fatal("private NewForProfile followed a symlinked legacy profile directory")
			}
		}
	}
}

// TestListStatusProgressAndFailures verifies ListStatus.Failures across
// repeated failures and recovery, plus ListStatus.Received and Expected
// during an active download (including HTTPFetcher streaming progress).
func TestListStatusProgressAndFailures(t *testing.T) {
	failNext := true
	started := make(chan struct{})
	release := make(chan struct{})
	pol := Policy{Enabled: true, Lists: []string{"easylist"}}
	var s *Service
	fetch := func(ctx context.Context, rawURL string) ([]byte, error) {
		if failNext {
			return nil, errors.New("temporary outage")
		}
		ReportProgress(ctx, 4096, 16384)
		close(started)
		<-release
		ReportProgress(ctx, 16384, 16384)
		return []byte("! Title: Test\n||prog-ad.test^\n"), nil
	}
	s = New(Options{Fetch: fetch, Policy: &pol})
	stat := func() ListStatus {
		for _, l := range s.Status().Lists {
			if l.ID == "easylist" {
				return l
			}
		}
		return ListStatus{}
	}
	// Two consecutive failures increment Failures to 2.
	s.download(context.Background(), Catalog[0])
	s.download(context.Background(), Catalog[0])
	if l := stat(); l.Failures != 2 || l.Error == "" {
		t.Fatalf("after 2 failures: %+v", l)
	}
	// Successful download reports Received/Expected mid-flight and resets Failures.
	failNext = false
	done := make(chan bool, 1)
	go func() { done <- s.download(context.Background(), Catalog[0]) }()
	<-started
	if l := stat(); !l.Downloading || l.Received != 4096 || l.Expected != 16384 {
		t.Errorf("mid-download status: %+v", l)
	}
	close(release)
	if !<-done {
		t.Fatal("download did not report changed")
	}
	if l := stat(); l.Downloading || l.Failures != 0 || l.Received != 0 || l.Expected != 0 || !l.Stored {
		t.Errorf("post-download status: %+v", l)
	}

	// HTTPFetcher streams a multi-chunk response and reports monotonic progress.
	payload := "! Title: Streamed\n" + strings.Repeat("||stream-ad.test/path\n", 4000)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		fl, _ := w.(http.Flusher)
		for off := 0; off < len(payload); off += 4096 {
			end := min(off+4096, len(payload))
			_, _ = w.Write([]byte(payload[off:end]))
			if fl != nil {
				fl.Flush()
			}
		}
	}))
	defer srv.Close()
	l := &netload.Loader{Client: srv.Client(), AllowPrivateNetwork: true, MaxBodySize: MaxListBytes}
	var calls int
	var lastRec, lastExp int64
	pctx := withProgress(context.Background(), func(rec, exp int64) {
		if rec < lastRec {
			t.Errorf("progress went backwards: %d < %d", rec, lastRec)
		}
		calls++
		lastRec, lastExp = rec, exp
	})
	body, err := HTTPFetcher(l)(pctx, srv.URL+"/list.txt")
	if err != nil {
		t.Fatalf("HTTPFetcher: %v", err)
	}
	if string(body) != payload {
		t.Fatalf("HTTPFetcher body len %d, want %d", len(body), len(payload))
	}
	if calls < 2 || lastRec != int64(len(payload)) || lastExp != int64(len(payload)) {
		t.Errorf("HTTPFetcher progress: calls=%d rec=%d exp=%d want %d", calls, lastRec, lastExp, len(payload))
	}
}
