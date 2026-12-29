"""Offline workflow_run, draft recovery and anonymous postflight simulations."""
import json
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

import actions_publish as actions
import bundle
import publish
from test_release import FakeGitHub
import version


class Actions(FakeGitHub):
    def setUp(self):
        super().setUp()
        self.author = {"login": "github-actions[bot]", "id": 41898282}
        self.repo.update(visibility="public", permissions={"admin": False})
        self.event = {"action": "completed", "workflow_run": dict(self.run)}
        self.env = dict(GITHUB_ACTIONS="true", GITHUB_EVENT_NAME="workflow_run",
                        GITHUB_REPOSITORY=version.REPO, GITHUB_REPOSITORY_ID=str(publish.REPO_ID),
                        GITHUB_REF="refs/heads/main", GITHUB_REF_PROTECTED="true",
                        GITHUB_SHA=self.sha, GITHUB_WORKFLOW_SHA=self.sha,
                        GITHUB_WORKFLOW_REF=f"{version.REPO}/{actions.WORKFLOW}@refs/heads/main",
                        GITHUB_TRIGGERING_ACTOR=publish.OWNER, GITHUB_ACTOR_ID=str(publish.OWNER_ID),
                        GITHUB_OUTPUT="output", GITHUB_STEP_SUMMARY="summary")
        self.attempt = [dict(name=n, run_id=5, run_attempt=1, head_sha=self.sha, conclusion="success")
                        for n in publish.CHECKS | {"plan", "collect"}]
        self.downloads = []
        self.stop_after = None
        self.bad_public = {}
        self.bad_file = None
        self.notes = self.replace(actions, "planned_notes", return_value="中文说明")
        self.inspect = self.replace(bundle, "verify_release")
        self.replace(actions, "anonymous", side_effect=self.public)

    def replace(self, module, key, **kwargs):
        mock = patch.object(module, key, **kwargs)
        self.addCleanup(mock.stop)
        return mock.start()

    def fake(self, path, method="GET", payload=None, *, binary=False):
        if path == "/actions/runs/5/attempts/1/jobs?per_page=100":
            self.reads.append(path)
            return {"jobs": self.attempt, "total_count": len(self.attempt)}
        self.assertNotIn(path, ("/user", "/immutable-releases"))
        result = super().fake(path, method, payload, binary=binary)
        if method != "GET" and len(self.writes) == self.stop_after:
            raise TimeoutError("lost response")
        return result

    def required_reads(self):
        return ["", "/actions/runs/5/attempts/1/jobs?per_page=100", "/actions/runs/5", "/branches/main",
                "/git/matching-refs/tags/v", "/releases?per_page=100&page=1", "/git/ref/tags/" + self.tag]

    def public(self, url, limit):
        base = f"https://github.com/{version.REPO}/releases/download/{self.tag}/"
        if url.startswith(base):
            name = url.removeprefix(base)
            self.downloads.append(name)
            return b"bad" if name == self.bad_file else self.assets[name]
        self.assertIn(url, [f"https://api.github.com/repos/{version.REPO}/releases/" + s
                            for s in ("tags/" + self.tag, "latest")])
        rows = [dict(row, browser_download_url=base + row["name"]) for row in self.remote]
        return json.dumps({**self.latest, "assets": rows, **self.bad_public}).encode()

    def verify(self):
        actions.promote("verify", self.env, self.event)
        self.env["VERIFIED_ARTIFACT"] = Path(self.env["GITHUB_OUTPUT"]).read_text().strip().split("=")[1]

    def promote(self):
        actions.promote("publish", self.env, self.event)

    def test_full_release_and_read_only_replay(self):
        self.verify()
        self.assertFalse(self.writes)
        self.inspect.assert_called_once_with(self.assets, self.tag, self.sha)
        self.promote()
        self.assertCountEqual(self.downloads, self.assets)
        self.assertEqual(self.writes.count(("POST", "/releases")), 1)
        self.assertEqual(self.writes[-1], ("PATCH", "/releases/7"))
        self.assertIn(self.candidate.name, self.latest["body"])
        self.assertIn("中文说明", self.latest["body"])
        self.assertIn(self.candidate.checksum, Path("summary").read_text(encoding="utf-8"))
        self.promote()
        self.assertEqual(len(self.downloads), 2 * len(self.assets))
        self.assertEqual(len(self.writes), len(self.assets) + 2)
        self.assertEqual(self.inspect.call_count, 1)

    def test_reviewed_upgrade_notes_fit_client_preview(self):
        log = Path(__file__).resolve().parents[2] / "CHANGELOG.md"
        notes = log.read_text(encoding="utf-8").split("\n## v0.3.0\n", 1)[1].partition("\n## ")[0].strip()
        reviewed = notes.partition(version.GENERATED)[0].strip()
        source = f"[源码 {self.sha}](https://github.com/{version.REPO}/tree/{self.sha})"
        body = publish.release_body("v0.3.0", self.sha, notes + "\n\n" + source)
        # core/internal/update.notes limits its preview by UTF-8 bytes, not characters.
        preview = body.encode()[:2048]
        self.assertIn("MCP 客户端指向新目录中的 `octact-cli.exe`", reviewed)
        self.assertIn("回退时恢复配套的旧程序、状态与客户端路径", reviewed)
        self.assertIn(reviewed.encode(), preview)
        self.assertTrue(body.startswith(reviewed + "\n\n" + source + "\n\n## Octact v0.3.0"))
        self.assertLess(body.index("Choose a download"), body.index("<details>"))

    def test_bilingual_notes_and_replay(self):
        source = f"[源码 {self.sha}](https://github.com/{version.REPO}/tree/{self.sha})"
        row = "- 功能 · feat: 中文 ([12345678](https://github.com/Rowe1104/Octact/commit/12345678))"
        self.notes.return_value = "升级前请备份。\n\n" + version.GENERATED + row + "\n\n" + source
        self.verify()
        self.promote()
        body = self.latest["body"]
        self.assertLess(body.index("Run commands"), body.index("通过 MCP"))
        for item in ("Setup.exe", ".deb", ".tar.gz", "SHA256SUMS", f"/{self.sha}/scripts/install.sh",
                     f"sh install.sh --version {self.tag}", "升级前请备份。", source, row):
            self.assertIn(item, body)
        details = "<details><summary>Full Changelog / 完整提交记录</summary>"
        self.assertLess(body.index(source), body.index(details))
        self.assertIn(details + "\n\n" + row + "\n\n</details>\n\n<!-- ", body)
        self.assertEqual(body.count(row), 1)
        self.assertTrue(body.endswith(f"<!-- {self.candidate.name} artifact=6 {self.item['digest']} -->"))
        writes = self.writes.copy()
        self.promote()
        self.assertEqual(self.writes, writes)
        self.assertNotIn("<details>", publish.release_body(self.tag, self.sha, source))

    def test_reject_untrusted_context_or_mixed_attempt(self):
        for key in set(self.env) - {"GITHUB_OUTPUT", "GITHUB_STEP_SUMMARY"} | {"GH_DEBUG", "GITHUB_TOKEN", "GH_HOST"}:
            with self.subTest(key=key), patch.dict(self.env, {key: "bad"}), self.assertRaises(ValueError):
                self.verify()
        for key in ("path", "event", "head_sha", "status", "conclusion", "head_branch"):
            with patch.dict(self.event["workflow_run"], {key: "bad"}), self.assertRaises(ValueError):
                self.verify()
        for change in (dict(run_attempt=2), dict(run_id=7), dict(conclusion="skipped"), dict(name="other")):
            with patch.dict(self.attempt[0], change), self.assertRaises(ValueError):
                self.verify()
        with patch.dict(self.run, run_attempt=2), self.assertRaises(ValueError):
            self.verify()
        with patch.dict(self.repo, visibility="private"), self.assertRaises(ValueError):
            self.verify()
        self.attempt.pop()
        with self.assertRaises(ValueError):
            self.verify()
        self.assertFalse(self.writes)

    def test_pin_and_archive_required(self):
        self.inspect.side_effect = ValueError("bad installer")
        with self.assertRaises(ValueError):
            self.verify()
        self.assertFalse(Path("output").exists())
        self.inspect.side_effect = None
        self.verify()
        with patch.dict(self.item, id=99), self.assertRaisesRegex(ValueError, "unverified"):
            self.promote()
        self.data += b"x"
        with self.assertRaisesRegex(ValueError, "ZIP changed"):
            self.promote()
        self.assertFalse(self.writes)

    def test_resume_create_upload_and_patch_after_lost_responses(self):
        self.verify()
        for count in (1, 4, len(self.assets) + 2):
            self.stop_after = count
            with self.assertRaises(TimeoutError):
                self.promote()
            self.assertEqual(len(self.writes), count)
            self.assertEqual(self.drafts[0]["draft"], count != len(self.assets) + 2)
        self.promote()
        self.assertEqual(len(set(self.writes)), len(self.assets) + 2)
        self.assertEqual(len(self.writes), len(self.assets) + 2)
        self.assertEqual(len(self.downloads), len(self.assets))

    def test_reject_draft_debris_and_races(self):
        self.verify()
        self.stop_after = 2
        with self.assertRaises(TimeoutError):
            self.promote()
        for change in (dict(author=self.user), dict(body="other"), dict(target_commitish="old"),
                       dict(draft=False), dict(prerelease=True)):
            with patch.dict(self.drafts[0], change), self.assertRaises(ValueError):
                self.promote()
        for change in (dict(state="starter"), dict(digest="bad"), dict(size=0), dict(name="extra")):
            with patch.dict(self.remote[0], change), self.assertRaises(ValueError):
                self.promote()
        self.drafts.append(dict(self.drafts[0], id=8))
        with self.assertRaisesRegex(ValueError, "ambiguous"):
            self.promote()
        self.drafts.pop()
        with patch.dict(self.branch, commit={"sha": "new"}), self.assertRaises(ValueError):
            self.promote()
        self.refs.append({"ref": "refs/tags/v10.0.0"})
        with self.assertRaisesRegex(ValueError, "latest stable"):
            self.promote()
        self.assertEqual(len(self.writes), 2)

    def test_public_failures_never_republish(self):
        self.verify()
        for change in (dict(id=99), dict(immutable=False), dict(assets=[]), dict(body="other")):
            self.bad_public = change
            with self.assertRaises(ValueError):
                self.promote()
        self.bad_public = {}
        self.bad_file = "SHA256SUMS"
        with self.assertRaisesRegex(ValueError, "public bytes"):
            self.promote()
        with patch.dict(self.latest, immutable=False), self.assertRaises(ValueError):
            self.promote()
        self.assertEqual(len(self.writes), len(self.assets) + 2)


class DownloadTests(unittest.TestCase):
    def test_only_retry_reads_and_keep_token_out_of_argv(self):
        with patch.object(publish, "actions_token", "fake-secret"), patch.object(publish.time, "sleep"), \
                patch.object(subprocess, "run") as run:
            failure = subprocess.TimeoutExpired("gh", 180)
            run.side_effect = [failure, subprocess.CompletedProcess("gh", 0, b"{}")]
            self.assertEqual(publish.api("/branches/main"), {})
            self.assertEqual(run.call_count, 2)
            self.assertEqual(run.call_args.kwargs["env"]["GH_TOKEN"], "fake-secret")
            self.assertNotIn("fake-secret", str(run.call_args.args))
            for method in ("POST", "PATCH"):
                run.reset_mock()
                run.side_effect = failure
                with self.assertRaisesRegex(ValueError, "inspect remote state"):
                    publish.api("/releases", method, {})
                run.assert_called_once()

    def test_public_history_ignores_drafts_and_detects_duplicate_across_pages(self):
        rows = [{"tag_name": "v0.1.0", "draft": False, "prerelease": False, "immutable": True},
                {"tag_name": "v0.1.1", "draft": True}, {"tag_name": "v0.1.2", "draft": False, "prerelease": True}]
        refs = [{"ref": "refs/tags/" + t} for t in ("v0.1.0", "v0.1.1", "v0.1.2", "v0.2.0")]
        with patch.object(publish, "api", side_effect=[refs, rows]):
            self.assertEqual(publish.history("v0.2.0"), ({"v0.1.0"}, None))
        same = {"tag_name": "v0.2.0", "draft": True}
        page = rows + [same] + [{"tag_name": "other"}] * 96
        with patch.object(publish, "api", side_effect=[refs, page, [same]]), self.assertRaises(ValueError):
            publish.history("v0.2.0")
        rows[0]["immutable"] = False
        with patch.object(publish, "api", side_effect=[refs, rows]), self.assertRaises(ValueError):
            publish.history("v0.2.0")

    def test_bounded_public_reads_without_leaking_redirect(self):
        with patch.object(actions, "build_opener") as opener, patch.object(actions.time, "sleep"):
            get = opener.return_value.open
            get.side_effect = HTTPError("signed-url", 404, "retry", {}, None)
            with self.assertRaisesRegex(ValueError, "^public download unavailable, verify remote state$"):
                actions.anonymous("url", 10)
            self.assertEqual(get.call_count, 5)
            get.side_effect = None
            response = get.return_value.__enter__.return_value
            response.status = 200
            response.read.return_value = b"oversize"
            with self.assertRaises(ValueError):
                actions.anonymous("url", 2)
            response.read.assert_called_with(3)
        for url in ("https://attacker.invalid", "http://github.com", "https://github.com@evil.invalid"):
            with self.assertRaises(ValueError):
                actions.PublicRedirect().redirect_request(None, None, 302, "", {}, url)
