# Tab isolation: one sandboxed process per tab

Status: **in progress, not used by the browser yet.** Decisions taken
2026-12-28. Until this ships, Ombrine runs all web content in one
process, as [security-model.md](security-model.md) describes.

Done so far (step 2, partly): the portable sandbox (`platform/sandbox`,
tested on Linux, macOS and Windows), the wire protocol, the frame
buffers, the broker, and a first remote page: `tabproc/host` starts a
sandboxed tab that runs `engine.Page` (`tabproc/tab`), loads documents
only through the broker with the browser's navigation token, sends its
frames through shared memory and its title, URL and loading state as
messages, and takes mouse, wheel and key input. Navigations started by the page (links,
forms, scripts) go through the broker with the starting document's
authority, never the browser's; a new top-level document revokes every
earlier document and frame of the tab, and a navigation overtaken by a
newer one commits nothing. Tested end to end on Linux. Not yet: the
crash page, revoking a frame's previous document on a frame
navigation, CORS/CORP/COEP in the broker, and anything of the UI.

## Goal

A code-execution bug in the engine (HTML, CSS, layout, JavaScript,
Wasm, image and font decoding) should give an attacker one sandboxed tab,
not the user's account, profile and every other tab. A crash should take
down one tab, not the browser.

Non-goals:

- Out-of-process iframes. A cross-site frame stays in its parent tab's
  process.
- Sandboxing the network stack. TLS, HTTP and the content blocker stay
  in the browser process (a later, separate step).
- iOS (see "Platforms").

## Decisions

1. **One process per tab.** We accept the limit that a compromised tab
   can act as any document it hosts, including cross-site frames.
   Isolation is between tabs, not between frames.
2. **No network in tab processes.** Every request goes through the
   browser process, which decides what the request may do from its own
   records, never from fields the tab sends.
3. **Sensitive things stay in the browser process**, behind gates:
   passwords and passkeys, internal pages, settings import and export,
   downloads, file access, automation (agent, MCP, WebDriver).
4. **GPU WebGL and hardware video run inside the sandboxed tab
   process**, instead of in separate GPU and media helpers.

## Processes

```
 browser process (trusted, unsandboxed)
 +- platform window, ui, tabs, prompts
 +- profile, vault, downloads, permissions, history
 +- netload: cookies, cache, HSTS, DoH, TLS, content blocker
 +- broker: one endpoint per tab process
 |     ^ socket + shared memory (frames, bodies)
 |     v
 tab process (sandboxed), one per tab
 +- engine.Page: html, css, style, layout, paint, js, wasm, decoders
 +- (only with the "gpu"/"media" policy) GPU driver, OS video codecs
```

- The tab process is our own executable started in a new `tab` role
  through `platform/sandbox`, the portable front of `platform/helper`
  (which already spawns and confines helper processes on Linux, macOS
  and Windows): the role asks for capabilities (fonts, GPU, video) and
  a minimum strength, and each system's backend turns them into its own
  rules, so `tabproc` has no per-system code.
- A tab's process belongs to one profile and one kind of window. Private
  windows, containers and profiles never share a tab process.
- **Cross-site navigation starts a new process.** The browser picks the
  process before the response is delivered. Same-site navigations stay
  in the process. A popup gets its own process; the existing restricted,
  asynchronous `WindowProxy` for other tabs (webapi/winproxy.go) carries
  `opener` and `postMessage` through the broker.
- A **spare process** is started ahead of time to hide start-up latency.
- A **process cap** (by RAM; small on phones) is the one exception to
  "one process per tab": past it, tabs of the same site and the same
  profile share a process. Never across profiles or private windows.
- **Crash:** the tab shows a "this tab crashed" page with Reload; other
  tabs keep running. Repeated crashes use `helper.Backoff`.
- **Hidden tabs** free their frame buffers as today (engine/framemem.go);
  discarded tabs end their process and keep the bounded `DiscardState`
  snapshot as today (ui/discard.go).

### Sandbox policy per process

Decision 4 widens the sandbox: a process that may load a GPU driver or
an OS codec must see the render node, the driver libraries and, on
macOS and Windows, more system services. The policy is chosen when the
process starts and cannot be widened later, so:

| Policy | Given to | Adds |
|---|---|---|
| `strict` | every tab by default | nothing: no files except fonts, no devices, no network |
| `gpu` | sites the user allowed to use the GPU for 3D | render node, EGL/GLES (Linux), D3D11 desktop access (Windows), Metal (macOS) |
| `media` | sites on the hardware video allowlist, or allowed by the user | VA-API / V4L2 devices (Linux), Media Foundation (Windows), VideoToolbox (macOS) |

Both permissions are known when the browser picks the process for a
navigation. Granting one on a page that is already open reloads it in a
new process. Most tabs therefore keep the `strict` sandbox and never map
a driver. (Proposed default; the alternative is one wider policy for
every tab.)

## Authority: what the browser checks

The browser keeps, for every tab process, its profile, window kind and
the list of documents it hosts. For each document: an id and generation,
its committed origin, its storage key (top-level site, origin; see
engine/storagekey.go), its ancestors and sandbox flags, and the
capabilities granted to it. The browser records these when it commits a
navigation; the tab cannot set them.

Every request from a tab names a document id. The browser checks that
the document lives in that process and is current, then acts with that
document's authority only. Handles are revoked on navigation, close and
crash; a late reply for an old generation is dropped.

Known limit (decision 1): the browser cannot tell a compromised tab's
own document from a cross-site frame in the same tab, so such a tab can
reach the storage, cookies and permissions of every frame it hosts. It
cannot reach other tabs, other profiles or documents it does not host.

### Network

- The tab sends "fetch URL for document N" with the page-level options
  (method, body, mode, credentials mode, destination, redirect mode,
  headers from the page).
- The browser builds the `netload.Request` itself: `Initiator` and
  `TopLevel` from the document record, the cookie partition, referrer
  policy, local-network and `file:` rules (netload/file.go: a nil
  `Initiator` means a browser navigation and must never come from a
  tab), CSP connect rules, HTTPS-Only and the blocker. It strips
  forbidden headers and bounds bodies and streams.
- CORS, CORP, COEP and opaque-response rules are applied **in the
  browser** before bytes reach the tab, so a compromised tab does not
  receive cross-origin data a correct engine would not see. This also
  covers service-worker responses.
- Navigations are started by the browser after a tab asks for one;
  the tab never commits a URL on its own.
- WebSocket, WebTransport, DNS prefetch, preconnect and WebRTC network
  traffic go through the broker the same way.

### Sensitive services stay in the browser

| Service | Rule |
|---|---|
| Passwords, passkeys | The vault is never in a tab. The browser shows the choices; on a user action it sends one password to one document, once. Once filled, the page can read it: the protection is against reading other credentials. |
| Internal pages (`about:`, settings, passwords, downloads) | Never in a web tab process. They run in the browser process or a separate trusted tab role, whatever URL a tab reports. Settings and password import/export run only there. |
| Downloads | Destination, overwrite and opening the file are browser decisions. |
| Uploads | The browser shows the file chooser and sends the selected bytes or a bounded read handle, never a path. |
| Clipboard, location, camera, microphone, screen, notifications | Permission and user activation checked in the browser for the document. |
| Agent, MCP, WebDriver | Authentication, scope and approvals stay in the browser; it sends bounded commands to one document. A tab can never invoke tools or reach other tabs. |
| Storage (localStorage, IndexedDB, Cache API, cookies via `document.cookie`) | Served by the browser for the document's storage key only. |

### Shared web features

These are shared between tabs today and must work across processes
before multi-process browsing ships:

- BroadcastChannel and Web Locks: one registry in the browser, keyed as
  today by namespace, origin and partition (webapi/messaging.go,
  webapi/locks.go).
- Blob URLs: the browser owns lifetime, revocation and who may resolve
  them (webapi/network_blob.go).
- Storage events and IndexedDB: the backend stays in the browser; the
  protocol carries connection, transaction and cursor handles,
  `versionchange` and `blocked`, and aborts on crash.
- Service workers: registrations and routing in the browser, keyed by
  profile and partition; the worker's script runs in a sandboxed process
  for its site.
- SharedWorker does not exist today; nothing to move.

## Frames and input

- The tab rasterises into a shared-memory arena it cannot resize
  (helper's sealed memfd, POSIX shm or section). Messages announce
  buffer, generation, size and damage; the browser checks every value
  (dimensions, stride, offsets, damage inside bounds) before reading.
- Buffers are double-buffered with an acknowledge, as the Android and
  iOS shells already do (android/PROTOCOL.md). Hidden tabs release the
  arena.
- Input: `platform.Event` gets a tagged wire form. IME carries
  composition, focus, surrounding text and caret state. Touch keeps its
  acknowledge (`TouchAck`).
- Accessibility: incremental tree updates with stable ids, bounded in
  size; actions are routed back by id (replaces the in-process mirror,
  engine/a11y.go).

## Protocol rules

- Versioned, tagged messages with length limits; one reader goroutine
  per direction, independent of both the ui goroutine and the page loop.
- Every message from a tab is untrusted input: validated, bounded, never
  able to panic or block the browser.
- No synchronous chains: the ui never waits on a tab while the tab waits
  on the ui. Dialogs, HTTP authentication and permission prompts are
  request/reply with ids and cancellation.
- Hot reads (cookies, storage, layout queries) are cached or batched in
  the tab, not one round trip each.

## Resources

Process-wide limits become browser-wide reservations: the decode
scheduler (engine/decodesched.go), network and WebSocket ceilings
(webapi/netbudget.go), the DOM total and the back/forward cache budget.
Without that, limits multiply by the number of processes.

The memory governor (ui/memgovernor.go) uses operating-system process
accounting (resident and private memory per tab process) as well as the
weight a tab reports, since a compromised tab can lie. It can end a
background tab's process outright. Each tab process gets its own
`GOMEMLIMIT`.

The back/forward cache keeps a live document only in its own process;
going back to a page in another process either reuses that process or
reloads.

## Keeping a single-process mode

The in-process engine stays: iOS, the text browser, headless runs,
tests, and systems where the sandbox is unavailable. The ui talks to a
tab through one interface with two implementations, local and remote.
The single-process mode keeps today's security level and says so.

## Platforms

| Platform | Tab sandbox |
|---|---|
| Linux | `platform/helper` full mode: namespaces, Landlock, seccomp, no network namespace access. Needs unprivileged user namespaces; without them, single-process mode (as for the GPU helper today). |
| macOS | Seatbelt deny-default profile; `gpu`/`media` policies add the Metal or VideoToolbox services. |
| Windows | Restricted token, low integrity, AppContainer without capabilities, job object. `strict` tabs can also block win32k calls; `gpu` tabs cannot. |
| Android, step 1 | The Go browser starts tab processes itself with seccomp and `no_new_privs` only (no user namespaces for apps): no `openat`, sockets, `execve` or signals to others after start-up. Same app user, so a kernel bug reaches the app. MediaCodec stays in the existing `:media` Java process. |
| Android, step 2 | `android:isolatedProcess` services (throwaway user id, `isolated_app` SELinux domain), descriptors passed by the Java shell over Binder. Open question: whether `isolated_app` may execute our binary from `nativeLibraryDir`; if not, it needs a JNI library, which needs cgo, a policy exception. |
| iOS | No other processes are possible for a self-signed app. BrowserEngineKit content extensions need Apple-granted entitlements and EU App Store or marketplace distribution, which Ombrine does not use. iOS stays single-process. |

## Plan

1. **Threat model and capability table** for every browser service a
   tab may call (this document, then one table per service).
2. **Linux vertical slice:** `tab` role with the `strict` policy;
   navigation decided by the browser, fetch through the broker, frames
   in shared memory, input, cancellation, crash page. Real two-process
   tests from the start, including hostile, malformed and stale
   messages.
3. **Shared web features and storage** through the broker (list above).
   Gate: no observable difference from single-process mode in the test
   suites.
4. **Sensitive services:** passwords, internal pages, downloads,
   uploads, permissions, automation moved behind browser checks.
5. **Process policy:** cross-site swaps, popups, spare, cap, back/forward
   cache and discard, resources and memory governor.
6. **`gpu` and `media` policies:** move the GPU and media helper code
   into the tab role; retire the separate helpers.
7. **macOS and Windows** policies and tests; then Android step 1, then
   step 2.

Rough size (planning estimate): step 2 is one to two months of focused
work; steps 1 to 5 on Linux six to twelve; all desktop platforms twelve
to twenty-four including hardening.

Measured starting points: a parsed default stylesheet is about 0.9 MB
and an empty JavaScript runtime about 0.5 MB of Go heap. A visible
1280x800 tab needs about 12 MB of frame buffers. The real per-process
cost (resident and private memory, start-up time, idle, hidden, first
script) must be measured in step 2 before the cap and spare policy are
fixed.

First measurement (2026-12-28, Linux, `TestTabCost` in tabproc/host,
on a busy laptop): a 1280x800 tab with scripting that loads a small
styled page with a script starts in 0.3 to 0.7 s and has painted after
0.5 to 0.8 s; it then has about 100 MB resident, 75 MB proportional
(PSS) and 58 MB private dirty. Where it goes (heap profile of the same
page in one process, `TestPageCostInProcess` in tabproc/tab): about
7 MB of tables every process builds at start-up (internal-page
templates, codec and content-blocker tables, regular expressions),
about 19 MB of pixel buffers (paint target, compositor copy, tile
bands; the 8 MB of frame slots are shared), the page itself a few MB,
and Go's heap headroom on top. A hidden tab that the browser trims
(`host.Tab.SetVisible(false)` then `Trim`) drops to about 36 MB
private, 51 MB PSS, and repaints when shown. Next: build the start-up
tables on first use; fewer full-size copies of the viewport.

## When it ships

- CLAUDE.md: tab processes become a helper role; GPU drivers and OS
  codecs load only in tab processes with the `gpu`/`media` policy; the
  GPU and media helper exceptions are replaced.
- [security-model.md](security-model.md): process table, site isolation
  row (tab, not site; frames share), Spectre section, the frame limit.
- ARCHITECTURE.md: the engine contract gains the remote implementation
  and the broker.
