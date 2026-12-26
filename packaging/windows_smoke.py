"""Exercise the unpacked launcher. Inspect and capture only its owned main HWND."""
import ctypes as c
from ctypes import wintypes as w
import json
import os
import subprocess
import time

from PIL import Image

user = c.WinDLL("user32", use_last_error=True)
gdi = c.WinDLL("gdi32", use_last_error=True)
callback = c.WINFUNCTYPE(w.BOOL, w.HWND, w.LPARAM)
user.GetWindowDC.restype = w.HDC
gdi.CreateCompatibleDC.restype = w.HDC
gdi.CreateCompatibleBitmap.restype = w.HBITMAP
gdi.SelectObject.restype = w.HANDLE
user.SetProcessDPIAware()


def ps(command, **values):
    result = subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
                             "$ErrorActionPreference='Stop';" + command],
                            env={**os.environ, **values}, timeout=15, capture_output=True)
    if result.returncode:
        raise RuntimeError("Windows process or UI Automation query failed")
    return result.stdout.strip()


def owner(launcher, exe):
    raw = ps("""
        Get-CimInstance Win32_Process -Filter "ParentProcessId=$env:SMOKE_PARENT" |
          Where-Object { $_.ExecutablePath -eq $env:SMOKE_IMAGE } |
          ForEach-Object { $_.ProcessId }
    """, SMOKE_PARENT=str(launcher.pid), SMOKE_IMAGE=str(exe))
    return int(raw) if raw else None


def windows(pid, kind):
    results = []

    @callback
    def visit(hwnd, _):
        process = w.DWORD()
        user.GetWindowThreadProcessId(hwnd, c.byref(process))
        if process.value == pid and user.IsWindowVisible(hwnd):
            name = c.create_unicode_buffer(128)
            user.GetClassNameW(hwnd, name, len(name))
            if name.value == kind:
                results.append(hwnd)
        return True

    user.EnumWindows(visit, 0)
    return results


def document(hwnd, title):
    # The main window's caption is static. Check the actual WebView document.
    return ps("""
        Add-Type -AssemblyName UIAutomationClient
        $root=[System.Windows.Automation.AutomationElement]::FromHandle([intptr]([long]$env:SMOKE_HWND))
        $filter=[System.Windows.Automation.PropertyCondition]::new(
          [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
          [System.Windows.Automation.ControlType]::Document)
        $doc=$root.FindFirst([System.Windows.Automation.TreeScope]::Descendants,$filter)
        if ($doc -and !$doc.Current.IsOffscreen -and $doc.Current.Name -eq $env:SMOKE_TITLE) { 'visible' }
    """, SMOKE_HWND=str(hwnd), SMOKE_TITLE=title) == b"visible"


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


def smoke(stage, wait_for, painted_state, save):
    exe = stage / "Octact/octact.exe"
    instance = stage / "instance"
    version = subprocess.check_output([exe, "version"], stderr=subprocess.PIPE, timeout=12, text=True)
    assert "windows/" + os.environ["GOARCH"] in version and os.environ["GITHUB_SHA"] in version
    launcher = subprocess.Popen([exe.with_name("OctactDesktop.exe"), "--instance-dir", instance])
    assert launcher.wait(15) == 0
    pid = wait_for("launcher child", lambda: owner(launcher, exe))
    main = None
    try:
        main, = wait_for("native workbench", lambda: windows(pid, "Octact.Workbench"))
        for paused, title in ((False, "Octact · 工作台就绪"), (True, "Octact · 已急停")):
            assert owner(launcher, exe) == pid
            if paused:
                subprocess.run([exe, "pause", "--instance-dir", instance], check=True,
                               capture_output=True, timeout=15)
            wait_for("WebView2 document " + title, lambda: document(main, title))
            state = json.loads(subprocess.check_output(
                [exe, "inspect", "--json", "--instance-dir", instance],
                stderr=subprocess.PIPE, timeout=15))["result"]
            assert state["paused"] is paused and not state["enabled"]
            assert state["audit_ready"] and state["policy_valid"]
            assert paused or state["indicator_ready"]
            assert owner(launcher, exe) == pid
            def painted():
                image = capture(pid, main)
                return image if painted_state(image, paused) else None

            save(wait_for("painted WebView2", painted, timeout=15), paused)
            print("launcher and authenticated document", title, flush=True)
    finally:
        if main and windows(pid, "Octact.Workbench") == [main]:
            user.PostMessageW(main, 0x10, 0, 0)
            dialog, = wait_for("exit confirmation", lambda: windows(pid, "#32770"), timeout=8)
            # IDYES only on this workbench's explicitly requested exit dialog.
            if user.GetWindow(dialog, 4) != main:
                raise RuntimeError("unexpected modal owner")
            user.PostMessageW(dialog, 0x111, 6, 0)
            wait_for("desktop shutdown", lambda: owner(launcher, exe) is None, timeout=15)
            # WebView2 may retain GPU cache files after the owner exits.
            # Wait for this isolated profile only. Never terminate a browser.
            def profile_idle():
                return not ps("""
                    Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'" |
                      Where-Object { $_.CommandLine -and $_.CommandLine.IndexOf(
                        $env:SMOKE_PROFILE, [StringComparison]::OrdinalIgnoreCase) -ge 0 } |
                      ForEach-Object { 'busy' }
                """, SMOKE_PROFILE=str(instance / "webview"))

            wait_for("WebView2 profile release", profile_idle, timeout=30)
