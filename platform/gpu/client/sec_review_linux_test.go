//go:build linux && !android && !nogpu

package client

import (
	"bytes"
	"net"
	"testing"
	"time"

	"browser/platform/gpu/proto"
)

// TestCrossSiteAsyncHangDoesNotBanInnocentSite verifies that when Site A
// flushes async commands to a shared helper and stalls it, an innocent Site B
// that subsequently blocks in Sync() and hits the deadline is NOT falsely
// banned as guilty for the session.
func TestCrossSiteAsyncHangDoesNotBanInnocentSite(t *testing.T) {
	h, peer := newTestHelper(t)
	siteA, err := h.newConn(OpenOptions{Version: 2, Site: "attacker.example"})
	if err != nil {
		t.Fatal(err)
	}
	siteB, err := h.newConn(OpenOptions{Version: 2, Site: "innocent.example"})
	if err != nil {
		t.Fatal(err)
	}
	// Mark contexts created so commands go out with OpContext.
	h.mu.Lock()
	siteA.created = true
	siteB.created = true
	h.mu.Unlock()

	// Drain peer socket without replying so the helper appears hung after
	// receiving both Site A's flushed command and Site B's Sync.
	startTestPeer(t, peer, func(peer *net.UnixConn) {
		buf := make([]byte, proto.MaxMessage)
		for {
			n, err := peer.Read(buf)
			if err != nil || n == 0 {
				return
			}
		}
	})

	// Site A flushes async work (no Sync).
	siteA.Enc().Op(proto.OpFinish)
	if err := siteA.Flush(); err != nil {
		t.Fatal(err)
	}
	// Innocent Site B calls Sync() and hits the timeout.
	_, err = siteB.Sync(120 * time.Millisecond)
	if err == nil {
		t.Fatal("expected Sync timeout error")
	}
	h.awaitDeath()
	if ok, why := h.sup.pol.allowed("innocent.example"); !ok {
		t.Fatalf("innocent.example was falsely banned as guilty: %s", why)
	}
}

// TestForgedReplyFloodKillsHelper verifies that a compromised GPU helper
// flooding unsolicited replies with unknown tokens is killed instead of
// spinning reader() CPU indefinitely.
func TestForgedReplyFloodKillsHelper(t *testing.T) {
	h, peer := newTestHelper(t)
	c, err := h.newConn(OpenOptions{Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	lost := make(chan struct{})
	c.SetOnLost(func() { close(lost) })

	// Send 64 unsolicited replies with bogus tokens.
	for i := uint32(1); i <= 64; i++ {
		if _, err := peer.Write(proto.AppendReply(nil, &proto.Reply{Token: 10000 + i})); err != nil {
			break // helper already closed its end after hitting maxDroppedReplies
		}
	}
	select {
	case <-lost:
	case <-time.After(5 * time.Second):
		t.Fatalf("helper survived 64 forged-token replies (dropped=%d)", h.stats().dropped)
	}
}

// TestDownloadAreaZeroedBetweenSites verifies that shared download memory
// released by one site is zeroed before being allocated to another site.
func TestDownloadAreaZeroedBetweenSites(t *testing.T) {
	h, peer := newTestHelper(t)
	// Echo OpReply tokens cleanly.
	startEchoReplyPeer(t, peer)

	siteA, err := h.newConn(OpenOptions{Version: 2, Site: "a.example"})
	if err != nil {
		t.Fatal(err)
	}
	refA, err := siteA.Download(256)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate helper writing sensitive pixel data from Site A into download area.
	for i := uint32(0); i < refA.Len; i++ {
		h.shm[refA.Off+i] = 0xDE
	}
	siteA.Close()

	siteB, err := h.newConn(OpenOptions{Version: 2, Site: "b.example"})
	if err != nil {
		t.Fatal(err)
	}
	refB, err := siteB.Download(256)
	if err != nil {
		t.Fatal(err)
	}
	// Trigger Sync so Site B can read refB (and inspect underlying shm).
	if _, err := siteB.Sync(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := siteB.Downloaded(refB)
	if !bytes.Equal(got, make([]byte, 256)) {
		t.Fatalf("download slot handed to siteB still contained stale bytes from siteA (first byte %#x)", got[0])
	}
	siteB.Close()
}

// TestHelperDeathCancelsIdleTimer verifies that helper death cancels any armed
// idle shutdown timer so it cannot fire later against a dead helper.
func TestHelperDeathCancelsIdleTimer(t *testing.T) {
	h, _ := newTestHelper(t)
	c, err := h.newConn(OpenOptions{Version: 2, Site: "idle.example"})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	h.sup.mu.Lock()
	armed := h.sup.idle != nil
	h.sup.mu.Unlock()
	if !armed {
		t.Fatal("expected idle timer to be armed after last context closed")
	}
	h.die(lossCrash, "simulated crash", nil)
	h.sup.mu.Lock()
	stillArmed := h.sup.idle != nil
	h.sup.mu.Unlock()
	if stillArmed {
		t.Fatal("idle timer still armed after helper died")
	}
}

// TestNewTestHelperCleanup verifies that newTestHelper's cleanup exits the
// peer goroutine, shuts down the helper, stops any idle timer, and unmaps
// shared memory before returning.
func TestNewTestHelperCleanup(t *testing.T) {
	var h *helperProc
	peerDone := make(chan struct{})
	t.Run("sub", func(t *testing.T) {
		var peer *net.UnixConn
		h, peer = newTestHelper(t)
		startTestPeer(t, peer, func(peer *net.UnixConn) {
			defer close(peerDone)
			buf := make([]byte, proto.MaxMessage)
			for {
				n, err := peer.Read(buf)
				if err != nil || n == 0 {
					return
				}
			}
		})
		c, err := h.newConn(OpenOptions{Version: 2, Site: "cleanup.example"})
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	})
	select {
	case <-peerDone:
	default:
		t.Fatal("peer goroutine still running after test cleanup")
	}
	if !h.isDead() {
		t.Fatal("helper still alive after test cleanup")
	}
	h.mu.Lock()
	unmapped := h.unmapped
	h.mu.Unlock()
	if !unmapped {
		t.Fatal("helper shm still mapped after test cleanup")
	}
	h.sup.mu.Lock()
	idleArmed := h.sup.idle != nil
	h.sup.mu.Unlock()
	if idleArmed {
		t.Fatal("helper idle timer still armed after test cleanup")
	}
}
