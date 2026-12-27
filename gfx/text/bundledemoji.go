package text

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"browser/internal/iosenv"
)

// BundledEmojiFile is the color emoji font shipped with Ombrine (Noto
// Color Emoji, COLRv1) on every platform: next to the executable in the
// Linux and Windows archives (fonts/), in the macOS bundle's Resources,
// in /usr/share/ombrine/fonts for the Debian package, in the iOS app's
// Fonts and in the Android APK's assets (OMBRINE_ANDROID_FONTS).
const BundledEmojiFile = "Noto-COLRv1.ttf"

// bundledEmojiRef is the family table entry of the bundled emoji font. It
// names the file rather than the family, so it never picks a system copy
// of Noto Color Emoji (an older bitmap version on many Linux systems).
var bundledEmojiRef = fileRefPrefix + strings.ToLower(BundledEmojiFile) + "#0"

var systemEmoji atomic.Bool

// SetSystemEmoji selects the system's color emoji font (on) or the one
// bundled with Ombrine (off, the default) for emoji. Either way the
// other stays a fallback for emoji the first lacks. It applies to font
// databases created afterwards: call it at startup.
func SetSystemEmoji(on bool) { systemEmoji.Store(on) }

// bundledFontDir returns the directory of the fonts shipped with
// Ombrine, or "" when this build has none (a plain go build).
func bundledFontDir(goos string) string {
	switch goos {
	case "android":
		return os.Getenv("OMBRINE_ANDROID_FONTS") // the shell extracts the APK assets
	case "ios":
		if b := iosenv.BundleDir(); b != "" {
			return filepath.Join(b, "Fonts")
		}
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return bundledFontDirNear(filepath.Dir(exe))
}

// bundledFontDirNear finds the bundled fonts relative to the directory of
// the executable: fonts/ (Linux and Windows archives), ../Resources
// (macOS .app) or ../share/ombrine/fonts (/usr/bin in the .deb).
func bundledFontDirNear(exeDir string) string {
	for _, rel := range []string{"fonts", filepath.Join("..", "Resources"), filepath.Join("..", "share", "ombrine", "fonts")} {
		d := filepath.Join(exeDir, rel)
		if st, err := os.Stat(filepath.Join(d, BundledEmojiFile)); err == nil && st.Mode().IsRegular() {
			return d
		}
	}
	return ""
}

// orderBundledFontDir puts the bundled font directory first in dirs, or
// last with system emoji, so a same-named system face comes second (or
// first) in its family as well.
func orderBundledFontDir(dirs []string, bundled string, system bool) []string {
	if bundled == "" {
		return dirs
	}
	out := make([]string, 0, len(dirs)+1)
	if !system {
		out = append(out, bundled)
	}
	for _, d := range dirs {
		if d != bundled {
			out = append(out, d)
		}
	}
	if system {
		out = append(out, bundled)
	}
	return out
}

// withSystemEmoji returns a copy of p with the bundled emoji font after
// the system's emoji fonts instead of before them.
func (p *platformFonts) withSystemEmoji() *platformFonts {
	q := *p
	q.generic = make(map[string][]string, len(p.generic))
	for k, v := range p.generic {
		q.generic[k] = v
	}
	last := func(l []string) []string {
		if i := slices.Index(l, bundledEmojiRef); i >= 0 {
			l = append(slices.Delete(slices.Clone(l), i, i+1), bundledEmojiRef)
		}
		return l
	}
	q.generic["emoji"] = last(p.generic["emoji"])
	q.fallback = last(p.fallback)
	return &q
}
