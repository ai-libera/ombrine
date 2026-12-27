# Updating Ombrine

Ombrine checks for security updates weekly by default in every privacy
preset. **Turn off weekly checks** on the welcome page or choose **Off**
in **Settings › About** or `about:version`. You can always press
**Check for updates now** there. See [what is sent](privacy.md#security-update-checks).

The check retrieves signed release information from ombrine.org in regular
windows (private windows never check for updates). Ombrine compares your
version locally. It rejects lower manifest counters, requires an equal
counter to match the SHA-256 digest of the previously accepted manifest,
and rejects manifests that are expired or valid more than 31 days ahead
(newly signed manifests expire after 30 days, which bounds how long an
unchanged manifest can be replayed if a newer release is withheld). A
security update found automatically shows a bar once per release. Choose
**Details** to read the severity, what could happen and how the update
helps. A routine new release appears in About without a bar. If a check
fails, try again. A failure says nothing about whether your version is
safe.

**Open download page** takes you to the [project download page](https://ombrine.org/download.html).
You choose the package and install it yourself. The check never downloads
or runs a program.

## See which version you have

Type `about:version` in the address bar. It shows the version, the commit
it was built from, the build date, the Go version, the build tags, the
system and architecture, the User-Agent and the profile folder. Under
**Features** it lists the state of JavaScript, content blocking,
third-party cookies, Global Privacy Control, WebRTC, hardware video and the
HSTS preload list.

The old-build reminder after 180 days uses the build date alone.
Development builds without a comparable version can display the latest
release and verify its files.

## Download the new release

On the [releases page](https://github.com/ombrine/ombrine/releases), open
the newest release and download, into one folder:

- the package for your system (the same one you installed from, see
  [Getting started](getting-started.md#install-ombrine)):
  - Linux: `ombrine-VERSION-linux-amd64.tar.gz` or
    `ombrine-VERSION-linux-arm64.tar.gz`, or the static build
    `ombrine-VERSION-linux-amd64-static.tar.gz` or
    `ombrine-VERSION-linux-arm64-static.tar.gz`, or on Debian and Ubuntu
    `ombrine-VERSION-linux-amd64.deb`;
  - Windows: `ombrine-VERSION-windows-amd64-setup.exe` (x64 only).
    For portable copies on x64 or ARM64,
    use `ombrine-VERSION-windows-amd64.zip` or `ombrine-VERSION-windows-arm64.zip`;
  - macOS: `ombrine-VERSION-macos.zip` (one app for Apple silicon and
    Intel Macs);
  - Android: `ombrine-VERSION-android.apk`;
  - iPhone and iPad: `ombrine-VERSION-ios-unsigned.ipa`. Verify and sign it
    yourself as described in [Updating on iOS](ios-install.md#updating-ombrine).
- `SHA256SUMS` (the SHA-256 checksum of every file of the release).

Read the release notes too: they say when a release fixes a security
problem.

## Verify the download

In an installed copy with update checks, open **Settings › About**, press
**Check for updates now** and wait for a successful result. Choose
**Verify a downloaded file** and pick the original archive, installer,
APK or IPA before extracting, signing or running it. Ombrine streams up
to 1 GiB locally and checks for cancellation between 64 KiB reads (a
stalled filesystem open or read can delay cancellation, and mobile
system pickers may stage a copy before hashing begins). Nothing is
uploaded. Check the reported filename and version against the package
you intended to install, even if you renamed it. A match means the size and SHA-256 agree with
the latest manifest signed by the project, wherever the file came from.
If they don't match or verification fails, don't install the file.
Older releases aren't included. Try a fresh download of the latest release.

**Show checksums** lists the signed sizes and hashes for manual comparison.
You can also use `SHA256SUMS` for the commands below. That text file
alone detects corruption but someone who replaces it and the archives
could fool the check. Compare with the signed values when possible.

Run the commands in the folder you downloaded to.

On Linux:

```sh
sha256sum -c --ignore-missing SHA256SUMS
```

On macOS:

```sh
grep ' ombrine-VERSION-macos.zip$' SHA256SUMS | shasum -a 256 -c
```

Both must print `OK` for your archive. For Windows, use PowerShell
with the name of the file you downloaded.

```powershell
(Get-FileHash .\ombrine-VERSION-windows-amd64-setup.exe -Algorithm SHA256).Hash.ToLower()
Select-String -SimpleMatch 'ombrine-VERSION-windows-amd64-setup.exe' .\SHA256SUMS
```

The two hashes must be the same. Anything else means the file is not the
one that was published: don't use it, and download it again.

Replace `VERSION` with the release's version number, for example `0.4.0`.

As an optional extra check: if the release notes on GitHub also show the
checksum of your file, compare it with the one you computed. It's the
same release page, so this mostly catches a mix-up of files, not a
compromised account.

## Replace the program

Close Ombrine first (all its windows). Then:

- **Linux.** Unpack the archive and put the new `ombrine` where the old one
  was, for example:

  ```sh
  tar xf ombrine-VERSION-linux-amd64.tar.gz
  install -m 755 ombrine ~/bin/ombrine
  mkdir -p ~/bin/fonts && cp fonts/* ~/bin/fonts/
  ```

  With the Debian package, install the new one over the old one:
  `sudo apt install ./ombrine-VERSION-linux-amd64.deb`.

- **Windows.** On x64, run the new installer to update in place. For a portable
  copy, extract the ZIP and copy the new files over the old ones.
- **macOS.** Unzip the archive and drag the new **Ombrine** to your
  Applications folder; choose **Replace**. As with the first install, macOS
  may ask you to allow the app once in **System Settings › Privacy &
  Security**.
- **Android.** Install the new APK over the old one, with
  `adb install -r ombrine-VERSION-android.apk` or by opening it on the
  phone (see [Getting started](getting-started.md#android)). Android
  installs an update only if it is signed with the same key as the app
  you have. If it refuses (adb says `INSTALL_FAILED_UPDATE_INCOMPATIBLE`),
  the new APK was signed with another key, for example a development
  build: find out where it comes from before you do anything else.
  Uninstalling the old app would let it install, but it also deletes
  Ombrine's data on the phone (bookmarks, history, settings).
- **iPhone and iPad.** Follow the [sideloading instructions](ios-install.md#updating-ombrine)
  for your installation method.

Start Ombrine and open `about:version` to see the new version.

## Your profile carries over

Your bookmarks, history, passwords, cookies, settings and open tabs are
kept in your profile folder, which is separate from the program (see
[Profiles](profiles-containers.md#find-your-profile-folder)). Replacing the
program doesn't touch it: the new version opens the same profile and picks
up where you left off.

Going back to an older version isn't guaranteed to work with a profile that
a newer one has used. Before a big update you can make a backup in
**Settings › You and your data › Back up and restore**
([how](profiles-containers.md#back-up-and-restore-a-profile)).

## Your own build

If you build Ombrine from source ([Building](building.md)), update the
source and build again:

```sh
git pull
go build -o ombrine ./cmd/browser
```

`about:version` shows the commit you built from. Without a release version
set at build time it says "development build", and its build date is the
time of the last commit, so the old-build note appears 180 days after that
commit. There is no `SHA256SUMS` to check for your own build: you trust the
source you built from. To check a release build against the source instead,
the release's `BUILDINFO.txt` has the exact build commands
([Releasing](releasing.md)).

## The HSTS preload list

Ombrine has a built-in list of sites that must always be opened over HTTPS
(the HSTS preload list). It is part of the program and is updated with each
release, so updating Ombrine also updates the list. `about:version` shows
how many hosts it has. Older versions could refresh the list from a release
server; that is gone, and a `HSTS Preload Update.json` file they left in
the profile is no longer read (you can delete it).
