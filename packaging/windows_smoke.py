"""Exercise the unpacked launcher. Inspect and capture only its owned main HWND."""
import ctypes as c
from ctypes import wintypes as w
import _winapi
from contextlib import contextmanager
from io import BytesIO
import json
import os
import struct
import subprocess
import time

from PIL import Image
from startup_report import markers, instance_state

user = c.WinDLL("user32", use_last_error=True)
gdi = c.WinDLL("gdi32", use_last_error=True)
callback = c.WINFUNCTYPE(w.BOOL, w.HWND, w.LPARAM)
user.GetWindowDC.restype = w.HDC
gdi.CreateCompatibleDC.restype = w.HDC
gdi.CreateCompatibleBitmap.restype = w.HBITMAP
gdi.SelectObject.restype = w.HANDLE
user.SetProcessDPIAware()


kernel = c.WinDLL("kernel32", use_last_error=True)
kernel.CreateJobObjectW.restype = w.HANDLE
kernel.OpenProcess.restype = w.HANDLE
kernel.CreateToolhelp32Snapshot.restype = w.HANDLE
user.GetWindow.restype = w.HWND
INVALID = w.HANDLE(-1).value


class ProcessEntry(c.Structure):
    _fields_ = [
        ("size", w.DWORD), ("usage", w.DWORD), ("pid", w.DWORD),
        ("heap", c.c_size_t), ("module", w.DWORD), ("threads", w.DWORD),
        ("parent", w.DWORD), ("priority", w.LONG), ("flags", w.DWORD),
        ("image", w.WCHAR * 260),
    ]


def children(parent):
    snapshot = kernel.CreateToolhelp32Snapshot(2, 0)  # TH32CS_SNAPPROCESS
    if snapshot == INVALID:
        raise c.WinError(c.get_last_error())
    entry = ProcessEntry()
    entry.size = c.sizeof(entry)
    try:
        result = []
        more = kernel.Process32FirstW(w.HANDLE(snapshot), c.byref(entry))
        while more:
            if entry.parent == parent and entry.image.lower() == "octact.exe":
                result.append(entry.pid)
            more = kernel.Process32NextW(w.HANDLE(snapshot), c.byref(entry))
        return result
    finally:
        _winapi.CloseHandle(snapshot)


def owned(job, parent, exe):
    for pid in children(parent):
        handle = kernel.OpenProcess(0x101000, False, pid)  # SYNCHRONIZE | QUERY_LIMITED
        if not handle:
            continue
        member = w.BOOL()
        path = c.create_unicode_buffer(32768)
        length = w.DWORD(len(path))
        try:
            if (kernel.IsProcessInJob(w.HANDLE(handle), w.HANDLE(job), c.byref(member))
                    and member.value
                    and kernel.QueryFullProcessImageNameW(w.HANDLE(handle), 0, path, c.byref(length))
                    and os.path.normcase(os.path.realpath(path.value)) == os.path.normcase(str(exe))
                    and os.path.samefile(path.value, exe)
                    and _winapi.WaitForSingleObject(handle, 0) == _winapi.WAIT_TIMEOUT):
                return pid, handle
        except BaseException:
            _winapi.CloseHandle(handle)
            raise
        _winapi.CloseHandle(handle)
    return None


def idle(job):
    # JOBOBJECT_BASIC_ACCOUNTING_INFORMATION.ActiveProcesses
    accounting = (c.c_uint64 * 6)()
    if not kernel.QueryInformationJobObject(w.HANDLE(job), 1, c.byref(accounting),
                                             c.sizeof(accounting), None):
        raise c.WinError(c.get_last_error())
    return c.cast(accounting, c.POINTER(w.DWORD))[10] == 0


@contextmanager
def launched(exe, instance, wait_for, expected_exit=0):
    # The launcher exits immediately. Assign it BEFORE its main thread runs
    # to contain every descendant, even on failure before a HWND exists.
    job = kernel.CreateJobObjectW(None, None)
    if not job:
        raise c.WinError(c.get_last_error())
    process = thread = child = None
    failed = True
    try:
        # 64-bit JOBOBJECT_EXTENDED_LIMIT_INFORMATION, LimitFlags at byte 16.
        limits = (c.c_uint64 * 18)()
        limits[2] = 0x2000  # JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
        if not kernel.SetInformationJobObject(w.HANDLE(job), 9, c.byref(limits), c.sizeof(limits)):
            raise c.WinError(c.get_last_error())
        launcher = str(exe.with_name("OctactDesktop.exe"))
        command = subprocess.list2cmdline([launcher, "--instance-dir", str(instance)])
        process, thread, parent, _ = _winapi.CreateProcess(
            launcher, command, None, None, False, 4, None, str(exe.parent), subprocess.STARTUPINFO())
        if not kernel.AssignProcessToJobObject(w.HANDLE(job), w.HANDLE(process)):
            error = c.WinError(c.get_last_error())
            _winapi.TerminateProcess(process, 1)
            raise error
        if kernel.ResumeThread(w.HANDLE(thread)) != 1:
            raise RuntimeError("launcher resume failed")
        if _winapi.WaitForSingleObject(process, 15000) != 0 or _winapi.GetExitCodeProcess(process):
            raise RuntimeError("launcher did not complete")
        pid, child = wait_for("owned launcher child", lambda: owned(job, parent, exe), timeout=12)

        session = w.DWORD()
        if not kernel.ProcessIdToSessionId(pid, c.byref(session)):
            raise RuntimeError("ERR_SESSION_UNAVAILABLE: session query")
        print("owned child session_nonzero=%d shell=%d taskbar=%d" %
              (session.value != 0, bool(user.GetShellWindow()),
               bool(user.FindWindowW("Shell_TrayWnd", None))), flush=True)

        def alive():
            if _winapi.WaitForSingleObject(child, 0) != _winapi.WAIT_TIMEOUT:
                print("workbench early exit=%d" % _winapi.GetExitCodeProcess(child), flush=True)
                return False
            return True

        yield pid, alive, job
        if (_winapi.WaitForSingleObject(child, 15000) != 0 or
                _winapi.GetExitCodeProcess(child) != expected_exit):
            raise RuntimeError("desktop shutdown failed")
        wait_for("owned WebView2 shutdown", lambda: idle(job), timeout=30)
        failed = False
    finally:
        try:
            if failed:
                # Only this anonymous job. Never kill by PID, name or profile.
                kernel.TerminateJobObject(w.HANDLE(job), 1)
                wait_for("failed test cleanup", lambda: idle(job), timeout=10)
                # Chromium cache handles can outlive process accounting briefly.
                time.sleep(1)
        except Exception:
            print("secondary isolated job cleanup failure", flush=True)
        finally:
            for handle in (child, thread, process, job):
                if handle:
                    _winapi.CloseHandle(handle)


def check_icons(exe):
    # Inspect resources without loading executable code. Check the group
    # references as well as the actual PNG payloads in both shipped images.
    kernel.LoadLibraryExW.restype = w.HMODULE
    kernel.FindResourceW.restype = w.HANDLE
    kernel.LoadResource.restype = w.HANDLE
    kernel.LockResource.restype = c.c_void_p
    module = w.HMODULE(kernel.LoadLibraryExW(str(exe), None, 0x22))  # data file, image resource
    if not module:
        raise RuntimeError("cannot read packaged PE resources")

    def resource(number, kind):
        item = w.HANDLE(kernel.FindResourceW(module, number, kind))
        size = kernel.SizeofResource(module, item)
        if not item or not 0 < size <= 1024 * 1024:
            raise RuntimeError("missing or oversized icon resource")
        data = kernel.LockResource(w.HANDLE(kernel.LoadResource(module, item)))
        if not data:
            raise RuntimeError("unreadable icon resource")
        return c.string_at(data, size)

    try:
        sizes = (16, 32, 48, 64, 128, 256)
        group = resource(1, 14)  # RT_GROUP_ICON
        assert struct.unpack_from("<HHH", group) == (0, 1, len(sizes))
        for index, pixels in enumerate(sizes):
            width, height, length, icon = struct.unpack_from("<BB6xIH", group, 6 + 14 * index)
            assert width == height == pixels % 256
            png = resource(icon, 3)  # RT_ICON
            assert len(png) == length
            with Image.open(BytesIO(png)) as image:
                assert image.format == "PNG" and image.size == (pixels, pixels)
                image.verify()
    finally:
        kernel.FreeLibrary(module)


def check_images(exe):
    machine = {"arm64": 0xaa64, "amd64": 0x8664}[os.environ["GOARCH"]]
    for name in ("OctactDesktop.exe", "octact.exe", "WebView2Loader.dll"):
        with exe.with_name(name).open("rb") as stream:
            stream.seek(60)
            offset, = struct.unpack("<I", stream.read(4))
            stream.seek(offset)
            signature, actual = struct.unpack("<4sH", stream.read(6))
            if signature != b"PE\0\0" or actual != machine:
                raise RuntimeError("ERR_VERSION: incorrect architecture for " + name)
    for name in ("OctactDesktop.exe", "octact.exe"):
        check_icons(exe.with_name(name))
    print("windows PE target and both six-size icon groups verified", flush=True)


def startup_dialog(pid, hwnd):
    # Only the static text controls of the isolated process's error dialog.
    # Do not log the native text, paths, titles, arbitrary errors or HWNDs.
    labels = set()

    @callback
    def visit(control, _):
        process = w.DWORD()
        user.GetWindowThreadProcessId(control, c.byref(process))
        kind = c.create_unicode_buffer(32)
        user.GetClassNameW(control, kind, len(kind))
        if process.value == pid and kind.value == "Static":
            text = c.create_unicode_buffer(512)
            length = c.c_size_t()
            if user.SendMessageTimeoutW(control, 13, len(text), text, 2, 300, c.byref(length)):
                labels.update(markers(text.value))
        return True

    user.EnumChildWindows(hwnd, visit, 0)
    return ",".join(sorted(labels)) or "unclassified"


def windows(pid, kind, visible=True):
    results = []

    @callback
    def visit(hwnd, _):
        process = w.DWORD()
        user.GetWindowThreadProcessId(hwnd, c.byref(process))
        if process.value == pid and (not visible or user.IsWindowVisible(hwnd)):
            name = c.create_unicode_buffer(128)
            user.GetClassNameW(hwnd, name, len(name))
            if name.value == kind:
                results.append(hwnd)
        return True

    if not user.EnumWindows(visit, 0):
        raise RuntimeError("unable to enumerate desktop windows")
    return results


def document(hwnd, title):
    # The main window's caption is static. Check the actual WebView document.
    script = """
        Add-Type -AssemblyName UIAutomationClient
        $root=[System.Windows.Automation.AutomationElement]::FromHandle([intptr]([long]$env:SMOKE_HWND))
        $filter=[System.Windows.Automation.PropertyCondition]::new(
          [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
          [System.Windows.Automation.ControlType]::Document)
        $doc=$root.FindFirst([System.Windows.Automation.TreeScope]::Descendants,$filter)
        if ($doc -and !$doc.Current.IsOffscreen -and $doc.Current.Name -eq $env:SMOKE_TITLE) { exit 0 }
        exit 3
    """
    result = subprocess.run(
        ["powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
         "$ErrorActionPreference='Stop';" + script],
        env={**os.environ, "SMOKE_HWND": str(hwnd), "SMOKE_TITLE": title},
        stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        creationflags=subprocess.CREATE_NO_WINDOW, close_fds=True, timeout=20)
    if result.returncode not in (0, 3):
        raise RuntimeError("UI Automation document query failed")
    return result.returncode == 0


def capture(pid, hwnd):
    if windows(pid, "Octact.Workbench") != [hwnd] or not user.IsWindowEnabled(hwnd):
        raise RuntimeError("main window unavailable or modal")
    rect = w.RECT()
    if not user.GetWindowRect(hwnd, c.byref(rect)):
        raise RuntimeError("cannot resolve window bounds")
    width, height = rect.right - rect.left, rect.bottom - rect.top
    if not (640 <= width <= 8192 and 420 <= height <= 8192):
        raise RuntimeError("unexpected geometry")
    dc = user.GetWindowDC(hwnd)
    if not dc:
        raise RuntimeError("window DC unavailable")
    memory = gdi.CreateCompatibleDC(w.HDC(dc))
    bitmap = gdi.CreateCompatibleBitmap(w.HDC(dc), width, height)
    previous = gdi.SelectObject(w.HDC(memory), w.HBITMAP(bitmap))
    try:
        if not memory or not bitmap or not user.PrintWindow(hwnd, w.HDC(memory), 2):
            raise RuntimeError("PrintWindow failed")
        data = c.create_string_buffer(width * height * 4)
        if gdi.GetBitmapBits(w.HBITMAP(bitmap), len(data), data) != len(data):
            raise RuntimeError("incomplete window image")
        return Image.frombytes("RGB", (width, height), data.raw, "raw", "BGRX")
    finally:
        gdi.SelectObject(w.HDC(memory), w.HANDLE(previous))
        gdi.DeleteObject(w.HBITMAP(bitmap))
        gdi.DeleteDC(w.HDC(memory))
        user.ReleaseDC(hwnd, w.HDC(dc))


def smoke(stage, wait_for, painted_state, save, refusal=None):
    exe = stage / "Octact/octact.exe"
    instance = stage / "instance"
    check_images(exe)
    version = subprocess.check_output([exe, "version"], stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=12, text=True)
    revision = os.environ["GITHUB_SHA"]
    assert (exe.parent / "REVISION").read_bytes() == (revision + "\n").encode()
    assert "windows/" + os.environ["GOARCH"] in version.split() and "revision=" + revision in version.split()
    assert "modified=false" in version.split()
    if instance.exists():
        raise RuntimeError("instance is not fresh")
    if refusal is not None:
        from windows_refusal import check_refusal
        return check_refusal(exe, instance, wait_for, refusal)
    with launched(exe, instance, wait_for) as (pid, alive, _):
        def check_startup():
            if not alive():
                raise RuntimeError("ERR_UNAVAILABLE: owned process exited")
            dialogs = windows(pid, "#32770", visible=False)
            if dialogs:
                print("owned startup dialog", startup_dialog(pid, dialogs[0]), flush=True)
                raise RuntimeError("workbench startup refused")
            return windows(pid, "Octact.Workbench")

        def checked(label, probe, timeout=60):
            def attempt():
                check_startup()
                return probe()

            try:
                return wait_for(label, attempt, timeout)
            except Exception:
                print("failed stage:", label, instance_state(instance),
                      "main_visible=%d main_total=%d dialogs=%d" % (
                          len(windows(pid, "Octact.Workbench")),
                          len(windows(pid, "Octact.Workbench", visible=False)),
                          len(windows(pid, "#32770", visible=False))), flush=True)
                raise

        main, = checked("native workbench", lambda: windows(pid, "Octact.Workbench"))
        print("owned workbench visible", flush=True)
        for paused, title in ((False, "Octact · 工作台就绪"), (True, "Octact · 已急停")):
            assert alive()
            if paused:
                subprocess.run([exe, "pause", "--instance-dir", instance], check=True,
                               stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15)
            checked("WebView2 document " + title, lambda: document(main, title))
            state = json.loads(subprocess.check_output(
                [exe, "inspect", "--json", "--instance-dir", instance],
                stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=15))["result"]
            assert state["paused"] is paused and not state["enabled"]
            assert state["audit_ready"] and state["policy_valid"]
            assert paused or state["indicator_ready"]
            assert alive()

            def painted():
                assert alive()
                image = capture(pid, main)
                if painted_state(image, paused):
                    return image
                # A title can change ahead of the compositor. Request paint on
                # this HWND and its children without activating or moving it.
                user.RedrawWindow(main, None, None, 0x181)
                return None

            save(checked("painted WebView2", painted, timeout=30), paused)
            print("launcher and authenticated document", title, flush=True)
        assert alive() and windows(pid, "Octact.Workbench") == [main]
        user.PostMessageW(main, 0x10, 0, 0)
        dialog, = wait_for("exit confirmation", lambda: windows(pid, "#32770"), timeout=8)
        if user.GetWindow(dialog, 4) != main or not alive():
            raise RuntimeError("unexpected modal owner")
        user.PostMessageW(dialog, 0x111, 6, 0)  # IDYES, owned exit request only.
    print("owned launcher process group exited cleanly", flush=True)
