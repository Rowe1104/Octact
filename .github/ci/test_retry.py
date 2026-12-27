"""Only simulated API responses. Never use credentials or start a real run."""
from copy import deepcopy
import unittest
from unittest.mock import patch

import retry


class GitHub:
    def __init__(self, event="pull_request", two=False):
        self.posts = []
        self.path = "/actions/runs/9"
        repo = dict(id=retry.REPO_ID, full_name=retry.REPO)
        filename, name = retry.SOURCES[event]
        self.workflow = dict(id=21, path=".github/workflows/" + filename, name=name, state="active")
        actor = dict(id=57236132)
        sha = "a" * 40
        base = "b" * 40 if event == "pull_request" else sha
        self.pr = dict(number=1, state="open", base=dict(repo=repo, ref="main", sha=base),
                       head=dict(repo=repo, ref="topic", sha=sha))
        self.run = dict(id=9, workflow_id=21, check_suite_id=42, event=event, name=name,
                        status="completed", conclusion="failure", path=self.workflow["path"],
                        actor=actor, triggering_actor=actor, head_sha=sha, updated_at="now",
                        head_branch="topic" if event == "pull_request" else "main",
                        repository=repo, head_repository=repo, pull_requests=[deepcopy(self.pr)], run_attempt=1)
        self.main = dict(protected=True, commit=dict(sha=base))
        self.latest = dict(workflow_runs=[dict(id=9)])
        self.responses = {
            self.path: self.run, self.path + "/attempts/1": deepcopy(self.run), "/branches/main": self.main, "/pulls/1": self.pr,
            "/actions/workflows/" + filename: self.workflow,
            f"/actions/workflows/21/runs?event={event}&head_sha={sha}&per_page=1": self.latest,
            "/contents/.github/workflows/pr.yml?ref=" + sha: dict(sha="same"),
            "/contents/.github/workflows/pr.yml?ref=" + base: dict(sha="same"),
        }
        labels = retry.expected(event)
        self.jobs = []
        for jid, (job_name, label) in enumerate(labels.items(), 100):
            job = dict(name=job_name, labels=[label], id=jid, run_id=9, head_sha=sha, run_attempt=1,
                       status="completed", conclusion="skipped" if job_name == "collect" else "success")
            self.jobs.append(job)
            if label == "macos-15" or (two and label == "macos-15-intel"):
                job.update(conclusion="cancelled", steps=[], runner_id=0, runner_group_id=0,
                           runner_name="", runner_group_name="", check_run_url=f"{retry.API}/check-runs/{jid}")
                self.check = dict(id=jid, name=job_name, app=dict(id=15368), status="completed",
                                  head_sha=sha, check_suite=dict(id=42), conclusion="cancelled",
                                  output=dict(annotations_count=2))
                self.notes = [dict(path=".github", title="", annotation_level=level, message=msg)
                              for level, msg in (("failure", retry.UNASSIGNED), ("notice", retry.CAPACITY))]
                self.responses[f"/check-runs/{jid}"] = self.check
                self.responses[f"/check-runs/{jid}/annotations?per_page=100"] = self.notes
        self.responses[self.path + "/attempts/1/jobs?per_page=100"] = dict(jobs=self.jobs, total_count=len(labels))

    def __call__(self, path, method="GET"):
        if method == "POST":
            self.posts.append(path)
            self.run["status"] = "queued"
        else:
            return deepcopy(self.responses[path])

    def recover(self):
        retry.recover(deepcopy(self.run), self)


class Recovery(unittest.TestCase):
    def test_only_job_once_even_on_redelivery(self):
        for event in retry.SOURCES:
            api = GitHub(event)
            initial = deepcopy(api.run)
            api.recover()
            with self.assertRaises(retry.Skip):
                retry.recover(initial, api)
            self.assertEqual(api.posts, [f"/actions/jobs/{api.jobs[-1]['id']}/rerun"])

    def test_two_unassigned_require_separate_completed_attempts(self):
        api = GitHub(two=True)
        api.recover()
        api.run.update(status="completed", run_attempt=2,
                       triggering_actor=dict(id=41898282, login="github-actions[bot]"))
        second = dict(api.jobs[-2], run_attempt=2, id=222, conclusion="success")
        api.responses[api.path + "/attempts/2/jobs?per_page=100"] = dict(jobs=[second], total_count=1)
        api.recover()
        api.run.update(status="completed", run_attempt=3)
        with self.assertRaises(retry.Skip):
            api.recover()
        self.assertEqual(api.posts, [f"/actions/jobs/{j['id']}/rerun" for j in api.jobs[-2:]])

    def test_fail_closed(self):
        for change in (
            lambda a: a.run.update(status="queued"), lambda a: a.run.update(conclusion="cancelled"),
            lambda a: a.run.update(event="release"), lambda a: a.run.update(path="other.yml"),
            lambda a: a.workflow.update(id=99), lambda a: a.workflow.update(state="disabled_manually"),
            lambda a: a.run.update(run_attempt=2), lambda a: a.run["repository"].update(id=12),
            lambda a: a.pr.update(state="closed"), lambda a: a.pr["head"].update(sha="new"),
            lambda a: a.run.update(pull_requests=[]), lambda a: a.main.update(protected=False),
            lambda a: a.latest["workflow_runs"][0].update(id=10),
            lambda a: a.responses["/contents/.github/workflows/pr.yml?ref=" + "a" * 40].update(sha="new"),
            lambda a: a.responses[a.path + "/attempts/1"].update(head_sha="other"),
            lambda a: a.responses[a.path + "/attempts/1"].update(conclusion="cancelled"),
            lambda a: a.jobs.pop(0), lambda a: a.jobs[0].update(conclusion="failure"),
            lambda a: a.jobs[-1].update(conclusion="failure"), lambda a: a.jobs[-1].update(run_id=99),
            lambda a: a.jobs[-1].update(status="in_progress"), lambda a: a.jobs[-1].update(runner_id=1),
            lambda a: a.jobs[-1].update(steps=[{}]), lambda a: a.jobs[-1].update(labels=["self-hosted"]),
            lambda a: a.jobs[-1].update(runner_group_name="other"), lambda a: a.jobs[-1].update(run_attempt=2),
            lambda a: a.check["app"].update(id=1), lambda a: a.check["check_suite"].update(id=1),
            lambda a: a.check.update(head_sha="stale"), lambda a: a.notes.pop(),
            lambda a: a.notes[0].update(message="Manually cancelled"), lambda a: a.notes[0].update(path="x"),
            lambda a: a.notes[0].update(message=retry.UNASSIGNED + " extra"),
            lambda a: a.notes[1].update(message="Concurrency cancellation"),
        ):
            api = GitHub()
            change(api)
            with self.subTest(line=change.__code__.co_firstlineno), self.assertRaises(retry.Skip):
                api.recover()
            self.assertEqual(api.posts, [])

    def test_main_and_owner(self):
        for event in ("workflow_dispatch", "push"):
            api = GitHub(event)
            api.main["commit"]["sha"] = "stale"
            with self.assertRaises(retry.Skip):
                api.recover()
        api = GitHub("workflow_dispatch")
        api.run["actor"]["id"] = 123
        with self.assertRaises(retry.Skip):
            api.recover()

    def test_race_before_post(self):
        api = GitHub()

        def request(path, method="GET"):
            if path == "/branches/main":
                api.run["run_attempt"] += 1
            return api(path, method)

        with self.assertRaises(retry.Skip):
            retry.recover(deepcopy(api.run), request)
        self.assertEqual(api.posts, [])

    def test_api_only_accepts_created_and_does_not_follow_redirects(self):
        with patch.dict("os.environ", GH_TOKEN="fake"), patch("retry.build_opener") as opener:
            response = opener.return_value.open.return_value.__enter__.return_value
            response.status = 201
            retry.api("/actions/jobs/1/rerun", "POST")
            self.assertIsInstance(opener.call_args.args[0], retry.NoRedirect)
            for status in (200, 302, 403, 409):
                response.status = status
                with self.assertRaises(RuntimeError):
                    retry.api("/actions/jobs/1/rerun", "POST")
