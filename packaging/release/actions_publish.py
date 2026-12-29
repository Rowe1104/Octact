"""Actions-only promotion of one completed release.yml attempt from protected main."""
import argparse
import http.client
import json
import os
from pathlib import Path
import time
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, build_opener

import publish as p
from version import REPO, STABLE, planned_notes, require

WORKFLOW = ".github/workflows/publish.yml"


def bot(user):
    return user["login"] == "github-actions[bot]" and user["id"] == 41898282


def source(env, event):
    sha = env["GITHUB_SHA"]
    require(env["GITHUB_ACTIONS"] == "true" and env["GITHUB_EVENT_NAME"] == "workflow_run"
            and event["action"] == "completed" and env["GITHUB_REPOSITORY"] == REPO
            and env["GITHUB_REPOSITORY_ID"] == str(p.REPO_ID)
            and env["GITHUB_REF"] == "refs/heads/main" and env["GITHUB_REF_PROTECTED"] == "true"
            and env["GITHUB_WORKFLOW_REF"] == f"{REPO}/{WORKFLOW}@refs/heads/main"
            and env["GITHUB_WORKFLOW_SHA"] == sha and env["GITHUB_TRIGGERING_ACTOR"] == p.OWNER
            and env["GITHUB_ACTOR_ID"] == str(p.OWNER_ID)
            and not env.get("GH_DEBUG") and not env.get("GITHUB_TOKEN")
            and env.get("GH_HOST", "github.com") == "github.com", "untrusted publisher")
    run = event["workflow_run"]
    tag = run["head_branch"]
    require(STABLE.fullmatch(tag) and p.owner(run["actor"]) and p.owner(run["triggering_actor"]),
            "untrusted tag actor")
    p.trusted_run(run, sha, p.WORKFLOW, "push", tag)
    rid, attempt = run["id"], run["run_attempt"]
    require(type(rid) is int and type(attempt) is int and rid > 0 and attempt > 0, "invalid run")
    listing = p.api(f"/actions/runs/{rid}/artifacts?per_page=100")
    items = listing["artifacts"]
    prefix = f"release-{rid}-{attempt}-"
    matches = [item for item in items if item["name"].startswith(prefix)]
    require(len(items) == listing["total_count"] and len(matches) == 1, "ambiguous release artifacts")
    candidate = p.Candidate(tag, sha, rid, attempt, matches[0]["name"].split("-")[-1])
    require(matches[0]["name"] == candidate.name, "wrong candidate binding")
    return candidate


def check_attempt(candidate):
    result = p.api(f"/actions/runs/{candidate.run}/attempts/{candidate.attempt}/jobs?per_page=100")
    jobs = result["jobs"]
    expected = p.CHECKS | {"plan", "collect"}
    require(len(jobs) == result["total_count"] == len(expected) and {j["name"] for j in jobs} == expected
            and all(j["run_id"] == candidate.run and j["run_attempt"] == candidate.attempt
                    and j["head_sha"] == candidate.sha and j["conclusion"] == "success" for j in jobs),
            "require all candidate jobs from one successful attempt")


def gate(candidate):
    repo = p.api("")
    require(repo["id"] == p.REPO_ID and repo["full_name"] == REPO and p.owner(repo["owner"])
            and repo["default_branch"] == "main" and repo["visibility"] == "public", "wrong repository")
    artifact = candidate.artifact()
    check_attempt(candidate)
    p.main_ci(candidate.sha)
    p.check_ref(candidate.tag, candidate.sha)
    published, existing = p.history(candidate.tag)
    notes = planned_notes(candidate.tag, candidate.sha, published)
    return artifact, existing, notes


class PublicRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        url = urlsplit(newurl)
        require(url.scheme == "https" and url.netloc in ("github.com", "release-assets.githubusercontent.com"),
                "unexpected download redirect")
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def anonymous(url, limit):
    # No API credentials, cookies or signed URLs in diagnostics. Retry reads only.
    for delay in (0, 2, 5, 10, 20):
        time.sleep(delay)
        try:
            with build_opener(PublicRedirect).open(url, timeout=120) as response:
                require(response.status == 200, "unexpected public response")
                data = response.read(limit + 1)
                require(len(data) <= limit, "oversized public response")
                return data
        except HTTPError as exc:
            if exc.code not in (404, 429, 500, 502, 503, 504):
                break
        except (OSError, http.client.HTTPException):
            continue
    raise ValueError("public download unavailable, verify remote state") from None


def public_downloads(candidate, rid, metadata, assets):
    base = f"https://api.github.com/repos/{REPO}/releases"
    for suffix in ("tags/" + candidate.tag, "latest"):
        release = json.loads(anonymous(f"{base}/{suffix}", 2 << 20), object_pairs_hook=p.unique)
        require(release["id"] == rid and bot(release["author"])
                and all(release.get(k) == v for k, v in {**metadata, "draft": False, "immutable": True}.items()),
                "wrong public release or Latest")
        rows = release["assets"]
        require(len(rows) == len(assets) and {row["name"] for row in rows} == assets.keys(),
                "incomplete public asset list")
        for row in rows:
            name = row["name"]
            url = f"https://github.com/{REPO}/releases/download/{candidate.tag}/{name}"
            require(row["browser_download_url"] == url and row["state"] == "uploaded"
                    and row["size"] == len(assets[name]) and row["digest"] == "sha256:" + p.digest(assets[name]),
                    "public asset mismatch")
            if suffix == "latest":
                require(anonymous(url, len(assets[name])) == assets[name], "public bytes changed: " + name)
    p.check_ref(candidate.tag, candidate.sha)
    print("Verified immutable Latest and all anonymous downloads", candidate.name)


def promote(mode, env, event):
    candidate = source(env, event)
    artifact, existing, notes = gate(candidate)
    binding = f"{artifact[0]}:{artifact[1]}"
    if mode == "verify":
        candidate.download(artifact)
        with open(env["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            print("artifact=" + binding, file=output)
        return

    require(mode == "publish" and env["VERIFIED_ARTIFACT"] == binding, "unverified artifact")
    # This job checks the immutable ZIP digest before opening it. Only the
    # read-only job inspects nested archives, binaries and installer formats.
    assets = candidate.download(artifact, inspect_payload=False)
    metadata = p.release_metadata(candidate, artifact, notes)

    def recheck():
        current, row, text = gate(candidate)
        require(notes == text and (row is None or row["draft"] is True), "release changed")
        return current, row["id"] if row else None

    rid = existing["id"] if existing else None
    if existing and existing["draft"] is False:
        # Lost PATCH response or failed postflight. Never PATCH a public release.
        p.verify_publication(candidate, rid, metadata, assets, bot)
    else:
        rid = p.complete_draft("draft", rid, metadata, assets, recheck, artifact, bot)
        p.publish_draft(candidate, rid, metadata, assets, bot)
    public_downloads(candidate, rid, metadata, assets)
    with open(env["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as summary:
        print(f"[{candidate.tag}](https://github.com/{REPO}/releases/tag/{candidate.tag})"
              f" · immutable Latest · {len(assets)} downloads verified\n\n"
              f"Source `{candidate.sha}`, run {candidate.run}, attempt {candidate.attempt}, release {rid}\n\n"
              f"Artifact `{binding}`\n\nSHA256SUMS `{candidate.checksum}`", file=summary)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["verify", "publish"])
    args = parser.parse_args()
    p.actions_token = os.environ.pop("GH_TOKEN")
    require(p.actions_token, "missing Actions token")
    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_bytes(), object_pairs_hook=p.unique)
    promote(args.mode, os.environ, event)
