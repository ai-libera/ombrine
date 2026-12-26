package webapi

import (
	"testing"

	"browser/dom"
	"browser/js"
)

// Polling for interrupts from host work must not allocate a no-op JS
// function or re-enter the VM via rt.Call.
func TestPollInterruptNoNativeFuncAlloc(t *testing.T) {
	w := &Window{rt: js.New()}

	before := w.rt.NativeFunctionCount()
	if w.pollInterrupt() {
		t.Fatal("pollInterrupt returned true before Interrupt")
	}
	after := w.rt.NativeFunctionCount()
	if after != before {
		t.Fatalf("pollInterrupt allocated %d native function(s) (before=%d, after=%d)", after-before, before, after)
	}

	// Outside script (calls==0 && depth==0), hostInterrupted stays false.
	w.rt.Interrupt("stop")
	if w.hostInterrupted() {
		t.Fatal("hostInterrupted returned true outside script")
	}
	if !w.pollInterrupt() {
		t.Fatal("pollInterrupt returned false after Interrupt")
	}

	// Inside a binding (calls>0), hostInterrupted records the *InterruptedError.
	w.hostPoll.calls = 1
	if !w.hostInterrupted() {
		t.Fatal("hostInterrupted returned false inside binding after Interrupt")
	}
	if !js.IsInterrupted(w.hostPoll.intr) {
		t.Fatalf("hostPoll.intr = %v, want *InterruptedError", w.hostPoll.intr)
	}
	w.hostPollExit()

	w.rt.ClearInterrupt()
	if w.pollInterrupt() {
		t.Fatal("pollInterrupt returned true after ClearInterrupt")
	}
}

// setInterruptHook must preserve and chain an existing Document.InterruptHook
// (e.g. Page.Abandon) without double-wrapping on repeated calls.
func TestSetInterruptHookChaining(t *testing.T) {
	w := &Window{rt: js.New()}
	d := dom.NewDocument()
	d.Window = dom.EventTarget(w)

	var abandoned bool
	var prevCalls int
	d.InterruptHook = func() bool {
		prevCalls++
		return abandoned
	}

	w.setInterruptHook(d)
	w.setInterruptHook(d) // idempotent: must not wrap twice

	if d.InterruptHook() {
		t.Fatal("chained InterruptHook returned true when neither abandoned nor interrupted")
	}
	if prevCalls != 1 {
		t.Fatalf("prev hook called %d times, want 1 (double-wrapped)", prevCalls)
	}

	// Previous hook (Page.Abandon) fires even outside script execution.
	abandoned = true
	if !d.InterruptHook() {
		t.Fatal("chained InterruptHook dropped previous hook result")
	}
	abandoned = false

	// Script interrupt inside a binding fires through the chained hook.
	w.rt.Interrupt("stop")
	w.hostPoll.calls = 1
	if !d.InterruptHook() {
		t.Fatal("chained InterruptHook missed runtime interrupt inside binding")
	}
	if !js.IsInterrupted(w.hostPoll.intr) {
		t.Fatalf("hostPoll.intr = %v, want *InterruptedError", w.hostPoll.intr)
	}
	w.hostPollExit()
	w.rt.ClearInterrupt()
}
