# Defensive security audit after v0.3.0

Date: 2026-12-27. Reviewer: OpenAI Codex. Baseline: `v0.3.0`.
Reviewed head: `e72e3d4c43bf0b8950dd94418e1565e1369ce213` (after v0.4.0).
Host: Linux/amd64, Go 1.27.5, production checks with `CGO_ENABLED=0`.
The focused race run enabled cgo for Go's race instrumentation only.

This is a risk-based delta audit of the 910 changed files (60,358 additions,
3,011 deletions), supported by the existing security-contract suite. It is
not a line-by-line review of all 910 files, a new assessment of every
guideline subcheck, or certification of the browser. The prior 80-ID status
counts are not rescored by this review.

## Findings and disposition

No new exploitable vulnerability was confirmed in the reviewed boundaries.
That conclusion is limited by the tests and source review below; it does not
close the existing partial items in [security-status.md](security-status.md).

1. **Security evidence omitted new routes. Addressed.** The previous
   288-test core register did not select the new WebDriver entry point,
   root-filter/CT integration checks, or SVG object policy probes. Added
   three independent end-to-end SVG tests and registered them under AUTH-04,
   existing WebDriver boundary tests under EXEC-06, and root-filter/CT
   integration tests under AUTH-15. The core suite now selects 299 tests
   in 58 packages, with the three native tests counted separately.
2. **Security documentation lagged the release. Clarified.** The v0.3 status
   table still describes unsigned desktop checksums and no user notification
   channel. Current code fetches signed release notices, validates bounded
   metadata and expiry/monotonic state, and can match a user-selected file
   against signed metadata. It does not download or install executable
   updates. Added a current-scope note to the status document. Also corrected
   the unsafe-value description: pointer-bearing values are not retagged,
   but numeric comparison can safely retag a nil-reference Number as Bool.
3. **iOS native decode increases in-process exposure. Accepted limitation,
   not closed by this audit.** `ios/shell/Sources/MediaService.swift` invokes
   VideoToolbox inside the app. It bounds dimensions, message lengths,
   decoder count and abandoned service workers, copies compressed bytes
   before native retention, and validates pixel-plane strides before packing.
   A native crash is fatal and a hung native call cannot be killed separately.
   Go-side validation and the desktop helper sandbox do not establish iOS
   native containment. The owner-approved exception is documented in
   `CLAUDE.md`; no iOS runtime validation was available here.

No production behavior was changed as part of this audit.

## Reviewed boundaries

| Area | Source review and observed defenses | Evidence and limits |
|---|---|---|
| WebDriver | `internal/webdriver/server.go`, `session.go`, `actions.go`, `cmd/browser/webdriver.go`: random loopback port and capability path; exact Host check; browser-originated request rejection; bounded bodies/windows/viewports; separate in-memory profile; visible automation indicator | Driver tests, clone/error tests and focused race run. No remote deployment or browser/proxy compatibility claim. |
| Inspector | `engine/internalchannel.go`, `inspectdebugreload.go`, `inspectedit.go`, `inspectstorageedit.go`, `inspectvalues.go`, `inspectmap.go`, `inspectnetworkresponse.go`, `inspectnetworkhar.go`, `agent/netobs.go`, `agent/recorder.go`: trusted internal-page channel, generation/epoch checks, detached bounded snapshots, no automatic source-map fetch, escaped response text and bounded formatting | Existing inspector, stale-document and recorder tests; focused race run. This does not exhaust every action interleaving or custom InspectTarget implementation. |
| Embedded SVG | `engine/frames.go`, `doc.go`, `csp.go`, `webapi_glue.go`: object response type checks, object-src override, response CSP, sandbox origin assignment and local-scheme inheritance | New positive-control and denial probes below, plus existing embedded SVG tests. |
| Certificate controls | `netload/rootfilter.go`, `http.go`, `resolver.go`, `websocket.go`, `trust.go`, `profile/rootfilter.go`, `ct.go`: root selection subtracts from ordinary validation; connection/session invalidation; cache bypass when chain provenance is unavailable; isolated CT policy and consent-controlled refresh | Root-filter HTTP/WebSocket/ECH, CT integration, profile and race tests. This reviews policy integration and functional correctness, not cryptographic primitives or mathematical security. |
| Release notices | `netload/release.go`, `profile/releases.go`, `internal/updates/manifest.go`: fixed bounded fetches without cookies/cache/page auth, fresh connections, validated metadata, persisted revision state, private-profile exclusion, no executable installation | Release transport/state/private-profile tests and full updates package. Publisher operations, signing-key custody and installed release artifacts were not audited. |
| JavaScript | `js/value.go`, `object.go`, `weak.go`, `vm_fill.go`, `vm_fold.go`, `vm_inline*.go`, `vm_update.go`, `array_concat.go`, `vm_join.go`: typed pointer constructors and guarded reads; fast-path guards before writes; fallback for observable operations; bounded recognition and interrupt polling | Existing GC/value/optimizer tests, checkptr run and two bounded fuzz campaigns. Not an exhaustive proof of unsafe code or optimizer correctness. |
| Discard/session state | `engine/discard.go`, `ui/discard_controls.go`, `profile/sessionstate.go`, `session_limits.go`: state bound to the exact nonredirecting traversal; private/opaque restrictions; protected-input checks; JSON shape and aggregate limits | Discard/session tests in the delta and broad suites. |
| Native media and fonts | iOS service and Go remote decoder changes; font collection sharing and shaping-cache changes | Go test coverage and Linux helper escape probes. No physical iOS/Android device, macOS/Windows runtime, real video playback or real GPU shader workload was exercised. |

The new SVG probes are in `engine/security_post03_test.go`:

- `TestPost03SVGObjectCSPBoundary`: a same-origin SVG executes in the allowed
  control; object-src/default-src denial prevents both network contact and
  execution even when frame-src permits loading.
- `TestPost03SVGObjectOpaqueSandbox`: a response sandbox with allow-scripts
  runs the child with an opaque origin while both directions of document
  access are denied.
- `TestPost03SVGObjectLocalCSPInheritance`: a data SVG really loads as an SVG
  document, retains the creator's CSP and cannot execute under script-src none.

## Validation

Raw logs and JSON reports for this run are under
`/tmp/browser-audit-post03/`; broad build/vet/test logs use
`/tmp/browser-audit-{build,vet,test}.log`. These temporary artifacts are not
part of the repository and may not survive this workspace.

| Check | Result |
|---|---|
| `go build ./...` and `go vet ./...` | Both completed without diagnostics. |
| `go test ./...` | Not a clean whole-repository pass: engine exceeded the default cumulative ten-minute package timeout, with `TestNumberEditingReportValidity` running for less than a second when the alarm fired. Its isolated uncached rerun passed in 0.551 seconds; this does not establish a hang in that test. The complete JS package passed in 132.633 seconds. |
| Original core contract runner | Passed all 288 selected tests in 57 packages; three native tests explicitly excluded. |
| Expanded core contract runner | Passed all 299 selected tests in 58 packages, without skipped required subtests; three native tests explicitly excluded. |
| Linux native contract runner | Passed all three required tests, without skipped required subtests. GPU probes and helper launch passed both full namespace and Landlock modes. Media helper reported `userns+mountns+pidns+netns+ipcns+utsns+landlock9+nnp+nocaps+seccomp`, backends `[vaapi fake]`. These results do not prove real driver decoding. |
| Delta package checks | Passed selected WebDriver, profile, recorder, network, engine and UI tests with `-count=1`. The initial selection matched no updates-package tests; that package was then run in full and passed. |
| New SVG probes | All three passed, including their positive controls. |
| Race checks | Passed selected inspector/release/CT/root/driver tests in `agent`, `profile`, `internal/webdriver` with `CGO_ENABLED=1`, `-race`, `-count=1`. |
| Pointer checks | Passed selected compact-value, lazy-slot, weak-reference, fill/update, inline/numeric and debugger tests in `js` with `-gcflags=all=-d=checkptr=2`, `-count=1`. |
| Fast-path invariant fuzzing | `FuzzFastPathInvariants`, 90 seconds, two workers: passed 61,303 executions. |
| Generated-program fuzzing | `FuzzGeneratedProgram`, 90 seconds, two workers: passed 25,692 executions. |
| Dependency scan | govulncheck v1.11.0, source/symbol mode on linux/amd64, windows/amd64 and darwin/amd64: all exited successfully with no reported reachable findings. Database timestamp served: `2026-12-16T21:59:06Z`. This is not evidence about advisories absent from that database. |

Reproduce the core/native checks with `go run ./cmd/securitycheck -report
/tmp/core.json` and `go run ./cmd/securitycheck -suite native -report
/tmp/native.json`. Run the new probes with `go test ./engine -run
'^TestPost03' -count=1`. The native suite requires the host setup described
in [the frontier validation record](frontier/security-frontier-validation.md).

Additional commands used:

```sh
go test ./...
go test ./engine -run '^TestPost03' -count=1 -timeout=90s
go test ./internal/updates -count=1
CGO_ENABLED=1 go test -race ./agent ./profile ./internal/webdriver -run 'Test(Inspect|Release|CT|Driver|WebDriver|Root)' -count=1 -timeout=5m
go test ./js -gcflags=all=-d=checkptr=2 -run 'Test(CompactValue|LazySlotIdentity|Weak|DenseFill|ComputedUpdate|Inline|Numeric|Debug)' -count=1 -timeout=3m
go test ./js -run '^$' -fuzz '^FuzzFastPathInvariants$' -fuzztime=90s -parallel=2
go test ./js -run '^$' -fuzz '^FuzzGeneratedProgram$' -fuzztime=90s -parallel=2
```

## Remaining limits

Pages, frames and the main engine still share an unsandboxed address space.
Helper confinement protects the browser from the exercised helper operations;
it does not isolate tabs from each other. Cooperative cancellation and global
memory/queue budgets remain separate availability concerns, including the
previously documented interrupt-latency gaps in RES-21. The new in-process iOS
decoder boundary requires device testing. Full cross-platform runtime and
packaging verification, long fuzz campaigns and continuous advisory monitoring
remain outstanding. None of those limitations is closed by passing the finite
checks above.
