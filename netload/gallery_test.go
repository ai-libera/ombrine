package netload

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func galleryDir(t testing.TB, n int) *LocalGallery {
	t.Helper()
	dir := t.TempDir()
	for i := range n {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%05d.png", i)), []byte("image"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return &LocalGallery{loader: &Loader{}, dir: dir}
}

func TestLocalGallery(t *testing.T) {
	g := galleryDir(t, 10000)
	if n := len(g.Names()); n != 10000 {
		t.Errorf("%d files", n)
	}
	if string(g.Read("00000.png")) != "image" {
		t.Fatal("missing image")
	}
	if g.Read("../00000.png") != nil {
		t.Error("traversal")
	}
	outside := filepath.Join(t.TempDir(), "target.png")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(g.dir, "link.png")); err == nil && g.Read("link.png") != nil {
		t.Error("symlink")
	}
	g.loader.ProtectedPaths = []string{g.dir}
	if g.Names() != nil || g.Read("00000.png") != nil {
		t.Error("protected directory")
	}
}

func BenchmarkGallery500(b *testing.B) {
	g := galleryDir(b, 500)
	b.Run("listing", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			f, err := os.Open(g.dir)
			if err != nil {
				b.Fatal(err)
			}
			_, err = dirListing(f, g.dir, 1<<20)
			f.Close()
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("names", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if len(g.Names()) != 500 {
				b.Fatal("count")
			}
		}
	})
}

func TestLocalGalleryLinkedDirectory(t *testing.T) {
	g := galleryDir(t, 1)
	target := g.dir
	g.dir = filepath.Join(t.TempDir(), "Pictures")
	if err := os.Symlink(target, g.dir); err != nil {
		t.Skip(err)
	}
	if len(g.Names()) != 1 || string(g.Read("00000.png")) != "image" {
		t.Error("cannot browse through a linked parent")
	}
	if err := os.Symlink("00000.png", filepath.Join(target, "link.png")); err != nil {
		t.Fatal(err)
	}
	if g.Read("link.png") != nil {
		t.Error("followed sibling link")
	}
	for _, root := range []string{target, g.dir} {
		g.loader.ProtectedPaths = []string{root}
		if g.Names() != nil || g.Read("00000.png") != nil {
			t.Errorf("opened protected %q", root)
		}
	}
}

func TestLocalGalleryCase(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "Photos"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Photos", "A.PNG"), []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	g := &LocalGallery{loader: &Loader{}, dir: filepath.Join(dir, "photos"), current: "a.png"}
	if _, err := os.Stat(filepath.Join(g.dir, g.current)); err != nil {
		t.Skip("case-sensitive filesystem")
	}
	if names := g.Names(); len(names) != 1 || names[0] != g.Current() || string(g.Read(g.Current())) != "a" {
		t.Errorf("current file missing from %v", names)
	}
}
