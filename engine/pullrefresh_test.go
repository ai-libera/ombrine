package engine

import (
	"strings"
	"testing"

	"browser/platform"
	"browser/profile"
)

func TestPullRefreshTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, markup string
		want         bool
	}{
		{"top", "<div style='height:2000px'></div>", true},
		{"scrolled", "<div style='height:2000px'></div>", false},
		{"root", "<style>html{overscroll-behavior-y:contain}</style><div style='height:200px'></div>", false},
		{"body", "<style>body{overscroll-behavior:none}</style><div style='height:200px'></div>", false},
		{"nested top", "<div style='overflow:auto;height:100px'><div style='height:500px'></div></div>", true},
		{"nested scrolled", "<div id=box style='overflow:auto;height:100px'><div style='height:500px'></div></div>", false},
		{"nested contained", "<div style='overflow:auto;overscroll-behavior-y:contain;height:100px'><div style='height:500px'></div></div>", false},
		{"shadow content", `<my-app></my-app><script>
document.querySelector("my-app").attachShadow({mode:"open"}).innerHTML='<div style="height:2000px"></div>'</script>`, true},
		{"slotted contained", `<my-app><div style="height:2000px"></div></my-app><script>
document.querySelector("my-app").attachShadow({mode:"open"}).innerHTML='<div style="overflow:auto;overscroll-behavior-y:contain;height:100px"><slot></slot></div>'</script>`, false},
		{"shadow pan-x", `<my-app style="touch-action:pan-x"></my-app><script>
document.querySelector("my-app").attachShadow({mode:"open"}).innerHTML='<div style="height:2000px"></div>'</script>`, false},
		{"pan-down", "<div style='touch-action:pan-down;height:100px'></div>", false},
		{"pan-up", "<div style='touch-action:pan-up;height:100px'></div>", true},
		{"pan-x pan-down", "<div style='touch-action:pan-x pan-down;height:100px'></div>", false},
		{"pan-x pan-up", "<div style='touch-action:pan-x pan-up;height:100px'></div>", true},
		{"field", "<textarea style='width:200px;height:100px'></textarea>", false},
		{"editable", "<div contenteditable style='height:100px'>text</div>", false},
		{"touch action", "<div style='touch-action:pan-x;height:100px'></div>", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tp := loadTouchPage(t, tc.markup)
			switch tc.name {
			case "scrolled":
				tp.TouchScroll(20, 20, 0, 100)
				tp.waitFor("viewport scroll", func(d *Doc) bool { _, y := d.Scroll(); return y == 100 })
			case "nested scrolled":
				tp.TouchScroll(20, 20, 0, 50)
				wantJSSoon(t, tp, "document.querySelector('div').scrollTop", "50")
			}
			ack := tp.touch(tev(platform.TouchStart, 0, tpt(0, 20, 20)), false)
			if ack.Dropped || ack.PullRefresh != tc.want {
				t.Errorf("ack %+v, want pull %v", ack, tc.want)
			}
		})
	}
}

func TestPullRefreshSetting(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	tp := newTestPage(t, false, withProfile(prof), func(c *Config) { c.MobileViewport = true; c.PhoneUI = true })
	tp.load("about:settings")
	if !strings.Contains(docText(tp), "Pull down to reload") || prof.Prefs().Get().NoPullRefresh {
		t.Fatal("missing or disabled by default")
	}
	for _, value := range []string{"", "on"} {
		ipAct(tp, section("appearance"), map[string]string{"pullrefresh": value}, "")
		if prof.Prefs().Get().NoPullRefresh != (value == "") {
			t.Errorf("setting after %q", value)
		}
	}
}

func TestPullRefreshPost(t *testing.T) {
	t.Parallel()
	sites := newReSites(t, map[string]reRoute{
		"B/form": {body: `<form method=post action="/pay"><button id=go>pay</button></form>`},
		"B/pay":  {body: `<title>Paid</title><body style="height:2000px">receipt`},
	})
	tp := newWebPage(t, func(c *Config) { c.MaxTouchPoints = 5 })
	tp.load(sites.B.URL + "/form")
	tp.click("go")
	for _, title := range []string{"Paid", "Confirm Form Resubmission"} {
		tp.waitFor(title, func(d *Doc) bool { return d.Loaded() && d.Document().Title() == title })
		ack := tp.touch(tev(platform.TouchStart, 0, tpt(0, 20, 20)), false)
		tp.touch(tev(platform.TouchCancel, 0, tpt(0, 20, 20)), false)
		if ack.Dropped || ack.PullRefresh {
			t.Errorf("%s: ack %+v", title, ack)
		}
		if title == "Paid" {
			tp.Reload()
		}
	}
	if len(sites.seen("B", "POST", "/pay")) != 1 {
		t.Error("payment repeated")
	}
}
