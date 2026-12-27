"""Privileged workflow_run handler. Only GitHub metadata, never PR code or artifacts."""
import json
import os
import re
import time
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


def verify_job(get, run, job, *, carried=False):
    jid = number(job["id"])
    empty_ids = (0, None) if carried else (0,)
    empty_names = ("", None) if carried else ("",)
    require(job["conclusion"] == "cancelled" and job["steps"] == [] and
            job["runner_id"] in empty_ids and job["runner_group_id"] in empty_ids and
            job["runner_name"] in empty_names and job["runner_group_name"] in empty_names and
            job["check_run_url"] == f"{API}/check-runs/{jid}", "not an unassigned job")
    check = get(f"/check-runs/{jid}")
    require(check["id"] == jid and check["name"] == job["name"] and check["app"]["id"] == 15368 and
            check["check_suite"]["id"] == run["check_suite_id"] and check["head_sha"] == run["head_sha"] and
            check["status"] == "completed" and check["conclusion"] == "cancelled", "unrelated check")
    notes = get(f"/check-runs/{jid}/annotations?per_page=100")
    # A copied check may have no annotations. Only accept that after proving
    # the original scheduler failure and an exact pre-retry execution interval.
    if carried and notes == [] and check["output"]["annotations_count"] == 0:
        return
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


def next_target(request, run, original, pending, labels, sleep):
    """Wait only after our own 201. A later workflow_run event is never authority."""
    path = f"/actions/runs/{run['id']}"
    for _ in range(40):
        sleep(30)
        current = request(path)
        require(current["run_attempt"] in (1, 2), "another retry already started")
        if current["run_attempt"] == 2 and current["status"] == "completed":
            break
    else:
        raise Skip("second attempt not confirmed within 20 minutes; inspect both jobs manually")
    require(current["conclusion"] == "failure" and
            current["triggering_actor"]["id"] == 41898282 and
            current["triggering_actor"]["login"] == "github-actions[bot]" and
            all(current[k] == run[k] for k in ("id", "head_sha", "head_branch", "event", "path",
                                               "workflow_id", "check_suite_id")) and
            all(official(current[k]) for k in ("repository", "head_repository")),
            "not the expected automated attempt")
    # GitHub assigns fresh IDs to *every* job. Carried siblings retain their
    # original execution times, but not created_at or necessarily runner_group_id.
    jobs = attempt_jobs(request, current, 2, labels)
    require({j["id"] for j in jobs}.isdisjoint(j["id"] for j in original.values()), "reused job ID")
    first, remaining = (job["name"] for job in pending)
    by_name = {job["name"]: job for job in jobs}
    for name, before in original.items():
        job = by_name[name]
        if name == first:
            require(job["conclusion"] == "success" and job["steps"] and number(job["runner_id"]) and
                    job["started_at"] >= current["run_started_at"], "first retry did not pass")
        elif name == "collect":
            require(job["conclusion"] == "skipped", "unexpected collection")
        else:
            require(all(job[k] == before[k] for k in ("conclusion", "started_at", "completed_at", "steps"))
                    and job["started_at"] <= job["completed_at"] < current["run_started_at"],
                    "sibling was not carried forward")
            if name == remaining:
                verify_job(request, current, job, carried=True)
            else:
                require(job["runner_id"] == before["runner_id"], "changed sibling runner")
    return current, number(by_name[remaining]["id"])


def submit(request, run, target):
    verify_head(request, run)
    current = request(f"/actions/runs/{run['id']}")
    require(all(current[k] == run[k] for k in ("id", "workflow_id", "head_sha", "run_attempt",
                                               "status", "conclusion", "updated_at")), "run changed")
    request(f"/actions/jobs/{target}/rerun", "POST")
    print(f"Requested job {target} in run {run['id']}. Acceptance is not a test result.")


def recover(event, request=api, sleep=time.sleep):
    rid = number(event["id"])
    path = f"/actions/runs/{rid}"
    run = request(path)
    require(run["event"] in SOURCES and run["run_attempt"] == 1 and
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
    require(run["triggering_actor"]["id"] == run["actor"]["id"], "unexpected initiator")
    labels = expected(run["event"])
    jobs = attempt_jobs(request, run, 1, labels)
    pending = []
    for job in jobs:
        if job["name"] == "collect":
            require(job["conclusion"] == "skipped", "unexpected collector")
        elif job["conclusion"] != "success":
            require(labels[job["name"]].startswith("macos-"), "other failure or cancellation")
            verify_job(request, run, job)
            pending.append(job)
    require(pending, "nothing left to recover")
    pending.sort(key=lambda j: j["id"])
    if run["event"] == "workflow_dispatch":
        print("::warning::Candidate verification only. No release. The owner must authorize a fresh full run.")
    submit(request, run, pending[0]["id"])
    if len(pending) == 2:
        current, target = next_target(request, run, {j["name"]: j for j in jobs}, pending, labels, sleep)
        submit(request, current, target)


if __name__ == "__main__":
    payload = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_bytes())
    try:
        recover(payload["workflow_run"])
    except Skip as reason:
        print("No further request:", reason)
