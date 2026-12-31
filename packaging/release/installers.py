"""Native installer formats. Read back payloads without executing downloaded code."""
from codecs import BOM_UTF8
import gzip
import hashlib
from io import BytesIO
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import tarfile
import tempfile

from icons import windows_resource, BRAND, HICOLOR, LINUX_ICONS, SCALABLE, TRAY
from version import STABLE, require


def name(kind, tag, system, arch):
    require(kind in ("cli", "desktop") and (tag == "dev" or STABLE.fullmatch(tag))
            and system in ("windows", "linux") and arch in ("amd64", "arm64"), "installer target")
    suffix = "-Setup.exe" if system == "windows" else ".deb"
    return f"Octact-{kind}-{tag}-{system}-{arch}{suffix}"


def binding(kind, tag, sha, arch):
    return f"Octact {kind} {tag} {arch} {sha}"


def windows_path(kind, key):
    if kind == "desktop" or key == "octact-cli.exe":
        return key
    return "resources/" + ("metadata/" if key == "SBOM.json" else "licenses/") + key


def bootstrap(work, kind, arch):
    env = dict(os.environ, GOOS="windows", GOARCH=arch, CGO_ENABLED="0", GOWORK="off")
    module = work / "bootstrap"
    module.mkdir()
    for name in ("go.mod", "go.sum"):
        shutil.copyfile(name, module / name)
    for source in (BRAND.parents[1] / "platform/windows/bootstrap").glob("*.go"):
        if source.name.endswith("_test.go"):
            continue
        shutil.copyfile(source, module / source.name)
    windows_resource(module, arch, desktop=kind == "desktop")
    result = {}
    for name in (["setup-agent.exe", "setup-gui.exe"] if kind == "desktop" else ["setup-agent.exe"]):
        flags = "-s -w -X main.edition=" + kind
        if name == "setup-gui.exe":
            flags += " -H windowsgui -X main.gui=yes"
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-mod=readonly",
                        "-ldflags", flags, "-o", str(work / name), "."], cwd=module, env=env, check=True)
        result[name] = (work / name).read_bytes()
    return result


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def windows(path, payload, kind, tag, sha, arch):
    # Inno's solid, uncompressed stream contains the inventory followed by
    # the exact files in [Files] order. No extraction tool is needed on Linux.
    compiler = os.environ.get("ISCC") or shutil.which("ISCC") or (
        Path(os.environ["ProgramFiles(x86)"]) / "Inno Setup 6/ISCC.exe")
    info = binding(kind, tag, sha, arch)
    directory = {"desktop": "Octact", "cli": "Octact CLI"}[kind]
    args = {"Edition": kind, "CPU": arch, "Title": directory, "Tag": tag, "Binding": info.rsplit(" ", 1)[0],
            "Allowed": "x64os" if arch == "amd64" else "arm64",
            "SetupIcon": str(BRAND / "octact.ico"),
            "Icon": "Octact.exe" if kind == "desktop" else "octact-cli.exe",
            "Numeric": "0.0.0.0" if tag == "dev" else tag[1:] + ".0",
            "Output": str(path.parent.resolve()), "Base": path.stem}
    with tempfile.TemporaryDirectory() as temp:
        work = Path(temp)
        # Mark only the compiler input as UTF-8 regardless of the runner's code page.
        source = Path("packaging/windows/setup.iss").read_bytes()
        (work / "setup.iss").write_bytes(BOM_UTF8 + source)
        launchers = bootstrap(work, kind, arch)
        files = {windows_path(kind, k): v for k, v in payload.items()}
        require(len(files) == len(payload), "installer path collision")
        for key in files:
            require(re.fullmatch(r"[a-zA-Z0-9_./-]+", key) and ".." not in key and not key.startswith("/"),
                    "invalid installer path")
        manifest = {"OctactInstaller": info,
                    "Files": [{"Path": k, "Size": len(v), "SHA256": sha256(v)} for k, v in files.items()],
                    "Lengths": {k: len(v) for k, v in launchers.items()},
                    "Entries": {k: sha256(v) for k, v in launchers.items()}}
        index = json.dumps(manifest, separators=(",", ":")).encode() + b"\n"
        pack = index + b"".join(files.values())
        (work / "payload.bin").write_bytes(pack)
        args.update(PackHash=sha256(pack), AgentHash=manifest["Entries"]["setup-agent.exe"],
                    GuiHash=manifest["Entries"].get("setup-gui.exe", "none"))
        subprocess.run([compiler, "/Q", *[f"/D{k}={v}" for k, v in args.items()], "setup.iss"],
                       cwd=work, check=True)


def read_setup(data, info):
    offset = int.from_bytes(data[60:64], "little")
    require(data[:2] == b"MZ" and data[offset:offset+4] == b"PE\0\0"
            and info.rsplit(" ", 1)[0].encode("utf-16le") in data[:4 << 20], "wrong Setup executable")
    start = data.find(b'{"OctactInstaller":')
    end = data.find(b"\n", start, start + 16384)
    require(0 < start < end and data[start-4:start] == b"zlb\x1a", "missing Inno payload")
    index = json.loads(data[start:end])
    require(index["OctactInstaller"] == info, "wrong installer")
    if "Files" in index:
        desktop = info.startswith("Octact desktop ")
        require(0 < len(index["Files"]) < 65, "bad Setup count")
        result = {}
        pos = end + 1
        for entry in index["Files"]:
            key, size = entry["Path"], entry["Size"]
            require(type(size) is int and 0 < size <= len(data) - pos and key not in result,
                    "bad Setup entry")
            body = data[pos:pos+size]
            require(sha256(body) == entry["SHA256"], "Setup payload digest")
            pos += size
            result[key] = body
        names = ["setup-agent.exe"] + (["setup-gui.exe"] if desktop else [])
        require(list(index["Entries"]) == names, "Setup launcher inventory")
        for name in names:
            length = index["Lengths"][name]
            require(type(length) is int and 64 < length <= len(data) - pos and data[pos:pos+2] == b"MZ"
                    and sha256(data[pos:pos+length]) == index["Entries"][name], "Setup launcher digest")
            pe = int.from_bytes(data[pos+60:pos+64], "little")
            machine = b"\x64\x86" if info.split()[3] == "amd64" else b"\x64\xaa"
            require(pe + 6 <= length and data[pos+pe:pos+pe+6] == b"PE\0\0" + machine, "wrong launcher CPU")
            pos += length
        if not desktop:
            require(len(result) == 4, "unexpected CLI file")
            result = {key: result[windows_path("cli", key)] for key in
                      ("octact-cli.exe", "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json")}
        return result
    require(0 < len(index["files"]) < 65, "wrong installer")
    result = {}
    pos = end + 1
    for key, size in index["files"]:
        require(key not in result and type(size) is int and 0 < size <= len(data) - pos, "bad Setup entry")
        result[key] = data[pos:pos+size]
        pos += size
    return result


# Files in the private desktop archive move to a fixed root-owned
# directory in the deb. The headless package never owns these paths.
GUI_PREFIX = "usr/libexec/octact/"
GUI_FILES = ("gui-helper", "portal.py", "x11.so")
DESKTOP_DEPS = (
    "libstdc++6", "libgcc-s1",
    "python3", "python3-gi", "gir1.2-gtk-4.0", "gir1.2-webkit-6.0",
    "at-spi2-core", "gir1.2-atspi-2.0",
    "libx11-6", "libxext6", "libxtst6", "libxss1", "python3-pil",
    "xdg-desktop-portal", "gir1.2-secret-1", "gir1.2-gstreamer-1.0",
    "gstreamer1.0-pipewire", "gstreamer1.0-plugins-base", "gstreamer1.0-plugins-good",
)


def control(kind, tag, arch):
    version = "0.0.0~dev" if tag == "dev" else tag[1:]
    deps = "Depends: " + ", ".join(DESKTOP_DEPS) + "\n" if kind == "desktop" else ""
    return (f"Package: octact-{kind}\nVersion: {version}\nArchitecture: {arch}\n"
            "Maintainer: Octact maintainers <maintainers@example.invalid>\nSection: net\nPriority: optional\n"
            f"{deps}Description: Octact {kind} for private networks\n").encode()


def linux_files(payload, kind):
    if kind == "cli":
        return {("usr/bin/octact" if k == "octact" else "usr/share/doc/octact-cli/" + k): v
                for k, v in payload.items()}
    require(LINUX_ICONS <= payload.keys(), "missing desktop icons")
    require(all("helper/" + name in payload for name in GUI_FILES), "missing desktop helper")
    files = {}
    for k, v in payload.items():
        if k.startswith("helper/"):
            name = k.removeprefix("helper/")
            require(name in GUI_FILES, "unexpected helper file")
            files[GUI_PREFIX + name] = v
        elif k in HICOLOR or k == SCALABLE:
            files["usr/share/icons/" + k] = v
        else:
            files["usr/lib/octact-desktop/" + k] = v
    files["usr/share/applications/Octact.desktop"] = (
        b"[Desktop Entry]\nType=Application\nName=Octact\nExec=/usr/lib/octact-desktop/octact desktop\n"
        b"Icon=octact\nStartupWMClass=Octact\nTerminal=false\nCategories=Network;RemoteAccess;\n")
    return files


def control_files(kind, tag, arch):
    files = {"control": control(kind, tag, arch)}
    if kind == "desktop":
        # No user home traversal from a root package script. XDG TryExec is
        # unique to this installation, retained across in-place upgrades.
        files["postinst"] = b"""#!/bin/sh
set -eu
[ "$1" = configure ] || exit 0
cd /usr/lib/octact-desktop
if [ ! -L login ]; then
    name="login-$(cat /proc/sys/kernel/random/uuid)"
    ln -s octact "$name"
    ln -s "$name" login
fi
"""
        files["postrm"] = b"""#!/bin/sh
set -eu
case "$1" in remove|purge) ;; *) exit 0 ;; esac
dir=/usr/lib/octact-desktop
[ -L "$dir/login" ] || exit 0
cd "$dir"
name=$(readlink login)
case "$name" in *[!a-z0-9-]*|'') exit 1 ;; login-*) rm -f -- "$name" login ;; esac
"""
    return files


def file_mode(path):
    if path in ("postinst", "postrm"):
        return 0o755
    return 0o755 if path.endswith(("/octact", "/Octact.desktop", "/ocr/octact-ocr-helper")) or path == GUI_PREFIX + "gui-helper" else 0o644


def tar(files):
    buf = BytesIO()
    with tarfile.open(fileobj=buf, mode="w", format=tarfile.USTAR_FORMAT) as out:
        for parent in sorted({str(p) for key in files for p in PurePosixPath(key).parents if str(p) != "."}):
            item = tarfile.TarInfo("./" + parent)
            item.type, item.mode = tarfile.DIRTYPE, 0o755
            out.addfile(item)
        for key, data in sorted(files.items()):
            item = tarfile.TarInfo("./" + key)
            item.mode = file_mode(key)
            item.size = len(data)
            out.addfile(item, BytesIO(data))
    return gzip.compress(buf.getvalue(), compresslevel=6, mtime=0)


def deb(payload, kind, tag, arch):
    # Debian binary package format 2.0, ordinary ar with two gzip tar members.
    buf = BytesIO()
    buf.write(b"!<arch>\n")
    for member, data in (("debian-binary", b"2.0\n"), ("control.tar.gz", tar(control_files(kind, tag, arch))),
                         ("data.tar.gz", tar(linux_files(payload, kind)))):
        buf.write(f"{member:<16}{0:<12}{0:<6}{0:<6}{'100644':<8}{len(data):<10}\x60\n".encode())
        buf.write(data)
        if len(data) % 2:
            buf.write(b"\n")
    return buf.getvalue()


def read_deb(data, kind, tag, arch):
    raw = BytesIO(data)
    require(raw.read(8) == b"!<arch>\n", "not a deb")

    def member(key):
        header = raw.read(60)
        require(header[:16].rstrip() == key and header[58:] == b"\x60\n", "unexpected ar member")
        size = int(header[48:58])
        require(0 < size <= len(data), "invalid ar size")
        body = raw.read(size)
        require(len(body) == size and (size % 2 == 0 or raw.read(1) == b"\n"), "truncated ar member")
        return body

    def untar(key):
        result = {}
        directories = set()
        with gzip.GzipFile(fileobj=BytesIO(member(key))) as gz:
            buf = gz.read((160 << 20) + 1)
        require(len(buf) <= 160 << 20, "oversized deb")
        with tarfile.open(fileobj=BytesIO(buf), mode="r:") as src:
            for entry in src:
                path = entry.name.removeprefix("./")
                if entry.type == tarfile.DIRTYPE:
                    require(entry.mode == 0o755 and entry.name == "./" + path and not entry.uid and not entry.gid
                            and not entry.size and path not in directories and len(directories) < 64, "deb directory")
                    directories.add(path)
                    continue
                mode = file_mode(path)
                require(entry.type == tarfile.REGTYPE and entry.name == "./" + path and path not in result
                        and entry.mode == mode and not entry.uid and not entry.gid and 0 < entry.size <= len(buf)
                        and not entry.pax_headers and len(result) < 65, "invalid deb entry")
                result[path] = src.extractfile(entry).read()
        require(directories == {str(p) for k in result for p in PurePosixPath(k).parents if str(p) != "."},
                "deb parent mismatch")
        return result

    require(member(b"debian-binary") == b"2.0\n" and untar(b"control.tar.gz") ==
            control_files(kind, tag, arch), "incorrect deb control")
    files = untar(b"data.tar.gz")
    require(not raw.read(1), "trailing deb member")
    if kind == "desktop":
        prefix = "usr/lib/octact-desktop/"
        payload = {k[len(prefix):]: v for k, v in files.items() if k.startswith(prefix)}
        payload.update({"helper/" + k[len(GUI_PREFIX):]: v for k, v in files.items() if k.startswith(GUI_PREFIX)})
        for key in (*HICOLOR, SCALABLE):
            path = "usr/share/icons/" + key
            require(path in files and key not in payload, "missing or duplicate hicolor icon")
            payload[key] = files[path]
        require(payload[SCALABLE] == (BRAND / "octact-icon.svg").read_bytes(), "wrong scalable icon")
        for key, size in HICOLOR.items():
            header = b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR" + size.to_bytes(4, "big") * 2 + b"\x08\x06"
            require(payload[key].startswith(header), "wrong hicolor PNG " + key)
        for name in TRAY.values():
            key = name + ".png"
            require(payload.get(key) == (BRAND / key).read_bytes(), "wrong tray icon " + key)
    else:
        payload = {k.rsplit("/", 1)[-1]: v for k, v in files.items()}
    require(linux_files(payload, kind) == files, "deb layout")
    return payload


def read(data, kind, tag, sha, system, arch):
    name(kind, tag, system, arch)
    require(0 < len(data) <= 96 << 20 and re.fullmatch("[0-9a-f]{40}", sha), "bad installer metadata")
    if system == "windows":
        return read_setup(data, binding(kind, tag, sha, arch))
    return read_deb(data, kind, tag, arch)
