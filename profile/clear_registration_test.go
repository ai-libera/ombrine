package profile

import (
	"browser/netload"
	"net/url"
	"testing"
)

// A stop callback models a context still tearing down while another
// document of the same origin completes creation on its own page loop.
func TestContextCreatedDuringClear(t *testing.T) {
	p := OpenInMemory()
	defer p.Close()
	stopped := false
	var cancelNew func()
	defer p.WatchClearContext(func(origin string, execution bool) ([]<-chan struct{}, func()) {
		cancelNew = p.WatchClearContext(func(string, bool) ([]<-chan struct{}, func()) {
			stopped = true
			return nil, nil
		})
		done := make(chan struct{})
		close(done)
		return []<-chan struct{}{done}, nil
	})()
	u, _ := url.Parse("https://example.test/")
	resume, err := p.prepareClearSiteData(u, netload.ClearSiteData{Storage: true, ExecutionContexts: true})
	if err != nil {
		t.Fatal(err)
	}
	defer cancelNew()
	p.handleClearSiteData(u, netload.ClearSiteData{Storage: true, ExecutionContexts: true})
	if resume != nil {
		resume()
	}
	if !stopped {
		t.Fatal("clear completed without stopping the context registered during its barrier")
	}
}

func TestClearRegistrationDuringDeletion(t *testing.T) {
	p := OpenInMemory()
	defer p.Close()
	u, _ := url.Parse("https://example.test/")
	release, err := p.prepareClearSiteData(u, netload.ClearSiteData{ExecutionContexts: true})
	if err != nil {
		t.Fatal(err)
	}
	stopped, resumed := false, false
	cancel := p.WatchClearContext(func(origin string, execution bool) ([]<-chan struct{}, func()) {
		stopped = execution && origin == "https://example.test"
		return nil, func() { resumed = true }
	})
	defer cancel()
	if !stopped || resumed {
		t.Fatalf("during deletion: stopped=%v resumed=%v", stopped, resumed)
	}
	release()
	if !resumed {
		t.Fatal("late context was not released")
	}
	called := false
	defer p.WatchClearContext(func(string, bool) ([]<-chan struct{}, func()) { called = true; return nil, nil })()
	if called {
		t.Fatal("fresh context remained fenced after deletion")
	}
}
