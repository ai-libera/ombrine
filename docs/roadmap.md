# Roadmap

Our plans for Ombrine, roughly in order. The
[changelog](../CHANGELOG.md) says what actually shipped. Ideas, bug
reports and help are welcome on
[GitHub](https://github.com/ombrine/ombrine/issues).

Some rules don't change: no C libraries for untrusted input, no
just-in-time compiler for JavaScript (see the [FAQ](faq.md)), no
telemetry, no automatic updates.

## 0.3

This section records the original plan for 0.3. See the changelog for
the features and fixes that made it into the release.

### Speed

The main theme. Several ideas come from studying other independent
engines (Ladybird, Servo, Hermes, QuickJS, goja, Boa, NetSurf); the
details are in the TODO files of the packages concerned.

- **JavaScript.** Smaller values in the interpreter (16 or 24 bytes
  instead of 32), the prototype stored in object shapes so property
  caches stay valid longer, shape transitions that don't keep dead
  shapes alive, object literals built from a template, more compact
  regular expression code, and faster `JSON.parse`.
- **Styles and layout.** Elements with the same style share it instead
  of computing it again, finer invalidation when a page changes (also
  for `:has()`), caches for shadows and rounded corners, and leaner
  internal structures.
- **Images.** Read only an image's size at first, and decode it when it
  comes near the screen.
- **3D graphics.** Show GPU-rendered WebGL frames without copying them,
  for a steady 60 frames per second.
- **Phones.** Smoother touch scrolling: the app moves an already
  rendered area itself while the engine draws the edges.

### Web compatibility

- More standards fixes found while comparing Ombrine with other
  browsers: Fetch Metadata headers, behavior across frames, Trusted
  Types, event properties.
- `getComputedStyle` lists and values closer to the standards.
- Acid3 at 100/100.
- A full web-platform-tests run, and results on
  [wpt.fyi](https://wpt.fyi) (this needs WebDriver support).

### Security

- Certificate Transparency: refuse certificates that public CT logs
  don't know about, once we have a log list we may use.

### Data use

- On a metered connection, put off refreshing the filter and threat
  lists until the device is back on an unmetered network.

### iPhone and iPad

After the 0.2 preview, the plan was to work on the following items.

- Sound, camera and microphone, and downloads to Files.
- Keyboard and input-method polish.
- Memory behavior on real devices, including 3 GB iPads.

### The web version

- Profiles in the web version.
- Pairing a phone with the web version.

## 0.4

This section records the original plan for 0.4. See the changelog for
the features and fixes that made it into the release; the rest moved to
0.5.

### Long-lived tabs

Some people keep tabs open for weeks, sometimes hundreds of them. Memory
Saver already unloads tabs left unused. Next:

- Bring an unloaded tab back as it was: scroll position, form contents
  and media position.
- Restore large sessions quickly after a restart, loading each tab only
  when it's opened.
- Keep the tab strip, tab search and session saving fast with hundreds
  or thousands of tabs.
- Stay stable over days of use: long-running memory tests, and slowing
  timers further in background tabs.

### Site controls

One button in the toolbar for everything a site may do, in place of the
separate JavaScript, pin and content-blocking buttons:

- JavaScript stays one tap away, and the button still shows at a glance
  whether scripts run on the page.
- The settings that matter for the site come first: JavaScript, content
  blocking and the site's data, then the permissions the site has asked
  for (camera, microphone, location, notifications and others).
- More per-site choices: hardware video, autoplay with sound, pop-ups,
  access to devices on your local network, and keeping or clearing the
  site's data when you leave.
- The same panel on phones, held upright or sideways.

### Certificates

A certificate manager in Settings, kept per profile:

- List the root certificates the system trusts, with a search field.
- Show the details of any certificate: who it belongs to, who issued
  it, its validity dates, fingerprints and what it may be used for.
- Turn off a selection of root certificates, or all of them, and turn
  them back on. Sites that depend on a turned-off root then show a
  certificate error.
- Open the same details from a site's information panel.
- Optionally check certificates against Certificate Transparency
  logs. This is off by default. You choose the list of logs.

### Display and sound

- Adjust display scaling and text size on every platform.
- Play sound on iOS and let sites use the camera and microphone
  with your permission.

### Web compatibility and testing

- Reach 100/100 on the Acid3 browser test.
- Help sites read the styles applied to a page with
  `getComputedStyle`. Support sites that use Fetch Metadata to check
  where requests come from and Trusted Types to prevent script injection.
- Speed up pages that run a lot of JavaScript by improving the
  interpreter.
- Let developers run automated browser tests with WebDriver.

### Security updates

- Check for security updates by reading a signed notice on the
  project site. The browser never downloads an update.

## 0.5

This section records the original plan for 0.5. Developer tools,
phone text sizing and more interpreter speed-ups shipped. See the
changelog for the complete list.

## 0.6

- Sound, camera and microphone on iOS.
- Trusted Types and smoother video on older phones.
- Pointer Lock, for games that steer with the mouse.

## Later

- Remaining items in the packages' TODO files.
- Ideas from the community: open an issue.
