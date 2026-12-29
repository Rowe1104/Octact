"""Read-only Actions candidate checks and explicitly authorized local gh operations."""
import argparse
from dataclasses import dataclass
from io import BytesIO
from pathlib import Path
import json
import os
import re
import stat
import subprocess
import time
import zipfile

import bundle
from bundle import TARGETS, digest, filename, sums, unique
from version import GENERATED, REPO, STABLE, checked_notes, git, planned_notes, require

OWNER = REPO.split("/")[0]
OWNER_ID = 57236132
REPO_ID = 1512214849
WORKFLOW = ".github/workflows/release.yml"
MAX_BYTES = 512 * 1024 * 1024
CHECKS = {
    "checks",
    "native (windows-2025, windows, amd64)",
    "native (windows-11-arm, windows, arm64)",
    "native (ubuntu-24.04, linux, amd64)",
    "native (ubuntu-24.04-arm, linux, arm64)",
}


# The publisher removes its step token from the process environment before
# invoking Git or reading archives. Only the GitHub API client needs it.
actions_token = None


def api(path, method="GET", payload=None, *, binary=False):
    """Use fixed github.com endpoints. Never retry a write with uncertain status."""
    upload = isinstance(payload, bytes)
    host = "uploads" if upload else "api"
    suffix = path if path == "/user" else "/repos/" + REPO + path
    cmd = ["gh", "api", "--hostname", "github.com", "--method", method,
           f"https://{host}.github.com{suffix}", "-H", "X-GitHub-Api-Version: 2022-11-28"]
    if payload is not None:
        mime = "application/octet-stream" if upload else "application/json"
        payload = payload if upload else json.dumps(payload).encode()
        cmd += ["--input", "-", "-H", "Content-Type: " + mime, "-H", f"Content-Length: {len(payload)}"]
    env = {**os.environ, "GH_TOKEN": actions_token} if actions_token else None
    for delay in ((0, 2, 5) if method == "GET" else (0,)):
        if delay:
            time.sleep(delay)
        try:
            result = subprocess.run(cmd, input=payload, capture_output=True, timeout=180, env=env)
        except subprocess.TimeoutExpired:
            continue
        if result.returncode == 0:
            return result.stdout if binary else json.loads(result.stdout, object_pairs_hook=unique)
    # gh errors and redirects can contain private URLs. Do not echo headers or stderr.
    raise ValueError(f"gh {method} {path} failed, inspect remote state before retrying")


def owner(user):
    return user["id"] == OWNER_ID and user["login"] == OWNER


def identity():
    require(owner(api("/user")), "use the repository owner's github.com login")
    repo = api("")
    require(repo["id"] == REPO_ID and repo["full_name"] == REPO and owner(repo["owner"])
            and repo["default_branch"] == "main" and repo["permissions"]["admin"] is True,
            "unexpected repository or permissions")


def local_only(env):
    require(not env.get("GITHUB_ACTIONS") and not env.get("GH_TOKEN") and not env.get("GITHUB_TOKEN")
            and not env.get("GH_DEBUG") and env.get("GH_HOST", "github.com") == "github.com",
            "use a local github.com gh login without token overrides or debugging")
    origin = git("remote", "get-url", "origin").removesuffix(".git")
    require(origin in ("https://github.com/" + REPO, "git@github.com:" + REPO,
                       "ssh://git@github.com/" + REPO), "unexpected origin")


def trusted_run(run, sha, path, event, branch="main"):
    require(run["head_sha"] == sha and run["head_branch"] == branch and run["event"] == event
            and run["path"] == path and run["status"] == "completed" and run["conclusion"] == "success"
            and all(run[key]["full_name"] == REPO and run[key]["id"] == REPO_ID
                    for key in ("repository", "head_repository")), "unexpected or unsuccessful workflow run")


def main_ci(sha):
    branch = api("/branches/main")
    require(branch["protected"] is True and branch["commit"]["sha"] == sha, "main changed or unprotected")
    runs = api("/actions/workflows/ci.yml/runs?branch=main&event=push&head_sha=" + sha + "&per_page=1")
    require(runs["workflow_runs"], "no main push CI")
    run = runs["workflow_runs"][0]
    trusted_run(run, sha, ".github/workflows/ci.yml", "push")
    jobs = api(f"/actions/runs/{run['id']}/jobs?filter=latest&per_page=100")
    require(len(jobs["jobs"]) == jobs["total_count"] == len(CHECKS) and
            {job["name"] for job in jobs["jobs"]} == CHECKS and
            all(job["conclusion"] == "success" and job["head_sha"] == sha for job in jobs["jobs"]),
            "required CI jobs missing, skipped or failed")


def ci(env):
    sha, tag = env["GITHUB_SHA"], env["GITHUB_REF_NAME"]
    require(env["GITHUB_ACTIONS"] == "true" and env["GITHUB_REPOSITORY"] == REPO and
            env["GITHUB_REF"] == "refs/tags/" + tag and env["GITHUB_EVENT_NAME"] == "push" and
            env["GITHUB_ACTOR_ID"] == str(OWNER_ID) and env["GITHUB_TRIGGERING_ACTOR"] == OWNER and
            env["GITHUB_WORKFLOW_REF"] == f"{REPO}/{WORKFLOW}@refs/tags/{tag}", "untrusted tag push")
    require(env["GITHUB_REF_PROTECTED"] == "true" and env["GITHUB_WORKFLOW_SHA"] == sha
            and env["GITHUB_REPOSITORY_ID"] == str(REPO_ID), "unprotected tag or wrong workflow")
    published, existing = history(tag)
    require(not existing, "tag already has a release")
    planned_notes(tag, sha, published)
    main_ci(sha)
    check_ref(tag, sha)


def check_ref(tag, sha):
    ref = api("/git/ref/tags/" + tag)["object"]
    require(ref["type"] == "commit" and ref["sha"] == sha, "expected a lightweight tag on approved main")


def collect(folder, env):
    ci(env)
    tag, sha = env["GITHUB_REF_NAME"], env["GITHUB_SHA"]
    run, attempt = int(env["GITHUB_RUN_ID"]), int(env["GITHUB_RUN_ATTEMPT"])
    listing = api(f"/actions/runs/{run}/artifacts?per_page=100")
    require(len(listing["artifacts"]) == listing["total_count"], "truncated artifact list")
    files = {}
    for system, arch in TARGETS:
        name = f"packages-{run}-{attempt}-{sha}-{system}-{arch}"
        item, = [a for a in listing["artifacts"] if a["name"] == name]
        source = item["workflow_run"]
        require(not item["expired"] and source["id"] == run and source["head_sha"] == sha
                and source["head_branch"] == tag and source["repository_id"] == source["head_repository_id"] == REPO_ID
                and 0 < item["size_in_bytes"] <= 200 << 20, "native origin")
        data = api(f"/actions/artifacts/{item['id']}/zip", binary=True)
        require(len(data) == item["size_in_bytes"] and "sha256:" + digest(data) == item["digest"], "native digest")
        with zipfile.ZipFile(BytesIO(data)) as z:
            names = {filename(tag, system, arch), bundle.desktop_name(tag, system, arch)}
            require(len(z.infolist()) == 2 and set(z.namelist()) == names and
                    all(0 < e.file_size <= 96 << 20 for e in z.infolist()), "native archive contents")
            files.update({n: z.read(n) for n in names})
        # The native action uploads only the two installers. Reuse their exact
        # CLI bytes and metadata, never the private desktop staging archive.
        if system == "linux":
            deb = files[filename(tag, system, arch)]
            payload = bundle.verify_installer(deb, "cli", tag, sha, system, arch)
            files[bundle.tar_name(tag, arch)] = bundle.portable_cli(payload)

    def fetch(commit):
        return subprocess.check_output(["gh", "api", "--hostname", "github.com",
                                        "repos/EasyTier/EasyTier/zipball/" + commit], timeout=180)

    files[f"Octact-source-{tag}.zip"] = bundle.source_bundle(sha, fetch)
    files["SHA256SUMS"] = sums(files)
    bundle.verify_release(files, tag, sha)
    folder.mkdir()
    for name, content in files.items():
        (folder / name).write_bytes(content)
    bundle.check_assets(folder, tag)


@dataclass(frozen=True)
class Candidate:
    tag: str
    sha: str
    run: int
    attempt: int
    checksum: str

    def __post_init__(self):
        require(STABLE.fullmatch(self.tag) and re.fullmatch("[0-9a-f]{40}", self.sha)
                and self.run > 0 and self.attempt > 0 and re.fullmatch("[0-9a-f]{64}", self.checksum),
                "expected tag, full SHA, run ID, attempt and reviewed SHA256SUMS digest")

    @property
    def name(self):
        return f"release-{self.run}-{self.attempt}-{self.tag}-{self.sha}-{self.checksum}"

    def artifact(self):
        workflow = api("/actions/workflows/release.yml")
        run = api(f"/actions/runs/{self.run}")
        trusted_run(run, self.sha, WORKFLOW, "push", self.tag)
        require(workflow["state"] == "active" and workflow["path"] == WORKFLOW
                and workflow["id"] == run["workflow_id"] and run["id"] == self.run
                and run["run_attempt"] == self.attempt and owner(run["actor"]) and owner(run["triggering_actor"]),
                "wrong candidate workflow, actor or attempt")
        result = api(f"/actions/runs/{self.run}/artifacts?name={self.name}&per_page=100")
        require(len(result["artifacts"]) == result["total_count"] == 1, "missing or ambiguous artifact")
        item = result["artifacts"][0]
        source = item["workflow_run"]
        require(item["name"] == self.name and item["expired"] is False and item["id"] > 0
                and 0 < item["size_in_bytes"] <= MAX_BYTES and re.fullmatch("sha256:[0-9a-f]{64}", item["digest"])
                and source["id"] == self.run and source["head_sha"] == self.sha and source["head_branch"] == self.tag
                and source["repository_id"] == source["head_repository_id"] == REPO_ID,
                "invalid candidate artifact")
        return item["id"], item["digest"], item["size_in_bytes"]

    def download(self, artifact, *, inspect_payload=True):
        artifact_id, checksum, size = artifact
        data = api(f"/actions/artifacts/{artifact_id}/zip", binary=True)
        require(len(data) == size and checksum == "sha256:" + digest(data), "artifact ZIP changed")
        names = bundle.asset_names(self.tag)
        files = {}
        with zipfile.ZipFile(BytesIO(data)) as src:
            members = src.infolist()
            require(len(members) == len(names) + 1 and sum(entry.file_size for entry in members) <= MAX_BYTES,
                    "invalid candidate ZIP contents")
            for entry in members:
                name = entry.filename
                require(name == entry.orig_filename and name in names | {"SHA256SUMS"} and name not in files
                        and 0 < entry.file_size <= (4096 if name == "SHA256SUMS" else 96 << 20)
                        and stat.S_IFMT(entry.external_attr >> 16) in (0, stat.S_IFREG),
                        "unexpected candidate entry")
                files[name] = src.read(entry)
        require(digest(files["SHA256SUMS"]) == self.checksum and
                sums({k: files[k] for k in names}) == files["SHA256SUMS"], "unreviewed or altered packages")
        if inspect_payload:
            bundle.verify_release(files, self.tag, self.sha)
        return files


def gate(candidate):
    identity()
    artifact = candidate.artifact()
    main_ci(candidate.sha)
    check_ref(candidate.tag, candidate.sha)
    require(api("/immutable-releases")["enabled"] is True, "immutable releases required")
    _, existing = history(candidate.tag)
    require(not existing or existing["draft"] is True, "already published release")
    return artifact, existing["id"] if existing else None


def history(tag):
    refs = api("/git/matching-refs/tags/v")
    tags = [ref["ref"].removeprefix("refs/tags/") for ref in refs]
    stable = {tuple(map(int, m.groups())): t for t in tags if (m := STABLE.fullmatch(t))}
    require(stable and stable[max(stable)] == tag, "not latest stable tag")
    published = set()
    existing = None
    page = 1
    while True:
        rows = api(f"/releases?per_page=100&page={page}")
        for row in rows:
            name = row["tag_name"]
            if name == tag:
                require(existing is None, "ambiguous release")
                existing = row
            elif STABLE.fullmatch(name) and not row["draft"] and not row["prerelease"]:
                require(name in tags and name not in published and row["immutable"] is True,
                        "missing tag, duplicate or mutable previous release")
                published.add(name)
        if len(rows) < 100:
            return published, existing
        page += 1


def validate(rid, metadata, assets, author=owner):
    draft = api(f"/releases/{rid}")
    require(draft["id"] == rid and author(draft["author"]) and
            all(draft.get(key) == value for key, value in metadata.items()), "release metadata mismatch")
    items = api(f"/releases/{rid}/assets?per_page=100")
    seen = set()
    for item in items:
        name = item["name"]
        require(name in assets and name not in seen and item["state"] == "uploaded" and
                item["size"] == len(assets[name]) and item["digest"] == "sha256:" + digest(assets[name]),
                "unknown, duplicate, incomplete or changed asset")
        seen.add(name)
    return assets.keys() - seen


def release(mode, candidate, notes, draft_id=None):
    require(mode in ("preview", "draft", "publish"), "unknown operation")
    artifact, rid = gate(candidate)
    assets = candidate.download(artifact)
    metadata = release_metadata(candidate, artifact, notes)
    rid = complete_draft(mode, rid, metadata, assets, lambda: gate(candidate), artifact, owner)
    if mode == "preview":
        return
    if mode == "draft":
        print("Verified draft", rid)
        return
    require(rid and rid == draft_id, "wrong draft")
    publish_draft(candidate, rid, metadata, assets, owner)


def release_body(tag, sha, notes):
    # Keep the reviewed prose and source link visible, folding only the
    # machine-generated section from version.changelog.
    reviewed, marker, commits = notes.partition(GENERATED)
    if marker:
        commits, source, link = commits.partition("\n\n[源码 ")
        reviewed = (reviewed.rstrip() + source + link).strip()
    intro = f"""## Octact {tag}

Run commands, move files and control apps across Windows and Linux from your MCP client.
Desktop includes the CLI. For headless Linux, choose the static CLI.

通过 MCP 客户端在 Windows 和 Linux 主机间执行命令、传输文件和操作应用。
桌面版已含 CLI，无头 Linux 可直接使用静态 CLI。

### Choose a download / 选包速查

| Platform / 平台 | Desktop / 桌面版 | CLI / 命令行 |
| --- | --- | --- |
| Windows | `Octact-desktop-{tag}-windows-<arch>-Setup.exe` | `Octact-cli-{tag}-windows-<arch>-Setup.exe` |
| Debian / Ubuntu | `Octact-desktop-{tag}-linux-<arch>.deb` | `Octact-cli-{tag}-linux-<arch>.deb` |
| Linux (static / 静态) | — | `Octact-cli-{tag}-linux-<arch>.tar.gz` |

Choose `amd64` (x64) or `arm64` (AArch64). Verify manual downloads against `SHA256SUMS`.
按架构选包，手动下载后请核对同版 `SHA256SUMS`。

### Linux CLI quick install / 快速安装

Review the script before running it. Use `--method tar` to skip dpkg.
请先审阅脚本。指定 `--method tar` 可直接安装静态版。

```sh
curl -fsSL https://raw.githubusercontent.com/{REPO}/{sha}/scripts/install.sh -o install.sh
```

After review / 审阅脚本后执行

```sh
sh install.sh --version {tag} --dry-run &&
  sh install.sh --version {tag}
```"""
    # The updater shows only the first 2048 bytes. Keep migration advice first.
    parts = [reviewed, intro] if reviewed else [intro]
    if marker:
        parts.append("<details><summary>Full Changelog / 完整提交记录</summary>\n\n"
                     + commits.strip() + "\n\n</details>")
    return "\n\n".join(parts)


def release_metadata(candidate, artifact, notes):
    binding = f"<!-- {candidate.name} artifact={artifact[0]} {artifact[1]} -->"
    tag = candidate.tag
    return {"tag_name": tag, "target_commitish": candidate.sha, "name": "Octact " + tag,
            "body": release_body(tag, candidate.sha, notes) + "\n\n" + binding,
            "draft": True, "prerelease": False}


def complete_draft(mode, rid, metadata, assets, recheck, artifact, author):
    attempted = set()
    while True:
        require(recheck() == (artifact, rid), "candidate or release changed")
        missing = validate(rid, metadata, assets, author) if rid else set(assets)
        if mode == "preview":
            print(metadata["tag_name"], rid, "missing", sorted(missing), metadata["body"])
            return
        if not missing:
            break
        require(mode == "draft", "incomplete draft")
        name = min(missing) if rid else None
        require(name not in attempted, "write not confirmed, inspect remote state")
        attempted.add(name)
        if name is None:
            rid = api("/releases", "POST", metadata)["id"]
        else:
            api(f"/releases/{rid}/assets?name={name}", "POST", assets[name])
    return rid


def publish_draft(candidate, rid, metadata, assets, author):
    api(f"/releases/{rid}", "PATCH", {"draft": False, "make_latest": "true"})
    verify_publication(candidate, rid, metadata, assets, author)


def verify_publication(candidate, rid, metadata, assets, author):
    tag = candidate.tag
    check_ref(tag, candidate.sha)
    require(not validate(rid, {**metadata, "draft": False, "immutable": True}, assets, author),
            "incomplete publication")
    latest = api("/releases/latest")
    require(latest["immutable"] is True and latest["tag_name"] == tag and latest["id"] == rid,
            "unexpected latest, stop distribution")
    print(f"Verified Release metadata https://github.com/{REPO}/releases/tag/{tag}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    modes.add_parser("ci")
    modes.add_parser("collect").add_argument("output", type=Path)
    for mode in ("preview", "draft", "publish"):
        sub = modes.add_parser(mode)
        sub.add_argument("--tag", required=True)
        sub.add_argument("--sha", required=True)
        sub.add_argument("--run", type=int, required=True)
        sub.add_argument("--attempt", type=int, required=True)
        sub.add_argument("--sums", required=True)
        if mode != "preview":
            sub.add_argument("--confirm", action="store_true", required=True)
        if mode.startswith("publish"):
            sub.add_argument("--draft-id", type=int, required=True)
    args = parser.parse_args()
    if args.mode == "ci":
        ci(os.environ)
        return
    if args.mode == "collect":
        collect(args.output, os.environ)
        return
    local_only(os.environ)
    candidate = Candidate(args.tag, args.sha, args.run, args.attempt, args.sums)
    notes = checked_notes(candidate.tag, candidate.sha)
    release(args.mode, candidate, notes, getattr(args, "draft_id", None))


if __name__ == "__main__":
    main()
