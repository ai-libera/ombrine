package text

import (
	"os"
	"path/filepath"
	"testing"

	"browser/internal/androidenv"

	"golang.org/x/image/font/gofont/goregular"
)

func TestCFF2SystemFontIndexed(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("sfnt", "testdata", "cff2var.otf"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "cff2var.otf")
	writeFile(t, path, raw)

	for _, platform := range []string{"android", "linux", "windows", "darwin"} {
		t.Run(platform, func(t *testing.T) {
			db := newFontDB(platform, []string{dir})
			db.mu.Lock()
			db.ensureScanned()
			var found *faceEntry
			for _, e := range db.entries {
				if e.path == path {
					found = e
					break
				}
			}
			db.mu.Unlock()
			if found == nil {
				t.Fatal("CFF2 font cff2var.otf was not indexed by FontDB")
			}
			f := db.Match([]string{found.family}, 400, StyleNormal, 100)
			if primaryFamily(f) != found.family {
				t.Fatalf("Match(%q) = %q, want %q", found.family, primaryFamily(f), found.family)
			}
			gid, ok := f.GlyphIndex('A')
			if !ok {
				t.Fatal("GlyphIndex('A') = false")
			}
			p400 := f.GlyphPath(gid)
			if p400 == nil || p400.Empty() {
				t.Fatal("empty CFF2 glyph path at weight 400")
			}
			prev := p400.Bounds()
			for _, weight := range []int{700, 900} {
				f := db.Match([]string{found.family}, weight, StyleNormal, 100)
				p := f.GlyphPath(gid)
				if bold, _ := syntheticFlags(f); bold || p == nil || p.Empty() || p.Bounds() == prev {
					t.Fatalf("weight %d did not use a distinct variable outline", weight)
				}
				prev = p.Bounds()
			}
		})
	}
}

func makeFakeCJKFontDir(t *testing.T, runes []rune) string {
	t.Helper()
	sys := filepath.Join(t.TempDir(), "system", "fonts")
	writeFile(t, filepath.Join(sys, "Roboto-Regular.ttf"), renamed(t, goregular.TTF, "Roboto", "Regular"))
	writeFile(t, filepath.Join(sys, "NotoSerif-Regular.ttf"), renamed(t, goregular.TTF, "Noto Serif", "Regular"))

	mkFace := func(fam string) []byte {
		return buildTestFontWithNamesAndRunes(t, []testNameRec{
			{0x0409, 1, fam},
			{0x0409, 2, "Regular"},
			{0x0409, 4, fam},
			{0x0409, 6, fam},
		}, runes)
	}
	writeFile(t, filepath.Join(sys, "NotoSansCJK-Regular.ttc"), buildTTC(
		mkFace("Noto Sans CJK JP"),
		mkFace("Noto Sans CJK KR"),
		mkFace("Noto Sans CJK SC"),
		mkFace("Noto Sans CJK TC"),
		mkFace("Noto Sans CJK HK"),
	))
	writeFile(t, filepath.Join(sys, "NotoSerifCJK-Regular.ttc"), buildTTC(
		mkFace("Noto Serif CJK JP"),
		mkFace("Noto Serif CJK KR"),
		mkFace("Noto Serif CJK SC"),
		mkFace("Noto Serif CJK TC"),
		mkFace("Noto Serif CJK HK"),
	))
	return sys
}

// TestCJKSerifHKAndLocaleFallback verifies serif CJK fallback, Hong Kong
// regional variants, Vertical Forms (U+FE10-U+FE1F), and Android system
// locale fallback for no-lang text.
func TestCJKSerifHKAndLocaleFallback(t *testing.T) {
	const (
		han     = '直' // U+76F4
		vertEll = '︙' // U+FE19 (Vertical Forms)
		vertBkt = '︵' // U+FE35 (CJK Compatibility Forms)
	)
	sys := makeFakeCJKFontDir(t, []rune{han, vertEll, vertBkt})
	db := newFontDB("android", []string{sys})

	oldLocales := androidenv.Locales()
	t.Cleanup(func() {
		androidenv.SetLocales(oldLocales)
		FlushShapeCache()
	})
	androidenv.SetLocales(nil)
	FlushShapeCache()

	sans := db.Match([]string{"sans-serif"}, 400, StyleNormal, 100)
	serif := db.Match([]string{"serif"}, 400, StyleNormal, 100)
	docSerif := db.NewDocumentDB().Match([]string{"serif"}, 400, StyleNormal, 100)

	cases := []struct {
		name string
		face Face
		lang string
		r    rune
		want string
	}{
		{"sans ja", sans, "ja", han, "Noto Sans CJK JP"},
		{"sans zh-Hans", sans, "zh-Hans", han, "Noto Sans CJK SC"},
		{"sans zh-Hant", sans, "zh-Hant", han, "Noto Sans CJK TC"},
		{"sans zh-HK", sans, "zh-HK", han, "Noto Sans CJK HK"},
		{"sans zh-Hant-MO", sans, "zh-Hant-MO", han, "Noto Sans CJK HK"},
		{"sans private", sans, "zh-Hant-x-HK", han, "Noto Sans CJK TC"},
		{"sans zh-Hant-HK", sans, "zh-Hant-HK", han, "Noto Sans CJK HK"},
		{"sans ko", sans, "ko", han, "Noto Sans CJK KR"},
		{"sans no-lang", sans, "", han, "Noto Sans CJK SC"},
		{"serif ja", serif, "ja", han, "Noto Serif CJK JP"},
		{"serif zh-Hans", serif, "zh-Hans", han, "Noto Serif CJK SC"},
		{"serif zh-Hant", serif, "zh-Hant", han, "Noto Serif CJK TC"},
		{"serif zh-HK", serif, "zh-HK", han, "Noto Serif CJK HK"},
		{"serif zh-Hant-HK", serif, "zh-Hant-HK", han, "Noto Serif CJK HK"},
		{"serif ko", serif, "ko", han, "Noto Serif CJK KR"},
		{"serif no-lang", serif, "", han, "Noto Serif CJK SC"},
		{"doc serif ja", docSerif, "ja", han, "Noto Serif CJK JP"},
		{"vert form FE19 serif ja", serif, "ja", vertEll, "Noto Serif CJK JP"},
		{"vert form FE35 serif ko", serif, "ko", vertBkt, "Noto Serif CJK KR"},
	}
	for _, tc := range cases {
		gs := Shape(tc.face, 16, string(tc.r), ShapeOptions{Language: tc.lang})
		if len(gs) != 1 {
			t.Fatalf("%s: got %d glyphs, want 1", tc.name, len(gs))
		}
		if got := baseFace(gs[0].Face).Family(); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}

	// No-lang text follows Android's system locale list, and switching
	// locales must not serve stale shape-cache entries.
	androidenv.SetLocales([]string{"en-US", "ja-JP"})
	for _, tc := range []struct {
		name string
		face Face
		want string
	}{
		{"locale ja sans", sans, "Noto Sans CJK JP"},
		{"locale ja serif", serif, "Noto Serif CJK JP"},
	} {
		gs := Shape(tc.face, 16, string(han), ShapeOptions{})
		if got := baseFace(gs[0].Face).Family(); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}

	androidenv.SetLocales([]string{"ko-KR"})
	gs := Shape(sans, 16, string(han), ShapeOptions{})
	if got := baseFace(gs[0].Face).Family(); got != "Noto Sans CJK KR" {
		t.Errorf("locale switched to ko-KR: got %q, want %q", got, "Noto Sans CJK KR")
	}
}

func TestCJKCollectionStorage(t *testing.T) {
	sys := makeFakeCJKFontDir(t, []rune{'直'})
	for _, platform := range []string{"android", "linux", "windows", "darwin"} {
		t.Run(platform, func(t *testing.T) {
			db := newFontDB(platform, []string{sys})
			for _, family := range []string{"Noto Sans CJK ", "Noto Serif CJK "} {
				var first *byte
				for i, region := range []string{"JP", "KR", "SC", "TC", "HK"} {
					f := baseFace(db.Match([]string{family + region}, 400, StyleNormal, 100)).(*sfntFace)
					if f.index != i || len(f.data) < 4 || string(f.data[:4]) != "ttcf" {
						t.Fatalf("%s%s lost collection index %d", family, region, i)
					}
					if i == 0 {
						first = &f.data[0]
					} else if first != &f.data[0] {
						t.Fatalf("%s%s has a private copy", family, region)
					}
				}
			}
		})
	}
}

func TestAndroidCJKFileOverrides(t *testing.T) {
	// Deliberately swap the default indices so family-name guesses fail.
	cfg, err := parseAndroidFontsXML([]byte(`<familyset>
		<family lang="ja">
			<font index="3" fallbackFor="serif">NotoSerifCJK-Regular.ttc</font>
			<font index="1">NotoSansCJK-Regular.ttc</font>
		</family>
	</familyset>`))
	if err != nil {
		t.Fatal(err)
	}
	db := newFontDB("android", []string{makeFakeCJKFontDir(t, []rune{'直'})})
	db.plat = androidPlatformFonts(cfg)
	for _, tc := range []struct{ generic, want string }{
		{"sans-serif", "Noto Sans CJK KR"}, {"serif", "Noto Serif CJK TC"},
	} {
		m := db.Match([]string{"Missing", tc.generic}, 400, StyleNormal, 100).(*MatchedFace)
		if got := m.FaceForRuneLang('直', "ja").Family(); got != tc.want {
			t.Errorf("%s got %s, want %s", tc.generic, got, tc.want)
		}
	}
}

func TestCJKAndroidMixedLanguage(t *testing.T) {
	old := androidenv.Locales()
	t.Cleanup(func() { androidenv.SetLocales(old); FlushShapeCache() })
	db := newFontDB("android", []string{makeFakeCJKFontDir(t, []rune{'直'})})
	for _, d := range []*FontDB{db, db.NewDocumentDB()} {
		d.DefaultFamily = "serif"
		for _, tc := range []struct{ family, style string }{
			{"Times New Roman", "Serif"}, {"Georgia", "Serif"}, {"Noto Serif", "Serif"},
			{"Missing", "Serif"}, {"Arial", "Sans"}, {"Roboto", "Sans"},
		} {
			m := d.Match([]string{tc.family}, 400, StyleNormal, 100).(*MatchedFace)
			for _, loc := range []struct{ tag, region string }{{"ja-JP", "JP"}, {"ko-KR", "KR"}} {
				androidenv.SetLocales([]string{"fr", loc.tag})
				want := "Noto " + tc.style + " CJK " + loc.region
				if got := m.FaceForRuneLang('直', "en").Family(); got != want {
					t.Errorf("%s: en with %s got %s want %s", tc.family, loc.tag, got, want)
				}
				g := Shape(m, 16, "A直", ShapeOptions{Language: "tr"})
				if len(g) != 2 || g[1].Face.Family() != want {
					t.Errorf("%s: tr with %s want %s", tc.family, loc.tag, want)
				}
			}
		}
	}
}

func TestCJKBopo(t *testing.T) {
	if got := cjkFallbackLang("zh-Bopo"); got != 't' {
		t.Errorf("zh-Bopo = %c, want t", got)
	}
}

func TestCJKDesktopHK(t *testing.T) {
	db := newFontDB("linux", []string{makeFakeCJKFontDir(t, []rune{'直'})})
	m := db.Match([]string{"sans-serif"}, 400, StyleNormal, 100).(*MatchedFace)
	for _, tag := range []string{"zh-Hant-HK", "zh-Hant-MO"} {
		if got := m.FaceForRuneLang('直', tag).Family(); got != "Noto Sans CJK HK" {
			t.Errorf("%s: got %s", tag, got)
		}
	}
}

func TestCJKDesktopSerif(t *testing.T) {
	db := newFontDB("linux", []string{makeFakeCJKFontDir(t, []rune{'直'})})
	for _, d := range []*FontDB{db, db.NewDocumentDB()} {
		for _, tc := range []struct{ family, want string }{
			{"sans-serif", "Noto Sans CJK JP"}, {"serif", "Noto Serif CJK JP"},
			{"Missing", "Noto Serif CJK JP"},
		} {
			f := d.Match([]string{tc.family}, 400, StyleNormal, 100)
			g := Shape(f, 16, "直", ShapeOptions{Language: "ja"})
			if len(g) != 1 || g[0].Face.Family() != tc.want {
				t.Errorf("%s: want %s", tc.family, tc.want)
			}
		}
	}
}
