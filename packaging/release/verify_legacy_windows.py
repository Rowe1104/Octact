"""Offline check of official flat Windows installers. Never executes a package."""
import argparse
import hashlib
import json
from pathlib import Path
import re

import installers
from version import require


# Full commits resolved from the public release tags, never a local tag alias.
REVISIONS = {
    "v0.3.0": "675ee9f6e0405832e2885260f7fc61411c104199",
    "v0.4.0": "e43a5d7aa5c4fa4739be6a674918ad75bc2dd4ec",
    "v0.5.0": "6d299cba0c9510580dd1296d98796e1cd20c0394",
}
TARGETS = [(kind, tag, arch) for tag in REVISIONS for kind in ("cli", "desktop")
           for arch in ("amd64", "arm64")]


def pins():
    source = Path(__file__).resolve().parents[2] / "platform/windows/bootstrap/legacy_windows.go"
    matches = re.findall(r'"((?:cli|desktop) v[^"]+)":\s*"([0-9a-f]{64})"', source.read_text(encoding="utf-8"))
    require(len(matches) == len(TARGETS) and set(dict(matches)) == {" ".join(t) for t in TARGETS},
            "flat Windows rollback matrix incomplete or unexpected")
    return dict(matches)


def verify_pe(data, arch):
    pe = int.from_bytes(data[60:64], "little")
    cpu = {"amd64": b"\x64\x86", "arm64": b"\x64\xaa"}[arch]
    require(data[:2] == b"MZ" and pe >= 64 and data[pe:pe+6] == b"PE\0\0" + cpu, "wrong PE architecture")


def verify(root):
    expected = pins()
    for kind, tag, arch in TARGETS:
        folder = root / tag
        name = installers.name(kind, tag, "windows", arch)
        sums = (folder / "SHA256SUMS").read_bytes()
        metadata = json.loads((folder / "metadata.json").read_bytes())
        require(metadata["tag_name"] == tag and metadata["immutable"] is True and
                metadata["draft"] is False and metadata["prerelease"] is False, "unexpected release")
        data = (folder / name).read_bytes()
        for key, content in (("SHA256SUMS", sums), (name, data)):
            item, = [a for a in metadata["assets"] if a["name"] == key]
            url = f"https://github.com/Rowe1104/Octact/releases/download/{tag}/{key}"
            require(item["state"] == "uploaded" and item["browser_download_url"] == url
                    and item["size"] == len(content) and item["digest"] == "sha256:" + installers.sha256(content),
                    "asset metadata mismatch: " + key)
        checksum, = [line.split()[0] for line in sums.decode("ascii").splitlines() if line.endswith("  " + name)]
        require(checksum == installers.sha256(data), "checksum mismatch")
        files = installers.read(data, kind, tag, REVISIONS[tag], "windows", arch)
        verify_pe(files["octact-cli.exe"], arch)
        if kind == "desktop":
            verify_pe(files["Octact.exe"], arch)
            require(installers.sha256(files["octact-cli.exe"]).encode("ascii") in files["Octact.exe"],
                    "desktop and CLI are not bound")
        start = data.index(b'{"OctactInstaller":')
        end = data.index(b"\n", start) + 1
        stream = hashlib.sha256(data[start:end])
        for member in files.values():
            stream.update(member)
        key = f"{kind} {tag} {arch}"
        require(stream.hexdigest() == expected[key], "rollback pin mismatch: " + key)
        print(key, len(files), checksum, stream.hexdigest())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    verify(parser.parse_args().root)
