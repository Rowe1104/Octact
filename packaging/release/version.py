"""Plan one stable release from the complete Git history. Never create refs."""
import argparse
import json
from pathlib import Path
import re
import subprocess

REPO = "Rowe1104/Octact"
NUMBER = r"(0|[1-9][0-9]*)"
STABLE = re.compile("v" + r"\.".join([NUMBER] * 3))
HEADER = "# Octact 变更记录\n\n"
LOG = Path("CHANGELOG.md")
GENERATED = "### 提交记录\n\n"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def git(*args):
    return subprocess.check_output(["git", *args]).decode("utf-8").rstrip("\n")


def clean(sha):
    require(re.fullmatch("[0-9a-f]{40}", sha) and git("rev-parse", "HEAD") == sha,
            "expected full HEAD SHA")
    require(not git("status", "--porcelain", "--untracked-files=all"), "dirty worktree")


def bump(message):
    subject, _, body = message.partition("\n")
    match = re.fullmatch(r"([a-z]+)(?:\([^)]+\))?(!)?: .+", subject)
    if not match:
        return 0
    if match[2] or re.search(r"^BREAKING[ -]CHANGE: \S", body, re.M):
        return 3
    return {"feat": 2, "fix": 1, "perf": 1, "revert": 1}.get(match[1], 0)


def plan(published=None):
    require(git("rev-parse", "--is-shallow-repository") == "false", "fetch full history and tags")
    tags = {}
    for name in git("tag", "--merged", "HEAD").splitlines():
        match = STABLE.fullmatch(name)
        if match:
            tags[tuple(map(int, match.groups()))] = name
    if published is not None:
        # A tag push is visible before publication. Unreleased tags must never
        # become the baseline, even when they point at an older merged commit.
        require(set(published) <= set(tags.values()), "published tags missing from HEAD history")
        tags = {key: name for key, name in tags.items() if name in published}
    if not tags:
        return None, "v0.1.0", []
    current = max(tags)
    base = tags[current]
    commits = git("log", "--no-merges", "--format=%H%x00%B%x00", "refs/tags/" + base + "..HEAD")
    changes = []
    fields = commits.split("\0")
    for sha, message in zip(fields[::2], fields[1::2]):
        level = bump(message)
        if level:
            changes.append((level, sha.strip(), message.splitlines()[0]))
    if not changes:
        return base, None, []
    index = 3 - max(change[0] for change in changes)
    numbers = list(current)
    numbers[index] += 1
    numbers[index+1:] = [0] * (2 - index)
    return base, "v" + ".".join(map(str, numbers)), changes


def changelog(base, tag, changes, write=False):
    require(tag, "no releasable changes")
    text = LOG.read_bytes().decode() if LOG.exists() else HEADER
    require(text.startswith(HEADER) and "\r" not in text and "\ufffd" not in text,
            "invalid CHANGELOG.md header or encoding")
    parts = re.split(r"(?m)(?=^## )", text[len(HEADER):])
    sections = [s for s in parts if s]
    names = [s.partition("\n")[0][3:] for s in sections]
    require(all(STABLE.fullmatch(name) for name in names) and len(names) == len(set(names)),
            "invalid or duplicate changelog headings")
    historical = "".join(sections)
    notes = ""
    if names and names[0] == tag:
        notes = sections.pop(0).partition("\n")[2].split(GENERATED)[0].strip()
        historical = "".join(sections)
    if base:
        previous = git("show", "refs/tags/" + base + ":CHANGELOG.md")
        require(previous.startswith(HEADER + "## " + base + "\n") and
                HEADER + historical.rstrip() == previous, "published history changed or stale draft")
    else:
        require(not historical, "unexpected first release history")
    if changes:
        rows = []
        for level, sha, title in changes:
            label = ["", "修复与维护", "功能", "破坏性变更"][level]
            safe = re.sub(r"([\\'\x60*_[\]<>@])", r"\\\1", title)
            rows.append(f"- {label} · {safe} ([{sha[:8]}](https://github.com/{REPO}/commit/{sha}))")
        notes = (notes + "\n\n" if notes else "") + GENERATED + "\n".join(rows)
    require(notes, "write the reviewed first-release notes under ## " + tag)
    expected = HEADER + f"## {tag}\n\n{notes}\n" + ("\n" + historical if historical else "")
    if write and expected != text:
        LOG.write_bytes(expected.encode())
    else:
        require(text == expected, "run version.py --write and review CHANGELOG.md")
    return notes


def planned_notes(tag, sha, published):
    notes = checked_notes(tag, sha)
    previous, expected, entries = plan(published)
    require(tag == expected, "tag differs from published history and Conventional Commits")
    changelog(previous, tag, entries)
    return notes


def checked_notes(tag, sha):
    # Platform builders only need the reviewed tag and notes. The planner
    # and publisher additionally compare against the public release history.
    clean(sha)
    match = STABLE.fullmatch(tag)
    require(match and all(len(part) <= 18 and int(part) <= 65535 for part in match.groups()),
            "invalid stable tag or PE version")
    require(git("tag", "--points-at", sha, "--list", tag) == tag, "wrong tag target")
    text = LOG.read_bytes().decode()
    prefix = HEADER + f"## {tag}\n\n"
    require(text.startswith(prefix) and "\r" not in text and "\ufffd" not in text and
            text.count(f"\n## {tag}\n") == 1, "review CHANGELOG.md for this tag")
    notes = text[len(prefix):].partition("\n## ")[0].strip()
    require(notes, "empty release notes")
    return notes + f"\n\n[源码 {sha}](https://github.com/{REPO}/tree/{sha})"


if __name__ == "__main__":
    import sync_docs

    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_mutually_exclusive_group()
    actions.add_argument("--write", action="store_true")
    actions.add_argument("--check", metavar="TAG")
    parser.add_argument("--published", nargs="*", metavar="TAG", help="use only these public stable releases")
    args = parser.parse_args()
    if args.check:
        sync_docs.sync(expected=args.check)
        sha = git("rev-parse", "HEAD")
        if args.published is None:
            plan()  # require complete history even for the offline tag check
            print(checked_notes(args.check, sha))
        else:
            print(planned_notes(args.check, sha, args.published))
    else:
        previous, version, entries = plan(args.published)
        if args.write:
            if version:
                sync_docs.reviewed(sync_docs.read(LOG), version)
                changelog(previous, version, entries, write=True)
            elif previous:
                require(sync_docs.read(LOG).rstrip("\n") == git("show", "refs/tags/" + previous + ":CHANGELOG.md"),
                        "published history changed without a new release")
            sync_docs.sync(write=True, expected=version or previous)
        print(json.dumps({"previous": previous, "version": version, "changes": len(entries)}))
