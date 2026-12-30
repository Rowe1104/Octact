"""Offline source snapshots, version preparation and postflight. No live API."""
import base64
from contextlib import redirect_stderr
import io
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import audit_release
import bundle
import publish
import sync_docs
import version

ROOT = Path(__file__).resolve().parents[2]
TAG = "v0.4.0"
NEXT = """## v0.5.0

### Upgrade from v0.4.0 / 从 v0.4.0 升级

Keep a backup.

保留备份。

### Highlights / 主要变化

- New option.
- 新选项。

"""


class Snapshot(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        for name in sync_docs.INPUTS:
            dest = self.root / name
            dest.parent.mkdir(exist_ok=True, parents=True)
            shutil.copyfile(ROOT / name, dest)
        self.log = self.root / "CHANGELOG.md"
        self.history = "## v0.4.0\n" + sync_docs.read(self.log).split("## v0.4.0\n", 1)[1]
        self.log.write_bytes((version.HEADER + self.history).encode())
        self.en = self.root / "README.md"
        self.zh = self.root / "README.zh-CN.md"

    def snapshot(self):
        return {name: (self.root / name).read_bytes() for name in sync_docs.INPUTS}

    def test_current_tree_and_bilingual_preview(self):
        tag = sync_docs.sync(ROOT)
        log = sync_docs.read(ROOT / "CHANGELOG.md")
        reviewed = log.split("\n## ", 2)[1].partition("\n")[2].split(version.GENERATED)[0].strip()
        body = publish.release_body(tag, "a"*40, reviewed + "\n\n[源码 example]")
        self.assertIn(reviewed.encode(), body.encode()[:2048])
        for path in ("README.md", "README.zh-CN.md"):
            data = sync_docs.read(ROOT / path)
            self.assertIn(sync_docs.matrix(tag), data)
            self.assertIn(sync_docs.commands(tag), data)
            self.assertNotIn("/main/scripts/install.sh", data)

    def test_prepare_next_twice_without_rewriting_history(self):
        def git(*args):
            subprocess.run(["git", *args], cwd=self.root, check=True)
        git("init", "-q", "-b", "main")
        for key, value in (("user.email", "docs@example.invalid"), ("user.name", "test"),
                           ("commit.gpgsign", "false"), ("core.autocrlf", "false")):
            git("config", key, value)
        git("add", ".")
        git("commit", "-qm", "base")
        git("update-ref", "refs/tags/" + TAG, "HEAD")
        git("commit", "-qm", "feat: example", "--allow-empty")
        self.en.write_bytes(self.en.read_bytes() + b"\nManual footer\n")
        self.log.write_bytes((version.HEADER + NEXT + self.history).encode())
        cmd = [sys.executable, "-B", str(ROOT / "packaging/release/version.py"), "--published", TAG, "--write"]
        subprocess.run(cmd, cwd=self.root, check=True)
        first = self.snapshot()
        subprocess.run(cmd, cwd=self.root, check=True)
        self.assertEqual(first, self.snapshot())
        self.assertEqual(sync_docs.sync(self.root), "v0.5.0")
        self.assertEqual(json.loads(first["server.json"])["version"], "0.5.0")
        self.assertIn("新选项", sync_docs.read(self.zh))
        self.assertIn("New option.", sync_docs.read(self.en))
        self.assertTrue(sync_docs.read(self.en).endswith("Manual footer\n"))
        self.assertTrue(sync_docs.read(self.log).endswith(self.history))
        self.assertIn("feat: example", sync_docs.read(self.log))
        self.log.write_bytes(self.log.read_bytes().replace(b"Upgrade manually", b"Edited history"))
        self.assertIn(b"history changed", subprocess.run(cmd, cwd=self.root, capture_output=True).stderr)

    def test_drift_is_read_only(self):
        sync_docs.sync(self.root, write=True)
        self.zh.write_bytes(self.zh.read_bytes().replace(b"ERR_UPDATE_INVALID", b"DRIFT"))
        before = self.snapshot()
        with redirect_stderr(io.StringIO()) as err, self.assertRaisesRegex(ValueError, "stale"):
            sync_docs.sync(self.root)
        self.assertEqual(before, self.snapshot())
        self.assertIn("README.zh-CN.md", err.getvalue())
        self.assertIn("DRIFT", err.getvalue())
        sync_docs.sync(self.root, write=True)
        metadata = self.root / "server.json"
        metadata.write_bytes(metadata.read_bytes().replace(b'"0.4.0"', b'"9.8.7"'))
        before = self.snapshot()
        with redirect_stderr(io.StringIO()) as err, self.assertRaisesRegex(ValueError, "stale"):
            sync_docs.sync(self.root)
        self.assertIn("server.json", err.getvalue())
        with self.assertRaisesRegex(ValueError, "expected v9"):
            sync_docs.sync(self.root, expected="v9.0.0")
        with patch.object(bundle, "asset_names", return_value=set()), self.assertRaisesRegex(ValueError, "matrix"):
            sync_docs.sync(self.root, write=True)
        self.assertEqual(before, self.snapshot())

    def test_require_complete_markers_and_translations(self):
        marker = b"<!-- octact:highlights:end -->\n"
        data = self.zh.read_bytes()
        for bad in (b"", marker * 2, marker.replace(b"end", b"broken")):
            self.zh.write_bytes(data.replace(marker, bad))
            before = self.snapshot()
            with self.assertRaisesRegex(ValueError, "markers"):
                sync_docs.sync(self.root, write=True)
            self.assertEqual(before, self.snapshot())
        for bad in (NEXT.replace("保留备份。", ""), NEXT.replace("v0.5.0", "v0.65536.0"), NEXT.replace("- 新选项。", ""),
                    NEXT.replace("新选项。", "English only"), NEXT.replace("新选项。", "长"*700)):
            with self.assertRaises(ValueError):
                sync_docs.reviewed(version.HEADER + bad + self.history)


    # API and git reads are fixtures. Any attempt to write via api fails its signature.
    def test_remote_and_local_snapshots(self):
        sync_docs.sync(self.root, write=True)
        files = self.snapshot()
        files.update({"scripts/install.sh": b"exit 99", "docs/cli/SKILL.md": b"# Example"})
        sha = "c"*40
        payload = {name: name.encode() for name in bundle.asset_names(TAG)}
        sums = payload["SHA256SUMS"] = bundle.sums(payload)
        notes = self.history.partition("\n")[2].partition("\n## ")[0].strip()
        notes += f"\n\n[源码 {sha}](https://github.com/{version.REPO}/tree/{sha})"
        body = publish.release_body(TAG, sha, notes)
        body += f"\n\n<!-- release-1-1-{TAG}-{sha}-{bundle.digest(sums)} artifact=1 sha256:{'a'*64} -->"
        release = dict(id=1, tag_name=TAG, target_commitish=sha, immutable=True, draft=False, prerelease=False,
                       author={"login": "github-actions[bot]", "id": 41898282}, body=body, assets=[
                           dict(name=name, size=len(data), state="uploaded", digest="sha256:" + bundle.digest(data),
                                browser_download_url=f"{sync_docs.URL}/releases/download/{TAG}/{name}")
                           for name, data in payload.items()])
        latest = release.copy()

        def api(path):
            if path.startswith("/contents/"):
                content = files[path[10:].split("?")[0]]
                return dict(type="file", encoding="base64", content=base64.b64encode(content))
            return {"/git/ref/tags/" + TAG: {"object": {"type": "commit", "sha": sha}},
                    "/releases/tags/" + TAG: release, "/releases/latest": latest}[path]

        with patch.object(publish, "api", side_effect=api), patch.object(audit_release, "git", return_value=sha), \
                patch.object(subprocess, "run"), patch.object(subprocess, "check_output",
                side_effect=lambda cmd: files[cmd[-1].split(":")[1]]), \
                patch.object(audit_release, "anonymous", return_value=sums) as download:
            def check():
                return audit_release.audit(TAG, sha)

            self.assertIn("Latest", check())
            with patch.dict(latest, prerelease=True), self.assertRaisesRegex(ValueError, "Latest"):
                check()
            latest.update(id=2, tag_name="v0.5.0")
            self.assertIn("historical snapshot", check())
            for key, value in (("immutable", False), ("draft", True), ("prerelease", True),
                               ("target_commitish", "b"*40), ("assets", release["assets"][1:]), ("body", "wrong")):
                with patch.dict(release, {key: value}), self.assertRaises(ValueError):
                    check()
            with self.assertRaises(ValueError):
                audit_release.audit(TAG + "-rc.1", sha)
            with patch.dict(latest, tag_name="v0.3.0"), self.assertRaisesRegex(ValueError, "Latest"):
                check()
            with patch.dict(release["assets"][0], digest="sha256:" + "0"*64), self.assertRaisesRegex(ValueError, "digests"):
                check()
            download.return_value = b"wrong"
            with self.assertRaisesRegex(ValueError, "SHA256SUMS"):
                check()
