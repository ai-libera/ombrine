# Resource and parser security frontiers

These **RES-01–RES-23 frontier IDs are local to the security-frontier
catalog**; they are not replacements for the similarly named guideline IDs in
`security-guidelines.md`. All entries concern availability (P3): hostile
content can exhaust CPU/memory, stall work or retain resources beyond their
lifetime. They describe regression-tested contracts, not a proof that every
hostile input is safe. Exact test names below are selectors, not claims that
every test was executed in every supported configuration.

Web content shares the browser process; there is no Chromium-style per-tab OS
sandbox. Native GPU and hardware/OS video work uses the separately sandboxed
helpers where supported. Go parser limits, memory accounting and cancellation
protect availability but are not post-compromise isolation boundaries.

## RES-01 — Incremental HTML parsing

**Source:** `html/parser.go`; Parser.Write, DocumentWrite, pump; Limits.

**Input:** Network HTML, document.write and fragment parsing. **Invariant:**
Input, nesting, attributes and parser reentrancy remain bounded; abandoned
document budgets interrupt parsing.

**Regression evidence:**

- `./html`: `TestSecMaxInputSizeStreamingAndReader`.
- `./html`: `TestSecDocumentWriteReentrancyAndLimits`.
- `./html`: `TestSecTableModesAtMaxDepth`.
- `./html`: `TestParseStopsAsInterruptedWhenAbandoned`.

**Limits of evidence:** HTML recovery may return a partial tree. These cases do
not prove every tokenizer state has identical work cost.

## RES-02 — XML entity and parser boundaries

**Source:** `xml/xml.go`, `xml/dtd.go`, `xml/parser.go`; ParseString; Limits;
entity expansion.

**Input:** XHTML, SVG and internal DTD declarations. **Invariant:** Bound
input, nodes and entity expansion; external entities cause no external fetch;
cancellation stops script-free input.

**Regression evidence:**

- `./xml`: `TestLimits`.
- `./xml`: `TestEntityBombs`.
- `./xml`: `TestExternalEntityNeverExpanded`.
- `./xml`: `TestParseAbortAndInterruptWithoutScript`.

**Limits of evidence:** The parser returns partial documents on error; callers
must retain the error. No general wall-clock timeout covers every individual
token.

## RES-03 — DOM aggregate ownership

**Source:** `dom/budget.go`, `webapi/dombudget.go`; Budget.Recount, Close,
Abandon, Restart; Document.SetBudget.

**Input:** DOM construction, detached trees, shadow/template trees.
**Invariant:** Account live held trees and text/attributes across document and
process budgets; abandonment cannot be undone by stale work.

**Regression evidence:**

- `./dom`: `TestBudgetCountsHeldDetachedTrees`.
- `./dom`: `TestBudgetTemplateAndShadowCounted`.
- `./dom`: `TestBudgetAbandonAndRestart`.
- `./dom`: `TestBudgetStaleExceededClearedByPoll`.
- `./webapi`: `TestDOMBudgetTerminatesScript`.

**Limits of evidence:** Accounting is estimated and
garbage-collection-dependent; the process memory limit is not an OS hard cap.

## RES-04 — CSS parsing and selector work

**Source:** `css/parser.go`, `style/style.go`; CSS parsing and style
resolution.

**Input:** Nested rules, custom-property expansion and selectors.
**Invariant:** Bound recursive rule parsing, expanded values and hostile
selector scans.

**Regression evidence:**

- `./css`: `TestSecVarByteLengthExplosion`.
- `./css`: `TestSecParseNestedRuleDepthCap`.
- `./css`: `TestSecHasAndLangMatchingBounds`.
- `./style`: `TestNeonH3ScanBudget`.

**Limits of evidence:** Individual regressions cover known amplification
shapes, not a proof of linear complexity for all selectors.

## RES-05 — Layout and deferred raster work

**Source:** `layout/counters.go`, `layout/interrupt.go`, `gfx/deferred.go`;
Generated content, interrupt polling and deferred canvas recording.

**Input:** CSS counters, quotes, large display lists and repeated drawing.
**Invariant:** Bound generated text and deferred operations/bytes before
retained work grows without limit.

**Regression evidence:**

- `./layout`: `TestSecGenContentCountersAndQuotesBounded`.
- `./layout`: `TestSecGenContentMultiByteTruncation`.
- `./gfx`: `TestDeferredOpLimitAtStateOp`.
- `./gfx`: `TestDeferredByteBudget`.
- `./gfx`: `TestDashBudgetAcrossSubpaths`.

**Limits of evidence:** Renderer cancellation is cooperative; one expensive
primitive can delay a poll.

## RES-06 — Image decode reservations

**Source:** `imagecodec/imagecodec.go`, `imagecodec/internal/common/common.go`;
DecodeInfo, DecodeBytes, DecodeAllBytes; Limits.

**Input:** Image headers, encoded bytes, animation frames. **Invariant:**
Header inspection and decode enforce inclusive pixel/input/dimension limits;
composed animation totals are checked before full decode.

**Regression evidence:**

- `./imagecodec`: `TestFrontierImageLimitEdges`.
- `./imagecodec`: `TestSecICOConfigFallbackBudgetBypass`.
- `./imagecodec`: `TestSecDecodeAllMaxTotalFramePixelsBeforeDecode`.
- `./imagecodec`: `TestSecWebPStillDecodeAllPrecheckMaxTotalFramePixels`.

**Limits of evidence:** The new exact-edge matrix uses PNG; other formats have
separate regressions and fuzz corpora. Per-image caps require caller
aggregation.

## RES-07 — PDF cumulative task accounting

**Source:** `pdfread/budget.go`, `pdfread/filter.go`; Budget.Charge*,
RemainingDecoded, Stop; chargeCounter.

**Input:** PDF operators, filter output, image and paint work, glyph geometry.
**Invariant:** Inclusive cumulative limits must not accept negative refunds or
reopen after overflow; concurrent charges respect the cap; cancellation stays
set.

**Regression evidence:**

- `./pdfread`: `TestFrontierBudgetChargeBoundaries`.
- `./pdfread`: `TestFrontierBudgetConcurrentCharges`.
- `./pdfread`: `TestFrontierBudgetMaxInt64OverflowSticky`.
- `./pdfread`: `TestFrontierBudgetCancellationSticky`.
- `./pdfread`: `TestASCIIHexObeysBudget`.
- `./pdfread`: `TestASCII85ExactCap`.
- `./pdfread`: `TestBilevelExhaustedBudget`.

**Limits of evidence:** The overflow correction hardens the public Go budget
API; no web-reachable int64-scale charge exploit was demonstrated. Nil budgets
omit task accounting. Overflow remains sticky even when the configured cap is
MaxInt64. Ordinary quota errors must be retained by the caller: Err reports
cancellation and overflow, not ordinary over-limit charges. Geometry/font
charges do not poll cancellation themselves; callers poll between batches.

## RES-08 — PDF rendering and retained objects

**Source:** `pdfread/document.go`, `pdfrender/render.go`,
`pdfform/appearance.go`, `pdffont/type1.go`; Document object-stream cache;
Renderer.RenderPage; appearance/font interpretation.

**Input:** Compressed object streams, fonts, form appearances and repeated
paints. **Invariant:** Bound decoded retained caches, render work and font
interpretation; interruption stops rendering.

**Regression evidence:**

- `./pdfread`: `TestSec3ObjStmOversizedNotRetained`.
- `./pdfread`: `TestSec3ObjStmCacheBounded`.
- `./pdfrender`: `TestSec3FontCacheBytes`.
- `./pdfrender`: `TestSec3RenderStopsPromptly`.
- `./pdfrender`: `TestSec3PaintBudget`.
- `./pdfform`: `TestSec4AppearanceCacheBounded`.
- `./pdffont`: `TestType1Limits`.

**Limits of evidence:** Heap and latency assertions include tolerance and can
be affected by loaded machines; no encrypted-PDF cryptanalysis is part of this
review.

## RES-09 — Font expansion and outlines

**Source:** `gfx/text/woff/woff.go`, `gfx/text/sfnt/sfnt.go`,
`gfx/text/otcolor/colr.go`; WOFF decode; sfnt.Parse; glyph and COLR traversal.

**Input:** Compressed webfonts, glyph programs and color-font graphs.
**Invariant:** Bound decompression work, glyph interpreter depth and graph
nodes; cancel font decode before further work.

**Regression evidence:**

- `./gfx/text/woff`: `TestWorkLimit`.
- `./gfx/text/woff`: `TestDecodeContextCancel`.
- `./gfx/text/woff`: `TestNeonWOFF2TransformedGlyfBudget`.
- `./gfx/text/sfnt`: `TestGlyfLimits`.
- `./gfx/text/sfnt`: `TestCharstringLimits`.
- `./gfx/text/otcolor`: `TestCOLRDepthLimit`.
- `./gfx/text/otcolor`: `TestCOLRNodeBudget`.

**Limits of evidence:** Tests sample formats and graph structures; engine must
reserve aggregate decode memory before invoking the font parser.

## RES-10 — SVG expansion and raster area

**Source:** `svg/api.go`, `svg/filter.go`, `svg/paint.go`; RenderDocument;
use/filter traversal.

**Input:** SVG use-reference cycles, masks, filters and huge canvases.
**Invariant:** Bound recursive references, total rendering work and raster
areas.

**Regression evidence:**

- `./svg`: `TestUseCycleAndBomb`.
- `./svg`: `TestUseExternalBomb`.
- `./svg`: `TestRenderDocumentAreaCap`.
- `./svg`: `TestSec4CSSFilterChainBounded`.
- `./svg`: `TestAnimationExponentialDAG`.

**Limits of evidence:** External resource authority is supplied by the engine;
SVG limits alone do not authorize any fetch.

## RES-11 — Reader and archive materialization

**Source:** `reader/tree.go`, `pagesave/mhtml.go`; Reader tree traversal;
ParseMHTML; Limits.

**Input:** Hostile article DOMs and multipart saved pages. **Invariant:** Bound
tree traversal and decoded archive parts/bytes, retaining useful partial
results within limits.

**Regression evidence:**

- `./reader`: `TestPathological`.
- `./reader`: `TestDeepDOM`.
- `./reader`: `TestMathAlttextBudget`.
- `./pagesave`: `TestParseLimits`.
- `./pagesave`: `TestMHTMLRoundTrip`.

**Limits of evidence:** Archive truncation can succeed with partial parts by
design. Filename authority is handled by the save path, not this memory
contract.

## RES-12 — Canvas temporary and retained buffers

**Source:** `canvas/context.go`, `webapi/canvas.go`; SetTempBudget; ImageData
bindings.

**Input:** Canvas dimensions, filters, shadows and ImageData allocation.
**Invariant:** Reserve temporary and retained pixel memory before allocation;
return temporary charges after draw and collected buffers after release.

**Regression evidence:**

- `./canvas`: `TestTempBudgetFilterAndShadow`.
- `./canvas`: `TestFilterOverMaxPixelsNoAllocation`.
- `./webapi`: `TestImageDataMemoryBudget`.
- `./webapi`: `TestImageDataBudgetGCRelease`.
- `./webapi`: `TestCanvasNormalBudgetUnaffected`.
- `./webapi`: `TestImageDataWorkerSharedBudget`.

**Limits of evidence:** GC release is eventual. Canvas budget tests do not
establish origin-clean provenance, which is an authority contract.

## RES-13 — WebGL work and context lifecycle

**Source:** `webgl/budget.go`, `webgl/context.go`; Page.ReleaseAll;
Context.charge; draw deadlines.

**Input:** Buffer allocations, instanced draws, shaders and context churn.
**Invariant:** Bound context/page allocations and draw amplification; context
loss frees scratch and charges; closed pages reject new contexts.

**Regression evidence:**

- `./webgl`: `TestSecInstancedIndexAmplification`.
- `./webgl`: `TestSecLossFreesMachinesAndScratch`.
- `./webgl`: `TestSecPageReleaseAll`.
- `./webgl`: `TestSecZeroInstanceIndexScan`.

**Limits of evidence:** Software tests do not prove GPU helper sandboxing or
real-driver behavior. GPU paths additionally cross the sandboxed helper
boundary.

## RES-14 — Media container amplification

**Source:** `media/container/mp4/table.go`, `media/container/webm/block.go`;
MP4 sample tables; WebM block decoding.

**Input:** Sample counts, codec-private bytes and compressed/laced blocks.
**Invariant:** Reject or bound metadata-to-sample and decompression
amplification before retaining unbounded data.

**Regression evidence:**

- `./media/container/mp4`: `TestZeroSizeDefaultSamplesBounded`.
- `./media/container/mp4`: `TestSecMP4EmptyEditOverflow`.
- `./media/container/webm`: `TestTrackEntryPrivateBombBounded`.
- `./media/container/webm`: `TestPrivateZlibChainBudget`.
- `./media/container/webm`: `TestLacedZlibBlockBounded`.

**Limits of evidence:** This is representative container coverage; audio/video
codec subpackages retain their own fuzz and size-limit suites.

## RES-15 — Media Source reservation lifetime

**Source:** `media/mse/budget.go`; SourceBuffer.PrepareAppend, CancelAppend,
Release; Budget.

**Input:** Queued MSE appends and retained coded samples. **Invariant:**
Reservations and coded frames share page/process budgets; cancellation and
repeated release must not refund a sibling allocation.

**Regression evidence:**

- `./media/mse`: `TestFrontierAppendReservationEdgesAndRelease`.
- `./media/mse`: `TestBudgetShared`.
- `./media/mse`: `TestBudgetAppendAmplification`.
- `./media/mse`: `TestSecMSEAbortSyncsBudgetCharge`.

**Limits of evidence:** SourceBuffer mutation is owner-goroutine work; global
budgets do not substitute for ownership discipline. GC cleanup is eventual.

## RES-16 — Media decode and audio binding budgets

**Source:** `webapi/webaudio_budget.go`, `media/pipeline/player.go`;
WebCodecs/ImageDecoder ownership; WebAudio reservations; pipeline.Close.

**Input:** Decode requests, copied audio curves and stalled output.
**Invariant:** Charge in-flight decode and retained audio data; cancellation
must preserve busy state until actual completion; close unblocks output.

**Regression evidence:**

- `./webapi`: `TestSecWebAPIImageDecoderAbortKeepsBusyWhileInFlight`.
- `./webapi`: `TestSecWebAPIImageDecoderChargesWCBudget`.
- `./webapi`: `TestSecWebAudioSetValueCurveCancelRefund`.
- `./media/pipeline`: `TestCloseUnblocksStuckAudioOutput`.

**Limits of evidence:** Hardware/OS codecs run in sandboxed helpers on
supported desktop platforms; those native isolation tests belong to the
separate helper frontier. Android codec process isolation is not an OS sandbox.

## RES-17 — RTC hierarchical resource lifetime

**Source:** `rtc/budget.go`, `rtc/sdp/sdp.go`; Budget.Charge, Release; SDP
parsing.

**Input:** Peer connections, packet queues, descriptions and data channels.
**Invariant:** Hierarchy rejects charges when any ancestor is full and returns
only owned units; bound descriptions and peer resource counts.

**Regression evidence:**

- `./rtc`: `TestBudgetHierarchy`.
- `./rtc`: `TestBudgetConcurrent`.
- `./rtc/sdp`: `TestParseLimits`.
- `./rtc/pc`: `TestSecBudgetEnforcementDataChannelsAndBuffered`.
- `./rtc/pc`: `TestSecBudgetEnforcementEncoderTracks`.
- `./rtc/ice`: `TestSecInboxByteCapAndMDNSBudgetRelease`.
- `./rtc/ice`: `TestCloseJoinsGoroutines`.

**Limits of evidence:** This contract concerns resource ownership and parser
bounds only, not cryptographic protocols or proxy authority; network tests need
loopback sockets.

## RES-18 — Engine aggregate memory and termination

**Source:** `engine/membudget.go`, `engine/imagebudget.go`,
`engine/preloadbudget.go`; Page.StopOutOfMemory; image budgets; preload
budgets.

**Input:** Combined document resources, background work and abandoned pages.
**Invariant:** Aggregate image/preload memory is bounded; memory termination
preempts queued work and interrupts layout.

**Regression evidence:**

- `./engine`: `TestStopOutOfMemoryPreemptsQueuedTasks`.
- `./engine`: `TestStopOutOfMemoryCutsLayout`.
- `./engine`: `TestImageBudgetPerImageCap`.
- `./engine`: `TestImageBudgetProcessWide`.
- `./engine`: `TestPreloadUnusedDropped`.
- `./engine`: `TestDocByteCapAtDequeue`.
- `./engine`: `TestWebFontDecodeChargedFirst`.

**Limits of evidence:** No per-tab OS sandbox exists. Memory governors and
cooperative cancellation cannot guarantee survival of a Go runtime fatal error
or every aggregate transient allocation.

## RES-19 — Script-visible queues and network retention

**Source:** `webapi/netbudget.go`; Window.schedule; netTicket.cancel, finish,
retry; netBudget.dropOwner.

**Input:** Fetch/WebSocket floods, unread bodies, queued work and encoded
chunks. **Invariant:** Bound queued and in-flight work and retained bodies;
retries/cancellation return reservations without losing accounting.

**Regression evidence:**

- `./webapi`: `TestNetConnectionFlood`.
- `./webapi`: `TestNetUnreadBodyFlood`.
- `./webapi`: `TestNetReservationRetry`.
- `./webapi`: `TestNetWebSocketSendLimit`.
- `./webapi`: `TestTimerStormBoundedPasses`.
- `./webapi`: `TestEncodedChunkBudget`.
- `./webapi`: `TestWorkerNameAndQueueBytes`.

**Limits of evidence:** These tests validate quota behavior, not origin/CORS
decisions; scheduler limits do not imply a process-wide goroutine hard limit.

## RES-20 — Engine filter cache release

**Source:** `engine/paintcache.go`; Filter cache reservation and close.

**Input:** Filter intermediates, cached paint surfaces and page close.
**Invariant:** Cache storage stays charged through lifetime and concurrent
close returns it safely.

**Regression evidence:**

- `./engine`: `TestFilterCacheChargedToPageBudget`.
- `./engine`: `TestFilterBudgetConcurrentCloseRace`.
- `./engine`: `TestTrimPaintCachesZeroNeedEvictsLayoutCache`.

**Limits of evidence:** Race-mode execution adds coverage for schedules but
cannot prove absence of all races; cache identity/invalidation also needs
rendering suites.

## RES-21 — JS, regexp and Wasm work budgets

**Source:** `js/runtime.go`, `js/memacct.go`, `js/regexp/regexp.go`,
`js/regexp/vm.go`, `wasm/store.go`, `wasm/interp.go`; Runtime memory/call-depth
settings; regexp execution limits; Store and interpreter budgets.

**Input:** Script compilation/execution, hostile regular expressions, Wasm
modules and host reentry. **Invariant:** Compilation and runtime allocations
stay charged; recursion, regexp steps/backtracking and Wasm store memory/host
reentry are bounded, with interruption and eventual memory release.

**Regression evidence:**

- `./js`: `TestCompileMemoryCharged`.
- `./js`: `TestStraightLineLiteralsStopAtLimit`.
- `./js`: `TestMaxCallDepthSetting`.
- `./js/regexp`: `TestStepLimit`.
- `./js/regexp`: `TestInterrupt`.
- `./js/regexp`: `TestBacktrackStackLimit`.
- `./js/regexp`: `TestSecRegexpBackrefStepBudget`.
- `./wasm`: `TestStoreMemoryCap`.
- `./wasm`: `TestHostReentryBounded`.
- `./wasm`: `TestMemoryReleasedByGC`.
- `./wasm`: `TestSecValidatorStackBounded`.
- `./wasm`: `TestSecBrNullBrCastInterruptible`.

**Limits of evidence:** These are availability contracts; cross-runtime object
and linear-memory authority belong to the execution frontier. Time limits are
cooperative, not strict latency bounds. Existing
`js.TestReviewInterruptLatency` failures recur for large normalization/case
conversion, escape/URI encoding and regexp-literal parsing: whole-string
conversion/scanning includes unpolled regions before or between interrupt
checks (`js/jsstring.go`, `js/builtins_string.go`, `js/realm.go`,
`js/syntax/lexer.go`). Host load affects the delay, but these are unresolved
coverage gaps in unchanged code. This known failing latency test remains in the
full suite, not in the passing core selection. Memory release tests depend on
GC. No general worker wall-clock deadline is implied.

## RES-22 — Transport body and decompression bounds

**Source:** `netload/decode.go`, `netload/stream.go`,
`internal/brotli/brotli.go`, `internal/brotli/reader.go`,
`internal/zstd/zstd.go`, `internal/zstd/reader.go`; decodeWhole and streaming
decode; Brotli Decode; Zstd DecodeOptions and NewReader.

**Input:** HTTP content encodings, compressed response bodies, cache hits and
data URLs. **Invariant:** Apply decoded-body ceilings, bounded encoding
layers/expansion ratios and decoder output/window bounds before retention;
cache/data/stream routes must enforce limits and cancellation too.

**Regression evidence:**

- `./netload`: `TestBrotliZstdContentEncoding`.
- `./netload`: `TestBrotliZstdBombs`.
- `./netload`: `TestSecNestedDecompressionBombAndBufferCeiling`.
- `./netload`: `TestSecDecodeWholeRespectsBufferedCeiling`.
- `./netload`: `TestFetchStreamLimits`.
- `./netload`: `TestCacheHitsRespectBodyLimit`.
- `./netload`: `TestDataBodyStopsAtLimit`.
- `./netload`: `TestDataBodyCancelled`.
- `./internal/brotli`: `FuzzDecodeLimit`.
- `./internal/zstd`: `TestReaderLimits`.
- `./internal/zstd`: `FuzzDecodeLimits`.

**Limits of evidence:** The Fuzz selectors run checked-in/default seed cases in
core mode; they are not timed fuzz campaigns or exhaustive compressed-stream
coverage. Network fixture tests use local listeners. Header-size/protocol
correctness and fetch authority remain separate contracts.

## RES-23 — Audio/video parser and decoder bounds

**Source:** `media/codec/audio/flac/flac.go`,
`media/codec/audio/g711/codec.go`, `media/codec/video/vp8/decoder.go`,
`media/codec/video/h264/validate.go`, `media/codec/video/h264/limits.go`;
FLAC/G711 Decode; VP8 Decoder; H264 Validator.Parse and Limits.

**Input:** Oversized coded samples, malformed frames, hostile dimensions and
sequences of access units. **Invariant:** Reject oversized samples and
dimensions before unbounded decode/storage; stateful frame/access-unit parsing
remains bounded across malformed sequences.

**Regression evidence:**

- `./media/codec/audio/flac`: `TestSecFLACDecodeRejectsOversizeSample`.
- `./media/codec/audio/flac`: `FuzzDecodeFrame`.
- `./media/codec/audio/g711`: `TestSecG711DecodeRejectsOversizeSample`.
- `./media/codec/video/vp8`: `TestLimits`.
- `./media/codec/video/vp8`: `FuzzDecodeSequence`.
- `./media/codec/video/h264`: `TestLimitsAndRejections`.
- `./media/codec/video/h264`: `FuzzH264Validate`.

**Limits of evidence:** Representative pure-Go codec coverage does not claim
every supported codec has identical limits or error behavior. Fuzz selectors
execute seed corpora only. H264 validation checks data before native dispatch;
it does not exercise OS codecs/drivers or establish helper sandbox enforcement.

## Changes and execution evidence

This change adds `TestFrontierImageLimitEdges`,
`TestFrontierAppendReservationEdgesAndRelease`, and four PDF tests:
`TestFrontierBudgetChargeBoundaries`, `TestFrontierBudgetConcurrentCharges`,
`TestFrontierBudgetCancellationSticky`, and
`TestFrontierBudgetMaxInt64OverflowSticky`. Other named tests predate this
change. The PDF fix rejects negative cumulative charges and saturates counters
on integer overflow instead of allowing an exhausted counter to wrap. This is
public API defensive hardening, not a demonstrated browser exploit.

Validation on Linux/amd64: all six new tests passed, and complete suites for
`./pdfread ./pdfrender ./imagecodec ./media/mse` passed. The PDF parser and
renderer suites passed again after adding the MaxInt64 sticky-overflow
regression. An overlay restoring `pdfread/budget.go` to its previous version
made `TestFrontierBudgetChargeBoundaries` fail for all five counters
(negative-charge acceptance or overflow), confirming the new regression detects
the previous implementation. Broader catalog execution is recorded by the
central runner. The catalog intentionally distinguishes a test reference from a
passing execution: platform, native helper, race, fuzz and whole-repository
runs require their own recorded results. Future changes should update both
their contract selectors and the matching source paths; deleting a referenced
test must fail the catalog check rather than silently reducing coverage.

RES-21–RES-23 add existing test references only. Their declarations and source
paths were checked during catalog extension; this extension did not rerun them.
The central runner records their execution separately.
