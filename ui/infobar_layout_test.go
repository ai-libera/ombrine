package ui

import (
	"image"
	"slices"
	"strings"
	"testing"

	"browser/a11y"
	"browser/engine"
	"browser/internal/geom"
	"browser/internal/i18n"
	"browser/spell"
)

func TestPhoneInfoBarMessages(t *testing.T) {
	old := i18n.Current()
	defer i18n.SetLanguage(old)
	h := startTouch(t, 804, 1600, 2, true, Config{})
	prof := guiProfile()
	h.call(func() {
		for _, width := range []int{360, 402, 430, 600, 500, 560} {
			tab1 := &tab{url: "https://example.org/"}
			b := &Browser{face: h.b.face, scale: 2, ch: h.b.ch, w: 2 * width, h: 1600, tabs: []*tab{tab1}, prof: prof}
			b.ph.on = width != 500 && width != 560
			if width == 600 {
				b.h = 720
			}
			b.ch = int(b.chromeUIH() * b.scale)
			p := b.painter(nil)
			narrow := b.infoBarRect(0, false)
			msg, _, _ := infoBarRows(narrow)
			lines := infoBarLines(p, msg, []string{strings.Repeat("x", 1024)})
			if len(lines) != 3 || !strings.HasSuffix(lines[2], "…") {
				t.Errorf("long message not elided: %q", lines)
			}
			for _, lang := range append(append([]i18n.Lang(nil), i18n.Languages...), i18n.Pseudo) {
				i18n.SetLanguage(lang)
				check := func(name string, msg geom.Rect, forms []string, buttons ...geom.Rect) {
					lines := infoBarLines(p, msg, forms)
					if len(lines) == 0 || len(lines) > 3 || strings.Trim(strings.Join(lines, ""), " …") == "" {
						t.Errorf("%s %d %s: missing message in %v", lang, width, name, msg)
					}
					if lang != i18n.Pseudo && (name == "GPU" || name == "video" || name == "JS") && (strings.HasSuffix(strings.Join(lines, ""), "…") || len(lines) == 1 && p.measure(lines[0]) > msg.W()) {
						t.Errorf("%s %d %s: truncated %q", lang, width, name, lines)
					}
					x := 0.0
					for _, r := range buttons {
						if r.Empty() || r.Min.Y < msg.Max.Y || r.Min.X < x || r.Max.X > b.uiW() {
							t.Errorf("%s %d %s: buttons %v overlap or outside message %v", lang, width, name, buttons, msg)
						}
						x = r.Max.X
					}
				}
				for _, req := range []gpuBarReq{
					{kind: barSpellDL, msg: spellNoteMessages([]spell.LangStatus{{Lang: "en-US", Name: "English"}})},
					{kind: barGPU, site: "example.org"},
					{kind: barHWVideo, site: "example.org"},
					{kind: barReload, reason: engine.ReloadReasonGPU},
					{kind: barReload, reason: engine.ReloadReasonJS},
					{kind: barReload},
				} {
					r := b.gpuBarRectFor(req)
					msg, a, n, c := b.gpuBarPartsFor(p, r, req)
					if msg.Max.X > c.Min.X || c != gpuBarCloseRect(r) {
						t.Errorf("close %v message %v", c, msg)
					}
					switch req.kind {
					case barSpellDL:
						check("dictionary", msg, barMessages(req))
					case barReload:
						check("reload", msg, barMessages(req), a)
					default:
						check(map[barKind]string{barGPU: "GPU", barHWVideo: "video"}[req.kind], msg, barMessages(req), a, n)
						la, ln := gpuBarLabels(r.W())
						if p.measure(la)+8 > a.W() || p.measure(ln)+8 > n.W() {
							t.Errorf("%s %d: cramped permission labels %v %v", lang, width, a, n)
						}
					}
				}
				r := b.infoBarRect(b.chromeUIH(), false)
				msg, a, o, _ := b.jsBarParts(p, r)
				check("JS", msg, b.jsBarMessages(), a, o)
				la, lo := b.jsBarButtonLabels(r.W())
				if p.measure(la)+8 > a.W() || p.measure(lo)+8 > o.W() {
					t.Errorf("%s %d: cramped JS labels", lang, width)
				}
				checkOtherBars(t, b, p)
				checkTranslatedControls(t, b, p)
			}
		}
	})
}

func checkOtherBars(t *testing.T, b *Browser, p *painter) {
	tab1 := b.cur()
	tab1.xl = &xlTab{run: &xlRun{lang: "fr", to: "English", provider: "Example", host: "example.org"}}
	b.xl.confirm = tab1
	b.gpubar.pending = map[*tab][]gpuBarReq{tab1: {{kind: barReload, site: "example.org"}}}
	top, _ := b.gpuBarRect()
	xl, ok := b.xlBarRect()
	text, msg, bs, _ := b.xlBarParts(p, xl, tab1)
	if !ok || xl.Min.Y != top.Max.Y || len(bs) != 2 || bs[0].r.Min.Y < msg.Max.Y || len(infoBarLines(p, msg, []string{text})) == 0 {
		t.Errorf("%s %g: stacked translation %v %v %v", i18n.Current(), b.uiW(), top, xl, bs)
	}
	for _, k := range []sessionBarKind{sessionBarCrash, sessionBarOffer, sessionBarProfileInUse, sessionBarCT, sessionBarUpdate} {
		b.sbar = &sessionBar{kind: k, version: "123.456.789"}
		btn, _ := b.sessionBarButtons(p)
		msg, _, _, _ := b.sessionBarParts(p)
		if btn.Empty() || btn.Min.X < 0 || btn.Min.Y < msg.Max.Y {
			t.Errorf("session button %v", btn)
		}
	}
	b.sbar = nil
	b.perm.tabs = map[*tab]*permTab{tab1: {state: engine.CaptureState{Screen: true}}}
	share, _ := b.shareBarRect()
	stop, show := b.shareBarButtons(share, true)
	_, hang, wait, _ := b.hangBarParts(p)

	if show.Min.X < share.Min.X || stop.Min.Y < share.Min.Y+42 || hang.Empty() || wait.Min.X < 0 {
		t.Errorf("%s %g: share %v hang %v", i18n.Current(), b.uiW(), show, hang)
	}
	b.ntf.toasts = []*notifToast{{}}
	b.notifLayout()
	b.perm.bubble = &permBubble{pp: &permPending{req: engine.PermissionRequest{Notifications: true, CanRemember: true}}}
	b.permLayout()
	b.dl.prompts = []dlPrompt{{origin: tab1.url}}
	dl := b.dlLayout(p)
	for _, r := range []geom.Rect{b.ntf.toasts[0].rect, b.perm.bubble.rect, dl.prompts[0]} {
		if r.Empty() || r.Min.X < 0 || r.Max.X > b.uiW() {
			t.Errorf("prompt outside %g: %v", b.uiW(), r)
		}
	}
	if dl.pacts[0].r.Min.Y-dl.prompts[0].Min.Y < 60 {
		t.Error("automatic download prompt needs three lines")
	}
}

func TestDesktopInfoBarGeometry(t *testing.T) {
	old := i18n.Current()
	defer i18n.SetLanguage(old)
	i18n.SetLanguage(i18n.English)
	h := startTouch(t, 1280, 800, 1, false, Config{})
	h.call(func() {
		b := h.b
		p := b.painter(nil)
		r := b.infoBarRect(b.chromeUIH(), false)
		msg, a, n, c := b.gpuBarPartsFor(p, r, gpuBarReq{kind: barGPU})
		la, ln := gpuBarLabels(1280)
		if r.H() != 34 || msg.Min.X != 38 || msg.Max.X != a.Min.X-10 || a.W() != p.measure(la)+24 || a.H() != 24 || a.Max.X+8 != n.Min.X || n.W() != p.measure(ln)+24 || n.Max.X+10 != c.Min.X || c.Max.X != 1272 {
			t.Errorf("desktop layout %v %v %v %v", msg, a, n, c)
		}
		jm, ja, _, jc := b.jsBarParts(p, r)
		if jm.Max.X != ja.Min.X-10 || jc != c || ja.H() != 24 {
			t.Errorf("desktop JS geometry %v %v", jm, ja)
		}
		b = &Browser{face: b.face, scale: 1, ch: b.ch, w: 1280, h: 800, tabs: []*tab{{}}}
		b.sbar = &sessionBar{}
		b.ag.v.live = true
		if b.sessionBarRect().H() != 34 || b.agentBarRect().H() != 28 || b.sessionBarRect().Max.Y != b.agentBarRect().Min.Y {
			t.Error("desktop chrome bar heights")
		}
		b.perm.bubble = &permBubble{pp: &permPending{req: engine.PermissionRequest{Camera: true, CanRemember: true}}}
		b.permLayout()
		if b.perm.bubble.rect.W() != 372 || b.perm.bubble.rect.H() != 130 {
			t.Errorf("desktop permission %v", b.perm.bubble.rect)
		}
		b.dl.prompts = []dlPrompt{{origin: "https://a.co"}}
		dl := b.dlLayout(p)
		if dl.prompts[0].H() != 64 || dl.pacts[0].r.W() != 70 {
			t.Errorf("desktop download %v", dl.prompts)
		}
		b.perm.tabs = map[*tab]*permTab{b.cur(): {state: engine.CaptureState{Screen: true}}}
		if share, ok := b.shareBarRect(); !ok || share.H() != 42 {
			t.Errorf("desktop sharing %v", share)
		}
	})
}

func TestPhoneInfoBarPaint(t *testing.T) {
	old := i18n.Current()
	defer i18n.SetLanguage(old)
	i18n.SetLanguage(i18n.English)
	prof := guiProfile()
	_ = engine.SetGPUMode(prof.Prefs(), engine.GPUModeAsk)
	_ = engine.SetHWVideoMode(prof.Prefs(), engine.HWVideoSites)
	h := startTouch(t, 804, 1600, 2, true, Config{})
	h.call(func() {
		page := &tab{url: "https://example.org/"}
		b := &Browser{face: h.b.face, scale: 2, ch: h.b.ch, w: 804, h: 1600, tabs: []*tab{page}, prof: prof}
		b.ph.on = true
		for _, req := range []gpuBarReq{
			{kind: barSpellDL, site: "example.org", msg: spellNoteMessages([]spell.LangStatus{{Lang: "en-US"}})},
			{kind: barGPU, site: "example.org"},
			{kind: barHWVideo, site: "player.example", top: "example.org"},
		} {
			if _, forced := engine.GPUEnvOverride(); forced && req.kind == barGPU {
				continue
			}
			if _, forced := engine.HWVideoEnvOverride(); forced && req.kind == barHWVideo {
				continue
			}
			b.gpubar.pending = map[*tab][]gpuBarReq{page: {req}}
			img := image.NewRGBA(image.Rect(0, 0, b.w, b.h))
			p := b.painter(img)
			b.paintGPUBar(p)
			snap, _, msg, ok := b.gpuBarCurrentSnap(p)
			if !ok || !b.gpuBarSynced() || !b.gpuBarEarly() {
				t.Errorf("bar %d missing or unguarded", req.kind)
				continue
			}
			// Ignore the bottom rule and sample only the text area.
			r := b.dev(msg)
			ink := false
			for y := int(r.Min.Y) + 3; y < int(r.Max.Y)-3 && !ink; y++ {
				for x := int(r.Min.X); x < int(r.Max.X); x++ {
					if img.RGBAAt(x, y) != img.RGBAAt(2, y) {
						ink = true
						break
					}
				}
			}
			if !ink {
				t.Errorf("bar %d painted no text at 402 px", req.kind)
			}
			var items []string
			_, nodes := b.gpuBarAXNodes(func(id a11y.NodeID, item, name string, enabled bool, r geom.Rect) a11y.Node {
				return a11y.Node{ID: id, Name: item, Bounds: b.dev(r)}
			}, nil, nil)
			for _, node := range nodes[1:] {
				items = append(items, node.Name)
			}
			if !slices.Equal(items, b.gpuBarItems()) || nodes[0].Bounds != b.dev(snap.box) || nodes[0].Name != barMessages(req)[0] {
				t.Errorf("bar %d accessibility mismatch %v", req.kind, items)
			}
			b.w = 720
			if b.gpuBarSynced() || !b.gpuBarEarly() {
				t.Error("accepted stale layout")
			}
			b.w = 804
		}
	})
}

func checkTranslatedControls(t *testing.T, b *Browser, p *painter) {
	if i18n.Current() == i18n.Pseudo {
		return
	}
	width := b.uiW()
	fit := func(label string, r geom.Rect) {
		if r.Min.X < 0 || r.Max.X > width || p.measure(label)+7.99 > r.W() {
			t.Errorf("%s %g: %q needs %.1f plus padding in %v", i18n.Current(), width, label, p.measure(label), r)
		}
	}
	separate := func(a, c geom.Rect) {
		if a.Min.X < c.Max.X && c.Min.X < a.Max.X && a.Min.Y < c.Max.Y && c.Min.Y < a.Max.Y {
			t.Errorf("%s %g: overlap %v %v", i18n.Current(), width, a, c)
		}
	}
	paint := b.painter(image.NewRGBA(image.Rect(0, 0, b.w, 800)))
	old := textElided
	defer func() { textElided = old }()
	textElided = func(s string, w, maxW float64) {
		t.Errorf("%s %g: elided %q (%.1f > %.1f)", i18n.Current(), width, s, w, maxW)
	}
	block := i18n.T("common.block", "Block")
	for _, req := range []engine.PermissionRequest{{Camera: true, Microphone: true, CanRemember: true}, {StorageAccess: true}, {ClipboardRead: true}, {Notifications: true}} {
		bb := &permBubble{pp: &permPending{req: req}}
		b.perm.bubble = bb
		b.permLayout()
		a, c, d := bb.buttonRects()
		fit(block, a)
		fit(permOnceLabel(req), c)
		separate(a, c)
		if req.CanRemember {
			fit(i18n.T("permission.allow_always", "Allow always"), d)
			separate(a, d)
			separate(c, d)
		}
		if !req.Camera && (len(bb.lines) == 0 || strings.HasSuffix(strings.Join(bb.lines, ""), "…")) {
			t.Errorf("%s %g: clipped permission %q", i18n.Current(), width, bb.lines)
		}
		b.paintPermBubble(paint, bb)
	}
	dl := b.dlLayout(p)
	fit(i18n.T("common.allow", "Allow"), dl.pacts[0].r)
	fit(block, dl.pacts[1].r)
	separate(dl.pacts[0].r, dl.pacts[1].r)
	if b.ntf.toasts[0].rect.Min.Y != b.chromeUIH()+8 {
		t.Errorf("toast offset at %g", width)
	}
	b.ag.v.live = true
	act, stop := b.agentBarButtons(p)
	fit(i18n.T("agent_ui.activity", "Activity"), act)
	fit(i18n.T("agent_ui.stop", "Stop"), stop)
	separate(act, stop)
	if act.Min.Y < b.agentBarRect().Min.Y+infoMessageH || stop.Max.Y > b.chromeUIH() {
		t.Errorf("warning and actions overlap at %g", width)
	}
	b.paintAgentBar(paint)
	b.as = &b.asReg
	b.as.running = true
	b.as.md.mode = "yolo"
	b.paintAgentBar(paint)
	b.as.running = false
	b.ag.v.live = false
	b.sbar = &sessionBar{kind: sessionBarProfileInUse}
	a, _ := b.sessionBarButtons(p)
	c := b.sessionBarSecond(p)
	msg, label := b.sbar.text()
	fit(label, a)
	fit(profileInUseTemporary(), c)
	separate(a, c)
	mr, _, _, _ := b.sessionBarParts(p)
	if strings.HasSuffix(strings.Join(infoBarLines(p, mr, []string{msg}), ""), "…") {
		t.Errorf("%s %g: profile warning truncated", i18n.Current(), width)
	}
	b.sbar = nil
	page := b.cur()
	confirm, _ := b.xlBarRect()
	_, _, actions, _ := b.xlBarParts(p, confirm, page)
	for _, bt := range actions {
		fit(bt.label, bt.r)
	}
	b.xl.confirm = nil
	for _, state := range []struct {
		original bool
		failure  string
	}{{}, {original: true}, {failure: "offline"}} {
		page.xl.run.original = state.original
		page.xl.run.err = state.failure
		_, all := b.xlBarState(page)
		r, _ := b.xlBarRect()
		_, _, visible, _ := b.xlBarParts(p, r, page)
		for i, bt := range visible {
			box := bt.r
			if bt.id == "lang" {
				box.Max.X -= xlChevW
			}
			fit(bt.label, box)
			if i > 0 {
				separate(visible[i-1].r, bt.r)
			}
		}
		for _, bt := range all {
			if slices.ContainsFunc(visible, func(v xlBtn) bool { return v.id == bt.id }) {
				continue
			}
			b.xlLangMenu(page, false)
			if b.fx.menu == nil || !slices.ContainsFunc(b.fx.menu.entries, func(e menuEntry) bool { return e.label == bt.label && e.act != nil }) {
				t.Errorf("%s %g: lost translation action %s", i18n.Current(), width, bt.id)
			}
			b.fx.menu = nil
		}
	}
}

func TestInfoBarSingleRowBoundary(t *testing.T) {
	old := i18n.Current()
	defer i18n.SetLanguage(old)
	h := startTouch(t, 1280, 800, 1, false, Config{})
	h.call(func() {
		for _, size := range []struct {
			width int
			phone bool
		}{{760, false}, {900, true}} {
			b := &Browser{face: h.b.face, scale: 1, w: size.width, h: 800}
			b.ph.on = size.phone
			p := b.painter(nil)
			for _, lang := range i18n.Languages {
				i18n.SetLanguage(lang)
				for _, kind := range []barKind{barGPU, barHWVideo} {
					req := gpuBarReq{kind: kind, site: "example.org"}
					r := b.gpuBarRectFor(req)
					msg, _, _, _ := b.gpuBarPartsFor(p, r, req)
					lines := infoBarLines(p, msg, barMessages(req))
					for _, line := range lines {
						if p.measure(line) > msg.W() || strings.HasSuffix(line, "…") {
							t.Errorf("%s %d: %q needs %.1f in %.1f", lang, size.width, line, p.measure(line), msg.W())
						}
					}
				}
			}
		}
	})
}
