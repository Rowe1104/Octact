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
                       status="completed", started_at="2026-01-01T10:00:01Z", completed_at="2026-01-01T10:15:01Z",
                       steps=[dict(name="Set up job", conclusion="success")], runner_id=jid+500,
                       conclusion="skipped" if job_name == "collect" else "success")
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

    def complete_first(self, seconds):
        # A single-job rerun returns a full attempt. Only the retried job
        # gets new execution times. No second workflow_run delivery is simulated.
        assert seconds == 30
        self.run.update(status="completed", run_attempt=2, run_started_at="2026-01-01T10:16:00Z",
                        triggering_actor=dict(id=41898282, login="github-actions[bot]"))
        self.second = [dict(j, id=j["id"] + 1000, run_attempt=2, runner_group_id=None,
                            created_at="2026-01-01T10:16:01Z") for j in deepcopy(self.jobs)]
        self.second[-2].update(conclusion="success", steps=[dict(name="Set up job", conclusion="success")],
                               started_at="2026-01-01T10:16:02Z", completed_at="2026-01-01T10:18:00Z",
                               runner_id=1234)
        target = self.second[-1]
        jid = target["id"]
        target["check_run_url"] = f"{retry.API}/check-runs/{jid}"
        self.new_check = dict(self.check, id=jid, output=dict(annotations_count=0))
        self.responses[f"/check-runs/{jid}"] = self.new_check
        self.responses[f"/check-runs/{jid}/annotations?per_page=100"] = []
        self.responses[self.path + "/attempts/2/jobs?per_page=100"] = dict(
            jobs=list(reversed(self.second)), total_count=len(self.second))

    def recover(self, wait=None):
        retry.recover(deepcopy(self.run), self, wait or self.complete_first)


class Recovery(unittest.TestCase):
    def setUp(self):
        output = patch("retry.print")
        output.start()
        self.addCleanup(output.stop)

    def test_only_job_once_even_on_redelivery(self):
        for event in retry.SOURCES:
            api = GitHub(event)
            initial = deepcopy(api.run)
            api.recover()
            with self.assertRaises(retry.Skip):
                retry.recover(initial, api)
            self.assertEqual(api.posts, [f"/actions/jobs/{api.jobs[-1]['id']}/rerun"])

    def test_two_unassigned_without_second_event(self):
        for event in retry.SOURCES:
            api = GitHub(event, two=True)
            api.recover()
            self.assertEqual(len(api.second), 7 if event == "push" else 8)
            with self.assertRaises(retry.Skip):
                api.recover()
            self.assertEqual(api.posts, [f"/actions/jobs/{j['id']}/rerun"
                                         for j in (api.jobs[-2], api.second[-1])])

    def test_no_second_request_on_timeout_or_interference(self):
        for change in (
            lambda a: a.run.update(triggering_actor=a.run["actor"]),
            lambda a: a.run.update(run_attempt=3), lambda a: a.run.update(conclusion="cancelled"),
            lambda a: a.run.update(conclusion="success"), lambda a: a.pr.update(state="closed"),
            lambda a: a.pr["head"].update(sha="changed"),
            lambda a: a.responses[a.path + "/attempts/2/jobs?per_page=100"]["jobs"].pop(),
            lambda a: a.second[0].update(conclusion="failure"), lambda a: a.second[0].update(steps=[]),
            lambda a: a.second[-2].update(conclusion="cancelled"), lambda a: a.second[-2].update(runner_id=0),
            lambda a: a.second[-1].update(conclusion="success"), lambda a: a.second[-1].update(run_attempt=1),
            lambda a: a.second[-1].update(id=a.jobs[-1]["id"]), lambda a: a.second[-1].update(steps=[{}]),
            lambda a: a.second[-1].update(started_at="2026-01-01T10:16:03Z"),
            lambda a: a.second[-1].update(runner_name="assigned"),
            lambda a: a.new_check.update(id=404), lambda a: a.new_check.update(conclusion="success"),
            lambda a: a.new_check.update(output=dict(annotations_count=1)),
        ):
            api = GitHub(two=True)

            def wait(seconds):
                api.complete_first(seconds)
                change(api)

            with self.subTest(line=change.__code__.co_firstlineno), self.assertRaises(retry.Skip):
                api.recover(wait)
            self.assertEqual(len(api.posts), 1)
        api = GitHub(two=True)
        ticks = []
        with self.assertRaisesRegex(retry.Skip, "20 minutes"):
            api.recover(ticks.append)
        self.assertEqual(sum(ticks), 1200)
        self.assertEqual(len(api.posts), 1)

    def test_current_annotation_conflict_overrides_original_proof(self):
        api = GitHub(two=True)

        def wait(seconds):
            api.complete_first(seconds)
            jid = api.second[-1]["id"]
            api.new_check["output"]["annotations_count"] = 1
            api.responses[f"/check-runs/{jid}/annotations?per_page=100"] = [
                dict(path=".github", title="", annotation_level="failure", message="Cancelled by user")]

        with self.assertRaisesRegex(retry.Skip, "conflicting"):
            api.recover(wait)
        self.assertEqual(len(api.posts), 1)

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
