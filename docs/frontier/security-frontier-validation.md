# Frontier validation — 2026-12-26

This record predates the platform and string search additions. The current
inventory also covers macOS clipboard images, Windows network cost, and
JavaScript string search.

Scope: the [48-contract register](security-frontier.md), its 291 unique test
references, and the 114-file production `unsafe` inventory. Host: Linux/amd64,
Go 1.27.5. This record distinguishes executable results from references and
from evidence still requiring another OS, device or workload.

## Completed checks

| Check | Result and scope |
|---|---|
| `go run ./cmd/securitycheck -check` | All 48 contracts' source/test references valid. Validation alone is not test execution. |
| `go run ./cmd/securitycheck -report …` | 288 required core tests passed across 57 packages; no selected test/subtest skipped. Three native tests explicitly excluded from this run. Saved fuzz seeds included, not a random fuzz campaign. |
| `go run ./cmd/securitycheck -suite native -report …` | All three selected native tests passed on Linux/amd64, without skipped subtests. |
| `go build ./...` and `go vet ./...` | Passed again after the source was frozen, using bounded parallelism. |
| Repeated MSE tests | The full package passed 20 times normally and 10 times with the race detector after explicit buffer release and cleanup synchronization. |
| Cross-builds | Windows and macOS on amd64 and Android on arm64 built successfully. |
| Runner unit tests | Passed, including missing/renamed tests, skipped cases, malformed/oversized event streams, stale paths and invalid combined GOOS values. |
| Earlier core `-race` gate (before adding `TestIOSDepsClean`) | All 287 selected tests passed across 57 packages, without skipped required tests/subtests. Three native tests explicitly excluded. |
| Targeted `-race` tests | Passed for new PDF budget, shared-memory, CORS preflight, MSE reservation and MCP ordering tests, plus existing concurrent atomics. |
| Full changed parser suites | `pdfread`, `pdfrender`, `imagecodec`, and `media/mse` passed. |
| PDF before/after check | A Go overlay restoring the previous `pdfread/budget.go` made the new boundary regression fail for all five variable-charge counters. The corrected implementation passes, including exact-MaxInt64 overflow. |

The strengthened cookie test passed normally and with the race detector. It
requires both cookies on a same-site control request and neither cookie on each
of two observed cross-site requests.

## Native evidence limits

`platform/gpu/client.TestEscapeProbes` passed in full and Landlock-only modes,
using its fake GPU backend. `platform/helper.TestSpawnEcho` passed in both
modes. `platform/mediahelper.TestEscapeProbes` passed and reported
`userns+mountns+pidns+netns+ipcns+utsns+landlock9+nnp+nocaps+seccomp`, with
backend names `[vaapi fake]`. These results verify the exercised OS
restrictions and helper startup. Backend names alone do not prove complete
real-device decode, shader compilation or driver coverage. There is no macOS,
Windows, Android or iOS runtime result in this record.

## Broader-suite observations

An initial whole-repository run overlapped the runner's last import change and
reported `could not import slices`; the frozen runner subsequently passed tests
and vet independently. The same run observed an unchanged DOM timing test,
`TestHostWorkStopsOnInterrupt`, return after 245.9 ms against a 200 ms
threshold. Its isolated rerun passed. The full engine suite also failed the
unchanged `TestCompAnimHiddenStopsDuringJSBlock` after observing one compositor
frame. The isolated test and a later uncached run of the full engine suite
both passed. No assertion was weakened or skipped. These results do not
establish a clean whole-repository pass.

The full JavaScript suite also failed `TestReviewInterruptLatency` and the
`TestReviewRecursion/group/long_chain_in_Function` case. The recursion case
passed an isolated rerun. Interrupt-latency failures **recurred** in an
isolated run: some large string conversions and regexp-literal scans exceeded
the 100 ms limit plus the test watchdog allowance. These are existing
cooperative-polling gaps, not established regressions from this patch; no JS
production source was changed. RES-21 records the unpolled regions. The
watchdog's text saying work "only stopped by a later Interrupt" is stronger
than its observations: it discards the eventual result/error, so it does not
prove which interrupt was observed.

## Residual coverage

Passing examples do not prove absence of future vulnerabilities. The core suite
uses representative enforcement routes and finite seeds, not exhaustive state
or schedule exploration. The [detailed registers](security-frontier.md) retain
per-contract limitations. New CI configuration provides future core, race,
full-suite and bounded-fuzz runs; this local record is not a claim that those
GitHub jobs or required checks have already been activated.
