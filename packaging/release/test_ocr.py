"""Offline invariants for the standard desktop payload."""
from pathlib import Path
import hashlib
import struct
import tempfile
import unittest

import bundle
import installers
import ocr


class BundledOCR(unittest.TestCase):
    def test_cache_integrity(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            _, size, sha = ocr.MODELS["rec.yml"]
            with self.assertRaisesRegex(ValueError, "missing offline"):
                ocr.dependency(path, True, "rec.yml", "", size, sha)
            (path / "rec.yml").write_bytes(bytes(size))
            with self.assertRaisesRegex(ValueError, "wrong digest"):
                ocr.dependency(path, True, "rec.yml", "", size, sha)
            with self.assertRaises(ValueError):
                ocr.dictionary(bytes(size))

    def test_static_crt_imports(self):
        for index, stride, name_offset in ((1, 20, 12), (13, 32, 4)):
            with self.subTest(index=index):
                # One section, one descriptor followed by a null descriptor.
                image = bytearray(1024)
                struct.pack_into("<H", image, 6, 1)
                struct.pack_into("<H", image, 20, 240)
                struct.pack_into("<I", image, 24 + 108, 16)
                struct.pack_into("<III", image, 24 + 240 + 12, 4096, 512, 512)
                struct.pack_into("<II", image, 24 + 112 + index * 8, 4096, stride * 2)
                struct.pack_into("<I", image, 512, 1)
                struct.pack_into("<I", image, 512 + name_offset, 4096 + 128)
                image[640:652] = b"KERNEL32.dll"
                ocr.check_windows_imports(image, 0)
                for dll in (b"VCRUNTIME140_1.dll", b"MSVCP140.dll", b"libstdc++-6.dll"):
                    image[640:641 + len(dll)] = dll + b"\0"
                    with self.assertRaisesRegex(ValueError, "unexpected Windows OCR dependency"):
                        ocr.check_windows_imports(image, 0)

    def test_layout_and_binding(self):
        self.assertEqual(set(bundle.TARGETS), set(ocr.SDK))
        self.assertEqual(set(bundle.TARGETS), set(ocr.LIB_HASH))
        for target in bundle.TARGETS:
            prefix = "resources/ocr/" if target[0] == "windows" else "ocr/"
            files = {key: key.encode() for key in ocr.names(target)}
            self.assertEqual(len(files), 9)
            for key in files:
                self.assertEqual(bundle.desktop_member(target[0], "ocr/" + key), prefix + key)
            self.assertEqual(ocr.binding(files), hashlib.sha256(bundle.sums(files)).hexdigest())
            changed = dict(files, **{"models/keys.txt": b"untrusted"})
            self.assertNotEqual(ocr.binding(files), ocr.binding(changed))
            with self.assertRaises(ValueError):
                ocr.verify(changed, target)
            with self.assertRaisesRegex(ValueError, "inventory"):
                ocr.verify(dict(files, extra=b"unexpected"), target)
        self.assertEqual(installers.file_mode("usr/lib/octact-desktop/ocr/octact-ocr-helper"), 0o755)
        self.assertEqual(installers.file_mode("usr/lib/octact-desktop/ocr/models/det.onnx"), 0o644)
