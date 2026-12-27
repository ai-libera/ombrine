package engine

import (
	"sync"
	"testing"
	"time"

	"browser/dom"
	"browser/internal/gctune"
	"browser/internal/iosenv"
	"browser/layout"
	"browser/media/mse"
)

func TestScaleBudgets(t *testing.T) {
	bfSaveState(t) // bfbudget_test.go
	tb, lb, pc, bf := tileBudget.Load(), lowBudget.Load(), paintCacheMax.Load(), bfProcBudget.Load()
	pi, pr, pf, prf := pageImageBudget.Load(), procImageBudget.Load(), pageFontBudget.Load(), procFontBudget.Load()
	lpcDoc, lpcProc := layout.PaintCacheBudgets()
	t.Cleanup(func() {
		tileBudget.Store(tb)
		lowBudget.Store(lb)
		paintCacheMax.Store(pc)
		bfProcBudget.Store(bf)
		pageImageBudget.Store(pi)
		procImageBudget.Store(pr)
		pageFontBudget.Store(pf)
		procFontBudget.Store(prf)
		layout.SetPaintCacheBudgets(lpcDoc, lpcProc)
	})
	scaleBudgets(1) // desktops: unchanged
	if tileBudget.Load() != tb || pageImageBudget.Load() != pi {
		t.Fatal("scale 1 changed the budgets")
	}
	tileBudget.Store(128 << 20)
	lowBudget.Store(16 << 20)
	pageImageBudget.Store(512 << 20)
	scaleBudgets(0.25)
	if tileBudget.Load() != 32<<20 || lowBudget.Load() != 4<<20 || pageImageBudget.Load() != 128<<20 {
		t.Errorf("1/4: tiles %d MB, low %d MB, images %d MB", tileBudget.Load()>>20, lowBudget.Load()>>20, pageImageBudget.Load()>>20)
	}
	scaleBudgets(0.01) // floors
	if tileBudget.Load() != 16<<20 || lowBudget.Load() != 4<<20 || pageImageBudget.Load() != 64<<20 {
		t.Errorf("floors: tiles %d MB, low %d MB, images %d MB", tileBudget.Load()>>20, lowBudget.Load()>>20, pageImageBudget.Load()>>20)
	}
}

func TestApplyMobileBudgetsIdempotent(t *testing.T) {
	bfSaveState(t)
	tb, lb, pc, bf := tileBudget.Load(), lowBudget.Load(), paintCacheMax.Load(), bfProcBudget.Load()
	ht := hiddenTrimAfter.Load()
	sq := scratchQuiet.Load()
	pi, pr, pf, prf := pageImageBudget.Load(), procImageBudget.Load(), pageFontBudget.Load(), procFontBudget.Load()
	lpcDoc, lpcProc := layout.PaintCacheBudgets()
	t.Cleanup(func() {
		tileBudget.Store(tb)
		lowBudget.Store(lb)
		paintCacheMax.Store(pc)
		bfProcBudget.Store(bf)
		hiddenTrimAfter.Store(ht)
		scratchQuiet.Store(sq)
		pageImageBudget.Store(pi)
		procImageBudget.Store(pr)
		pageFontBudget.Store(pf)
		procFontBudget.Store(prf)
		layout.SetPaintCacheBudgets(lpcDoc, lpcProc)
	})
	ApplyMobileBudgets(0.25)
	firstTile, firstImg := tileBudget.Load(), pageImageBudget.Load()
	firstLPCDoc, firstLPCProc := layout.PaintCacheBudgets()
	ApplyMobileBudgets(0.25) // calling twice must NOT double-shrink
	gotLPCDoc, gotLPCProc := layout.PaintCacheBudgets()
	if tileBudget.Load() != firstTile || pageImageBudget.Load() != firstImg || gotLPCDoc != firstLPCDoc || gotLPCProc != firstLPCProc {
		t.Errorf("double-shrunk: tiles %d->%d, img %d->%d, lpc %d/%d->%d/%d", firstTile, tileBudget.Load(), firstImg, pageImageBudget.Load(), firstLPCDoc, firstLPCProc, gotLPCDoc, gotLPCProc)
	}
	ApplyMobileBudgets(1.0) // restoring desktop scale restores baseline
	gotLPCDoc, gotLPCProc = layout.PaintCacheBudgets()
	if tileBudget.Load() != budgetBase.tileBudget || pageImageBudget.Load() != budgetBase.pageImageBudget || gotLPCDoc != budgetBase.layoutPaintDoc || gotLPCProc != budgetBase.layoutPaintProc {
		t.Errorf("restore baseline failed: tiles %d vs %d, lpc %d/%d vs %d/%d", tileBudget.Load(), budgetBase.tileBudget, gotLPCDoc, gotLPCProc, budgetBase.layoutPaintDoc, budgetBase.layoutPaintProc)
	}
}

// TrimMemory on a hidden page frees its bitmaps (painted again when
// shown) and its frame buffers.
func TestTrimMemoryHidden(t *testing.T) {
	t.Parallel()
	c := budgetColors[1]
	u := imgServer(t, `<!doctype html><style>body{margin:0}img{display:block}</style><img id=a src="/i/a.png">`,
		map[string][]byte{"/i/a.png": solidPNG(t, budgetImgSide, budgetImgSide, c)})
	tp := newTestPage(t, false)
	tp.load(u + "/p")
	tp.waitPixel("image", 10, 10, rgbaOf(c))
	tp.TrimMemory(true) // visible: only distant bands and bitmaps
	tp.do(func(d *Doc) {
		if e := entryOf(d, "a"); e.evicted {
			t.Error("visible page lost its decoded image")
		}
	})
	tp.SetVisible(false)
	tp.TrimMemory(true)
	tp.do(func(d *Doc) {
		if e := entryOf(d, "a"); !e.evicted {
			t.Error("hidden page kept its decoded image")
		}
		if tp.frame != nil || tp.vpc.frame != nil || len(tp.tiles.bands) != 0 {
			t.Error("hidden page kept frame buffers or bands")
		}
	})
	tp.SetVisible(true)
	tp.waitPixel("image shown again", 10, 10, rgbaOf(c))
}

// TestApplyMobileBudgetsConcurrentRace verifies Finding 1: calling
// ApplyMobileBudgets at runtime while an active Page renders/hides and
// concurrent goroutines read budgets must neither race (under -race) nor
// transiently expose unscaled desktop baselines.
func TestApplyMobileBudgetsConcurrentRace(t *testing.T) {
	bfSaveState(t)
	tb, lb, pc, bf, sq := tileBudget.Load(), lowBudget.Load(), paintCacheMax.Load(), bfProcBudget.Load(), scratchQuiet.Load()
	ht := hiddenTrimAfter.Load()
	pi, pr, pf, prf := pageImageBudget.Load(), procImageBudget.Load(), pageFontBudget.Load(), procFontBudget.Load()
	lpcDoc, lpcProc := layout.PaintCacheBudgets()
	t.Cleanup(func() {
		tileBudget.Store(tb)
		lowBudget.Store(lb)
		paintCacheMax.Store(pc)
		bfProcBudget.Store(bf)
		scratchQuiet.Store(sq)
		hiddenTrimAfter.Store(ht)
		pageImageBudget.Store(pi)
		procImageBudget.Store(pr)
		pageFontBudget.Store(pf)
		procFontBudget.Store(prf)
		layout.SetPaintCacheBudgets(lpcDoc, lpcProc)
	})

	ApplyMobileBudgets(1.0 / 8)
	u := imgServer(t, `<!doctype html><style>body{margin:0;height:4000px}</style><div style="height:2000px;background:#369">hi</div>`, nil)
	tp := newTestPage(t, false)
	tp.load(u + "/p")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var sawDesktopSpike sync.Once
	var spikeMsg string

	// Concurrent reader checking every budget atomic never transiently spikes
	// to unscaled desktop baselines while scaling between mobile tiers.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if tbv := tileBudget.Load(); tbv >= budgetBase.tileBudget {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop tileBudget" })
			}
			if lbv := lowBudget.Load(); lbv >= budgetBase.lowBudget {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop lowBudget" })
			}
			if pcv := paintCacheMax.Load(); pcv >= budgetBase.paintCacheMax {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop paintCacheMax" })
			}
			if ld, lp := layout.PaintCacheBudgets(); ld >= budgetBase.layoutPaintDoc || lp >= budgetBase.layoutPaintProc {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop layout paintCacheBudgets" })
			}
			if bfProcBudget.Load() >= budgetBase.bfProcBudget && budgetBase.bfProcBudget > 96<<20 {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop bfProcBudget" })
			}
			if bfMaxEntries.Load() > bfMobileEntries {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop bfMaxEntries" })
			}
			if time.Duration(bfTimeout.Load()) > bfMobileTimeout {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop bfTimeout" })
			}
			if bfPressureLowers.Load() {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop bfPressureLowers" })
			}
			if time.Duration(hiddenTrimAfter.Load()) > 10*time.Second {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop hiddenTrimAfter" })
			}
			if time.Duration(scratchQuiet.Load()) == 0 {
				sawDesktopSpike.Do(func() { spikeMsg = "transiently observed desktop scratchQuiet=0" })
			}
			if img := pageImageBudget.Load(); img >= budgetBase.pageImageBudget {
				sawDesktopSpike.Do(func() {
					spikeMsg = "transiently observed desktop pageImageBudget while scaling between mobile tiers"
				})
			}
		}
	}()

	// Exercise the active page concurrently while updating mobile budgets.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			tp.SetVisible(i%2 == 0)
			tp.do(func(d *Doc) {
				_ = d.ds.p.bfLimits()
			})
		}
		tp.SetVisible(true)
	}()

	for i := 0; i < 2000; i++ {
		if i%2 == 0 {
			ApplyMobileBudgets(1.0 / 8)
		} else {
			ApplyMobileBudgets(1.0 / 6)
		}
	}
	close(stop)
	wg.Wait()
	if spikeMsg != "" {
		t.Fatal(spikeMsg)
	}
}

// TestIOSProcessBudgetsFollowMemLimit verifies Finding 2: on iOS, DOM,
// JS, MSE, and BFCache budgets must derive from memLimitBytes, never from
// host physical RAM, and must stay below memLimitBytes.
func TestIOSProcessBudgetsFollowMemLimit(t *testing.T) {
	bfSaveState(t)
	defer iosenv.SetActiveForTest(true)()
	oldDOM := dom.ProcessBudgetLimit()
	oldMSEPage, oldMSEProc := mse.MemoryLimits()
	tb, lb, pc, bf, sq := tileBudget.Load(), lowBudget.Load(), paintCacheMax.Load(), bfProcBudget.Load(), scratchQuiet.Load()
	ht := hiddenTrimAfter.Load()
	pi, pr, pf, prf := pageImageBudget.Load(), procImageBudget.Load(), pageFontBudget.Load(), procFontBudget.Load()
	lpcDoc, lpcProc := layout.PaintCacheBudgets()
	t.Cleanup(func() {
		dom.SetProcessBudgetLimit(oldDOM)
		mse.SetMemoryLimits(oldMSEPage, oldMSEProc)
		tileBudget.Store(tb)
		lowBudget.Store(lb)
		paintCacheMax.Store(pc)
		bfProcBudget.Store(bf)
		scratchQuiet.Store(sq)
		hiddenTrimAfter.Store(ht)
		pageImageBudget.Store(pi)
		procImageBudget.Store(pr)
		pageFontBudget.Store(pf)
		procFontBudget.Store(prf)
		layout.SetPaintCacheBudgets(lpcDoc, lpcProc)
		ScaleProcessBudgets(gctune.PhysicalMemory())
	})

	const M = int64(1) << 20
	for _, limit := range []int64{128 * M, 256 * M, 512 * M, 1024 * M} {
		iosenv.Configure("", "", "", limit, 3.0)
		eff := gctune.PhysicalMemory()
		if eff != limit {
			t.Fatalf("gctune.PhysicalMemory() on iOS = %d MiB, want %d MiB (must not use host RAM)", eff>>20, limit>>20)
		}
		ScaleProcessBudgets(eff)
		ApplyMobileBudgets(gctune.BudgetScale())
		if got := dom.ProcessBudgetLimit(); got <= 0 || got >= limit {
			t.Errorf("limit=%d MiB: DOM process budget = %d MiB, want (0, %d MiB)", limit>>20, got>>20, limit>>20)
		}
		if got := jsProcessCeiling(eff); got <= 0 || got >= limit {
			t.Errorf("limit=%d MiB: JS process ceiling = %d MiB, want (0, %d MiB)", limit>>20, got>>20, limit>>20)
		}
		mpage, mproc := mse.MemoryLimits()
		if mproc <= 0 || mproc >= limit || mpage <= 0 || mpage > mproc {
			t.Errorf("limit=%d MiB: MSE limits = (%d MiB, %d MiB), want < %d MiB", limit>>20, mpage>>20, mproc>>20, limit>>20)
		}
		if gotBF := bfProcBudget.Load(); gotBF <= 0 || gotBF > limit/4 {
			t.Errorf("limit=%d MiB: bfProcBudget = %d MiB, want <= %d MiB (derived from memLimitBytes, not host RAM)", limit>>20, gotBF>>20, (limit/4)>>20)
		}
	}
}
