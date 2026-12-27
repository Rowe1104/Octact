"""Privileged workflow_run handler. Only GitHub metadata, never PR code or artifacts."""
import json
import os
import re
from pathlib import Path
from urllib.request import build_opener, HTTPRedirectHandler, Request

REPO = "Rowe1104/Octact"
REPO_ID = 1512214849
API = f"https://api.github.com/repos/{REPO}"
SOURCES = {
    "pull_request": ("pr.yml", "Octact PR"),
    "push": ("ci.yml", "Octact CI"),
    "workflow_dispatch": ("release.yml", "Octact portable candidate"),
}
UNASSIGNED = "The job was not acquired by Runner of type hosted even after multiple attempts"
CAPACITY = "Due to capacity constraints, jobs targeting macOS arm64 runners may experience longer queue times."
TARGETS = [
    ("windows-2025", "windows", "amd64"), ("windows-11-arm", "windows", "arm64"),
    ("ubuntu-24.04", "linux", "amd64"), ("ubuntu-24.04-arm", "linux", "arm64"),
    ("macos-15-intel", "darwin", "amd64"), ("macos-15", "darwin", "arm64"),
]


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def api(path, method="GET"):
    request = Request(API + path, method=method, headers={
        "Authorization": "Bearer " + os.environ["GH_TOKEN"],
        "Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28",
    })
    with build_opener(NoRedirect()).open(request, timeout=20) as response:
        if method == "GET" and response.status == 200:
            return json.load(response)
        if method != "POST" or response.status != 201:
            raise RuntimeError("unexpected GitHub response; inspect before any manual retry")


class Skip(Exception):
    pass


def require(condition, reason):
    if not condition:
        raise Skip(reason)


def number(value):
    require(type(value) is int and value > 0, "missing numeric ID")
    return value


def official(repo):
    return repo["id"] == REPO_ID and repo["full_name"] == REPO


def expected(event):
    jobs = {"checks": "ubuntu-24.04"}
    if event == "pull_request":
        jobs["classify"] = "ubuntu-24.04"
    candidate = event == "workflow_dispatch"
    if candidate:
        jobs = dict.fromkeys(["plan", "build", "collect"], "ubuntu-24.04")
    for label, system, arch in TARGETS:
        if candidate:
            if label == "windows-11-arm":
                continue
            ext = "zip" if system == "windows" else "tar.gz"
            name = f"desktop ({label}, {system}, {arch}, {ext})"
        else:
            name = f"native ({label}, {system}, {arch})"
        jobs[name] = label
    return jobs


def verify_head(get, run):
    sha = run["head_sha"]
    branch = get("/branches/main")
    require(branch["protected"] is True, "unprotected main")
    main = branch["commit"]["sha"]
    if run["event"] == "pull_request":
        require(len(run["pull_requests"]) == 1, "ambiguous PR")
        ref = run["pull_requests"][0]
        pr = get(f"/pulls/{number(ref['number'])}")
        require(pr["state"] == "open" and official(pr["base"]["repo"]) and official(pr["head"]["repo"])
                and pr["base"]["ref"] == "main" and pr["base"]["sha"] == main == ref["base"]["sha"]
                and pr["head"]["ref"] == run["head_branch"] and pr["head"]["sha"] == sha == ref["head"]["sha"],
                "closed, external or outdated PR")
        # A PR may replace an entire workflow while retaining its name and workflow_id.
        path = "/contents/.github/workflows/pr.yml?ref="
        require(get(path + sha)["sha"] == get(path + main)["sha"], "modified PR workflow")
    else:
        require(run["head_branch"] == "main" and main == sha, "outdated or non-main run")
    query = f"/actions/workflows/{run['workflow_id']}/runs?event={run['event']}&head_sha={sha}&per_page=1"
    latest = get(query)["workflow_runs"]
    require(len(latest) == 1 and latest[0]["id"] == run["id"], "superseded run")


def verify_job(get, run, job):
    jid = number(job["id"])
    require(job["conclusion"] == "cancelled" and job["steps"] == [] and
            job["runner_id"] == job["runner_group_id"] == 0 and
            job["runner_name"] == job["runner_group_name"] == "" and
            job["check_run_url"] == f"{API}/check-runs/{jid}", "not an unassigned job")
    check = get(f"/check-runs/{jid}")
    require(check["id"] == jid and check["name"] == job["name"] and check["app"]["id"] == 15368 and
            check["check_suite"]["id"] == run["check_suite_id"] and check["head_sha"] == run["head_sha"] and
            check["status"] == "completed" and check["conclusion"] == "cancelled", "unrelated check")
    notes = get(f"/check-runs/{jid}/annotations?per_page=100")
    require(1 <= len(notes) == check["output"]["annotations_count"] <= 2 and
            all(n["path"] == ".github" and n["title"] == "" for n in notes) and
            sorted((n["annotation_level"], n["message"]) for n in notes) in (
                [("failure", UNASSIGNED)], [("failure", UNASSIGNED), ("notice", CAPACITY)]),
            "missing or conflicting scheduler evidence")


def attempt_jobs(get, run, attempt, labels):
    result = get(f"/actions/runs/{run['id']}/attempts/{attempt}/jobs?per_page=100")
    jobs = result["jobs"]
    require(len(jobs) == result["total_count"] == len(labels) and
            {j["name"] for j in jobs} == set(labels) and len({j["id"] for j in jobs}) == len(jobs),
            "incomplete or unexpected matrix")
    for job in jobs:
        require(job["run_id"] == run["id"] and job["run_attempt"] == attempt and
                job["head_sha"] == run["head_sha"] and job["status"] == "completed" and
                job["labels"] == [labels[job["name"]]], "unrelated or unfinished job")
    return jobs


def recover(event, request=api):
    rid = number(event["id"])
    path = f"/actions/runs/{rid}"
    run = request(path)
    require(run["event"] in SOURCES and run["run_attempt"] in (1, 2) and
            run["status"] == "completed" and run["conclusion"] == "failure" and
            all(run[k] == event[k] for k in ("id", "workflow_id", "head_sha", "event", "run_attempt",
                                            "status", "conclusion", "check_suite_id")) and
            all(official(run[k]) for k in ("repository", "head_repository")) and
            re.fullmatch("[a-f0-9]{40}", run["head_sha"]), "wrong source, cancelled or stale event")
    filename, name = SOURCES[run["event"]]
    workflow = request("/actions/workflows/" + filename)
    require(workflow["state"] == "active" and workflow["id"] == number(run["workflow_id"]) and
            workflow["path"] == run["path"] == ".github/workflows/" + filename and
            workflow["name"] == run["name"] == name, "unrecognized workflow")
    original = request(path + "/attempts/1")
    require(original["run_attempt"] == 1 and original["status"] == "completed" and
            original["conclusion"] == "failure" and original["triggering_actor"]["id"] == run["actor"]["id"] and
            all(original[k] == run[k] for k in ("id", "workflow_id", "event", "head_sha", "head_branch",
                                                "path", "check_suite_id")), "wrong original attempt")
    if run["event"] == "workflow_dispatch":
        require(run["actor"]["id"] == 57236132, "not an owner candidate")
    attempt = run["run_attempt"]
    if attempt == 1:
        require(run["triggering_actor"]["id"] == run["actor"]["id"], "unexpected initiator")
    else:
        require(run["triggering_actor"]["id"] == 41898282 and
                run["triggering_actor"]["login"] == "github-actions[bot]", "manual rerun")
    labels = expected(run["event"])
    pending = []
    for job in attempt_jobs(request, run, 1, labels):
        if job["name"] == "collect":
            require(job["conclusion"] == "skipped", "unexpected collector")
        elif job["conclusion"] != "success":
            require(labels[job["name"]].startswith("macos-"), "other failure or cancellation")
            verify_job(request, run, job)
            pending.append(job)
    # GitHub serializes attempts. Never fire two POSTs into one completed run.
    pending.sort(key=lambda j: j["id"])
    require(len(pending) >= attempt, "nothing left to recover")
    if attempt == 2:
        first = pending[0]["name"]
        retried = {first: labels[first]}
        if "collect" in labels:
            retried["collect"] = labels["collect"]
        for job in attempt_jobs(request, run, 2, retried):
            require(job["conclusion"] == ("success" if job["name"] == first else "skipped"),
                    "previous retry failed")
    target = pending[attempt - 1]["id"]
    verify_head(request, run)
    current = request(path)
    require(all(current[k] == run[k] for k in ("id", "workflow_id", "head_sha", "run_attempt",
                                               "status", "conclusion", "updated_at")), "run changed")
    request(f"/actions/jobs/{target}/rerun", "POST")
    print(f"Requested job {target} in run {rid}. Acceptance is not a test result.")


if __name__ == "__main__":
    payload = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_bytes())
    try:
        recover(payload["workflow_run"])
    except Skip as reason:
        print("No retry:", reason)
