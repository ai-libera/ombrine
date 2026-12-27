package engine

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"browser/download"
	"browser/netload"
)

func TestBookDownloadTab(t *testing.T) {
	t.Parallel()
	m := download.NewManager(download.Config{})
	defer m.Close()
	path := filepath.Join(t.TempDir(), "one.epub")
	if e := os.WriteFile(path, []byte("book"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.AddFile(path, 4, "application/epub+zip"); e != nil {
		t.Fatal(e)
	}
	var opened string
	p := &Page{cfg: Config{OnNewTab: func(req NewTabRequest) { opened = req.URL }}}
	id := m.List()[0].ID
	_, warn, _ := p.downloadAction(m, "open", url.Values{"id": {fmt.Sprint(id)}})
	if opened != netload.FilePathToURL(path) {
		t.Errorf("url %q warning %q", opened, warn)
	}
	if e := os.WriteFile(path, []byte("MZ"+strings.Repeat("x", 100)), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.OpenWith(id, true, func(string) error { t.Error("opened executable"); return nil }); e == nil {
		t.Error("accepted executable")
	}
}
