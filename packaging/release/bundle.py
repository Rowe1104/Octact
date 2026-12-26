"""Build reproducible portable archives from a clean checkout, then read them back."""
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

from version import REPO, checked_notes, clean, require

TARGETS = [(system, arch) for system in ("windows", "linux", "darwin") for arch in ("amd64", "arm64")]
MANIFEST = "OCTACT-MANIFEST.sha256"
METADATA = {"LICENSE.txt", "THIRD-PARTY.txt", "dist-manifest.json", "SHA256SUMS.txt"}
FIXED = {"index.html", "octact-mark.svg"}
ASSET = re.compile(r"assets/[a-zA-Z0-9_.-]+\.(js|css)")
DEVICE = re.compile(r"(con|prn|aux|nul|com[1-9]|lpt[1-9])\.", re.I)


def filename(tag, system, arch):
    ext = "zip" if system == "windows" else "tar.gz"
    return f"octact_{tag}_{system}_{arch}.{ext}"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def sums(files):
    return "".join(f"{digest(files[name])}  {name}\n" for name in sorted(files)).encode("ascii")


def check_assets(folder, tag):
    names = {filename(tag, *target) for target in TARGETS}
    require({p.name for p in folder.iterdir()} == names | {"SHA256SUMS"}, "wrong asset set")
    for p in folder.iterdir():
        require(p.is_file() and not p.is_symlink() and p.stat().st_nlink == 1 and p.stat().st_size,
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
    modules = dict(line.split("\t", 1) for line in go("list", "-mod=readonly", "-m", "-f",
                   "{{if .Dir}}{{.Path}}\t{{.Dir}}{{end}}", "all").splitlines() if line)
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
    for line in go("version", "-m", str(binary)).splitlines():
        if not line.startswith("\tdep\t"):
            continue
        _, name, version, checksum = line.strip().split("\t")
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
    require(any(c["name"] == "github.com/hashicorp/yamux" for c in components), "missing Go modules")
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
    require(exe in ("octact", "octact.exe") and required <= files.keys() and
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
        with path.open("xb") as raw, gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as gz:
            with tarfile.open(mode="w", fileobj=gz, format=tarfile.USTAR_FORMAT) as out:
                for name in sorted(files):
                    info = tarfile.TarInfo(name)
                    info.mode = 0o755 if name == exe else 0o644
                    info.size = len(files[name])
                    out.addfile(info, BytesIO(files[name]))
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


def build(folder, tag, sha):
    checked_notes(tag, sha)
    require(not folder.exists(), "use a new output directory")
    require(go("env", "GOVERSION") == "go1.27.5", "wrong Go toolchain")
    go("mod", "verify")
    assets, notices = desktop(Path("desktop/dist"))
    folder.mkdir(parents=True)
    with tempfile.TemporaryDirectory() as tmp:
        inspector = Path(tmp) / ("inspect" + go("env", "GOEXE"))
        go("build", "-mod=readonly", "-o", str(inspector), "packaging/release/inspect.go")
        for system, arch in TARGETS:
            exe = "octact.exe" if system == "windows" else "octact"
            binary = Path(tmp) / exe
            flags = (f"-X octact/core/app.Version={tag} -X octact/core/app.revision={sha} "
                     "-X octact/core/app.modified=false")
            go("build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags", flags,
               "-o", str(binary), "./platform/" + system, GOOS=system, GOARCH=arch, CGO_ENABLED="0")
            subprocess.run([inspector, binary, system, arch, tag, sha], check=True)
            if system == go("env", "GOHOSTOS") and arch == go("env", "GOHOSTARCH"):
                result = subprocess.check_output([binary, "version"]).decode()
                require(result.startswith(f"Octact {tag} {system}/{arch} go1.27.5 revision={sha} modified=false "),
                        "runtime version mismatch")
            files = {exe: binary.read_bytes(), **assets, **inventory(binary, tag, sha, system, arch, notices)}
            files[MANIFEST] = sums(files)
            archive(folder / filename(tag, system, arch), files, exe)
    clean(sha)
    (folder / "SHA256SUMS").write_bytes(sums({p.name: p.read_bytes() for p in folder.iterdir()}))
    print(check_assets(folder, tag)["SHA256SUMS"].decode(), end="")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    parser.add_argument("tag")
    parser.add_argument("sha")
    args = parser.parse_args()
    build(args.output, args.tag, args.sha)
