"""Offline routing tests, including real git trees and the required Linux verdict."""
import ast
import json
import os
from pathlib import Path, PurePosixPath, PureWindowsPath
import re
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from unittest.mock import patch

import docs


def workflow(name):
    return Path(f".github/workflows/{name}.yml").read_text(encoding="utf-8")


class Routing(unittest.TestCase):
    @unittest.skipUnless(shutil.which("bash"), "Bash required for Go setup")
    def test_go_cache_paths_survive_nested_post(self):
        # Follow the real entry points. Main and PR share nested actions,
        # whereas branch feedback calls the Go action directly.
        setup = "uses: ./.github/actions/go"
        self.assertIn(setup, workflow("branch"))
        for job in ("checks", "native"):
            for entry in ("ci", "pr"):
                body = workflow(entry).split(f"\n  {job}:\n")[1].split("\n  native:")[0]
                self.assertIn(f"uses: ./.github/actions/{job}", body)
            action = Path(f".github/actions/{job}/action.yml").read_text(encoding="utf-8")
            self.assertLess(action.index(setup), action.index("go mod download"))

        go = Path(".github/actions/go/action.yml").read_text(encoding="utf-8")
        # At save time the inner step outputs are gone. Only runner.temp
        # should be needed to resolve either cache action's path list.
        save, restore = re.findall(r"^        path: \|\n((?:          .+\n)+)", go, re.M)
        self.assertNotIn("steps.", save)
        self.assertEqual(save, restore)
        script, = re.findall(r"^      run: \|\n((?:        .+\n)+)", go, re.M)
        for root, path in [(r"D:\a\_temp", PureWindowsPath), ("/home/runner/work/_temp", PurePosixPath),
                           ("/Users/runner/work/a b/_temp", PurePosixPath)]:
            with self.subTest(root=root), tempfile.TemporaryDirectory() as tmp:
                output = Path(tmp, "env")
                env = dict(os.environ, RUNNER_TEMP=root, GITHUB_ENV=str(output))
                subprocess.run(["bash", "-eo", "pipefail", "-c", textwrap.dedent(script)], env=env, check=True)
                values = dict(line.split("=", 1) for line in output.read_text().splitlines())
                paths = [path(line.strip().replace("${{ runner.temp }}", root)) for line in save.splitlines()]
                self.assertEqual(paths, [path(values["GOMODCACHE"]), path(values["GOCACHE"])])
                self.assertEqual(len(set(paths)), 2)
                self.assertTrue(all(p.is_absolute() and p.parent == path(root) for p in paths))

    def test_ordinary_guide_edits_are_lightweight(self):
        guides = {p.as_posix() for p in Path("docs").rglob("*.md")}
        self.assertTrue(guides)
        self.assertLessEqual(guides, docs.ALLOWED)
        for path in guides | {"AGENTS.md", "README.md", "README.zh-CN.md"}:
            docs.verify(Path(path))

    def test_required_contexts_and_labels(self):
        module = ast.parse(Path("packaging/release/publish.py").read_bytes())
        required, = [ast.literal_eval(n.value) for n in module.body
                     if isinstance(n, ast.Assign) and n.targets[0].id == "CHECKS"]
        self.assertEqual(len(required), 5)
        for name in ("ci", "pr", "release"):
            source = workflow(name)
            rows = re.findall(r"^          - [{](.+)[}]$", source, re.M)
            self.assertEqual(len(rows), 4)
            labels = {"native (" + ", ".join(item.split(": ")[1] for item in row.split(", ")) + ")"
                      for row in rows}
            self.assertEqual(labels | {"checks"}, required)
            self.assertIn("name: native (${{ matrix.runner }}, ${{ matrix.os }}, ${{ matrix.arch }})", source)
            for action in ("native", "checks"):
                self.assertIn("uses: ./.github/actions/" + action, source)
        self.assertIn("branches: [main]", workflow("ci"))
        self.assertIn("merge_group:", workflow("ci"))
        self.assertIn("branches-ignore: [main,", workflow("branch"))
        self.assertNotIn("native", workflow("branch"))
        self.assertIn("on: pull_request\n", workflow("pr"))
        self.assertIn("github.event.pull_request.number", workflow("pr"))
        self.assertNotIn("paths-ignore", workflow("pr"))

    @unittest.skipUnless(shutil.which("bash"), "Bash required for verdict tests")
    def test_classification_verdicts(self):
        pr = workflow("pr")
        guards = re.findall(r"        run: \|\n((?:          .+\n)+)", pr.split("  checks:")[1])
        self.assertEqual(len(guards), 1)
        self.assertIn("- *verdict", pr)
        self.assertIn("- *fresh", pr)
        self.assertIn("cancel-in-progress: ${{ github.run_attempt == 1 }}", pr)
        self.assertEqual(pr.count("if: needs.classify.outputs.mode == 'full'"), 4)
        self.assertIn("mode == 'full' && matrix.runner || 'ubuntu-24.04'", pr)
        for guard in guards:
            for result in ("success", "failure", "cancelled", "skipped"):
                for mode in ("docs", "full", "", "unknown"):
                    env = dict(os.environ, RESULT=result, MODE=mode, GITHUB_STEP_SUMMARY="/dev/null")
                    p = subprocess.run(["bash", "-eo", "pipefail", "-c", textwrap.dedent(guard)], env=env)
                    self.assertEqual(p.returncode == 0, result == "success" and mode in ("docs", "full"))

    @unittest.skipUnless(shutil.which("bash"), "Bash required for rerun guard")
    def test_rerun_freshness(self):
        script = workflow("pr").split("        run: >-\n", 1)[1].split("      - &verdict", 1)[0]
        script = 'gh() { echo "$RESPONSE"; }\n' + " ".join(script.splitlines())
        for response in ("open tip base", "closed tip base", "open old base", "open tip new", ""):
            env = dict(os.environ, EXPECTED_HEAD="tip", EXPECTED_BASE="base", RESPONSE=response)
            p = subprocess.run(["bash", "-eo", "pipefail", "-c", script], env=env)
            self.assertEqual(p.returncode == 0, response == "open tip base")

    def test_only_default_branch_publisher_has_write_access(self):
        publisher = workflow("publish")
        publisher, audit = publisher.split("\n  audit:\n")
        self.assertIn("needs: publish", audit)
        self.assertIn("contents: read", audit)
        self.assertIn("uses: ./.github/workflows/audit-release.yml", audit)
        audit += workflow("audit-release")
        self.assertNotIn("write", audit)
        self.assertNotIn("actions_publish.py", audit)
        self.assertIn("workflow_dispatch:", audit)
        self.assertIn("ref: ${{ github.sha }}", audit)
        self.assertIn("audit_release.py", audit)
        verify, promote = publisher.split("\n  publish:\n")
        self.assertIn("workflow_run:\n    workflows: [Octact release candidate]\n    types: [completed]", verify)
        self.assertIn("permissions: {}", verify)
        self.assertIn("github.event.workflow_run.head_sha == github.sha", verify)
        self.assertIn("github.event.workflow_run.conclusion == 'success'", verify)
        self.assertIn("group: octact-stable-publication\n  cancel-in-progress: false", verify)
        self.assertIn("actions_publish.py verify", verify)
        self.assertNotIn("write", verify)
        self.assertIn("needs: verify", promote)
        self.assertIn("needs.verify.outputs.artifact", promote)
        self.assertIn("actions_publish.py publish", promote)
        self.assertEqual(promote.count("write"), 1)
        self.assertIn("contents: write", promote)
        self.assertEqual(publisher.count("GH_TOKEN: ${{ github.token }}"), 2)
        for job in (verify, promote):
            self.assertIn("actions: read", job)
            self.assertEqual(job.count("uses:"), 1)
            self.assertRegex(job, r"uses: actions/checkout@[a-f0-9]{40} ")
            self.assertIn("ref: ${{ github.sha }}", job)
            self.assertIn("persist-credentials: false", job)
            self.assertNotIn("secrets.", job)
            self.assertNotIn("workflow_dispatch", job)
            self.assertEqual(job.count("run: python3 -B"), 1)

    def test_build_and_release_boundaries(self):
        release = workflow("release")
        self.assertIn("tags: ['v[0-9]+.[0-9]+.[0-9]+']", release)
        self.assertIn("github.ref_protected", release)
        self.assertIn("github.event.created", release)
        self.assertIn("!github.event.forced", release)
        self.assertNotIn("tags:", workflow("ci"))
        self.assertIn("publish.py ci", release)
        self.assertIn("publish.py collect", release)
        self.assertIn("needs: [plan, checks, native]", release)
        self.assertNotIn("contents: write", release)
        self.assertIn("github.run_attempt", release)
        native = Path(".github/actions/native/action.yml").read_text()
        installer = native.split("- name: Build and read back installer payloads", 1)[1]
        self.assertIn('py="$RUNNER_TEMP/venv/Scripts/python.exe"', installer.split("build_installers.py", 1)[0])
        self.assertIn('"$py" -B packaging/release/build_installers.py', installer)
        upload = native.split("uses: actions/upload-artifact@", 1)[1]
        self.assertIn("dist/installers/*-Setup.exe", upload)
        self.assertIn("dist/installers/*.deb", upload)
        self.assertNotIn("dist/octact_", upload)
        self.assertNotIn("dist/Octact-desktop-", upload)
        for name in ("go", "native"):
            action = Path(f".github/actions/{name}/action.yml").read_text()
            key, readonly = re.findall(r"^        key: (.+)$", action, re.M)
            for part in ("github.event_name", "runner.os", "runner.arch", "hashFiles",
                         "go.sum" if name == "go" else "pnpm-lock.yaml"):
                self.assertIn(part, key)
            self.assertNotIn("cache-hit", action)
            self.assertIn("if: github.event_name != 'pull_request'", action)
            self.assertIn("actions/cache/restore@", action)
            self.assertIn("if: github.event_name == 'pull_request' && github.base_ref == 'main'", action)
            self.assertIn("github.ref == 'refs/heads/main'", key)
            self.assertEqual(re.sub(r"\$\{\{ github.event_name .*?\}\}-\$\{\{ github.ref_type \}\}",
                                    "main-branch", key), readonly)
            self.assertNotIn("restore-keys:", action)

class Classification(unittest.TestCase):
    def setUp(self):
        self.route = textwrap.dedent(workflow("pr").split("        run: |\n", 1)[1].split("\n  checks:", 1)[0])
        self.source = Path(docs.__file__).read_bytes()
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(tmp.name)
        docs.git("init", "-q")
        for key, value in (("user.email", "tests@example.invalid"), ("user.name", "CI"),
                           ("commit.gpgsign", "false"), ("core.autocrlf", "false")):
            docs.git("config", key, value)
        Path("README.md").write_bytes(b"# Before\n")
        docs.git("add", ".")
        docs.git("commit", "-qm", "base")
        self.base = docs.git("rev-parse", "HEAD").decode().strip()
        Path("README.md").write_bytes(b"# After\n")

    def merge(self):
        docs.git("add", "-A")
        docs.git("commit", "-qm", "change")
        head = docs.git("rev-parse", "HEAD").decode().strip()
        merge = docs.git("commit-tree", "HEAD^{tree}", "-p", self.base, "-p", head, "-m", "merge").decode().strip()
        docs.git("reset", "--soft", merge)
        return dict(base=dict(sha=self.base), head=dict(sha=head), changed_files=1), merge

    @unittest.skipUnless(shutil.which("bash"), "Bash required for bootstrap")
    def test_only_base_classifier_can_exempt_docs(self):
        classifier = Path(".github/ci/docs.py")
        classifier.parent.mkdir(parents=True)
        classifier.write_bytes(self.source)
        docs.git("add", ".github")
        docs.git("commit", "-qm", "trusted classifier")
        before_sync = docs.git("rev-parse", "HEAD").decode().strip()
        scripts = Path("packaging/release")
        scripts.mkdir(parents=True)
        for name in ("bundle", "version", "icons", "installers"):
            (scripts / (name + ".py")).write_bytes(b"")
        (scripts / "sync_docs.py").write_bytes(b"def sync(): open('checked', 'w').close()")
        docs.git("add", "packaging")
        docs.git("commit", "-qm", "trusted sync checker")
        initial = self.base
        self.base = docs.git("rev-parse", "HEAD").decode().strip()
        pr, merge = self.merge()
        Path("event").write_text(json.dumps({"pull_request": pr}))
        env = dict(os.environ, RUNNER_TEMP=".", GITHUB_EVENT_PATH="event", GITHUB_SHA=merge,
                   GITHUB_OUTPUT="verdict", BASE_REF="main", BASE=self.base)

        def route(**changes):
            Path("verdict").write_text("")
            script = self.route.replace("python3 -I", "python -I") if os.name == "nt" else self.route
            subprocess.run(["bash", "-eo", "pipefail", "-c", script], env={**env, **changes}, check=True)
            return Path("verdict").read_text().strip()

        (scripts / "sync_docs.py").write_bytes(b"raise RuntimeError('untrusted checker')")
        self.assertEqual(route(), "mode=docs")
        self.assertTrue(Path("checked").exists())
        self.assertEqual(route(BASE=before_sync), "mode=full")
        self.assertEqual(route(BASE=initial), "mode=full")
        self.assertEqual(route(BASE_REF="other"), "mode=full")
        Path(".github/ci/test_routing.py").write_bytes(b"# changed")
        docs.git("add", ".github")
        docs.git("commit", "-qm", "changed policy tests")
        self.assertEqual(route(), "mode=full")
        classifier.write_bytes(b"raise RuntimeError('must not run')")
        docs.git("add", ".github")
        docs.git("commit", "-qm", "changed classifier")
        self.assertEqual(route(), "mode=full")

    def test_complete_merge(self):
        pr, merge = self.merge()
        self.assertEqual(docs.classify(pr, merge), {"README.md"})
        self.assertFalse(docs.classify(pr, self.base))
        self.assertFalse(docs.classify(dict(pr, changed_files=2), merge))
        with patch("docs.git", return_value=b"true\n"):
            self.assertFalse(docs.classify(pr, merge))

    def test_mixed(self):
        Path("go.mod").write_bytes(b"module changed\n")
        pr, merge = self.merge()
        self.assertFalse(docs.classify(dict(pr, changed_files=2), merge))

    def test_non_regular_or_ambiguous_changes(self):
        for row in (b":100644 100755 abc def M\0README.md\0", b":100644 000000 abc 000 D\0README.md\0",
                    b":100644 100644 abc def R100\0README.md\0README.zh-CN.md\0",
                    b":100644 100644 abc def M\0README.md", b":100644 120000 abc def T\0README.md\0"):
            with patch("docs.git", return_value=row):
                self.assertFalse(docs.edits("a", "b"))
        for path in ("CHANGELOG.md", "docs/architecture/embed.go", "packaging/release/bundle.py", "desktop/README.md"):
            self.assertNotIn(path, docs.ALLOWED)

    def test_invalid_document(self):
        for data in (b"", b"\xef\xbb\xbftext", b"bad\r\n", b"\xff", b"[a](no.md)", b"[a](#absent)"):
            Path("README.md").write_bytes(data)
            with self.assertRaises((ValueError, OSError)):
                docs.verify(Path("README.md"))
