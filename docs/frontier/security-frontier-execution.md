# Execution and privileged bridges security frontier

Web content intentionally shares the browser process; there is no per-tab OS
sandbox. GPU acceleration and hardware/OS video codecs have separate sandboxed
helpers. These are different boundaries. P1 denotes potential native execution,
P2 cross-site or privileged data access, and P3 process availability. Labels
rank the consequence of a broken invariant, not a claim of an exploitable bug.

## EXEC-01 — Native entry points and interpreter architecture (P1)

Attacker input: JavaScript, Wasm, shaders, and media bytes. JS executes
bytecode and Wasm executes register IR, without JIT or executable memory.
Browser-native entry points must stay within the reviewed platform surface.
`platform/helper` owns process launching; its production spawn paths start the
same executable. Its escape probes intentionally attempt forbidden external
execution after confinement. `cmd/browser/ios.go` is the sole cgo exception,
for shell lifecycle entry points. `purego` imports belong only in
`platform/darwin` on macOS and in `platform/vaapi` and `platform/gpu/gles` on
Linux. Build constraints must exclude iOS and Android respectively.

`TestExecutionFrontierArchitecture` in `cmd/browser` scans production Go source
on every platform, regardless of build tags, for new FFI/import/process entry
points and interpreter dependencies. It resolves import aliases and checks
selector references, including references assigned to variables. Explicit
developer harness exceptions permit reference-browser and test-command
launching; the scan also walks the union of all platform source import graphs
to ensure those tools are not transitively linked by the browser. Existing
`TestNoCgoOutsideIOS` and `TestIOSDepsClean` cover the iOS exception.

The repository-wide admission inventory is
[`security-unsafe.json`](security-unsafe.json): exact production Go files that
import `unsafe`, collected with the Go AST across all build tags. The
architecture guard rejects new imports anywhere and stale entries after an
import or file is removed. This is an admission-review list, not a safety audit
or a declaration that all listed uses are correct. It includes engine, webapi,
media and other nonparser code, including `media/codec/video/yuv_impl.go`,
`media/codec/video/hw/isolate.go`, `media/codec/video/hw/remote/server.go`,
`dom/budget.go`, and `internal/scratch/scratch.go`. Narrower parser and
interpreter restrictions apply in addition to this inventory; admission alone
cannot override them.

The JS unsafe inventory includes `js/string_search.go` for read-only search
views and cached search buffers. `js/jsstring.go` aliases immutable string
and UTF-16 backing storage; `js/vm_ops.go` hashes pointer identity for an
inline cache; `js/memacct.go`, `js/object.go`, `js/atomics.go` inspect storage
identity and size for accounting; `js/builtins_json.go`,
`js/builtins_regexp.go`, and `js/codecache.go` use size accounting.
`js/value.go` stores a value's pointer untyped next to its kind: every
read checks the kind before converting the pointer back. Runtime values use
typed constructors there; heap accounting can reconstruct a read-only copy
from reflected Value fields. Reference-bearing kinds are never changed in
place. The VM's numeric comparison fast path can change a Number into a Bool
in place; both kinds have a nil reference.
`internal/sharedmem` contains the shared atomic backing store. Wasm source
imports no unsafe. Parser-root imports are checked too (HTML, CSS, XML, images,
PDF, fonts, network and URL codecs). The exact nonparsing exceptions are
`css/scoping.go` (pointer identity), `gfx/text/shapecache.go` (size
accounting), and `netload/locale_windows.go` (OS locale ABI). Platform unsafe
includes native ABI structures, mmap buffers, syscalls and OS UI/capture
integration.

Limitations: a source tripwire cannot prove the absence of all native
execution, external dependency behavior, assembly, unsafe misuse within allowed
files, or security of system frameworks. In particular it does not semantically
prove that an allowed platform call cannot allocate executable memory; no-JIT
is an architecture claim supported by the current interpreter implementation,
not a complete executable-memory prohibition. Native desktop UI/capture is
in-process. Changing an allowlist requires substantive review, not merely
updating a test.

## EXEC-02 — Shared atomic memory bounds (P1)

Attacker input: JS Atomics and Wasm atomic offsets, widths and memory growth.
`internal/sharedmem/sharedmem.go`: `Buffer.valid`, `Load`, `Store`, `RMW`,
`CompareExchange`, and `GrowTo` must not access outside the published length;
misaligned/unsupported operations must be inert. Allocation is aligned and
rounded up for subword atomic operations, while reserved growth bytes stay
unpublished and zero until growth.

`TestSharedMemoryAccessFrontier` exhausts short live lengths, final partial
words, supported/unsupported widths, aligned/misaligned offsets and integer
extremes. It verifies invalid operations neither disclose nor modify live or
reserved bytes, and valid writes preserve neighbors. `TestAtomicsConcurrent`
covers concurrent atomic updates. This does not prove all JS caller validation
or arbitrary unsynchronized non-atomic shared-memory behavior safe.

## EXEC-03 — Wasm instance and host-call ownership (P2)

Attacker input: valid modules sharing imports, tail calls and reentrant host
functions. Interpreter operations must use the current instance's memory and
store-owned references, preserve bounds after growth, and reject foreign store
objects. Code: `wasm/interp.go`, `wasm/store.go`, `wasm/extern.go` and call/IR
paths. Exact regressions: `TestCrossInstanceTailCallMemory`,
`TestCrossInstanceTailCallSharedGrowth`, `TestAliasedMemoryGrowRefreshesView`,
`TestSecCrossStoreGCIsolation`, `TestCrossStoreGlobalImport` in `wasm`. These
are logical instance boundaries inside the shared process, not OS isolation.
Host functions remain trusted embedding code.

## EXEC-04 — Sandboxed native helpers and hostile replies (P1)

Attacker input: validated GPU commands/shaders, compressed media, and a
compromised native helper's replies. `platform/helper` owns spawn, invocation
validation, descriptor/handle inheritance and lockdown. Linux uses namespaces
where available, Landlock, no-new-privileges and seccomp; macOS uses Seatbelt;
Windows uses restricted tokens/AppContainer and jobs. GPU driver loading is in
`platform/gpu/gles`; media proxies and helper dispatch are in
`platform/mediahelper`. Native decoder failure must not silently enable an
in-process fallback. `BROWSER_MEDIA_HELPER=0` is an explicit unsafe developer
exception. Android's separate Java media process is a crash boundary, not the
same sandbox; iOS has no helper processes.

Core regressions: `platform/helper.TestParseFlags`, `TestReadyEnvelope`,
`TestSeccompDecisions` (Linux), `TestSeccompHardening` (Linux), and
`platform/mediahelper.TestDisableBackendsBlocksInProcessCodecs`. Linux
socket/shared-memory regressions in `platform/gpu/client`:
`TestForgedReplyFloodKillsHelper`, `TestDownloadAreaZeroedBetweenSites`,
`TestDownloadSoleOwnerAndIsolation`. Native integration regressions:
`platform/gpu/client.TestEscapeProbes` (Linux),
`platform/mediahelper.TestEscapeProbes` (Linux/macOS/Windows), and
`platform/helper.TestSpawnEcho` (Linux/Windows). Native tests can require
kernel features or drivers and must be reported separately when unavailable.

These probe names do not by themselves establish coverage with a real driver
loaded. The GPU client's `TestEscapeProbes` uses the fake GPU backend with real
process re-exec and OS restrictions. Linux media `TestEscapeProbes` uses a fake
backend when codec device nodes are absent; with nodes it selects production
policy and reports helper capabilities. Preserve the reported sandbox mode,
backend and device evidence alongside results. Passing fake-backend probes
establishes those tested OS restrictions, not native driver correctness or
sandbox behavior after every production driver initialization. IPC validation
is tracked independently under EXEC-09.

Limitations: no claim of per-tab confinement; reduced helper modes differ from
full mode. Source/import checks do not prove native library initialization
order, driver correctness, or actual confinement on an untested OS/device.

## EXEC-05 — Local MCP authority before body parsing (P2)

Attacker input: webpage requests to localhost, DNS rebinding Host values,
opaque Origin, and stolen/reused grant identifiers. `mcp/http.go`:
`ListenLoopback`, `hostOK`, `HTTPHandler.ServeHTTP`, grant/session management.
The transport is loopback-only, rejects unauthorized origins/hosts, requires
the token and binds approved authority to a grant, not a client display name.

New `TestHTTPRejectsBeforeReadingBody` proves denial precedes body reads and
session creation. `TestHTTPSecurity`, `TestHTTPGrantBinding`, and
`TestListenLoopback` cover allowed controls, header checks and grant binding.
Stdio and authenticated local clients are intentional privileged operators;
these checks are not a sandbox against malicious local software possessing the
token or user-approved authority.

## EXEC-06 — Automation and assistant authority (P2)

Attacker input: untrusted page text, forged tab identifiers, selectors,
navigation while approval is pending, and requested upload paths.
`agent/controller.go`: `run`, `checkScope`, `currentTab`, `checkNavURL` enforce
scope/tab/URL authority; `agent/untrusted.go:wrapUntrusted` labels page data;
`assistant/flow.go` and action approval paths bind approval to current targets.

Exact regressions: `agent.TestAttachedTabOwnership`, `TestReviewElevationOnce`,
`TestReadUploadsConfined`, `TestSRPrivilegedNetObserverNoCrossTabFallback`,
`TestSRPrivilegedSaveHTMLMasksPasswordValue`;
`assistant.TestSecApprovalTargetChanges`, `TestSecUntrustedReadOnlyAsks`,
`TestSecPasswordSelectorOracle`, `TestSecSecretHeaderRedaction`. Text
delimiters cannot prevent prompt injection. Code must enforce authorization
even when page instructions influence an action. Explicitly granted
evaluate/upload scopes confer real authority.

## EXEC-07 — Download and file-write destinations (P1)

Attacker input: Content-Disposition names, URLs, executable bytes, and resumed
partial files. `download/target.go`: `prepareDir`, `prepareTarget`,
`openPartial`, `finishFile`; `download/job.go:finishClaimed`; filename, danger
and no-follow/no-replace platform helpers. Remote names must not choose
protected destinations or overwrite unrelated files; dangerous content retains
its warning and web provenance before completion.

Exact regressions: `download.TestReviewPersistBypassesProtectedDirs`,
`TestReviewProtectedDirSymlinkAndMkdir`,
`TestSRPrivilegedWarnInsecureDoesNotHideDangerous`,
`TestSRPrivilegedMarkFromWebBeforeComplete`. This covers named regression
scenarios, not every filesystem race or platform's quarantine implementation. A
deliberately user-approved executable remains executable outside the browser.

## EXEC-08 — Browser chrome stays authoritative (P2)

Attacker input: fullscreen content, changed origin/tab during dialogs, repeated
keys and page-driven navigation. `ui` file chooser, download, permission and
fullscreen callbacks must use current tab/origin and fresh user interaction.
Exact regressions: `TestSRPrivilegedFileChooserActiveTabOriginAndDelay`,
`TestSRPrivilegedDownloadPromptDelayOriginAndNav`,
`TestSRPrivilegedPermissionPromptExitsFullscreen`,
`TestSRPrivilegedDownloadPromptDismissedOnOriginlessNav` in `ui`. These are
programmatic UI regressions, not visual phishing immunity or a native
window-manager security boundary.

## EXEC-09 — Hostile media and GPU IPC validation (P1)

Attacker input: a compromised helper's reply bytes, token values, shared-memory
frame descriptors, surface dimensions, and stalled transport operations. Code:
`media/codec/video/hw/remote/{client,proto,server,transport,arena}.go` and
`platform/gpu/proto/proto.go`. The browser must independently validate replies;
native sandboxing does not make helper output trusted. Bounds/alignment and
ownership failures can affect native memory or cross-context data (P1/P2);
transport stalls can deny service (P3).

Media protocol regressions in `media/codec/video/hw/remote`:

- `TestHostileRepliesKillHelper`: rejects wrong message types, frames outside
  their channel, unbounded continuation frames, and trailing data; kills the
  offending fake helper.
- `TestUnknownTokenDropped`: an unrelated token cannot satisfy a pending probe.
- `TestSecRemoteReadFrameEnforcesMaxVideoPixels` and
  `TestSecRemoteReadSurfaceFramesEnforcesMaxVideoPixels`: dimensions
  individually
  within limits still cannot exceed the total pixel cap.
- `TestMisaligned10BitFrameSingleRelease`: rejects misaligned shared 10-bit
  storage and sends exactly one release for the arena offset.
- `TestWatchdogInterruptsNoDeadlineTransport`,
  `TestWatchdogInterruptsContendedSendMutex`, `TestBlockedOneWayPresentBounded`,
  `TestBlockedOneWayReleaseBounded`, and
  `TestWithheldReplyOverStreamConnHitsDeadline`: deadlines cover blocked writes,
  lock contention, one-way notifications, and missing replies, not only reads.
- `FuzzReplies` and `FuzzServer`: replay built-in seed corpus (plus any saved
  corpus present) in the core suite. Reply seeds assert accepted frame and
  encoded-payload ranges. Server seeds exercise malformed requests over an
  in-memory transport with real protocol and client logic and a fake backend.

GPU protocol regressions in `platform/gpu/proto`: `TestDecoderMalformed`
rejects bad message lengths, truncated operands and unknown opcodes;
`TestRefValid` checks shared-memory range arithmetic including overflow;
`FuzzParseReply` replays the built-in reply seed and any saved corpus to catch
parser panics. The latter is a no-panic check, not an assertion that every
malformed semantic reply is rejected (client token/isolation checks are
EXEC-04).

These deterministic tests run without native hardware or helper confinement.
Seed replay is finite regression evidence, not a timed mutation fuzz campaign.
The server fuzz target checks processing after hostile input but also allows
transport closure; it does not prove service availability after every payload.
Real driver integration and OS confinement remain separate native evidence.

## Evidence and remaining work

The new regressions add architectural drift detection, exhaustive short atomic
buffer boundary coverage, and pre-authentication body-read ordering. They do
not establish absence of vulnerabilities. The companion frontier manifest
selects exact existing and new tests; native helper escape probes must be run
and retained separately for each supported OS and acceleration configuration.
Budget/interrupt and parser boundaries are documented in the other frontier
reviews. In a shared process, an uncontained runtime fatal error or native
memory corruption can affect all tabs and the profile.
