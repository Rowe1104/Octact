"""Evidence for a failed, isolated Windows startup. No recovery or CLI calls."""
import _winapi
import ctypes as c
from ctypes import wintypes as w
import hashlib
import json
import os
from pathlib import Path
import re
import struct
import subprocess
import tempfile
import time

from windows_smoke import callback, kernel, launched, owned, user, windows

ip_helper = c.WinDLL("iphlpapi.dll", winmode=0x800)  # LOAD_LIBRARY_SEARCH_SYSTEM32


def require(condition, stage):
    if not condition:
        raise RuntimeError("refusal evidence: " + stage)


def session(pid):
    """Bind the probes and both packaged processes to the same live Shell."""
    user.GetShellWindow.restype = user.FindWindowW.restype = w.HWND
    shell = user.GetShellWindow()
    tray = user.FindWindowW("Shell_TrayWnd", None)
    owner, desktop, sid = w.DWORD(), w.DWORD(), w.DWORD()
    require(shell and tray and user.IsWindowVisible(w.HWND(tray)) and
            user.GetWindowThreadProcessId(w.HWND(tray), c.byref(owner)) and
            user.GetWindowThreadProcessId(w.HWND(shell), c.byref(desktop)) and
            owner.value == desktop.value != 0, "taskbar ownership")
    require(kernel.ProcessIdToSessionId(pid, c.byref(sid)) and sid.value not in (0, 0xffffffff)
            and sid.value == kernel.WTSGetActiveConsoleSessionId(), "console")
    user.OpenInputDesktop.restype = w.HANDLE
    desk = user.OpenInputDesktop(0, False, 1)  # DESKTOP_READOBJECTS
    require(desk, "input desktop")
    try:
        name, length = c.create_unicode_buffer(64), w.DWORD()
        require(user.GetUserObjectInformationW(w.HANDLE(desk), 2, name, c.sizeof(name), c.byref(length))
                and name.value.lower() == "default", "default input desktop")
    finally:
        user.CloseDesktop(w.HANDLE(desk))
    return shell, tray, owner.value, sid.value


def endpoints(pids):
    # IP Helper owner-PID tables, both families. Do not log addresses,
    # ports or PIDs. A short/unknown table must never count as empty.
    ip = ip_helper
    for query, family, kind, stride in (
            (ip.GetExtendedTcpTable, 2, 3, 24), (ip.GetExtendedTcpTable, 23, 3, 56),
            (ip.GetExtendedUdpTable, 2, 1, 12), (ip.GetExtendedUdpTable, 23, 1, 28)):
        size = w.DWORD(1024 * 1024)
        buf = c.create_string_buffer(size.value)
        require(query(buf, c.byref(size), False, family, kind, 0) == 0, "endpoint query")
        count, = struct.unpack_from("<I", buf)
        require(4 + count * stride <= size.value <= len(buf), "endpoint size")
        for i in range(count):
            owner, = struct.unpack_from("<I", buf, (i + 1) * stride)
            require(owner not in pids, "network endpoint")


def group(job):
    info = (w.DWORD * 12)()
    require(kernel.QueryInformationJobObject(w.HANDLE(job), 1, c.byref(info), c.sizeof(info), None),
            "job accounting")
    return info[9], info[10]  # TotalProcesses, ActiveProcesses


def members(job):
    # JOBOBJECT_BASIC_PROCESS_ID_LIST: two DWORDs then ULONG_PTRs.
    buf = (c.c_uint64 * 9)()
    require(c.sizeof(c.c_void_p) == 8 and kernel.QueryInformationJobObject(
        w.HANDLE(job), 3, c.byref(buf), c.sizeof(buf), None), "job PID list")
    count, returned = struct.unpack_from("<II", buf)
    require(0 < count == returned <= 8, "incomplete job PID list")
    return set(buf[1:1+count])


def console(job, pid):
    # Windows can create a console host for each of the two Go processes.
    # Accept only the system image in this exact job, never a name match.
    system, image = c.create_unicode_buffer(32768), c.create_unicode_buffer(32768)
    n = w.DWORD(len(image))
    handle = kernel.OpenProcess(0x1000, False, pid)
    require(handle, "job member vanished")
    try:
        member = w.BOOL()
        require(kernel.IsProcessInJob(w.HANDLE(handle), w.HANDLE(job), c.byref(member)) and member.value
                and kernel.GetSystemDirectoryW(system, len(system))
                and kernel.QueryFullProcessImageNameW(w.HANDLE(handle), 0, image, c.byref(n))
                and os.path.samefile(image.value, Path(system.value) / "conhost.exe"), "unknown job member")
    finally:
        _winapi.CloseHandle(handle)


def dialog(pid, hwnd):
    """Only accept the ownerless, single-action native startup error."""
    handle = w.HWND(hwnd)
    title = c.create_unicode_buffer(128)
    require(windows(pid, "#32770", False) == [hwnd] and user.IsWindowVisible(handle)
            and user.IsWindowEnabled(handle) and not user.GetWindow(handle, 4)
            and user.GetWindowTextW(handle, title, len(title)) and title.value == "Octact · 本机确认",
            "dialog ownership")
    controls = []

    @callback
    def visit(child, _):
        controls.append(child)
        return True

    user.EnumChildWindows(handle, visit, 0)
    labels = []
    for child in controls:
        h = w.HWND(child)
        process = w.DWORD()
        name = c.create_unicode_buffer(64)
        require(user.GetWindowThreadProcessId(h, c.byref(process)) and process.value == pid
                and user.GetClassNameW(h, name, len(name)) and user.IsWindowVisible(h), "control")
        # A native single-button MB_OK can expose IDCANCEL for Esc/close.
        # Never invoke it. Only WM_CLOSE the twice-verified error window.
        if name.value == "Button" and user.GetDlgCtrlID(h) in (1, 2) and user.IsWindowEnabled(h):
            text, n = c.create_unicode_buffer(64), c.c_size_t()
            require(user.SendMessageTimeoutW(h, 13, len(text), text, 2, 500, c.byref(n))
                    and n.value == len(text.value) and text.value in ("OK", "确定", "確定"), "error action")
            labels.append("ok")
        elif name.value == "Static" and user.GetWindowLongW(h, -16) & 31 == 3:
            labels.append("icon")
        else:
            text, n = c.create_unicode_buffer(512), c.c_size_t()
            require(name.value == "Static" and user.SendMessageTimeoutW(
                h, 13, len(text), text, 2, 500, c.byref(n)) and n.value == len(text.value), "error body")
            require(text.value.replace("\r\n", "\n") ==
                    "工作台启动失败 · ERR_UNAVAILABLE\nOctactStage tray-add\n检查 WebView2、实例权限和独立急停组件。",
                    "code or stage")
            labels.append("body")
    require(sorted(labels) == ["body", "icon", "ok"], "unexpected dialog")
    return controls


def stored(instance, start_ms):
    def read(path):
        return (instance / path).read_bytes()

    require(not (instance / "webview").exists() and read("installed") == b"1\n" and
            read("stop") == b"paused\n", "installation or stop")
    # Pin the complete initial policy including disabled server, no public
    # access, no outbound targets and no write, input or execution grants.
    require(hashlib.sha256(read("policy.yaml")).hexdigest() ==
            "a470806c39a6b26fc5354da13e2d8cfde1da1b615e06874e6dfda3c7161030fa", "policy")
    require({p.name for p in (instance / "identity").iterdir()} ==
            {"identity", "inbound_peers", "outbound_peers"}, "identity recovery")
    slot = read("pause.audit")
    event = json.loads(slot)
    now = time.time_ns() // 1_000_000
    fields = dict(direction="local", method="admin.pause", stage="pause", result_code="ERR_REMOTE_PAUSED")
    require(len(slot) == 4096 and start_ms <= event["time_ms"] <= now and
            event == dict(fields, generation=3, time_ms=event["time_ms"]), "pause receipt")
    raw = json.dumps(event, sort_keys=True, separators=(",", ":")).encode() + b"\n"
    require(slot == raw.ljust(4096), "receipt encoding")
    audit = instance / "audit"
    segment, = audit.glob("audit-*.jsonl")
    require({p.name for p in audit.iterdir()} == {segment.name, ".audit-tip"}, "audit files")
    line = segment.read_bytes()
    record = json.loads(line)
    require(event["time_ms"] <= record["ts"] <= now and re.fullmatch(r"sub_[a-f0-9]{16}", record["subject"]),
            "audit timestamp or subject")
    expected = dict(ts=record["ts"], seq=1, direction="local", subject=record["subject"], method="admin.pause",
                    request_id="pause", policy_generation=3, stage="pause", duration_ms=0, bytes=0,
                    result_code="ERR_REMOTE_PAUSED", prev_hash="0" * 64)
    data = json.dumps(expected, separators=(",", ":")).encode()
    tip = hashlib.sha256(data).hexdigest().encode()
    require(line == data[:-1] + b',"hash":"' + tip + b'"}\n' and read("audit/.audit-tip") == tip,
            "unexpected audit or broken chain")
    return tip


def observe(exe, instance, group_handle, pid, alive, anchor, start_ms):
    # After the launcher exits, require the desktop and its indicator.
    # Only verified Windows console hosts may accompany those images.
    end = time.monotonic() + 15
    indicator = None
    samples = 0
    pids = {pid}
    consoles = set()
    try:
        while time.monotonic() < end:
            require(alive() and session(pid) == anchor, "desktop exit or session changed")
            require(not windows(pid, "Octact.Workbench", False), "workbench exists")
            active = members(group_handle)
            if indicator is None:
                child = owned(group_handle, pid, exe)
                if child:
                    other, indicator = child
                    require(session(other) == anchor, "indicator session")
                    pids.add(other)
                    print("refusal observation: indicator image, parent, job and session verified", flush=True)
            for extra in active - pids:
                console(group_handle, extra)
                consoles.add(extra)
                pids.add(extra)
                require(len(consoles) <= 2, "unexpected console host")
            endpoints(pids)
            samples += 1
            dialogs = windows(pid, "#32770")
            if dialogs:
                print("refusal observation: startup dialog, endpoint samples", samples, flush=True)
                hwnd, = dialogs
                controls = dialog(pid, hwnd)
                # indicatorTray (65), not a progress marker or watchdog expiry.
                require(indicator and _winapi.WaitForSingleObject(indicator, 0) == 0 and
                        _winapi.GetExitCodeProcess(indicator) == 65, "indicator exit stage")
                print("refusal observation: ERR_UNAVAILABLE tray-add indicator_exit=65", flush=True)
                active = members(group_handle)
                require(pid in active and active <= consoles | {pid}
                        and group(group_handle) == (len(pids) + 1, len(active)), "unexpected job members")
                tip = stored(instance, start_ms)
                print("refusal observation: job accounted, policy, pause receipt and audit checked", flush=True)
                endpoints(pids)
                require(alive() and session(pid) == anchor and not windows(pid, "Octact.Workbench", False)
                        and dialog(pid, hwnd) == controls, "error window changed")
                require(user.PostMessageW(w.HWND(hwnd), 0x10, 0, 0), "dismiss startup error")
                return tip, pids, samples
            time.sleep(.025)
        raise TimeoutError("missing tray rejection")
    finally:
        if indicator:
            _winapi.CloseHandle(indicator)


def check_refusal(exe, instance, wait_for, anchor):
    start_ms = time.time_ns() // 1_000_000
    with launched(exe, instance, wait_for, expected_exit=50) as (pid, alive, job):
        tip, pids, samples = observe(exe, instance, job, pid, alive, anchor, start_ms)
    print("refusal observation: desktop_exit=50 job_empty=1", flush=True)
    endpoints(pids)
    require(session(os.getpid()) == anchor and stored(instance, start_ms) == tip, "final evidence")
    # Test-only offline verifier. No keys or decrypted records cross the process boundary.
    with tempfile.TemporaryDirectory() as temp:
        verifier = Path(temp) / "check.exe"
        subprocess.run(["go", "test", "-mod=readonly", "-tags", "octact_ci", "-c", "-o", verifier,
                        "./platform/windows"], check=True, timeout=120)
        result = subprocess.run([verifier, "-test.run=^TestClosedDesktopInstance$", "-test.v"],
                                env={**os.environ, "OCTACT_SMOKE_INSTANCE": str(instance),
                                     "TMPDIR": str(instance.parent.parent)},
                                capture_output=True, check=True, timeout=20)
        require(not result.stderr and re.fullmatch(
            rb"=== RUN   TestClosedDesktopInstance\n--- PASS: TestClosedDesktopInstance \([0-9.]+s\)\nPASS\n",
            result.stdout.replace(b"\r\n", b"\n")), "offline verification")
    print("ERR_UNAVAILABLE tray-add indicator_exit=65 desktop_exit=50 main=0 job_empty=1")
    print("server_disabled=1 endpoint_samples=%d tcp_listeners=0 udp_bindings=0" % (samples + 2))
    print("stop=paused generation=3 pause_receipt=1 audit_chain=1 inbound=0 outbound=0 ipc_closed=1")
