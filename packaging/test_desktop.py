"""Offline native packaging contracts. No GUI, network or credentials required."""
from argparse import Namespace
import ast
from pathlib import Path
from io import BytesIO
import os
import struct
import tempfile
import unittest
from unittest.mock import Mock, patch
import zipfile

import desktop
import bundle
import icons
import installers

try:
    from PIL import Image
except ImportError:  # The offline template job runs without build dependencies.
    Image = None


class Desktop(unittest.TestCase):
    def test_startup_panel_language(self):
        path = Path(__file__).resolve().parents[1] / "platform/linux/helper/workbench.py"
        source = ast.parse(path.read_bytes(), filename=str(path))
        functions = [n for n in source.body if isinstance(n, ast.FunctionDef)
                     and n.name in ("system_locale", "panel")]
        gtk = Mock()
        scope = dict(os=os, Gtk=gtk, window=Mock(), loop=Mock())
        exec(compile(ast.Module(body=functions, type_ignores=[]), str(path), "exec"), scope)
        for locale, close in (("zh_CN.UTF-8", "关闭"), ("C", "Close")):
            with patch.dict(os.environ, {"LC_ALL": locale}):
                scope["panel"]("ERR_UNAVAILABLE · WebKitGTK 6")
            gtk.Button.assert_called_with(label=close)

    def test_versions(self):
        data = icons.windows_version("v0.3.0")
        self.assertIn("0.3.0\0".encode("utf-16le"), data)
        with self.assertRaises(ValueError):
            icons.windows_version("v1.2.65536")

    def test_ico_frames(self):
        for resource, name in {1: "octact", **icons.TRAY}.items():
            data = (icons.BRAND / (name + ".ico")).read_bytes()
            sizes = (16, 20, 24, 32, 40, 48, 64, 96, 128, 256) if resource == 1 else (16, 20, 24, 32)
            self.assertEqual(struct.unpack_from("<HHH", data), (0, 1, len(sizes)))
            offset = 6 + 16 * len(sizes)
            for i, size in enumerate(sizes):
                entry = struct.unpack_from("<BBBBHHII", data, 6 + i * 16)
                self.assertEqual(entry[:6], (size % 256, size % 256, 0, 0, 1, 32))
                length, start = entry[6:]
                self.assertEqual(offset, start)
                offset += length
                frame = data[start:offset]
                if size >= 64:
                    self.assertTrue(frame.startswith(b"\x89PNG\r\n\x1a\n"))
                    self.assertEqual(struct.unpack_from(">IIBB", frame, 16), (size, size, 8, 6))
                    continue
                self.assertEqual(struct.unpack_from("<IiiHHI", frame), (40, size, size * 2, 1, 32, 0))
                stride = ((size + 31) // 32) * 4
                mask = frame[40 + size * size * 4:]
                self.assertEqual(len(mask), stride * size)
                for y in range(size):
                    for x in range(size):
                        alpha = frame[43 + 4 * (size * y + x)]
                        self.assertEqual(bool(mask[y * stride + x // 8] & (128 >> (x % 8))), alpha == 0)
            self.assertEqual(offset, len(data))

    @unittest.skipUnless(Image, "Pillow is installed in the native build job")
    def test_rgba_masters_and_generated_icons(self):
        for name, size in [("octact-app-icon-1024", 1024), ("octact-app-icon-small-128", 128),
                           *((name, 128) for name in icons.TRAY.values())]:
            with Image.open(icons.BRAND / (name + ".png")) as image:
                self.assertEqual((image.format, image.mode, image.size), ("PNG", "RGBA", (size, size)))
                for x in (0, size - 1):
                    for y in (0, size - 1):
                        self.assertEqual(image.getpixel((x, y))[3], 0)
        for resource, frames in icons.icon_groups(True).items():
            name = icons.TRAY.get(resource, "octact")
            with Image.open(icons.BRAND / (name + ".ico")) as file:
                for size, data in frames.items():
                    # PNG compression can differ between platform zlib builds.
                    with Image.open(BytesIO(icons.ico({size: data}))) as generated:
                        self.assertEqual(file.ico.getimage((size, size)).tobytes(), generated.tobytes())
                        for x in (0, size - 1):
                            for y in (0, size - 1):
                                self.assertEqual(generated.getpixel((x, y))[3], 0)

    @unittest.skipUnless(Image, "Pillow is installed in the native build job")
    def test_linux_images(self):
        files = icons.linux_icons()
        self.assertEqual(files.keys(), icons.LINUX_ICONS)
        for path, size in icons.HICOLOR.items():
            with Image.open(BytesIO(files[path])) as image:
                self.assertEqual((image.mode, image.size), ("RGBA", (size, size)))
                self.assertEqual(image.getpixel((0, 0))[3], 0)
        files.update({"helper/" + key: key.encode() for key in installers.GUI_FILES})
        blob = installers.deb(files, "desktop", "dev", "amd64")
        self.assertEqual(installers.read_deb(blob, "desktop", "dev", "amd64"), files)

    @unittest.skipUnless(Image, "Pillow is installed in the native build job")
    def test_coff_architectures(self):
        def directory(offset):
            count, = struct.unpack_from("<H", section, offset + 14)
            return dict(struct.unpack_from("<II", section, offset + 16 + 8*i) for i in range(count))

        def leaf(entry):
            offset = directory(entry & 0x7fffffff)[0x409]
            start, size = struct.unpack_from("<II", section, offset)
            return section[start:start+size]

        with tempfile.TemporaryDirectory() as tmp:
            for arch, magic in [("amd64", 0x8664), ("arm64", 0xaa64)]:
                for full in (True, False):
                    icons.windows_resource(Path(tmp), arch, "v0.3.0", desktop=full)
                    resource = (Path(tmp) / "icon.syso").read_bytes()
                    self.assertEqual(struct.unpack_from("<H", resource)[0], magic)
                    section = resource[60:]
                    types = directory(0)
                    self.assertEqual(leaf(directory(types[16] & 0x7fffffff)[1]), icons.windows_version("v0.3.0"))
                    groups = directory(types[14] & 0x7fffffff)
                    frames = directory(types[3] & 0x7fffffff)
                    self.assertEqual(set(groups), {1, 2, 3, 4, 5} if full else {1})
                    self.assertEqual(len(frames), 26 if full else 10)
                    for rid, entry in groups.items():
                        group = leaf(entry)
                        sizes = icons.APP_SIZES if rid == 1 else icons.TRAY_SIZES
                        self.assertEqual(struct.unpack_from("<HHH", group), (0, 1, len(sizes)))
                        for i, size in enumerate(sizes):
                            pos = 6 + 14 * i
                            index, = struct.unpack_from("<H", group, pos + 12)
                            self.assertEqual(group[pos:pos+12], icons.icon_entry(size, leaf(frames.pop(index))))
                    self.assertFalse(frames)

    def test_setup_icon(self):
        script = Path("packaging/windows/setup.iss").read_text(encoding="utf-8")
        self.assertIn("SetupIconFile={#SetupIcon}", script)
        self.assertIn(r"UninstallDisplayIcon={app}\{#Icon}", script)
        with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, ISCC="ISCC"), \
                patch.object(installers, "bootstrap", return_value={"setup-agent.exe": b"MZ"}), \
                patch.object(installers.subprocess, "run") as run:
            for kind, exe in [("desktop", "Octact.exe"), ("cli", "octact-cli.exe")]:
                installers.windows(Path(tmp) / "Setup.exe", {exe: b"exe"}, kind, "dev", "a"*40, "amd64")
                cmd = run.call_args.args[0]
                self.assertIn("/DSetupIcon=" + str(icons.BRAND / "octact.ico"), cmd)
                self.assertIn("/DIcon=" + exe, cmd)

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

    def test_linux_gui_payload(self):
        for arch, machine in (("amd64", 62), ("arm64", 183)):
            # Synthetic ELF for offline tests. Native CI also loads the actual
            # library from the installed layout of the target architecture.
            header = b"\x7fELF\x02\x01\x01" + bytes(9) + struct.pack("<HH", 3, machine) + bytes(44)
            helpers = {"helper/x11.so": header}
            for name in ("gui-helper", "portal.py"):
                helpers["helper/" + name] = (Path("platform/linux/helper") / name).read_bytes()
            binary = b"|".join(bundle.digest(data).encode() for data in helpers.values())
            payload = {"octact": binary, **helpers, icons.SCALABLE: (icons.BRAND / "octact-icon.svg").read_bytes()}
            for name in icons.TRAY.values():
                payload[name + ".png"] = (icons.BRAND / (name + ".png")).read_bytes()
            for key, size in icons.HICOLOR.items():
                payload[key] = b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR" + size.to_bytes(4, "big") * 2 + b"\x08\x06"
            files = {"Octact/" + k: v for k, v in payload.items()}
            bundle.verify_linux_helper(files, "Octact/octact", arch)
            with self.assertRaises(ValueError):
                bundle.verify_linux_helper(files, "Octact/octact", "arm64" if arch == "amd64" else "amd64")
            for name in helpers:
                with self.assertRaises(ValueError):
                    bundle.verify_linux_helper({**files, "Octact/" + name: b"changed"}, "Octact/octact", arch)
                with self.assertRaises(ValueError):
                    installers.deb({k: v for k, v in payload.items() if k != name}, "desktop", "dev", arch)
            deb = installers.deb(payload, "desktop", "dev", arch)
            self.assertEqual(installers.read_deb(deb, "desktop", "dev", arch), payload)
            installed = installers.linux_files(payload, "desktop")
            for name in ("gui-helper", "portal.py", "x11.so"):
                self.assertEqual(installed["usr/libexec/octact/" + name], helpers["helper/" + name])
            mode = installers.file_mode
            with patch.object(installers, "file_mode", lambda k: 0o644 if k.endswith("/gui-helper") else mode(k)):
                wrong = installers.deb(payload, "desktop", "dev", arch)
            with self.assertRaises(ValueError):
                installers.read_deb(wrong, "desktop", "dev", arch)
            self.assertNotIn("Depends:", installers.control("cli", "dev", arch).decode())
            deps = installers.control("desktop", "dev", arch).decode()
            for dep in ("gir1.2-atspi-2.0", "at-spi2-core", "python3-pil", "libxtst6",
                        "gir1.2-gtk-4.0", "gir1.2-secret-1", "gstreamer1.0-pipewire"):
                self.assertIn(dep, deps)
            self.assertNotIn("-dev", deps)
            self.assertNotIn("gtk-3.0", deps)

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
