"""Decision and tamper tests only. Never supply fixture output to the native job."""
import _winapi
import ctypes
import hashlib
import io
import json
import os
from pathlib import Path
import runpy
import struct
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import MagicMock, Mock, patch
import zipfile

import windows_artifacts as artifacts
import windows_native_tests as native
import windows_refusal as refusal
import windows_smoke
import windows_tray_probe as gate


AREA = "present=1 lookup_error=0 scan_readable=1 witness=1 matches=1 agrees=1 owner=1 visible=1 rect=1 width=120 height=48"
ABSENT = "present=0 lookup_error=0 scan_readable=1 witness=1 matches=0 agrees=1 owner=-1 visible=-1 rect=0 width=-1 height=-1"
FAIL = f"""tray control shell=1 taskbar=1 visible=1 same_session=1 default_input=1 job=1
tray layout bar_rect=1 bar_width=1920 bar_height=48 {AREA}
tray context shell_owns_taskbar=1 hung=0 remote_session=0 tray_hidden_policy=0 notification_state=6
tray control sta=1 owned=1 stock_icon=1 size=976
tray control queue=1
tray control identity=hwnd flags=3
tray control stage=add ok=0 error_hint=2147500037
tray control identity=guid flags=35
tray control stage=add ok=0 error_hint=2147500037
tray host native=43620 wow=0 shell_host=43620 shell_wow=0 same_logon=1 elevated=1 shell_elevated=1 job_ui=0
tray host interactive=1 drive_type=3 explorer=1
tray host client_cbs=1 xaml_cbs=1 client_core=1 monitors=1
"""
SUCCESS = FAIL.split("tray control identity=")[0] + "tray control identity=hwnd flags=3\n" + "".join(
    f"tray control stage={s} ok=1 error_hint=0\n" for s in ("add", "version", "modify", "delete"))


class ArtifactTests(unittest.TestCase):
    @staticmethod
    def fixture(files, arch):
        image = b"MZ" + bytes(58) + struct.pack("<I4sH", 64, b"PE\0\0", 0x8664)
        path = files.root / "probe.exe"
        path.write_bytes(image)
        return path, artifacts.identity(path), hashlib.sha256(image).hexdigest()

    def test_real_sharing_violations_never_relaunch(self):
        # Lock our own synthetic file after the one execution boundary.
        # FILE_SHARE_READ permits the digest but prevents deletion.
        for share in (0, 1):
            for persistent in (False, True):
                with self.subTest(share=share, persistent=persistent), tempfile.TemporaryDirectory() as parent:
                    paths, locks = [], []

                    def build(files, arch):
                        result = self.fixture(files, arch)
                        paths.append(result[0])
                        return result

                    def launch(args, timeout):
                        locks.append(_winapi.CreateFile(str(args[0]), _winapi.GENERIC_READ, share,
                                                       0, _winapi.OPEN_EXISTING, 0, 0))
                        return subprocess.CompletedProcess(args, 3, b"fixture\n", b"")

                    def release(delay):
                        if not persistent:
                            _winapi.CloseHandle(locks.pop())

                    log = io.StringIO()
                    # Advance a test clock only. Exercise actual Win32 sharing
                    # errors with and without release before the next attempt.
                    clock = Mock(monotonic=Mock(side_effect=(i / 4 for i in range(20))), sleep=release)
                    try:
                        with patch.object(tempfile, "tempdir", parent), patch.object(artifacts, "time", clock), \
                                patch.object(gate, "build", build), patch.object(sys, "stdout", io.StringIO()) as trace, \
                                patch.object(gate, "execute_once", side_effect=launch) as execute:
                            if persistent:
                                with self.assertRaises(artifacts.VerificationError):
                                    gate.run("amd64", False, log)
                                self.assertNotIn("cleanup=complete", log.getvalue())
                            else:
                                self.assertEqual(gate.run("amd64", False, log), (3, "fixture\n"))
                                self.assertIn("cleanup=complete", log.getvalue())
                                self.assertFalse(paths[0].parent.exists())
                            execute.assert_called_once()
                            self.assertIn("stage=" + ("cleanup" if share else "post-digest"), trace.getvalue())
                            self.assertIn("winerror=32", trace.getvalue())
                    finally:
                        for handle in locks:
                            _winapi.CloseHandle(handle)

    def test_mutation_denial_stderr_and_log_failures(self):
        for fault in ("post-digest", "read-denied", "stderr", "log-write", "log-flush", "short-write"):
            with self.subTest(fault=fault), patch.object(sys, "stdout", io.StringIO()) as trace:
                log = Mock()
                log.write.side_effect = len
                if fault == "short-write":
                    log.write.side_effect = lambda s: len(s) - 1
                if fault.startswith("log-"):
                    getattr(log, fault[4:]).side_effect = ctypes.WinError(5)

                def launch(args, timeout):
                    if fault == "post-digest":
                        args[0].write_bytes(args[0].read_bytes() + b"changed")
                    return subprocess.CompletedProcess(args, 3, b"fixture\n", b"unexpected" if fault == "stderr" else b"")

                read_file = artifacts.read_file

                def read(path, identity):
                    if fault == "read-denied" and run.called:
                        raise ctypes.WinError(5)
                    return read_file(path, identity)

                with patch.object(gate, "build", self.fixture), patch.object(gate, "execute_once", side_effect=launch) as run, \
                        patch.object(artifacts, "read_file", side_effect=read) as reader:
                    with self.assertRaises(artifacts.VerificationError):
                        gate.run("amd64", False, log)
                    run.assert_called_once()
                    stage = {"read-denied": "post-digest", "short-write": "log-write"}.get(fault, fault)
                    self.assertIn("stage=" + stage, trace.getvalue())
                    if fault == "read-denied":
                        self.assertEqual(reader.call_count, 2)
                        self.assertIn("winerror=5", trace.getvalue())

    def test_replacement_cannot_satisfy_retry(self):
        with artifacts.workspace("test-replace-") as files, patch.object(sys, "stdout", io.StringIO()):
            path, info, _ = self.fixture(files, "amd64")

            def replace(delay):
                before = path.rename(files.root / "original")
                path.write_bytes(before.read_bytes())

            with patch.object(artifacts.time, "sleep", replace), \
                    patch.object(artifacts, "read_file", side_effect=ctypes.WinError(32)) as read:
                with self.assertRaisesRegex(RuntimeError, "changed"):
                    files.read(path, info, "post-digest")
                read.assert_called_once()

    def test_process_close_failure(self):
        process = MagicMock()
        process.communicate.return_value = b"fixture", b""
        process._handle.Close.side_effect = ctypes.WinError(6)
        with patch.object(sys, "stdout", io.StringIO()), patch.object(subprocess, "Popen", return_value=process) as start:
            with self.assertRaisesRegex(artifacts.VerificationError, "process-handle-close .*winerror=6"):
                artifacts.execute_once(["fixture"], 1)
            start.assert_called_once()
            process._handle.Close.assert_called_once()


class DecisionTests(unittest.TestCase):
    def test_pe_mismatch_and_truncation(self):
        for target, other, machine in (("arm64", "amd64", 0xaa64), ("amd64", "arm64", 0x8664)):
            header = b"MZ" + bytes(58) + struct.pack("<I4sH", 64, b"PE\0\0", machine)
            self.assertTrue(gate.matches_pe(header, target))
            self.assertFalse(gate.matches_pe(header, other))
            for damaged in (header[1:], header[:-1], header.replace(b"PE", b"ZZ"), b""):
                self.assertFalse(gate.matches_pe(damaged, target))

    def test_runner_scope(self):
        env = dict(GITHUB_ACTIONS="true", RUNNER_OS="Windows", RUNNER_ARCH="ARM64",
                   RUNNER_ENVIRONMENT="github-hosted", OCTACT_ARM_GATE="true", GOOS="windows", GOARCH="arm64")
        os = dict(major=10, build=26200, product_type=1)
        self.assertTrue(gate.eligible(env, SimpleNamespace(**os)))
        for key in env:
            self.assertFalse(gate.eligible({**env, key: ""}, SimpleNamespace(**os)))
        for field, value in (("product_type", 3), ("build", 19045), ("major", 6)):
            self.assertFalse(gate.eligible(env, SimpleNamespace(**{**os, field: value})))

    def test_modes_and_exits(self):
        for arch, allow in (("amd64", False), ("arm64", True), ("arm64", False)):
            probe = Mock(return_value=(0, SUCCESS))
            self.assertEqual(gate.select_mode(gate.collect(arch, (1,) if allow else None, probe)), "desktop")
            probe.assert_called_once_with(arch)
        probe = Mock(side_effect=[(3, FAIL), (3, FAIL.replace(" wow=0 ", " wow=34404 "))])
        self.assertEqual(gate.select_mode(gate.collect("arm64", (1,), probe)), "refusal")
        self.assertEqual([c.args for c in probe.call_args_list], [("arm64",), ("amd64",)])
        for arch, allow in (("amd64", True), ("arm64", False)):
            with self.assertRaises(RuntimeError):
                gate.select_mode(gate.collect(arch, (1,) if allow else None, Mock(return_value=(3, FAIL))))
        for bad in [(0, FAIL), (3, SUCCESS), (2, FAIL), (0, SUCCESS[:-56]), (3, ""), (3, FAIL + SUCCESS),
                    (0, SUCCESS.replace("queue=1", "queue=0")), (0, SUCCESS + FAIL)]:
            with self.assertRaises(RuntimeError):
                gate.select_mode(gate.collect("arm64", (1,), Mock(return_value=bad)))
        for second in [(0, SUCCESS), (3, FAIL.replace("monitors=1", "monitors=2")),
                       subprocess.TimeoutExpired("SDK", 20), FileNotFoundError()]:
            with self.assertRaises((RuntimeError, subprocess.TimeoutExpired, FileNotFoundError)):
                gate.select_mode(gate.collect("arm64", (1,), Mock(side_effect=[(3, FAIL), second])))

    def test_layout_observation_and_verdict_are_separate(self):
        hidden = AREA.replace("visible=1", "visible=0")
        empty = AREA.replace("width=120 height=48", "width=0 height=0")
        for layout in (AREA, hidden, empty, hidden.replace("width=120", "width=0"), ABSENT):
            result = (3, FAIL.replace(AREA, layout))
            self.assertEqual(gate.select_mode(gate.collect("arm64", (1,), Mock(return_value=result))), "refusal")
        for layout in (AREA.replace("owner=1", "owner=0"), hidden.replace("owner=1", "owner=-1"),
                       empty.replace("rect=1", "rect=0"), AREA.replace("width=120", "width=-1"),
                       AREA.replace("matches=1", "matches=2"), ABSENT.replace("lookup_error=0", "lookup_error=5"),
                       ABSENT.replace("scan_readable=1", "scan_readable=0"), ABSENT.replace("witness=1", "witness=0"),
                       ABSENT.replace("matches=0", "matches=1"), ABSENT.replace("visible=-1", "visible=0"),
                       ABSENT.replace("agrees=1", "agrees=0"), "notification_area=0"):
            bad = (3, FAIL.replace(AREA, layout))
            with self.subTest(layout=layout):
                probe = Mock(return_value=bad)
                evidence = gate.collect("arm64", (1,), probe)
                self.assertEqual(probe.call_count, 2)
                self.assertEqual(evidence.observation, (1,))
                with self.assertRaises(RuntimeError):
                    gate.select_mode(evidence)
        for first, second in ((AREA, hidden), (hidden, empty), (empty, ABSENT), (None, AREA), (ABSENT, None)):
            evidence = gate.collect("arm64", (1,), Mock(side_effect=[
                (3, FAIL.replace(AREA, item)) if item else None for item in (first, second)]))
            self.assertEqual(evidence.observation, (1,))
            with self.assertRaises(RuntimeError):
                gate.select_mode(evidence)

    def test_no_missing_duplicate_or_altered_records(self):
        lines = FAIL.splitlines(keepends=True)
        for index in range(len(lines)):
            for new in ("", lines[index] * 2, "prefix " + lines[index]):
                self.assertFalse(gate.rejected("arm64", (3, "".join(lines[:index] + [new] + lines[index+1:]))))
        for field in ("shell", "taskbar", "visible", "explorer", "bar_rect", "same_session", "default_input",
                      "owned", "queue", "same_logon", "interactive", "stock_icon", "sta", "client_cbs"):
            self.assertFalse(gate.rejected("arm64", (3, FAIL.replace(field + "=1", field + "=0"))))
        for old, new in (("hwnd", "guid"), ("ok=0", "ok=1"), ("add", "version"), ("43620", "34404"),
                         (" wow=0", " wow=34404"), ("job_ui=0", "job_ui=1"), ("2147500037", "4294967296")):
            self.assertFalse(gate.rejected("arm64", (3, FAIL.replace(old, new, 1))))
        self.assertTrue(gate.rejected("arm64", (3, FAIL.replace("2147500037", "0"))))

    def test_native_safety_cases_required(self):
        events = [f"--- PASS: {name} (0.10s)\n".encode() for name in native.CASES]
        with patch.object(sys, "stdout", SimpleNamespace(buffer=io.BytesIO())):
            native.verify(events)
            for bad in [events[:-1], events * 2, [events[0].replace(b"PASS", b"SKIP"), *events[1:]],
                        [*events, events[0].replace(b"PASS", b"FAIL")]]:
                with self.assertRaises(RuntimeError):
                    native.verify(bad)

    def test_collection_precedes_verdict_and_never_publishes_unknown(self):
        # Driver-only fixtures. No binaries, actual CI outputs or desktop
        # processes are used. Exercise the same entry point and cleanup.
        script = Path(__file__).resolve().with_name("test_desktop.py")
        hidden = (3, FAIL.replace(AREA, AREA.replace("visible=1", "visible=0")))
        unknown = (3, FAIL.replace("rect=1 width", "rect=0 width"))
        for first, second, fault in (
                (hidden, hidden, None), (unknown, unknown, None), (hidden, (0, SUCCESS), None),
                (FileNotFoundError(), hidden, None), (hidden, subprocess.TimeoutExpired("SDK", 20), None),
                (hidden, artifacts.VerificationError("stage=cleanup error=PermissionError winerror=32 errno=13"), None),
                (hidden, hidden, "job"), (hidden, hidden, "changed"), (hidden, hidden, "mixed")):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as temp:
                root = Path(temp).resolve()
                (root / "dist").mkdir()
                archive = root / "dist/Octact-desktop-windows-arm64.zip"
                with zipfile.ZipFile(archive, "x") as package:
                    package.writestr("fixture", "unit test")
                stages = []

                def observe(stage, wait_for, paint, save, anchor):
                    self.assertEqual(anchor, (1,))
                    stages.append(stage)
                    if fault == "job":
                        raise RuntimeError("unfinished job")
                    if fault == "changed":
                        archive.write_bytes(b"changed")
                    if fault == "mixed":
                        (root / "dist/window-ready.png").touch()

                env = dict(GOOS="windows", GOARCH="arm64", GITHUB_SHA="1" * 40,
                           GITHUB_OUTPUT=str(root / "output"), GITHUB_STEP_SUMMARY=str(root / "summary"))
                previous = Path.cwd()
                try:
                    os.chdir(root)
                    with patch.dict(os.environ, env), patch.object(sys, "stdout", io.StringIO()), \
                            patch.object(sys, "argv", [str(script), "--windows-ci"]), \
                            patch.object(gate, "eligible", return_value=True), \
                            patch.object(refusal, "session", return_value=(1,)), \
                            patch.object(gate, "run", side_effect=[first, second]) as run, \
                            patch.object(windows_smoke, "smoke", side_effect=observe):
                        if first == second == hidden and not fault:
                            runpy.run_path(str(script), run_name="__main__")
                            self.assertEqual((root / "output").read_text().strip(), "mode=refusal")
                            self.assertIn("Item 261", (root / "summary").read_text(encoding="utf8"))
                            self.assertFalse(archive.exists())
                        else:
                            with self.assertRaises(RuntimeError):
                                runpy.run_path(str(script), run_name="__main__")
                            self.assertFalse((root / "output").exists())
                        self.assertEqual([call.args[0] for call in run.call_args_list], ["arm64", "amd64"])
                        self.assertEqual(len(stages), 1)
                        self.assertFalse(stages[0].exists())
                finally:
                    os.chdir(previous)


class RefusalTests(unittest.TestCase):
    def test_disk_tampering(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for directory in ("identity", "audit"):
                (root / directory).mkdir()
            for name in ("identity", "inbound_peers", "outbound_peers"):
                (root / "identity" / name).touch()
            policy = Path("core/internal/runtime/default.go").read_text(encoding="utf8").split(chr(96))[1].encode()
            event = dict(direction="local", generation=3, method="admin.pause", result_code="ERR_REMOTE_PAUSED",
                         stage="pause", time_ms=100)
            receipt = json.dumps(event, separators=(",", ":")).encode() + b"\n"
            record = dict(ts=101, seq=1, direction="local", subject="sub_" + "1"*16, method="admin.pause",
                          request_id="pause", policy_generation=3, stage="pause", duration_ms=0, bytes=0,
                          result_code="ERR_REMOTE_PAUSED", prev_hash="0"*64)
            record["hash"] = hashlib.sha256(json.dumps(record, separators=(",", ":")).encode()).hexdigest()
            files = {"stop": b"paused\n", "installed": b"1\n", "policy.yaml": policy, "pause.audit": receipt.ljust(4096),
                     "audit/.audit-tip": record["hash"].encode(),
                     "audit/audit-2026-01-01-0001.jsonl": json.dumps(record, separators=(",", ":")).encode() + b"\n"}
            for name, data in files.items():
                (root / name).write_bytes(data)
            self.assertEqual(refusal.stored(root, 99), record["hash"].encode())
            with self.assertRaises(RuntimeError):
                refusal.stored(root, 101)
            for name, data in files.items():
                for bad in (data + b"\n", data.replace(b"enabled: false", b"enabled: true")
                            if name == "policy.yaml" else b""):
                    (root / name).write_bytes(bad)
                    with self.assertRaises((RuntimeError, ValueError)):
                        refusal.stored(root, 99)
                (root / name).write_bytes(data)
            for extra in ("webview", "identity/inbound_peers.recovery", "audit/extra"):
                (root / extra).touch()
                with self.assertRaises(RuntimeError):
                    refusal.stored(root, 99)
                (root / extra).unlink()

    def test_observation_failures_never_dismiss(self):
        for bad in ("exit", "session", "workbench", "no indicator", "socket", "timeout", "wrong stage",
                    "extra process", "replaced", "audit", "dialog", "none"):
            with self.subTest(bad=bad), patch.object(sys, "stdout", io.StringIO()), patch.multiple(
                    refusal, session=Mock(return_value=bad != "session"),
                    windows=Mock(side_effect=lambda p, k, *args: [4] if k == "#32770" or bad == "workbench" else []),
                    owned=Mock(return_value=None if bad == "no indicator" else (3, 4)),
                    endpoints=Mock(side_effect=RuntimeError if bad == "socket" else None),
                    members=Mock(return_value={2}), group=Mock(return_value=(4, 1) if bad == "extra process" else (3, 1)),
                    stored=Mock(side_effect=RuntimeError if bad == "audit" else None),
                    dialog=Mock(side_effect=[RuntimeError()] if bad == "dialog" else [1, 2 if bad == "replaced" else 1]),
                    user=Mock(), _winapi=Mock()):
                refusal._winapi.WaitForSingleObject.return_value = 258 if bad == "timeout" else 0
                refusal._winapi.GetExitCodeProcess.return_value = 64 if bad == "wrong stage" else 65
                args = (None, None, 1, 2, lambda: bad != "exit", True, 0)
                if bad == "none":
                    refusal.observe(*args)
                    refusal.user.PostMessageW.assert_called_once()
                else:
                    with self.assertRaises(RuntimeError):
                        refusal.observe(*args)
                    refusal.user.PostMessageW.assert_not_called()


if __name__ == "__main__":
    unittest.main(verbosity=2)
