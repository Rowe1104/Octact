"""Read-only Actions candidate checks and explicitly authorized local gh operations."""
import argparse
from dataclasses import dataclass, replace
from io import BytesIO
from pathlib import Path
import json
import os
import re
import stat
import subprocess
import zipfile

import desktop_release
from bundle import TARGETS, digest, filename, sums, unique
from version import REPO, STABLE, checked_notes, git, plan, require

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
    "native (macos-15-intel, darwin, amd64)",
    "native (macos-15, darwin, arm64)",
}


def api(path, method="GET", payload=None, *, binary=False):
    """Use gh's own login. Fixed absolute endpoints also avoid custom API host settings."""
    upload = isinstance(payload, bytes)
    host = "uploads" if upload else "api"
    suffix = path if path == "/user" else "/repos/" + REPO + path
    cmd = ["gh", "api", "--hostname", "github.com", "--method", method,
           f"https://{host}.github.com{suffix}", "-H", "X-GitHub-Api-Version: 2022-11-28"]
    if payload is not None:
        mime = "application/octet-stream" if upload else "application/json"
        payload = payload if upload else json.dumps(payload).encode()
        cmd += ["--input", "-", "-H", "Content-Type: " + mime, "-H", f"Content-Length: {len(payload)}"]
    result = subprocess.run(cmd, input=payload, capture_output=True, timeout=180)
    # gh errors and redirects can contain private URLs. Do not echo headers or stderr.
    require(result.returncode == 0, f"gh {method} {path} failed, inspect remote state before retrying")
    return result.stdout if binary else json.loads(result.stdout, object_pairs_hook=unique)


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


def trusted_run(run, sha, path, event):
    require(run["head_sha"] == sha and run["head_branch"] == "main" and run["event"] == event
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
    sha = env["GITHUB_SHA"]
    require(env["GITHUB_ACTIONS"] == "true" and env["GITHUB_REPOSITORY"] == REPO and
            env["GITHUB_REF"] == "refs/heads/main" and env["GITHUB_REF_PROTECTED"] == "true" and
            env["GITHUB_EVENT_NAME"] == "workflow_dispatch" and env["EXPECTED_SHA"] == sha and
            env["GITHUB_ACTOR_ID"] == str(OWNER_ID) and env["GITHUB_TRIGGERING_ACTOR"] == OWNER and
            env["GITHUB_WORKFLOW_REF"] == f"{REPO}/{WORKFLOW}@refs/heads/main", "untrusted dispatch")
    tag = plan()[1]
    checked_notes(tag, sha)
    main_ci(sha)
    with open(env["GITHUB_OUTPUT"], "a", encoding="utf-8", newline="\n") as output:
        output.write(f"tag={tag}\n")


@dataclass(frozen=True)
class Candidate:
    tag: str
    sha: str
    run: int
    attempt: int
    checksum: str
    desktop: bool = False

    def __post_init__(self):
        require(STABLE.fullmatch(self.tag) and re.fullmatch("[0-9a-f]{40}", self.sha)
                and self.run > 0 and self.attempt > 0 and re.fullmatch("[0-9a-f]{64}", self.checksum),
                "expected tag, full SHA, run ID, attempt and reviewed SHA256SUMS digest")

    @property
    def label(self):
        return ("desktop-" if self.desktop else "") + self.tag

    @property
    def name(self):
        kind = "desktop" if self.desktop else "portable"
        return f"{kind}-{self.run}-{self.attempt}-{self.tag}-{self.sha}-{self.checksum}"

    def artifact(self):
        workflow = api("/actions/workflows/release.yml")
        run = api(f"/actions/runs/{self.run}")
        trusted_run(run, self.sha, WORKFLOW, "workflow_dispatch")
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
                and source["id"] == self.run and source["head_sha"] == self.sha and source["head_branch"] == "main"
                and source["repository_id"] == source["head_repository_id"] == REPO_ID,
                "invalid candidate artifact")
        return item["id"], item["digest"], item["size_in_bytes"]

    def download(self, artifact):
        artifact_id, checksum, size = artifact
        data = api(f"/actions/artifacts/{artifact_id}/zip", binary=True)
        require(len(data) == size and checksum == "sha256:" + digest(data), "artifact ZIP changed")
        names = desktop_release.names(self.tag) if self.desktop else {filename(self.tag, *target) for target in TARGETS}
        files = {}
        with zipfile.ZipFile(BytesIO(data)) as src:
            members = src.infolist()
            require(len(members) == 7 and sum(entry.file_size for entry in members) <= MAX_BYTES,
                    "invalid candidate ZIP contents")
            for entry in members:
                name = entry.filename
                require(name == entry.orig_filename and name in names | {"SHA256SUMS"} and name not in files
                        and entry.file_size > 0 and stat.S_IFMT(entry.external_attr >> 16) in (0, stat.S_IFREG),
                        "unexpected candidate entry")
                files[name] = src.read(entry)
        require(digest(files["SHA256SUMS"]) == self.checksum and
                sums({k: files[k] for k in names}) == files["SHA256SUMS"], "unreviewed or altered packages")
        if self.desktop:
            desktop_release.verify(files, self.tag, self.sha)
        return files


def gate(candidates, previous):
    identity()
    candidate, desktop = candidates
    artifacts = [item.artifact() for item in candidates]
    main_ci(candidate.sha)
    require(api("/immutable-releases")["enabled"] is True, "immutable releases required")
    refs = api("/git/matching-refs/tags/v")
    tags = [ref["ref"].removeprefix("refs/tags/") for ref in refs]
    stable = {tuple(map(int, m.groups())): t for t in tags if (m := STABLE.fullmatch(t))}
    require((stable[max(stable)] if stable else None) == previous and candidate.tag not in tags,
            "remote tags changed, fetch and review")
    require(previous, "dual release requires an existing portable latest")
    last = api("/releases/latest")
    require(api("/releases/tags/" + previous)["id"] == last["id"] and last["tag_name"] == previous and last["immutable"] is True and not last["prerelease"]
            and not last["draft"] and api("/git/ref/tags/" + previous)["object"]["sha"] ==
            git("rev-parse", "refs/tags/" + previous), "previous latest mismatch")
    matches = {}
    page = 1
    while True:
        rows = api(f"/releases?per_page=100&page={page}")
        for row in rows:
            tag = row["tag_name"]
            if tag in (candidate.label, desktop.label):
                require(tag not in matches, "ambiguous release")
                matches[tag] = row
        if len(rows) < 100:
            break
        page += 1
    require(matches.get(candidate.label, {}).get("draft", True), "portable already published")
    public = not matches.get(desktop.label, {}).get("draft", True)
    refs = api("/git/matching-refs/tags/" + desktop.label)
    require(not refs or (public and len(refs) == 1 and refs[0]["ref"] == "refs/tags/" + desktop.label
                         and refs[0]["object"]["type"] == "commit" and refs[0]["object"]["sha"] == candidate.sha), "desktop tag conflict")
    require(bool(refs) == public, "desktop publication incomplete")
    return artifacts, [matches.get(c.label, {}).get("id") for c in candidates], public


def validate(rid, metadata, assets):
    draft = api(f"/releases/{rid}")
    require(draft["id"] == rid and owner(draft["author"]) and
            all(draft[key] == value for key, value in metadata.items()), "release metadata mismatch")
    items = api(f"/releases/{rid}/assets?per_page=100")
    seen = set()
    for item in items:
        name = item["name"]
        require(name in assets and name not in seen and item["state"] == "uploaded" and
                item["size"] == len(assets[name]) and item["digest"] == "sha256:" + digest(assets[name]),
                "unknown, duplicate, incomplete or changed asset")
        seen.add(name)
    return assets.keys() - seen


def release(mode, candidate, desktop_sums, notes, previous, ids=None):
    require(not candidate.desktop, "expected portable candidate")
    candidates = [candidate, replace(candidate, desktop=True, checksum=desktop_sums)]
    artifacts, found, public = gate(candidates, previous)
    assets = [c.download(a) for c, a in zip(candidates, artifacts)]
    binding = "\n".join(f"<!-- {c.name} artifact={a[0]} {a[1]} -->" for c, a in zip(candidates, artifacts))
    metadata = []
    for c in candidates:
        body = notes
        if c.desktop:
            body = (Path(__file__).with_name("desktop.md").read_text(encoding="utf-8").replace("{tag}", c.tag)
                    + f"\n[源码 {c.sha}](https://github.com/{REPO}/tree/{c.sha})")
        metadata.append({"tag_name": c.label, "target_commitish": c.sha, "name": "Octact " + c.label,
                         "body": body + "\n\n" + binding, "draft": True, "prerelease": False})
        print("Verified", c.name)
    require(mode in ("preview", "draft", "publish-desktop", "publish"), "unknown operation")
    if mode.startswith("publish"):
        require(found == ids and all(found) and public == (mode == "publish"), "wrong drafts or publication order")
    if mode == "draft":
        require(not public, "desktop already published")
    attempted = set()
    while True:
        # Repeat all origin and asset checks before each write, including after interruptions.
        require(gate(candidates, previous) == (artifacts, found, public), "candidate or release changed")
        pending = []
        for i, rid in enumerate(found):
            expected = metadata[i]
            if i == 1 and public:
                expected = {**expected, "draft": False, "immutable": True}
            missing = validate(rid, expected, assets[i]) if rid else set(assets[i])
            require(not (i == 1 and public and missing), "incomplete published desktop")
            if missing:
                pending.append((i, min(missing) if rid else None))
            if mode == "preview":
                print(candidates[i].label, rid, "missing", sorted(missing), metadata[i]["body"])
        if mode == "preview":
            return
        if not pending:
            break
        require(mode == "draft", "incomplete drafts")
        i, name = pending[0]
        require((i, name) not in attempted, "write not confirmed, inspect remote state")
        attempted.add((i, name))
        if name is None:
            found[i] = api("/releases", "POST", metadata[i])["id"]
        else:
            api(f"/releases/{found[i]}/assets?name={name}", "POST", assets[i][name])
    if mode == "draft":
        print("Verified drafts (portable, desktop)", *found)
        return
    i = 1 if mode == "publish-desktop" else 0
    rid, tag = found[i], candidates[i].label
    api(f"/releases/{rid}", "PATCH", {"draft": False, "make_latest": "false" if i else "true"})
    ref = api("/git/ref/tags/" + tag)["object"]
    require(ref["type"] == "commit" and ref["sha"] == candidate.sha, "published tag mismatch")
    require(not validate(rid, {**metadata[i], "draft": False, "immutable": True}, assets[i]),
            "incomplete publication")
    latest = api("/releases/latest")
    require(latest["immutable"] is True and latest["tag_name"] == (previous if i else tag)
            and (i or latest["id"] == rid), "unexpected latest, stop distribution")
    print(f"Verified https://github.com/{REPO}/releases/tag/{tag}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    modes.add_parser("ci")
    for mode in ("preview", "draft", "publish-desktop", "publish"):
        sub = modes.add_parser(mode)
        sub.add_argument("--tag", required=True)
        sub.add_argument("--sha", required=True)
        sub.add_argument("--run", type=int, required=True)
        sub.add_argument("--attempt", type=int, required=True)
        sub.add_argument("--sums", required=True)
        sub.add_argument("--desktop-sums", required=True)
        if mode != "preview":
            sub.add_argument("--confirm", action="store_true", required=True)
        if mode.startswith("publish"):
            sub.add_argument("--desktop-id", type=int, required=True)
            sub.add_argument("--draft-id", type=int, required=True)
    args = parser.parse_args()
    if args.mode == "ci":
        ci(os.environ)
        return
    local_only(os.environ)
    candidate = Candidate(args.tag, args.sha, args.run, args.attempt, args.sums)
    notes = checked_notes(candidate.tag, candidate.sha)
    require(f"https://github.com/{REPO}/releases/tag/desktop-{candidate.tag})" in notes.splitlines()[0],
            "first line must link the matching desktop release")
    ids = [args.draft_id, args.desktop_id] if args.mode.startswith("publish") else None
    release(args.mode, candidate, args.desktop_sums, notes, plan()[0], ids)


if __name__ == "__main__":
    main()
