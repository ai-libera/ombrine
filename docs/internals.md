# Reading the Ombrine code: a guide for developers

This guide helps you find your way around the source. It tells you where to
start reading for each part of the browser, how to follow a page load
through the code, which tools help you debug, and how the tests run on an
ordinary machine.

Read these next to it:

- [ARCHITECTURE.md](../ARCHITECTURE.md): the package map, the contracts
  between packages and the threading model. It is the reference; this
  guide is the tour.
- [testing.md](testing.md): how to run the test suites, the oracle and
  the fuzzers.
- [building.md](building.md): toolchain, build tags and cross-builds.
- [engine/SECURITY.md](../engine/SECURITY.md): the security policy for
  each web feature.

Every package has a package comment. `go doc browser/<package>` prints it,
and it names the main entry points, so it is a good first step before
opening any file.

## Start here: one directory per subsystem

| You want to understand | Start with | Then read |
|---|---|---|
| Start-up and flags | `cmd/browser/main.go` | `cmd/browser/text.go` (text mode), `cmd/browser/mcp.go` (agents) |
| The window chrome | `ui/doc.go`, `ui/browser.go` | `ui/toolbar_layout.go`, `ui/tabstrip.go`, `ui/windows.go` |
| A page and its event loop | `engine/page.go` (`Page`, `Config`, `loop`) | `engine/nav.go`, `engine/render.go` |
| Networking | `netload/netload.go` (`Loader`, `Request`) | `netload/pools.go`, `netload/cache.go`, `doh/`, `contentblock/` |
| HTML parsing | `html/parser.go` (`NewParser`, `ParseOptions`) | `engine/streamparse.go` (how the engine feeds it) |
| The DOM | `dom/node.go`, `dom/document.go` | `dom/mutation.go`, `dom/events.go`, `dom/shadow.go` |
| CSS and style | `css/` (parser, `Engine`, `ComputedStyle`) | `style/style.go` (`Resolver`), `style/invalidate.go` |
| Layout | `layout/layout.go` | `layout/fc` and `layout/{flex,grid,table}`, `layout/incremental.go` |
| Painting and compositing | `engine/render.go` | `engine/tiles.go`, `engine/compositor.go`, `gfx/canvas.go` |
| Fonts and text | `gfx/text/fontdb.go`, `gfx/text/shape.go` | `gfx/text/ot`, `gfx/text/segment` |
| JavaScript | `js/doc.go`, `js/runtime.go` | `js/syntax`, `js/compiler.go`, `js/bytecode.go` |
| Web APIs | `webapi/host.go` (`Host`), `webapi/window.go` | the file named after the API (`webapi/fetch*.go`, `webapi/webaudio.go`, ...) |
| Platform backends | `platform/platform.go` | `platform/x11`, `platform/wayland`, `platform/windows`, `platform/darwin` |
| Profile and settings | `profile/profile.go`, `profile/prefs.go` | `engine/settings*.go` (about:settings) |
| Media | `media/README.md` | `media/pipeline`, `engine/media.go`, `webapi/media.go` |
| WebRTC | `rtc/pc` | `webapi/rtc*.go`, `engine/rtc.go`, `internal/rtctest` |
| PDF viewer and printing | `engine/pdfview.go`, `engine/print.go` | `pdfread`, `pdfrender`, `layout/paged.go`, `gfx/pdf` |

## Follow a page load through the code

The overview in [ARCHITECTURE.md](../ARCHITECTURE.md#overview-how-a-page-gets-to-the-screen)
has the diagram. Here is the same path as a reading list, in the order the
code runs:

1. `cmd/browser/main.go`: flags, profile, then `ui.Run` inside
   `platform.RunMain` (macOS needs the main thread).
2. `ui/browser.go`: the window opens and the first tab creates an
   `engine.Page` with `engine.NewPage(cfg)` (`engine/page.go`). The `Config`
   carries the loader, fonts and callbacks such as `OnFrame` and `OnTitle`.
3. `engine/page.go`: `Page.Navigate` posts a task; `Page.loop` is the
   goroutine that runs every task of the page.
4. `engine/nav.go`: `navigate` checks the URL, fetches it through
   `netload` (`Loader.FetchStream`) and `commit` creates the new document.
5. `engine/streamparse.go`: the body is decoded and fed to `html.NewParser`
   as it arrives. `engine/scripts.go` runs scripts when the parser reaches
   them, through `webapi.Window`.
6. `engine/fetch.go`, `engine/images.go`, `engine/styles.go`: subresources
   (CSS, images, fonts, scripts) load in parallel and come back as tasks.
7. `engine/render.go` (`renderStep`): style is settled (`style.Resolver`),
   layout runs (`layout.Layout`, or `layout.Relayout` when only part of the
   page changed), and the visible bands are painted.
8. `engine/tiles.go` and `engine/compositor.go`: bands are rasterized in
   parallel, composited at the scroll offset, and handed to
   `Config.OnFrame`. The ui copies the changed rectangle and the platform
   window presents it.

To watch it happen, run a page headless and look at what comes out:

```sh
go run ./cmd/browser -headless -o page.png https://example.com/
go run ./cmd/browser -headless -dump-dom https://example.com/ > dom.html
```

For timings per phase, `cmd/perfbench` records engine spans through
`engine.Config.Tracer` and CPU profiles (see `internal/perfbench/doc.go`).

## Performance work and package TODOs

Open performance and memory work lives in each package's `TODO.md` alongside
its profiling notes and invariants — start with `js/TODO.md`,
`js/regexp/TODO.md`, `css/TODO.md` (which also covers `style/`),
`layout/TODO.md`, `gfx/TODO.md`, `engine/TODO.md`, `imagecodec/TODO.md`,
`dom/TODO.md`, `netload/TODO.md`, and `webapi/TODO.md`. Each has an
"Ideas from other engines" section merging pure-Go, no-JIT techniques
studied from independent browsers and JS engines.

Because Ombrine runs on Go's precise garbage collector with no JIT and no
C libraries in the browser process, the highest-leverage levers differ from
C++/Rust engines: cutting Go GC pointer-scan density and allocations
(compact values and structs, `noscan` numeric and glyph slices, weak shape
transitions, deferred viewport image decoding), improving interpreter
inline caches and watchpoints, caching style/layout/clip/shadow work, and
coarse-grained goroutine parallelism. Techniques that do not fit our rules
or runtime — JIT compilers, assembly interpreters, hiding Go pointers in
8-byte NaN-boxed integers, custom moving GCs, in-process GPU rendering
drivers, and TrueType bytecode hinting — are intentionally left out.

## Debugging

### JavaScript module formats

Static imports and `import()` support JSON modules through
`with { type: "json" }`, including in module workers. A JSON module has
one default export. Its response must declare a JSON MIME type; a plain
JavaScript import cannot load it. JSON requests follow CSP `connect-src`,
CORS, credentials and integrity checks.

CSS and text modules, service-worker JSON modules and JSON
modulepreloads are not supported. JSON modules do not appear in the
developer tools' source list. See [JavaScript limitations](../js/TODO.md).

### In the browser

- **about:inspect**: press F12 or Ctrl+Shift+I (⌘⌥I on macOS), or choose
  "Inspect" in a page's context menu. On desktop, drag the divider to
  resize the panel, press F12 again to close it or choose **Open in tab**.
  Moving to a tab keeps the debugger paused at the same statement,
  along with breakpoints, watches, the selected frame and source maps.
  The move also keeps a responsive preview or performance recording.
  Finish any edits first. Undo history and pending Console results
  belong to the dock.
  Small windows and mobile devices use the separate tab. If the inspected
  page stops answering, the tools retain your unsent command, memory
  baseline and frozen tree. Changing documents clears that state.
  - **Console** shows logs and runs JavaScript in the inspected page.
    Expand a logged object or array to see its properties at the time
    of the log. If the page changes the object later, the preview stays
    the same. A source location opens the corresponding line in **Sources**.
    Recent entries can include up to three levels of properties. Getters
    and proxies stay opaque. While paused, **Look up** reads a variable
    from the selected stack frame. Resume to run code. A command has
    ten seconds to finish, including any wait for a promise. Time spent
    paused in the debugger is excluded.
  - **Network** shows a waterfall for the visible requests. Reload the
    page after opening the tools to capture the initial requests. Choose
    a request and open **Response** for text or formatted JSON. The viewer
    uses completed same-origin responses for the current top document.
    The recorder keeps bodies for the latest 100 requests, up to 256 KiB
    each. Larger text responses may show a 32 KiB prefix.
    **Timing** shows measured phases such as connection setup, waiting
    for the first byte and transfer. For a fetch or XMLHttpRequest,
    **Initiator** can take you to the JavaScript that started it.
    **Copy timing HAR** copies timings for completed same-origin requests
    in the filtered list. It substitutes numbered URLs and a synthetic
    start date and leaves out headers, cookies and bodies. The separate
    [copy as cURL and fetch commands](mcp.md#a-console-for-people-aboutinspect)
    can include credentials.
  - **Element** finds nodes by CSS selector. Hover over a path or child
    to highlight it. Edit inline CSS or toggle individual declarations.
    Matched rules show selector specificity and inheritable declarations
    from ancestors. For grid and flex containers, hover over the layout
    control to see the items and gaps.
    In a document's `<style>` block, choose **Edit rule** on an eligible
    match, edit its declarations and choose **Apply rule**. The rule
    affects every matching element. **Undo rule edit** restores the
    previous declarations. Linked stylesheets, nested rules and sheets
    larger than 16 KiB are read-only. For a simple text label such as a
    button or heading, edit **Label text** and choose **Apply**. The input
    is literal text, up to 1,024 bytes. **Undo label edit** restores the
    previous text. Each editor keeps its last change in this document and
    checks that the page hasn't replaced or changed the edited content.
  - **Accessibility** shows the top document's accessibility tree. Choose
    a role to check the element's accessible name, where the name came
    from, its description and states. **Tab order** lists keyboard stops
    in order without moving focus. Use **Element** to check the selected
    node's markup and styles. The list shows up to 160 rows and stops at
    frame boundaries.
  - **Responsive** fits a desktop page into a phone, tablet, laptop or
    custom viewport (160–2560 CSS pixels per side). Rotate the viewport
    or simulate a single touch with the mouse. Touch simulation enables
    touch event handlers such as `ontouchstart` on the loaded page and
    leaves the user agent unchanged. Use **Inspect** on the page to
    select another element while keeping the preview. Restore the window
    size, close the inspector or navigate away to end the preview.
  - **Storage** shows the top document's `localStorage` and `sessionStorage`.
    On HTTP and HTTPS pages, choose **Edit** beside an existing value and
    enter a new, nonempty line of text up to 1,024 bytes. **Save** changes
    the site's actual data. Other tabs using the same local storage
    can see the change, and it can persist across
    visits. Use **Undo** before leaving Storage to restore the previous
    value. If the site has changed the value in the meantime, the tools
    leave the newer value in place.
  - **Sources** lists JavaScript captured for the top document, including
    inline scripts, external scripts and imported modules. Classic scripts
    and modules have separate entries even when their URLs and code match.
    Choose a file or search across scripts. Search is case-insensitive
    and shows the first hit on each of up to 64 matching lines. Select
    a result or use **Go to line**. Long lines show a window around the match.
    Use **Pretty-print** to break up a minified script. When you pause,
    the debugger shows the formatted statement and the generated
    position. For a bundle built from TypeScript or other sources,
    choose **Original source**.
    Sources recognizes embedded JSON maps in a trailing
    `sourceMappingURL`. For a separate map choose **Add source map**,
    paste its version 3 JSON including `sourcesContent` (up to 512 KiB)
    and choose **Apply source map**. Ombrine never follows map URLs.
    You can switch panels while editing. Changing the selected script
    or reloading the document discards the unapplied draft.
    You can search the embedded sources, set a breakpoint there and
    switch back with **Generated source**. Breakpoints apply to a whole
    generated line. When several original lines share it, execution can
    stop on another statement. If one original line spans several
    generated lines, the inspector uses the first.

    To follow an event handler, click an executable line number, choose
    **Record from line**, then trigger the event on the page. Debugger
    starts recording on the first hit in the next 100,000 instructions.
    Choose **Open in Sources** on a recorded step to return to the code.
    The inspector uses the source delivered to the interpreter and makes
    no extra requests. When developer tools are available, each top
    document keeps up to 128 scripts, 512 KiB per script and 2 MiB of
    text in total, even before F12 opens. Clipped scripts can be read
    and searched but cannot trigger a trace.
  - **Debugger** records the top document’s interpreted JavaScript. Choose
    **Record now** before interacting with the page, or **Record from debugger;**
    to wait for a `debugger;` statement. For example, arm the latter, run
    `(function add(x) { debugger; return x + 1 })(41)` in Console, then
    return to Debugger. Use **Previous** and **Next** to review source,
    argument previews and the JavaScript call stack. **Stop** keeps the
    steps already captured. **Clear** cancels recording and removes the trace.
    These recording modes keep the page running. Each recording covers
    up to 64 line changes, calls, loop iterations or debugger statements
    within 100,000 bytecode instructions. Locations use the interpreter’s
    line information, so several expressions on one line may share a step.

    For live debugging, select **Pause on line** in Sources or **Pause at
    debugger;** in Debugger. **Pause on exceptions** stops on throws,
    including ones the page catches. You can combine up to 64 breakpoints.
    For a conditional line breakpoint, enter a binding test such as
    `ready`, `!done`, `color === "blue"` or `count >= 3` before arming it.
    To change a condition, select the breakpoint, edit the field and
    choose **Update breakpoint**. Clear the field to pause on every hit.
    Conditions never call functions or read object properties.

    Trigger the event on the page. Pick a frame in **Call stack** to see
    the caller's location, arguments and locals. Expand an object or use
    **Watch variable** to follow up to 16 names across steps. The inspector
    captures up to 12 frames and shows up to 32 bindings in a frame,
    including module imports. Use **Step into**, **Step over**, **Step out**
    or **Resume**. Stepping ends when the script or callback returns to
    the host. A later Promise callback can still hit a breakpoint.

    **Resume** keeps breakpoints active across clicks and panel changes.
    **Reload** in the browser can catch startup code before it runs again.
    Keep the tools open and reload the exact page without redirects.
    A line breakpoint waits for the same script name, text and script
    type. If you stop the reload before a new document arrives, the
    original page regains the breakpoints. Changed bundles need new
    breakpoints. Reload resets hit counts,
    watches and the 64-step history. Page-initiated reloads and ordinary
    navigations clear the breakpoints.

    Choose **Remove breakpoint** in Sources or Debugger to remove one,
    or **Remove all and resume** to end a pause and clear the set.
    For a single stop, start with no active breakpoints and check
    **Pause only once**. Closing the tools releases the page. After 60
    seconds without stepping or resuming, the interpreter automatically
    resumes and clears its breakpoints, even in a loop.
  - **Performance** records up to 512 timed events or 60 seconds of work
    in the current document. Start recording, interact with the page and
    stop to review the waterfall. **Top JavaScript callbacks** lists up
    to eight callbacks with source locations, ranked by the total time
    spent in them. Click a location to open the callback's declaration
    in **Sources**. A mapped declaration opens in the original file.
    A parent event includes the time spent in child events. The summary
    counts paint operations and rendering steps lasting at least 16 ms.

    To see what a callback does inside the interpreter, choose **Record
    with JS samples**, reproduce the slow action and choose **Stop**.
    **Self** counts samples where a function was executing. **Total**
    counts samples where it appeared anywhere in the captured stack,
    counting a recursive function once per stack. Choose a function to
    see a sample with the active frame first. Follow a frame's location
    to open the corresponding instruction or call site in **Sources**.

    Each sample covers up to 12 frames. The interpreter takes a sample
    every 4,096 to 8,191 instruction dispatches. A short action might
    finish before the first sample. The counts estimate interpreter
    work and exclude time in native functions or waiting for the network.
    Use the timeline for elapsed time. Sampling ends at 512 samples,
    512 events or 60 seconds, whichever comes first.
  - **Application** shows script-visible cookie names with values masked,
    the linked manifest, IndexedDB names and versions, and, where available,
    cache names and service worker scopes and script URLs. Reads use the
    top document’s storage partition and preserve the last-access times
    used for eviction. Choose an IndexedDB database and an object store
    to see a read-only snapshot of up to 50 committed records. Choose
    **Refresh snapshot** to read the records again. Large, binary or
    complex values may have no preview. The panel never fetches a manifest.
  - **Memory** compares live memory estimates and DOM node counts to a
    baseline. **Heap snapshot** walks the top document’s reachable JS
    values and reports approximate bytes and counts. Objects include
    arrays and functions. Large walks may return partial counts.
    **Buffer paths** shows up to 16 examples such as
    `buffers[5] → Uint8Array → 256 KiB`, starting from selected global
    bindings and properties. A view can share memory with other views.
    The listed sizes describe each view separately and may overlap.
  - **Engine** lets you follow an element from layout to paint, read the
    interpreter's bytecode and track the cost of a page. See
    [Engine tools](#engine-tools).

  The panel and tab share the MCP recorder (`agent/inspect.go`,
  `engine/inspectpage.go`).
- **about:version**: the exact build (version, commit, Go version, build
  tags), useful in bug reports.
- **about:blocked**: the current tab's request log, with the rule and
  filter list that decided each request.

### Engine tools

Press **F12** and choose **Engine**. The six views update about once a
second while visible. They read the current top document. Navigating to
another document clears the selection and starts a fresh set of readings.

- **Layout tree** shows generated boxes, including anonymous wrappers,
  pseudo-elements and text fragments. Select an element in **Element**,
  then choose **Layout tree** to find its principal box. Sizes and
  positions use CSS pixels before transforms and scrolling. Hover over
  an element label to highlight it, or click it to open **Element**.
  Click a row number to select it, ↑ to visit its parent or → to follow
  the box to its first paint command. The diagram shows the selected
  box's content area, padding, borders and margins. It also works for
  anonymous wrappers. Inline fragments and boxes inside vertical writing
  modes show dimensions in the list without a diagram.
- **Paint** shows the display list in drawing order. Expand your view of
  an effect by following ↑ to its enclosing push. Look for overflow clips,
  transforms, opacity, filters, blend modes and layer numbers. Hit tests
  also appear in the list. The map shows the regions Ombrine repainted or
  recomposited in device pixels before comparing the finished pixels.
  Pick one of the last six repaints to review its map. The commands still
  describe the displayed snapshot. **Latest** follows new repaints.
  **Pause updates** holds the visible rows in either tree while the page
  continues running. After the page changes, links between the two trees
  follow the same element where possible. If the box cannot be identified,
  the tools report that the selection is unavailable. Paging beyond the
  frozen rows resumes live inspection.
  Each list covers up to 16,384 entries in groups of 48.
- **Bytecode** pairs the interpreter's actual instructions with the
  original script. Choose a script and function or open **Bytecode** from
  a line in **Sources**. PC is the offset in 32-bit words. Click a jump
  arrow to follow its destination, or a line and column to return to
  **Sources**. Columns count UTF-16 code units. A lazy body appears when
  the interpreter compiles it. Opening the viewer never runs the script
  or forces compilation. Only complete scripts are eligible. Each runtime
  retains up to 512 KiB of instruction and position data, with at most
  512 functions, 128 per script and 16,384 words per function.
- **Garbage collection** plots the top document's estimated JavaScript
  memory alongside Go collection counts and pause time. Go collects the
  entire browser process, so activity in other tabs and in the tools
  themselves can affect the latter two graphs. Each graph scales to its
  own peak. **Longest GC pause** shows the largest pause total for a
  single collection. A dash means there were no collections or the
  runtime had already dropped part of the interval's pause history.
  The table shows the last 60 samples, newest first. **Stop**
  pauses sampling, **Resume** skips the gap and **Clear** resets the
  window. Leaving this view discards its samples. For object counts,
  use **Heap snapshot** in **Memory**.
- **Resource budgets** compares usage with the browser's limits. DOM,
  decoded image and web font totals include frames. JavaScript, script
  capture and request totals cover the top document. Rendering rows
  include tiles and frame buffers. Some rows overlap, so adding them
  together would count the same memory twice. A tile budget is an
  eviction target. A dash indicates a missing limit or an unavailable
  reading.
- **Diagnostics** lists reasons for direct painting, image and font
  failures, and the number of frames that needed no repaint. These
  counts cover the page loop and exclude compositor-only updates. The
  CSS report checks readable author stylesheets and inline styles for
  unknown rules, unsupported properties or values and declarations
  parsed without effect. Conditional rules and intentional fallback
  declarations can appear here. Use **Element** to check which rules
  actually applied.

### Command-line output modes

The `browser` binary can render a page without a window and print what it
sees. These modes are the quickest way to check a parser, layout or text
change. Run `browser -help` for the full list.

| Command | What you get |
|---|---|
| `browser -headless -o out.png URL` | A screenshot (`-w`, `-h`, `-dpr`, `-full` for the whole page, `-wait` for extra time) |
| `browser -headless -dump-dom URL` | The serialized DOM after load |
| `browser -dump URL` | The page as text with a numbered link list, like `lynx -dump` (`-cols`, `-nonumbers`, `-dump-wait`) |
| `browser -dump -format json URL` | Text, links and form controls as JSON; `-format html`, `mhtml` or `pdf` print those formats instead |
| `browser -dump -reader [-markdown] URL` | The article as reader view extracts it |
| `browser -headless -print-to-pdf out.pdf URL` | The print output (`-pdf-background`, `-no-pdf-header-footer`) |
| `browser -headless -save-page out.mhtml URL` | "Save page as": `.mhtml`, `.html` (with a `_files` folder) or `.txt` |
| `browser -text URL` | The terminal browser; `-console-log FILE` keeps the pages' console errors |
| `browser -mcp` | The MCP server for agents on stdin/stdout ([docs/mcp.md](mcp.md)) |

Useful with all of them: `-js=false` (no scripts), `-block=false` (no
content blocker in `-dump` and `-text`), `-q` (no console messages),
`-private` (nothing written to disk) and `-profile DIR` (a scratch
profile).

### Environment variables

The browser reads a few `BROWSER_*` variables at run time. They are meant
for debugging and test setups, not for everyday use.

**Windows and input**

| Variable | Effect |
|---|---|
| `BROWSER_PLATFORM` | `x11` or `wayland`: force a backend on Linux and BSD (default: Wayland when `$WAYLAND_DISPLAY` works, else X11) |
| `BROWSER_SCALE` | On X11 this sets the final scale (for example `1.5`), overriding desktop DPI and text size. On Windows it overrides monitor DPI and Windows text size still applies. |
| `BROWSER_USE_XINPUT2` | `1`: smooth scrolling through XInput2 on X11 (needs XInput 2.1; default: wheel clicks only) |
| `GDK_SCALE` | On X11 an integer from 1 to 8 sets a minimum scale. To avoid counting text enlargement twice, Ombrine uses the larger of Xft DPI divided by 96 and this value (default 1) times the desktop text scale. |
| `BROWSER_X11_NOSHM` | Any value: never use MIT-SHM (pixels go through the X11 socket) |
| `BROWSER_X11_QUIET`, `BROWSER_WAYLAND_QUIET` | Any value: silence the backend's protocol error log |
| `BROWSER_WAYLAND_DEBUG` | Any value: log every Wayland event |
| `BROWSER_X11_CAPTURE_DEBUG` | Any value: log the X11 screen capture connection's errors |
| `BROWSER_XCURSOR` | `0`: use the core X11 cursor glyphs instead of themed cursors |
| `BROWSER_WIN_KEEP_CONSOLE` | `1`: on Windows, keep the console window the browser was started from |
| `BROWSER_DARWIN_DEBUG_IME` | Any value: trace the macOS input method calls on stderr |

**Appearance and accessibility**

| Variable | Effect |
|---|---|
| `BROWSER_COLOR_SCHEME` | `light` or `dark`: override the system color scheme |
| `BROWSER_CONTRAST` | `more`, `less`, `custom` or `no-preference`: override the contrast preference |
| `BROWSER_REDUCED_MOTION`, `BROWSER_REDUCED_TRANSPARENCY`, `BROWSER_FORCED_COLORS` | `1`/`0` (also `true`/`false`, `on`/`off`): override these system preferences |
| `BROWSER_NO_A11Y` | Any value: do not start the accessibility bridge |
| `BROWSER_A11Y_DEBUG` | Any value: print why the accessibility bridge did not start |
| `BROWSER_DARWIN_AX_WEBAREA` | `0`: on macOS, do not expose the page as an AXWebArea |

**System services and video**

| Variable | Effect |
|---|---|
| `BROWSER_KEYRING` | `none`: do not use the OS keyring for the password vault |
| `BROWSER_NOTIFY` | `none`: never use desktop notifications (the browser's own toast is shown) |
| `BROWSER_HWCODEC` | `off`, `hardware` or `software`: limit video codecs to none of the OS codecs, hardware only, or OS software only; when set, the per-site hardware video policy (engine/hwvpolicy.go) steps aside |
| `BROWSER_GPU` | `0` or `1`: never use the GPU for WebGL, or allow it on every site, overriding the per-site GPU policy |
| `BROWSER_MEDIA_HELPER` | `0`: unsafe developer switch to run hardware/OS video codecs in the browser process instead of the media helper |
| `BROWSER_PREFER_HW_CODECS` | `0`: stop preferring codecs the hardware can decode when a site offers a choice |
| `BROWSER_VAAPI` | `0`: do not use VA-API on Linux |
| `BROWSER_VAAPI_DEVICE` | A path such as `/dev/dri/renderD129`: the VA-API render node to use |
| `BROWSER_MF_DEBUG` | Any value: log Media Foundation format negotiation on Windows |
| `BROWSER_MF_NO_DXVA` | Any value: Media Foundation decoders without GPU acceleration |
| `BROWSER_MEDIA_HELPER_DXVA` | `0`: no GPU (DXVA) decoding in the Windows media helper; it then runs only the software decoders, without desktop access and with every mitigation (see docs/security-model.md) |

**Go runtime.** `GOGC`, `GOMEMLIMIT` and `GOMAXPROCS` work as usual and
replace the browser's own garbage collector policy (`internal/gctune`).

**Developer tools.** `BROWSER_WPT` is the default web-platform-tests
checkout of `cmd/wpt`, `BROWSER_WEBGL_CTS` the WebGL conformance checkout
of `cmd/webglcts`. `BROWSER_ORACLE_FIREFOX` is set by the oracle on the
Firefox processes it starts, to find them again; you never set it.

**Test-only variables (`BROWSERGO_*`).** The browser itself reads none of
them. Tests use them to opt in to checks that need something outside the
repository: the internet, real devices, large corpora or another browser.
Without them, those tests skip.

| Variable | Used by |
|---|---|
| `BROWSERGO_CHROMIUM` | `rtc/ice`: path of a Chromium binary for the ICE interop test |
| `BROWSERGO_DOH_LIVE` | `doh`: `1` runs the tests against real DNS-over-HTTPS providers |
| `BROWSERGO_ASSISTANT_LIVE` | `assistant`: tests against real model APIs |
| `BROWSERGO_EXTRA_CA_URL`, `BROWSERGO_EXTRA_CA_FILE` | `netload`: fetch a server signed by a private CA, trusting that CA |
| `BROWSERGO_FLOOD` | `webapi`: `1` runs the full 512 MiB network budget test |
| `BROWSERGO_VIDEO_PERF` | `engine`: `1` reports video playback frame rates |
| `BROWSERGO_RESTORE_COST` | `ui`: measures what a session restore costs |
| `BROWSERGO_MEDIA_DIR`, `BROWSERGO_MEDIA_STREAM` | `media/pipeline`: play every file of a folder, optionally streamed in chunks |
| `BROWSERGO_AUDIO_VECTORS` | `media/codec/audio/opus`: folder of Opus test vectors |
| `BROWSERGO_JVT_DIR`, `BROWSERGO_JVT_ONLY`, `BROWSERGO_JVT_MATCH`, `BROWSERGO_JVT_PAIR_FIELDS` | `platform/vaapi`, `media/codec/video/hw/hwtest`: H.264 conformance streams |
| `BROWSERGO_HW_ENC_SIZE` | `media/codec/video/hw/hwtest`: frame size of the encode round trip |
| `BROWSERGO_PULSE_REAL`, `BROWSERGO_PULSE_REAL_RESTART`, `BROWSERGO_PULSE_REAL_TONE`, `BROWSERGO_PULSE_RECORD_SOURCE`, `BROWSERGO_PULSE_RECORD_SOURCE2` | `platform/pulse`: tests against a running PulseAudio or PipeWire server |
| `BROWSERGO_CAPTURE_GUI`, `BROWSERGO_CAPTURE_LONG`, `BROWSERGO_CAPTURE_CONSENT`, `BROWSERGO_CAPTURE_NOCAMERA`, `BROWSERGO_CAPTURE_ENABLE`, `BROWSERGO_CAPTURE_DISABLE` | `platform/windows`: capture tests on a real Windows desktop, some driven by an operator |
| `BROWSERGO_AGENT_SHOTS`, `BROWSERGO_PAGES_SHOT`, `BROWSERGO_FIND_PNG` | `ui`, `engine`: save screenshots to a folder for review |
| `BROWSERGO_H264_TRACE`, `BROWSERGO_H264_TRACE_FROM` | `media/codec/video/h264syntax`: print how a file's H.264 syntax is read |
| `BROWSERGO_H264_REWRITE_IN`, `BROWSERGO_H264_REWRITE_OUT`, `BROWSERGO_H264_PCM_OUT` | `media/codec/video/h264`: write what a decoder backend would receive |
| `BROWSERGO_H264SYNTAX_UPDATE` | `media/codec/video/h264syntax`: rewrite the expected test output |
| `BROWSERGO_CONF_DUMP`, `BROWSERGO_MF_DUMP`, `BROWSERGO_MF_MAXNAL`, `BROWSERGO_VAAPI_DUMP`, `BROWSERGO_VAAPI_DUMP_TL0` | hardware codec tests: dump decoded frames or encoder output |

Many other tests read their own variables (corpus folders, seeds, debug
dumps). `grep -rn 'os.Getenv' --include=*_test.go` lists them, and each
one is described where it is read.

## Tests without any special setup

`go test ./...` runs on a plain Linux, Windows or macOS machine with only
the Go toolchain. Nothing in the default run needs a display, a sound
card, a camera, the internet or another browser:

- **Windows** come from `platform/headless`, an in-memory window. The ui
  tests drive whole browser windows through it.
- **Network** tests start servers on loopback (`net/http/httptest`) or use
  in-memory transports. WebRTC runs over a virtual network with simulated
  delay, loss and NATs (`internal/rtctest/vnet`) and an in-process
  STUN/TURN server (`internal/rtctest/turnd`).
- **Devices** are fakes: synthetic camera, microphone and screen
  (`internal/rtctest/fake`, `media/mstream`), silent or recording audio
  streams, a fake hardware codec (`media/codec/video/hw/hwtest`), a fake
  IPP printer (`internal/ipp/ipptest`) and an in-process D-Bus
  (`platform/internal/dbus/dbustest`).
- **Web APIs** are tested against `webapi/webapitest`, a real DOM, style
  resolver and layout with a virtual clock and a task queue the test
  drains.
- **Fonts**: the Go fonts embedded in `gfx/text` are always there, so
  text renders even on a machine with no fonts installed.

Tests that need more skip with a message saying what is missing: a
Chromium for the oracle (`cmd/oracle`) and the interop tests, a checkout of
test262, web-platform-tests or the WebGL conformance suite, codec vectors,
real devices, or one of the `BROWSERGO_*` variables above. `go test
-short ./...` also skips the slow tests. [testing.md](testing.md) covers
the larger suites and how to run them.
