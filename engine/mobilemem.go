package engine

import (
	"sync"
	"time"

	"browser/internal/gctune"
	"browser/internal/iosenv"
	"browser/js"
	"browser/layout"
)

// Memory on phones. Android has no swap and kills large processes, so
// the budgets sized for desktops shrink by gctune.BudgetScale (1 on
// desktops; 1/8 to 1/4 under the Android or iOS shell, by RAM class or
// app memory limit), each with a floor that keeps pages working, and
// TrimMemory frees what is cheap to rebuild when the system reports
// memory pressure (ui/mempressure.go).
//
// The init below runs after the budgets' own initialisation (files
// initialise in name order: bfbudget.go, hiddentrim.go, imagebudget.go
// and membudget.go come first). Budgets declared in files sorted after
// mobilemem.go (paintcache.go, tiles.go, lowres.go) have their defaults
// stored here before capturing budgetBase.

var (
	budgetBaseOnce sync.Once
	budgetMu       sync.Mutex
	budgetBase     struct {
		scratchQuiet    time.Duration
		tileBudget      int64
		lowBudget       int64
		paintCacheMax   int64
		bfProcBudget    int64
		bfMobileBase    int64
		bfPressureLow   bool
		bfMaxEntries    int64
		bfTimeout       time.Duration
		pageImageBudget int64
		procImageBudget int64
		pageFontBudget  int64
		procFontBudget  int64
		hiddenTrimAfter time.Duration
		layoutPaintDoc  int
		layoutPaintProc int64
	}
)

func saveDesktopBudgets() {
	budgetBaseOnce.Do(func() {
		tileBudget.Store(defaultTileBudget)
		lowBudget.Store(defaultLowBudget)
		paintCacheMax.Store(pick64(96<<20, 24<<20))

		budgetBase.scratchQuiet = time.Duration(scratchQuiet.Load())
		budgetBase.tileBudget = tileBudget.Load()
		budgetBase.lowBudget = lowBudget.Load()
		budgetBase.paintCacheMax = paintCacheMax.Load()
		budgetBase.bfProcBudget = bfProcBudget.Load()
		budgetBase.bfMobileBase = bfMobileBase.Load()
		budgetBase.bfPressureLow = bfPressureLowers.Load()
		budgetBase.bfMaxEntries = bfMaxEntries.Load()
		budgetBase.bfTimeout = time.Duration(bfTimeout.Load())
		budgetBase.pageImageBudget = pageImageBudget.Load()
		budgetBase.procImageBudget = procImageBudget.Load()
		budgetBase.pageFontBudget = pageFontBudget.Load()
		budgetBase.procFontBudget = procFontBudget.Load()
		budgetBase.hiddenTrimAfter = time.Duration(hiddenTrimAfter.Load())
		budgetBase.layoutPaintDoc, budgetBase.layoutPaintProc = layout.PaintCacheBudgets()
	})
}

func init() {
	saveDesktopBudgets()
	ApplyMobileBudgets(gctune.BudgetScale())
}

// iosBFCacheBudget derives the iOS back/forward cache process budget
// strictly from the app's memLimitBytes (never host physical RAM): an
// eighth of the limit, clamped to [16 MiB, 192 MiB] and never above a
// quarter of the limit.
func iosBFCacheBudget(limit int64) int64 {
	if limit <= 0 {
		return 16 << 20
	}
	b := min(max(limit/8, 16<<20), 192<<20)
	if cap := limit / 4; b > cap {
		b = max(cap, 1<<20)
	}
	return b
}

// ApplyMobileBudgets idempotently sets the process memory budgets from
// the immutable desktop baseline scaled by f (gctune.BudgetScale). Safe
// to call concurrently while pages are rendering, scrolling, or
// navigating (e.g. from OmbrineStart / OmbrineSetMemLimit on iOS): new
// values are computed locally first and stored atomically without ever
// transiently restoring unscaled desktop baselines.
func ApplyMobileBudgets(f float64) {
	saveDesktopBudgets()
	budgetMu.Lock()
	defer budgetMu.Unlock()

	if f > 0 && f < 1 {
		scale := func(v, floor int64) int64 { return max(int64(float64(v)*f), min(v, floor)) }
		newTile := scale(budgetBase.tileBudget, 16<<20)
		newLow := scale(budgetBase.lowBudget, 4<<20)
		newPaint := scale(budgetBase.paintCacheMax, 8<<20)
		newLayoutDoc := int(scale(int64(budgetBase.layoutPaintDoc), 8<<20))
		newLayoutProc := scale(budgetBase.layoutPaintProc, 24<<20)
		var newBFProc int64
		if iosenv.Active() {
			eff := gctune.PhysicalMemory()
			newBFProc = iosBFCacheBudget(eff)
			ScaleProcessBudgets(eff)
		} else {
			newBFProc = scale(budgetBase.bfMobileBase, 96<<20)
		}
		newBFEntries := min(budgetBase.bfMaxEntries, int64(bfMobileEntries))
		newBFTimeout := min(budgetBase.bfTimeout, bfMobileTimeout)
		newPageImg := scale(budgetBase.pageImageBudget, 64<<20)
		newProcImg := scale(budgetBase.procImageBudget, 192<<20)
		newPageFont := scale(budgetBase.pageFontBudget, 32<<20)
		newProcFont := scale(budgetBase.procFontBudget, 96<<20)
		newCodeCache := scale(codeCacheBudget, 16<<20)

		scratchQuiet.Store(int64(2 * time.Second))
		hiddenTrimAfter.Store(int64(10 * time.Second))
		tileBudget.Store(newTile)
		lowBudget.Store(newLow)
		paintCacheMax.Store(newPaint)
		layout.SetPaintCacheBudgets(newLayoutDoc, newLayoutProc)
		bfProcBudget.Store(newBFProc)
		bfMobileBase.Store(newBFProc)
		bfPressureLowers.Store(false)
		bfMaxEntries.Store(newBFEntries)
		bfTimeout.Store(int64(newBFTimeout))
		pageImageBudget.Store(newPageImg)
		procImageBudget.Store(newProcImg)
		pageFontBudget.Store(newPageFont)
		procFontBudget.Store(newProcFont)
		js.SetCodeCacheLimit(newCodeCache)
		return
	}

	scratchQuiet.Store(int64(budgetBase.scratchQuiet))
	hiddenTrimAfter.Store(int64(budgetBase.hiddenTrimAfter))
	tileBudget.Store(budgetBase.tileBudget)
	lowBudget.Store(budgetBase.lowBudget)
	paintCacheMax.Store(budgetBase.paintCacheMax)
	layout.SetPaintCacheBudgets(budgetBase.layoutPaintDoc, budgetBase.layoutPaintProc)
	bfProcBudget.Store(budgetBase.bfProcBudget)
	bfMobileBase.Store(budgetBase.bfMobileBase)
	bfPressureLowers.Store(budgetBase.bfPressureLow)
	bfMaxEntries.Store(budgetBase.bfMaxEntries)
	bfTimeout.Store(int64(budgetBase.bfTimeout))
	pageImageBudget.Store(budgetBase.pageImageBudget)
	procImageBudget.Store(budgetBase.procImageBudget)
	pageFontBudget.Store(budgetBase.pageFontBudget)
	procFontBudget.Store(budgetBase.procFontBudget)
	js.SetCodeCacheLimit(codeCacheBudget)
}

// EmulateMobileBudgets shrinks the process' memory budgets as on a phone
// whose budget scale is f (gctune.BudgetScale: 1/8 for a 3 GB phone),
// for headless phone emulation and benchmarks. Call it once, before
// creating pages, and only on a desktop (budgets already scaled shrink
// again).
func EmulateMobileBudgets(f float64) { scaleBudgets(f) }

// scaleBudgets multiplies the current budgets by f (< 1), keeping floors.
func scaleBudgets(f float64) {
	if !(f > 0 && f < 1) {
		return
	}
	budgetMu.Lock()
	defer budgetMu.Unlock()
	scale := func(v, floor int64) int64 { return max(int64(float64(v)*f), min(v, floor)) }
	newTile := scale(tileBudget.Load(), 16<<20)
	// (low bands are what a fling shows ahead of the full ones: 4 MiB
	// covers about six phone viewports, tilefling.go)
	newLow := scale(lowBudget.Load(), 4<<20)
	newPaint := scale(paintCacheMax.Load(), 8<<20)
	newLayoutDoc := int(scale(32<<20, 8<<20))
	newLayoutProc := scale(96<<20, 24<<20)
	// (from the base the phone policy was tuned with, not the desktop
	// budget, and without the desktop's halving after memory pressure:
	// bfbudget.go)
	newBFProc := scale(bfMobileBase.Load(), 96<<20)
	// a phone goes back to the page just left, seldom to the sixth
	// before it, and Android stops a process that holds what it does
	// not use (Chromium on Android: 3 minutes)
	newBFEntries := min(bfMaxEntries.Load(), int64(bfMobileEntries))
	newBFTimeout := min(time.Duration(bfTimeout.Load()), bfMobileTimeout)
	newPageImg := scale(pageImageBudget.Load(), 64<<20)
	newProcImg := scale(procImageBudget.Load(), 192<<20)
	newPageFont := scale(pageFontBudget.Load(), 32<<20)
	newProcFont := scale(procFontBudget.Load(), 96<<20)

	scratchQuiet.Store(int64(2 * time.Second)) // tiletrim.go
	tileBudget.Store(newTile)
	lowBudget.Store(newLow)
	paintCacheMax.Store(newPaint)
	layout.SetPaintCacheBudgets(newLayoutDoc, newLayoutProc)
	bfProcBudget.Store(newBFProc)
	bfMobileBase.Store(newBFProc)
	bfPressureLowers.Store(false)
	bfMaxEntries.Store(newBFEntries)
	bfTimeout.Store(int64(newBFTimeout))
	pageImageBudget.Store(newPageImg)
	procImageBudget.Store(newProcImg)
	pageFontBudget.Store(newPageFont)
	procFontBudget.Store(newProcFont)
	js.SetCodeCacheLimit(scale(codeCacheBudget, 16<<20))
}

// codeCacheBudget is the desktop budget of the process-wide compiled
// script cache (js.SetCodeCacheLimit's default).
const codeCacheBudget = 128 << 20

// TrimSharedCaches frees the process-wide caches that no page owns (the
// system or the browser is short of memory): the compiled script cache.
// Scripts are compiled again when a page next loads them; pages that
// run them keep their code. Safe from any goroutine.
func TrimSharedCaches() { js.ClearCodeCache() }

// Back/forward cache bounds on phones (scaleBudgets).
const (
	bfMobileEntries = 3
	bfMobileTimeout = 3 * time.Minute
)

// TrimMemory frees memory that is cheap to rebuild (the system is short
// of memory): cached paint (image reductions, SVG rasters) and the
// back/forward cache (its documents load again from the HTTP cache when
// gone back to; Chromium also empties it on memory pressure, and it is
// the largest thing a tab holds without showing it: 1 GB after ten
// sites); on a hidden page its
// band, frame and compositor buffers, its layout (laid out again when it
// is shown or asked about: hiddenlayout.go), and with images the decoded
// bitmaps of its own documents too (decoded again when painted); on a
// visible page the bands and (with images) bitmaps far from the viewport.
// Safe from any goroutine (it runs on the page's loop). The back/forward
// cache budget is also halved for the next ten minutes on desktops
// (bfbudget.go).
func (p *Page) TrimMemory(images bool) {
	bfNotePressure() // bfbudget.go: a smaller cache for a while
	p.post("rendering", func() {
		frames.drop() // framemem.go
		if p.hidden {
			p.dropHiddenLayout(true) // hiddenlayout.go
			p.dropFrameBuffers()
			frames.drop() // (what it just dropped)
		} else {
			p.tiles.trim.last = time.Time{} // trim now, as after tileTrimQuiet
			p.trimTiles()
			if images && p.cur != nil && p.printDoc == nil {
				p.cur.evictFarStills(imageFarViewports)
			}
		}
		for _, d := range p.allDocs() {
			for i := 0; i < paintCacheEntries && d.pcache.evictLRU(d, ^uint64(0)); i++ {
			}
			layout.TrimPaintCache(d.doc, -1)
		}
		p.bfFlush("cache-limit")
		if !images || !p.hidden {
			return
		}
		for _, d := range p.allDocs() {
			for _, e := range d.images {
				if e.raster != nil && e.rasterCost > 0 {
					d.releaseImageBytes(e.rasterCost)
					e.raster, e.rasterCost = nil, 0
				}
				if e.rgba != nil && !e.evicted && e.enc != nil && e.cost > 0 {
					d.evictImage(e)
				}
			}
		}
	})
}
