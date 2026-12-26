"""GitHub-only release gates. Writes are limited to one explicitly approved operation."""
import json
import os
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import build_opener, HTTPRedirectHandler, Request

from bundle import check_assets, digest
from version import REPO, checked_notes, plan, require

CHECKS = {
    "checks",
    "native (windows-2025, windows, amd64)",
    "native (windows-11-arm, windows, arm64)",
    "native (ubuntu-24.04, linux, amd64)",
    "native (ubuntu-24.04-arm, linux, arm64)",
    "native (macos-15-intel, darwin, amd64)",
    "native (macos-15, darwin, arm64)",
}


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def api(path, method="GET", payload=None, *, missing=False):
    upload = isinstance(payload, bytes)
    host = "uploads" if upload else "api"
    key = "IMMUTABILITY_READER" if path == "/immutable-releases" else "GH_TOKEN"
    token = os.environ[key]
    require(token, "missing " + key)
    headers = {"Authorization": "Bearer " + token, "Accept": "application/vnd.github+json",
               "X-GitHub-Api-Version": "2022-11-28",
               "Content-Type": "application/octet-stream" if upload else "application/json"}
    if payload is not None and not upload:
        payload = json.dumps(payload).encode()
    req = Request(f"https://{host}.github.com/repos/{REPO}{path}", payload, headers, method=method)
    try:
        with build_opener(NoRedirect()).open(req, timeout=120) as response:
            return json.load(response)
    except HTTPError as exc:
        if missing and exc.code == 404:
            return None
        raise


def authorize(env):
    tag, sha, mode = env["TAG"], env["GITHUB_SHA"], env["MODE"]
    require(env["GITHUB_REPOSITORY"] == REPO and env["GITHUB_REF"] == "refs/heads/main" and
            env["GITHUB_EVENT_NAME"] == "workflow_dispatch" and env["GITHUB_REF_PROTECTED"] == "true"
            and env["EXPECTED_SHA"] == sha, "wrong repository, event, ref or commit")
    if mode == "preview":
        return
    require(mode in ("draft", "publish") and env["GITHUB_ACTOR_ID"] == env["RELEASE_ACTOR_ID"]
            and env["RELEASE_ACTOR_ID"].isdigit() and env["GITHUB_ACTOR"] == env["GITHUB_TRIGGERING_ACTOR"]
            and env["CONFIRM"] == f"{mode} {tag}@{sha}", "release not authorized")


def gate(sha, tag, write):
    branch = api("/branches/main")
    require(branch["protected"] is True and branch["commit"]["sha"] == sha, "main changed or unprotected")
    runs = api("/actions/workflows/ci.yml/runs?branch=main&event=push&head_sha=" + sha + "&per_page=1")
    require(runs["workflow_runs"], "no main push CI")
    run = runs["workflow_runs"][0]
    require(run["head_sha"] == sha and run["head_branch"] == "main" and run["event"] == "push"
            and run["head_repository"]["full_name"] == REPO and run["path"] == ".github/workflows/ci.yml"
            and run["status"] == "completed" and run["conclusion"] == "success", "main CI incomplete")
    jobs = api(f"/actions/runs/{run['id']}/jobs?filter=latest&per_page=100")
    require(len(jobs["jobs"]) == jobs["total_count"] == len(CHECKS) and
            {job["name"] for job in jobs["jobs"]} == CHECKS and
            all(job["conclusion"] == "success" and job["head_sha"] == sha for job in jobs["jobs"]),
            "required CI jobs missing, skipped or failed")
    if write:
        require(api("/immutable-releases")["enabled"] is True, "immutable releases required")
        require(api("/git/ref/tags/" + tag, missing=True) is None, "tag already exists")
        require(api("/releases/tags/" + tag, missing=True) is None, "already published")
    print("Verified protected main", sha, "CI run", run["id"])


def matching_draft(tag):
    matches = []
    page = 1
    while True:
        rows = api(f"/releases?per_page=100&page={page}")
        matches.extend(row for row in rows if row["tag_name"] == tag)
        if len(rows) < 100:
            break
        page += 1
    require(len(matches) <= 1, "ambiguous draft")
    return matches[0] if matches else None


def validate(draft, metadata, assets, complete):
    require(all(draft[key] == value for key, value in metadata.items()), "release metadata mismatch")
    require(draft["author"]["login"] == "github-actions[bot]", "unrecognized draft author")
    items = api(f"/releases/{draft['id']}/assets?per_page=100")
    seen = set()
    for item in items:
        name = item["name"]
        require(name in assets and name not in seen and item["state"] == "uploaded" and
                item["size"] == len(assets[name]) and item["digest"] == "sha256:" + digest(assets[name]),
                "unknown, duplicate, incomplete or changed asset " + name)
        seen.add(name)
    require(not complete or seen == assets.keys(), "incomplete release")
    return assets.keys() - seen


def release(mode, tag, sha, notes, assets, draft_id):
    metadata = {"tag_name": tag, "target_commitish": sha, "name": "Octact " + tag,
                "body": notes, "draft": True, "prerelease": False}
    gate(sha, tag, True)
    draft = matching_draft(tag)
    if mode == "draft" and draft is None:
        draft = api("/releases", "POST", metadata)
    require(draft is not None, "draft required")
    rid = draft["id"]
    path = f"/releases/{rid}"
    if mode == "draft":
        for name in sorted(validate(draft, metadata, assets, False)):
            api(path + "/assets?name=" + name, "POST", assets[name])
        validate(api(path), metadata, assets, True)
        print("Verified draft", rid)
        return
    require(mode == "publish" and draft_id == str(rid), "wrong draft ID")
    validate(draft, metadata, assets, True)
    # Recheck live state after any approval wait. Never change or replace an asset.
    gate(sha, tag, True)
    validate(api(path), metadata, assets, True)
    api(path, "PATCH", {"draft": False, "make_latest": "true"})
    published = api(path)
    validate(published, {**metadata, "draft": False, "immutable": True}, assets, True)
    ref = api("/git/ref/tags/" + tag)["object"]
    require(ref["type"] == "commit" and ref["sha"] == sha, "published tag mismatch")
    print("Published and verified", published["html_url"])


def main():
    env = os.environ
    authorize(env)
    sha, tag, mode = env["GITHUB_SHA"], env["TAG"], env["MODE"]
    notes = checked_notes(tag, sha)
    if env["PHASE"] == "check":
        gate(sha, tag, False)
        print(notes)
        return
    require(env["PHASE"] == "release" and mode in ("draft", "publish"), "invalid phase")
    previous = plan()[0]
    if previous:
        last = api("/releases/tags/" + previous)
        require(last["immutable"] is True and not last["prerelease"] and not last["draft"],
                "previous stable release required")
    assets = check_assets(Path(env["RUNNER_TEMP"]) / "portable", tag)
    require(digest(assets["SHA256SUMS"]) == env["EXPECTED_SUMS"], "artifact changed after build")
    release(mode, tag, sha, notes, assets, env["DRAFT_ID"])


if __name__ == "__main__":
    main()
