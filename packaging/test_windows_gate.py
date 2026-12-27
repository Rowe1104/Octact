"""Decision and tamper tests only. Never supply fixture output to the native job."""
import hashlib
import io
import json
from pathlib import Path
import struct
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

import windows_native_tests as native
import windows_refusal as refusal
import windows_tray_probe as gate


FAIL = """tray control shell=1 taskbar=1 visible=1 notification_area=1 same_session=1 default_input=1 job=1
tray context shell_owns_taskbar=1 hung=0 remote_session=0 tray_hidden_policy=0 notification_state=6
tray control sta=1 owned=1 stock_icon=1 size=976
tray control queue=1
tray control identity=hwnd flags=3
tray control stage=add ok=0 error_hint=2147500037
tray control identity=guid flags=35
tray control stage=add ok=0 error_hint=2147500037
tray host native=43620 wow=0 shell_host=43620 shell_wow=0 same_logon=1 elevated=1 shell_elevated=1 job_ui=0
tray host interactive=1 drive_type=3
tray host client_cbs=1 xaml_cbs=1 client_core=1 monitors=1
"""
SUCCESS = FAIL.split("tray control identity=")[0] + "tray control identity=hwnd flags=3\n" + "".join(
    f"tray control stage={s} ok=1 error_hint=0\n" for s in ("add", "version", "modify", "delete"))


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
            self.assertEqual(gate.select_mode(arch, allow, probe), "desktop")
            probe.assert_called_once_with(arch)
        probe = Mock(side_effect=[(3, FAIL), (3, FAIL.replace(" wow=0 ", " wow=34404 "))])
        self.assertEqual(gate.select_mode("arm64", True, probe), "refusal")
        self.assertEqual([c.args for c in probe.call_args_list], [("arm64",), ("amd64",)])
        for arch, allow in (("amd64", True), ("arm64", False)):
            with self.assertRaises(RuntimeError):
                gate.select_mode(arch, allow, Mock(return_value=(3, FAIL)))
        for bad in [(0, FAIL), (3, SUCCESS), (2, FAIL), (0, SUCCESS[:-56]), (3, ""), (3, FAIL + SUCCESS),
                    (0, SUCCESS.replace("queue=1", "queue=0")), (0, SUCCESS + FAIL)]:
            with self.assertRaises(RuntimeError):
                gate.select_mode("arm64", True, Mock(return_value=bad))
        for second in [(0, SUCCESS), (3, FAIL.replace("monitors=1", "monitors=2")),
                       subprocess.TimeoutExpired("SDK", 20), FileNotFoundError()]:
            with self.assertRaises((RuntimeError, subprocess.TimeoutExpired, FileNotFoundError)):
                gate.select_mode("arm64", True, Mock(side_effect=[(3, FAIL), second]))

    def test_no_missing_duplicate_or_altered_records(self):
        lines = FAIL.splitlines(keepends=True)
        for index in range(len(lines)):
            for new in ("", lines[index] * 2, "prefix " + lines[index]):
                self.assertFalse(gate.rejected("arm64", (3, "".join(lines[:index] + [new] + lines[index+1:]))))
        for field in ("shell", "taskbar", "visible", "notification_area", "same_session", "default_input",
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
            with self.subTest(bad=bad), patch.multiple(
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
