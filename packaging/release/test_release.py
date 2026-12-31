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
import installers
import icons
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
        version.git("tag", "v0.1.0")
        self.assertIn(sha, version.checked_notes("v0.1.0", sha))
        with self.assertRaises(ValueError):
            version.checked_notes("v0.2.0", sha)
        with self.assertRaises(ValueError):
            version.checked_notes("v0.1.0", "0" * 40)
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
        version.git("tag", "v1.0.0")
        version.checked_notes("v1.0.0", version.git("rev-parse", "HEAD"))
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

    def test_unpublished_tags_and_automation_commits(self):
        version.git("tag", "v0.1.0")
        self.commit("feat(release): new format")
        version.changelog(*version.plan(), write=True)
        self.commit("docs: prepare release")
        version.git("tag", "v0.1.1")
        self.commit("ci(release): publish tags automatically")
        version.git("tag", "v0.2.0")
        sha = version.git("rev-parse", "HEAD")
        self.assertEqual(version.plan({"v0.1.0"})[:2], ("v0.1.0", "v0.2.0"))
        self.assertIn(sha, version.planned_notes("v0.2.0", sha, {"v0.1.0"}))
        with self.assertRaises(ValueError):
            version.plan({"v0.9.9"})
        with self.assertRaises(ValueError):
            version.planned_notes("v0.2.0", sha, {"v0.1.0", "v0.2.0"})
        self.commit("fix: missing generated row")
        version.git("tag", "-f", "v0.2.0")
        with self.assertRaisesRegex(ValueError, "review CHANGELOG"):
            version.planned_notes("v0.2.0", version.git("rev-parse", "HEAD"), {"v0.1.0"})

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

    def test_windows_cli_manifest(self):
        for exe in ("octact-cli.exe", "octact.exe", "Octact.exe", "OctactDesktop.exe"):
            files = dict.fromkeys([exe, "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json",
                                   "desktop/index.html", "desktop/octact-mark.svg",
                                   "desktop/assets/a.js", "desktop/assets/a.css"], b"sample")
            files[bundle.MANIFEST] = bundle.sums(files)
            if exe == "octact-cli.exe":
                bundle.validate_payload(files, exe)
            else:
                with self.assertRaises(ValueError):
                    bundle.validate_payload(files, exe)

    def test_sums(self):
        tag = "v1.0.0"
        data = dict.fromkeys(bundle.asset_names(tag), b"test")
        for name in data:
            Path(name).write_bytes(data[name])
        checksum = bundle.sums(data)
        self.assertEqual(len(checksum.splitlines()), 11)
        for bad in [checksum + checksum, checksum.replace(b"\n", b"\r\n"), checksum[:-1],
                    checksum.replace(b"  ", b" "), checksum.upper()]:
            Path("SHA256SUMS").write_bytes(bad)
            with self.assertRaises(ValueError):
                bundle.check_assets(Path("."), tag)
        Path("SHA256SUMS").write_bytes(checksum)
        self.assertEqual(len(bundle.check_assets(Path("."), tag)), 12)
        Path("extra").touch()
        with self.assertRaises(ValueError):
            bundle.check_assets(Path("."), tag)

    def test_static_cli_archive_matches_deb(self):
        Path("README.md").write_bytes("说明".encode())
        for arch in ("amd64", "arm64"):
            payload = {"octact": arch.encode(), "LICENSE": b"license", "SBOM.json": b"{}",
                       "THIRD_PARTY_NOTICES.txt": b"notices"}
            deb = installers.deb(payload, "cli", "v1.0.0", arch)
            files = installers.read_deb(deb, "cli", "v1.0.0", arch)
            data = bundle.portable_cli(files)
            self.assertEqual(data, bundle.portable_cli(payload))
            bundle.verify_portable(data, payload)
            entries = bundle.unpack(data, "linux")
            checksum = entries.pop("SHA256SUMS")
            self.assertEqual(entries, {**payload, "README.md": "说明".encode()})
            self.assertEqual(checksum, bundle.sums(entries))
            for change in ({"octact": b"other"}, {"extra": b"unexpected"}):
                with self.assertRaises(ValueError):
                    bundle.verify_portable(bundle.portable_cli({**files, **change}), payload)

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


class WindowsFinish(unittest.TestCase):
    def test_only_compiler_copy_has_utf8_bom(self):
        source = Path("packaging/windows/setup.iss")
        original = source.read_bytes()
        self.assertFalse(original.startswith(b"\xef\xbb\xbf"))

        def compile_setup(args, *, cwd, check):
            data = (cwd / args[-1]).read_bytes()
            self.assertEqual(data, b"\xef\xbb\xbf" + original)
            self.assertIn("启动 Octact", data.decode("utf-8-sig"))
            index, data = (cwd / "payload.bin").read_bytes().split(b"\n", 1)
            self.assertEqual(data, b"execli")
            self.assertEqual([f["Path"] for f in json.loads(index)["Files"]], ["Octact.exe", "octact-cli.exe"])

        with patch.dict(os.environ, ISCC="ISCC"), patch.object(installers, "bootstrap", return_value={"setup-agent.exe": b"MZ"}), \
                patch.object(subprocess, "run", side_effect=compile_setup) as run:
            installers.windows(Path("Setup.exe"), {"Octact.exe": b"exe", "octact-cli.exe": b"cli"},
                               "desktop", "dev", "a"*40, "amd64")
            run.assert_called_once()
        self.assertEqual(source.read_bytes(), original)

    def test_desktop_only(self):
        script = Path(__file__).resolve().parents[1] / "windows/setup.iss"
        text = script.read_text(encoding="utf-8")
        for marker in ('Name: "en"', 'Name: "zhcn"', 'zhcn.LanguageID=$0804', '[CustomMessages]',
                       'en.Launch=Launch Octact', 'zhcn.Launch=启动 Octact',
                       'en.Shortcut=Create a desktop shortcut', 'zhcn.Shortcut=创建桌面快捷方式'):
            self.assertIn(marker, text)
        for key in ("Launch", "Shortcut", "ShortcutFailed", "LaunchDenied", "LaunchFailed",
                    "EmptyFolder", "PreviousLocation", "ExistingShortcut", "Busy", "Recovery", "StageFailed"):
            self.assertIn(f"CustomMessage('{key}')", text)
            for language in ("en", "zhcn"):
                self.assertEqual(text.count(f"{language}.{key}="), 1)
        # Mirror the edition-only ISPP conditionals, without invoking ISCC on Linux.
        desktop, cli = [], []
        branch = None
        for line in text.splitlines():
            if line == '#if Edition == "desktop"':
                branch = desktop
            elif line == "#else":
                branch = cli
            elif line == "#endif":
                branch = None
            elif branch is None:
                desktop.append(line)
                cli.append(line)
            else:
                branch.append(line)
        for marker in ("wpFinished", "FinishOption(CustomMessage('Launch'))", "FinishOption(CustomMessage('Shortcut'))",
                       "Result.Checked := True", "CurStep <> ssDone", "if WizardSilent then",
                       "{param:OCTACT_RELAUNCH|0}", "if not IsAdmin then", "ExecAsOriginalUser(",
                       "Elevated <> 0", "CreateProcessWithTokenW", "CreateShellLink(",
                       r'Type: files; Name: "{userdesktop}\Octact.lnk"'):
            self.assertIn(marker, "\n".join(desktop))
            self.assertNotIn(marker, "\n".join(cli))
        for edition in (cli, desktop):
            self.assertIn("CloseApplications=no", edition)
            self.assertIn("CloseApplicationsFilter=*.octact-no-close", edition)
            self.assertIn("RestartApplications=no", edition)
            self.assertIn("Result := ReserveUpgrade(Dir);", "\n".join(edition))

    def test_login_entry_ownership(self):
        text = Path("packaging/windows/setup.iss").read_text(encoding="utf-8")
        desktop = text.split("procedure RemoveLoginStartup;", 1)[1].split("end;", 1)[0]
        uninstall = text.split("procedure CurUninstallStepChanged", 1)[1]
        self.assertIn("Step <> usUninstall", uninstall)
        self.assertIn('#if Edition == "desktop"\n  RemoveLoginStartup;\n#endif', uninstall)
        self.assertLess(uninstall.index("Code <> 0"), uninstall.index("RemoveLoginStartup;"))
        self.assertIn("CompareText(Command,", desktop)
        self.assertIn("""Octact.exe') + '" --autostart""", desktop)
        self.assertIn("RegDeleteValue(HKCU, Key, 'Octact')", desktop)
        self.assertNotIn("RegWrite", desktop + uninstall)
        for arch in ("amd64", "arm64"):
            self.assertEqual(set(installers.control_files("cli", "dev", arch)), {"control"})
            scripts = installers.control_files("desktop", "dev", arch)
            for name in ("postinst", "postrm"):
                self.assertEqual(installers.file_mode(name), 0o755)
                self.assertTrue(scripts[name].startswith(b"#!/bin/sh\nset -eu\n"))
                self.assertNotIn(b"/home/", scripts[name])
            self.assertIn(b"if [ ! -L login ]", scripts["postinst"])
            self.assertIn(b"remove|purge", scripts["postrm"])

    def test_setup_readback(self):
        info = installers.binding("desktop", "dev", "a"*40, "amd64")
        header = b"MZ" + bytes(58) + (64).to_bytes(4, "little") + b"PE\0\0"
        header += info.rsplit(" ", 1)[0].encode("utf-16le") + b"zlb\x1a"
        data = header + json.dumps({"OctactInstaller": info, "files": [["Octact.exe", 3]]}).encode() + b"\nabc"
        self.assertEqual(installers.read_setup(data, info), {"Octact.exe": b"abc"})
        with self.assertRaises(ValueError):
            installers.read_setup(data[:-1], info)
        with self.assertRaises(ValueError):
            installers.read_setup(data, info.replace("desktop", "cli"))


class Catalog(Scratch):
    def test_installer_only(self):
        for arch in ("amd64", "arm64"):
            for kind in ("cli", "desktop"):
                files = {"octact": b"elf", "LICENSE": b"license"}
                if kind == "desktop":
                    files.update({"helper/" + name: name.encode() for name in installers.GUI_FILES})
                    # Fixture headers for the dependency-free release verifier.
                    for size in (16, 24, 32, 48, 64, 128, 256, 512):
                        files[f"hicolor/{size}x{size}/apps/octact.png"] = (
                            b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR" + size.to_bytes(4, "big") * 2 + b"\x08\x06")
                    files["hicolor/scalable/apps/octact.svg"] = (icons.BRAND / "octact-icon.svg").read_bytes()
                    for name in icons.TRAY.values():
                        files[name + ".png"] = (icons.BRAND / (name + ".png")).read_bytes()
                    layout = installers.linux_files(files, kind)
                    for key, value in files.items():
                        if key.startswith("helper/"):
                            self.assertEqual(layout["usr/libexec/octact/" + key.removeprefix("helper/")], value)
                            continue
                        prefix = "usr/share/icons/" if key.startswith("hicolor/") else "usr/lib/octact-desktop/"
                        self.assertEqual(layout[prefix + key], value)
                    self.assertIn(b"Icon=octact\nStartupWMClass=Octact\n",
                                  layout["usr/share/applications/Octact.desktop"])
                    path = "usr/share/icons/hicolor/16x16/apps/octact.png"
                    for wrong in (b"bad", None):
                        broken = layout.copy()
                        if wrong:
                            broken[path] = wrong
                        else:
                            del broken[path]
                        with patch.object(installers, "linux_files", return_value=broken):
                            bad = installers.deb(files, kind, "v1.2.3", arch)
                        with self.assertRaises(ValueError):
                            installers.read_deb(bad, kind, "v1.2.3", arch)
                else:
                    self.assertEqual(set(installers.linux_files(files, kind)),
                                     {"usr/bin/octact", "usr/share/doc/octact-cli/LICENSE"})
                blob = installers.deb(files, kind, "v1.2.3", arch)
                self.assertEqual(installers.read_deb(blob, kind, "v1.2.3", arch), files)
                with self.assertRaises(ValueError):
                    installers.read_deb(blob, kind, "v1.2.4", arch)
                with self.assertRaises(ValueError):
                    installers.read_deb(blob + b"extra", kind, "v1.2.3", arch)
                with self.assertRaises(ValueError):
                    installers.read_setup(b"PK" + bytes(200), "invalid")
            self.assertNotIn("Depends:", installers.control("cli", "dev", arch).decode())
            self.assertIn("gir1.2-webkit-6.0", installers.control("desktop", "dev", arch).decode())

    def test_release_names_and_source(self):
        tag = "v0.3.0"
        expected = {f"Octact-source-{tag}.zip"}
        for system, ext in (("windows", "-Setup.exe"), ("linux", ".deb")):
            for arch in ("amd64", "arm64"):
                expected.add(f"Octact-desktop-{tag}-{system}-{arch}{ext}")
                expected.add(f"Octact-cli-{tag}-{system}-{arch}{ext}")
        expected.update(f"Octact-cli-{tag}-linux-{arch}.tar.gz" for arch in ("amd64", "arm64"))
        self.assertEqual(bundle.asset_names(tag), expected)
        for fn in (bundle.filename, bundle.desktop_name):
            with self.assertRaises(ValueError):
                fn(tag, "windows", "386")
        with patch.object(subprocess, "check_output", return_value=b"archive"), self.assertRaises(ValueError):
            bundle.source_bundle("a"*40, lambda commit: b"modified")

    def test_skills_preserve_text_and_exclude_local_data(self):
        self.assertEqual(bundle.skills(), {})
        skill = Path("skills/octact-test/SKILL.md")
        skill.parent.mkdir(parents=True)
        skill.write_bytes("# 主机\n".encode())
        (skill.parent / "secret.key").write_bytes(b"private")
        self.assertEqual(bundle.skills(), {skill.as_posix(): skill.read_bytes()})
        self.assertTrue(bundle.skill_text().endswith(skill.read_bytes()))
        skill.write_bytes(b"\0")
        with self.assertRaises(ValueError):
            bundle.skills()


class FakeGitHub(Scratch):
    sha = "a" * 40
    tag = "v0.2.0"

    def setUp(self):
        super().setUp()
        self.user = {"login": publish.OWNER, "id": publish.OWNER_ID}
        self.author = self.user
        repo = {"id": publish.REPO_ID, "full_name": version.REPO}
        self.repo = dict(repo, permissions={"admin": True}, owner=self.user, default_branch="main")
        self.branch = dict(protected=True, commit={"sha": self.sha})
        self.ci = dict(id=1, head_sha=self.sha, head_branch="main", event="push", path=".github/workflows/ci.yml",
                       head_repository=repo, repository=repo, status="completed", conclusion="success")
        self.jobs = [dict(name=name, conclusion="success", head_sha=self.sha) for name in publish.CHECKS]
        self.run = dict(self.ci, id=5, workflow_id=42, run_attempt=1, actor=self.user,
                        triggering_actor=self.user, head_branch=self.tag, path=publish.WORKFLOW)
        self.assets = dict.fromkeys(bundle.asset_names(self.tag), b"demo")
        self.assets["SHA256SUMS"] = bundle.sums(self.assets)
        self.candidate = publish.Candidate(self.tag, self.sha, 5, 1, bundle.digest(self.assets["SHA256SUMS"]))
        self.item = dict(name=self.candidate.name, expired=False, id=6,
                         workflow_run=dict(id=5, head_sha=self.sha, head_branch=self.tag,
                                           repository_id=repo["id"], head_repository_id=repo["id"]))
        self.make_zip(self.assets)
        self.remote = []
        self.drafts = []
        self.writes = []
        self.reads = []
        self.refs = [{"ref": "refs/tags/" + self.tag}]
        self.latest = {}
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
                item = self.item
                return {"total_count": 1, "artifacts": [item]}
            if path.startswith("/actions/runs/1/jobs?"):
                return {"total_count": len(self.jobs), "jobs": self.jobs}
            if path.startswith("/releases?"):
                return self.drafts
            if path == "/releases/latest":
                return self.latest
            if path == "/releases/7/assets?per_page=100":
                return self.remote
            if path == "/releases/7":
                return self.drafts[0]
            if path == "/actions/artifacts/6/zip":
                self.assertTrue(binary)
                return self.data
            return {
                "/user": self.user, "": self.repo, "/branches/main": self.branch,
                "/immutable-releases": {"enabled": self.immutable},
                "/git/matching-refs/tags/v": self.refs,
                "/actions/workflows/release.yml": {"id": 42, "path": publish.WORKFLOW, "state": "active"},
                "/actions/runs/5": self.run,
                "/git/ref/tags/" + self.tag: {"object": {"sha": self.sha, "type": "commit"}},
            }[path]
        for required in self.required_reads():
            self.assertIn(required, self.reads)
        self.assertTrue(any(p.startswith("/actions/runs/1/jobs?") for p in self.reads))
        self.reads.clear()
        self.writes.append((method, path))
        if path == "/releases":
            self.drafts.append(dict(payload, id=7+len(self.drafts), author=self.author))
            return self.drafts[-1]
        if method == "PATCH":
            self.assertEqual(payload, {"draft": False, "make_latest": "true"})
            self.assertEqual(len(self.remote), len(self.assets))
            self.drafts[0].update(draft=False, immutable=True)
            self.latest = self.drafts[0]
        else:
            self.remote.append(dict(name=path.split("=")[1], state="uploaded", size=len(payload),
                                    digest="sha256:" + bundle.digest(payload)))


class Gates(FakeGitHub):
    def required_reads(self):
        return ["/user", "/branches/main", "/actions/runs/5", "/immutable-releases",
                "/git/matching-refs/tags/v", "/releases?per_page=100&page=1", "/git/ref/tags/" + self.tag]

    def execute(self, mode, rid=None):
        with patch.object(bundle, "verify_release"):
            publish.release(mode, self.candidate, "notes", rid)

    def test_read_only_preview_and_ci(self):
        self.execute("preview")
        env = dict(GITHUB_REPOSITORY=version.REPO, GITHUB_REF="refs/tags/" + self.tag, GITHUB_ACTIONS="true",
                   GITHUB_EVENT_NAME="push", GITHUB_REF_NAME=self.tag,
                   GITHUB_SHA=self.sha, GITHUB_ACTOR_ID=str(publish.OWNER_ID),
                   GITHUB_TRIGGERING_ACTOR=publish.OWNER, GITHUB_REF_PROTECTED="true",
                   GITHUB_WORKFLOW_SHA=self.sha, GITHUB_REPOSITORY_ID=str(publish.REPO_ID),
                   GITHUB_WORKFLOW_REF=f"{version.REPO}/{publish.WORKFLOW}@refs/tags/{self.tag}")
        with patch.object(publish, "planned_notes"), patch.object(publish.sync_docs, "sync") as check_docs:
            publish.ci(env)
            check_docs.assert_called_once_with(expected=self.tag)
            for key in env:
                with self.subTest(key=key), self.assertRaises(ValueError):
                    publish.ci({**env, key: "untrusted"})
        self.assertFalse(self.writes)

    def test_collect_one_attempt_only(self):
        env = dict(GITHUB_REF_NAME=self.tag, GITHUB_SHA=self.sha, GITHUB_RUN_ID="5", GITHUB_RUN_ATTEMPT="1")
        listing, payloads = [], {}
        for index, target in enumerate(bundle.TARGETS):
            path = Path(f"pair-{index}.zip")
            with zipfile.ZipFile(path, "w") as out:
                for fn in (bundle.filename, bundle.desktop_name):
                    out.writestr(fn(self.tag, *target), b"demo")
            data = path.read_bytes()
            name = f"packages-5-1-{self.sha}-" + "-".join(target)
            listing.append(dict(self.item, id=index, name=name, size_in_bytes=len(data),
                                digest="sha256:" + bundle.digest(data)))
            payloads[f"/actions/artifacts/{index}/zip"] = data

        def serve(path, *, binary=False):
            if binary:
                return payloads[path]
            return {"artifacts": listing, "total_count": len(listing)}

        with patch.object(publish, "api", side_effect=serve), patch.object(publish, "ci"), \
                patch.object(bundle, "source_bundle", return_value=b"demo"), patch.object(bundle, "verify_release"), \
                patch.object(bundle, "verify_installer", return_value={"octact": b"demo"}), \
                patch.object(bundle, "portable_cli", return_value=b"demo") as portable:
            publish.collect(Path("out"), env)
            self.assertEqual(portable.call_count, 2)
            self.assertEqual(bundle.check_assets(Path("out"), self.tag), self.assets)
            with self.assertRaises(ValueError):
                publish.collect(Path("retry"), dict(env, GITHUB_RUN_ATTEMPT="2"))
            with patch.dict(listing[0], digest="wrong"), self.assertRaises(ValueError):
                publish.collect(Path("invalid"), env)

    def test_parallel_candidate_and_main_job_boundaries(self):
        # Only protected main has a fixed job count. The candidate is verified
        # by workflow/run identity and the bound candidate, not step positions.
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
        later = publish.Candidate(self.tag, self.sha, 5, 2, self.candidate.checksum)
        with patch.dict(self.run, run_attempt=2):
            with self.assertRaises(ValueError):
                later.artifact()
            with patch.dict(self.item, name=later.name):
                self.assertEqual(later.artifact()[0], self.item["id"])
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
        self.assertEqual(len(self.writes), len(self.assets) + 1)
        self.remote.pop()
        with self.assertRaises(ValueError):
            self.execute("publish", 7)
        self.execute("draft")
        self.assertEqual(len(self.writes), len(self.assets) + 2)
        with self.assertRaises(ValueError):
            self.execute("publish", 9)
        for change in [{"name": "extra"}, {"digest": "bad"}, {"state": "starter"}, {"size": 1}]:
            with patch.dict(self.remote[0], change), self.assertRaises(ValueError):
                self.execute("draft")
        for change in [{"body": "other candidate"}, {"target_commitish": "other"}, {"draft": False}]:
            with patch.dict(self.drafts[0], change), self.assertRaises(ValueError):
                self.execute("publish", 7)
        self.assertEqual(len(self.writes), len(self.assets) + 2)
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
        self.refs.append({"ref": "refs/tags/v9.0.0"})
        with self.assertRaises(ValueError):
            self.execute("draft")
        self.assertEqual(len(self.writes), 2)

    def test_wrong_latest_stops_publication(self):
        self.execute("draft")
        def stale(path, *args, **kwargs):
            if path == "/releases/latest":
                return dict(self.latest, id=100)
            return self.fake(path, *args, **kwargs)

        with patch.object(publish, "api", side_effect=stale), self.assertRaises(ValueError):
            self.execute("publish", 7)
        self.assertEqual(self.writes.count(("PATCH", "/releases/7")), 1)


if __name__ == "__main__":
    unittest.main()
