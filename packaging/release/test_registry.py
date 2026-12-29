"""Offline checks for the manual installation form of server.json."""
import json
from pathlib import Path
import unittest

from bundle import unique
from version import REPO, STABLE


class Registry(unittest.TestCase):
    def test_publication_checks_live_main_before_release(self):
        path = Path(__file__).resolve().parents[2] / ".github/workflows/publish-mcp.yml"
        steps = path.read_text(encoding="utf-8").split("\n      - ")
        gate, = [step for step in steps if "git rev-parse" in step]
        self.assertIn("if: ${{ !inputs.dry_run }}", gate)
        check = 'test "$(gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/main" --jq .object.sha)" = "$GITHUB_SHA"'
        self.assertLess(gate.index("git rev-parse"), gate.index(check))
        self.assertLess(gate.index(check), gate.index("/releases/tags/"))

    def test_manual_installation(self):
        root = Path(__file__).resolve().parents[2]
        data = json.loads((root / "server.json").read_bytes().decode(), object_pairs_hook=unique)
        self.assertEqual(data["$schema"], "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json")
        self.assertEqual(data["name"], "io.github." + REPO.lower())
        self.assertEqual(data["title"], "Octact")
        self.assertTrue(0 < len(data["description"].strip()) <= len(data["description"]) <= 100)
        tag = "v" + data["version"]
        self.assertIsNotNone(STABLE.fullmatch(tag))
        self.assertEqual((root / "CHANGELOG.md").read_text(encoding="utf-8").splitlines()[2], "## " + tag)
        repo = "https://github.com/" + REPO
        self.assertEqual(data["repository"], {"url": repo, "source": "github"})
        self.assertEqual(data["websiteUrl"], repo + "/blob/main/docs/cli/SKILL.md")
        self.assertTrue((root / "docs/cli/SKILL.md").is_file())
        self.assertFalse({"packages", "remotes"} & data.keys())
