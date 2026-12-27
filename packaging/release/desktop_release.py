"""Desktop-only release contract. Nothing here belongs in a portable installation."""
import argparse
from io import BytesIO
import json
from pathlib import Path
import plistlib
import subprocess
import tarfile
import zipfile

from bundle import digest, sums, unique
from version import checked_notes, require

TARGETS = (("windows", "amd64"), ("linux", "amd64"), ("linux", "arm64"),
           ("darwin", "amd64"), ("darwin", "arm64"))
WASM = "23184c6e2619e1848e5d682d055911f4625eae77cc35020fcc83df1a4dd792ba"
# GitHub zipball commits for the Go module and the embedded Rust/WASM source.
WASM_COMMIT = "469614084533781d4352668042a31594718f604a"
SOURCES = {
    "2d5d1c9ee8538dbed4e3111f4f19e73a279a7d3c": "966475bc5dbd787b3cded45a159089e0ce63833651705cc1bf1e6d7b9c5a5b66",
    WASM_COMMIT: "2f96088b9879e5b7f5063bc9e6de58eb1a208376e696b70b7f4492a922420c22",
}


def filename(tag, system, arch):
    require((system, arch) in TARGETS, "unsupported release desktop")
    return f"Octact-desktop-{tag}-{system}-{arch}" + (".zip" if system == "windows" else ".tar.gz")


def names(tag):
    return {filename(tag, *target) for target in TARGETS} | {f"Octact-source-{tag}.zip"}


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


def verify_package(data, tag, sha, system, arch):
    # Inspect the signed bytes, never extract a downloaded archive into a working tree.
    filename(tag, system, arch)
    win, mac = system == "windows", system == "darwin"
    with (zipfile.ZipFile(BytesIO(data)) if win else tarfile.open(fileobj=BytesIO(data))) as z:
        entries = z.infolist() if win else z.getmembers()
        require(len(entries) < 32 and sum(e.file_size if win else e.size for e in entries) <= 160 << 20,
                "desktop archive limits")
        files = {}
        for entry in entries:
            path = entry.filename if win else entry.name
            require(path not in files and (entry.filename == entry.orig_filename and
                    (entry.external_attr >> 16) & 0o170000 in (0, 0o100000) if win else entry.isfile()),
                    "bad archive member")
            files[path] = z.read(entry) if win else z.extractfile(entry).read()
    root = "Octact.app/Contents/Resources/" if mac else "Octact/"
    binary = "Octact.app/Contents/MacOS/octact" if mac else root + ("octact.exe" if win else "octact")
    native = "WebView2Loader.dll" if win else "OctactView" if mac else "workbench.py"
    sbom = "SBOM.json" if mac else root + "SBOM.json"
    expected = {binary, sbom} | {root + n for n in ("LICENSE", "THIRD_PARTY_NOTICES.txt", "REVISION",
                "GPL-3.0.txt", "README.md", "easytier.md", "workbench.html", native)}
    if mac:
        expected.update({"Octact.app/Contents/Info.plist", "Octact.app/Contents/_CodeSignature/CodeResources",
                         root + "Octact.icns"})
        info = plistlib.loads(files["Octact.app/Contents/Info.plist"])
        require(info["CFBundleShortVersionString"] == tag[1:], "wrong macOS version")
    elif win:
        expected.update({root + "OctactDesktop.exe", root + "WebView2-LICENSE.txt"})
        require(digest(files[binary]).encode() in files[root + "OctactDesktop.exe"], "launcher binding")
        for exe in (binary, root + "OctactDesktop.exe"):
            require((tag[1:] + "\0").encode("utf-16le") in files[exe], "PE version")
    else:
        expected.update({root + "Octact.desktop", root + "octact.png"})
        require(f"X-Octact-Version={tag}\n".encode() in files[root + "Octact.desktop"], "Linux version")
    require(files.keys() == expected and all(files.values()), "desktop file set")
    bom = json.loads(files[sbom], object_pairs_hook=unique)
    app = bom["metadata"]["component"]
    props = {p["name"]: p["value"] for p in app["properties"]}
    require(app["version"] == tag and props["commit"] == sha and props["GOOS"] == system
            and props["GOARCH"] == arch and files[root + "REVISION"] == (sha + "\n").encode()
            and app["hashes"] == [{"alg": "SHA-256", "content": digest(files[binary])}], "desktop SBOM")
    components = {c["name"]: c for c in bom["components"]}
    wasm = components["easytier_core.wasm"]
    require(wasm["version"] == WASM_COMMIT and wasm["hashes"] == [{"alg": "SHA-256", "content": WASM}]
            and props["go.sum.sha256"] == digest(Path("go.sum").read_bytes())
            and props["pnpm-lock.yaml.sha256"] == digest(Path("desktop/pnpm-lock.yaml").read_bytes()),
            "component or lock mismatch")
    if win:
        loader = components["Microsoft.Web.WebView2Loader"]
        require(loader["version"] == "1.0.3537.50" and loader["hashes"] ==
                [{"alg": "SHA-256", "content": digest(files[root + native])}], "wrong WebView2 loader")
    html = files[root + "workbench.html"]
    require(b"OCTACT_DOCUMENT_TOKEN" in html and b"DEMO-" not in html and
            all(v.encode() in files[binary] for v in (sha, digest(html), digest(files[root + native]))),
            "desktop resource binding")
    require(files[root + "LICENSE"] == Path("LICENSE").read_bytes() and
            files[root + "GPL-3.0.txt"] == Path("packaging/GPL-3.0.txt").read_bytes() and
            b"GNU LESSER GENERAL PUBLIC LICENSE" in files[root + "THIRD_PARTY_NOTICES.txt"], "license")


def verify(files, tag, sha):
    require(files.keys() == names(tag) | {"SHA256SUMS"} and
            all(0 < len(v) <= 96 << 20 for v in files.values()) and
            files["SHA256SUMS"] == sums({k: files[k] for k in names(tag)}), "desktop checksum set")
    for target in TARGETS:
        verify_package(files[filename(tag, *target)], tag, sha, *target)
    verify_source(files[f"Octact-source-{tag}.zip"], sha)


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


def aggregate(folder, tag, sha, run, attempt):
    from publish import api, REPO_ID
    checked_notes(tag, sha)
    listing = api(f"/actions/runs/{run}/artifacts?per_page=100")
    require(len(listing["artifacts"]) == listing["total_count"], "truncated artifact list")
    files = {}
    for target in TARGETS:
        name = filename(tag, *target)
        item, = [a for a in listing["artifacts"] if a["name"] == f"native-{run}-{attempt}-{sha}-{name}"]
        origin = item["workflow_run"]
        require(not item["expired"] and origin["id"] == run and origin["head_sha"] == sha
                and origin["head_branch"] == "main" and origin["repository_id"] == origin["head_repository_id"] == REPO_ID
                and 0 < item["size_in_bytes"] <= 128 << 20, "native origin")
        data = api(f"/actions/artifacts/{item['id']}/zip", binary=True)
        require(len(data) == item["size_in_bytes"] and "sha256:" + digest(data) == item["digest"], "native digest")
        with zipfile.ZipFile(BytesIO(data)) as z:
            require(len(z.namelist()) == len(set(z.namelist())) and
                    sum(e.file_size for e in z.infolist()) <= 128 << 20, "native evidence limits")
            files[name] = z.read(name)
            log = z.read("smoke.log")
            require((sha + " " + digest(files[name])).encode() in log and b"desktop launch and service smoke PASS" in log
                    and b"window evidence PASS" in log and all(digest(z.read("window-" + phase + ".png")).encode() in log
                    for phase in ("ready", "paused")), "missing native evidence")

    def fetch(commit):
        return subprocess.check_output(["gh", "api", "--hostname", "github.com",
                                        "repos/EasyTier/EasyTier/zipball/" + commit], timeout=180)

    files[f"Octact-source-{tag}.zip"] = source_bundle(sha, fetch)
    files["SHA256SUMS"] = sums(files)
    verify(files, tag, sha)
    folder.mkdir()
    for name, content in files.items():
        (folder / name).write_bytes(content)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("folder", type=Path)
    parser.add_argument("tag")
    parser.add_argument("sha")
    parser.add_argument("run", type=int)
    parser.add_argument("attempt", type=int)
    aggregate(**vars(parser.parse_args()))
