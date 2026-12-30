"""Read-only postflight. Treat the tagged tree as data, never as a program."""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from actions_publish import anonymous, bot
import bundle
import publish
import sync_docs
from version import REPO, STABLE, git, require

# This exact immutable snapshot predates the managed sections.
LEGACY = ("v0.4.0", "e43a5d7aa5c4fa4739be6a674918ad75bc2dd4ec")


def assets(release):
    tag = release["tag_name"]
    rows = release["assets"]
    by_name = {item["name"]: item for item in rows}
    require(len(rows) == len(by_name) and set(by_name) == bundle.asset_names(tag) | {"SHA256SUMS"},
            "unexpected, duplicate or missing release assets")
    for name, item in by_name.items():
        require(item["state"] == "uploaded" and 0 < item["size"] <= 96 << 20
                and re.fullmatch("sha256:[0-9a-f]{64}", item["digest"])
                and item["browser_download_url"] == f"{sync_docs.URL}/releases/download/{tag}/{name}",
                f"invalid metadata for {name}")
    sums = by_name.pop("SHA256SUMS")
    data = anonymous(sums["browser_download_url"], 4096)
    require(len(data) == sums["size"] and "sha256:" + bundle.digest(data) == sums["digest"],
            "SHA256SUMS download mismatch")
    manifest = "".join(f"{item['digest'][7:]}  {name}\n" for name, item in sorted(by_name.items()))
    require(data == manifest.encode(), "asset digests differ from SHA256SUMS")
    return bundle.digest(data)


def documents(root, tag, sha, body, checksum):
    for name in (*sync_docs.INPUTS, "scripts/install.sh", "docs/cli/SKILL.md"):
        entry = publish.api(f"/contents/{name}?ref={sha}")
        data = subprocess.check_output(["git", "cat-file", "blob", f"{sha}:{name}"])
        require(entry["type"] == "file" and entry["encoding"] == "base64"
                and base64.b64decode(entry["content"]) == data, f"online file mismatch: {name}")
        dest = root / name
        dest.parent.mkdir(exist_ok=True, parents=True)
        dest.write_bytes(data)

    log = sync_docs.read(root / "CHANGELOG.md")
    sync_docs.reviewed(log, tag)
    notes = log.partition(f"## {tag}\n")[2].partition("\n## ")[0].strip()
    notes += f"\n\n[源码 {sha}](https://github.com/{REPO}/tree/{sha})"
    prefix = publish.release_body(tag, sha, notes) + "\n\n"
    require(body.startswith(prefix) and re.fullmatch(
        rf"<!-- release-\d+-\d+-{re.escape(tag)}-{sha}-{checksum} artifact=\d+ sha256:[a-f0-9]{{64}} -->",
        body[len(prefix):]), "release body or candidate binding mismatch")
    if (tag, sha) == LEGACY:
        require(json.loads(sync_docs.read(root / "server.json"))["version"] == tag[1:], "legacy version")
        return "legacy snapshot, managed sections unavailable"
    sync_docs.sync(root, expected=tag)
    return "managed sections verified"


def audit(tag, sha):
    require(STABLE.fullmatch(tag) and re.fullmatch("[0-9a-f]{40}", sha), "invalid stable tag or SHA")
    require(git("rev-parse", "refs/tags/" + tag) == sha, "unexpected local tag")
    subprocess.run(["git", "merge-base", "--is-ancestor", sha, "HEAD"], check=True)
    publish.check_ref(tag, sha)
    release = publish.api("/releases/tags/" + tag)
    require(release["tag_name"] == tag and release["target_commitish"] == sha
            and release["draft"] is False and release["prerelease"] is False
            and release["immutable"] is True and bot(release["author"]), "untrusted release")
    checksum = assets(release)
    with tempfile.TemporaryDirectory() as folder:
        result = documents(Path(folder), tag, sha, release["body"], checksum)
    latest = publish.api("/releases/latest")
    if latest["id"] == release["id"]:
        fields = ("tag_name", "target_commitish", "immutable", "draft", "prerelease", "body")
        require(all(latest[key] == release[key] for key in fields), "Latest mismatch")
        state = "Latest"
    else:
        current = STABLE.fullmatch(latest["tag_name"])
        require(current and tuple(map(int, current.groups())) > tuple(map(int, STABLE.fullmatch(tag).groups()))
                and latest["immutable"] is True and latest["draft"] is False and latest["prerelease"] is False,
                "unexpected Latest")
        state = "historical snapshot only, superseded by " + latest["tag_name"]
    return f"{tag} {sha} · {state} · {result} · {len(release['assets'])} assets · SHA256SUMS {checksum}"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--sha", required=True)
    args = parser.parse_args()
    publish.actions_token = os.environ.pop("GH_TOKEN", None)
    print(audit(args.tag, args.sha))
