//go:build (linux && !android && !nogpu) || (darwin && !ios && !nogpu)

package sandbox

import (
	"os"
	"path/filepath"
	"strings"

	"browser/gfx/text"
)

// maxFontDirs bounds the directories a glob may add.
const maxFontDirs = 64

// fontDirs returns the existing font directories, with the glob entries
// of text.DefaultFontDirs (macOS MobileAsset fonts) expanded: sandbox
// rules take literal paths.
func fontDirs(extra ...string) []string {
	var out []string
	add := func(dir string) {
		if len(out) >= maxFontDirs {
			return
		}
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			out = append(out, dir)
		}
	}
	for _, dir := range append(text.DefaultFontDirs(), extra...) {
		if !strings.ContainsAny(dir, "*?[") {
			add(dir)
			continue
		}
		matches, _ := filepath.Glob(dir)
		for _, m := range matches {
			add(m)
		}
	}
	return out
}
