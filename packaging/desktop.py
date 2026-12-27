"""Build the desktop edition. Portable updater archives use release/bundle.py."""
import argparse
from contextlib import contextmanager
import gzip
import hashlib
import json
from io import BytesIO
import struct
import os
from pathlib import Path
import plistlib
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile

from PIL import Image

sys.path.insert(0, str(Path(__file__).resolve().parent / "release"))
from bundle import inventory
import desktop_release
from version import checked_notes, clean, require

DESKTOP_TAG = "octact_easytier"
SDK = "5ea526bbd728adda0da4d31219267e96460494a427e4894c4e09d9f320f4b9aa"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def windows_version(tag):
    """RT_VERSION with the same numeric and printable version for both PE images."""
    def align(data):
        return data + bytes(-len(data) % 4)

    def block(key, value=b"", children=b"", text=True):
        data = align(bytes(6) + (key + "\0").encode("utf-16le")) + value
        if children:
            data = align(data) + children
        return struct.pack("<HHH", len(data), len(value) // (2 if text else 1), text) + data[6:]

    major, minor, patch = map(int, tag[1:].split("."))
    require(max(major, minor, patch) <= 65535, "PE version overflow")
    high, low = major << 16 | minor, patch << 16
    fixed = struct.pack("<13I", 0xfeef04bd, 0x10000, high, low, high, low, 63, 0, 0x40004, 1, 0, 0, 0)
    fields = b"".join(align(block(k, (v + "\0").encode("utf-16le"))) for k, v in (
        ("ProductName", "Octact"), ("FileVersion", tag[1:]), ("ProductVersion", tag[1:])))
    strings = block("StringFileInfo", children=block("040904B0", children=fields))
    translation = block("Translation", struct.pack("<HH", 0x409, 1200), text=False)
    return block("VS_VERSION_INFO", fixed, align(strings) + block("VarFileInfo", children=translation), False)


def windows_resource(where, image, arch, tag=None):
    # One deterministic COFF .rsrc section for the Go linker. Each icon
    # and the icon group use a separate IMAGE_RESOURCE_DATA_ENTRY RVA.
    machine, reloc = (0x8664, 3) if arch == "amd64" else (0xaa64, 2)
    sizes = (16, 32, 48, 64, 128, 256)
    icons, group = {}, bytearray(struct.pack("<HHH", 0, 1, len(sizes)))
    for index, size in enumerate(sizes, 1):
        buf = BytesIO()
        image.resize((size, size)).save(buf, "PNG")
        payload = buf.getvalue()
        icons[index] = {0x409: payload}
        group.extend(struct.pack("<BBBBHHIH", size % 256, size % 256, 0, 0, 1, 32, len(payload), index))
    data, fixups = bytearray(), bytearray()

    def insert(entries):
        start = len(data)
        data.extend(struct.pack("<14xH", len(entries)) + bytes(len(entries) * 8))
        for i, (number, value) in enumerate(entries.items()):
            offset = len(data)
            if isinstance(value, dict):
                insert(value)
                offset |= 1 << 31
            else:
                fixups.extend(struct.pack("<IIH", offset, 0, reloc))
                data.extend(struct.pack("<II8x", offset + 16, len(value)))
                data.extend(value)
                data.extend(bytes(-len(data) % 4))
            struct.pack_into("<II", data, start + 16 + 8*i, number, offset)

    resources = {3: icons, 14: {1: {0x409: group}}}
    if tag:
        resources[16] = {1: {0x409: windows_version(tag)}}
    insert(resources)
    header = struct.pack("<HHIIIHH", machine, 1, 0, 60 + len(data) + len(fixups), 1, 0, 0)
    section = struct.pack("<8s8xIII4xH2xI", b".rsrc", len(data), 60, 60 + len(data),
                          len(fixups) // 10, 0x40000040)
    symbol = struct.pack("<8sIhHBBI", b".rsrc", 0, 1, 0, 3, 0, 4)
    (where / "icon.syso").write_bytes(header + section + data + fixups + symbol)


@contextmanager
def windows_source(icon, env):
    """Give each build its own module, including the linker's physical .syso inputs."""
    # Ask Go for just this target's source closure, including embedded schemas.
    # Never copy an entire checkout (which can contain local state and output).
    template = ('{{if and .Module .Module.Main}}'
                '{{range .GoFiles}}{{$.Dir}}/{{.}}{{"\\n"}}{{end}}'
                '{{range .EmbedFiles}}{{$.Dir}}/{{.}}{{"\\n"}}{{end}}{{end}}')
    files = subprocess.check_output(
        ["go", "list", "-deps", "-tags", DESKTOP_TAG, "-mod=readonly", "-buildvcs=false", "-f", template,
         "./platform/windows", "./platform/windows/launcher"], env=env, encoding="utf-8")
    with tempfile.TemporaryDirectory(prefix="octact-build-") as folder:
        module = Path(folder)
        checkout = Path.cwd().resolve()
        for name in ["go.mod", "go.sum", *files.splitlines()]:
            if not name:
                continue
            source = Path(name).resolve(strict=True)
            target = module / source.relative_to(checkout)
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, target)
        for package in ("platform/windows", "platform/windows/launcher"):
            shutil.copyfile(icon, module / package / ("desktop_windows_" + env["GOARCH"] + ".syso"))
        yield module


def verify_easytier():
    path = subprocess.check_output(["go", "list", "-mod=readonly", "-m", "-f", "{{.Dir}}",
                                    "github.com/easytier/easytier/easytier-go"], text=True).strip()
    core = Path(path) / "internal/artifact/easytier_core.wasm"
    if not path or not core.is_file() or digest(core) != desktop_release.WASM:
        raise ValueError("EasyTier core missing or invalid")


def build(args, root):
    verify_easytier()
    system, arch = args.system, args.arch
    mac, win = system == "darwin", system == "windows"
    home = root / "Octact.app/Contents" if mac else root / "Octact"
    directory = home / "MacOS" if mac else home
    directory.mkdir(parents=True)
    resources = home / "Resources" if mac else home
    resources.mkdir(exist_ok=True)
    html = resources / "workbench.html"
    shutil.copyfile("desktop/dist/workbench.html", html)
    if b"OCTACT_DOCUMENT_TOKEN" not in html.read_bytes():
        raise ValueError("run pnpm native first")
    icon = Image.open("assets/brand/octact-app-icon.jpg")
    native = resources / ("WebView2Loader.dll" if win else "OctactView" if mac else "workbench.py")
    if win:
        if not args.sdk or digest(args.sdk) != SDK:
            raise ValueError("expected Microsoft.Web.WebView2 1.0.3537.50 nupkg")
        cpu = "x64" if arch == "amd64" else "arm64"
        with zipfile.ZipFile(args.sdk) as sdk:
            native.write_bytes(sdk.read("build/native/" + cpu + "/WebView2Loader.dll"))
            (resources / "WebView2-LICENSE.txt").write_bytes(sdk.read("LICENSE.txt"))
    elif mac:
        icon.save(resources / "Octact.icns")
        plist = plistlib.loads(Path("packaging/darwin/Info.plist").read_bytes())
        plist.update(CFBundleIconFile="Octact", LSBackgroundOnly=False,
                     NSHighResolutionCapable=True, LSMinimumSystemVersion="13.0")
        if args.tag:
            plist.update(CFBundleShortVersionString=args.tag[1:], CFBundleVersion=args.tag[1:])
        (home / "Info.plist").write_bytes(plistlib.dumps(plist))
        target = "x86_64" if arch == "amd64" else arch
        subprocess.run(["xcrun", "swiftc", "-O", "-swift-version", "5",
                        "-target", target + "-apple-macos13.0",
                        "platform/darwin/helper/Workbench.swift", "-o", native], check=True)
        subprocess.run(["codesign", "--force", "--sign", "-", native], check=True)
    else:
        icon.resize((256, 256)).save(resources / "octact.png")
        shutil.copyfile("platform/linux/helper/workbench.py", native)
        entry = Path("packaging/linux/Octact.desktop").read_bytes()
        if args.tag:
            entry += f"\nX-Octact-Version={args.tag}\n".encode()
        (home / "Octact.desktop").write_bytes(entry)
    binary = directory / ("octact.exe" if win else "octact")
    flags = ("-s -w -X octact/core/app.revision=" + args.sha +
             " -X octact/core/app.modified=false -X octact/core/app.DesktopHash=" +
             digest(html) + " -X octact/core/app.NativeHash=" + digest(native))

    if args.tag:
        flags += " -X octact/core/app.Version=" + args.tag

    env = {**os.environ, "GOARCH": arch, "GOOS": system, "CGO_ENABLED": "0"}

    def compile_go(package, path, link, cwd=None):
        subprocess.run(["go", "build", "-tags", DESKTOP_TAG, "-mod=readonly", "-buildvcs=false", "-trimpath",
                        "-ldflags", link, "-o", path, package], check=True,
                       env=env, cwd=cwd)

    if win:
        windows_resource(root, icon, arch, args.tag)
        env["GOWORK"] = "off"
        with windows_source(root / "icon.syso", env) as module:
            compile_go("./platform/windows", binary, flags, module)
            compile_go("./platform/windows/launcher", directory / "OctactDesktop.exe",
                       "-s -w -H windowsgui -X main.digest=" + digest(binary), module)
    else:
        compile_go("./platform/" + system, binary, flags)
    payload = inventory(binary, args.tag or "dev", args.sha, system, arch,
                        Path("desktop/dist/THIRD-PARTY.txt").read_bytes())
    sbom = json.loads(payload.pop("SBOM.json"))
    for name, data in payload.items():
        (resources / name).write_bytes(data)
    (resources / "REVISION").write_bytes((args.sha + "\n").encode())
    shutil.copy("docs/easytier.md", resources / "easytier.md")
    shutil.copy("packaging/GPL-3.0.txt", resources / "GPL-3.0.txt")
    shutil.copy("docs/desktop.md", resources / "README.md")
    if mac:
        subprocess.run(["codesign", "--force", "--sign", "-", home.parent], check=True)
        subprocess.run(["codesign", "--verify", "--strict", "--deep", home.parent], check=True)
    # Signing rewrites the main Mach-O. Put the final digest outside the sealed bundle.
    sbom["metadata"]["component"]["hashes"][0]["content"] = digest(binary)
    sbom["components"].append({"type": "library", "name": "easytier_core.wasm",
                               "version": desktop_release.WASM_COMMIT,
                               "hashes": [{"alg": "SHA-256", "content": desktop_release.WASM}]})
    if win:
        sbom["components"].append({"type": "library", "name": "Microsoft.Web.WebView2Loader",
                                   "version": "1.0.3537.50", "hashes": [{"alg": "SHA-256", "content": digest(native)}]})
    ((root if mac else resources) / "SBOM.json").write_bytes((json.dumps(sbom, indent=2) + "\n").encode())
    if args.tag and subprocess.check_output(["go", "env", "GOHOSTOS"], text=True).strip() == system and \
            subprocess.check_output(["go", "env", "GOHOSTARCH"], text=True).strip() == arch:
        version = subprocess.check_output([binary, "version"]).decode()
        require(version.startswith(f"Octact {args.tag} {system}/{arch} go1.27.5 revision={args.sha} modified=false "),
                "wrong native version")
    return root if mac else home


def package(args):
    if not re.fullmatch("[a-f0-9]{40}", args.sha):
        raise ValueError("full revision required")
    if args.tag:
        checked_notes(args.tag, args.sha)
        desktop_release.filename(args.tag, args.system, args.arch)
        require(subprocess.check_output(["go", "env", "GOVERSION"], text=True).strip() == "go1.27.5", "Go version")
        subprocess.run(["go", "mod", "verify"], check=True)
    args.out.mkdir(exist_ok=True, parents=True)
    name = "Octact-desktop-" + args.system + "-" + args.arch
    if args.tag:
        name = "Octact-desktop-" + args.tag + "-" + args.system + "-" + args.arch
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        base = build(args, root)
        files = {p.relative_to(root).as_posix(): p for p in base.rglob("*") if p.is_file()}
        if args.system == "windows":
            archive = args.out / (name + ".zip")
            with zipfile.ZipFile(archive, "x", zipfile.ZIP_DEFLATED) as z:
                for key in sorted(files):
                    z.writestr(zipfile.ZipInfo(key), files[key].read_bytes(), zipfile.ZIP_DEFLATED)
            with zipfile.ZipFile(archive) as z:
                assert set(z.namelist()) == files.keys()
                for key, path in files.items():
                    assert z.read(key) == path.read_bytes()
        else:
            archive = args.out / (name + ".tar.gz")
            with archive.open("xb") as stream, gzip.GzipFile(fileobj=stream, mode="wb", mtime=0, filename="") as gz, tarfile.open(fileobj=gz, mode="w") as z:
                for key in sorted(files):
                    info = z.gettarinfo(str(files[key]), key)
                    info.mode = 0o755 if files[key].name in ("octact", "OctactView", "Octact.desktop") else 0o644
                    info.uid = info.gid = info.mtime = 0
                    info.uname = info.gname = ""
                    with files[key].open("rb") as f:
                        z.addfile(info, f)
            with tarfile.open(archive) as z:
                assert set(z.getnames()) == files.keys()
                for key, path in files.items():
                    assert z.extractfile(key).read() == path.read_bytes()
        if args.tag:
            desktop_release.verify_package(archive.read_bytes(), args.tag, args.sha, system=args.system, arch=args.arch)
            clean(args.sha)
        print(digest(archive), archive.name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("system", choices=["windows", "darwin", "linux"])
    parser.add_argument("arch", choices=["amd64", "arm64"])
    parser.add_argument("out", type=Path)
    parser.add_argument("--tag", help="reviewed stable version, requires a clean complete checkout")
    parser.add_argument("--sdk", type=Path)
    parser.add_argument("--sha", required=True)
    package(parser.parse_args())
