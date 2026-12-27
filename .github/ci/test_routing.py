"""Offline routing tests, including real git trees and the required Linux verdict."""
import ast
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from unittest.mock import patch

import docs
import retry


def workflow(name):
    return Path(f".github/workflows/{name}.yml").read_text(encoding="utf-8")


class Routing(unittest.TestCase):
    def test_required_contexts_and_labels(self):
        module = ast.parse(Path("packaging/release/publish.py").read_bytes())
        required, = [ast.literal_eval(n.value) for n in module.body
                     if isinstance(n, ast.Assign) and n.targets[0].id == "CHECKS"]
        for name, event in [("ci", "push"), ("pr", "pull_request"), ("release", "workflow_dispatch")]:
            source = workflow(name)
            self.assertIn("name: " + retry.SOURCES[event][1] + "\n", source)
            jobs = re.findall(r"^  (\w+):$", source.split("\njobs:\n")[1], re.M)
            matrix = "desktop" if name == "release" else "native"
            jobs.remove(matrix)
            labels = dict.fromkeys(jobs, "ubuntu-24.04")
            for row in re.findall(r"^          - \{(.+)\}$", source, re.M):
                values = [item.split(": ")[1] for item in row.split(", ")]
                labels[matrix + " (" + ", ".join(values) + ")"] = values[0]
            self.assertEqual(labels, retry.expected(event))
            if matrix == "native":
                self.assertEqual(set(labels) - {"classify"}, required)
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
        guards = re.findall(r"        run: \|\n((?:          .+\n)+)", pr)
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

    def test_build_and_release_boundaries(self):
        release = workflow("release")
        self.assertIn("publish.py ci", release.split("\n  build:")[0])
        self.assertEqual(release.count("    needs: plan\n"), 2)
        self.assertIn("needs: [plan, build, desktop]", release)
        self.assertEqual(release.count("          cache: false"), 2)
        self.assertNotIn("actions/cache@", release)
        self.assertIn("window evidence PASS", release)
        retry_source = workflow("retry")
        for forbidden in ("download-artifact", "actions/cache", "secrets.", "head_sha", "contents: write"):
            self.assertNotIn(forbidden, retry_source)
        self.assertIn("ref: ${{ github.sha }}", retry_source)
        self.assertIn("actions: write", retry_source)
        for name in ("go", "native"):
            action = Path(f".github/actions/{name}/action.yml").read_text()
            key, = re.findall(r"^        key: (.+)$", action, re.M)
            for part in ("github.event_name", "runner.os", "runner.arch", "hashFiles",
                         "go.sum" if name == "go" else "pnpm-lock.yaml"):
                self.assertIn(part, key)
            self.assertNotIn("cache-hit", action)


class Classification(unittest.TestCase):
    def setUp(self):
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
                    b":100644 100644 abc def R100\0README.md\0README.en.md\0",
                    b":100644 100644 abc def M\0README.md", b":100644 120000 abc def T\0README.md\0"):
            with patch("docs.git", return_value=row):
                self.assertFalse(docs.edits("a", "b"))
        for path in ("CHANGELOG.md", "docs/desktop.md", "docs/easytier.md", "docs/architecture/interfaces.md",
                     "docs/architecture/v1.schema.json", "packaging/release/desktop.md", "desktop/README.md"):
            self.assertNotIn(path, docs.ALLOWED)

    def test_invalid_document(self):
        for data in (b"", b"\xef\xbb\xbftext", b"bad\r\n", b"\xff", b"[a](no.md)", b"[a](#absent)"):
            Path("README.md").write_bytes(data)
            with self.assertRaises((ValueError, OSError)):
                docs.verify(Path("README.md"))
