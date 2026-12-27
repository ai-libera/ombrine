# Building and Distributing Ombrine `.deb` Packages

This directory builds `.deb` binary packages for Debian, Ubuntu, and
derivatives using `dpkg-dev` directly (`debian/rules` requires no `debhelper`
or `dh-golang` packages).

## Prerequisites

- **Debian build tools:** `dpkg-dev` (>= 1.19.0), `make`, `gzip`, `tar`, and
  `binutils` (`readelf`). On Debian or Ubuntu:

  ```sh
  sudo apt install dpkg-dev make gzip tar binutils
  ```

- **Go toolchain:** the Go version specified in `go.mod` (`1.27.5` or later)
  in `PATH` (or `/usr/local/go/bin`, or passed via `GO=/path/to/go`).
  `golang-go` is intentionally omitted from `Build-Depends` in
  `debian/control` so `dpkg-buildpackage` works without `-d` on Debian and
  Ubuntu releases whose packaged `golang-go` is older than `go.mod`.
- **Go modules:** run `go mod download` once while online; subsequent builds
  work offline from the module cache.

## Building `.deb` packages

Run all commands from the **repository root** (one level above `debian/`).
`dpkg-buildpackage` writes the resulting `.deb`, `.buildinfo`, and `.changes`
files into the **parent directory** (`../`).

### Standard release build (host architecture)

```sh
dpkg-buildpackage -b -uc -us
```

Produces `../ombrine_<version>_<arch>.deb` (for example,
`../ombrine_0.3.0-1_amd64.deb`) with profile-guided optimization
(`cmd/browser/default.pgo`), VA-API hardware video support, and sandboxed
EGL/GLESv2 GPU WebGL helper support.

### Cross-building for another architecture (e.g. `arm64`)

Because Ombrine builds with `CGO_ENABLED=0`, cross-compiling a `.deb` needs no
C cross-compiler or foreign `libc6-dev` packages:

```sh
dpkg-buildpackage -b -uc -us -a arm64
```

Produces `../ombrine_<version>_arm64.deb`. Supported Debian architectures in
`debian/rules` include `amd64`, `arm64`, `i386`, `armhf`, `armel`, `riscv64`,
`ppc64el`, `s390x`, `mips64el`, and `loong64` (note that VA-API and the GPU
helper exist only on `amd64` and `arm64`; other architectures build
statically).

### Fast development / CI test build (skip PGO)

```sh
DEB_BUILD_OPTIONS=noopt dpkg-buildpackage -b -uc -us
```

(Equivalently, `PGO=off dpkg-buildpackage -b -uc -us`.)

### Static variant (no `libc6`, no VA-API, no GPU WebGL)

To build a completely static Linux binary (`-tags "novaapi nogpu"`):

```sh
OMBRINE_STATIC=1 dpkg-buildpackage -b -uc -us
```

(Or `DEB_BUILD_PROFILES=pkg.ombrine.static dpkg-buildpackage -b -uc -us`.)

### All supported build options and environment variables

| Variable / Option | Effect |
|---|---|
| `DEB_BUILD_OPTIONS="parallel=N"` | Pass `-p N` to `go build` (`dpkg-buildpackage` sets this automatically from CPU count unless `-J` overrides it). |
| `DEB_BUILD_OPTIONS="noopt"` or `PGO=off` | Disable PGO (`-pgo=off`) for faster builds. |
| `DEB_BUILD_OPTIONS="nostrip"` | Keep symbol and DWARF debug tables (omits `-s -w` from `-ldflags`). |
| `DEB_BUILD_OPTIONS="nocheck"` | Skip the post-build `ombrine -dump about:version` sanity check on native builds. |
| `OMBRINE_STATIC=1` | Build static binary (`-tags "novaapi nogpu"`, `Variant=novaapi`, empty `shlibs:Depends`). |
| `GO=/path/to/go` | Override the `go` executable used by `debian/rules`. |
| `GOTOOLCHAIN=local` | Use the locally installed Go toolchain instead of pinning the exact `go.mod` version string (`go1.27.5`). |

### Cleaning build artifacts

```sh
debian/rules clean
```

Removes `debian/.build/`, `debian/ombrine/`, `debian/files`, and
`debian/*.substvars`. All of these paths are listed in `debian/.gitignore`, so
building inside a git checkout never causes Go to mark the binary
`vcs.modified=true`.

## What the package installs

| Installed path | Purpose |
|---|---|
| `/usr/bin/ombrine` | Main browser executable (GUI, `-text`, `-dump`, headless, and `-mcp`). |
| `/usr/share/applications/org.ombrine.Ombrine.desktop` | XDG desktop launcher (HTTP/HTTPS/HTML MIME handlers, Wayland `app_id`, and X11 `StartupWMClass`). |
| `/usr/share/icons/hicolor/{16..512}x{16..512}/apps/org.ombrine.Ombrine.png` | Raster application icons generated via `cmd/mkicons -xdg`. |
| `/usr/share/icons/hicolor/scalable/apps/org.ombrine.Ombrine.svg` | Scalable vector application icon. |
| `/usr/share/metainfo/org.ombrine.Ombrine.metainfo.xml` | AppStream metadata for GNOME Software, KDE Discover, and `apt`. |
| `/usr/share/man/man1/ombrine.1.gz` | Manual page (`man ombrine`). |
| `/usr/share/doc/ombrine/copyright` | Machine-readable Debian copyright file (DEP-5). |
| `/usr/share/doc/ombrine/THIRD_PARTY_NOTICES.md.gz` | Full third-party notices and license texts (matching `about:credits`). |
| `/usr/share/doc/ombrine/README.md.gz` | Project overview. |
| `/usr/share/doc/ombrine/changelog.gz` | Upstream `CHANGELOG.md`. |
| `/usr/share/doc/ombrine/changelog.Debian.gz` | Debian package changelog. |

On installation (`postinst`) and removal (`prerm`), the package registers and
unregisters `/usr/bin/ombrine` with `update-alternatives` for
`x-www-browser` and `gnome-www-browser` at priority `40` (with slave manual
page links). Desktop database and icon cache updates run automatically via
standard `dpkg` file triggers.

## Installing, inspecting, and removing

```sh
# Inspect metadata and file listing before installing
dpkg-deb -I ../ombrine_0.3.0-1_amd64.deb
dpkg-deb -c ../ombrine_0.3.0-1_amd64.deb

# Install (apt resolves Depends and Recommends from configured repositories)
sudo apt install ../ombrine_0.3.0-1_amd64.deb

# Remove the package (leaves user profiles in ~/.local/share/ombrine untouched)
sudo apt remove ombrine
```

## Updating for a new release

1. Prepend a new entry at the top of `debian/changelog` (keep RFC 2822 date
   format and **two spaces** before the date in the `-- Maintainer` trailer;
   use the release commit's timestamp for reproducible builds):

   ```text
   ombrine (0.4.0-1) unstable; urgency=medium

     * New upstream release 0.4.0.

    -- Ombrine Maintainers <ombrine@users.noreply.github.com>  Mon, 18 Jan 2027 12:00:00 +0000
   ```

   (`dch -v 0.4.0-1 "New upstream release 0.4.0."` from `devscripts` automates
   this if installed.)
   - For pre-releases, use `~` in the Debian version so `dpkg` orders it
     before the final release (e.g. `0.4.0~rc.1-1`); `debian/rules` converts
     `~` to `-` (`0.4.0-rc.1`) for `internal/buildinfo.Version`.
   - For packaging-only fixes without a new upstream tag, bump the Debian
     revision (`0.4.0-2`).

2. Add a matching `<release version="0.4.0" date="YYYY-MM-DD" />` entry under
   `<releases>` in `debian/org.ombrine.Ombrine.metainfo.xml`.

3. Commit the changes cleanly before building so Go stamps the release commit
   with `vcs.modified=false`.

## Reproducibility and distribution

`debian/rules` mirrors `scripts/release.sh`'s determinism guarantees:

- `CGO_ENABLED=0`, `GOAMD64=v1`, `GOARM64=v8.0`, `GOTOOLCHAIN` pinned to
  `go.mod`, `-trimpath`, and `-ldflags "-s -w -buildid= ..."`
- `SOURCE_DATE_EPOCH` taken from the top `debian/changelog` entry (used for
  `BuildDate`, file mtimes, and `.deb` archive headers)
- Fixed `root:root` ownership (`--root-owner-group`), normalized `0755`/`0644`
  permissions, `gzip -9nc` (no embedded timestamps), and `LC_ALL=C` sorted
  `DEBIAN/md5sums`

Two builds of the same commit with the same Go toolchain and `dpkg-dev`
produce byte-identical `.deb` files (`sha256sum` matches).

### Distributing `.deb` files

- **Direct download (GitHub Releases):** build both `amd64` and `arm64`
  packages (`dpkg-buildpackage -b -uc -us` and
  `dpkg-buildpackage -b -uc -us -a arm64`), include
  `ombrine_<version>_amd64.deb` and `ombrine_<version>_arm64.deb` in
  `SHA256SUMS`, and upload them alongside the `.tar.gz` archives. Users
  verify with `sha256sum -c --ignore-missing SHA256SUMS` and install with
  `sudo apt install ./ombrine_<version>_<arch>.deb`.
- **Signed `.changes` / APT repository (optional):** remove `-uc -us` (or run
  `debsign` on the `.changes` file) to sign builds with a GPG key, and publish
  with `reprepro` or `aptly` if you decide to host an APT repository later.
