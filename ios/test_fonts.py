"""Offline regression tests for the iOS build. Run with python3 -B ios/test_fonts.py."""
import hashlib
import io
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import fonts


class ReleaseTest(unittest.TestCase):
    def test_release_pins(self):
        pins = fonts.manifest(fonts.ROOT / "fonts.lock")
        self.assertEqual(pins.keys(), fonts.FONTS)
        for _, _, url in pins.values():
            self.assertRegex(url, r"^https://raw\.githubusercontent\.com/[^/]+/[^/]+/[0-9a-f]{40}/")


class BundleTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        self.dest = root / "app" / "Fonts"
        self.cache = root / "cache"
        (root / "OFL.txt").write_bytes(b"license")
        lines = []
        for name in fonts.FONTS:
            data = name.encode()
            lines.append(f"{hashlib.sha256(data).hexdigest()} {len(data)} https://example.invalid/{name}")
        (root / "fonts.lock").write_text("\n".join(lines))
        mock = patch.object(fonts, "ROOT", root)
        mock.start()
        self.addCleanup(mock.stop)

    def test_empty_cache_path(self):
        with patch.dict("os.environ", IOS_FONT_CACHE=""):
            self.assertEqual(fonts.cache_dir(), fonts.ROOT / "out" / "fonts")

    def test_cache(self):
        def download(url, timeout):
            return io.BytesIO(url.split("/")[-1].encode())

        with patch("urllib.request.urlopen", download):
            fonts.install(self.dest, self.cache, True)
        with patch("urllib.request.urlopen", side_effect=AssertionError):
            other = self.dest.parent / "sim"
            fonts.install(other, self.cache, True)
            self.assertEqual((other / "OFL.txt").read_bytes(), b"license")
            for name in fonts.FONTS:
                self.assertEqual((other / name).read_bytes(), name.encode())
            cached = next(self.cache.iterdir())
            for bad in (b"", b"x" * cached.stat().st_size):
                cached.write_bytes(bad)
                with self.assertRaises(ValueError):
                    fonts.install(self.dest, self.cache, False)

    def test_android_emoji(self):
        name = "Noto-COLRv1.ttf"
        data = name.encode()
        with patch("urllib.request.urlopen", return_value=io.BytesIO(data)) as download:
            fonts.install(self.dest, self.cache, True, emoji_only=True)
            download.assert_called_once_with("https://example.invalid/" + name, timeout=30)
        self.assertEqual({p.name for p in self.dest.iterdir()}, {name, "OFL.txt"})
        with patch("urllib.request.urlopen", side_effect=AssertionError):
            fonts.install(self.dest, self.cache, True, emoji_only=True)
            self.assertEqual((self.dest / name).read_bytes(), data)
            (self.cache / hashlib.sha256(data).hexdigest()).write_bytes(b"x" * len(data))
            with self.assertRaisesRegex(ValueError, "SHA-256 mismatch"):
                fonts.install(self.dest, self.cache, True, emoji_only=True)

    def test_missing_pins(self):
        (fonts.ROOT / "fonts.lock").write_text("# no pins")
        fonts.install(self.dest, self.cache, False)
        with self.assertRaises(ValueError):
            fonts.install(self.dest, self.cache, True)

    def test_offline(self):
        with patch("urllib.request.urlopen", side_effect=OSError("offline")):
            fonts.install(self.dest, self.cache, False)
            self.assertFalse(any(self.cache.iterdir()))
            self.assertFalse((self.dest / "OFL.txt").exists())
            with self.assertRaises(OSError):
                fonts.install(self.dest, self.cache, True)

    def test_corrupt_download(self):
        with patch("urllib.request.urlopen", return_value=io.BytesIO(b"bad")):
            with self.assertRaises(ValueError):
                fonts.install(self.dest, self.cache, False)
            self.assertFalse(any(self.cache.iterdir()))
            self.assertFalse(any(self.dest.iterdir()))


if __name__ == "__main__":
    unittest.main()
