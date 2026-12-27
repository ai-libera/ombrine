package text

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBundledFontDirNear(t *testing.T) {
	root := t.TempDir()
	write := func(dir string) string {
		writeFile(t, filepath.Join(root, dir, BundledEmojiFile), []byte("x"))
		return filepath.Join(root, dir)
	}
	bin := filepath.Join(root, "usr", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if d := bundledFontDirNear(bin); d != "" {
		t.Errorf("no bundled fonts: %q", d)
	}
	for _, layout := range []string{"usr/share/ombrine/fonts", "usr/Resources", "usr/bin/fonts"} {
		want := write(layout)
		if d := bundledFontDirNear(bin); d != want {
			t.Errorf("%s: %q, want %q", layout, d, want)
		}
	}
}

func TestOrderBundledFontDir(t *testing.T) {
	sys := []string{"/a", "/b"}
	if got := orderBundledFontDir(sys, "", false); !reflect.DeepEqual(got, sys) {
		t.Errorf("none: %q", got)
	}
	if got := orderBundledFontDir([]string{"/a", "/x", "/b"}, "/x", false); !reflect.DeepEqual(got, []string{"/x", "/a", "/b"}) {
		t.Errorf("bundled first: %q", got)
	}
	if got := orderBundledFontDir([]string{"/x", "/a", "/b"}, "/x", true); !reflect.DeepEqual(got, []string{"/a", "/b", "/x"}) {
		t.Errorf("system first: %q", got)
	}
}

// On a desktop system with its own (older) Noto Color Emoji, the bundled
// face draws emoji by default and the system one with SetSystemEmoji;
// either fills in emoji the other lacks.
func TestBundledEmojiDesktop(t *testing.T) {
	data, err := os.ReadFile("testdata/colrv1.ttf")
	if err != nil {
		t.Fatal(err)
	}
	colorEmoji := func(gid GlyphID, runes ...rune) []byte {
		ranges := make([][2]rune, len(runes))
		for i, r := range runes {
			ranges[i] = [2]rune{r, r}
		}
		cmap := cmapFormat12(ranges...)
		for i := range ranges {
			binary.BigEndian.PutUint32(cmap[12+16+12*i+8:], uint32(gid))
		}
		return fontWithCmap(t, data, "Noto Color Emoji", "Regular", cmap)
	}
	const bundleGID, sysGID GlyphID = 4, 5
	bundle, sys := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(bundle, BundledEmojiFile), colorEmoji(bundleGID, 0x1F600, 0x1FAE0))
	writeFile(t, filepath.Join(sys, "NotoColorEmoji.ttf"), colorEmoji(sysGID, 0x1F47E, 0x1F600))
	for _, goos := range []string{"linux", "windows", "darwin"} {
		for _, system := range []bool{false, true} {
			db := newFontDB(goos, orderBundledFontDir([]string{sys}, bundle, system))
			want := bundleGID
			if system {
				db.plat = db.plat.withSystemEmoji()
				want = sysGID
			}
			f := db.Match([]string{"sans-serif"}, 400, StyleNormal, 100)
			for _, tc := range []struct {
				s   string
				gid GlyphID
			}{{"😀", want}, {"🫠", bundleGID}, {"👾", sysGID}} {
				gs := Shape(f, 32, tc.s, ShapeOptions{})
				if len(gs) != 1 || gs[0].ID != tc.gid || !IsColorGlyph(gs[0].Face, gs[0].ID) {
					t.Errorf("%s system=%v %s: want gid %d, got %+v", goos, system, tc.s, tc.gid, gs)
				}
			}
		}
	}
}
