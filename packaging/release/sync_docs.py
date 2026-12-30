"""Render the reviewed source snapshot. No network or Git state is needed."""
import argparse
from difflib import unified_diff
import json
from pathlib import Path
import re
import sys

import bundle
from version import GENERATED, HEADER, REPO, STABLE, require

URL = f"https://github.com/{REPO}"
FILES = {
    "README.md": ("download", "highlights"),
    "README.zh-CN.md": ("download", "highlights"),
    "docs/install.md": ("install",),
    "docs/development/updates.md": ("upgrade",),
    "docs/desktop.md": ("upgrade",),
    "docs/README.md": ("snapshot",),
}
INPUTS = (*FILES, "CHANGELOG.md", "server.json")


def reviewed(text, expected=None):
    require(text.startswith(HEADER), "invalid CHANGELOG header")
    sections = re.split(r"(?m)^## ", text[len(HEADER):])
    tags = [s.partition("\n")[0] for s in sections[1:]]
    require(not sections[0] and tags and len(set(tags)) == len(tags)
            and all(STABLE.fullmatch(t) for t in tags), "invalid or duplicate CHANGELOG version")
    tag = tags[0]
    require(all(1 <= len(value) <= 5 and int(value) <= 65535 for value in STABLE.fullmatch(tag).groups()),
            "release version exceeds platform limit")
    require(expected is None or expected == tag, f"expected {expected}, found {tag} in CHANGELOG.md")
    prose = sections[1].partition("\n")[2].split(GENERATED)[0].strip()
    require("<!-- octact:" not in prose.lower(), "unexpected managed marker in CHANGELOG.md")
    require(len(prose.encode()) <= 2048, "reviewed CHANGELOG text exceeds 2048-byte preview")
    match = re.fullmatch(r"### Upgrade from (v[\d.]+) / 从 \1 升级\n\n([^\n]+)\n\n([^\n]+)"
                         r"\n\n### Highlights / 主要变化\n\n(.+)", prose, re.S)
    require(match and len(tags) > 1 and match[1] == tags[1],
            "expected bilingual Upgrade from previous tag and Highlights in CHANGELOG.md")
    rows = match[4].splitlines()
    require(len(rows) % 2 == 0 and all(row.startswith("- ") for row in rows),
            "expected paired English and Chinese highlight bullets")
    for en, zh in [(match[2], match[3]), *zip(rows[::2], rows[1::2])]:
        require(re.search("[A-Za-z]", en) and not re.search("[一-鿿]", en) and re.search("[一-鿿]", zh),
                "missing or reversed English / Chinese translation in CHANGELOG.md")
    return tag, match[1], (match[2], match[3]), (rows[::2], rows[1::2])


def matrix(tag):
    rows = [
        ("Windows", bundle.desktop_name, bundle.filename, "windows"),
        ("Debian / Ubuntu", bundle.desktop_name, bundle.filename, "linux"),
        ("Linux (static / 静态)", None, lambda t, s, a: bundle.tar_name(t, a), "linux"),
    ]
    seen = set()
    table = ["| Platform / 平台 | Desktop / 桌面版 | CLI / 命令行 |", "| --- | --- | --- |"]
    for label, desktop, cli, system in rows:
        cells = [label]
        for name in (desktop, cli):
            if name is None:
                cells.append("—")
                continue
            pattern = name(tag, system, "amd64").replace("-amd64", "-<arch>")
            for arch in ("amd64", "arm64"):
                item = pattern.replace("<arch>", arch)
                require(item == name(tag, system, arch), "architecture naming mismatch")
                seen.add(item)
            cells.append(f"`{pattern}`")
        table.append("| " + " | ".join(cells) + " |")
    require(seen | {f"Octact-source-{tag}.zip"} == bundle.asset_names(tag), "download matrix mismatch")
    return "\n".join(table)


def commands(tag):
    return f"```sh\nsh install.sh --version {tag} --dry-run &&\n  sh install.sh --version {tag}\n```"


def render(text, expected=None):
    tag, previous, advice, highlights = reviewed(text, expected)
    release = f"{URL}/releases/tag/{tag}"
    latest = f"{URL}/releases/latest"
    script = f"{URL}/blob/{tag}/scripts/install.sh"
    blocks = {}
    table = matrix(tag)
    for lang, path in enumerate(("README.md", "README.zh-CN.md")):
        snapshot = (f"Source snapshot **{tag}** · [Latest stable]({latest}) · [Matching release when available]({release})",
                    f"源码快照 **{tag}** · [最新正式版]({latest}) · [同版发布页（发布后可用）]({release})")[lang]
        warning = (f"Upgrading from {previous}", f"从 {previous} 升级")[lang]
        upgrade = f"> [!IMPORTANT]\n> **{warning}** · {advice[lang]}"
        intro = ("Choose one package. Desktop includes the CLI. Replace `<arch>` with `amd64` (x64) or "
                 "`arm64` (AArch64). Check the matching `SHA256SUMS`.",
                 "每台机器选一个包，桌面版已含 CLI。`<arch>` 选 `amd64`（x64）或 `arm64`（AArch64）。请核对同版 `SHA256SUMS`。")[lang]
        setup = (f"Linux CLI · Review and save [this tag’s script]({script}) as `install.sh`. "
                 "Debian systems with dpkg default to deb. Elsewhere the script installs the static archive.",
                 f"Linux CLI · 审阅[同版脚本]({script})并保存为 `install.sh`。有 dpkg 的 Debian 系默认选 deb，其他环境选静态归档。")[lang]
        blocks[path] = dict(download="\n\n".join((snapshot, upgrade, intro, table, setup, commands(tag))),
                            highlights=f"### {tag}\n\n" + "\n".join(highlights[lang]))
    # Installation, desktop and update guides are in Chinese.
    blocks["docs/README.md"] = dict(snapshot=snapshot)
    blocks["docs/install.md"] = dict(install="\n\n".join((
        snapshot, upgrade, f"Debian / Ubuntu 示例（按架构和版型替换文件名） "
        f"`sudo apt install ./{bundle.desktop_name(tag, 'linux', 'amd64')}` 或 "
        f"`sudo apt install ./{bundle.filename(tag, 'linux', 'amd64')}`。", setup, commands(tag))))
    for path in ("docs/development/updates.md", "docs/desktop.md"):
        blocks[path] = dict(upgrade=upgrade)
    return tag, blocks


def replace_blocks(path, text, blocks):
    tokens = [f"<!-- octact:{key}:{edge} -->" for key in FILES[path] for edge in ("start", "end")]
    found = [line for line in text.splitlines(keepends=True) if "octact:" in line.lower()
             and ("<!--" in line or ":start" in line or ":end" in line)]
    require(found == [token + "\n" for token in tokens],
            f"{path}: missing, duplicate, damaged or misplaced markers, expected {tokens}")
    for key in FILES[path]:
        start, end = (f"<!-- octact:{key}:{edge} -->\n" for edge in ("start", "end"))
        before, rest = text.split(start)
        text = before + start + blocks[key] + "\n" + end + rest.split(end)[1]
    return text


def read(path):
    require(not path.is_symlink(), f"expected regular file: {path}")
    data = path.read_bytes().decode()
    require(not any(c in data for c in "\r\ufeff\ufffd\0"), f"{path}: expected UTF-8 without BOM and LF")
    return data


def sync(root=Path("."), *, write=False, expected=None):
    original = {path: read(root / path) for path in INPUTS}
    tag, blocks = render(original["CHANGELOG.md"], expected)
    outputs = {path: replace_blocks(path, original[path], blocks[path]) for path in FILES}
    raw = original["server.json"]
    server = json.loads(raw, object_pairs_hook=bundle.unique)
    require(isinstance(server, dict) and isinstance(server.get("version"), str), "missing server.json version")
    updated, count = re.subn(r'(?m)^([ \t]*"version"\s*:\s*)"[^"]+"', rf'\g<1>"{tag[1:]}"', raw)
    require(count == 1 and json.loads(updated) == {**server, "version": tag[1:]}, "ambiguous server.json version")
    outputs["server.json"] = updated
    changed = [p for p in outputs if outputs[p] != original[p]]
    for path in changed:
        if write:
            (root / path).write_bytes(outputs[path].encode())
            print(f"updated {path}")
        else:
            sys.stderr.writelines(unified_diff(original[path].splitlines(True), outputs[path].splitlines(True),
                                               path, f"{path} (expected {tag})"))
    require(write or not changed, "stale release docs, run python -B packaging/release/sync_docs.py --write")
    return tag


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true")
    mode.add_argument("--write", action="store_true")
    parser.add_argument("--tag")
    args = parser.parse_args()
    try:
        print("release docs", sync(write=args.write, expected=args.tag))
    except (OSError, ValueError) as exc:
        parser.error(str(exc))
