package webapi

import (
	"testing"
	"time"

	"browser/dom"
)

// RES-01 / M4: DelayNode ring buffers are charged to the Web Audio window
// and process budgets and refuse allocation past the budget.
func TestRes01WebAudioDelayNodeBudget(t *testing.T) {
	doc := dom.NewDocument()
	doc.URL = "https://example.test/"
	w := NewWindow(&minHost{doc: doc, now: time.Now()}, Options{})
	defer w.Close()

	// Create one DelayNode with maxDelayTime=10s at 48kHz (~1.92 MiB) and check
	// that the Web Audio budget accounts for it.
	_, err := w.Eval(`(() => {
		window._ctx = new OfflineAudioContext(1, 128, 48000);
		window._d = window._ctx.createDelay(10);
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	waBudgetMu.Lock()
	live := w.waAccount().live
	waBudgetMu.Unlock()
	if live < 10*48000*4 {
		t.Fatalf("DelayNode live budget = %d, want >= %d", live, 10*48000*4)
	}

	// Simulate near-full window budget and verify another DelayNode is rejected
	// with QuotaExceededError before allocating.
	waBudgetMu.Lock()
	a := w.waAccount()
	saved := a.live
	a.live = waWindowBudget - (1 << 20)
	waBudgetMu.Unlock()
	defer func() {
		waBudgetMu.Lock()
		a.live = saved
		waBudgetMu.Unlock()
	}()

	res, err := w.Eval(`(() => {
		try {
			window._ctx.createDelay(10);
			return 'ok';
		} catch (e) {
			return e.name;
		}
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	if w.toStr(res) != "QuotaExceededError" {
		t.Fatalf("over-budget createDelay returned %q, want QuotaExceededError", w.toStr(res))
	}
}

func TestDelayReservesChannelGrowth(t *testing.T) {
	doc := dom.NewDocument()
	doc.URL = "https://example.test/"
	w := NewWindow(&minHost{doc: doc, now: time.Now()}, Options{})
	defer w.Close()
	if _, err := w.Eval("window.ac = new OfflineAudioContext(1, 128, 48000)"); err != nil {
		t.Fatal(err)
	}
	// A mono ring would fit. A fully connected delay would not.
	for _, process := range []bool{false, true} {
		waBudgetMu.Lock()
		a := w.waAccount()
		counter, limit := &a.live, int64(waWindowBudget)
		if process {
			counter, limit = &waBudgetLive, waProcessBudget
		}
		waPruneLocked()
		extra := limit - *counter - (3 << 20)
		*counter += extra
		waBudgetMu.Unlock()
		v, err := w.Eval("(() => { try { window.delay = ac.createDelay(10); return 'ok' } catch(e) { return e.name } })()")
		waBudgetMu.Lock()
		*counter -= extra
		waBudgetMu.Unlock()
		if err != nil || w.toStr(v) != "QuotaExceededError" {
			t.Errorf("process=%v: got %v, %v", process, v, err)
		}
	}
}
