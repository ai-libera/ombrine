# Defensive security audit: v0.4.0 to v0.5.0

Date: 2026-12-28. Reviewer: OpenAI Codex.

- Baseline: `v0.4.0` (`06637ba89df0a9016debd41ccf4b2e8c0e0372c6`).
- Release: `v0.5.0` (`e06b5061018be77c4a9bb40c83daec658757dc82`).
- Validation checkout: `6ce0e56fa747e95f1b7e761bf0f0a285c369f280`.
  Compared with the release, this changes only the Wayland test harness
  and signed website release notices; the audited production code is unchanged.
- Delta: 805 files, 37,234 additions, 1,257 deletions; 211 changed
  non-test Go files. This is a risk-based review, not a line-by-line
  examination of the entire release.
- Host: Linux/amd64, Go 1.27.5. Normal tests used `CGO_ENABLED=0`;
  race tests enabled cgo for Go instrumentation.

## Result

No new exploitable vulnerability was confirmed in the reviewed boundaries.
No DevTools authentication bypass, web-to-browser action injection,
cross-document response-body disclosure, automatic source-map fetch, or
page-code execution during object expansion was confirmed. This is a
limited assessment supported by the checks below, not a security certification.

The audit identified one assurance gap: the executable security-contract
gate did not select the new DevTools or JSON-module tests. The follow-up
below adds that evidence. Production behavior was not changed.

## Follow-up: contract evidence added

**Medium-priority assurance gap, addressed in the manifest.** At the time
of the audit, the core runner passed 299 required tests in 58 packages,
but none of its references contained `Inspect`, `Debug` or `JSONModule`.
The focused suites passed separately, but a green core run did not directly
exercise the DevTools-specific actions or JSON import policy. This was a
coverage gap, not evidence of an exploitable boundary.

The follow-up adds 46 required regression tests and their production
source anchors to the existing contracts, without changing their IDs,
impact levels, invariants, platform exclusions or runner behavior:

| Contract | Added evidence |
| --- | --- |
| AUTH-02 | Document/commit binding, BFCache, reload ownership and dock transfer |
| AUTH-04 | Response provenance, inert response rendering, timing HAR, external-map no-fetch and generated-source binding, stylesheet CSP and JSON module fetch policy |
| AUTH-06 | Storage edit intent/staleness, atomic updates, IDB partition and committed-record reads |
| AUTH-16 | Trusted action channel, inert console text, JS-off evaluation refusal, profile isolation, source-map text sanitization, getter/proxy-free previews and slot-only conditions |
| RES-19 | Response eviction, console-detail lifetime, response/map limits and IDB preview limits |
| RES-21 | Debugger interruption/time limits and preview/bytecode retention bounds |

Reference validation and the revised expanded core gate passed: 345
required tests in 60 packages, with three native tests explicitly excluded.
The six affected contracts also select 95 tests in 11 packages for the
focused race run. Follow-up evidence is recorded below.

The audit recommended the following minimum evidence; the follow-up includes
these checks plus additional lifecycle, parser and storage coverage:

- `engine`: `TestInspectSourceActionBoundary`,
  `TestInspectDocumentBinding`, `TestInspectDocumentBindingAfterTabRestore`,
  `TestInspectBackBeforeRefresh`, `TestInspectNetworkScope`,
  `TestInspectNetworkViews`, `TestInspectReloadCannotOutliveInspector`,
  `TestInspectStorageEditBounds`, `TestInspectEditRulePolicy`.
- `agent`: `TestInspectResponseCapture`, `TestInspectConsoleDetailsLifetime`.
- `ui`: `TestUIInspectConsole`, `TestInspectDockMoveToTab`.
- `js`: `TestDebugPreviews`, `TestDebugConditionUsesSlotsOnly`,
  `TestDebugLiveTimeLimit`, `TestDebugLiveInterrupt`.
- `webapi`: `TestJSONModuleCSP`, `TestJSONModuleMIMEType`,
  `TestJSONModuleIntegrity`, `TestJSONModulePrefetchKeyedByType`.

The manifest checker validated these exact references. Parser fuzzing
remains separate from the contract gate: passing seed tests is not a
completed fuzz campaign.

## Reviewed boundaries

| Boundary | Code reviewed and conclusion | Evidence and limits |
| --- | --- | --- |
| Exposure and authorization | `ui/inspect.go`, `ui/inspect_dock.go`, `engine/policy.go`, `engine/internalchannel.go`, `engine/inspectpage.go`: DevTools is an in-process internal page, not a new remote listener. Script is disabled; web-initiated navigation/framing is refused; actions require the internal channel, user activation and input-delay checks. Target lookup checks the profile. | URL-action adversarial probe; existing source-action, internal-page and UI isolation tests. No claim about a compromised host process or a malicious custom embedder. |
| Navigation and lifecycle | `inspectpage.go`, `inspectdebugreload.go`, `inspectmove.go`, `inspectstorageedit.go`: page identity, document generation, commit/visit counters, revisions and debugger ownership constrain delayed results and commands. Reload definitions are limited to the exact nonredirecting reload and matching script identities. | Stale-document, BFCache, reload ownership and dock-transfer tests; selected race checks. Not an exhaustive exploration of every interleaving. |
| Network and secrets | `inspectnetwork*.go`, `agent/inspect.go`, `agent/netobs.go`, `agent/recorder.go`: response bytes require current top-document or committed-navigation provenance and same-origin HTTP(S) hops. No replay or URL-only authorization. Timing HAR uses an allowlist and placeholder URLs, omitting headers, bodies and cookies. | Response-scope/capture/eviction and HAR tests. Explicit Copy as cURL remains a privileged user action capable of including credentials, as already documented in 0.4; it was not introduced by this delta. |
| Untrusted rendering | `inspectpage.go`, `inspectnetworkresponse.go`, `inspectsource*.go`, `inspectvalues.go`: page strings are treated as escaped text, not trusted markup, executable scripts or privileged action names. Response formatting has byte, depth, line and page limits. | Existing HTML injection/control-character tests and adversarial parser probes. No external DevTools frontend or web UI framework is involved. |
| Object previews and debugger | `js/debug*.go`, `engine/inspectvalues.go`, `agentapi_eval.go`, `inspectdebugclock.go`: detached bounded data-slot previews avoid getters and proxies; native promise reactions avoid page-defined `then`. Pauses are developer-armed, expire and remain interruptible. Console evaluation checks the displayed document and respects the site's JS setting. | Preview, condition, pause/time-limit, sampler, bytecode and evaluation tests; selected race checks. This is not a proof of all interpreter behavior. |
| Source maps | `inspectmap*.go`, `inspectsources.go`: only captured generated scripts and embedded map sources are used. Map paths and external directives are display data; maps do not supply executable identities or trigger network/filesystem reads. Bytes, nesting, file and segment counts are limited. | Existing malformed-map and budget tests plus independent fuzzing. |
| Storage | `inspectstorage*.go`, `inspectidb*.go`, `profile/storage_inspect.go`, `profile/inspectidb.go`, `profile/idb/inspect.go`, `profile/idb/kv/inspect.go`, `webapi/idb_inspect.go`: the target resolves its own partition. Web Storage edits compare the previous value under a lock and cannot evict other origins. IDB previews use bounded committed records without a JS connection or native object deserialization. | Existing storage/IDB tests, code review and independent malformed-value fuzzing. Cold application metadata listing may open existing backends; selected-record inspection is separate. |
| JSON modules | `webapi/security.go`, `modulegraph.go`, `window.go`, `js/module.go`: the module cache distinguishes JSON and JS. Fetches use CORS, type-specific CSP including redirects, strict MIME checks and import-map integrity metadata. Unsupported service-worker JSON imports are refused. | JSON module policy, MIME, integrity, cache-type and worker tests. Cryptographic operations were considered only as established functional integrity checks. |
| JS optimizations and UI changes | `js/eval_access.go`, `vm_inline*.go`, `vm_update.go`, `vm_fill.go`, `memacct.go`: reviewed fast-path guards and fallback points, including refusal of cached-eval shortcuts when host compilation policy hooks exist. Reviewed security-dialog scaling changes as layout changes; authorization/activation rules were not replaced. | JS invariant fuzzing and existing policy tests. No exhaustive optimizer equivalence proof; no native security-dialog validation on Android/iOS/macOS/Windows. |

## Contract expansion validation

- Runner unit tests passed uncached.
- `go run ./cmd/securitycheck -check` validated all 48 contracts and the
  expanded exact-name references; it did not execute those tests.
- Revised expanded core gate: **PASS**, 345 required tests in 60 packages,
  with three native tests explicitly excluded. Evidence:
  `contracts-core.json`, `contracts-core.log` and
  `contracts-core-summary.log`.
- Revised affected-contract race gate: **PASS**, 95 required tests in
  11 packages, with no exclusions or skipped required tests/subtests,
  using `CGO_ENABLED=1 -race`. Evidence: `contracts-race.json`,
  `contracts-race.log` and `contracts-race-summary.log`. The ID selection
  was `AUTH-02`, `AUTH-04`, `AUTH-06`, `AUTH-16`, `RES-19` and `RES-21`;
  this was not a full-manifest race run.
- Independent review: Neon (High), through agy, returned YELLOW on the
  first candidate. It identified a source-map evidence mismatch:
  `TestInspectMapDisplayOnly` sanitizes display text but does not check
  external-map fetch policy. The revised candidate moves that check to
  AUTH-16, adds `TestInspectMapPastedBreakpoint` and `TestInspectInlineMap`
  under AUTH-04, and anchors the source-map and stylesheet-CSP enforcement
  files directly. The end-to-end map test asserts no extra HTTP requests
  and refuses breakpoints on unmapped original lines. Neon re-reviewed
  the revised candidate and returned **GREEN**, with no blocking issues,
  after verifying the final 345/95 execution evidence. Review model:
  `gemini-4-neon-high`, invoked through agy on 2026-12-28. Review receipts:
  `neon-review.json` and `neon-rereview.json` in the evidence directory.

## Initial audit validation

| Check | Result |
| --- | --- |
| Core security contracts | PASS: 299 required tests in 58 packages; three native tests explicitly excluded. Machine-readable evidence: `core.json`. |
| Inspector/preview/storage suites | PASS in `engine`, `agent`, `ui`, `profile`, `profile/idb`, `profile/idb/kv`, `js`, and `webapi`. Other profile subpackages selected no matching tests and are not counted as coverage. See `inspector-tests.log`. |
| UI inspector and full debugger test family | PASS: full `TestUIInspect*` and `TestDebug*` families; `ui-debug.log`. |
| JSON module and compilation-policy selection | PASS in `webapi`, `js` and `engine`; `module-policy.log`. |
| Focused engine/UI race checks | PASS: stale-document/action-boundary, network-scope, BFCache/reload ownership and dock-lifecycle selection with `CGO_ENABLED=1 -race`; `inspector-race.log`. The initial agent selector matched no tests; actual agent race coverage is supplied by the next run. |
| Recorder/debugger race checks | PASS: `TestInspect*`, `TestRecorder*` and `TestDebug*` with `CGO_ENABLED=1 -race`; `recorder-debug-race.log`. |
| Independent URL-action probe | PASS: `TestAudit05InspectorURLIsReadOnly`, ten action types supplied through the inspector's URL; no evaluation, clearing, debugger/profile/preview activation or storage/CSS editing occurred. `probes.log`. |
| Independent inspector fuzzing | PASS: 60-second campaign, two workers, 80,292 executions of `FuzzAudit05InspectorData` (source-map JSON, mapping segments and JSON/text response formatting); `inspector-fuzz.log`. |
| Independent IDB preview fuzzing | PASS: 60-second campaign, two workers, 99,017 executions of `FuzzAudit05IDBPreview`; `idb-fuzz.log`. |
| JS fast-path invariant fuzzing | PASS: 60-second campaign, two workers, 50,882 executions of the existing `FuzzFastPathInvariants`; `js-fastpath-fuzz.log`. |

Reproduce the core gate with:

```sh
go run ./cmd/securitycheck -report /tmp/core.json -log /tmp/core.log
```

The temporary independent probes and fuzz campaigns use
`/tmp/ombrine-audit-04-05/overlay.json`. For example:

```sh
go test -overlay /tmp/ombrine-audit-04-05/overlay.json ./engine \
  -run '^TestAudit05' -count=1 -timeout=90s
go test -overlay /tmp/ombrine-audit-04-05/overlay.json ./engine \
  -run '^$' -fuzz '^FuzzAudit05InspectorData$' -fuzztime=60s -parallel=2
go test -overlay /tmp/ombrine-audit-04-05/overlay.json ./webapi \
  -run '^$' -fuzz '^FuzzAudit05IDBPreview$' -fuzztime=60s -parallel=2
```

These are short bounded campaigns. Passing does not establish that all
inputs, races or resource-exhaustion strategies are safe.

Logs, temporary overlay tests and fuzz harnesses are in
`/tmp/ombrine-audit-04-05/`. The overlay adds test files virtually without
changing production code or adding permanent tests to the repository.
The initial inspector logs are `/tmp/ombrine-05-security-tests.log` and
`/tmp/ombrine-05-security-race.log`.

## Scope limits and residual risks

- This review covers the release source delta and selected executable
  boundaries. It does not certify shipped binary provenance, build hosts,
  signing-key custody, dependencies against a current advisory database,
  or the full browser security model.
- No new claim is made about renderer process isolation, native codec or
  driver containment, speculative-execution side channels, or physical
  device accessibility/security. The earlier iPad smoke test was functional
  validation of 0.5, not a DevTools security audit on iOS.
- DevTools intentionally has substantial authority after an explicit
  developer action: Console code executes with the inspected page's
  privileges, CSS changes may load ordinary page resources, and Web Storage
  edits can persist. Social engineering of a user into pasting code is
  outside the hostile-content-to-internal-channel tests.
- Source capture starts before DevTools opens when `Config.Inspect` is
  installed. It retains up to 2 MiB of source per top document, and the
  runtime can retain up to 512 KiB of bytecode/positions. These are bounded,
  documented costs rather than a newly confirmed vulnerability; multiple
  active tabs multiply them. A closed-tools state is not a zero-cost state.
- The full repository test suite and native sandbox suite were not rerun
  for this delta audit. Both the initial 299-test core run and expanded
  core gate explicitly exclude three native tests; exclusions are not
  counted as passes.
