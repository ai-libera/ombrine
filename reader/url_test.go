package reader

import (
	"strings"
	"testing"

	htmlp "browser/html"
)

// Reader links, images and video embeds resolve URLs with the browser's
// WHATWG URL parser and only emit valid absolute http(s) URLs with a
// host (plus mailto: and fragments on links), dropping invalid hrefs
// while keeping the link text.
func TestURLResolutionAndValidation(t *testing.T) {
	base := mustURL("https://news.example/dir/story.html")
	b := newBuilder(base)

	// Valid absolute, relative, same-scheme relative, mailto and fragment links.
	for _, tc := range []struct{ in, want string }{
		{"https:0", "https://news.example/dir/0"},
		{"https:/other", "https://news.example/other"},
		{"https://example.com/a/b", "https://example.com/a/b"},
		{"https://user:pw@example.com/a", "https://example.com/a"},
		{"https://user:pw@news.example/dir/story.html#sec", "#rd-sec"},
		{"https://trusted.example\\@evil.example", "https://trusted.example/@evil.example"},
		{"mailto:a@b.example", "mailto:a@b.example"},
		{"MAILTO:a@b.example", "mailto:a@b.example"},
		{"#fn1", "#rd-fn1"},
		// Invalid / hostless / disallowed schemes: dropped.
		{"https://", ""},
		{"http://", ""},
		{"http:", ""},
		{"https://:80/path", ""},
		{"https://user:pw@/", ""},
		{"https://[]/path", ""},
		{"https://example.com:99999/path", ""},
		{"https://bad host/path", ""},
		{"java\tscript:alert(1)", ""},
		{"\x01javascript:alert(1)", ""},
		{"file:///etc/passwd", ""},
		{"data:text/html,hi", ""},
	} {
		if got := b.href(tc.in); got != tc.want {
			t.Errorf("href(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Without a base URL, relative and hostless references are dropped.
	nb := newBuilder(nil)
	for _, bad := range []string{"/rel/path", "page.html", "https:", "https://", "http:", "https://:443/x", "https://user:pw@/"} {
		if got := nb.href(bad); got != "" {
			t.Errorf("nil-base href(%q) = %q, want empty", bad, got)
		}
		if got := nb.imageURL(bad); got != "" {
			t.Errorf("nil-base imageURL(%q) = %q, want empty", bad, got)
		}
	}

	// Invalid image URLs and srcset candidates are dropped.
	for _, bad := range []string{"https://", "http:", "https://:80/a.png", "https://example.com:99999/a.png", "mailto:a@b.example", "#frag"} {
		if got := b.imageURL(bad); got != "" {
			t.Errorf("imageURL(%q) = %q, want empty", bad, got)
		}
	}
	if got := b.srcset("https:// 1x, https:0 2x, http: 3x, /ok.jpg 4x"); got != "https://news.example/dir/0 2x, https://news.example/ok.jpg 4x" {
		t.Errorf("srcset = %q", got)
	}

	// Backslash-credential trick must not be treated as a YouTube embed.
	if isVideoURL(`https://evil.example\@www.youtube.com/embed/abc`) {
		t.Error("isVideoURL accepted backslash-credential spoofing URL")
	}

	// End-to-end: invalid href drops the attribute but keeps link text;
	// invalid og:image does not produce a broken LeadImage.
	src := `<html><head><title>URL validation article title words</title>
<meta property="og:image" content="https://"></head><body><article>
<p>` + para + `<a href="https://">kept empty-host text</a> and <a href="http:">kept bare-scheme text</a> and <a href="https:0">resolved same-scheme</a>.</p>
<p><img src="https://" alt="bad"><img src="http:" alt="bad2"></p>
<p>` + para + para + `</p></article></body></html>`
	a, err := Extract(parse(t, src), Options{URL: base})
	if err != nil {
		t.Fatal(err)
	}
	if a.LeadImage != "" {
		t.Errorf("LeadImage = %q, want empty", a.LeadImage)
	}
	out := htmlp.SerializeChildren(a.Content)
	for _, want := range []string{"<a>kept empty-host text</a>", "<a>kept bare-scheme text</a>", `href="https://news.example/dir/0"`} {
		if !strings.Contains(out, want) {
			t.Errorf("content lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{`href="https://"`, `href="http:"`, `href="https:0"`, "<img"} {
		if strings.Contains(out, bad) {
			t.Errorf("content keeps %q:\n%s", bad, out)
		}
	}
}
