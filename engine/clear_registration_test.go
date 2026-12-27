package engine

import (
	"context"
	"net/url"
	"testing"
	"time"

	"browser/netload"
	"browser/profile"
)

func TestClearDocumentConstructionFence(t *testing.T) {
	t.Parallel()
	prof := profile.OpenInMemory()
	defer prof.Close()
	tp := newWebPage(t, withProfile(prof))
	u, _ := url.Parse("https://example.test/")
	release, err := prof.NewLoader().PrepareClearSiteData(u, netload.ClearSiteData{ExecutionContexts: true})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stopped := false
	if !tp.Do(ctx, func(*Doc) {
		ds := tp.newDoc(u)
		stopped = ds.unloaded
		ds.destroy()
	}) {
		t.Fatal("document construction timed out")
	}
	if !stopped {
		t.Fatal("new document returned a live realm during clearing")
	}
}
