# Shell ↔ browser protocol (version 1)

On Android, Ombrine runs as two processes of the same app (same uid,
same SELinux domain, same cgroup):

- the **shell**: a small Java Activity (`android/shell/`). It owns the
  window (a SurfaceView), the soft keyboard (InputConnection), the
  lifecycle, intents and every Android API reached through Binder:
  clipboard, Storage Access Framework, MediaStore, Keystore,
  notifications and sharing;
- the **browser**: the Go binary (`cmd/browser`, shipped as
  `lib/<abi>/libombrine.so`). The shell starts it with `ProcessBuilder`
  from `nativeLibraryDir`. Its window backend is `platform/android`.

They talk over one Unix stream socket. Frames do not go through the
socket: they are written to shared memory (a memfd the browser creates)
and announced by small messages. This file is the contract. The Go side
is `platform/android/wire.go` and `messages.go`; the Java side is
`android/shell/src/org/ombrine/browser/Wire.java`. Change all three
together and bump `ProtocolVersion` for incompatible changes.

## Start-up

1. The shell creates a random 128-bit token. It starts the browser with
   the environment below, `$OMBRINE_ANDROID_SOCK` naming a fresh socket
   path in its private cache directory, and writes the token in hex plus
   `\n` to the browser's stdin.
2. The browser listens on the path (mode 0600), reads the token (20 s
   timeout), and accepts one connection. It refuses a peer whose
   `SO_PEERCRED` uid is not its own. After the accept it closes the
   listener, which unlinks the path, so nobody else can connect.
3. The shell's first message must be `HELLO` carrying the token. It is
   compared in constant time; a mismatch closes the connection. The
   browser answers with its own `HELLO`.
4. The shell sends `CONFIG` as soon as its surface exists. The browser
   does not open its window (`platform.Open` returns) before the first
   `CONFIG`; it gives up after 30 s.

The shell connects by retrying every 20 ms for up to 10 s.

### Environment

| variable | value |
|---|---|
| `OMBRINE_ANDROID_SOCK` | socket path; its presence selects `platform/android` (`internal/androidenv.Active`) |
| `OMBRINE_ANDROID_SDK` | `Build.VERSION.SDK_INT` |
| `OMBRINE_ANDROID_FONTS` | directory containing the bundled emoji font in the private code cache, omitted if extraction failed |
| `HOME`, `OMBRINE_FILES_DIR` | `Context.getFilesDir()` (the profile lives under it) |
| `TMPDIR` | `getCacheDir()/tmp` |
| `OMBRINE_CACHE_DIR` | `getCacheDir()` |
| `TZ` | `TimeZone.getDefault().getID()` |
| `OMBRINE_LOCALES` | system `LocaleList`, comma-separated BCP 47 tags |
| `OMBRINE_DNS` | the active network's DNS servers (comma-separated IPs) |
| `OMBRINE_METERED` | Active network is metered (1 or 0) |
| `OMBRINE_PRIVATE_DNS` | `off`, `opportunistic` or `hostname:<name>` |
| `OMBRINE_MEMCLASS`, `OMBRINE_TOTAL_RAM`, `OMBRINE_LOW_RAM` | `getMemoryClass()` (MB), total RAM (MB), `isLowRamDevice()` (1/0) |
| `SSL_CERT_DIR` | `/apex/com.android.conscrypt/cacerts` when it exists, else `/system/etc/security/cacerts` (for other TLS clients; netload reads the same store itself) |

Arguments: `-profile <filesDir>/ombrine/profile` (the internal/appdirs default) and, when the app was opened
with a link, that `http`/`https` URL (validated by the shell).

## Framing

Every message is a 12-byte header of three big-endian `uint32`:

    type | nfds | length | payload (length bytes)

- `length` ≤ 1 MiB (`MaxPayload`); `nfds` ≤ 8.
- File descriptors travel as `SCM_RIGHTS` ancillary data attached to
  the message's first write. The receiver queues every descriptor it
  receives (at most 32 waiting) and takes `nfds` of them, in order, for
  each message. A message claiming more fds than have arrived is a
  protocol error, and so is a truncated control message (`MSG_CTRUNC`).
- Payload fields are big-endian: `u32`, `i32`, `f32` (IEEE bits) and
  `str` (`u32` length + UTF-8 bytes; strings are clipped by the sender
  so that the message fits).
- Unknown message types are ignored, and their fds closed (forward
  compatibility). A malformed header, an oversized message or a broken
  fd sequence closes the connection. The shell then restarts the
  browser, which restores its session.

## Messages: shell → browser

| type | name | payload |
|---|---|---|
| 1 | HELLO | version u32, sdk u32, token str |
| 2 | CONFIG | w i32, h i32 (surface, device px), dpi×1000 i32, fontScale×1000 i32, dark u32, screenW i32, screenH i32, insets l t r b i32 ×4, ime i32, orientation i32 |
| 3 | TOUCH | action u32, actionIndex u32, timeMs u32, seq u32, meta u32, n u32 (1..10), then n × {id i32, x f32, y f32, pressure f32, touchMajor f32, toolType u32} |
| 4 | KEY | down u32, keycode u32, scancode u32, unicode u32, meta u32, repeat u32, seq u32 |
| 5 | COMMIT | newCursorPosition i32, text str (`commitText`) |
| 6 | COMPOSE | newCursorPosition i32, text str (`setComposingText`) |
| 7 | FINISH | (`finishComposingText`) |
| 8 | DELETE | before i32, after i32 (UTF-16 units, `deleteSurroundingText`) |
| 9 | ACTION | editor action u32 (`performEditorAction`): 5 Next / 7 Previous move to the next / previous text field of the form (else Tab / Shift+Tab), others → Enter |
| 10 | SELECT | start i32, end i32 (`setSelection`) |
| 11 | REGION | start i32, end i32 (`setComposingRegion`) |
| 12 | ACK | gen u32, buf u32: the shell is done with that frame buffer |
| 13 | BACK | (system Back) |
| 14 | LIFECYCLE | state u32: 0 resumed, 1 paused, 2 stopped, 3 started |
| 15 | TRIM | level u32 (`onTrimMemory`) |
| 16 | INTENT | kind u32 (1 VIEW url, 2 SEND text), text str |
| 17 | REPLY | req u32, status u32 (0 ok, 1 cancelled, 2 error, 3 not found), n u32, n × str; nfds fds |
| 18 | NETWORK | dns str, privateDns str, metered u32 |
| 19 | NOTIFY_EVENT | id u32, event u32 (1 clicked, 2 closed, 3 failed) |
| 20 | LOCALES | str |
| 21 | OOM_ADJ | adj i32: the shell's `/proc/self/oom_score_adj` |
| 22 | DEBUG | kind u32 (1 heap profile, pprof binary; 2 memory counters, text); 1 fd: a pipe the browser writes the dump into and closes. Sent only for `adb shell dumpsys activity org.ombrine.browser/.MainActivity ombrine-heap` or `ombrine-mem` (DUMP permission) |
| 28 | DOWNLOAD_ACTION | private u32 (0 regular, 1 private), action u32 (1 pause, 2 cancel, 3 retry, 4 open downloads, 5 suspend, 6 wake), decimal item ID str (empty for 4–6 except an iOS checkpoint token for 5) |

Validation on the Go side (`messages.go`):

- CONFIG: sizes are 1..16384 and w×h ≤ 64 Mpx (invalid messages are
  dropped). An out-of-range dpi becomes 160 and an out-of-range font
  scale becomes 1.
- TOUCH: 1..10 pointers, and the action index must point at one of
  them. Coordinates are clamped and NaN becomes 0.
- KEY: invalid code points become 0.
- Strings are bounded per message type. INTENT text is cut to 4 KiB,
  and a VIEW must be an absolute `http(s)` URL without credentials.

## Messages: browser → shell

| type | name | payload |
|---|---|---|
| 101 | HELLO | version u32, pid u32 |
| 102 | BUFFERS | w i32, h i32, stride i32, gen u32, nbuf u32, size i32; Android: 1 fd (memfd holding nbuf RGBA buffers of h×stride bytes); iOS: 0 fds, followed by nbuf × { addr u64, bufSize u64 } (see iOS variant below) |
| 103 | FRAME | gen u32, buf u32, dirty x0 y0 x1 y1 i32, seq u32, reserved u32 |
| 104 | TITLE | str |
| 105 | TEXT_INPUT | kind u32, action u32, flags u32 (1 show, 2 multiline, 4 no-learning, 8 text and selection fields valid, 16 the field takes a minus sign), caret rect x0 y0 x1 y1 i32, selStart, selEnd, compStart, compEnd, textStart i32, text str. Kind 0 hides the keyboard. Flag 1 is set only when the editable got the focus within 800 ms of a finger lift (a tap): focus from script, autofocus or a page load updates the editor without opening the keyboard, as in Chrome. When another kind of editor takes the focus without a tap (or the keyboard's Next/Previous), the browser first sends kind 0, so the keyboard closes. A tap inside the focused field re-sends the description with flag 1 after 150 ms unless a new description arrived meanwhile. Go uses the visible field bounds locally, falling back to within 24 dp of the caret's row when only the caret is known. The shell closes the keyboard itself after the Go, Search, Send and Done editor actions |
| 106 | CLIP_SET | str |
| 107 | REQUEST | req u32, kind u32, flags u32, n u32, n × str (answered by REPLY) |
| 108 | OPEN_URI | str (mailto, tel, sms, geo, market, http, https only) |
| 109 | SHARE | title str, text str |
| 110 | NOTIFY | id u32, flags u32 (1 silent, 2 iOS download completion), title str, body str, source str |
| 111 | NOTIFY_DONE | id u32 |
| 112 | FULLSCREEN | on u32 (immersive mode) |
| 113 | LOG | str (to logcat) |
| 114 | MOVE_TO_BACK | (Back with nowhere to go: `moveTaskToBack`) |
| 115 | HAPTIC | kind u32 (1 long press) |
| 116 | OPEN_FILE | mime str, name str; 1 fd (a regular file to open with ACTION_VIEW); superseded by REQUEST 8, which answers |
| 117 | VIDEO_LAYERS | count u32 (0..4), then count × { id u32 (non-zero, unique), dstX0 i32, dstY0 i32, dstX1 i32, dstY1 i32, clipX0 i32, clipY0 i32, clipX1 i32, clipY1 i32, flags u32 (bit 0: visible), z i32 }; the shell rejects the whole message on a bad count, length, zero or duplicate id, clamps coordinates, confines the clip to dst and the surface, and hides a layer whose dst or clip is empty. Sent only when the active tab's hardware video layers or their device-pixel geometry change. Each layer maps to a `SurfaceView` stacked behind `GoView` (`RGBA_8888`, `ZOrderMediaOverlay`) whose `Surface` is sent over Binder to `MediaService` so `MediaCodec` decodes directly to it while the page punches a transparent hole |
| 118 | SECURE | on u32 (1 sets `WindowManager.LayoutParams.FLAG_SECURE`, 0 clears it): set while a private tab is active or visible in the tab switcher, hiding private content from screenshots and Android Recents |
| 121 | DOWNLOADS | str (JSON, at most 16 KiB). Private bool and Count int for each manager. An iOS Checkpoint string acknowledges the matching suspend token after saving and does not change progress. Android also reads Failed bool, ID, Name, Progress, Title, Pause, Cancel, Stopped, Result, ResultName, Retry and RetryID strings and Percent int (-1 unknown). Empty actions are unavailable. Count zero removes ongoing progress. |

REQUEST kinds (the reply items):

| kind | request items | reply |
|---|---|---|
| 1 clipboard | none | 1 item: the text (3 s timeout) |
| 2 open files | MIME types (flags 1 = multiple) | n display names + n fds (regular files or pipes), from ACTION_OPEN_DOCUMENT |
| 3 create file | name, MIME type | 1 name + 1 fd (read-write), from ACTION_CREATE_DOCUMENT |
| 4 protect | vault id, key | 1 item: blob (AES-GCM under a non-exportable Android Keystore key) |
| 5 unprotect | vault id, blob | 1 item: key |
| 6 publish download | name, MIME type; 1 fd with the request: the finished file, read-only | 1 item: the content URI. The shell inserts a pending MediaStore Downloads entry, copies the file in, then clears IS_PENDING (deletes the entry on failure), so other apps never see a partial file (30 min timeout) |
| 7 default browser | none | none: OK when Ombrine holds the browser role (RoleManager request), Cancelled otherwise |
| 8 open file | MIME type, name; 1 fd (a regular file) | none: OK at once when some app views that type (the shell then copies the file into a new share, cache/open/<random id>/<name>, never reusing an earlier share's file or URI, and opens it with ACTION_VIEW through FilesProvider; shares older than an hour or beyond the newest 16 are revoked and deleted at start and before each new share), NotFound when none does |
| 9 media helper | shared memory size (decimal, 1 MiB..64 MiB), `test` (debuggable builds only: obey fault injection) or empty | none + 2 fds: the browser's end of a Unix stream socket connected to a fresh media service, and the shared memory region (ashmem or memfd) of that size; NotFound when the service cannot start (the shell answers within 10 s, across at most 4 bind attempts); Error for a bad size or flag |
| 10 media stop | none (sent with req 0) | none: the shell unbinds the media service; the browser drops the reply |
| 11 audio output | sample rate (8000..192000), channels (1 or 2), buffer frames (the latency asked for), stream name; flags 1 low latency, 2 call voice; 1 fd: the shell's end of a Unix stream socket pair the browser created | 1 item: the credit in frames (what the AudioTrack holds); Error when no track can be made (at most 16 streams). See Audio output |
| 12 capture devices | none | 6 × N items (at most 10 devices, 60 items): `kind` (`audioinput`\|`videoinput`), `id`, `label`, `facing` (`user`\|`environment`\|empty), `default` (`1`\|`0`), `formats` (`WxH@fps,...` or `rate:ch`). Does not ask for runtime permissions |
| 13 capture permission | 1 item: `camera` or `microphone` | OK if granted (asks the Android runtime permission only now, after Ombrine's own site prompt was accepted), Cancelled if denied |
| 14 audio capture | device id, sample rate (8000..192000), channels (1 or 2), buffer frames; flags 1 voice processing (AEC/NS/AGC); 1 fd: Unix stream socket pair end | 2 items: actual sample rate, processing bitmask (1 AEC, 2 NS, 4 AGC); Cancelled if `RECORD_AUDIO` not granted. See Media capture |
| 15 video capture | device id, width (1..4096), height (1..4096), fps (1..60); 1 fd: Unix stream socket pair end | 3 items: actual width, actual height, actual fps; Cancelled if `CAMERA` not granted, NotFound if no matching camera. See Media capture |

A REQUEST carries fds only for kinds 6, 8, 11, 14 and 15; the shell closes any others.
At most 64 requests can be in flight. A late reply after a timeout is
dropped and its fds closed. Every fd from the shell is checked with
`fstat` (regular file or pipe only) before use, except REQUEST 9's socket
and region, checked as described under Media service.

## Media service

Hardware video decoding runs in `MediaService`, a bound service in its
own process (`:media`, same uid and SELinux domain as the shell; an
isolated process cannot reach the codec services) that drives
MediaCodec. The browser asks for it with REQUEST 9. The shell
(`MediaLink.java`, on a worker thread):

1. creates a `SharedMemory` region of the requested size and a stream
   socket pair;
2. binds the service (5 s per attempt, 10 s for the whole start) and
   sends it the region and one socket end in a Binder transaction; an
   instance that still serves an earlier browser answers busy with its
   pid, and the shell kills it (after checking that the pid is its
   `:media` process) and binds a fresh one;
3. replies with the other socket end and the region's fd, then closes its
   own copies, so that the browser sees EOF when the service dies.

The browser checks the fds (`fstat`: a Unix stream socket, SO_TYPE and
SO_DOMAIN checked; a memfd of at least the requested size, or an ashmem
device whose ASHMEM_GET_SIZE is at least that size) and maps the region. From then on
it talks to the service directly with the media helper protocol of
`media/codec/video/hw/remote` (4-byte little-endian length before each
message): the service is the helper, and the browser's `remote.Client`
supervises it (per-call deadlines, restart with backoff, off after 3
crashes in 2 minutes). The service process serves one connection and
exits when its socket closes; REQUEST 10 unbinds it. The browser keeps
all bitstream parsing and sends only validated access units. `adb shell
dumpsys activity org.ombrine.browser/.MainActivity
ombrine-media-crash|ombrine-media-hang|ombrine-media-panic` injects a
fault into a running service (debuggable builds; DUMP holders only).

## Audio output

Each audio output stream (platform.OpenAudio: media elements, Web Audio,
call voice) is an `AudioTrack` in the shell (`Audio.java`), opened with
REQUEST 11 and fed over the stream socket sent with it. The browser mixes
more than two channels down to stereo. Messages on that socket are a
little-endian u32 type, a u32 payload length (at most 64 KiB), then the
payload:

| type | direction | payload |
|---|---|---|
| 1 DATA | browser → shell | float32 LE interleaved samples (whole frames) |
| 2 PAUSE | browser → shell | none (the page paused) |
| 3 RESUME | browser → shell | none (the page plays again; also undoes a pause the system imposed) |
| 4 FLUSH | browser → shell | epoch u32 (the new one): queued samples are dropped |
| 5 AUDIBLE | browser → shell | u32: 1 when the stream played sound in the last 2 s, 0 when not |
| 101 POS | shell → browser | epoch u32, flags u32 (1 playing), consumed i64 (frames the track took in this epoch), played i64 (frames heard since open, monotonic), lag i64 (frames taken but not yet heard, from `getTimestamp`) |

The browser never has more than the credit in frames queued (sent in
the epoch minus consumed), so `AudioTrack.write` does not block for long
and the latency is the buffer asked for. An AudioTrack starts only once
its buffer is full, so the browser pads with silence when it drains. The
shell reports every 10 ms (low-latency streams) or 20 ms while a track
plays, and after each write or flush. Either side closing the socket
ends the stream; a dead track (`ERROR_DEAD_OBJECT`, route lost) closes
it and the browser's pipeline opens a new one.

Policy (shell):

- audio focus (`AUDIOFOCUS_GAIN`, delayed gain accepted) is requested
  while some stream plays sound and abandoned 5 s after the last one
  stops; a transient loss (a call) pauses every stream until focus comes
  back; a "can duck" loss is left to the system's automatic ducking; a
  permanent loss pauses the streams that were playing sound until the
  page sends RESUME;
- `ACTION_AUDIO_BECOMING_NOISY` (headphones unplugged, Bluetooth
  disconnected) pauses the streams playing sound the same way; other
  route changes are followed by the AudioTrack itself, and the reported
  lag follows the new route;
- when the activity stops, silent streams are paused until it starts
  again, while streams playing sound and call voice keep playing under
  `PlaybackService`, a `mediaPlayback` foreground service with an
  ongoing notification (started within the background-start grace
  period, stopped when the app is visible again or 10 s after the sound
  stops), so that the system does not freeze the app.

## Media capture

Microphone (`AudioRecord`) and camera (`Camera2`, no CameraX) capture run
on the Java side (`Capture.java`, `CaptureProto.java`) and stream over a
per-capture Unix stream socket pair created by Go (`platform/android/capture.go`),
using the same 8-byte little-endian framing (`type u32 | length u32 | payload`):

| type | direction | payload |
|---|---|---|
| 1 CAP_AUDIO_DATA | shell → browser | `timestampNs i64` followed by interleaved float32 LE PCM samples (length ≤ 64 KiB, multiple of `4 × channels`) |
| 2 CAP_VIDEO_FRAME | shell → browser | `width u32, height u32, rotation u32 (0\|90\|180\|270), pix u32 (1=I420), timestampNs i64` followed by tightly packed I420 planes (`w×h + 2×((w+1)/2)×((h+1)/2)` bytes; `w,h` ≤ 4096) |
| 3 CAP_VIDEO_ACK | browser → shell | empty (0 bytes): sent after each frame is consumed; the shell keeps at most 2 frames in flight and drops newer camera images under backpressure |

Either side closing the socket stops capture and releases the hardware
immediately. On `onStop` (LIFECYCLE 2) both the browser and the shell stop
all active captures and release camera/microphone devices.

## Frames

- On every surface size change, the browser creates a memfd holding 2
  RGBA buffers of the surface size and sends BUFFERS with it. It closes
  its own copy of the fd, keeps the mapping, and bumps `gen`. The shell
  maps the fd read-only.
- `Present` takes a free buffer (initially both), copies the region
  damaged since that buffer was last written (per-buffer damage
  tracking), then sends FRAME. The shell copies the buffer into an
  `ImageWriter` image of its Surface (format RGBA_8888, premultiplied,
  matching Go's RGBA so punched transparent holes reveal hardware video
  SurfaceViews underneath while overlays blend natively), queues it, and
  sends ACK for the buffer. The
  shell **must ACK every FRAME**, even one it could not draw (no
  surface, stale gen), or the browser runs out of buffers.
- While the app is stopped (LIFECYCLE 2), `Present` only records
  damage. On LIFECYCLE 3 (started) the browser repaints everything.
- `seq` echoes the seq of the latest input event the frame reflects
  (for latency measurement).

## Input mapping

- Touch: until the ui opts into raw `TouchEvent`s
  (`platform.TouchEventer`), `platform/android` recognises gestures
  itself and delivers what a desktop ui understands:
  - a tap is a left click;
  - a long press (450 ms) is a right click plus HAPTIC;
  - a drag sends pixel WheelEvents;
  - a fling sends decaying WheelEvents (time constant 0.33 s);
  - a pinch sends Ctrl+WheelEvents (page zoom);
  - a mouse tool passes through as mouse events.
- Keys: Android keycodes map to DOM `key` and `code` values. The shell
  sends `getUnicodeChar` with only Shift and Caps Lock applied, so
  Ctrl shortcuts carry the letter.
- Soft keyboard: COMPOSE becomes CompositionStart/Update, and COMMIT
  becomes CompositionEnd (when composing) plus a KeyEvent pair carrying
  the text, with `\n` turned into Enter. FINISH commits the preedit.
  DELETE, SELECT and REGION become `TextEditEvent`s (delete around the
  selection, set the selection, make existing text the composition; UTF-16
  offsets, as in the TEXT_INPUT text), which the engine applies to page
  fields and contenteditable, and the ui to the address bar, the find
  bar, the bookmark editor and the file dialog's path field. REGION takes the region's text
  from the last TEXT_INPUT sent, so a FINISH after it keeps that text.
  ACTION Next/Previous become TextEditFocusNext/Previous, other actions an
  Enter. Page fields describe themselves like the address bar: kind from
  type and inputmode (passwords as bullets; readonly and disabled fields
  are kind 0), action from enterkeyhint or Chrome's rules, 8 KiB of text
  around the caret. A contenteditable host is described with its text
  (blocks and `<br>` as `\n`, images as U+FFFC) and its preedit spliced
  in at the selection. Focus that a page sets during a user gesture opens
  the keyboard like a tap, and so does a long press in a field. An identical TEXT_INPUT without flag 1 is not sent
  twice. When only the action changes, the shell alternates the plain
  text field's input variation (normal, web edit text) so that the
  keyboard reloads its action key.
- BACK becomes `CommandEvent{CommandBack}`. The ui closes popups, leaves
  fullscreen or goes back in history, and otherwise calls
  `Backgrounder.MoveToBack`.
- LIFECYCLE becomes `LifecycleEvent` (plus FocusEvent on resume and
  pause). On `stopped` the ui saves the session at once: the process may
  be killed without further notice.
- TRIM becomes `MemoryPressureEvent`: Moderate for 5/10/20/40 and
  Critical for 15/60/80, followed by `debug.FreeOSMemory` 2 s later.
- INTENT becomes `OpenURLEvent`. A VIEW opens the URL in a new tab; a
  SEND opens the text as a URL when it is an http(s) URL, else as a
  search.

## Process supervision

- The child's exit status tells the shell what to do. Exit 0 means the
  browser quit on purpose, and the shell finishes the Activity. Any
  other exit, or a signal, is a crash. The shell keeps the last 64 KiB
  of the browser's stderr in `filesDir/crash/last.txt`, restarts it
  (at most 3 times a minute), and the session is restored.
- Android adjusts the app's `oom_score_adj` (0 in the foreground, 700 and
  up when cached) but not its children's, and SELinux keeps the browser
  from reading the shell's `/proc` entry. So the shell sends its own value
  (OOM_ADJ) after every lifecycle change and every 5 s while in the
  background. The browser writes it to `/proc/self/oom_score_adj`, so the
  low-memory killer ranks both processes alike (verified on Android 17:
  700/700 in the background, 0/0 in the foreground).
- When the socket closes, the browser emits CloseEvent, lets the ui save
  its session, and exits after at most 10 s. When the shell stops it
  (the app is finishing), it closes the socket first, sends SIGTERM 8 s
  later (the browser saves and exits within 10 s, status 143), and
  SIGKILL 11 s after that.
- Two browsers must never share the profile (it is flock-locked). A start
  while the previous child is still saving waits for its exit. When
  Android killed the shell process (an ANR, the memory killer) while its
  browser was still exiting, the new shell's first start looks for
  leftover `libombrine.so` processes (`/proc` lists only the app's own
  uid), stops them the same way (SIGTERM, then SIGKILL after 11 s), and
  only then starts a browser. If the profile is still locked after 10 s,
  the browser runs a temporary private session and logs "ombrine: the
  profile is in use by another browser instance: ...". The shell then
  shows a notice: Retry quits that session, stops the holder and starts
  again; Continue keeps the temporary session.

## iOS variant

On iOS, the Go browser is linked directly into the Swift shell as a
static archive (`libombrine.a` + `libombrine.h`, built with
`go build -buildmode=c-archive` from `cmd/browser/ios.go`). There is no
child process and no helper processes (no GPU helper, no media helper).

### Start-up and exported C entry points

The Swift shell creates an in-process `socketpair(AF_UNIX, SOCK_STREAM)`
and calls:

    int32_t OmbrineStart(int32_t fd, const char *dataDir, const char *cacheDir,
                         const char *lang, int64_t memLimitBytes, double scale);
    void OmbrineMemoryWarning(void);
    void OmbrineSetMemLimit(int64_t memLimitBytes);

- `OmbrineStart` validates `fd` (must be an open `AF_UNIX`, `SOCK_STREAM`
  socket), copies the length-bounded C strings (`dataDir`/`cacheDir` ≤
  4096 bytes, `lang` ≤ 1024 bytes), configures the iOS environment and
  memory budget, starts the browser in goroutines, and returns `0`
  immediately. Return codes and `fd` ownership:
  - `0`: started; Go takes ownership of `fd` (the shell must not close
    it).
  - `-1`: invalid `fd` (not an open `AF_UNIX` stream socket); Go does
    not close `fd` and the caller retains ownership.
  - `-2`: already started; Go does not close `fd` and the caller retains
    ownership.
  - `-3`: internal panic recovered at the cgo boundary; Go does not
    close `fd` and the caller retains ownership.
- There is no socket path, stdin token, or `SO_PEERCRED` check. The
  shell sends `HELLO` (`version=1`, iOS major version or `0` in `sdk`,
  empty token), to which Go replies with `HELLO(ProtocolVersion, pid)`,
  followed by `CONFIG` (sending `CONFIG` directly is also accepted).
- `OmbrineMemoryWarning` triggers an immediate critical memory-pressure
  pass (dropping shared caches, trimming tabs, discarding background
  tabs, and returning free heap pages to the OS).
- `OmbrineSetMemLimit` updates `GOMEMLIMIT` and mobile cache budgets
  when `os_proc_available_memory()` changes.
- When the socketpair closes, Go emits `CloseEvent`, closes the profile
  cleanly, detaches remaining frame buffers without unmapping them
  (bounded across reconnects, reclaimed by the OS on process exit), and
  returns without calling `os.Exit`.

### Frame buffers (`BUFFERS`, type 102)

On iOS, `BUFFERS` carries `nfds = 0` and extends the 24-byte header with
per-buffer addresses in the shared process address space (all fields
big-endian):

    w i32 | h i32 | stride i32 | gen u32 | nbuf u32 | size i32
    nbuf × { addr u64 | bufSize u64 }

- Pixel format is premultiplied RGBA8888 (`h × stride` bytes,
  `stride = w × 4`), matching Android and Go's `image.RGBA` (compatible
  with CoreGraphics `kCGBitmapByteOrder32Big | kCGImageAlphaPremultipliedLast`
  and Metal `MTLPixelFormatRGBA8Unorm` without copying or swizzling).
- Each buffer is allocated outside the Go heap via anonymous
  `syscall.Mmap` (`MAP_ANON | MAP_PRIVATE`), so each `addr` is
  page-aligned and the Go garbage collector never moves or frees it.
- After a resize, Go keeps the old generation's mappings alive until the
  shell sends `ACK` for a frame from a newer generation (`ack.gen > old.gen`)
  during a live connection, at which point Go unmaps all older retired
  generations. The shell must finish reading any old buffer before
  acknowledging a frame from the new generation. On disconnect, Go leaves
  remaining mappings in place (bounded across reconnects) so in-flight
  readers or CoreAnimation layers retaining a zero-copy `CGImage` cannot
  fault on unmapped memory.
- All other messages (`CONFIG`, `FRAME`, `ACK`, `TOUCH`, `KEY`,
  `COMMIT`, `COMPOSE`, `FINISH`, `DELETE`, `ACTION`, `SELECT`, `REGION`,
  `BACK`, `LIFECYCLE`, `TRIM`, `INTENT`, `REQUEST`/`REPLY`, `NETWORK`,
  `LOCALES`, `TEXT_INPUT`, `CLIP_SET`, `SECURE`, `HAPTIC`, etc.) keep
  the exact wire format defined above. `OOM_ADJ` is ignored on iOS.

### iOS video service

Owner decision 2026-12-27. REQUEST 9 takes the decimal string
`16777216` and an empty string. Swift returns a Unix stream socket
and a temporary file descriptor via SCM_RIGHTS. Both sides map the
file shared, with two 8 MiB channels and no arena. REQUEST 10 stops
the service without a reply. Audio is unchanged.

The socket carries media helper v1 messages (little-endian u32 length,
at most 64 KiB, then the message). The decode-only backend `iosvt`
accepts Hello, Probe, OpenDecoder, Decode, Flush, Close and Ping.
Each `iosvt` probe capability ends with an extra little-endian i64
maximum pixel count, in addition to the side limits.
Go parses the bitstream. For H.264 and HEVC the Decode sample starts
with a little-endian u32 count of parameter sets (at most 257), each
a little-endian u32 length and that many bytes (1–65535). The remaining
bytes are a CoreMedia sample with four-byte big-endian NAL lengths.
VP9 and AV1 samples use their original framing. VP9 and AV1 require
hardware support and a hardware-only VT session (iOS 17+), with Go
fallback. H.264 and HEVC may use OS software decoding.

Swift accepts two sessions per service, decodes synchronously and
holds at most one output pixel buffer at a time outside VT's internal
pools. Pictures are progressive 8-bit 4:2:0, at most 1920 per side
and 1920 × 1088 pixels. The reply contains zero or one tightly packed
I420 frame at channel offset zero. Go validates sizes and derives
strides, copies the frame and handles presentation order. Flush, backgrounding
and memory warnings invalidate sessions. Go resends parameter sets
on key frames so Swift can release those too. Decoder IDs remain valid
and the next foreground key frame recreates the session.

The Swift service runs inside the app, outside Go. On EOF or deadline,
`remote.Client` closes the transport and requests teardown. A restart
creates a fresh service, mapping and sessions after backoff. Three
failures within two minutes disable it. A stuck native call cannot be
forcibly stopped, so at most two service workers may coexist. A native
crash in the app process terminates the browser.

## Accessibility

Optional extension of protocol 1. No file descriptors. Each payload starts
with its own u32 version. Unsupported versions are ignored. The shell
requests a snapshot stream only while serving accessibility clients.
The subscription (23) selects the payload version for actions (24)
and updates (119). Only version 2 uses acknowledgments (25).

### Version 1 (iOS)

| Type | Direction | Payload after version |
| --- | --- | --- |
| 23 ACCESSIBILITY | shell → browser | u32 enabled (0 or 1) |
| 24 AX_ACTION | shell → browser | u32 tree, u64 node, u32 operation |
| 119 AX_WINDOW | browser → shell | u32 screenChanged, str announcement, u32 count, count records |

Each record has u32 tree, u64 node (opaque bit pattern), u32 flags,
four i32 device pixel edges (left, top, right, bottom) relative to the
drawing surface, then four strings in order (role, label, value, hint).
Roles use the strings from a11y.Role.String. Flags from low to high are
control, selected/checked/pressed, disabled, protected, live, adjustable,
editable, activatable. Protected records omit values and hints. The
announcement, label and value each allow 1024 UTF-8 bytes, role 64 and
hint 512. The 1 MiB frame limit still applies.

Each window replaces the last in reading order, with up to 512 visible
records from the chrome and its active document. Stop adding records
after reaching 512 KiB. Updates coalesce at 125 ms intervals. Preserve
element identity by the pair (tree, node). Actions target a published
pair. Surface scrolling uses tree and node zero. Operations 1–7 respectively activate, increment, decrement, scroll
up, down, left and right. Editing continues over TEXT_INPUT and the
existing input messages. Older shells need no changes.

### Version 2 (Android)

The virtual node encoder is in `platform/android/accessibility_wire.go`. No descriptors.
All messages start with extension version 2 and session ID (two u32s).
The shell chooses a fresh nonzero session for each new subscription.
Ignore stale sessions and unknown versions. All numbers below are 32-bit
integers except where marked, with signed coordinates and offsets.

| Type | Direction | Name | After the prefix |
|---|---|---|---|
| 23 | shell → Go | AX_ENABLE | empty, session 0 disables |
| 24 | shell → Go | AX_ACTION | id, operation, start, end, value str |
| 25 | shell → Go | AX_ACK | empty |
| 119 | Go → shell | AX_UPDATE | focus ID (0 none), count, IDs, change count, records, notice count, notices |

AX_ENABLE discards the old snapshot. ACK each applied update before
Go sends another. Re-enable with a new session to recover from a bad
delta. IDs are positive and session-local. The ID list gives the entire
current window in parent-before-child order. Drop unlisted IDs, keep
unchanged records and derive children in list order by parent ID.

    record = id, parent (0 host), role str, name str, description str,
             value str, states u64, actions, left, top, right, bottom,
             selectionStart, selectionEnd, rows, columns, row, column,
             rowSpan, columnSpan, password, hasRange, min f32, max f32, now f32
    notice = id, scrolled (1 scroll, 0 announcement), text str

Roles use a11y.Role.String(), states and actions use the a11y.State
and ActionSet bits at version 2. Bounds are clipped surface pixels.
Add the view's current screen origin when queried. Selection uses rune
offsets (-1 absent). Passwords omit value, description and selection.
Operations use the a11y.ActionKind values 1 click, 2 focus, 4 set text,
5 set selection, 7 reveal, 9 expand, 10 collapse, 13 context menu,
plus 101 forward and 102 backward for scroll or range adjustment.
Page scrolling uses 80% of the CSS viewport in either direction.
A click counts as a tap for soft keyboard requests. Accessibility
focus belongs to the shell and may request reveal.

At most 1024 IDs and 768 KiB of records per window, eight notices,
64 bytes per role, 1024 per label, description or notice and 8192 per
value (including actions). The outer 1 MiB limit still applies. Traversal
visits at most 65536 entries across 32 trees and 96 levels per pass.


### Foreground location (extension version 1)

All location messages carry zero descriptors and start with two u32 values,
version 1 and a nonzero subscription ID unique to the connection. Ignore
unknown versions and stale replies. At most eight subscriptions may be
active. Only start after browser permission. Suspend sensors in the
background and release all subscriptions on disconnect.

| Direction | Type | Remaining payload |
| --- | --- | --- |
| Browser to shell | 120 START | precise and high accuracy, each a u32 boolean |
| Browser to shell | 120 STOP | empty |
| Shell to browser | 26 POSITION | Unix milliseconds (u64), then seven big-endian IEEE 754 doubles for latitude, longitude, accuracy, altitude, vertical accuracy, heading and speed |
| Shell to browser | 27 ERROR | terminal u32 code, 1 for denial or 2 for unavailable |

Coordinates are WGS84 degrees, distances metres, heading degrees clockwise
from north and speed metres per second. NaN marks missing optional fields
(the last four doubles only). POSITION is exactly 72 bytes including the
extension header. No site names or URLs cross this interface.

START and STOP share type 120: payload length 16 starts a subscription,
length 8 stops it. Reject every other length. Type 121 is reserved.
