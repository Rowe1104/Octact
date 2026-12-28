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
import retry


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

    @unittest.skipUnless(shutil.which("bash"), "Bash required for candidate diagnostics")
    def test_candidate_partial_attempt_fails_before_checkout(self):
        source = workflow("release")
        self.assertIn('echo "attempt=$GITHUB_RUN_ATTEMPT" >> "$GITHUB_OUTPUT"', source)
        self.assertIn("github.run_attempt == needs.plan.outputs.attempt", source)
        gate = source.split("\n  collect:")[1].split("      - uses: actions/checkout")[0]
        self.assertIn("github.triggering_actor != github.repository_owner || "
                      "github.run_attempt != needs.plan.outputs.attempt", gate)
        command = textwrap.dedent(gate.split("        run: |\n")[1])
        result = subprocess.run(["bash", "-eo", "pipefail", "-c", command], capture_output=True,
                                env=dict(os.environ, GITHUB_STEP_SUMMARY="/dev/null"))
        self.assertEqual(result.returncode, 1)
        self.assertIn(b"No publishable candidate", result.stdout)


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

        self.assertEqual(route(), "mode=docs")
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
