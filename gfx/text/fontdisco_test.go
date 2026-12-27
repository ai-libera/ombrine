package text

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"browser/internal/geom"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

// ---- synthetic font files ----

// nameTable builds a format-0 name table (Windows, English) with the
// family, subfamily, full and PostScript names.
func nameTable(family, sub string) []byte {
	type rec struct {
		id  uint16
		val string
	}
	recs := []rec{{1, family}, {2, sub}, {4, family + " " + sub}, {6, "PS-" + sub}}
	var strs []byte
	hdr := make([]byte, 6+12*len(recs))
	binary.BigEndian.PutUint16(hdr[2:], uint16(len(recs)))
	binary.BigEndian.PutUint16(hdr[4:], uint16(len(hdr)))
	for i, r := range recs {
		var enc []byte
		for _, u := range utf16.Encode([]rune(r.val)) {
			enc = binary.BigEndian.AppendUint16(enc, u)
		}
		e := hdr[6+12*i:]
		binary.BigEndian.PutUint16(e[0:], 3)
		binary.BigEndian.PutUint16(e[2:], 1)
		binary.BigEndian.PutUint16(e[4:], 0x409)
		binary.BigEndian.PutUint16(e[6:], r.id)
		binary.BigEndian.PutUint16(e[8:], uint16(len(enc)))
		binary.BigEndian.PutUint16(e[10:], uint16(len(strs)))
		strs = append(strs, enc...)
	}
	return append(hdr, strs...)
}

// renamed returns src (a plain sfnt) with its name table replaced.
func renamed(t testing.TB, src []byte, family, sub string) []byte {
	t.Helper()
	d, err := openDir(bytes.NewReader(src), int64(len(src)), 0)
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string][]byte{}
	for tag := range d.tables {
		b, err := d.table(tag, len(src))
		if err != nil {
			t.Fatal(err)
		}
		tables[tag] = b
	}
	tables["name"] = nameTable(family, sub)
	return buildSFNT(binary.BigEndian.Uint32(src), tables)
}

// buildTTC concatenates plain sfnt fonts into a TrueType collection.
func buildTTC(fonts ...[]byte) []byte {
	out := make([]byte, 12+4*len(fonts))
	copy(out, "ttcf")
	binary.BigEndian.PutUint32(out[4:], 0x00010000)
	binary.BigEndian.PutUint32(out[8:], uint32(len(fonts)))
	for i, f := range fonts {
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		base := len(out)
		binary.BigEndian.PutUint32(out[12+4*i:], uint32(base))
		out = append(out, f...)
		n := int(binary.BigEndian.Uint16(f[4:]))
		for j := 0; j < n; j++ {
			r := base + 12 + 16*j + 8
			binary.BigEndian.PutUint32(out[r:], binary.BigEndian.Uint32(out[r:])+uint32(base))
		}
	}
	return out
}

// buildDfont wraps fonts as 'sfnt' resources of a Mac resource fork.
func buildDfont(fonts ...[]byte) []byte {
	const dataOff = 256
	var data []byte
	var offs []int
	for _, f := range fonts {
		offs = append(offs, len(data))
		data = binary.BigEndian.AppendUint32(data, uint32(len(f)))
		data = append(data, f...)
	}
	m := make([]byte, 28)
	binary.BigEndian.PutUint16(m[24:], 28)  // type list offset
	binary.BigEndian.PutUint16(m[26:], 0)   // name list offset (unused)
	m = binary.BigEndian.AppendUint16(m, 0) // one type
	m = append(m, "sfnt"...)
	m = binary.BigEndian.AppendUint16(m, uint16(len(fonts)-1))
	m = binary.BigEndian.AppendUint16(m, 2+8) // ref list, from type list
	for i, o := range offs {
		m = binary.BigEndian.AppendUint16(m, uint16(128+i))
		m = binary.BigEndian.AppendUint16(m, 0xFFFF)
		m = binary.BigEndian.AppendUint32(m, uint32(o)) // attrs (0) + 24-bit offset
		m = binary.BigEndian.AppendUint32(m, 0)
	}
	out := make([]byte, dataOff)
	binary.BigEndian.PutUint32(out[0:], dataOff)
	binary.BigEndian.PutUint32(out[4:], uint32(dataOff+len(data)))
	binary.BigEndian.PutUint32(out[8:], uint32(len(data)))
	binary.BigEndian.PutUint32(out[12:], uint32(len(m)))
	out = append(out, data...)
	return append(out, m...)
}

func writeFile(t testing.TB, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func primaryFamily(f Face) string { return baseFace(f).Family() }

// checkRenders shapes "Hag" with f and fails if nothing has an outline.
func checkRenders(t *testing.T, f Face) {
	t.Helper()
	gs := Shape(f, 16, "Hag", ShapeOptions{})
	if len(gs) != 3 || gs.Width() <= 0 {
		t.Fatalf("%s: shaped %d glyphs, width %v", primaryFamily(f), len(gs), gs.Width())
	}
	if p := baseFace(f).GlyphPath(gs[0].ID); p == nil || p.Bounds().Empty() {
		t.Fatalf("%s: no outline for H", primaryFamily(f))
	}
}

// ---- tests ----

func TestFontDirsFor(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	got := fontDirsFor("windows", env(map[string]string{`WINDIR`: `D:\Win`, `LOCALAPPDATA`: `C:\Users\u\AppData\Local`}), `C:\Users\u`)
	want := []string{filepath.Join(`D:\Win`, "Fonts"), filepath.Join(`C:\Users\u\AppData\Local`, "Microsoft", "Windows", "Fonts")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("windows: %q, want %q", got, want)
	}
	got = fontDirsFor("windows", env(map[string]string{"SystemRoot": `C:\WINDOWS`}), `C:\Users\u`)
	want = []string{filepath.Join(`C:\WINDOWS`, "Fonts"), filepath.Join(`C:\Users\u`, "AppData", "Local", "Microsoft", "Windows", "Fonts")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("windows/SystemRoot: %q, want %q", got, want)
	}
	if got = fontDirsFor("windows", nil, ""); len(got) != 1 || got[0] != filepath.Join(`C:\Windows`, "Fonts") {
		t.Errorf("windows/no env: %q", got)
	}
	got = fontDirsFor("darwin", nil, "/Users/u")
	want = []string{"/System/Library/Fonts", "/System/Library/Fonts/Supplemental", "/Library/Fonts",
		filepath.Join("/Users/u", "Library", "Fonts"), "/System/Library/AssetsV2/com_apple_MobileAsset_Font*"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("darwin: %q", got)
	}
	got = fontDirsFor("linux", nil, "/home/u")
	want = []string{"/usr/share/fonts", "/usr/local/share/fonts", "/usr/share/texmf/fonts/opentype", filepath.Join("/home/u", ".fonts"), filepath.Join("/home/u", ".local", "share", "fonts")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("linux: %q", got)
	}
	// iOS device (no simulator environment)
	iosBase := []string{
		"/System/Library/Fonts",
		"/System/Library/AssetsV2/com_apple_MobileAsset_Font*",
		"/private/var/MobileAsset/AssetsV2/com_apple_MobileAsset_Font*",
	}
	got = fontDirsFor("ios", nil, "/var/mobile")
	if !reflect.DeepEqual(got, iosBase) {
		t.Errorf("ios/device: %q, want %q", got, iosBase)
	}
	// iOS simulator via IPHONE_SIMULATOR_ROOT (takes precedence over SIMULATOR_ROOT)
	got = fontDirsFor("ios", env(map[string]string{
		"IPHONE_SIMULATOR_ROOT": "/sim/runtime/root",
		"SIMULATOR_ROOT":        "/sim/ignored",
	}), "")
	want = append([]string{
		filepath.Join("/sim/runtime/root", "System", "Library", "Fonts"),
		filepath.Join("/sim/runtime/root", "System", "Library", "AssetsV2", "com_apple_MobileAsset_Font*"),
		filepath.Join("/sim/runtime/root", "private", "var", "MobileAsset", "AssetsV2", "com_apple_MobileAsset_Font*"),
	}, iosBase...)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ios/IPHONE_SIMULATOR_ROOT: %q, want %q", got, want)
	}
	// iOS simulator via SIMULATOR_ROOT fallback
	got = fontDirsFor("ios", env(map[string]string{"SIMULATOR_ROOT": "/sim/alt/"}), "")
	want = append([]string{
		filepath.Join("/sim/alt", "System", "Library", "Fonts"),
		filepath.Join("/sim/alt", "System", "Library", "AssetsV2", "com_apple_MobileAsset_Font*"),
		filepath.Join("/sim/alt", "private", "var", "MobileAsset", "AssetsV2", "com_apple_MobileAsset_Font*"),
	}, iosBase...)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ios/SIMULATOR_ROOT: %q, want %q", got, want)
	}
	// Relative or root-only simulator env values are ignored.
	for _, bad := range []string{"relative/path", "/", "///"} {
		if got = fontDirsFor("ios", env(map[string]string{"IPHONE_SIMULATOR_ROOT": bad}), ""); !reflect.DeepEqual(got, iosBase) {
			t.Errorf("ios/bad simRoot %q: %q, want %q", bad, got, iosBase)
		}
	}
}

func TestPlatformFamilyTables(t *testing.T) {
	lin := platformFontsFor("linux")
	if !reflect.DeepEqual(lin.generic["serif"], genericFamilies["serif"]) ||
		!reflect.DeepEqual(lin.fallback, append(slices.Clone(fallbackFamilies), bundledEmojiRef)) || !reflect.DeepEqual(lin.aliases["arial"], familyAliases["arial"]) {
		t.Error("linux tables changed")
	}
	if platformFontsFor("freebsd") != lin {
		t.Error("unknown GOOS should use the base tables")
	}
	win := platformFontsFor("windows")
	for k, first := range map[string]string{"sans-serif": "Arial", "serif": "Times New Roman", "monospace": "Consolas",
		"system-ui": "Segoe UI", "emoji": "Segoe UI Emoji"} {
		if l := win.generic[k]; l[0] != first && (k != "emoji" || l[0] != bundledEmojiRef || l[1] != first) {
			t.Errorf("windows %s: %q", k, win.generic[k])
		}
	}
	if got := win.generic["sans-serif"]; got[len(got)-1] != "Go" {
		t.Errorf("windows sans-serif should keep the Go fallback: %q", got)
	}
	mac := platformFontsFor("darwin")
	for k, first := range map[string]string{"sans-serif": "Helvetica", "serif": "Times", "monospace": "Menlo",
		"emoji": "Apple Color Emoji"} {
		if l := mac.generic[k]; l[0] != first && (k != "emoji" || l[0] != bundledEmojiRef || l[1] != first) {
			t.Errorf("darwin %s: %q", k, mac.generic[k])
		}
	}
	ios := platformFontsFor("ios")
	if !reflect.DeepEqual(ios.generic["system-ui"], mac.generic["system-ui"]) ||
		ios.generic["emoji"][0] != bundledEmojiRef || ios.cjkFallback['s'][0] != "Noto Sans SC" {
		t.Error("ios should retain Mac UI fonts and prefer bundled emoji and Simplified Chinese")
	}
	idx := func(l []string, s string) int {
		for i, v := range l {
			if v == s {
				return i
			}
		}
		return -1
	}
	for _, c := range []struct {
		l    []string
		a, b string
	}{
		{win.fallback, "Microsoft YaHei", "Malgun Gothic"}, {win.fallback, "Yu Gothic", "Segoe UI Emoji"},
		{win.fallback, "Malgun Gothic", "Noto Color Emoji"},
		{mac.fallback, "PingFang SC", "Apple Color Emoji"}, {mac.fallback, "Hiragino Sans", "Apple SD Gothic Neo"},
	} {
		if ia, ib := idx(c.l, c.a), idx(c.l, c.b); ia < 0 || ib < 0 || ia > ib {
			t.Errorf("fallback order %q (%d) before %q (%d)", c.a, ia, c.b, ib)
		}
	}
	if a := win.aliases["helvetica"]; len(a) == 0 || a[0] != "Arial" {
		t.Errorf("windows helvetica alias %q", a)
	}
	if a := mac.aliases["consolas"]; len(a) == 0 || a[0] != "Menlo" {
		t.Errorf("darwin consolas alias %q", a)
	}
}

// TestWindowsFontDiscovery indexes a fake %WINDIR%\Fonts and per-user
// font directory with the Windows tables.
func TestWindowsFontDiscovery(t *testing.T) {
	root := t.TempDir()
	win, local := filepath.Join(root, "Windows"), filepath.Join(root, "Local")
	fonts := filepath.Join(win, "Fonts")
	writeFile(t, filepath.Join(fonts, "arial.ttf"), renamed(t, goregular.TTF, "Arial", "Regular"))
	writeFile(t, filepath.Join(fonts, "arialbd.ttf"), renamed(t, gobold.TTF, "Arial", "Bold"))
	writeFile(t, filepath.Join(fonts, "CONSOLA.TTF"), renamed(t, gomono.TTF, "Consolas", "Regular"))
	writeFile(t, filepath.Join(fonts, "times.ttc"), buildTTC(
		renamed(t, goregular.TTF, "Times New Roman", "Regular"),
		renamed(t, gomono.TTF, "Yu Gothic", "Regular")))
	colr, err := os.ReadFile("testdata/colrv0.ttf")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fonts, "seguiemj.ttf"), renamed(t, colr, "Segoe UI Emoji", "Regular"))
	// noise: bitmap fonts, junk with font extensions, desktop.ini
	writeFile(t, filepath.Join(fonts, "desktop.ini"), []byte("[.ShellClassInfo]"))
	writeFile(t, filepath.Join(fonts, "serife.fon"), []byte("MZ\x00\x00"))
	writeFile(t, filepath.Join(fonts, "broken.ttf"), []byte("\x00\x01\x00\x00garbage"))
	writeFile(t, filepath.Join(fonts, "broken.ttc"), []byte("ttcf\x00\x01\x00\x00\x00\x00\x00\x09"))
	writeFile(t, filepath.Join(local, "Microsoft", "Windows", "Fonts", "segoeui.ttf"), renamed(t, goregular.TTF, "Segoe UI", "Regular"))

	env := map[string]string{"WINDIR": win, "LOCALAPPDATA": local}
	db := newFontDB("windows", fontDirsFor("windows", func(k string) string { return env[k] }, ""))

	for fam, want := range map[string]string{
		"sans-serif": "Arial", "serif": "Times New Roman", "monospace": "Consolas", "system-ui": "Segoe UI",
		"Helvetica": "Arial", "Menlo": "Consolas", "-apple-system": "Segoe UI", "emoji": "Segoe UI Emoji",
		"Yu Gothic": "Yu Gothic", "Hiragino Sans": "Yu Gothic", "Apple Color Emoji": "Segoe UI Emoji",
	} {
		f := db.Match([]string{fam}, 400, StyleNormal, 100)
		if got := primaryFamily(f); got != want {
			t.Errorf("%s -> %q, want %q", fam, got, want)
			continue
		}
		if fam != "emoji" && fam != "Apple Color Emoji" {
			checkRenders(t, f)
		}
	}
	b := db.Match([]string{"sans-serif"}, 700, StyleNormal, 100)
	if bold, _ := syntheticFlags(b); bold || b.Weight() < 600 {
		t.Errorf("Arial bold: weight %d synthetic %v", b.Weight(), bold)
	}
	// collection members are loaded as standalone fonts
	for _, e := range db.byKey["times new roman"] {
		if !e.extract || e.index != 0 {
			t.Errorf("times.ttc entry %+v", e)
		}
	}
	if es := db.byKey["yu gothic"]; len(es) != 1 || es[0].index != 1 {
		t.Errorf("yu gothic entries %d", len(es))
	}
	if es := db.byKey["segoe ui emoji"]; len(es) == 1 {
		var r rune = -1
		if cov := db.coverage(es[0]); len(cov) > 0 {
			r = cov[0][0]
		}
		if ec := db.emojiFace(r, 400, StyleNormal, 100); ec == nil || primaryFamily(ec) != "Segoe UI Emoji" {
			t.Errorf("emoji face for %U: %v", r, ec)
		}
	}
}

// TestDarwinFontDiscovery covers .dfont and .ttc files in a fake macOS
// layout with the macOS tables.
func TestDarwinFontDiscovery(t *testing.T) {
	root := t.TempDir()
	sys, home := filepath.Join(root, "System", "Library", "Fonts"), filepath.Join(root, "home")
	writeFile(t, filepath.Join(sys, "Helvetica.dfont"), buildDfont(
		renamed(t, goregular.TTF, "Helvetica", "Regular"), renamed(t, gobold.TTF, "Helvetica", "Bold")))
	writeFile(t, filepath.Join(sys, "Menlo.ttc"), buildTTC(renamed(t, gomono.TTF, "Menlo", "Regular")))
	writeFile(t, filepath.Join(sys, "Supplemental", "Times New Roman.ttf"), renamed(t, goregular.TTF, "Times New Roman", "Regular"))
	writeFile(t, filepath.Join(home, "Library", "Fonts", "PingFang.ttc"), buildTTC(
		renamed(t, goregular.TTF, "PingFang SC", "Regular"), renamed(t, goregular.TTF, "PingFang TC", "Regular")))
	writeFile(t, filepath.Join(sys, "junk.dfont"), buildDfont([]byte("not a font at all")))
	dirs := []string{sys, filepath.Join(sys, "Supplemental"), filepath.Join(home, "Library", "Fonts"), filepath.Join(root, "Assets", "Font*")}
	db := newFontDB("darwin", dirs)
	for fam, want := range map[string]string{
		"sans-serif": "Helvetica", "monospace": "Menlo", "serif": "Times New Roman", "Consolas": "Menlo",
		"Microsoft YaHei": "PingFang SC", "PingFang TC": "PingFang TC", "Segoe UI": "Helvetica",
	} {
		f := db.Match([]string{fam}, 400, StyleNormal, 100)
		if got := primaryFamily(f); got != want {
			t.Errorf("%s -> %q, want %q", fam, got, want)
			continue
		}
		checkRenders(t, f)
	}
	b := db.Match([]string{"Helvetica"}, 700, StyleNormal, 100)
	if bold, _ := syntheticFlags(b); bold || b.Weight() < 600 {
		t.Errorf("Helvetica bold from dfont: weight %d synthetic %v", b.Weight(), bold)
	}
	if n := len(db.byKey["helvetica"]); n != 2 {
		t.Errorf("dfont faces %d", n)
	}
	for _, e := range db.byKey["helvetica"] {
		if e.off == 0 {
			t.Errorf("dfont entry without offset")
		}
		if !db.coverage(e).contains('H') {
			t.Errorf("dfont coverage")
		}
	}
}

func TestFontScanSymlinksAndGlob(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	writeFile(t, filepath.Join(a, "x.ttf"), renamed(t, goregular.TTF, "Fake Sans", "Regular"))
	// directory loop and a duplicate file link
	if err := os.Symlink(a, filepath.Join(a, "loop")); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	if err := os.Symlink(filepath.Join(a, "x.ttf"), filepath.Join(a, "y.ttf")); err != nil {
		t.Fatal(err)
	}
	// a symlinked root is followed
	if err := os.Symlink(a, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "g1", "z.otf"), renamed(t, goregular.TTF, "Glob Sans", "Regular"))
	var got []string
	scanFontDirs([]string{filepath.Join(root, "link"), a, filepath.Join(root, "g*"), filepath.Join(root, "missing")},
		func(p string) { got = append(got, p) })
	want := []string{filepath.Join(a, "x.ttf"), filepath.Join(root, "g1", "z.otf")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scanned %q, want %q", got, want)
	}
}

// TestTTCExtraction checks that a collection member extracted as a
// standalone sfnt renders like the member parsed from the collection.
func TestTTCExtraction(t *testing.T) {
	ttc := buildTTC(goregular.TTF, gomono.TTF)
	r := bytes.NewReader(ttc)
	b, err := extractSFNT(r, int64(len(ttc)), 1, maxFontBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extractSFNT(r, int64(len(ttc)), 1, 1000); err == nil {
		t.Error("size cap not applied")
	}
	compareFaces(t, ttc, 1, b, []rune("Hello, wörld"))

	// a real system collection (shared tables), when installed
	const noto = "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"
	data, err := os.ReadFile(noto)
	if err != nil {
		t.Skip("no system TTC")
	}
	b, err = extractSFNT(bytes.NewReader(data), int64(len(data)), 2, maxFontBytes)
	if err != nil {
		t.Fatal(err)
	}
	compareFaces(t, data, 2, b, []rune("Aa漢字かな한글"))
}

func compareFaces(t *testing.T, coll []byte, idx int, single []byte, rs []rune) {
	t.Helper()
	fc, err := newSFNTFace(coll, idx, nil)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := newSFNTFace(single, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fc.Family() != fs.Family() || fc.Metrics() != fs.Metrics() {
		t.Errorf("family/metrics differ: %q %q", fc.Family(), fs.Family())
	}
	for _, r := range rs {
		gc, ok1 := fc.GlyphIndex(r)
		gs, ok2 := fs.GlyphIndex(r)
		if ok1 != ok2 || gc != gs || fc.Advance(gc) != fs.Advance(gs) {
			t.Errorf("%q: glyph %d/%d adv %v/%v", r, gc, gs, fc.Advance(gc), fs.Advance(gs))
		}
		if pc, ps := fc.GlyphPath(gc), fs.GlyphPath(gs); (pc == nil) != (ps == nil) || (pc != nil && pc.Bounds() != ps.Bounds()) {
			t.Errorf("%q: outlines differ", r)
		}
	}
}

// TestFontContainersMalformed feeds truncated and corrupted containers to
// the discovery parsers: they must fail cleanly.
func TestFontContainersMalformed(t *testing.T) {
	df := buildDfont(goregular.TTF, gomono.TTF)
	ttc := buildTTC(goregular.TTF, gomono.TTF)
	for _, src := range [][]byte{df, ttc} {
		for n := 0; n < len(src); n += 1 + n/16 {
			b := src[:n]
			locs, _ := fontLocations(bytes.NewReader(b), int64(len(b)))
			for _, l := range locs {
				var r = bytes.NewReader(b)
				if l.off > 0 {
					if l.off+l.size > int64(len(b)) {
						t.Fatalf("location past EOF: %+v (len %d)", l, len(b))
					}
					continue
				}
				extractSFNT(r, int64(len(b)), l.index, maxFontBytes)
			}
		}
		// bit flips in the headers/maps
		for i := 0; i < 64 && i < len(src); i++ {
			b := append([]byte(nil), src...)
			b[i] ^= 0xFF
			b[len(b)-1-i] ^= 0x7F
			locs, _ := fontLocations(bytes.NewReader(b), int64(len(b)))
			for _, l := range locs {
				if l.off+l.size > int64(len(b)) && !l.extract {
					t.Fatalf("location past EOF: %+v", l)
				}
			}
		}
	}
}

// TestSystemCollectionFace loads a member of an installed TTC through the
// default (host) discovery path.
func TestSystemCollectionFace(t *testing.T) {
	db := NewFontDB()
	f := requireFamily(t, db, "Noto Sans CJK JP")
	gs := Shape(f, 16, "漢字", ShapeOptions{})
	if len(gs) != 2 || gs.Width() <= 0 {
		t.Fatalf("shaped %d glyphs", len(gs))
	}
	if p := baseFace(f).GlyphPath(gs[0].ID); p == nil || p.Bounds().Empty() {
		t.Fatal("no outline")
	}
}

// cmapFormat12 builds a cmap table containing a single Unicode full-repertoire
// format-12 subtable mapping each inclusive [lo, hi] range to glyph 1.
func cmapFormat12(ranges ...[2]rune) []byte {
	subLen := 16 + 12*len(ranges)
	out := make([]byte, 12+subLen)
	binary.BigEndian.PutUint16(out[0:], 0)
	binary.BigEndian.PutUint16(out[2:], 1)
	binary.BigEndian.PutUint16(out[4:], 3)
	binary.BigEndian.PutUint16(out[6:], 10)
	binary.BigEndian.PutUint32(out[8:], 12)
	sub := out[12:]
	binary.BigEndian.PutUint16(sub[0:], 12)
	binary.BigEndian.PutUint32(sub[4:], uint32(subLen))
	binary.BigEndian.PutUint32(sub[12:], uint32(len(ranges)))
	for i, rg := range ranges {
		g := sub[16+12*i:]
		binary.BigEndian.PutUint32(g[0:], uint32(rg[0]))
		binary.BigEndian.PutUint32(g[4:], uint32(rg[1]))
		binary.BigEndian.PutUint32(g[8:], 1)
	}
	return out
}

// fontWithRunes clones src with a custom family name and format-12 cmap.
func fontWithRunes(t testing.TB, src []byte, family, sub string, ranges ...[2]rune) []byte {
	t.Helper()
	return fontWithCmap(t, src, family, sub, cmapFormat12(ranges...))
}

func fixtureTables(t testing.TB, src []byte) map[string][]byte {
	t.Helper()
	d, err := openDir(bytes.NewReader(src), int64(len(src)), 0)
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string][]byte{}
	for tag := range d.tables {
		b, err := d.table(tag, len(src))
		if err != nil {
			t.Fatal(err)
		}
		tables[tag] = b
	}
	return tables
}

func fontWithCmap(t testing.TB, src []byte, family, sub string, cmap []byte) []byte {
	t.Helper()
	tables := fixtureTables(t, src)
	tables["name"] = nameTable(family, sub)
	tables["cmap"] = cmap
	return buildSFNT(binary.BigEndian.Uint32(src), tables)
}

// hvglOnlyFont builds a font whose outlines live only in an unsupported 'hvgl'
// table (like iOS 18+ PingFangUI.ttc): discovery must skip it cleanly.
func hvglOnlyFont(t testing.TB, src []byte, family string, ranges ...[2]rune) []byte {
	t.Helper()
	tables := fixtureTables(t, src)
	for _, tag := range []string{"glyf", "loca", "CFF ", "CFF2"} {
		delete(tables, tag)
	}
	tables["name"] = nameTable(family, "Regular")
	tables["cmap"] = cmapFormat12(ranges...)
	tables["hvgl"] = []byte{0x03, 0x00, 0x01, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	return buildSFNT(binary.BigEndian.Uint32(src), tables)
}

// corruptHeadFont passes directory/metadata indexing and cmap coverage, but
// fails full sfnt parsing (head.unitsPerEm == 0) when loaded.
func corruptHeadFont(t testing.TB, src []byte, family string, ranges ...[2]rune) []byte {
	t.Helper()
	tables := fixtureTables(t, src)
	tables["name"] = nameTable(family, "Regular")
	tables["cmap"] = cmapFormat12(ranges...)
	head := append([]byte(nil), tables["head"]...)
	binary.BigEndian.PutUint16(head[18:], 0) // invalid unitsPerEm
	tables["head"] = head
	return buildSFNT(binary.BigEndian.Uint32(src), tables)
}

// TestIOSFontDiscoveryAndFallback verifies simulator-root font discovery,
// MobileAsset font discovery, CFF2 indexing, hvgl skipping, LastResort/Keycaps
// exclusion, and iOS script fallback selection.
func TestIOSFontDiscoveryAndFallback(t *testing.T) {
	sim := t.TempDir()
	fonts := filepath.Join(sim, "System", "Library", "Fonts")
	assets := filepath.Join(sim, "private", "var", "MobileAsset", "AssetsV2", "com_apple_MobileAsset_Font7", "abc.asset", "AssetData")

	writeFile(t, filepath.Join(fonts, "Core", "Helvetica.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, "Helvetica", "Regular", [2]rune{'A', 'z'})))
	writeFile(t, filepath.Join(fonts, "Core", "SFArabic.ttf"),
		fontWithRunes(t, goregular.TTF, ".SF Arabic", "Regular", [2]rune{0x0627, 0x064A}))
	writeFile(t, filepath.Join(fonts, "Core", "GeezaPro.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, "Geeza Pro", "Regular", [2]rune{0x0627, 0x064A})))
	writeFile(t, filepath.Join(fonts, "Core", "HiraginoKakuGothic.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, "Hiragino Sans", "Regular", [2]rune{0x3041, 0x3096}, [2]rune{0x4E00, 0x4E20})))
	writeFile(t, filepath.Join(fonts, "Core", "AppleSDGothicNeo.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, "Apple SD Gothic Neo", "Regular", [2]rune{0x4E00, 0x4E20}, [2]rune{0xAC00, 0xAC20})))
	writeFile(t, filepath.Join(fonts, "Core", "ThonburiUI.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, ".ThonburiUI", "Regular", [2]rune{0x0E01, 0x0E2E})))
	writeFile(t, filepath.Join(fonts, "Core", "Thonburi.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, "Thonburi", "Regular", [2]rune{0x0E01, 0x0E2E})))
	writeFile(t, filepath.Join(fonts, "LanguageSupport", "Kohinoor.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, "Kohinoor Devanagari", "Regular", [2]rune{0x0905, 0x0939})))
	writeFile(t, filepath.Join(fonts, "Core", "Kailasa.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, "Kailasa", "Regular", [2]rune{0x0F40, 0x0F60})))
	writeFile(t, filepath.Join(fonts, "CoreUI", "Keycaps.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, ".Keycaps", "Regular", [2]rune{0x0E01, 0x0E2E}, [2]rune{0x0F40, 0x0F60})))
	writeFile(t, filepath.Join(fonts, "Core", "LastResort.otf"),
		fontWithRunes(t, goregular.TTF, ".LastResort", "Regular", [2]rune{0x0020, 0x10FFFF}))
	writeFile(t, filepath.Join(fonts, "UnicodeSupport", "NotoSansSyriac.ttf"),
		fontWithRunes(t, goregular.TTF, "Noto Sans Syriac", "Regular", [2]rune{0x0710, 0x072F}))
	// Dot-prefixed internal font covering Ethiopic vs public font covering Ethiopic
	writeFile(t, filepath.Join(fonts, "Core", "InternalEthiopic.ttf"),
		fontWithRunes(t, goregular.TTF, ".AAAInternal", "Regular", [2]rune{0x1200, 0x1220}))
	writeFile(t, filepath.Join(fonts, "Core", "PublicEthiopic.ttf"),
		fontWithRunes(t, goregular.TTF, "Abyssinica", "Regular", [2]rune{0x1200, 0x1220}))
	// hvgl-only PingFang stub (must be skipped, not indexed)
	writeFile(t, filepath.Join(fonts, "Core", "PingFangHVGL.ttf"),
		hvglOnlyFont(t, goregular.TTF, "PingFang SC", [2]rune{0x8BE5, 0x8BE5}))
	// MobileAsset Simplified Chinese font covering U+8BE5 (该)
	writeFile(t, filepath.Join(assets, "SongtiSC.ttc"),
		buildTTC(fontWithRunes(t, goregular.TTF, "Songti SC", "Regular", [2]rune{0x4E00, 0x4E20}, [2]rune{0x8BE5, 0x8BE5})))
	// CFF2 font (like iOS Core/SFIndia.ttc) must be indexed by hasRenderableGlyphs
	cff2Raw, err := os.ReadFile("sfnt/testdata/cff2var.otf")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fonts, "Core", "SFIndia.ttc"),
		buildTTC(fontWithRunes(t, cff2Raw, ".SF Malayalam", "Regular", [2]rune{0x0D05, 0x0D39})))

	// Use only the simulator-rooted dirs from fontDirsFor("ios", ...) so host
	// files on macOS/Linux do not interfere with the synthetic test tree.
	allDirs := fontDirsFor("ios", func(k string) string {
		if k == "IPHONE_SIMULATOR_ROOT" {
			return sim
		}
		return ""
	}, "")
	var simDirs []string
	for _, d := range allDirs {
		if strings.HasPrefix(d, sim) {
			simDirs = append(simDirs, d)
		}
	}
	if len(simDirs) == 0 {
		t.Fatalf("fontDirsFor(ios) returned no simulator-rooted dirs: %q", allDirs)
	}
	if len(simDirs) != len(allDirs) {
		t.Fatalf("simulator includes host fonts: %v", allDirs)
	}
	db := newFontDB("ios", simDirs)

	// hvgl-only font must not be indexed.
	if fams := db.Families(); len(fams) == 0 {
		t.Fatal("no families indexed from simulator root")
	}
	if _, ok := db.byKey["pingfang sc"]; ok {
		t.Error("hvgl-only PingFang SC should not be indexed")
	}

	mf := db.Match([]string{"sans-serif"}, 400, StyleNormal, 100).(*MatchedFace)
	if got := primaryFamily(mf); got != "Helvetica" {
		t.Fatalf("sans-serif -> %q, want Helvetica", got)
	}

	cases := []struct {
		name string
		r    rune
		lang string
		want string
	}{
		{"Arabic prefers .SF Arabic", 0x0627, "", ".SF Arabic"},
		{"Thai prefers .ThonburiUI", 0x0E01, "", ".ThonburiUI"},
		{"Hindi uses Kohinoor Devanagari", 0x0905, "", "Kohinoor Devanagari"},
		{"Tibetan uses Kailasa not .Keycaps", 0x0F40, "", "Kailasa"},
		{"Syriac catch-all avoids .LastResort", 0x0710, "", "Noto Sans Syriac"},
		{"Public catch-all beats dot-prefixed internal", 0x1200, "", "Abyssinica"},
		{"Simplified Chinese from MobileAsset skips hvgl", 0x8BE5, "zh-Hans", "Songti SC"},
		{"Japanese uses Hiragino Sans", 0x3042, "ja", "Hiragino Sans"},
		{"Korean uses Apple SD Gothic Neo", 0xAC00, "ko", "Apple SD Gothic Neo"},
		{"CFF2 .SF Malayalam indexed and chosen", 0x0D05, "", ".SF Malayalam"},
	}
	for _, tc := range cases {
		got := primaryFamily(mf.FaceForRuneLang(tc.r, tc.lang))
		if got != tc.want {
			t.Errorf("%s (U+%04X lang=%q): got %q, want %q", tc.name, tc.r, tc.lang, got, tc.want)
		}
	}

	// Uncovered rune that only .LastResort maps must not pick .LastResort.
	if f := db.fallbackFor(0x10300, 400, StyleNormal, 100); f != nil {
		t.Errorf("U+10300 fallback -> %q, want nil (must exclude .LastResort)", primaryFamily(f))
	}
}

// TestFallbackSkipsUnloadableFace checks that when a higher-priority face fails
// to parse on load, both fallback and Match skip it and use the next face.
func TestFallbackSkipsUnloadableFace(t *testing.T) {
	dir := t.TempDir()
	// .SF Hebrew is higher priority than Arial Hebrew in the darwin/ios table,
	// but has a corrupt head table so db.load fails.
	writeFile(t, filepath.Join(dir, "SFHebrew-bad.ttf"),
		corruptHeadFont(t, goregular.TTF, ".SF Hebrew", [2]rune{0x05D0, 0x05EA}))
	writeFile(t, filepath.Join(dir, "ArialHB.ttf"),
		fontWithRunes(t, goregular.TTF, "Arial Hebrew", "Regular", [2]rune{0x05D0, 0x05EA}))
	// Same for a generic sans-serif family: Helvetica corrupt -> falls back to Arial.
	writeFile(t, filepath.Join(dir, "Helvetica-bad.ttf"),
		corruptHeadFont(t, goregular.TTF, "Helvetica", [2]rune{'A', 'z'}))
	writeFile(t, filepath.Join(dir, "Arial.ttf"),
		fontWithRunes(t, goregular.TTF, "Arial", "Regular", [2]rune{'A', 'z'}))

	db := newFontDB("ios", []string{dir})
	mf := db.Match([]string{"sans-serif"}, 400, StyleNormal, 100).(*MatchedFace)
	if got := primaryFamily(mf); got != "Arial" {
		t.Errorf("Match sans-serif with corrupt Helvetica -> %q, want Arial", got)
	}
	if got := primaryFamily(mf.FaceForRune(0x05D0)); got != "Arial Hebrew" {
		t.Errorf("Hebrew fallback with corrupt .SF Hebrew -> %q, want Arial Hebrew", got)
	}
}

// sbixFontWithGraphic clones src with a custom family, format-12 cmap, and a
// single-strike sbix table storing graphicType+payload for glyph 1.
func sbixFontWithGraphic(t testing.TB, src []byte, family string, graphicType string, payload []byte, ranges ...[2]rune) []byte {
	t.Helper()
	tables := fixtureTables(t, src)
	maxp := tables["maxp"]
	numGlyphs := int(binary.BigEndian.Uint16(maxp[4:6]))
	// Build sbix: 12-byte header + 1 strike at offset 12
	rec := make([]byte, 8+len(payload))
	copy(rec[4:8], graphicType)
	copy(rec[8:], payload)
	strikeHdrLen := 4 + 4*(numGlyphs+1)
	strike := make([]byte, strikeHdrLen+len(rec))
	binary.BigEndian.PutUint16(strike[0:], 40) // ppem
	binary.BigEndian.PutUint16(strike[2:], 72) // ppi
	// gid 0 empty (offset strikeHdrLen..strikeHdrLen), gid 1 = rec, rest empty
	binary.BigEndian.PutUint32(strike[4:], uint32(strikeHdrLen))
	binary.BigEndian.PutUint32(strike[8:], uint32(strikeHdrLen))
	for g := 2; g <= numGlyphs; g++ {
		binary.BigEndian.PutUint32(strike[4+4*g:], uint32(strikeHdrLen+len(rec)))
	}
	copy(strike[strikeHdrLen:], rec)
	sbix := make([]byte, 12+len(strike))
	binary.BigEndian.PutUint16(sbix[0:], 1)  // version
	binary.BigEndian.PutUint16(sbix[2:], 1)  // flags
	binary.BigEndian.PutUint32(sbix[4:], 1)  // numStrikes
	binary.BigEndian.PutUint32(sbix[8:], 12) // strike[0] offset
	copy(sbix[12:], strike)

	tables["name"] = nameTable(family, "Regular")
	tables["cmap"] = cmapFormat12(ranges...)
	tables["sbix"] = sbix
	if graphicType == "emjc" {
		if family == "Apple Color Emoji" || family == ".Apple Color Emoji UI" {
			// The device font includes real digit outlines before the emoji.
			tables["cmap"] = cmapFormat12(append([][2]rune{{'1', '1'}}, ranges...)...)
			binary.BigEndian.PutUint32(tables["cmap"][36:], 2)
		}

		// Apple's two single-point contours mark the bitmap bounds without drawing.
		tables["glyf"] = []byte{0, 2, 0, 1, 0, 0, 3, 33, 3, 32, 0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 3, 32, 0, 0, 3, 32}
		binary.BigEndian.PutUint16(tables["head"][50:], 1)
		loca := make([]byte, 4*(numGlyphs+1))
		for i := 2; i <= numGlyphs; i++ {
			binary.BigEndian.PutUint32(loca[4*i:], 26)
		}
		tables["loca"] = loca
		// Add a triangle as glyph 2, leaving the two-point dummy at glyph 1.
		tables["glyf"] = append(tables["glyf"], 0, 1, 0, 0, 0, 0, 3, 32, 3, 32, 0, 2, 0, 0, 1, 1, 1, 0, 0, 3, 32, 0, 0, 0, 0, 0, 0, 3, 32, 0)
		for off := 12; off < len(tables["loca"]); off += 4 {
			binary.BigEndian.PutUint32(tables["loca"][off:], uint32(len(tables["glyf"])))
		}

	}
	return buildSFNT(binary.BigEndian.Uint32(src), tables)
}

// TestEmojiFaceSkipsUnsupportedSbix checks that an sbix font whose strikes use
// only unsupported graphic types (such as iOS's 'emjc' compressed emoji) is
// skipped in favor of a renderable PNG sbix font (or nil if none exists).
func TestEmojiFaceSkipsUnsupportedSbix(t *testing.T) {
	// Minimal valid PNG header (signature + 16x16 IHDR) accepted by otcolor.PNGSize.
	pngHdr := []byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0, 0, 0, 13, 'I', 'H', 'D', 'R',
		0, 0, 0, 16, 0, 0, 0, 16, 8, 6, 0, 0, 0,
		0, 0, 0, 0,
	}
	simDir := t.TempDir()
	hostDir := t.TempDir()
	emjcPath := filepath.Join(simDir, "AppleColorEmoji-160px.ttc")
	pngPath := filepath.Join(hostDir, "AppleColorEmoji-png.ttc")
	writeFile(t, emjcPath, buildTTC(sbixFontWithGraphic(t, goregular.TTF, "Apple Color Emoji", "emjc", []byte{1, 2, 3, 4}, [2]rune{0x1F600, 0x1F605})))
	writeFile(t, pngPath, buildTTC(sbixFontWithGraphic(t, goregular.TTF, "Apple Color Emoji", "png ", pngHdr, [2]rune{0x1F600, 0x1F605})))

	// Only emjc-only sbix present -> emojiFace returns nil (does not pick blank face).
	dbOnly := newFontDB("ios", []string{simDir})
	if f := dbOnly.emojiFace(0x1F600, 400, StyleNormal, 100); f != nil {
		t.Errorf("emjc-only sbix: emojiFace returned %q, want nil", primaryFamily(f))
	}

	// emjc-only sbix first (simulator root) + png sbix second (host) -> picks png face.
	dbBoth := newFontDB("ios", []string{simDir, hostDir})
	matched := dbBoth.Match([]string{"emoji"}, 400, StyleNormal, 100)
	if g, ok := matched.GlyphIndex(0x1F600); !ok || !IsColorGlyph(matched, g) {
		t.Error("Match did not reach same-family PNG face")
	}
	f := dbBoth.emojiFace(0x1F600, 400, StyleNormal, 100)
	if f == nil {
		t.Fatal("emjc + png sbix: emojiFace returned nil, want PNG Apple Color Emoji")
	}
	g, ok := f.GlyphIndex(0x1F600)
	if !ok || !IsColorGlyph(f, g) {
		t.Errorf("chosen emoji face %q has no renderable color glyph for U+1F600", primaryFamily(f))
	}
}

func TestIOSSymbolFallback(t *testing.T) {
	dir := t.TempDir()
	var ranges [][2]rune
	for _, r := range "☀⚡✂✈✉❄❤😀" {
		ranges = append(ranges, [2]rune{r, r})
	}
	writeFile(t, filepath.Join(dir, "AppleColorEmoji-160px.ttc"), buildTTC(
		sbixFontWithGraphic(t, goregular.TTF, "Apple Color Emoji", "emjc", []byte{1}, ranges...),
		sbixFontWithGraphic(t, goregular.TTF, ".Apple Color Emoji UI", "emjc", []byte{1}, ranges...)))
	// Use a known visible glyph (Go Regular A) for the outline fallbacks.
	cmap := cmapFormat12(ranges...)
	for i := range ranges {
		binary.BigEndian.PutUint32(cmap[36+12*i:], 36)
	}
	writeFile(t, filepath.Join(dir, "Zapf.ttf"), fontWithCmap(t, goregular.TTF, "Zapf Dingbats", "Regular", cmap))
	db := newFontDB("ios", []string{dir})
	if f := db.fallbackForCJK('❤', 400, StyleNormal, 100, 0, false); f == nil || f.Family() != "Zapf Dingbats" {
		t.Error("catch-all did not reach Zapf Dingbats")
	}
	// Use the original database before adding the preferred symbol face.
	gs := Shape(db.Match([]string{"system-ui"}, 400, StyleNormal, 100), 40, "❤️", ShapeOptions{})
	if len(gs) == 0 || gs[0].Face.Family() != "Zapf Dingbats" {
		t.Errorf("system fallback shaped %v", gs)
	}
	writeFile(t, filepath.Join(dir, "Symbols.ttf"), fontWithCmap(t, goregular.TTF, "Apple Symbols", "Regular", cmap))
	for _, stack := range [][]string{
		{"system-ui", "sans-serif"},
		{"ui-sans-serif", "system-ui", "sans-serif", "Apple Color Emoji", "Segoe UI Emoji", "Segoe UI Symbol", "Noto Color Emoji"},
		{"Apple Color Emoji", "sans-serif"},
		{"emoji"},
	} {
		t.Run(stack[0], func(t *testing.T) {
			db := newFontDB("ios", []string{dir})
			if stack[0] == "ui-sans-serif" {
				db = db.NewDocumentDB()
			}
			mf := db.Match(stack, 400, StyleNormal, 100).(*MatchedFace)
			for _, f := range mf.Faces() {
				if f.Family() == "Apple Color Emoji" {
					t.Error("Match included unsupported face")
				}
			}
			if stack[0] == "emoji" && mf.Family() != "Apple Symbols" {
				t.Errorf("emoji matched %q", mf.Family())
			}
			for _, s := range []string{"❤️", "❄", "☀", "⚡", "✂", "✉", "✈", "😀"} {
				gs := Shape(mf, 40, s, ShapeOptions{})
				if len(gs) == 0 || gs[0].ID == 0 || gs[0].Face.Family() != "Apple Symbols" {
					t.Errorf("%s: wrong shaped glyph %v", s, gs)
				}
				c, img := whiteCanvas(80, 80)
				DrawText(c, gs, geom.Pt(10, 55), magenta)
				if bytes.Count(img.Pix, []byte{255}) == len(img.Pix) {
					t.Errorf("%s: no ink", s)
				}
			}
		})
	}
}

// A usable outline keeps a mixed face available, but its bitmap stubs
// must still fall through both the explicit list and the system scan.
func TestIOSMixedSbix(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "mixed.ttf"), sbixFontWithGraphic(t, goregular.TTF, "Mixed", "emjc", []byte{1}, [2]rune{'☀', '☁'}))
	db := newFontDB("ios", []string{dir})
	mf := db.Match([]string{"Mixed"}, 400, StyleNormal, 100)
	if g, ok := mf.GlyphIndex('☁'); !ok || g != 2 || mf.Family() != "Mixed" {
		t.Fatal("lost real outline")
	}
	if _, ok := mf.GlyphIndex('☀'); ok {
		t.Error("dummy claimed by primary")
	}
	if f := db.fallbackForCJK('☀', 400, StyleNormal, 100, 0, false); f != nil {
		t.Errorf("dummy fallback: %s", f.Family())
	}
}

func TestIOSBundleFallback(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Hiragino Sans", "Noto Sans SC", "Apple Symbols", "Menlo"} {
		ranges := [][2]rune{{'中', '中'}}
		switch name {
		case "Noto Sans SC":
			ranges = append(ranges, [2]rune{'该', '该'})
		case "Menlo":
			ranges = [][2]rune{{'❄', '❄'}}
		case "Apple Symbols":
			ranges = [][2]rune{{'❤', '❤'}}
		}
		writeFile(t, filepath.Join(dir, name+".ttf"), fontWithCmap(t, goregular.TTF, name, "Regular", cmapFormat12(ranges...)))
	}
	png := []byte{137, 'P', 'N', 'G', 13, 10, 26, 10, 0, 0, 0, 13, 'I', 'H', 'D', 'R',
		0, 0, 0, 16, 0, 0, 0, 16, 8, 6, 0, 0, 0, 0, 0, 0, 0}
	for _, name := range []string{"Apple Color Emoji", "Noto Color Emoji"} {
		file := name + ".ttc"
		if name == "Noto Color Emoji" {
			file = BundledEmojiFile // a collection here: found by content
		}
		writeFile(t, filepath.Join(dir, file), buildTTC(sbixFontWithGraphic(t, goregular.TTF, name, "png ", png,
			[2]rune{'❄', '❄'}, [2]rune{'❤', '❤'}, [2]rune{'😀', '😀'})))
	}
	db := newFontDB("ios", []string{dir})
	db.ensureScanned()
	for _, e := range db.entries {
		if e.origin == 1 && (e.face != nil || len(e.data) != 0) {
			t.Fatalf("eager load of %s", e.family)
		}
	}
	for _, tc := range []struct{ text, lang, want string }{
		{"中", "zh-Hans", "Noto Sans SC"}, {"中", "ja", "Hiragino Sans"},
		{"该", "", "Noto Sans SC"}, {"❤︎", "", "Apple Symbols"},
		{"❄︎", "", "Menlo"}, {"❄️", "", "Noto Color Emoji"},
		{"❤️", "", "Noto Color Emoji"}, {"😀", "", "Noto Color Emoji"},
	} {
		face := db.Match([]string{"system-ui"}, 400, StyleNormal, 100)
		gs := Shape(face, 32, tc.text, ShapeOptions{Language: tc.lang})
		if len(gs) == 0 || gs[0].Face.Family() != tc.want {
			t.Errorf("%s (%s) shaped %v, want %s", tc.text, tc.lang, gs, tc.want)
		}
	}
}

// Set IOS_BUNDLE_FONTS to a built app's Fonts directory to exercise
// the actual COLRv1 and CFF2 data without checking in font binaries.
func TestIOSBundleRendering(t *testing.T) {
	dir := os.Getenv("IOS_BUNDLE_FONTS")
	if dir == "" {
		t.Skip("requires staged iOS fonts")
	}
	db := newFontDB("ios", []string{dir})
	draw := func(r rune, weight int, family string) []byte {
		t.Helper()
		f := db.Match([]string{"system-ui"}, weight, StyleNormal, 100)
		gs := Shape(f, 48, string(r), ShapeOptions{Language: "zh-Hans"})
		if len(gs) == 0 || gs[0].ID == 0 || gs[0].Face.Family() != family {
			t.Fatalf("%c at %d: want %s, got %v", r, weight, family, gs)
		}
		c, img := whiteCanvas(80, 80)
		DrawText(c, gs, geom.Pt(10, 55), magenta)
		if bytes.Count(img.Pix, []byte{255}) == len(img.Pix) {
			t.Fatalf("%c at %d: no ink", r, weight)
		}
		return img.Pix
	}
	for _, r := range "😀🎉🚀🌍🍎📚🔬" {
		pix := draw(r, 400, "Noto Color Emoji")
		// Magenta on white keeps red and blue equal.
		color := false
		for i := 0; i+3 < len(pix); i += 4 {
			if pix[i] != pix[i+2] {
				color = true
				break
			}
		}
		if !color {
			t.Errorf("%c: no color layers", r)
		}
	}
	for _, r := range "该仅获许这项务" {
		if bytes.Equal(draw(r, 400, "Noto Sans SC"), draw(r, 700, "Noto Sans SC")) {
			t.Errorf("%c: identical regular and bold glyphs", r)
		}
	}
}
