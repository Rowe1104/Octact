"""Build and verify private staging archives and public release assets."""
import argparse
import gzip
import hashlib
from io import BytesIO
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tarfile
import tempfile
import zipfile

import installers
import ocr
from icons import LINUX_ICONS, windows_resource, windows_source

from version import REPO, checked_notes, clean, require

TARGETS = [(system, arch) for system in ("windows", "linux") for arch in ("amd64", "arm64")]
MANIFEST = "OCTACT-MANIFEST.sha256"
METADATA = {"LICENSE.txt", "THIRD-PARTY.txt", "dist-manifest.json", "SHA256SUMS.txt"}
FIXED = {"index.html", "octact-mark.svg"}
ASSET = re.compile(r"assets/[a-zA-Z0-9_.-]+\.(js|css)")
DEVICE = re.compile(r"(con|prn|aux|nul|com[1-9]|lpt[1-9])\.", re.I)


WINDOWS_CLI = "octact-cli.exe"
WINDOWS_GUI = "Octact.exe"


def desktop_member(system, name):
    """Map a logical desktop member to its path below the Octact directory."""
    if system != "windows" or name in (WINDOWS_GUI, WINDOWS_CLI):
        return name
    if name.startswith(("skills/", "ocr/")):
        return "resources/" + name
    if name in ("workbench.html", "WebView2Loader.dll"):
        group = "runtime"
    elif name in ("README.md", "easytier.md"):
        group = "docs"
    elif name in ("REVISION", "SBOM.json"):
        group = "metadata"
    elif name in ("LICENSE", "GPL-3.0.txt", "THIRD_PARTY_NOTICES.txt", "WebView2-LICENSE.txt"):
        group = "licenses"
    else:
        raise ValueError("unknown desktop member " + name)
    return f"resources/{group}/{name}"


def staging_cli(tag, system, arch):
    require((system, arch) in TARGETS, "unsupported target")
    ext = "zip" if system == "windows" else "tar.gz"
    return f"octact_{tag}_{system}_{arch}.{ext}"


WASM = "23184c6e2619e1848e5d682d055911f4625eae77cc35020fcc83df1a4dd792ba"
# GitHub zipball commits for the Go module and the embedded Rust/WASM source.
WASM_COMMIT = "469614084533781d4352668042a31594718f604a"
SOURCES = {
    "2d5d1c9ee8538dbed4e3111f4f19e73a279a7d3c": "966475bc5dbd787b3cded45a159089e0ce63833651705cc1bf1e6d7b9c5a5b66",
    WASM_COMMIT: "2f96088b9879e5b7f5063bc9e6de58eb1a208376e696b70b7f4492a922420c22",
}


def staging_desktop(tag, system, arch):
    require((system, arch) in TARGETS, "unsupported release desktop")
    label = "" if tag == "dev" else tag + "-"
    return f"Octact-desktop-{label}{system}-{arch}" + (".zip" if system == "windows" else ".tar.gz")


def filename(tag, system, arch):
    require((system, arch) in TARGETS, "unsupported target")
    return installers.name("cli", tag, system, arch)


def desktop_name(tag, system, arch):
    require((system, arch) in TARGETS, "unsupported target")
    return installers.name("desktop", tag, system, arch)


def tar_name(tag, arch):
    return filename(tag, "linux", arch).removesuffix(".deb") + ".tar.gz"


def asset_names(tag):
    installers = {fn(tag, *target) for target in TARGETS for fn in (filename, desktop_name)}
    return installers | {tar_name(tag, arch) for system, arch in TARGETS if system == "linux"} | {f"Octact-source-{tag}.zip"}


def source_bundle(sha, fetch):
    data = BytesIO()
    with zipfile.ZipFile(data, "w") as out:
        code = subprocess.check_output(["git", "archive", "--format=zip", "--prefix=Octact/", sha])
        out.writestr("Octact-" + sha + ".zip", code)
        for commit, expected in SOURCES.items():
            raw = fetch(commit)
            require(digest(raw) == expected, "upstream archive changed at " + commit)
            out.writestr("EasyTier-" + commit + ".zip", raw)
        out.write("docs/easytier.md", "REBUILD.md")
    return data.getvalue()


def verify_easytier():
    path = go("list", "-mod=readonly", "-m", "-f", "{{.Dir}}", "github.com/easytier/easytier/easytier-go")
    wasm = Path(path) / "internal/artifact/easytier_core.wasm"
    require(path and wasm.is_file() and digest(wasm.read_bytes()) == WASM, "EasyTier WASM missing or invalid")


def skills():
    # Only package readable, regular skill documents, never local configuration.
    root = Path("skills")
    result = {}
    for path in sorted(root.glob("*/SKILL.md")):
        for item in (root, path.parent, path):
            require(not item.is_symlink() and not getattr(item.lstat(), "st_file_attributes", 0)
                    & stat.FILE_ATTRIBUTE_REPARSE_POINT, "linked skill")
        require(re.fullmatch("[a-z0-9_-]+", path.parent.name) and path.is_file(), "invalid skill path")
        data = path.read_bytes()
        require(data.decode().strip() and b"\0" not in data, "invalid skill document")
        result[path.as_posix()] = data
    return result


def skill_text():
    # The portable updater accepts only a fixed set of paths. Preserve each
    # readable document verbatim in the notices file, with its relative name.
    return b"".join(b"\n\n--- " + name.encode() + b" ---\n" + data for name, data in skills().items())


def digest(data):
    return hashlib.sha256(data).hexdigest()


def sums(files):
    return "".join(f"{digest(files[name])}  {name}\n" for name in sorted(files)).encode("ascii")


def check_assets(folder, tag):
    names = asset_names(tag)
    require({p.name for p in folder.iterdir()} == names | {"SHA256SUMS"}, "wrong asset set")
    for p in folder.iterdir():
        require(p.is_file() and not p.is_symlink() and p.stat().st_nlink == 1 and 0 < p.stat().st_size <= 96 << 20,
                "invalid release file")
    files = {name: (folder / name).read_bytes() for name in names}
    checksum = (folder / "SHA256SUMS").read_bytes()
    require(checksum == sums(files), "SHA256SUMS mismatch")
    return {**files, "SHA256SUMS": checksum}


def unique(entries):
    obj = dict(entries)
    require(len(obj) == len(entries), "duplicate JSON key")
    return obj


def desktop(root):
    # Compare both original manifests with the actual files BEFORE filtering.
    files = {}
    require(root.is_dir() and not root.is_symlink() and
            not (getattr(root.lstat(), "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT),
            "invalid dist")
    for path in root.rglob("*"):
        name = path.relative_to(root).as_posix()
        require(not path.is_symlink() and
                not (getattr(path.lstat(), "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT),
                "linked desktop entry")
        if name == "assets" and path.is_dir():
            continue
        require(path.is_file() and path.stat().st_nlink == 1 and path.stat().st_size and
                (name in FIXED | METADATA or ASSET.fullmatch(name)), "unexpected desktop entry " + name)
        files[name] = path.read_bytes()
    require(FIXED | METADATA <= files.keys() and len(set(k.lower() for k in files)) == len(files),
            "missing or aliased desktop entries")
    checksum = files.pop("SHA256SUMS.txt")
    expected = [f"{digest(data)}  {name}\n".encode() for name, data in files.items()]
    require(sorted(checksum.splitlines(keepends=True)) == sorted(expected), "desktop SHA256SUMS.txt")
    manifest = json.loads(files.pop("dist-manifest.json").decode(), object_pairs_hook=unique)
    require(manifest == {"version": 1, "files": {k: digest(v) for k, v in files.items()}}
            and type(manifest["version"]) is int,
            "desktop dist-manifest.json")
    require(files.pop("LICENSE.txt") == Path("LICENSE").read_bytes(), "desktop license mismatch")
    notices = files.pop("THIRD-PARTY.txt")
    require(all(any(name.endswith("." + ext) for name in files) for ext in ("js", "css")),
            "missing desktop assets")
    for name, data in files.items():
        require(not any(meta.lower().encode() in data.lower() for meta in METADATA),
                "runtime references excluded metadata in " + name)
    refs = re.findall(r'(?:src|href)="\./([^"]+)"', files["index.html"].decode())
    require(set(refs) <= files.keys() and any(ref.endswith(".js") for ref in refs)
            and any(ref.endswith(".css") for ref in refs), "invalid desktop references")
    return {"desktop/" + k: v for k, v in files.items()}, notices


def go(*args, **env):
    return subprocess.check_output(["go", *args], env={**os.environ, **env}).decode().strip()


def inventory(binary, tag, sha, system, arch, notices):
    linked = [line.strip().split("\t") for line in go("version", "-m", str(binary)).splitlines()
              if line.startswith("\tdep\t")]
    require(linked and all(len(row) == 4 for row in linked), "unexpected dependency or local replacement")
    modules = dict(line.split("\t", 1) for line in go("list", "-mod=readonly", "-m", "-f",
                   "{{if .Dir}}{{.Path}}\t{{.Dir}}{{end}}", *(row[1] for row in linked)).splitlines() if line)
    goroot = Path(go("env", "GOROOT"))
    texts = [notices, b"Go go1.27.5", (goroot / "LICENSE").read_bytes(), (goroot / "PATENTS").read_bytes()]
    components = [{"type": "library", "name": "Go runtime and standard library", "version": "go1.27.5"}]
    packages = re.findall(r"^(react|react-dom|scheduler|valibot) ([\d.]+)$", notices.decode(), re.M)
    require(sorted(name for name, _ in packages) == ["react", "react-dom", "scheduler", "valibot"],
            "desktop license inventory")
    for name, version in packages:
        components.append({"type": "library", "name": name, "version": version,
                           "purl": f"pkg:npm/{name}@{version}"})
    lock = Path("go.sum").read_text().splitlines()
    for _, name, version, checksum in linked:
        require(f"{name} {version} {checksum}" in lock, "unexpected linked module")
        folder = Path(modules[name])
        licenses = sorted(p for p in folder.iterdir() if p.name.upper().startswith(
            ("LICENSE", "COPYING", "NOTICE", "PATENTS")) and p.is_file())
        require(any(p.name.upper().startswith(("LICENSE", "COPYING")) for p in licenses),
                "missing license for " + name)
        path = re.sub("[A-Z]", lambda match: "!" + match[0].lower(), name)
        texts.append(f"{name} {version}\nSource: https://proxy.golang.org/{path}/@v/{version}.zip".encode())
        texts.extend(p.read_bytes() for p in licenses)
        components.append({"type": "library", "name": name, "version": version,
                           "purl": f"pkg:golang/{name}@{version}"})
    require(any(c["name"] == "github.com/easytier/easytier/easytier-go" for c in components),
            "missing linked EasyTier module")
    components.append({"type": "library", "name": "easytier_core.wasm", "version": WASM_COMMIT,
                       "hashes": [{"alg": "SHA-256", "content": WASM}]})
    texts.append(Path("packaging/GPL-3.0.txt").read_bytes())
    app = {"type": "application", "name": "Octact", "version": tag,
           "hashes": [{"alg": "SHA-256", "content": digest(binary.read_bytes())}],
           "externalReferences": [{"type": "vcs", "url": f"https://github.com/{REPO}/tree/{sha}"}],
           "properties": [{"name": k, "value": v} for k, v in [
               ("commit", sha), ("GOOS", system), ("GOARCH", arch),
               ("go.sum.sha256", digest(Path("go.sum").read_bytes())),
               ("pnpm-lock.yaml.sha256", digest(Path("desktop/pnpm-lock.yaml").read_bytes()))]]}
    bom = {"bomFormat": "CycloneDX", "specVersion": "1.5", "version": 1,
           "metadata": {"component": app}, "components": components}
    return {"LICENSE": Path("LICENSE").read_bytes(), "THIRD_PARTY_NOTICES.txt": b"\n\n".join(texts),
            "SBOM.json": (json.dumps(bom, indent=2) + "\n").encode()}


def validate_payload(files, exe):
    # Keep the producer within core/internal/update/archive.go on every OS.
    require(len(files) <= 65 and sum(map(len, files.values())) <= 160 * 1024 * 1024,
            "package exceeds updater file count or size limit")
    limits = {exe: 96 * 1024 * 1024, MANIFEST: 32 * 1024}
    for name, content in files.items():
        require(len(content) <= limits.get(name, 16 * 1024 * 1024), "oversized member " + name)
    required = {exe, "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json", MANIFEST}
    required.update("desktop/" + name for name in FIXED)
    require(exe in ("octact", WINDOWS_CLI) and required <= files.keys() and
            len({name.lower() for name in files}) == len(files) and all(files.values()),
            "missing, empty or aliased file")
    extensions = set()
    for name in files.keys() - required:
        match = ASSET.fullmatch(name.removeprefix("desktop/"))
        require(name.startswith("desktop/") and match and len(name) <= 160
                and not DEVICE.match(name.rsplit("/", 1)[1]), "unexpected payload " + name)
        extensions.add(match[1])
    require(extensions == {"js", "css"}, "missing desktop bundle")
    require(files[MANIFEST] == sums({k: v for k, v in files.items() if k != MANIFEST}),
            "incorrect inner manifest")


def write_tar(raw, files, exe):
    with gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as gz:
        with tarfile.open(mode="w", fileobj=gz, format=tarfile.USTAR_FORMAT) as out:
            for name in sorted(files):
                info = tarfile.TarInfo(name)
                info.mode = 0o755 if name == exe else 0o644
                info.size = len(files[name])
                out.addfile(info, BytesIO(files[name]))


def portable_files(payload):
    files = {**payload, "README.md": Path("README.md").read_bytes()}
    files["SHA256SUMS"] = sums(files)
    return files


def portable_cli(payload):
    raw = BytesIO()
    write_tar(raw, portable_files(payload), "octact")
    return raw.getvalue()


def archive(path, files, exe):
    validate_payload(files, exe)
    # Fixed timestamps, order and permissions, independent of the build host.
    if path.suffix == ".zip":
        with zipfile.ZipFile(path, "x") as out:
            for name in sorted(files):
                info = zipfile.ZipInfo(name)
                info.create_system = 3
                info.external_attr = (stat.S_IFREG | (0o755 if name == exe else 0o644)) << 16
                out.writestr(info, files[name], zipfile.ZIP_DEFLATED)
    else:
        with path.open("xb") as raw:
            write_tar(raw, files, exe)
    require(path.stat().st_size <= 96 * 1024 * 1024, "archive exceeds updater size limit")
    verify(path, files, exe)


def verify(path, expected, exe):
    seen = set()

    def entry(name, mode, data):
        require(name in expected and name not in seen and mode == (0o755 if name == exe else 0o644),
                "extra, duplicate or invalid member " + name)
        require(data == expected[name], "archive data mismatch " + name)
        seen.add(name)

    if path.suffix == ".zip":
        with zipfile.ZipFile(path) as src:
            for item in src.infolist():
                mode = item.external_attr >> 16
                require(item.filename == item.orig_filename and stat.S_ISREG(mode), "invalid zip member")
                entry(item.filename, stat.S_IMODE(mode), src.read(item))
    else:
        with tarfile.open(path, "r:gz") as src:
            for item in src:
                require(item.type == tarfile.REGTYPE and not item.linkname, "invalid tar member")
                entry(item.name, item.mode, src.extractfile(item).read())
    require(seen == expected.keys() and expected[MANIFEST] ==
            sums({k: v for k, v in expected.items() if k != MANIFEST}), "incomplete archive")


def verify_source(data, sha):
    with zipfile.ZipFile(BytesIO(data)) as src:
        require(len(src.infolist()) == 4 and sum(e.file_size for e in src.infolist()) <= 96 << 20,
                "source bundle limits")
        for commit, expected in SOURCES.items():
            require(digest(src.read(f"EasyTier-{commit}.zip")) == expected, "wrong EasyTier source")
        require(src.read("REBUILD.md") == Path("docs/easytier.md").read_bytes(), "rebuild guide")
        with zipfile.ZipFile(BytesIO(src.read(f"Octact-{sha}.zip"))) as code:
            require(code.comment == sha.encode(), "wrong application source")
            expected = subprocess.check_output(["git", "archive", "--format=zip", "--prefix=Octact/", sha])
            with zipfile.ZipFile(BytesIO(expected)) as tree:
                require(code.namelist() == tree.namelist(), "incomplete source")
                for entry in tree.infolist():
                    require(code.getinfo(entry.filename).file_size == entry.file_size and
                            code.read(entry.filename) == tree.read(entry), "source mismatch " + entry.filename)


def unpack(data, system):
    win = system == "windows"
    require(0 < len(data) <= 96 << 20, "archive size")
    files = {}
    with (zipfile.ZipFile(BytesIO(data)) if win else tarfile.open(fileobj=BytesIO(data), mode="r:gz")) as src:
        left = 160 << 20
        for entry in src.infolist() if win else src:
            name = entry.filename if win else entry.name
            size = entry.file_size if win else entry.size
            regular = (entry.filename == entry.orig_filename and
                       stat.S_IFMT(entry.external_attr >> 16) in (0, stat.S_IFREG)
                       if win else entry.type == tarfile.REGTYPE and not entry.linkname and not entry.pax_headers)
            require(regular and name not in files and len(files) < 65 and 0 < size <= left, "invalid member")
            if not win:
                require(not entry.uid and not entry.gid, "invalid file owner")
                require(entry.mode == (0o755 if name in ("octact", "Octact/octact", "Octact/Octact.desktop",
                                                        "Octact/helper/gui-helper", "Octact/ocr/octact-ocr-helper")
                                       else 0o644), "invalid file mode")
            files[name] = src.read(entry) if win else src.extractfile(entry).read()
            left -= size
    return files


def verify_binary(files, root, tag, sha, system, arch):
    binary = root + (WINDOWS_CLI if system == "windows" else "octact")
    bom = json.loads(files[root + "SBOM.json"], object_pairs_hook=unique)
    app = bom["metadata"]["component"]
    props = {p["name"]: p["value"] for p in app["properties"]}
    require(app["version"] == tag and props["commit"] == sha and props["GOOS"] == system
            and props["GOARCH"] == arch
            and app["hashes"] == [{"alg": "SHA-256", "content": digest(files[binary])}], "binary SBOM")
    components = {c["name"]: c for c in bom["components"]}
    wasm = components["easytier_core.wasm"]
    require(wasm["version"] == WASM_COMMIT and wasm["hashes"] == [{"alg": "SHA-256", "content": WASM}]
            and props["go.sum.sha256"] == digest(Path("go.sum").read_bytes())
            and props["pnpm-lock.yaml.sha256"] == digest(Path("desktop/pnpm-lock.yaml").read_bytes()),
            "component or lock mismatch")
    notices = files[root + "THIRD_PARTY_NOTICES.txt"]
    require(files[root + "LICENSE"] == Path("LICENSE").read_bytes() and
            b"GNU LESSER GENERAL PUBLIC LICENSE" in notices and
            Path("packaging/GPL-3.0.txt").read_bytes() in notices, "license")
    require(sha.encode() in files[binary] and tag.encode() in files[binary], "wrong binary version")
    return components


def verify_desktop(data, tag, sha, system, arch):
    verify_desktop_files(unpack(data, system), tag, sha, system, arch)


def verify_x11(data, arch):
    # ELF64 little-endian shared object. Reject a host-target mix-up before
    # pinning the shared library into an otherwise correctly cross-built node.
    machine = {"amd64": 62, "arm64": 183}[arch]
    require(len(data) >= 64 and data[:7] == b"\x7fELF\x02\x01\x01" and
            data[16:20] == b"\x03\0" + machine.to_bytes(2, "little"), "wrong X11 helper architecture")


def verify_linux_helper(files, binary, arch):
    require(files.get(binary), "missing Linux desktop binary")
    for name in installers.GUI_FILES:
        data = files.get("Octact/helper/" + name)
        require(data and digest(data).encode() in files[binary], "Linux helper binding: " + name)
        if name == "x11.so":
            verify_x11(data, arch)
        else:
            require(data == (Path("platform/linux/helper") / name).read_bytes(), "Linux helper source: " + name)


def verify_desktop_files(files, tag, sha, system, arch):
    desktop_name(tag, system, arch)
    win = system == "windows"
    root = "Octact/"
    binary = root + (WINDOWS_CLI if win else "octact")
    native = "WebView2Loader.dll" if win else "workbench.py"
    expected = {binary, root + "SBOM.json"} | {root + n for n in ("LICENSE", "THIRD_PARTY_NOTICES.txt",
                "REVISION", "GPL-3.0.txt", "README.md", "easytier.md", "workbench.html", native)}
    target = (system, arch)
    expected.update(root + "ocr/" + name for name in ocr.names(target))
    documents = {**skills(), "README.md": Path("docs/desktop.md").read_bytes(),
                 "easytier.md": Path("docs/easytier.md").read_bytes(), "REVISION": (sha + "\n").encode()}
    expected.update(root + name for name in documents)
    if win:
        expected.update({root + WINDOWS_GUI, root + "WebView2-LICENSE.txt"})
        paths = {key: root + desktop_member(system, key.removeprefix(root)) for key in expected}
        require(len({path.casefold() for path in paths.values()}) == len(paths)
                and files.keys() == set(paths.values()), "Windows desktop layout")
        files = {key: files[path] for key, path in paths.items()}
        require(digest(files[binary]).encode() in files[root + WINDOWS_GUI], "launcher binding")
        for exe in (() if tag == "dev" else (binary, root + WINDOWS_GUI)):
            require((tag[1:] + "\0").encode("utf-16le") in files[exe], "PE version")
    else:
        expected.add(root + "Octact.desktop")
        expected.update(root + key for key in LINUX_ICONS)
        expected.update(root + "helper/" + name for name in installers.GUI_FILES)
        verify_linux_helper(files, binary, arch)
        if tag != "dev":
            require(f"X-Octact-Version={tag}\n".encode() in files[root + "Octact.desktop"], "Linux version")
    require(files.keys() == expected and all(files.values()), "desktop file set")
    for name, content in documents.items():
        require(files.get(root + name) == content, "wrong desktop member " + name)
    components = verify_binary(files, root, tag, sha, system, arch)
    runtime = {key: files[root + "ocr/" + key] for key in ocr.names(target)}
    ocr.verify(runtime, target)
    require(ocr.binding(runtime).encode() in files[binary], "OCR helper binding")
    for item in ocr.components(runtime, target, sha):
        require(components.get(item["name"]) == item, "OCR SBOM mismatch")
    if win:
        loader = components["Microsoft.Web.WebView2Loader"]
        require(loader["version"] == "1.0.3537.50" and loader["hashes"] ==
                [{"alg": "SHA-256", "content": digest(files[root + native])}], "wrong WebView2 loader")
    html = files[root + "workbench.html"]
    require(b"OCTACT_DOCUMENT_TOKEN" in html and b"DEMO-" not in html and
            all(v.encode() in files[binary] for v in (sha, digest(html), digest(files[root + native]))),
            "desktop resource binding")
    require(files[root + "GPL-3.0.txt"] == Path("packaging/GPL-3.0.txt").read_bytes(), "GPL text")


def verify_installer(data, kind, tag, sha, system, arch):
    payload = installers.read(data, kind, tag, sha, system, arch)
    if kind == "desktop":
        verify_desktop_files({"Octact/" + k: v for k, v in payload.items()}, tag, sha, system, arch)
    else:
        binary = WINDOWS_CLI if system == "windows" else "octact"
        required = {binary, "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json"}
        require(payload.keys() == required, "unexpected CLI payload")
        verify_binary(payload, "", tag, sha, system, arch)
        require(payload["THIRD_PARTY_NOTICES.txt"].endswith(skill_text()), "missing skills")
    return payload


def verify_portable(data, payload):
    require(unpack(data, "linux") == portable_files(payload), "portable CLI differs from verified deb")


def verify_release(files, tag, sha):
    names = asset_names(tag)
    require(files.keys() == names | {"SHA256SUMS"} and all(0 < len(v) <= 96 << 20 for v in files.values())
            and files["SHA256SUMS"] == sums({k: files[k] for k in names}), "release checksum set")
    for system, arch in TARGETS:
        for kind in ("cli", "desktop"):
            data = files[installers.name(kind, tag, system, arch)]
            payload = verify_installer(data, kind, tag, sha, system, arch)
            if (system, kind) == ("linux", "cli"):
                verify_portable(files[tar_name(tag, arch)], payload)
    verify_source(files[f"Octact-source-{tag}.zip"], sha)


def build(folder, tag, sha, system, arch):
    require(re.fullmatch("[0-9a-f]{40}", sha), "expected full SHA")
    if tag != "dev":
        checked_notes(tag, sha)
    verify_easytier()
    output = folder / staging_cli(tag, system, arch)
    require(go("env", "GOVERSION") == "go1.27.5", "wrong Go toolchain")
    go("mod", "verify")
    assets, notices = desktop(Path("desktop/dist"))
    folder.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        inspector = Path(tmp) / ("inspect" + go("env", "GOEXE"))
        go("build", "-mod=readonly", "-o", str(inspector), "packaging/release/inspect.go")
        exe = WINDOWS_CLI if system == "windows" else "octact"
        binary = Path(tmp) / exe
        flags = (f"-X octact/core/app.Version={tag} -X octact/core/app.revision={sha} "
                 "-X octact/core/app.modified=false")
        command = ["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags", flags,
                   "-o", str(binary), "./platform/" + system]
        env = {**os.environ, "GOOS": system, "GOARCH": arch, "CGO_ENABLED": "0"}
        if system == "windows":
            windows_resource(Path(tmp), arch, None if tag == "dev" else tag)
            env["GOWORK"] = "off"
            with windows_source(Path(tmp) / "icon.syso", env, desktop=False) as module:
                subprocess.run(command, cwd=module, env=env, check=True)
        else:
            subprocess.run(command, env=env, check=True)
        subprocess.run([inspector, binary, system, arch, tag, sha], check=True)
        if system == go("env", "GOHOSTOS") and arch == go("env", "GOHOSTARCH"):
            result = subprocess.check_output([binary, "version"]).decode()
            require(result.startswith(f"Octact {tag} {system}/{arch} go1.27.5 revision={sha} modified=false protocol=2.0 ") and
                    result == subprocess.check_output([binary, "--version"]).decode(),
                    "runtime version mismatch")
        files = {exe: binary.read_bytes(), **assets, **inventory(binary, tag, sha, system, arch, notices)}
        files["THIRD_PARTY_NOTICES.txt"] += skill_text()
        files[MANIFEST] = sums(files)
        archive(output, files, exe)
        print(digest(output.read_bytes()), output.name)
    if tag != "dev":
        clean(sha)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("tag")
    parser.add_argument("sha")
    parser.add_argument("system", choices=["windows", "linux"])
    parser.add_argument("arch", choices=["amd64", "arm64"])
    build(**vars(parser.parse_args()))
