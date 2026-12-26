//go:build linux && !android && !nogpu

package client

import (
	"bytes"
	"testing"
	"time"
)

func newMockHelperForDownloadTest(t *testing.T, downSize uint32) (*helperProc, func()) {
	t.Helper()
	h, peer := newTestHelperWithSize(t, 4096, downSize)
	startEchoReplyPeer(t, peer)
	return h, func() {}
}

// TestDownloadSoleOwnerAndIsolation verifies that:
//  1. A single sole context reusing the download area skips redundant clears.
//  2. Switching to a second context (after close or concurrently) always scrubs
//     stale bytes, including when the previous context wrote a larger region.
func TestDownloadSoleOwnerAndIsolation(t *testing.T) {
	h, cleanup := newMockHelperForDownloadTest(t, 64<<10)
	defer cleanup()

	siteA, err := h.newConn(OpenOptions{Version: 2, Site: "a.example"})
	if err != nil {
		t.Fatal(err)
	}
	ref1, err := siteA.Download(4096)
	if err != nil {
		t.Fatal(err)
	}
	for i := uint32(0); i < ref1.Len; i++ {
		h.shm[ref1.Off+i] = 0xAA
	}
	if _, err := siteA.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	// Release ref1 via a second Sync so the same slot [0, 4096) is reallocated.
	if _, err := siteA.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	ref2, err := siteA.Download(4096)
	if err != nil {
		t.Fatal(err)
	}
	if ref2.Off != ref1.Off {
		t.Fatalf("expected same slot %d, got %d", ref1.Off, ref2.Off)
	}
	if h.shm[ref2.Off] != 0xAA {
		t.Fatalf("sole owner unexpectedly cleared its own download slot (got %#x)", h.shm[ref2.Off])
	}
	// Write a larger region under siteA, then close siteA.
	if _, err := siteA.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := siteA.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	refBig, err := siteA.Download(16384)
	if err != nil {
		t.Fatal(err)
	}
	for i := uint32(0); i < refBig.Len; i++ {
		h.shm[refBig.Off+i] = 0xDE
	}
	siteA.Close()

	// siteB takes over with a small download first, then a large one:
	// neither may see any stale bytes from siteA.
	siteB, err := h.newConn(OpenOptions{Version: 2, Site: "b.example"})
	if err != nil {
		t.Fatal(err)
	}
	refB1, err := siteB.Download(256)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := siteB.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(siteB.Downloaded(refB1), make([]byte, 256)) {
		t.Fatalf("siteB small download saw stale bytes from siteA")
	}
	if _, err := siteB.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	refB2, err := siteB.Download(16384)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := siteB.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(siteB.Downloaded(refB2), make([]byte, 16384)) {
		t.Fatalf("siteB large download saw stale bytes from siteA")
	}

	// Concurrent siteC forces multi-context mode: both must scrub every slot.
	siteC, err := h.newConn(OpenOptions{Version: 2, Site: "c.example"})
	if err != nil {
		t.Fatal(err)
	}
	refC, err := siteC.Download(1024)
	if err != nil {
		t.Fatal(err)
	}
	for i := uint32(0); i < refC.Len; i++ {
		h.shm[refC.Off+i] = 0xEF
	}
	if _, err := siteC.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	siteC.Close()
	if _, err := siteB.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	refB3, err := siteB.Download(16384)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := siteB.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(siteB.Downloaded(refB3), make([]byte, 16384)) {
		t.Fatalf("siteB saw stale bytes after concurrent siteC")
	}
	siteB.Close()
}
