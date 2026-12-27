"""Install verified font resources for iOS, Android and desktop builds."""
import hashlib
import http.client
import os
from pathlib import Path
import sys
import tempfile
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parent
FONTS = {"Noto-COLRv1.ttf", "NotoSansSC-VF.otf"}


def manifest(path):
    pins = {}
    for line in path.read_text().splitlines():
        if not line or line.startswith("#"):
            continue
        digest, size, url = line.split()
        name = url.rsplit("/", 1)[-1]
        if (name in pins or not url.startswith("https://") or
                len(bytes.fromhex(digest)) != 32 or not 0 < int(size) <= 32 << 20):
            raise ValueError(f"invalid font pin: {line}")
        pins[name] = (digest, int(size), url)
    if pins and pins.keys() != FONTS:
        raise ValueError("unexpected font list in fonts.lock")
    return pins


def verified(stream, name, digest, size):
    data = stream.read(size + 1)
    if len(data) != size or hashlib.sha256(data).hexdigest() != digest:
        raise ValueError(f"{name}: font size or SHA-256 mismatch")
    return data


def cache_dir():
    return Path(os.getenv("IOS_FONT_CACHE") or ROOT / "out" / "fonts")


def install(dest, cache, required, *, emoji_only=False):
    cache.mkdir(parents=True, exist_ok=True)
    dest.mkdir(parents=True, exist_ok=True)
    pins = manifest(ROOT / "fonts.lock")
    if not pins:
        if required or any((dest / name).exists() for name in FONTS):
            raise ValueError("missing font pins in fonts.lock")
        print("warning: no font pins, building without bundled fonts", file=sys.stderr)
        return
    installed = False
    for name, (digest, size, url) in pins.items():
        if emoji_only and name != "Noto-COLRv1.ttf":
            continue
        cached = cache / digest
        target = dest / name
        if cached.exists():
            with cached.open("rb") as stream:
                data = verified(stream, name, digest, size)
        else:
            print(f"Downloading {name}", flush=True)
            try:
                with urllib.request.urlopen(url, timeout=30) as stream:
                    data = verified(stream, name, digest, size)
            except urllib.error.HTTPError:
                raise
            except (OSError, http.client.HTTPException) as exc:
                if required:
                    raise
                print(f"warning: {name} unavailable: {exc}", file=sys.stderr)
                # An incremental Xcode build can retain earlier resources.
                if target.exists():
                    with target.open("rb") as stream:
                        verified(stream, name, digest, size)
                    installed = True
                continue
            # Concurrent builds must only see complete, verified files.
            with tempfile.TemporaryDirectory(dir=cache) as tmp:
                staged = Path(tmp) / digest
                staged.write_bytes(data)
                staged.replace(cached)
        target.write_bytes(data)
        installed = True
    if installed:
        (dest / "OFL.txt").write_bytes((ROOT / "OFL.txt").read_bytes())


if __name__ == "__main__":
    if sys.argv[1] in ("--android", "--emoji"):  # the emoji font alone
        cache = Path(os.getenv("ANDROID_FONT_CACHE") or ROOT.parent / "android/out/fonts")
        install(Path(sys.argv[2]), cache, True, emoji_only=True)
    else:
        install(Path(sys.argv[1]), cache_dir(),
                os.getenv("IOS_REQUIRE_FONTS") == "1")
