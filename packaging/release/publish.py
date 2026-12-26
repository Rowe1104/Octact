"""Read-only Actions candidate checks and explicitly authorized local gh operations."""
import argparse
from dataclasses import dataclass
from io import BytesIO
import json
import os
import re
import stat
import subprocess
import zipfile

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

    def __post_init__(self):
        require(STABLE.fullmatch(self.tag) and re.fullmatch("[0-9a-f]{40}", self.sha)
                and self.run > 0 and self.attempt > 0 and re.fullmatch("[0-9a-f]{64}", self.checksum),
                "expected tag, full SHA, run ID, attempt and reviewed SHA256SUMS digest")

    @property
    def name(self):
        return f"portable-{self.run}-{self.attempt}-{self.tag}-{self.sha}-{self.checksum}"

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
        names = {filename(self.tag, *target) for target in TARGETS}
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
        return files


def gate(candidate, previous):
    identity()
    artifact = candidate.artifact()
    main_ci(candidate.sha)
    require(api("/immutable-releases")["enabled"] is True, "immutable releases required")
    refs = api("/git/matching-refs/tags/v")
    tags = [ref["ref"].removeprefix("refs/tags/") for ref in refs]
    stable = {tuple(map(int, m.groups())): t for t in tags if (m := STABLE.fullmatch(t))}
    require((stable[max(stable)] if stable else None) == previous and candidate.tag not in tags,
            "remote tags changed, fetch and review")
    if previous:
        last = api("/releases/tags/" + previous)
        require(last["immutable"] is True and not last["prerelease"] and not last["draft"]
                and api("/git/ref/tags/" + previous)["object"]["sha"] == git("rev-parse", "refs/tags/" + previous),
                "previous stable release mismatch")
    matches = []
    page = 1
    while True:
        rows = api(f"/releases?per_page=100&page={page}")
        matches.extend(row for row in rows if row["tag_name"] == candidate.tag)
        if len(rows) < 100:
            break
        page += 1
    require(len(matches) <= 1 and all(row["draft"] for row in matches), "ambiguous or public release")
    return artifact, matches[0]["id"] if matches else None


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


def release(mode, candidate, notes, previous, draft_id):
    artifact, rid = gate(candidate, previous)
    assets = candidate.download(artifact)
    tag = candidate.tag
    binding = f"<!-- {candidate.name} artifact={artifact[0]} {artifact[1]} -->"
    metadata = {"tag_name": tag, "target_commitish": candidate.sha, "name": "Octact " + tag,
                "body": notes + "\n\n" + binding, "draft": True, "prerelease": False}
    print("Verified", candidate.name, "artifact", artifact[0])
    if mode == "preview":
        if rid is not None:
            print("Draft", rid, "missing", sorted(validate(rid, metadata, assets)))
        return
    require(mode in ("draft", "publish"), "unknown operation")
    if mode == "draft" and rid is None:
        require(gate(candidate, previous) == (artifact, None), "candidate or draft changed")
        rid = api("/releases", "POST", metadata)["id"]
    require(rid and (mode == "draft" or rid == draft_id), "missing or wrong draft ID")
    # Never reuse a previous gate decision for a subsequent write.
    attempted = set()
    while True:
        require(gate(candidate, previous) == (artifact, rid), "candidate or draft changed")
        missing = validate(rid, metadata, assets)
        if not missing:
            break
        require(mode == "draft", "incomplete draft")
        name = min(missing)
        require(name not in attempted, "upload not confirmed, inspect the draft before retrying")
        attempted.add(name)
        api(f"/releases/{rid}/assets?name={name}", "POST", assets[name])
    if mode == "draft":
        print("Verified draft", rid)
        return
    api(f"/releases/{rid}", "PATCH", {"draft": False, "make_latest": "true"})
    ref = api("/git/ref/tags/" + tag)["object"]
    require(ref["type"] == "commit" and ref["sha"] == candidate.sha, "published tag mismatch")
    require(not validate(rid, {**metadata, "draft": False, "immutable": True}, assets),
            "incomplete publication")
    print(f"Verified https://github.com/{REPO}/releases/tag/{tag}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    modes.add_parser("ci")
    for mode in ("preview", "draft", "publish"):
        sub = modes.add_parser(mode)
        sub.add_argument("--tag", required=True)
        sub.add_argument("--sha", required=True)
        sub.add_argument("--run", type=int, required=True)
        sub.add_argument("--attempt", type=int, required=True)
        sub.add_argument("--sums", required=True)
        if mode != "preview":
            sub.add_argument("--confirm", action="store_true", required=True)
        if mode == "publish":
            sub.add_argument("--draft-id", type=int, required=True)
    args = parser.parse_args()
    if args.mode == "ci":
        ci(os.environ)
        return
    local_only(os.environ)
    candidate = Candidate(args.tag, args.sha, args.run, args.attempt, args.sums)
    notes = checked_notes(candidate.tag, candidate.sha)
    release(args.mode, candidate, notes, plan()[0], getattr(args, "draft_id", None))


if __name__ == "__main__":
    main()
