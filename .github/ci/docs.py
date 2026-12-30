"""Classify a complete PR merge checkout. Only ordinary edits can be exempt."""
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.parse import unquote, urlsplit

# Only ordinary docs edits qualify. The two packaged guides are checked here too.
ALLOWED = {
    "AGENTS.md", "docs/desktop.md", "docs/easytier.md", "docs/architecture/overview.md",
    "docs/architecture/adr-001.md", "docs/architecture/interfaces.md", "docs/bot/SOUL.md", "docs/cli/SKILL.md",
    "docs/architecture/protocol-and-mcp.md", "docs/architecture/gui-helper.md",
    "README.md", "README.zh-CN.md", "CONTRIBUTING.md", "CODE_OF_CONDUCT.md", "SECURITY.md",
    "docs/README.md", "docs/install.md", "docs/product/roadmap.md",
    "docs/development/build.md", "docs/development/guidelines.md",
    "docs/development/releasing.md", "docs/development/runtime.md", "docs/development/updates.md",
    "docs/design/brand-and-ui.md", "docs/design/ui-style.md",
}


def git(*args):
    return subprocess.check_output(["git", *args])


def edits(base, tip):
    raw = git("diff", "--raw", "-z", "--no-renames", "--no-ext-diff", base, tip, "--")
    parts = raw.split(b"\0")
    if parts.pop() or not parts or len(parts) % 2:
        return set()
    paths = set()
    for meta, name in zip(parts[::2], parts[1::2]):
        if not re.fullmatch(rb":100644 100644 [0-9a-f]+ [0-9a-f]+ M", meta):
            return set()
        path = name.decode("utf-8")
        if path not in ALLOWED:
            return set()
        paths.add(path)
    return paths


def classify(pr, merge):
    base, head = pr["base"]["sha"], pr["head"]["sha"]
    if not all(re.fullmatch("[0-9a-f]{40}", sha) for sha in (base, head, merge)):
        raise ValueError("invalid commit")
    if git("rev-parse", "--is-shallow-repository").strip() != b"false":
        return set()
    if git("rev-list", "-1", "--parents", "HEAD").decode().split() != [merge, base, head]:
        return set()
    bases = git("merge-base", "--all", base, head).decode().split()
    if len(bases) != 1:
        return set()
    paths = edits(bases[0], head)
    if len(paths) != pr["changed_files"] or paths != edits(base, merge):
        return set()
    return paths


def verify(path):
    text = path.read_bytes().decode("utf-8")
    if not text.strip() or any(c in text for c in ("\0", "\r", "\ufffd", "\ufeff")):
        raise ValueError(f"invalid UTF-8/LF document: {path}")
    if re.search(r"^(<<<<<<< |=======\s*$|>>>>>>> )", text, re.M):
        raise ValueError(f"unresolved conflict: {path}")
    for link in re.findall(r"\]\(([^)\s]+)\)", text):
        url = urlsplit(link)
        if url.scheme or url.netloc:
            continue
        target = (path.parent / unquote(url.path) if url.path else path).resolve(strict=True)
        target.relative_to(Path.cwd())
        if url.fragment and target.suffix == ".md":
            doc = target.read_text(encoding="utf-8")
            anchors = set(re.findall(r'<a\s+(?:id|name)="([^"]+)"', doc))
            for title in re.findall(r"^#{1,6}\s+(.+)$", doc, re.M):
                anchors.add(re.sub(r"[^\w -]", "", title.lower()).replace(" ", "-"))
            if unquote(url.fragment) not in anchors:
                raise ValueError(f"missing anchor in {path}: {link}")


def check_snapshot(base):
    # Only trusted base files are imported, even for a synthetic merge checkout.
    with tempfile.TemporaryDirectory() as folder:
        for name in ("version", "bundle", "installers", "icons", "sync_docs"):
            data = git("cat-file", "blob", f"{base}:packaging/release/{name}.py")
            Path(folder, name + ".py").write_bytes(data)
        subprocess.run([sys.executable, "-I", "-B", "-c",
                        "import sys; sys.path.insert(0, sys.argv[1]); import sync_docs; sync_docs.sync()",
                        folder], check=True)


if __name__ == "__main__":
    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_bytes())
    changed = classify(event["pull_request"], os.environ["GITHUB_SHA"])
    if changed:
        check_snapshot(event["pull_request"]["base"]["sha"])
    for name in sorted(changed):
        verify(Path(name))
        print("Checked", name)
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        print("mode=" + ("docs" if changed else "full"), file=output)
