"""Offline native packaging contracts. No GUI, network or credentials required."""
from argparse import Namespace
from pathlib import Path
import os
import struct
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import desktop
import bundle


class Desktop(unittest.TestCase):
    def test_versions(self):
        data = desktop.windows_version("v0.3.0")
        self.assertIn("0.3.0\0".encode("utf-16le"), data)
        with self.assertRaises(ValueError):
            desktop.windows_version("v1.2.65536")

    def test_coff_architectures(self):
        class Icon:
            def resize(self, size):
                return self

            def save(self, out, kind):
                out.write(b"png")

        with tempfile.TemporaryDirectory() as tmp:
            for arch, magic in [("amd64", 0x8664), ("arm64", 0xaa64)]:
                desktop.windows_resource(Path(tmp), Icon(), arch, "v0.3.0")
                resource = (Path(tmp) / "icon.syso").read_bytes()
                self.assertEqual(struct.unpack_from("<H", resource)[0], magic)
                self.assertIn(desktop.windows_version("v0.3.0"), resource)

    def test_native_archives_and_modes(self):
        def build(args, root):
            home = root / "Octact"
            home.mkdir()
            names = ["workbench.html", "skills/demo/SKILL.md", "WebView2Loader.dll",
                     "LICENSE", "SBOM.json", "README.md", "Octact.exe", "octact-cli.exe"] \
                if args.system == "windows" else ["workbench.html", "skills/demo/SKILL.md", "octact"]
            for name in names:
                path = home / bundle.desktop_member(args.system, name)
                path.parent.mkdir(exist_ok=True, parents=True)
                path.write_bytes(name.encode())
            return home

        with tempfile.TemporaryDirectory() as temp, patch.object(desktop, "build", build), \
                patch.object(desktop, "verify_desktop") as verify:
            for system, arch in bundle.TARGETS:
                args = Namespace(out=Path(temp), sha="a"*40, tag=None, system=system, arch=arch)
                desktop.package(args)
                verify.assert_called_with(unittest.mock.ANY, "dev", args.sha, system, arch)
                file, = Path(temp).glob(f"Octact-desktop-{system}-{arch}.*")
                entries = bundle.unpack(file.read_bytes(), system)
                if system == "windows":
                    self.assertEqual(set(entries), {"Octact/Octact.exe", "Octact/octact-cli.exe",
                        "Octact/resources/skills/demo/SKILL.md", "Octact/resources/docs/README.md",
                        "Octact/resources/licenses/LICENSE", "Octact/resources/metadata/SBOM.json",
                        "Octact/resources/runtime/workbench.html", "Octact/resources/runtime/WebView2Loader.dll"})
                else:
                    self.assertEqual(entries["Octact/skills/demo/SKILL.md"], b"skills/demo/SKILL.md")
                with self.assertRaises(FileExistsError):
                    desktop.package(args)

    def test_bad_revision_and_archive(self):
        with self.assertRaises(ValueError):
            desktop.package(Namespace(sha="HEAD"))
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "bad.zip"
            with zipfile.ZipFile(path, "w") as z:
                link = zipfile.ZipInfo("Octact/octact-cli.exe")
                link.external_attr = 0o120777 << 16
                z.writestr(link, "external")
            with self.assertRaises(ValueError):
                bundle.unpack(path.read_bytes(), "windows")

    def test_isolated_windows_build(self):
        with tempfile.TemporaryDirectory() as temp:
            original = Path.cwd()
            self.addCleanup(os.chdir, original)
            os.chdir(temp)
            try:
                for path in ("go.mod", "go.sum", "platform/windows/main.go",
                             "platform/windows/launcher/main.go", "skills/demo/SKILL.md", "icon.syso", "secret"):
                    Path(path).parent.mkdir(parents=True, exist_ok=True)
                    Path(path).write_bytes(b"data")
                source = "platform/windows/main.go\nplatform/windows/launcher/main.go\nskills/demo/SKILL.md\n"
                with patch.object(desktop.subprocess, "check_output", return_value=source):
                    with desktop.windows_source(Path("icon.syso"), {"GOARCH": "arm64"}) as module:
                        self.assertFalse((module / "secret").exists())
                        self.assertTrue((module / "skills/demo/SKILL.md").is_file())
                        self.assertEqual(len(list(module.rglob("*.syso"))), 2)
            finally:
                os.chdir(original)


if __name__ == "__main__":
    unittest.main()
