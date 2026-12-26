package netload

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestPreviewSibling(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "docs")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	file := func(p string) *url.URL {
		if err := os.WriteFile(p, []byte("<script>"), 0600); err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(FilePathToURL(p))
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	src := file(filepath.Join(sub, "README.MARKDOWN"))
	good := file(filepath.Join(sub, "image.png"))
	other := file(filepath.Join(dir, "image.png"))
	l := new(Loader)
	resp, err := l.Fetch(context.Background(), Request{URL: src, Dest: DestDocument})
	if err != nil || resp.ContentType != "text/plain" {
		t.Fatalf("source MIME %v %v", resp, err)
	}
	fetch := func(u *url.URL) error {
		_, err := l.Fetch(WithSiblingImages(context.Background(), src), Request{URL: u, Initiator: src, Dest: DestImage})
		return err
	}
	if err := fetch(good); err != nil {
		t.Fatal(err)
	}
	if fetch(other) == nil {
		t.Fatal("parent allowed")
	}
	link := filepath.Join(sub, "link.png")
	if os.Symlink(filepath.Join(dir, "image.png"), link) == nil {
		u, _ := url.Parse(FilePathToURL(link))
		if fetch(u) == nil {
			t.Fatal("symlink escape")
		}
	}
}
