"""Native CI smoke. Never install, contact GitHub, or grant inbound access."""
import base64
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import hashlib
import threading
import time
import zipfile
import tarfile

from startup_report import instance_state, markers


class EvidenceError(RuntimeError):
    """Only fixed, non-sensitive reasons may appear in the capture log."""


def paint_error(image, paused, platform=None):
    # Normalized coordinates for the fresh desktop window. macOS places
    # traffic lights at left, Windows and GTK reserve the rightmost 144
    # CSS pixels. Keep those controls and the sidebar out of BOTH tests.
    colors = image.convert("RGB").resize((320, 200))
    mac = (platform or sys.platform) == "darwin"
    left, right = (284, 306) if mac else (226, 281)
    action = colors.crop((left, 0, right, 20))
    stop = sum(r > 135 and r > g * 2 and b < 120 for r, g, b in action.getdata())
    restore = [left + i % action.width for i, (r, g, b) in enumerate(action.getdata())
               if r < 75 and g > 90 and b > 110 and g > r + 55]
    if paused:
        if stop >= 5:
            return "stop-still-visible"
        if len(restore) < 24:
            return "restore-missing"
        # The amber status must be adjacent to and left of Restore. Do
        # not count the native minimize button, sidebar or button text.
        x = min(restore)
        badge = colors.crop((x - 40, 0, x, 20))
        amber = sum(r > 155 and g > 100 and b < 145 and r > b * 1.5
                    for r, g, b in badge.getdata())
        if amber < 2:
            return "pause-status-missing"
    else:
        if stop <= 15 or len(restore) >= 24:
            return "stop-missing-or-mixed"
        # The enabled blue connect button is present even on an outbound-only
        # desktop. Exclude the illustration, native controls and share column.
        body = colors.crop((68, 72, 183, 143))
        if sum(25 <= r <= 65 and 85 <= g <= 130 and b >= 195 for r, g, b in body.getdata()) <= 80:
            return "pair-action-missing"
    return None


def painted_state(image, paused):
    # WebKit titles can lead the compositor by several frames.
    return paint_error(image, paused) is None


def save_window(image, paused):
    # Refuse blank render surfaces and write only pixels, no source metadata.
    from PIL import Image, ImageChops

    if image.width < 640 or image.height < 420 or image.width > 8192 or image.height > 8192:
        raise EvidenceError("capture-bounds")
    reason = paint_error(image, paused)
    if reason:
        raise EvidenceError(reason)
    if len(image.convert("RGB").resize((160, 100)).getcolors(16384)) < 32:
        raise EvidenceError("capture-incomplete")
    ready = Path("dist/window-ready.png")
    if paused:
        with Image.open(ready) as before:
            if before.size != image.size:
                raise EvidenceError("window-bounds-changed")
            if not ImageChops.difference(before.convert("RGB"), image.convert("RGB")).getbbox():
                raise EvidenceError("capture-unchanged")
            if not painted_state(before, False):
                raise EvidenceError("invalid-ready-frame")
    destination = Path("dist/window-paused.png") if paused else ready
    image.info.clear()
    image.save(destination)
    print("window", destination.name, image.size, hashlib.sha256(destination.read_bytes()).hexdigest())


def windows(stage, refusal=None):
    from windows_smoke import smoke

    with zipfile.ZipFile(package) as src:
        src.extractall(stage)
    smoke(stage, wait_for, painted_state, save_window, refusal)


def wait_for(label, probe, timeout=60):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = probe()
        if value:
            return value
        time.sleep(.2)
    raise TimeoutError(label)


def linux_helper(parent, script, mode):
    """Resolve just the native child of this freshly unpacked owner."""
    for proc in Path("/proc").glob("[0-9]*"):
        try:
            if f"PPid:\t{parent}" not in (proc / "status").read_text().splitlines():
                continue
            args = (proc / "cmdline").read_bytes().split(b"\0")
            if args[-3:] != [os.fsencode(script), mode.encode(), b""]:
                continue
            return proc.name
        except (FileNotFoundError, PermissionError, ProcessLookupError):
            continue
    return None


def linux_capture(xid):
    import struct
    from PIL import Image

    # No -root, -screen, interactive selection or fallback. Xvfb is private.
    if not xid.isdecimal() or int(xid) <= 0:
        raise ValueError("invalid X11 window id")
    raw = subprocess.check_output(["xwd", "-silent", "-id", xid], timeout=12)
    fields = struct.unpack_from(">25I", raw)
    size, version, fmt, depth, width, height = fields[:6]
    assert (version, fmt, depth, fields[7], fields[11]) in (
        (7, 2, 24, 0, 32), (7, 2, 32, 0, 32))
    assert fields[14:17] == (0xff0000, 0xff00, 0xff)
    assert (width, height) == fields[20:22] and 0 < width <= 8192 and 0 < height <= 8192
    pixels = raw[size + fields[19] * 12:]
    assert len(pixels) == fields[12] * height
    return Image.frombytes("RGB", (width, height), pixels, "raw", "BGRX", fields[12], 1)


class MacCaptures:
    """A failed screenshot must fail CI, but never prevent the stop test."""

    def __init__(self):
        self.failure = None

    def collect(self, tool, helper, title, shot, still_owned):
        try:
            from PIL import Image

            result = subprocess.run([tool, helper, title, shot], timeout=20,
                                    stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                    stderr=subprocess.DEVNULL)
            for line in (result.stdout or b"").splitlines():
                if line in (b"policy=regular", b"policy=accessory", b"policy=prohibited", b"policy=unknown"):
                    print("macOS capture", line.decode("ascii"), flush=True)
            if result.returncode == 77:
                print("::warning::CAPTURE_UNAVAILABLE: screen capture access not preauthorized",
                      flush=True)
                return
            if result.returncode:
                stage = {
                    2: "arguments", 3: "window-match", 4: "png", 5: "write",
                    10: "launch-thread", 11: "unsupported-os", 12: "no-display",
                    13: "shareable-content", 14: "capture-image", 15: "event-loop-ended",
                }.get(result.returncode, "process")
                self.failed(title, f"exit={result.returncode} stage={stage}")
                return
            if not still_owned():
                self.failed(title, "window changed")
                return
            with Image.open(shot) as image:
                save_window(image.convert("RGB"), title.endswith("已急停"))
        except EvidenceError as error:
            self.failed(title, str(error))
        except Exception as error:
            # Never print an exception containing arguments or temporary paths.
            self.failed(title, type(error).__name__)

    def failed(self, title, reason):
        message = f"macOS capture failed for {title} ({reason})"
        print(message, flush=True)
        if self.failure is None:
            self.failure = RuntimeError(message)

    def verify(self):
        if self.failure:
            raise self.failure


def verify_unix_entry(stage, exe):
    """Use LaunchServices or GIO, not a direct invocation of the Go binary."""
    import fcntl
    import plistlib
    import signal

    mac = sys.platform == "darwin"
    arch = os.environ["GOARCH"]
    app = stage / "Octact.app"
    env = os.environ.copy()
    env.pop("OCTACT_KEY_FILE", None)
    instance = stage / "i" if mac else stage / "cfg/Octact/default"
    view_log = stage / "view.log"
    service_log = stage / "service.log"
    observed = set()
    captures = MacCaptures()
    if mac:
        with (app / "Contents/Info.plist").open("rb") as f:
            plist = plistlib.load(f)
        assert plist["CFBundleExecutable"] == exe.name and not plist["LSBackgroundOnly"]
        subprocess.run(["codesign", "--verify", "--deep", "--strict", app], check=True)
        for binary in [exe, app / "Contents/Resources/OctactView"]:
            assert subprocess.check_output(["lipo", "-archs", binary], text=True).strip() == (
                "x86_64" if arch == "amd64" else "arm64")
        capture_tool = stage / "capture"
        subprocess.run(["xcrun", "swiftc", "-parse-as-library", "-swift-version", "5",
                        "packaging/macos_capture.swift", "-o", capture_tool], check=True)
        assert os.access(exe, os.X_OK) and os.access(app / "Contents/Resources/OctactView", os.X_OK)
        view_log.touch(mode=0o600)
        service_log.touch(mode=0o600)
        launch = ["open", "-n", "-W", "--stdout", service_log, "--stderr", view_log, app, "--args",
                  "--instance-dir", instance]
    else:
        entry = exe.with_name("Octact.desktop")
        assert os.access(entry, os.X_OK) and os.access(exe, os.X_OK)
        subprocess.run(["desktop-file-validate", entry], check=True)
        # Never drive a normal user session. Match this test's Xvfb
        # display and UID before sending any keyboard events.
        display = env["DISPLAY"]
        isolated = False
        for proc in Path("/proc").glob("[0-9]*"):
            try:
                if proc.stat().st_uid != os.getuid() or (proc / "comm").read_bytes().strip() != b"Xvfb":
                    continue
                argv = (proc / "cmdline").read_bytes().split(b"\0")
                if display.encode() in argv and b"-nolisten" in argv and b"tcp" in argv:
                    isolated = True
                    break
            except (FileNotFoundError, PermissionError, ProcessLookupError):
                continue
        if not isolated:
            raise RuntimeError("private non-networked Xvfb required")
        env["XDG_CONFIG_HOME"] = str(stage / "cfg")
        # Xvfb has no verified login seat. Demand the real restricted flow.
        env.pop("WAYLAND_DISPLAY", None)
        env.pop("XDG_SESSION_TYPE", None)
        # Opening the file by name preserves the %k expansion. Some
        # versions of "gio launch" instead load an anonymous key file.
        launch = ["/usr/bin/python3", "-I", "-c",
                  "import sys; from gi.repository import Gio; "
                  "info=Gio.DesktopAppInfo.new_from_filename(sys.argv[1]); "
                  "assert info and info.get_filename()==sys.argv[1] and info.launch([],None)",
                  str(entry)]

    def find_owner():
        if not mac:
            for candidate in Path("/proc").glob("[0-9]*/exe"):
                try:
                    if os.readlink(candidate) == str(exe) and (
                            candidate.parent / "cmdline").read_bytes().split(b"\0")[1:2] == [b"desktop"]:
                        return int(candidate.parent.name)
                except (FileNotFoundError, PermissionError, ProcessLookupError):
                    continue
            return None
        rows = subprocess.check_output(["ps", "-axww", "-o", "pid=,command="], text=True)
        for line in rows.splitlines():
            fields = line.strip().split(None, 1)
            if len(fields) != 2:
                continue
            pid, command = fields
            if command.startswith(str(exe) + " ") and (
                    command.endswith(" desktop") or command.endswith("--instance-dir " + str(instance))):
                return int(pid)
        return None

    def window_id(title, mode="view"):
        helper = linux_helper(pid, exe.with_name("workbench.py"), mode)
        if not helper:
            return None
        result = subprocess.run(["xdotool", "search", "--onlyvisible", "--all", "--pid", helper,
                                 "--name", "^" + title + "$"],
                                capture_output=True, text=True)
        return result.stdout.strip().splitlines()[-1] if result.returncode == 0 else None

    def mac_view():
        rows = subprocess.check_output(["ps", "-axww", "-o", "pid=,ppid=,command="], text=True)
        expected = str(app / "Contents/Resources/OctactView") + " view"
        matches = []
        for line in rows.splitlines():
            fields = line.strip().split(None, 2)
            if len(fields) == 3 and fields[1:] == [str(pid), expected]:
                matches.append(fields[0])
        assert len(matches) == 1
        return matches[0]

    def report_mac():
        # LaunchServices redirects the Go service and the native helpers
        # separately. Never attach either stream or print an arbitrary line.
        for stream in (service_log, view_log):
            with stream.open("rb") as source:
                text = source.read(256 * 1024).decode(errors="replace")
            for token in markers(text):
                if token not in observed:
                    print("mac startup", token, flush=True)
                    observed.add(token)
        return text.splitlines()

    def window(title):
        def check():
            assert find_owner() == pid, "desktop exited or changed owner"
            if mac:
                states = [line for line in report_mac()
                          if line in ("Octact · 工作台就绪", "Octact · 已急停", "Octact · 服务不可用")]
                if any(t.startswith("ERR_") for t in observed) or observed.intersection({
                        "bar-session-denied", "bar-not-visible", "web-process-lost", "bridge-delivery-failed"}):
                    raise RuntimeError("macOS startup refused or native bridge lost")
                return (states and states[-1] == title and
                        {"bar-visible", "service-ready", "admin-authenticated",
                         "window-presented", "bridge-request", "bridge-delivered"} <= observed)
            return window_id(title)
        xid = wait_for(title, check)
        time.sleep(.8)
        if mac:
            helper = mac_view()
            shot = stage / ("paused.png" if title.endswith("已急停") else "ready.png")
            assert check()
            captures.collect(capture_tool, helper, title, shot,
                             lambda: mac_view() == helper and check())
            assert mac_view() == helper and check()
        else:
            # A WebKit title event can precede presentation of the next
            # compositor frame. Allow painting, never accept a blank frame.
            def painted():
                assert check() == xid
                image = linux_capture(xid)
                assert check() == xid
                if not painted_state(image, title.endswith("已急停")):
                    return None
                return image
            image = wait_for("painted WebKit window", painted, timeout=20)
            save_window(image, title.endswith("已急停"))
        print("native window", title, flush=True)
        return xid

    def inspect(*args, denied=False):
        assert find_owner() == pid
        lock, = instance.glob("run/*/owner.lock")
        with lock.open("rb") as file:
            try:
                fcntl.flock(file, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                pass
            else:
                raise AssertionError("no owner, refusing CLI auto-start")
        result = subprocess.run([exe, *args, "--instance-dir", instance, "--json"],
                                timeout=12, capture_output=True)
        obj = json.loads(result.stdout)
        assert find_owner() == pid and obj["ok"] is (not denied)
        if denied:
            assert result.returncode and obj["error"]["data"]["error_code"] == "ERR_UNAVAILABLE"
            return
        assert result.returncode == 0
        return obj["result"]

    launcher = subprocess.Popen(launch, env=env, stdin=subprocess.DEVNULL, close_fds=True)
    try:
        if not mac:
            assert launcher.wait(10) == 0
            pid = wait_for("desktop owner", find_owner)
            prompt = wait_for("restricted confirmation", lambda: window_id("Octact", "confirm"))
            print("entry GIO DesktopAppInfo and scoped GTK prompt ready", flush=True)
            # Only the disposable Xvfb keyboard is used. No pointer automation.
            subprocess.run(["xdotool", "windowfocus", "--sync", prompt, "key", "Tab", "space"],
                           timeout=5, check=True)
        def running_owner():
            if mac:
                report_mac()
                if launcher.poll() is not None:
                    raise RuntimeError("LaunchServices exited before window readiness")
            return find_owner()

        pid = wait_for("desktop owner", running_owner)
        print("desktop owner matched unpacked image and instance", flush=True)
        ready = window("Octact · 工作台就绪" if mac else "Octact · 仅出站")
        state = inspect("inspect")
        assert state["policy_valid"] and state["audit_ready"] and not state["paused"]
        assert state["indicator_ready"] is mac and not state["enabled"]
        print("authenticated ready, policy and audit valid, inbound disabled, indicator_ready=%d" % mac, flush=True)
        if not mac:
            inspect("serve", "--listen", "127.0.0.1:37681", denied=True)
            assert not inspect("inspect")["enabled"]
            print("restricted serve refused", flush=True)
            assert window_id("Octact · 仅出站") == ready
            subprocess.run(["xdotool", "windowfocus", "--sync", ready, "key", "alt+shift+s"],
                           timeout=5, check=True)
            print("keyboard Alt+Shift+S sent to isolated Xvfb workbench", flush=True)
        else:
            inspect("pause")
        paused = window("Octact · 已急停")
        state = inspect("inspect")
        assert state["paused"] and not state["enabled"] and state["audit_ready"] and state["policy_valid"]
        print("authenticated paused, policy and audit valid, inbound disabled", flush=True)
        if not mac:
            inspect("resume", denied=True)
            assert inspect("inspect")["paused"]
            print("restricted resume refused", flush=True)
            assert window_id("Octact · 已急停") == paused
            subprocess.run(["xdotool", "windowfocus", "--sync", paused, "key", "alt+F4"],
                           timeout=5, check=True)
            wait_for("keyboard exit", lambda: find_owner() is None, timeout=15)
            print("keyboard Alt+F4 closed the owned window", flush=True)
        print("authenticated service and live pause round trip OK", flush=True)
        captures.verify()
    except Exception as error:
        if mac:
            try:
                report_mac()
                print("macOS failure", instance_state(instance),
                      "admin_endpoint=%d owner=%d launch_exit=%s service_stream=%d native_stream=%d" %
                      (any(instance.glob("run/*/admin.sock")), bool(find_owner()), launcher.poll(),
                       service_log.stat().st_size > 0, view_log.stat().st_size > 0), flush=True)
            except Exception:
                print("secondary macOS diagnostics failure", flush=True)
            if captures.failure and error is not captures.failure:
                raise captures.failure from error
        raise
    finally:
        # Only a process executing this exact freshly unpacked entry can match.
        failed = sys.exc_info()[0] is not None
        try:
            owner = find_owner()
            if owner:
                os.kill(owner, signal.SIGTERM)
            launcher.wait(10)
        except Exception:
            if not failed:
                raise
            print("secondary owned launcher cleanup failure", flush=True)


def unix(stage):
    # Exercise the real renderer under the OS WebView. No response fixtures
    # or developer ports. Require both expected initial messages.
    with tarfile.open(package) as src:
        # Our desktop tarballs contain regular files only. Use exclusive
        # creation and reject traversal, links and duplicates on Python 3.11 too.
        for member in src:
            path = Path(member.name)
            assert member.isfile() and not path.is_absolute() and ".." not in path.parts
            target = stage / path
            target.parent.mkdir(parents=True, exist_ok=True)
            with target.open("xb") as destination:
                destination.write(src.extractfile(member).read())
            target.chmod(member.mode & 0o755)
    if sys.platform == "darwin":
        base = stage / "Octact.app/Contents/Resources"
        args = [base / "OctactView", "view"]
        exe = base.parent / "MacOS/octact"
    else:
        base = stage / "Octact"
        args = ["/usr/bin/python3", "-I", "-B", base / "workbench.py", "view"]
        exe = base / "octact"
        assert "NEEDED" not in subprocess.check_output(["readelf", "-d", exe]).decode()
        headless = subprocess.run([exe, "desktop", "--instance-dir", stage / "headless"],
                                  env={"HOME": str(stage)}, capture_output=True, timeout=10)
        assert headless.returncode == 50 and b"ERR_HEADLESS_DISPLAY" in headless.stderr
        assert not (stage / "headless/installed").exists()
        print("headless desktop refused: ERR_HEADLESS_DISPLAY", flush=True)
    version = subprocess.check_output([exe, "version"], text=True)
    assert os.environ["GOOS"] + "/" + os.environ["GOARCH"] in version
    assert os.environ["GITHUB_SHA"] in version
    nonce = secrets.token_urlsafe(32)
    html = (base / "workbench.html").read_bytes().replace(b"OCTACT_DOCUMENT_TOKEN", nonce.encode())
    with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        watchdog = threading.Timer(60, proc.kill)
        watchdog.start()
        try:
            proc.stdin.write(base64.b64encode(html) + b"\n")
            proc.stdin.flush()
            calls = set()
            for _ in range(2):
                raw = base64.b64decode(proc.stdout.readline())
                assert raw.startswith(b"A")
                obj = json.loads(raw[1:])
                assert obj["nonce"] == nonce and obj["v"] == 1 and obj["args"] == {}
                calls.add(obj["op"])
            assert calls == {"readIdentity", "listNodes"}
        finally:
            watchdog.cancel()
            proc.terminate()

    print("standalone native view request envelopes OK", flush=True)
    verify_unix_entry(stage, exe)


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("assertions are required")
    if any(Path("dist").glob("window-*.png")):
        raise RuntimeError("use a fresh evidence directory")
    version = os.environ.get("OCTACT_RELEASE_TAG", "")
    name = "Octact-desktop-" + (version + "-" if version else "") + os.environ["GOOS"] + "-" + os.environ["GOARCH"]
    package = Path("dist") / (name + (".zip" if os.name == "nt" else ".tar.gz"))
    revision = os.environ["GITHUB_SHA"]
    digest = hashlib.sha256(package.read_bytes()).hexdigest()
    print(name, revision, digest, flush=True)
    windows_ci = sys.argv[1:] == ["--windows-ci"]
    refusal = None
    if windows_ci:
        if os.name != "nt" or os.environ["GOOS"] != "windows":
            raise RuntimeError("Windows CI requires a Windows host")
        from windows_tray_probe import controls, select_mode
        sdk = controls()
        refusal = sdk.observation
        print("SDK collection complete. Starting isolated package verification.", flush=True)
    # UDS enforces owner/mode on all ancestors and Darwin limits socket paths.
    try:
        if os.name == "nt":
            from windows_artifacts import workspace
            with workspace("Oc 中文 #&") as files:
                windows(files.root, refusal)
        else:
            with tempfile.TemporaryDirectory(prefix="Oc 中文 #&", dir=Path.home()) as temp:
                unix(Path(temp).resolve())
    except BaseException:
        if windows_ci:
            with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as summary:
                summary.write("### Windows desktop FAILED — packaged startup or shutdown evidence incomplete.\n")
        raise
    if windows_ci:
        if hashlib.sha256(package.read_bytes()).hexdigest() != digest:
            raise RuntimeError("package changed")
        # The package has now exited and the disposable instance is gone.
        # A successful refusal observation alone cannot certify this runner.
        try:
            mode = select_mode(sdk)
            if (mode == "refusal") != (refusal is not None):
                raise RuntimeError("inconsistent package and SDK outcomes")
        except RuntimeError:
            with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as summary:
                summary.write("### Windows desktop FAILED — SDK evidence incomplete or inconsistent.\n")
            raise
        if refusal is not None:
            if any(Path("dist").glob("window-*.png")):
                raise RuntimeError("inconsistent refusal evidence")
            outcome = ("Hosted ARM64 safety refusal PASS only. Both SDK controls failed HWND and GUID add. "
                       "Full desktop and tray pending hardware (Item 261).")
        else:
            if not all(Path("dist/window-" + phase + ".png").is_file() for phase in ("ready", "paused")):
                raise RuntimeError("missing Windows evidence")
            outcome = "Full Windows desktop PASS (SDK tray, workbench, authenticated stop, screenshots and exit)."
        if refusal is not None:
            package.unlink()
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as outputs:
            outputs.write(f"mode={mode}\n")
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as summary:
            summary.write(f"### {outcome}\n\n{revision} · {name} · SHA-256 {digest}\n")
        print(outcome, flush=True)
    if refusal is None:
        print("desktop launch and service smoke PASS", flush=True)
        if all(Path("dist/window-" + phase + ".png").is_file() for phase in ("ready", "paused")):
            print("window evidence PASS")
        else:
            print("window evidence NOT VERIFIED")
            if sys.platform != "darwin":
                sys.exit(1)
