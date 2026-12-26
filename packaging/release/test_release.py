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
        for name in ["../license", "desktop/assets/A.js", "desktop/.env", "desktop/assets/x/c.js"]:
            with self.assertRaises(ValueError):
                bundle.validate_payload({**files, name: b"bad"}, "octact")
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


class Gates(unittest.TestCase):
    sha = "a" * 40
    tag = "v0.1.0"

    def test_authority(self):
        env = dict(GITHUB_REPOSITORY=version.REPO, GITHUB_REF="refs/heads/main",
                   GITHUB_EVENT_NAME="workflow_dispatch", GITHUB_REF_PROTECTED="true",
                   EXPECTED_SHA=self.sha, GITHUB_SHA=self.sha, TAG=self.tag, MODE="publish",
                   GITHUB_ACTOR_ID="1", RELEASE_ACTOR_ID="1", GITHUB_ACTOR="owner",
                   GITHUB_TRIGGERING_ACTOR="owner", CONFIRM=f"publish {self.tag}@{self.sha}")
        publish.authorize(env)
        for key in env:
            with self.subTest(key=key), self.assertRaises(ValueError):
                publish.authorize({**env, key: "untrusted"})

    def test_main_ci(self):
        branch = dict(protected=True, commit={"sha": self.sha})
        run = dict(id=1, head_sha=self.sha, head_branch="main", event="push", path=".github/workflows/ci.yml",
                   head_repository={"full_name": version.REPO}, status="completed", conclusion="success")
        jobs = [dict(name=name, conclusion="success", head_sha=self.sha) for name in publish.CHECKS]

        def check(enabled):
            answers = [branch, {"workflow_runs": [run]}, {"total_count": len(jobs), "jobs": jobs},
                       {"enabled": enabled}, None, None]
            with patch.object(publish, "api", side_effect=answers):
                publish.gate(self.sha, self.tag, True)

        check(True)
        with self.assertRaises(ValueError):
            check(False)
        jobs[0]["conclusion"] = "skipped"
        with self.assertRaises(ValueError):
            check(True)
        jobs.pop()
        with self.assertRaises(ValueError):
            check(True)
        branch["commit"]["sha"] = "stale"
        with self.assertRaises(ValueError):
            check(True)

    def test_draft_retry_and_explicit_publication(self):
        assets = {"a": b"abc", "b": b"xyz"}
        remote = []
        draft = {}
        writes = []

        def fake(path, method="GET", payload=None):
            if method == "GET":
                if path.startswith("/releases?"):
                    return [draft] if draft else []
                if "/assets?" in path:
                    return remote
                if path.startswith("/git/ref"):
                    return {"object": {"sha": self.sha, "type": "commit"}}
                self.assertEqual(path, "/releases/7")
                return draft
            writes.append((method, path))
            if path == "/releases":
                draft.update(payload, id=7, author={"login": "github-actions[bot]"}, html_url="test")
                return draft
            if method == "PATCH":
                draft.update(draft=False, immutable=True)
            else:
                remote.append(dict(name=path.split("=")[1], state="uploaded", size=len(payload),
                                   digest="sha256:" + bundle.digest(payload)))

        def run(mode, rid=""):
            publish.release(mode, self.tag, self.sha, "notes", assets, rid)

        with patch.object(publish, "gate"), patch.object(publish, "api", side_effect=fake):
            with self.assertRaises(ValueError):
                run("publish", "7")
            run("draft")
            run("draft")
            self.assertEqual(len(writes), 3)
            remote.pop()
            with self.assertRaises(ValueError):
                run("publish", "7")
            run("draft")
            self.assertEqual(len(writes), 4)
            with self.assertRaises(ValueError):
                run("publish", "wrong")
            for change in [{"name": "extra"}, {"digest": "bad"}, {"state": "starter"}, {"size": 1}]:
                item = remote[0]
                remote[0] = {**item, **change}
                with self.assertRaises(ValueError):
                    run("draft")
                remote[0] = item
            self.assertEqual(len(writes), 4)
            run("publish", "7")
            self.assertEqual(writes[-1], ("PATCH", "/releases/7"))
            with self.assertRaises(ValueError):
                run("publish", "7")


if __name__ == "__main__":
    unittest.main()
