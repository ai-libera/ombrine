package netload

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// LocalGallery identifies an actual file response. A URL or a header
// supplied by a document must never grant directory access.
type LocalGallery struct {
	loader  *Loader
	dir     string
	current string
}

func (r *Response) LocalGallery() *LocalGallery { return r.gallery }
func (g *LocalGallery) Current() string         { return g.current }

func (g *LocalGallery) open(name string) *os.File {
	roots := g.loader.protectedRoots()
	dir, err := g.loader.checkProtectedPath(g.dir, roots)
	if err != nil || dir == "" || strings.HasPrefix(dir, `\\`) {
		return nil
	}
	// Resolve aliases only in the directory. Keep the final component
	// intact so openResolved rejects even links to another sibling.
	target := dir
	if name != "" {
		target = filepath.Join(dir, name)
		real, err := g.loader.checkProtectedPath(filepath.Join(g.dir, name), roots)
		if err != nil || real == "" || filepath.Dir(real) != dir ||
			(real != target && !(foldPaths() && strings.EqualFold(real, target))) {
			return nil
		}
	}
	f, _ := openResolved(target, os.O_RDONLY|oNonblock)
	return f
}

// Names lists only regular siblings. The empty current name denotes
// a directory listing. Keep the same entry ceiling as dirListing.
func (g *LocalGallery) Names() []string {
	f := g.open("")
	if f == nil {
		return nil
	}
	defer f.Close()
	entries, _ := f.ReadDir(maxDirEntries)
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && !strings.ContainsAny(e.Name(), "\\:") {
			names = append(names, e.Name())
		}
	}
	// Keep the URL spelling for the viewer's original-image lookup.
	// A case-sensitive volume can contain both spellings.
	if g.current != "" && !slices.Contains(names, g.current) {
		for i, name := range names {
			if strings.EqualFold(name, g.current) {
				a, errA := os.Lstat(filepath.Join(g.dir, g.current))
				b, errB := os.Lstat(filepath.Join(g.dir, name))
				if errA == nil && errB == nil && a.Mode().IsRegular() && os.SameFile(a, b) {
					names[i] = g.current
					break
				}
			}
		}
	}
	return names
}

func (g *LocalGallery) Read(name string) []byte {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\:") || isReservedDOSName(name) {
		return nil
	}
	f := g.open(name)
	if f == nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	limit := min(int64(32<<20), g.loader.bodyLimit(&Request{Dest: DestImage}))
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil
	}
	b, _ := readLimited(f, limit, st.Size())
	return b
}
