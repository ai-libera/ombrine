#!/bin/sh
# scripts/release.sh: build Ombrine release archives reproducibly.
#
#   scripts/release.sh [options] TARGET...
#   scripts/release.sh sign-apk -keystore FILE [options] APK
#   scripts/release.sh verify OUTDIR [OUTDIR2]
#
# Run it from a clean git checkout of the release tag. It writes the
# archives, BUILDINFO.txt and SHA256SUMS into OUTDIR. It never deletes
# anything: intermediate files go to a fresh directory under WORKDIR,
# which it leaves behind for you to inspect or remove. See
# docs/releasing.md. Run with -h for the options.
set -eu

usage() {
	cat <<'EOF'
Usage: scripts/release.sh [options] TARGET...
       scripts/release.sh sign-apk -keystore FILE [-alias NAME]
                          [-pass-file FILE] [-o OUTDIR] [-f] APK
       scripts/release.sh update-manifest OUTDIR
       scripts/release.sh sign-manifest -keystore FILE [-alias NAME] [-pass-file FILE]
       scripts/release.sh verify OUTDIR [OUTDIR2]

Builds the Ombrine release files for the selected targets into OUTDIR,
plus BUILDINFO.txt (the exact build commands) and SHA256SUMS (sha256sum
format, sorted by name, covering every file at the top of OUTDIR). The
top level of OUTDIR is exactly what to upload to the GitHub Release.

Targets:
  linux-amd64      ombrine-V-linux-amd64.tar.gz (VA-API, needs glibc) and
                   ombrine-V-linux-amd64-static.tar.gz (static, no hw video)
  linux-arm64      the same for arm64
  deb-amd64        ombrine-V-linux-amd64.deb (Debian/Ubuntu package of the
                   linux-amd64 binary, built from debian/ with
                   dpkg-buildpackage; package version V-1)
  windows-amd64    ombrine-V-windows-amd64.zip and -setup.exe (NSIS 3.11+)
  windows-arm64    ombrine-V-windows-arm64.zip
  macos-universal  ombrine-V-macos.zip (Ombrine.app, arm64 + amd64)
  macos-arm64      ombrine-V-macos-arm64.zip (Apple silicon only)
  macos-amd64      ombrine-V-macos-amd64.zip (Intel only)
  web              ombrine-V-web-linux-amd64.tar.gz,
                   ombrine-V-web-linux-arm64.tar.gz,
                   ombrine-V-web-macos.zip (universal tools),
                   ombrine-V-web-windows-amd64.zip
                   (browser.wasm.gz, wasmdemo, wsproxy, README.txt)
  android-unsigned unsigned/ombrine-V-android-unsigned.apk (arm64-v8a +
                   x86_64, zipaligned, reproducible; not installable until
                   signed with sign-apk; not in SHA256SUMS)
  android          android-unsigned, then signed with the release key
                   (-keystore, see below) into ombrine-V-android.apk; with
                   -debug-key, signed with the development key into
                   debug/ombrine-V-android-debug.apk (never publish it)
  ios              ombrine-V-ios-unsigned.ipa (ios/arm64, unsigned; runs
                   only on macOS with Xcode; not part of all; users sign
                   it themselves)
  desktop          linux-amd64 linux-arm64 windows-amd64 windows-arm64
                   macos-universal deb-amd64
  all              desktop + android-unsigned (ios runs on macOS with
                   Xcode; web is separate)

Options:
  -v VERSION   release version, e.g. 0.1.0 (default: git describe of the
               latest v* tag, without the "v"; fails if there is no tag)
  -o OUTDIR    output directory (default: $HOME/ombrine-release/VERSION);
               it must not exist or be empty, unless -f is given
  -w WORKDIR   where each run makes a fresh build directory (default:
               OUTDIR's parent directory/work); never cleaned up
  -f           write into an existing OUTDIR: overwrite files of the same
               name in place, add this run to BUILDINFO.txt (same commit
               only) and refresh SHA256SUMS; other files are kept
  -c CODE      Android versionCode / iOS CFBundleVersion
               (default: MAJOR*10000+MINOR*100+PATCH)
  -debug-key   android: sign with the development key (a debug build)
  -keystore FILE, -alias NAME, -pass-file FILE
               android and sign-apk: the release signing key, its alias
               (default ombrine) and a file whose first line is the
               keystore password (default: apksigner asks for it). Also
               from OMBRINE_APK_KEYSTORE, OMBRINE_APK_KEY_ALIAS and
               OMBRINE_APK_PASS_FILE.
  -allow-dirty build from a tree with uncommitted or untracked files
               (the binaries then record vcs.modified=true)
  -h           print this help

sign-apk signs an unsigned APK (APK Signature Scheme v2 + v3) into
OUTDIR/ombrine-V-android.apk, prints the certificate's SHA-256
fingerprint, notes it in BUILDINFO.txt and refreshes SHA256SUMS. OUTDIR
defaults to the release directory the APK came from. It needs only
apksigner (in PATH or ANDROID_SDK) and sha256sum, not the source tree.

verify checks OUTDIR's SHA256SUMS, BUILDINFO.txt, file coverage and
archive licence files. With a second directory OUTDIR2, it verifies
both and checks that SHA256SUMS and BUILDINFO.txt are byte-identical
across independent builds. ZIP checks need unzip or python3.

Sign every release with the same key: Android installs an update only
when it is signed with the key of the installed app. A lost key means
that every user must uninstall (losing their data) to update.

Environment: GO (go command, default go), TAR (GNU tar, default tar),
ANDROID_SDK (or ANDROID_HOME: the Android SDK, for the android targets),
PGO=off (build without the cmd/browser/default.pgo profile: about 3%
slower, faster to build; BUILDINFO.txt records it).
EOF
}

die() {
	printf 'release.sh: %s\n' "$*" >&2
	exit 1
}

note() {
	printf '== %s\n' "$*" >&2
}

umask 022
export LC_ALL=C TZ=UTC

GO=${GO:-go}
TAR=${TAR:-tar}

# ---- shared helpers ---------------------------------------------------

need() {
	command -v "$1" >/dev/null 2>&1 || die "$1 is required${2:+ ($2)}"
}

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$@"; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$@"; }
else
	die "sha256sum (or shasum) is required"
fi

# shquote ARG: ARG quoted for a POSIX shell when it needs it.
shquote() {
	case $1 in
	'' | *[!A-Za-z0-9_./=:@%+,-]*) printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")" ;;
	*) printf '%s' "$1" ;;
	esac
}

# Recompute the manifest from the release directory in LC_ALL=C order.
# Never follow paths supplied by a checksum file.
release_sums() (
	cd "$1" || exit 1
	set --
	for f in *; do
		[ -f "$f" ] && [ "$f" != SHA256SUMS ] || continue
		case $f in -* | *[!A-Za-z0-9._+-]*) die "unexpected release filename: $f" ;; esac
		[ ! -L "$f" ] || die "unexpected symlink: $f"
		set -- "$@" "$f"
	done
	[ "$#" -gt 0 ] || die "nothing to checksum in $PWD"
	sha256 "$@"
)

writesums() {
	sums=$(release_sums "$1") || die "sha256 failed in $1"
	printf '%s\n' "$sums" >"$1/SHA256SUMS"
	(cd "$1" && sha256 -c SHA256SUMS >/dev/null) || die "SHA256SUMS self-check failed in $1"
	note "wrote and verified $1/SHA256SUMS ($(printf '%s\n' "$sums" | wc -l | tr -d ' ') files)"
}

# verify_dir DIR: check SHA256SUMS, BUILDINFO.txt, exact top-level file
# coverage, and licence files inside archives.
verify_dir() {
	d=$1
	[ -d "$d" ] || die "no such directory: $d"
	[ -f "$d/SHA256SUMS" ] || die "missing $d/SHA256SUMS"
	[ -f "$d/BUILDINFO.txt" ] || die "missing $d/BUILDINFO.txt"
	sums=$(release_sums "$d") || die "sha256 failed in $d"
	printf '%s\n' "$sums" | cmp -s - "$d/SHA256SUMS" ||
		die "SHA256SUMS in $d does not match top-level files"
	for f in "$d"/*.tar.gz "$d"/*.zip; do
		[ -f "$f" ] || continue
		if [ "${f##*.}" = gz ]; then
			entries=$("$TAR" -tzf "$f") || die "cannot read tar archive $f"
		elif command -v unzip >/dev/null 2>&1; then
			entries=$(unzip -Z1 "$f") || die "cannot read zip archive $f"
		elif command -v python3 >/dev/null 2>&1; then
			entries=$(python3 -c 'import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as z:
    for n in z.namelist():
        print(n)' "$f") || die "cannot read zip archive $f"
		else
			die "verifying $f requires unzip or python3"
		fi
		names=$(printf '%s\n' "$entries" | awk -F/ '{print $NF}')
		for req in LICENSE THIRD_PARTY_NOTICES.md; do
			printf '%s\n' "$names" | grep -Fxq "$req" || die "$f is missing $req"
		done
	done
	note "verified $d ($(wc -l <"$d/SHA256SUMS" | tr -d ' ') files)"
}

# apksigner_cmd: apksigner from ANDROID_SDK's build-tools, else PATH.
apksigner_cmd() {
	sdk=${ANDROID_SDK:-${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}}
	if [ -n "$sdk" ] && [ -x "$sdk/build-tools/${BUILD_TOOLS:-37.0.0}/apksigner" ]; then
		printf '%s\n' "$sdk/build-tools/${BUILD_TOOLS:-37.0.0}/apksigner"
	elif command -v apksigner >/dev/null 2>&1; then
		command -v apksigner
	else
		die "apksigner is required (Android SDK build-tools; set ANDROID_SDK or put it in PATH)"
	fi
}

# check_key: validate -keystore / -pass-file without printing secrets.
check_key() {
	[ -n "$keystore" ] || die "no signing key: pass -keystore FILE (or set OMBRINE_APK_KEYSTORE)"
	if [ ! -f "$keystore" ] || [ ! -r "$keystore" ]; then
		die "cannot read the keystore $keystore"
	fi
	if [ -n "$passfile" ]; then
		[ -r "$passfile" ] || die "cannot read the password file $passfile"
	fi
}

# sign IN OUT: sign IN with the release key into OUT (v2 + v3, no v1:
# minSdk is 29; no v4 .idsig file). Sets $cert to the SHA-256 of the
# signing certificate.
sign() {
	as=$(apksigner_cmd)
	note "apksigner sign (key alias $keyalias)"
	if [ -n "$passfile" ]; then
		"$as" sign --ks "$keystore" --ks-key-alias "$keyalias" --ks-pass "file:$passfile" \
			--v1-signing-enabled false --v2-signing-enabled true --v3-signing-enabled true \
			--v4-signing-enabled false --out "$2" "$1"
	else
		"$as" sign --ks "$keystore" --ks-key-alias "$keyalias" \
			--v1-signing-enabled false --v2-signing-enabled true --v3-signing-enabled true \
			--v4-signing-enabled false --out "$2" "$1"
	fi
	"$as" verify "$2" || die "apksigner verify failed for $2"
	cert=$("$as" verify --print-certs "$2" | sed -n 's/.*certificate SHA-256 digest: //p' | head -n 1)
	[ -n "$cert" ] || die "could not read the signing certificate of $2"
}

keystore=${OMBRINE_APK_KEYSTORE:-}
keyalias=${OMBRINE_APK_KEY_ALIAS:-ombrine}
passfile=${OMBRINE_APK_PASS_FILE:-}
outdir=
force=0
cert=

if [ "${1:-}" = update-manifest ]; then
	[ "$#" = 2 ] || die "update-manifest needs OUTDIR"
	dir=$(cd "$2" && pwd)
	sums=$(release_sums "$dir") || die "cannot hash release"
	printf '%s\n' "$sums" | cmp -s - "$dir/SHA256SUMS" || die "SHA256SUMS mismatch"
	cd "$(dirname "$0")/.."
	exec "$GO" run ./cmd/mkmanifest generate "$dir"
fi

if [ "${1:-}" = sign-manifest ]; then
	shift
	while [ "$#" -gt 0 ]; do
		[ "$#" -ge 2 ] || die "missing option value"
		case $1 in
		-keystore) keystore=$2 ;;
		-alias) keyalias=$2 ;;
		-pass-file) passfile=$2 ;;
		*) die "unknown option $1" ;;
		esac
		shift 2
	done
	[ -f "$keystore" ] || die "need -keystore FILE"
	keystore=$(cd "$(dirname "$keystore")" && pwd)/$(basename "$keystore")
	set --
	if [ -n "$passfile" ]; then
		# -r, not -f: accept a pipe such as <(...) or /dev/fd/N.
		[ -r "$passfile" ] || die "cannot read the password file $passfile"
		case $passfile in
		/*) ;;
		*) passfile=$(cd "$(dirname "$passfile")" && pwd)/$(basename "$passfile") ;;
		esac
		set -- -passin "file:$passfile"
	fi
	cd "$(dirname "$0")/.."
	need openssl
	ulimit -c 0
	# Command substitution strips the single final LF. Restore it on fd 3.
	message=$("$GO" run ./cmd/mkmanifest message) || die "invalid manifest"
	printf '%s\n' "$message" | (
		exec 3<&0
		openssl pkcs12 -in "$keystore" -nocerts -nodes "$@" </dev/null |
			awk -v alias="$keyalias" '
				/^[[:space:]]*friendlyName: / { sub(/^[[:space:]]*friendlyName: /,""); use=($0==alias) }
				/^-----BEGIN PRIVATE KEY-----$/ { emit=use }
				emit { print }
				/^-----END PRIVATE KEY-----$/ { emit=use=0 }
			' |
			openssl dgst -sha384 -sign /dev/stdin -sigopt rsa_padding_mode:pss \
				-sigopt rsa_pss_saltlen:48 /dev/fd/3
	) | "$GO" run ./cmd/mkmanifest verify || die "manifest signing failed"
	exit 0
fi

# ---- verify -----------------------------------------------------------

if [ "${1:-}" = verify ]; then
	shift
	case ${1:-} in -h | -help | --help) usage; exit 0 ;; esac
	[ $# -eq 1 ] || [ $# -eq 2 ] || die "verify takes one or two release directories (see -h)"
	verify_dir "$1"
	if [ $# -eq 2 ]; then
		verify_dir "$2"
		cmp -s "$1/SHA256SUMS" "$2/SHA256SUMS" ||
			die "SHA256SUMS differs between $1 and $2 (not reproducible)"
		cmp -s "$1/BUILDINFO.txt" "$2/BUILDINFO.txt" ||
			die "BUILDINFO.txt differs between $1 and $2"
		note "reproducible: SHA256SUMS and BUILDINFO.txt match byte-for-byte ($1 vs $2)"
	fi
	exit 0
fi

# ---- sign-apk ---------------------------------------------------------

if [ "${1:-}" = sign-apk ]; then
	shift
	while [ $# -gt 0 ]; do
		case $1 in
		-h | -help | --help) usage; exit 0 ;;
		-keystore) [ $# -ge 2 ] || die "-keystore needs a value"; keystore=$2; shift 2 ;;
		-alias) [ $# -ge 2 ] || die "-alias needs a value"; keyalias=$2; shift 2 ;;
		-pass-file) [ $# -ge 2 ] || die "-pass-file needs a value"; passfile=$2; shift 2 ;;
		-o) [ $# -ge 2 ] || die "-o needs a value"; outdir=$2; shift 2 ;;
		-f) force=1; shift ;;
		--) shift; break ;;
		-*) die "unknown sign-apk option $1 (see -h)" ;;
		*) break ;;
		esac
	done
	[ $# -eq 1 ] || die "sign-apk takes one APK (see -h)"
	in=$1
	[ -f "$in" ] || die "no such APK: $in"
	check_key
	base=$(basename "$in")
	case $base in
	ombrine-*-android-unsigned.apk) name=${base%-unsigned.apk}.apk ;;
	*) die "$base is not an unsigned release APK (ombrine-VERSION-android-unsigned.apk from the android-unsigned target)" ;;
	esac
	indir=$(cd "$(dirname "$in")" && pwd)
	if [ -z "$outdir" ]; then
		outdir=$indir
		if [ "$(basename "$indir")" = unsigned ]; then outdir=$(dirname "$indir"); fi
	fi
	[ -d "$outdir" ] || die "OUTDIR $outdir does not exist"
	outdir=$(cd "$outdir" && pwd)
	[ "$force" = 1 ] || [ ! -e "$outdir/$name" ] || die "$outdir/$name exists: pass -f to overwrite it"
	# The unsigned APK must be the one the release build recorded.
	sum=$(sha256 "$in" | cut -d' ' -f1)
	if [ -f "$outdir/BUILDINFO.txt" ]; then
		grep -q "unsigned APK *SHA-256 $sum" "$outdir/BUILDINFO.txt" ||
			die "$base does not match the unsigned APK recorded in $outdir/BUILDINFO.txt (SHA-256 $sum)"
	else
		note "no BUILDINFO.txt in $outdir: cannot check the APK against the build record"
	fi
	sign "$in" "$outdir/$name"
	note "wrote $outdir/$name ($(wc -c <"$outdir/$name" | tr -d ' ') bytes)"
	if [ -f "$outdir/BUILDINFO.txt" ]; then
		printf '\n%s signed (APK Signature Scheme v2 + v3), certificate SHA-256 %s\n' "$name" "$cert" >>"$outdir/BUILDINFO.txt"
	fi
	writesums "$outdir"
	printf 'certificate SHA-256: %s\n' "$cert"
	exit 0
fi

# ---- options ----------------------------------------------------------

repo=$(cd "$(dirname "$0")/.." && pwd)
version=
workdir=
vcode=
debugkey=0
allowdirty=0
targets=
while [ $# -gt 0 ]; do
	case $1 in
	-h | -help | --help) usage; exit 0 ;;
	-v) [ $# -ge 2 ] || die "-v needs a value"; version=$2; shift 2 ;;
	-o) [ $# -ge 2 ] || die "-o needs a value"; outdir=$2; shift 2 ;;
	-w) [ $# -ge 2 ] || die "-w needs a value"; workdir=$2; shift 2 ;;
	-c) [ $# -ge 2 ] || die "-c needs a value"; vcode=$2; shift 2 ;;
	-keystore) [ $# -ge 2 ] || die "-keystore needs a value"; keystore=$2; shift 2 ;;
	-alias) [ $# -ge 2 ] || die "-alias needs a value"; keyalias=$2; shift 2 ;;
	-pass-file) [ $# -ge 2 ] || die "-pass-file needs a value"; passfile=$2; shift 2 ;;
	-f) force=1; shift ;;
	-debug-key | --debug-key) debugkey=1; shift ;;
	-allow-dirty | --allow-dirty) allowdirty=1; shift ;;
	--) shift; break ;;
	-*) die "unknown option $1 (see -h)" ;;
	*) break ;;
	esac
done
[ $# -gt 0 ] || { usage >&2; exit 2; }

add_target() {
	case " $targets " in
	*" $1 "*) ;;
	*) targets="$targets $1" ;;
	esac
}
for t in "$@"; do
	case $t in
	linux-amd64 | linux-arm64 | windows-amd64 | windows-arm64 | macos-universal | macos-arm64 | macos-amd64 | web | android-unsigned | android | ios | deb-amd64)
		add_target "$t" ;;
	desktop | all)
		for d in linux-amd64 linux-arm64 windows-amd64 windows-arm64 macos-universal deb-amd64; do add_target "$d"; done
		if [ "$t" = all ]; then
			add_target android-unsigned
		fi ;;
	sign-apk) die "sign-apk must come first: scripts/release.sh sign-apk -keystore FILE APK" ;;
	verify) die "verify must come first: scripts/release.sh verify OUTDIR [OUTDIR2]" ;;
	*) die "unknown target '$t' (see -h)" ;;
	esac
done

want() {
	case " $targets " in *" $1 "*) return 0 ;; esac
	return 1
}
want_prefix() {
	case " $targets" in *" $1"*) return 0 ;; esac
	return 1
}
android=0
if want android || want android-unsigned; then android=1; fi
ios=0
if want ios; then ios=1; fi

# ---- prerequisites ----------------------------------------------------

need git
need "$GO" "the Go toolchain, see docs/building.md"
need gzip
if want windows-amd64; then
	need makensis "NSIS 3.11 or later for the Windows amd64 installer"
fi
if want_prefix linux- || want web; then
	"$TAR" --version 2>/dev/null | grep -q 'GNU tar' ||
		die "GNU tar is required for the Linux archives (set TAR=gtar on macOS or BSD)"
fi
if [ "$android" = 1 ]; then
	need zip "Info-ZIP, for the APK"
fi
if [ "$android" = 1 ] || want_prefix linux- || want_prefix windows- || want_prefix macos- || want deb-amd64; then
	need python3 "Python 3, for the bundled emoji font"
fi
if want deb-amd64; then
	need dpkg-buildpackage "dpkg-dev, for the .deb (or leave out deb-amd64)"
	"$TAR" --version 2>/dev/null | grep -q 'GNU tar' ||
		die "GNU tar is required for the .deb (set TAR=gtar on macOS or BSD)"
fi

git -C "$repo" rev-parse --git-dir >/dev/null 2>&1 ||
	die "$repo is not a git checkout: release builds need its commit and commit date (clone the repository and check out the release tag)"
if [ "$allowdirty" = 0 ] && [ -n "$(git -C "$repo" status --porcelain)" ]; then
	die "the tree has uncommitted or untracked files (git status): build from a clean checkout of the release tag, or pass -allow-dirty for a test build"
fi

# The toolchain is pinned to go.mod's toolchain (or go) line: binaries are
# only byte-identical when built with the same Go release.
gomodver=$(sed -n 's/^toolchain go\([0-9][0-9.]*\)$/\1/p' "$repo/go.mod")
[ -n "$gomodver" ] || gomodver=$(sed -n 's/^go \([0-9][0-9.]*\)$/\1/p' "$repo/go.mod")
[ -n "$gomodver" ] || die "cannot read the Go version from go.mod"
export GOTOOLCHAIN="go$gomodver"
export CGO_ENABLED=0 GOAMD64=v1 GOARM64=v8.0 GOEXPERIMENT='' GOFLAGS='' GOWORK=off GOFIPS140=off GOWASM=''
case ${PGO:-auto} in
off) GOFLAGS=-pgo=off ;;
auto | on) ;;
*) die "PGO must be off or auto, not '$PGO'" ;;
esac
unset GOOS GOARCH GOARM GO386 GORISCV64 GOMIPS GOMIPS64 GOPPC64 2>/dev/null || true
gover=$(cd "$repo" && "$GO" env GOVERSION 2>/dev/null) ||
	die "'$GO env GOVERSION' failed: Go $gomodver is required (install it, or let the go command download it)"
[ "$gover" = "go$gomodver" ] || die "Go $gomodver is required (go.mod), got $gover"

if want web; then
	goroot=$(cd "$repo" && "$GO" env GOROOT)
	cmp -s "$goroot/lib/wasm/wasm_exec.js" "$repo/cmd/wasmdemo/wasm_exec.js" ||
		die "cmd/wasmdemo/wasm_exec.js differs from $goroot/lib/wasm/wasm_exec.js"
fi

if [ "$android" = 1 ]; then
	ANDROID_SDK=${ANDROID_SDK:-${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}}
	[ -n "$ANDROID_SDK" ] || die "the android targets need ANDROID_SDK (the Android SDK root, see docs/building.md#android)"
	[ -d "$ANDROID_SDK" ] || die "ANDROID_SDK=$ANDROID_SDK is not a directory"
	export ANDROID_SDK
	bt=$ANDROID_SDK/build-tools/${BUILD_TOOLS:-37.0.0}
	for f in aapt2 d8 zipalign apksigner; do
		[ -x "$bt/$f" ] || die "missing $bt/$f: install build-tools;${BUILD_TOOLS:-37.0.0} with sdkmanager"
	done
	pf=$ANDROID_SDK/platforms/${PLATFORM:-android-37.0}/android.jar
	[ -f "$pf" ] || die "missing $pf: install platforms;${PLATFORM:-android-37.0} with sdkmanager"
	need javac "a JDK 17 or later"
	if want android && [ "$debugkey" = 1 ]; then
		need keytool "a JDK 17 or later"
	fi
	if want android && [ "$debugkey" = 0 ]; then
		[ -n "$keystore" ] ||
			die "the android target signs with the release key: pass -keystore FILE, or build android-unsigned and sign it with sign-apk on the machine that holds the key (-debug-key makes a debug build that must not be published)"
		check_key
	fi
fi

xcodever=
if [ "$ios" = 1 ]; then
	[ "$(uname -s)" = Darwin ] ||
		die "the ios target runs only on macOS with Xcode (see docs/building.md#ios)"
	need xcodebuild "Xcode on macOS, for the ios target"
	need xcrun "Xcode command-line tools, for the ios target"
	need python3 "Python 3, for packaging the .ipa"
	xcodever=$(xcodebuild -version 2>/dev/null | tr '\n' ' ' | sed 's/  */ /g; s/ $//')
	[ -n "$xcodever" ] || die "xcodebuild -version failed: install Xcode and select it with xcode-select"
fi

# ---- version, commit, dates -------------------------------------------

if [ -z "$version" ]; then
	version=$(git -C "$repo" describe --tags --match 'v[0-9]*' 2>/dev/null) ||
		die "no release tag (v*) found for git describe: tag the release (git tag v0.1.0) or pass -v VERSION"
fi
version=${version#v}
printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]+)?$' ||
	die "version '$version' is not of the form MAJOR.MINOR.PATCH[-PRERELEASE]"

commit=$(git -C "$repo" rev-parse HEAD)
epoch=$(git -C "$repo" log -1 --format=%ct HEAD)
builddate=$(git -C "$repo" log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD)
export SOURCE_DATE_EPOCH="$epoch"
# Use the same UTC commit time for touch on BSD and GNU systems.
touchts=$(git -C "$repo" log -1 --format=%cd --date=format-local:%Y%m%d%H%M.%S HEAD)
dirty=false
if [ -n "$(git -C "$repo" status --porcelain)" ]; then dirty=true; fi

if [ "$android" = 1 ] || [ "$ios" = 1 ]; then
	if [ -z "$vcode" ]; then
		core=${version%%[-+]*}
		maj=${core%%.*}; rest=${core#*.}; min=${rest%%.*}; pat=${rest#*.}
		if [ "$min" -ge 100 ] || [ "$pat" -ge 100 ]; then
			die "cannot derive the mobile versionCode from $version: pass -c CODE"
		fi
		vcode=$((maj * 10000 + min * 100 + pat))
		[ "$vcode" -gt 0 ] || vcode=1
	fi
fi
if [ -n "$vcode" ]; then
	case $vcode in *[!0-9]*) die "-c needs a positive integer" ;; esac
fi

# ---- directories ------------------------------------------------------

[ -n "$outdir" ] || outdir=$HOME/ombrine-release/$version
if [ -e "$outdir" ]; then
	[ -d "$outdir" ] || die "OUTDIR $outdir exists and is not a directory"
	if [ "$force" = 0 ] && [ -n "$(ls -A "$outdir")" ]; then
		die "OUTDIR $outdir already exists and is not empty: choose another -o, or pass -f to overwrite files in place"
	fi
fi
mkdir -p "$outdir"
outdir=$(cd "$outdir" && pwd)
[ -n "$workdir" ] || workdir=$(dirname "$outdir")/work
mkdir -p "$workdir"
workdir=$(cd "$workdir" && pwd)
# A directory inside the source tree would make the tree look modified to
# the go command (vcs.modified) unless git ignores it.
for d in "$outdir" "$workdir"; do
	case $d/ in
	"$repo"/*)
		git -C "$repo" check-ignore -q "$d" ||
			die "$d is inside the source tree and not ignored by git: put it outside the tree (-o, -w)" ;;
	esac
done
run=$(mktemp -d "$workdir/run-$version-XXXXXX")
mkdir -p "$run/bin" "$run/stage"

# ---- command log (BUILDINFO.txt) --------------------------------------

ldbase="-s -w -buildid= -X browser/internal/buildinfo.Version=$version -X browser/internal/buildinfo.Commit=$commit -X browser/internal/buildinfo.BuildDate=$builddate"
cmdlog=$run/commands.txt
: >"$cmdlog"

# re_escape STR: escape sed BRE metacharacters and the '|' delimiter.
re_escape() {
	printf '%s' "$1" | sed 's/[.[\*^$|\\]/\\&/g'
}

# logcmd ARG...: record a command line, with the run directory shown as
# $WORK, paths in the repository relative to it, GO/TAR normalized to
# canonical tool names, and the release -ldflags as $LDFLAGS.
ldre=$(re_escape "$ldbase")
runre=$(re_escape "$run")
repore=$(re_escape "$repo")
logcmd() {
	line=
	for a in "$@"; do
		if [ "$a" = "$GO" ]; then a=go
		elif [ "$a" = "$TAR" ]; then a=tar
		fi
		line="$line${line:+ }$(shquote "$a")"
	done
	printf '%s\n' "$line" | sed -e "s|$runre|\$WORK|g" -e "s|$repore/||g" -e "s|$ldre|\$LDFLAGS|g" \
		-e "s|'\(\$LDFLAGS[^']*\)'|\"\1\"|g" >>"$cmdlog"
}

# x ARG...: log and run a command from the repository root.
x() {
	logcmd "$@"
	(cd "$repo" && "$@")
}

# publish FILE NAME: copy FILE to OUTDIR/NAME (overwriting in place).
publish() {
	mkdir -p "$(dirname "$outdir/$2")"
	cat "$1" >"$outdir/$2"
	note "wrote $outdir/$2 ($(wc -c <"$outdir/$2" | tr -d ' ') bytes)"
}

# ---- builds -----------------------------------------------------------

# gobuild GOOS GOARCH VARIANT: build cmd/browser once per combination;
# prints the binary's path. VARIANT is "" or "novaapi": the static Linux
# build, without the purego backends (VA-API and the GPU helper's EGL),
# which would link it dynamically against glibc's loader.
gobuild() {
	bdir=$run/bin/$1-$2${3:+-$3}
	exe=ombrine
	if [ "$1" = windows ]; then exe=ombrine.exe; fi
	if [ ! -f "$bdir/$exe" ]; then
		mkdir -p "$bdir"
		ld=$ldbase
		tags=
		if [ -n "$3" ]; then
			ld="$ld -X browser/internal/buildinfo.Variant=$3"
			tags="novaapi nogpu"
		fi
		note "go build $1/$2${3:+ ($3)}"
		if [ -n "$tags" ]; then
			x env GOOS="$1" GOARCH="$2" "$GO" build -trimpath -tags "$tags" -ldflags "$ld" -o "$bdir/$exe" ./cmd/browser >&2
		else
			x env GOOS="$1" GOARCH="$2" "$GO" build -trimpath -ldflags "$ld" -o "$bdir/$exe" ./cmd/browser >&2
		fi
	fi
	printf '%s\n' "$bdir/$exe"
}

# hosttool NAME: build ./cmd/NAME for the build machine.
hosttool() {
	if [ ! -x "$run/bin/host/$1" ]; then
		mkdir -p "$run/bin/host"
		x "$GO" build -trimpath -o "$run/bin/host/$1" "./cmd/$1" >&2
	fi
	printf '%s\n' "$run/bin/host/$1"
}

docs="LICENSE README.md THIRD_PARTY_NOTICES.md"

# newstage NAME: a fresh, empty staging directory.
newstage() {
	mkdir "$run/stage/$1"
	printf '%s\n' "$run/stage/$1"
}

# normalize DIR [EXE...]: fixed modes and times, so that archives depend
# only on the commit. Uses POSIX touch -t (UTC) for Linux/macOS/BSD portability.
normalize() {
	dir=$1
	shift
	find "$dir" -type d -exec chmod 755 {} +
	find "$dir" -type f -exec chmod 644 {} +
	for exe in "$@"; do
		[ -n "$exe" ] && chmod 755 "$dir/$exe"
	done
	find "$dir" -exec touch -h -t "$touchts" {} +
}

# check_static BIN: verify a -static Linux binary has no dynamic interpreter.
check_static() {
	if command -v readelf >/dev/null 2>&1; then
		if readelf -l "$1" 2>/dev/null | grep -q 'INTERP'; then
			die "$1 is dynamically linked (PT_INTERP present); expected static binary"
		fi
	elif command -v file >/dev/null 2>&1; then
		if file "$1" 2>/dev/null | grep -qi 'dynamically linked'; then
			die "$1 is dynamically linked; expected static binary"
		fi
	fi
}

# emoji_fonts: the color emoji font every desktop build ships (pinned in
# ios/fonts.lock, downloaded once and verified by ios/fonts.py) and its
# licence, in one directory per run; prints that directory.
emoji_fonts() {
	d=$run/fonts
	if [ ! -f "$d/Noto-COLRv1.ttf" ]; then
		logcmd python3 ios/fonts.py --emoji "\$WORK/fonts"
		(cd "$repo" && python3 ios/fonts.py --emoji "$d") >&2 ||
			die "cannot fetch the emoji font (ios/fonts.py)"
	fi
	printf '%s\n' "$d"
}

build_linux() { # build_linux ARCH VARIANT
	suffix=${2:+-static}
	name=ombrine-$version-linux-$1$suffix.tar.gz
	bin=$(gobuild linux "$1" "$2")
	if [ -n "$2" ]; then
		check_static "$bin"
	fi
	st=$(newstage "linux-$1$suffix")
	x cp "$bin" "$st/ombrine"
	for f in $docs; do x cp "$f" "$st/$f"; done
	# the desktop entry and hicolor icons (Exec=ombrine, found on PATH)
	x "$(hosttool mkicons)" -xdg "$st/share" -exec ombrine >/dev/null
	fonts=$(emoji_fonts)
	mkdir "$st/fonts"
	x cp "$fonts/Noto-COLRv1.ttf" "$fonts/OFL.txt" "$st/fonts/"
	normalize "$st" ombrine
	# shellcheck disable=SC2086 # docs is a list of plain names
	entries=$(printf '%s\n' $docs fonts ombrine share | sort | tr '\n' ' ')
	logcmd sh -c "cd $st && tar --sort=name --format=ustar --mtime=@$epoch --owner=0 --group=0 --numeric-owner -cf - $entries| gzip -9n > \$WORK/$name"
	# shellcheck disable=SC2086 # entries is a list of plain names
	(cd "$st" && "$TAR" --sort=name --format=ustar --mtime="@$epoch" --owner=0 --group=0 --numeric-owner \
		-cf - $entries) | gzip -9n >"$run/$name"
	publish "$run/$name" "$name"
}

# build_deb ARCH: the Debian package of the release binary. debian/rules
# runs in a copy of the tree (git archive), with the binary and mkicons
# this run already built placed where its build step leaves them, so the
# .deb carries the same binary as the Linux archive. The package version
# is VERSION-1: a top debian/changelog entry is added in the copy when the
# tree's entry names another version, dated at the commit, which is also
# the package's SOURCE_DATE_EPOCH.
build_deb() {
	name=ombrine-$version-linux-$1.deb
	bin=$(gobuild linux "$1" "")
	st=$(newstage "deb-$1")
	src=$st/ombrine-$version
	mkdir "$src"
	logcmd sh -c "git archive HEAD | tar -x -C \$STAGE/ombrine-$version"
	(cd "$repo" && git archive HEAD) | "$TAR" -x -C "$src"
	debver=$version-1
	top=$(sed -n '1s/^ombrine (\([^)]*\)).*/\1/p' "$src/debian/changelog")
	if [ "$top" != "$debver" ]; then
		{
			printf 'ombrine (%s) unstable; urgency=medium\n\n' "$debver"
			printf '  * Ombrine %s. See /usr/share/doc/ombrine/changelog.gz.\n\n' "$version"
			printf ' -- %s  %s\n\n' "$(sed -n 's/^Maintainer: //p' "$src/debian/control")" \
				"$(LC_ALL=C date -u -d "@$epoch" '+%a, %d %b %Y %H:%M:%S +0000' 2>/dev/null ||
					LC_ALL=C date -u -r "$epoch" '+%a, %d %b %Y %H:%M:%S +0000')"
			cat "$src/debian/changelog"
		} >"$st/changelog"
		cat "$st/changelog" >"$src/debian/changelog"
	fi
	mkdir -p "$src/debian/.build/target" "$src/debian/.build/host"
	cp "$bin" "$src/debian/.build/target/ombrine"
	cp "$(hosttool mkicons)" "$src/debian/.build/host/mkicons"
	fonts=$(emoji_fonts)
	mkdir -p "$src/debian/.build/fonts"
	cp "$fonts/Noto-COLRv1.ttf" "$fonts/OFL.txt" "$src/debian/.build/fonts/"
	touch "$src/debian/.build/stamp-build"
	logcmd sh -c "cd \$STAGE/ombrine-$version && dpkg-buildpackage -us -uc -b -nc -a$1"
	(cd "$src" && env -u DEB_BUILD_OPTIONS GO="$GO" dpkg-buildpackage -us -uc -b -nc "-a$1") >"$st/dpkg-buildpackage.log" 2>&1 ||
		die "dpkg-buildpackage failed: see $st/dpkg-buildpackage.log"
	deb=$st/ombrine_${debver}_$1.deb
	[ -f "$deb" ] || die "dpkg-buildpackage did not write $deb"
	dpkg-deb --fsys-tarfile "$deb" | "$TAR" -xOf - ./usr/bin/ombrine | cmp -s - "$bin" ||
		die "$deb does not carry the release binary"
	publish "$deb" "$name"
}

build_windows() { # build_windows ARCH
	name=ombrine-$version-windows-$1.zip
	bin=$(gobuild windows "$1" "")
	x "$(hosttool mkicons)" -check "$bin" >/dev/null
	st=$(newstage "windows-$1")
	x cp "$bin" "$st/ombrine.exe"
	for f in $docs; do x cp "$f" "$st/$f"; done
	fonts=$(emoji_fonts)
	mkdir "$st/fonts"
	x cp "$fonts/Noto-COLRv1.ttf" "$fonts/OFL.txt" "$st/fonts/"
	normalize "$st" ombrine.exe
	x "$(hosttool mkapp)" -pack-zip "$run/$name" -mtime "$builddate" \
		"$st/LICENSE" "$st/README.md" "$st/THIRD_PARTY_NOTICES.md" \
		"$st/ombrine.exe" "fonts/Noto-COLRv1.ttf=$st/fonts/Noto-COLRv1.ttf" \
		"fonts/OFL.txt=$st/fonts/OFL.txt" >/dev/null

	if [ "$1" = amd64 ]; then
		setup=${name%.zip}-setup.exe
		x "$(hosttool mkicons)" -ico "$st/Ombrine.ico" >/dev/null
		x makensis -V2 -WX -NOCD -NOCONFIG "-DVERSION=$version" \
			"-DSTAGE=$st" "-DOUTPUT=$run/$setup" scripts/windows.nsi
		publish "$run/$setup" "$setup"
	fi
	publish "$run/$name" "$name"
}

build_macos() { # build_macos NAME ARCH...
	name=$1
	shift
	bins=
	for a in "$@"; do
		bins="$bins $(gobuild darwin "$a" "")"
	done
	fonts=$(emoji_fonts)
	# shellcheck disable=SC2086 # bins holds paths without spaces (the run directory)
	x "$(hosttool mkapp)" -zip "$run/$name" -version "$version" -mtime "$builddate" \
		-resource LICENSE -resource THIRD_PARTY_NOTICES.md -resource README.md \
		-resource "$fonts/Noto-COLRv1.ttf" -resource "$fonts/OFL.txt" $bins >/dev/null
	publish "$run/$name" "$name"
}

webdocs="LICENSE THIRD_PARTY_NOTICES.md"

# build_wasm: build cmd/browser for js/wasm once and gzip reproducibly;
# prints the path of browser.wasm.gz.
build_wasm() {
	bdir=$run/bin/js-wasm
	if [ ! -f "$bdir/browser.wasm.gz" ]; then
		mkdir -p "$bdir"
		note "go build js/wasm"
		x env GOOS=js GOARCH=wasm "$GO" build -trimpath -ldflags "$ldbase" -o "$bdir/browser.wasm" ./cmd/browser >&2
		logcmd sh -c "gzip -9n < $bdir/browser.wasm > $bdir/browser.wasm.gz"
		gzip -9n <"$bdir/browser.wasm" >"$bdir/browser.wasm.gz"
	fi
	printf '%s\n' "$bdir/browser.wasm.gz"
}

# build_webtool GOOS GOARCH TOOL: build a web helper tool (wasmdemo or
# wsproxy), stripped and reproducible; prints the binary's path.
build_webtool() {
	bdir=$run/bin/$1-$2-web
	exe=$3
	if [ "$1" = windows ]; then exe=$3.exe; fi
	if [ ! -f "$bdir/$exe" ]; then
		mkdir -p "$bdir"
		note "go build $1/$2 $3"
		x env GOOS="$1" GOARCH="$2" "$GO" build -trimpath -ldflags "-s -w -buildid=" -o "$bdir/$exe" "./cmd/$3" >&2
	fi
	printf '%s\n' "$bdir/$exe"
}

# write_web_readme OS DEST: short 3-step LAN setup instructions.
write_web_readme() {
	if [ "$1" = windows ]; then
		p_wsproxy='wsproxy.exe'
		p_wasmdemo='wasmdemo.exe'
	else
		p_wsproxy='./wsproxy'
		p_wasmdemo='./wasmdemo'
	fi
	cat >"$2" <<EOF
Ombrine $version (WebAssembly) -- run on iPhone, iPad, or any browser

Run these two commands on your computer (replace 192.168.1.10 with your
computer's LAN IP address and SECRET with a random token of your choice):

1. Start the WebSocket relay (allows the browser to reach the internet):

     $p_wsproxy -addr 192.168.1.10:8090 -token SECRET -origin http://192.168.1.10:8080

2. In a second terminal, serve Ombrine on your LAN:

     $p_wasmdemo -addr 192.168.1.10:8080 -wasm browser.wasm.gz -proxy ws://192.168.1.10:8090/dial -token SECRET

3. On your iPhone or iPad (same Wi-Fi network), open Safari and go to:

     http://192.168.1.10:8080/

Tip: in Safari, tap Share -> Add to Home Screen to launch Ombrine full
screen like an app.

To try Ombrine locally on this computer only (no LAN access), omit -addr
and use 127.0.0.1 in -origin and -proxy.
EOF
}

build_web_linux() { # build_web_linux ARCH WASM_GZ
	name=ombrine-$version-web-linux-$1.tar.gz
	wd=$(build_webtool linux "$1" wasmdemo)
	wp=$(build_webtool linux "$1" wsproxy)
	st=$(newstage "web-linux-$1")
	x cp "$2" "$st/browser.wasm.gz"
	x cp "$wd" "$st/wasmdemo"
	x cp "$wp" "$st/wsproxy"
	for f in $webdocs; do x cp "$f" "$st/$f"; done
	write_web_readme linux "$st/README.txt"
	normalize "$st" wasmdemo wsproxy
	# shellcheck disable=SC2086 # webdocs is a list of plain names
	entries=$(printf '%s\n' $webdocs README.txt browser.wasm.gz wasmdemo wsproxy | sort | tr '\n' ' ')
	logcmd sh -c "cd $st && tar --sort=name --format=ustar --mtime=@$epoch --owner=0 --group=0 --numeric-owner -cf - $entries| gzip -9n > \$WORK/$name"
	# shellcheck disable=SC2086 # entries is a list of plain names
	(cd "$st" && "$TAR" --sort=name --format=ustar --mtime="@$epoch" --owner=0 --group=0 --numeric-owner \
		-cf - $entries) | gzip -9n >"$run/$name"
	publish "$run/$name" "$name"
}

build_web_macos() { # build_web_macos WASM_GZ
	name=ombrine-$version-web-macos.zip
	wd_arm64=$(build_webtool darwin arm64 wasmdemo)
	wd_amd64=$(build_webtool darwin amd64 wasmdemo)
	wp_arm64=$(build_webtool darwin arm64 wsproxy)
	wp_amd64=$(build_webtool darwin amd64 wsproxy)
	mkapp=$(hosttool mkapp)
	st=$(newstage "web-macos")
	x cp "$1" "$st/browser.wasm.gz"
	x "$mkapp" -universal "$st/wasmdemo" "$wd_arm64" "$wd_amd64" >/dev/null
	x "$mkapp" -universal "$st/wsproxy" "$wp_arm64" "$wp_amd64" >/dev/null
	for f in $webdocs; do x cp "$f" "$st/$f"; done
	write_web_readme macos "$st/README.txt"
	normalize "$st" wasmdemo wsproxy
	x "$mkapp" -pack-zip "$run/$name" -mtime "$builddate" \
		"$st/LICENSE" "$st/README.txt" "$st/THIRD_PARTY_NOTICES.md" \
		"$st/browser.wasm.gz" "$st/wasmdemo" "$st/wsproxy" >/dev/null
	publish "$run/$name" "$name"
}

build_web_windows() { # build_web_windows WASM_GZ
	name=ombrine-$version-web-windows-amd64.zip
	wd=$(build_webtool windows amd64 wasmdemo)
	wp=$(build_webtool windows amd64 wsproxy)
	mkapp=$(hosttool mkapp)
	st=$(newstage "web-windows-amd64")
	x cp "$1" "$st/browser.wasm.gz"
	x cp "$wd" "$st/wasmdemo.exe"
	x cp "$wp" "$st/wsproxy.exe"
	for f in $webdocs; do x cp "$f" "$st/$f"; done
	write_web_readme windows "$st/README.txt"
	normalize "$st" wasmdemo.exe wsproxy.exe
	x "$mkapp" -pack-zip "$run/$name" -mtime "$builddate" \
		"$st/LICENSE" "$st/README.txt" "$st/THIRD_PARTY_NOTICES.md" \
		"$st/browser.wasm.gz" "$st/wasmdemo.exe" "$st/wsproxy.exe" >/dev/null
	publish "$run/$name" "$name"
}

build_web() {
	wasmgz=$(build_wasm)
	build_web_linux amd64 "$wasmgz"
	build_web_linux arm64 "$wasmgz"
	build_web_macos "$wasmgz"
	build_web_windows "$wasmgz"
}

apkunsigned=
build_android() { # build_android SIGN (unsigned, debug or release)
	aout=$run/android
	if [ ! -f "$aout/ombrine-unsigned.apk" ]; then
		mkdir -p "$aout"
		# android/build.sh builds the Go browser with its own -ldflags;
		# this go wrapper swaps in the release ones (version, commit,
		# date). Only -debug-key needs a development signing key.
		wrap=$run/bin/go-release
		cat >"$wrap" <<'EOF'
#!/bin/sh
# go wrapper written by scripts/release.sh: release -ldflags for go build
if [ "${1:-}" = build ]; then
	n=$#
	for a do
		case $a in -ldflags=*) a="-ldflags=$OMBRINE_RELEASE_LDFLAGS" ;; esac
		set -- "$@" "$a"
	done
	shift "$n"
fi
exec "$OMBRINE_RELEASE_GO" "$@"
EOF
		chmod 755 "$wrap"
		OMBRINE_RELEASE_GO=$(command -v "$GO")
		OMBRINE_RELEASE_LDFLAGS=$ldbase
		export OMBRINE_RELEASE_GO OMBRINE_RELEASE_LDFLAGS
		unsigned_only=1
		if want android && [ "$debugkey" = 1 ]; then unsigned_only=0; fi
		note "android/build.sh (versionName $version, versionCode $vcode)"
		logcmd env OUT="$aout" VERSION_NAME="$version" VERSION_CODE="$vcode" UNSIGNED_ONLY="$unsigned_only" \
			GO="go, with -ldflags=$ldbase" sh android/build.sh
		(cd "$repo" && unset KEYSTORE KS_ALIAS KS_PASS && OUT="$aout" VERSION_NAME="$version" \
			VERSION_CODE="$vcode" UNSIGNED_ONLY="$unsigned_only" GO="$wrap" sh android/build.sh) >&2
		[ -f "$aout/ombrine-unsigned.apk" ] || die "android/build.sh wrote no unsigned APK"
		apkunsigned=$(sha256 "$aout/ombrine-unsigned.apk" | cut -d' ' -f1)
	fi
	case $1 in
	unsigned) publish "$aout/ombrine-unsigned.apk" "unsigned/ombrine-$version-android-unsigned.apk" ;;
	debug) publish "$aout/ombrine.apk" "debug/ombrine-$version-android-debug.apk" ;;
	release)
		sign "$aout/ombrine-unsigned.apk" "$run/ombrine-$version-android.apk"
		publish "$run/ombrine-$version-android.apk" "ombrine-$version-android.apk"
		note "certificate SHA-256: $cert" ;;
	esac
}

iosipa=
build_ios() {
	iout=$run/ios
	mkdir -p "$iout"
	# ios/build.sh compiles libombrine.a with its own -ldflags; this go
	# wrapper swaps in the release ones (version, commit, date).
	wrap=$run/bin/go-release
	if [ ! -x "$wrap" ]; then
		cat >"$wrap" <<'EOF'
#!/bin/sh
# go wrapper written by scripts/release.sh: release -ldflags for go build
if [ "${1:-}" = build ]; then
	n=$#
	for a do
		case $a in -ldflags=*) a="-ldflags=$OMBRINE_RELEASE_LDFLAGS" ;; esac
		set -- "$@" "$a"
	done
	shift "$n"
fi
exec "$OMBRINE_RELEASE_GO" "$@"
EOF
		chmod 755 "$wrap"
	fi
	OMBRINE_RELEASE_GO=$(command -v "$GO")
	OMBRINE_RELEASE_LDFLAGS=$ldbase
	export OMBRINE_RELEASE_GO OMBRINE_RELEASE_LDFLAGS
	note "ios/build.sh (TARGETS=device, VERSION_NAME $version, VERSION_CODE $vcode)"
	logcmd env IOS_REQUIRE_FONTS=1 TARGETS=device OUT="$iout" VERSION_NAME="$version" VERSION_CODE="$vcode" \
		GO="go, with -ldflags=$ldbase" sh ios/build.sh
	(cd "$repo" && IOS_REQUIRE_FONTS=1 TARGETS=device OUT="$iout" VERSION_NAME="$version" \
		VERSION_CODE="$vcode" GO="$wrap" sh ios/build.sh) >&2
	[ -f "$iout/Ombrine-unsigned.ipa" ] || die "ios/build.sh wrote no unsigned IPA"
	iosipa=$(sha256 "$iout/Ombrine-unsigned.ipa" | cut -d' ' -f1)
	publish "$iout/Ombrine-unsigned.ipa" "ombrine-$version-ios-unsigned.ipa"
}

note "Ombrine $version, commit $commit, SOURCE_DATE_EPOCH $epoch"
note "targets:$targets"
note "work directory $run (not removed)"

for t in $targets; do
	case $t in
	linux-amd64 | linux-arm64)
		build_linux "${t#linux-}" ""
		build_linux "${t#linux-}" novaapi ;;
	windows-*) build_windows "${t#windows-}" ;;
	deb-amd64) build_deb amd64 ;;
	macos-universal) build_macos "ombrine-$version-macos.zip" arm64 amd64 ;;
	macos-arm64 | macos-amd64) build_macos "ombrine-$version-$t.zip" "${t#macos-}" ;;
	web) build_web ;;
	android-unsigned) build_android unsigned ;;
	android)
		if [ "$debugkey" = 1 ]; then build_android debug; else build_android release; fi ;;
	ios) build_ios ;;
	esac
done

# ---- BUILDINFO.txt and SHA256SUMS -------------------------------------

# go build applies cmd/browser/default.pgo to ./cmd/browser by itself
# (-pgo=auto; GOFLAGS is cleared above unless PGO=off): record which profile.
if [ "$GOFLAGS" = -pgo=off ]; then
	pgo='none (PGO=off)'
elif [ -f "$repo/cmd/browser/default.pgo" ]; then
	pgo="cmd/browser/default.pgo, SHA-256 $(sha256 "$repo/cmd/browser/default.pgo" | cut -d' ' -f1)"
else
	pgo=none
fi

{
	printf 'Ombrine %s release build\n\n' "$version"
	printf 'commit             %s\n' "$commit"
	printf 'modified tree      %s\n' "$dirty"
	printf 'SOURCE_DATE_EPOCH  %s (%s, the commit time)\n' "$epoch" "$builddate"
	printf 'Go                 %s\n' "$gover"
	printf 'PGO profile        %s\n\n' "$pgo"
	printf 'Each run below ran its commands from the repository root (WORK is a\n'
	printf 'scratch directory) with this environment:\n\n'
	printf '  export CGO_ENABLED=0 GOTOOLCHAIN=%s GOAMD64=v1 GOARM64=v8.0 GOEXPERIMENT= GOFLAGS=%s GOWORK=off GOFIPS140=off GOWASM=\n' "$GOTOOLCHAIN" "$GOFLAGS"
	printf '  export SOURCE_DATE_EPOCH=%s TZ=UTC LC_ALL=C\n' "$epoch"
	printf '  LDFLAGS=%s\n\n' "$(shquote "$ldbase")"
	printf 'The binaries embed the toolchain, build tags and VCS stamps\n'
	printf '(go version -m), but not -ldflags: they are the LDFLAGS above.\n'
} >"$run/header.txt"
{
	printf '\n== scripts/release.sh -v %s%s\n\n' "$version" "$targets"
	if want windows-amd64; then
		printf 'NSIS %s\n' "$(makensis -VERSION)"
	fi
	if [ "$android" = 1 ]; then
		printf 'Android versionName %s, versionCode %s\n' "$version" "$vcode"
		printf 'unsigned APK SHA-256 %s (zipaligned, before apksigner; reproducible)\n' "$apkunsigned"
		if want android && [ "$debugkey" = 1 ]; then
			printf 'debug APK signed with the DEVELOPMENT key: never publish it\n'
		elif want android; then
			printf 'ombrine-%s-android.apk signed (APK Signature Scheme v2 + v3), certificate SHA-256 %s\n' "$version" "$cert"
		fi
		printf '\n'
	fi
	if [ "$ios" = 1 ]; then
		printf 'iOS version %s (build %s), %s\n' "$version" "$vcode" "$xcodever"
		printf 'unsigned IPA SHA-256 %s (ios/arm64, CODE_SIGNING_ALLOWED=NO; users self-sign)\n' "$iosipa"
		printf 'note: built with CGO_ENABLED=1 (cmd/browser/ios.go c-archive) and Xcode; .ipa zip\n'
		printf '  entries are sorted and stamped with SOURCE_DATE_EPOCH, while the compiled Swift\n'
		printf '  and linker output depends on the Xcode version (%s)\n' "$xcodever"
		printf '\n'
	fi
	sed -e 's/^/  /' "$cmdlog"
} >"$run/section.txt"
hlines=$(wc -l <"$run/header.txt" | tr -d ' ')
if [ -f "$outdir/BUILDINFO.txt" ]; then
	head -n "$hlines" "$outdir/BUILDINFO.txt" | cmp -s - "$run/header.txt" ||
		die "$outdir/BUILDINFO.txt describes another build (commit, version or toolchain): use a fresh OUTDIR (the archives are written, BUILDINFO.txt and SHA256SUMS are not)"
	cat "$run/section.txt" >>"$outdir/BUILDINFO.txt"
	note "added this run to $outdir/BUILDINFO.txt"
else
	cat "$run/header.txt" "$run/section.txt" >"$outdir/BUILDINFO.txt"
	note "wrote $outdir/BUILDINFO.txt"
fi
writesums "$outdir"
if want android && [ "$debugkey" = 1 ]; then
	note "debug/ holds an APK signed with the DEVELOPMENT key: never upload it to a release"
fi
note "done: upload the files at the top of $outdir (work files in $run, safe to remove by hand)"
