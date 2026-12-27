"""No network, real project tags, credentials or release writes."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import bundle
import publish
import version


class Scratch(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(tmp.name)


class Versions(Scratch):
    def setUp(self):
        super().setUp()
        version.git("init", "-q", "-b", "main")
        version.git("config", "user.email", "tests@example.invalid")
        version.git("config", "user.name", "Release tests")
        version.git("config", "core.autocrlf", "false")
        version.git("config", "commit.gpgsign", "false")
        version.git("config", "tag.gpgsign", "false")
        version.LOG.write_bytes((version.HEADER + "## v0.1.0\n\n首次发布\n").encode())
        self.commit("chore: initial")

    def commit(self, message):
        version.git("add", ".")
        version.git("commit", "-q", "--allow-empty", "-m", message)

    def test_first_and_no_release(self):
        version.git("tag", "v3.0.0-rc.1")
        self.assertEqual(version.plan(), (None, "v0.1.0", []))
        sha = version.git("rev-parse", "HEAD")
        self.assertIn(sha, version.checked_notes("v0.1.0", sha))
        with self.assertRaises(ValueError):
            version.checked_notes("v0.2.0", sha)
        with self.assertRaises(ValueError):
            version.checked_notes("v0.1.0", "0" * 40)
        version.git("tag", "v0.1.0")
        self.assertEqual(version.plan()[1], None)
        self.commit("docs: release process")
        self.assertEqual(version.plan()[1], None)
        Path("untracked").touch()
        with self.assertRaises(ValueError):
            version.clean(version.git("rev-parse", "HEAD"))

    def test_levels_and_history(self):
        version.git("tag", "v0.1.0")
        self.commit("fix(net): timeout")
        version.git("tag", "v1.0.0-beta.3")
        version.git("tag", "desktop-v9.0.0")
        version.git("tag", "v01.2.3")
        self.assertEqual(version.plan()[1], "v0.1.1")
        self.commit("feat(cli): version")
        self.assertEqual(version.plan()[1], "v0.2.0")
        self.commit("refactor(core)!: incompatible")
        self.assertEqual(version.plan()[1], "v1.0.0")
        for token in ["BREAKING CHANGE", "BREAKING-CHANGE"]:
            self.assertEqual(version.bump(f"fix: x\n\n{token}: y"), 3)
        self.assertEqual(version.bump("feat!: remove"), 3)
        self.assertEqual(version.bump("docs: feat: example"), 0)
        self.assertEqual(version.bump("perf: less work"), 1)
        version.changelog(*version.plan(), write=True)
        saved = version.LOG.read_bytes()
        version.changelog(*version.plan(), write=True)
        self.assertEqual(saved, version.LOG.read_bytes())
        self.commit("chore(release): v1.0.0")
        version.checked_notes("v1.0.0", version.git("rev-parse", "HEAD"))
        version.git("tag", "v1.0.0")
        self.commit("fix: new patch")
        self.assertEqual(version.plan()[:2], ("v1.0.0", "v1.0.1"))
        with self.assertRaises(ValueError):
            version.changelog(*version.plan())
        version.changelog(*version.plan(), write=True)
        self.assertEqual(version.LOG.read_bytes().count(b"## v1.0.0\n"), 1)
        self.commit("fix: stale draft")
        with self.assertRaises(ValueError):
            version.changelog(*version.plan())
        version.LOG.write_bytes(version.LOG.read_bytes().replace(b"timeout", b"edited"))
        with self.assertRaises(ValueError):
            version.changelog(*version.plan(), write=True)

    def test_shallow(self):
        self.commit("feat: new")
        subprocess.run(["git", "clone", "-q", "--depth=1", Path.cwd().as_uri(), "shallow"], check=True)
        os.chdir("shallow")
        with self.assertRaises(ValueError):
            version.plan()


class Packaging(Scratch):
    def test_both_formats(self):
        files = {key: b"test" for key in ["octact", "desktop/index.html", "desktop/octact-mark.svg",
                 "desktop/assets/a.js", "desktop/assets/a.css", "LICENSE", "THIRD_PARTY_NOTICES.txt",
                 "SBOM.json"]}
        files[bundle.MANIFEST] = bundle.sums(files)
        for name in ["../license", "desktop/assets/A.js", "desktop/.env", "desktop/assets/x/c.js",
                     "desktop/assets/con.js", "desktop/assets/LpT9.x.css", "desktop/assets/" + "x"*150 + ".js"]:
            invalid = {**files, name: b"bad"}
            invalid.pop(bundle.MANIFEST)
            invalid[bundle.MANIFEST] = bundle.sums(invalid)
            with self.assertRaises(ValueError):
                bundle.validate_payload(invalid, "octact")
        with self.assertRaisesRegex(ValueError, "oversized member"):
            bundle.validate_payload({**files, "LICENSE": bytes(16 * 1024 * 1024 + 1)}, "octact")
        for ext in (".zip", ".tar.gz"):
            path = Path("a" + ext)
            bundle.archive(path, files, "octact")
            bundle.archive(Path("b" + ext), files, "octact")
            self.assertEqual(path.read_bytes(), Path("b" + ext).read_bytes())
            with self.assertRaises(FileExistsError):
                bundle.archive(path, files, "octact")
            with self.assertRaises(ValueError):
                bundle.verify(path, {**files, "octact": b"bad"}, "octact")
        with zipfile.ZipFile("a.zip", "a") as archive:
            archive.writestr("../outside", b"x")
        with self.assertRaises(ValueError):
            bundle.verify(Path("a.zip"), files, "octact")

    def test_sums(self):
        tag = "v1.0.0"
        data = {bundle.filename(tag, *target): b"test" for target in bundle.TARGETS}
        for name in data:
            Path(name).write_bytes(data[name])
        checksum = bundle.sums(data)
        self.assertEqual(len(checksum.splitlines()), 6)
        for bad in [checksum + checksum, checksum.replace(b"\n", b"\r\n"), checksum[:-1],
                    checksum.replace(b"  ", b" "), checksum.upper()]:
            Path("SHA256SUMS").write_bytes(bad)
            with self.assertRaises(ValueError):
                bundle.check_assets(Path("."), tag)
        Path("SHA256SUMS").write_bytes(checksum)
        self.assertEqual(len(bundle.check_assets(Path("."), tag)), 7)
        Path("extra").touch()
        with self.assertRaises(ValueError):
            bundle.check_assets(Path("."), tag)

    def test_dist_requires_exact_manifests(self):
        Path("LICENSE").write_bytes(b"license")
        dist = Path("dist")
        (dist / "assets").mkdir(parents=True)
        files = {"index.html": b'src="./assets/a.js" href="./assets/a.css"',
                 "octact-mark.svg": b"icon", "assets/a.js": b"js", "assets/a.css": b"css",
                 "LICENSE.txt": b"license", "THIRD-PARTY.txt": b"notices"}

        def write():
            manifest = {k: bundle.digest(v) for k, v in files.items()}
            body = {**files, "dist-manifest.json": json.dumps({"version": 1, "files": manifest}).encode()}
            for name, content in body.items():
                (dist / name).write_bytes(content)
            (dist / "SHA256SUMS.txt").write_bytes(bundle.sums(body))

        write()
        self.assertEqual(len(bundle.desktop(dist)[0]), 4)
        (dist / "assets/a.css").write_bytes(b"altered")
        with self.assertRaises(ValueError):
            bundle.desktop(dist)
        files["assets/a.js"] = b"dist-manifest.json"
        write()
        with self.assertRaises(ValueError):
            bundle.desktop(dist)
        files["assets/a.js"] = b"js"
        files["unknown.dat"] = b"data"
        write()
        with self.assertRaises(ValueError):
            bundle.desktop(dist)


class DesktopContract(unittest.TestCase):
    def test_release_targets_and_source_pin(self):
        desktop = publish.desktop_release
        names = desktop.names("v0.2.0")
        self.assertEqual(len(names), 6)
        self.assertIn("Octact-source-v0.2.0.zip", names)
        self.assertIn("Octact-desktop-v0.2.0-windows-amd64.zip", names)
        with self.assertRaises(ValueError):
            desktop.filename("v0.2.0", "windows", "arm64")
        with patch.object(subprocess, "check_output", return_value=b"code"), self.assertRaises(ValueError):
            desktop.source_bundle("a"*40, lambda _: b"unreviewed")
        with self.assertRaises(ValueError):
            desktop.verify({"SHA256SUMS": b"bad"}, "v0.2.0", "a"*40)


class Client(unittest.TestCase):
    def test_gh_targets_and_payload_use_only_official_hosts(self):
        # Never execute a real gh process in tests.
        with patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 0, b"{}")) as run:
            publish.api("/user")
            self.assertEqual(run.call_args.args[0][:7],
                             ["gh", "api", "--hostname", "github.com", "--method", "GET",
                              "https://api.github.com/user"])
            publish.api("/releases/7/assets?name=SHA256SUMS", "POST", b"data")
            command = run.call_args.args[0]
            self.assertEqual(command[6], "https://uploads.github.com/repos/Rowe1104/Octact/releases/7/assets?name=SHA256SUMS")
            self.assertIn("Content-Length: 4", command)
            self.assertEqual(run.call_args.kwargs["input"], b"data")
            run.return_value = subprocess.CompletedProcess([], 1, b"private", b"private")
            with self.assertRaises(ValueError) as error:
                publish.api("/user")
            self.assertNotIn("private", str(error.exception))


class Gates(Scratch):
    sha = "a" * 40
    tag = "v0.2.0"

    def setUp(self):
        super().setUp()
        self.user = {"login": publish.OWNER, "id": publish.OWNER_ID}
        repo = {"id": publish.REPO_ID, "full_name": version.REPO}
        self.repo = dict(repo, permissions={"admin": True}, owner=self.user, default_branch="main")
        self.branch = dict(protected=True, commit={"sha": self.sha})
        self.ci = dict(id=1, head_sha=self.sha, head_branch="main", event="push", path=".github/workflows/ci.yml",
                       head_repository=repo, repository=repo, status="completed", conclusion="success")
        self.jobs = [dict(name=name, conclusion="success", head_sha=self.sha) for name in publish.CHECKS]
        self.run = dict(self.ci, id=5, workflow_id=42, run_attempt=1, actor=self.user,
                        triggering_actor=self.user, event="workflow_dispatch", path=publish.WORKFLOW)
        self.assets = {bundle.filename(self.tag, *target): b"demo" for target in bundle.TARGETS}
        self.assets["SHA256SUMS"] = bundle.sums(self.assets)
        self.candidate = publish.Candidate(self.tag, self.sha, 5, 1, bundle.digest(self.assets["SHA256SUMS"]))
        self.item = dict(name=self.candidate.name, expired=False, id=6,
                         workflow_run=dict(id=5, head_sha=self.sha, head_branch="main",
                                           repository_id=repo["id"], head_repository_id=repo["id"]))
        self.make_zip(self.assets)
        self.remote = []
        self.drafts = []
        self.writes = []
        self.reads = []
        self.refs = [{"ref": "refs/tags/v0.1.0"}]
        self.desktop_refs = []
        self.latest = dict(id=4, tag_name="v0.1.0", immutable=True, prerelease=False, draft=False)
        self.desktop_remote = []
        files = {n: b"native" for n in publish.desktop_release.names(self.tag)}
        files["SHA256SUMS"] = bundle.sums(files)
        self.desktop = publish.replace(self.candidate, desktop=True, checksum=bundle.digest(files["SHA256SUMS"]))
        with zipfile.ZipFile("desktop.zip", "w") as archive:
            for name, data in files.items():
                archive.writestr(name, data)
        self.desktop_data = Path("desktop.zip").read_bytes()
        self.desktop_item = dict(self.item, id=9, name=self.desktop.name, size_in_bytes=len(self.desktop_data),
                                 digest="sha256:" + bundle.digest(self.desktop_data))
        self.immutable = True
        fake = patch.object(publish, "api", side_effect=self.fake)
        fake.start()
        self.addCleanup(fake.stop)

    def make_zip(self, files):
        with zipfile.ZipFile("candidate.zip", "w") as archive:
            for name, data in files.items():
                archive.writestr(name, data)
        self.data = Path("candidate.zip").read_bytes()
        self.item.update(size_in_bytes=len(self.data), digest="sha256:" + bundle.digest(self.data))

    def fake(self, path, method="GET", payload=None, *, binary=False):
        if method == "GET":
            self.reads.append(path)
            if path.startswith("/actions/workflows/ci.yml/runs?"):
                return {"workflow_runs": [self.ci]}
            if path.startswith("/actions/runs/5/artifacts?"):
                item = self.desktop_item if "?name=desktop-" in path else self.item
                return {"total_count": 1, "artifacts": [item]}
            if path.startswith("/actions/runs/1/jobs?"):
                return {"total_count": len(self.jobs), "jobs": self.jobs}
            if path.startswith("/releases?"):
                return self.drafts
            if path == "/releases/latest":
                return self.latest
            if path == "/git/matching-refs/tags/desktop-" + self.tag:
                return self.desktop_refs
            for i, assets in enumerate((self.remote, self.desktop_remote)):
                if path == f"/releases/{7+i}/assets?per_page=100":
                    return assets
                if path == f"/releases/{7+i}":
                    return self.drafts[i]
            if path in ("/actions/artifacts/6/zip", "/actions/artifacts/9/zip"):
                self.assertTrue(binary)
                return self.data if "/6/" in path else self.desktop_data
            return {
                "/user": self.user, "": self.repo, "/branches/main": self.branch,
                "/immutable-releases": {"enabled": self.immutable},
                "/git/matching-refs/tags/v": self.refs,
                "/actions/workflows/release.yml": {"id": 42, "path": publish.WORKFLOW, "state": "active"},
                "/actions/runs/5": self.run,
                "/releases/tags/v0.1.0": {"id": 4},
                "/git/ref/tags/v0.1.0": {"object": {"sha": "b"*40}},
                "/git/ref/tags/" + self.tag: {"object": {"sha": self.sha, "type": "commit"}},
                "/git/ref/tags/desktop-" + self.tag: {"object": {"sha": self.sha, "type": "commit"}},
            }[path]
        for required in ["/user", "/branches/main", "/actions/runs/5", "/immutable-releases",
                         "/git/matching-refs/tags/v", "/releases?per_page=100&page=1", "/releases/latest"]:
            self.assertIn(required, self.reads)
        self.assertTrue(any(p.startswith("/actions/runs/1/jobs?") for p in self.reads))
        self.reads.clear()
        self.writes.append((method, path))
        if path == "/releases":
            self.drafts.append(dict(payload, id=7+len(self.drafts), author=self.user))
            return self.drafts[-1]
        i = int(path.split("/")[2])-7
        assets = (self.remote, self.desktop_remote)[i]
        if method == "PATCH":
            self.assertEqual(payload, {"draft": False, "make_latest": "false" if i else "true"})
            self.assertEqual(len(self.desktop_remote), 7)
            self.assertEqual(len(self.remote), 7)
            self.drafts[i].update(draft=False, immutable=True)
            if i:
                self.desktop_refs = [{"ref": "refs/tags/desktop-"+self.tag,
                                      "object": {"type": "commit", "sha": self.sha}}]
            else:
                self.latest = self.drafts[i]
        else:
            assets.append(dict(name=path.split("=")[1], state="uploaded", size=len(payload),
                               digest="sha256:" + bundle.digest(payload)))

    def execute(self, mode, rid=None):
        with patch.object(publish, "git", return_value="b"*40), patch.object(publish.desktop_release, "verify"):
            publish.release(mode, self.candidate, self.desktop.checksum, "notes", "v0.1.0", [rid, 8])

    def test_read_only_preview_and_ci(self):
        self.execute("preview")
        env = dict(GITHUB_REPOSITORY=version.REPO, GITHUB_REF="refs/heads/main", GITHUB_ACTIONS="true",
                   GITHUB_EVENT_NAME="workflow_dispatch", GITHUB_REF_PROTECTED="true", GITHUB_OUTPUT="out",
                   EXPECTED_SHA=self.sha, GITHUB_SHA=self.sha, GITHUB_ACTOR_ID=str(publish.OWNER_ID),
                   GITHUB_TRIGGERING_ACTOR=publish.OWNER,
                   GITHUB_WORKFLOW_REF=f"{version.REPO}/{publish.WORKFLOW}@refs/heads/main")
        with patch.object(publish, "plan", return_value=(None, self.tag, [])), patch.object(publish, "checked_notes"):
            publish.ci(env)
            self.assertEqual(Path("out").read_text(), f"tag={self.tag}\n")
            for key in env.keys() - {"GITHUB_OUTPUT"}:
                with self.subTest(key=key), self.assertRaises(ValueError):
                    publish.ci({**env, key: "untrusted"})
        self.assertFalse(self.writes)

    def test_parallel_candidate_and_main_job_boundaries(self):
        # Only protected main has a fixed job count. The candidate is verified
        # by workflow/run identity and both bound bundles, not step positions.
        for job in self.jobs:
            job.update(run_attempt=2, steps=[dict(name="Run shared action", conclusion="success")])
        self.execute("preview")
        self.assertIn("/actions/runs/1/jobs?filter=latest&per_page=100", self.reads)
        self.assertFalse(any(p.startswith("/actions/runs/5/jobs") for p in self.reads))
        for jobs in (self.jobs + [dict(self.jobs[0], name="plan")], self.jobs[:-1],
                     self.jobs[:-1] + [self.jobs[0]], [dict(self.jobs[0], conclusion="failure")] + self.jobs[1:]):
            with patch.object(self, "jobs", jobs), self.assertRaises(ValueError):
                self.execute("preview")
        for run in (dict(conclusion="failure"), dict(status="in_progress"), dict(run_attempt=2),
                    dict(triggering_actor=dict(id=41898282, login="github-actions[bot]"))):
            with patch.dict(self.run, run), self.assertRaises(ValueError):
                self.execute("preview")
        for candidate, item in ((self.candidate, self.item), (self.desktop, self.desktop_item)):
            later = publish.replace(candidate, attempt=2)
            with patch.dict(self.run, run_attempt=2):
                with self.assertRaises(ValueError):
                    later.artifact()  # old sibling cannot fill the missing attempt
                with patch.dict(item, name=later.name):
                    self.assertEqual(later.artifact()[0], item["id"])
                    with patch.dict(self.run, triggering_actor=dict(id=41898282)), self.assertRaises(ValueError):
                        later.artifact()
        self.assertFalse(self.writes)

    def test_local_authority(self):
        with patch.object(publish, "git", return_value="https://github.com/" + version.REPO + ".git"):
            publish.local_only({})
            for var in ("GH_HOST", "GITHUB_ACTIONS", "GH_DEBUG", "GH_TOKEN", "GITHUB_TOKEN"):
                with self.assertRaises(ValueError):
                    publish.local_only({var: "untrusted"})
        with patch.object(publish, "git", return_value="git@other:account/project"):
            with self.assertRaises(ValueError):
                publish.local_only({})
        self.user["id"] += 1
        with self.assertRaises(ValueError):
            self.execute("draft")
        self.assertFalse(self.writes)

    def test_reject_wrong_run_and_artifact(self):
        for obj, changes in [
            (self.run, dict(head_branch="other", head_sha="stale", path="bad.yml", event="pull_request",
                            workflow_id=12, run_attempt=2, id=77, conclusion="failure",
                            actor=dict(id=12), triggering_actor=dict(id=77))),
            (self.item, dict(name="other", digest="sha256:" + "0" * 64, expired=True, size_in_bytes=0)),
            (self.item["workflow_run"], dict(id=33, repository_id=55, head_sha="x", head_branch="fork")),
            (self.ci, dict(event="pull_request", head_sha="stale", path="wrong.yml")),
            (self.branch, dict(protected=False, commit={"sha": "stale"})),
            (self.jobs[0], dict(conclusion="skipped", head_sha="stale")),
        ]:
            for key, value in changes.items():
                with self.subTest(key=key), patch.dict(obj, {key: value}), self.assertRaises(ValueError):
                    self.execute("draft")
        self.jobs.pop()
        with self.assertRaises(ValueError):
            self.execute("draft")
        self.assertFalse(self.writes)

    def test_reject_changed_zip_even_with_fresh_api_digest(self):
        self.data += b"x"
        with self.assertRaises(ValueError):
            self.execute("draft")
        for change in [{"../bad": b"x"}, {next(iter(self.assets)): b"changed"}, {"SHA256SUMS": b"changed"}]:
            self.make_zip({**self.assets, **change})
            with self.assertRaises(ValueError):
                self.execute("draft")
        self.assertFalse(self.writes)

    def test_draft_retry_and_explicit_publication(self):
        with self.assertRaises(ValueError):
            self.execute("publish", 7)
        self.execute("draft")
        self.execute("preview")
        self.execute("draft")
        self.assertEqual(len(self.writes), 16)
        self.remote.pop()
        with self.assertRaises(ValueError):
            self.execute("publish", 7)
        self.execute("draft")
        self.assertEqual(len(self.writes), 17)
        with self.assertRaises(ValueError):
            self.execute("publish", 9)
        for change in [{"name": "extra"}, {"digest": "bad"}, {"state": "starter"}, {"size": 1}]:
            with patch.dict(self.remote[0], change), self.assertRaises(ValueError):
                self.execute("draft")
        for change in [{"body": "other candidate"}, {"target_commitish": "other"}, {"draft": False}]:
            with patch.dict(self.drafts[0], change), self.assertRaises(ValueError):
                self.execute("publish", 7)
        self.assertEqual(len(self.writes), 17)
        with self.assertRaises(ValueError):
            self.execute("publish", 7)
        self.execute("publish-desktop", 7)
        self.assertEqual(self.writes[-1], ("PATCH", "/releases/8"))
        with self.assertRaises(ValueError):
            self.execute("publish-desktop", 7)
        with patch.dict(self.desktop_remote[0], digest="wrong"), self.assertRaises(ValueError):
            self.execute("publish", 7)
        self.execute("publish", 7)
        self.assertEqual(self.writes[-1], ("PATCH", "/releases/7"))
        with self.assertRaises(ValueError):
            self.execute("publish", 7)

    def test_stop_if_state_changes_during_upload(self):
        original = self.fake

        def interrupt(path, method="GET", *args, **kwargs):
            result = original(path, method, *args, **kwargs)
            if method == "POST" and "/assets?" in path:
                self.immutable = False
            return result

        with patch.object(publish, "api", side_effect=interrupt), self.assertRaises(ValueError):
            self.execute("draft")
        self.assertEqual(len(self.writes), 2)
        self.immutable = True
        self.refs = [{"ref": "refs/tags/" + self.tag}]
        with self.assertRaises(ValueError):
            self.execute("draft")
        self.assertEqual(len(self.writes), 2)

    def test_wrong_latest_or_desktop_is_blocking(self):
        with patch.dict(self.latest, tag_name="desktop-v0.1.0"), self.assertRaises(ValueError):
            self.execute("draft")
        with patch.dict(self.desktop_item, name=self.item["name"]), self.assertRaises(ValueError):
            self.execute("draft")
        with patch.dict(self.desktop_item, digest="wrong"), self.assertRaises(ValueError):
            self.execute("draft")
        self.assertFalse(self.writes)
        self.execute("draft")
        self.desktop_remote.pop()
        with self.assertRaises(ValueError):
            self.execute("publish-desktop", 7)
        self.execute("draft")
        original = self.fake

        def wrong_latest(path, method="GET", *args, **kwargs):
            result = original(path, method, *args, **kwargs)
            if method == "PATCH":
                self.latest = self.drafts[1]
            return result

        with patch.object(publish, "api", side_effect=wrong_latest), self.assertRaises(ValueError):
            self.execute("publish-desktop", 7)
        with self.assertRaises(ValueError):
            self.execute("publish", 7)
        self.assertNotIn(("PATCH", "/releases/7"), self.writes)

    def test_bad_post_publication_state_is_not_success(self):
        self.execute("draft")
        original = self.fake

        def mutable(path, method="GET", *args, **kwargs):
            result = original(path, method, *args, **kwargs)
            if method == "PATCH":
                self.drafts[1]["immutable"] = False
            return result

        with patch.object(publish, "api", side_effect=mutable), self.assertRaises(ValueError):
            self.execute("publish-desktop", 7)
        self.assertEqual(self.writes.count(("PATCH", "/releases/8")), 1)


if __name__ == "__main__":
    unittest.main()
