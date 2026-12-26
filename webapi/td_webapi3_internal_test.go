package webapi

import (
	"net/url"
	"testing"
)

// TestNetRequestLoadReqTopLevel verifies that netRequest.loadReq preserves
// r.topURL (falling back to r.docURL only when r.topURL is nil), so cross-site
// iframe requests are not treated as first-party.
func TestNetRequestLoadReqTopLevel(t *testing.T) {
	docU, _ := url.Parse("https://frame.example/sub")
	topU, _ := url.Parse("https://top.example/")
	reqU, _ := url.Parse("https://frame.example/api")

	r := &netRequest{url: reqU, docURL: docU, topURL: topU}
	lr := r.loadReq()
	if lr.TopLevel == nil || lr.TopLevel.String() != topU.String() {
		t.Fatalf("loadReq().TopLevel = %v, want %v", lr.TopLevel, topU)
	}

	rNoTop := &netRequest{url: reqU, docURL: docU}
	lr2 := rNoTop.loadReq()
	if lr2.TopLevel == nil || lr2.TopLevel.String() != docU.String() {
		t.Fatalf("loadReq() without topURL: TopLevel = %v, want %v", lr2.TopLevel, docU)
	}
}
