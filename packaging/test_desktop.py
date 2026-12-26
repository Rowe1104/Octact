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


def windows(stage):
    with zipfile.ZipFile(package) as src:
        src.extractall(stage)
    exe = stage / "Octact/octact.exe"
    instance = stage / "instance"
    # Run the exact image used by the GUI launcher, with an isolated profile.
    process = subprocess.Popen([exe, "desktop", "--instance-dir", instance])
    try:
        for _ in range(80):
            if process.poll() is not None:
                raise AssertionError("desktop exited early")
            if (instance / "webview").is_dir():
                break
            time.sleep(.25)
        assert (instance / "webview").is_dir()
        time.sleep(3)
        assert process.poll() is None
        state = json.loads(subprocess.check_output(
            [exe, "inspect", "--json", "--instance-dir", instance]))["result"]
        assert not state["enabled"] and state["indicator_ready"]
        subprocess.run([exe, "pause", "--instance-dir", instance], check=True)
    finally:
        process.terminate()
        process.wait()



def wait_for(label, probe, timeout=30):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = probe()
        if value:
            return value
        time.sleep(.2)
    raise TimeoutError(label)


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
    instance = stage / "i" if mac else stage / "Octact/default"
    view_log = stage / "view.log"
    if mac:
        with (app / "Contents/Info.plist").open("rb") as f:
            plist = plistlib.load(f)
        assert plist["CFBundleExecutable"] == exe.name and not plist["LSBackgroundOnly"]
        subprocess.run(["codesign", "--verify", "--deep", "--strict", app], check=True)
        for binary in [exe, app / "Contents/Resources/OctactView"]:
            assert subprocess.check_output(["lipo", "-archs", binary], text=True).strip() == (
                "x86_64" if arch == "amd64" else "arm64")
        view_log.touch(mode=0o600)
        launch = ["open", "-n", "-W", "--stderr", view_log, app, "--args",
                  "--instance-dir", instance]
    else:
        entry = exe.with_name("Octact.desktop")
        assert os.access(entry, os.X_OK) and os.access(exe, os.X_OK)
        subprocess.run(["desktop-file-validate", entry], check=True)
        env["XDG_CONFIG_HOME"] = str(stage)
        # Xvfb has no verified login seat. Demand the real restricted flow.
        env.pop("WAYLAND_DISPLAY", None)
        env.pop("XDG_SESSION_TYPE", None)
        launch = ["gio", "launch", entry]

    def find_owner():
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

    def window_id(title):
        result = subprocess.run(["xdotool", "search", "--onlyvisible", "--name", "^" + title + "$"],
                                capture_output=True, text=True)
        return result.stdout.strip().splitlines()[-1] if result.returncode == 0 else None

    def window(title):
        def check():
            assert find_owner() == pid, "desktop exited or changed owner"
            if mac:
                return title in view_log.read_text(errors="replace").splitlines()
            return window_id(title)
        wait_for(title, check)
        print("native window", title, flush=True)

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

    launcher = subprocess.Popen(launch, env=env)
    try:
        if not mac:
            assert launcher.wait(10) == 0
            prompt = wait_for("restricted confirmation", lambda: window_id("Octact"))
            # Only the disposable Xvfb keyboard is used. No pointer automation.
            subprocess.run(["xdotool", "windowfocus", "--sync", prompt, "key", "Tab", "space"],
                           timeout=5, check=True)
        pid = wait_for("desktop owner", find_owner)
        window("Octact · 工作台就绪" if mac else "Octact · 仅出站")
        state = inspect("inspect")
        assert state["policy_valid"] and state["audit_ready"] and not state["paused"]
        assert state["indicator_ready"] is mac and not state["enabled"]
        if not mac:
            inspect("serve", "--listen", "127.0.0.1:37681", denied=True)
            assert not inspect("inspect")["enabled"]
        inspect("pause")
        window("Octact · 已急停")
        assert inspect("inspect")["paused"]
        if not mac:
            inspect("resume", denied=True)
            assert inspect("inspect")["paused"]
        print("authenticated service and live pause round trip OK", flush=True)
    finally:
        # Only a process executing this exact freshly unpacked entry can match.
        owner = find_owner()
        if owner:
            os.kill(owner, signal.SIGTERM)
        launcher.wait(10)


def unix(stage):
    # Exercise the real renderer under the OS WebView. No response fixtures
    # or developer ports. Require both expected initial messages.
    with tarfile.open(package) as src:
        src.extractall(stage, filter="data")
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
        assert headless.returncode and b"ERR_HEADLESS_DISPLAY" in headless.stderr
    version = subprocess.check_output([exe, "version"], text=True)
    assert os.environ["GOOS"] + "/" + os.environ["GOARCH"] in version
    assert os.environ["GITHUB_SHA"] in version
    nonce = secrets.token_urlsafe(32)
    html = (base / "workbench.html").read_bytes().replace(b"OCTACT_DOCUMENT_TOKEN", nonce.encode())
    with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        watchdog = threading.Timer(30, proc.kill)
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
    name = "Octact-desktop-" + os.environ["GOOS"] + "-" + os.environ["GOARCH"]
    package = Path("dist") / (name + (".zip" if os.name == "nt" else ".tar.gz"))
    print(name, os.environ["GITHUB_SHA"], hashlib.sha256(package.read_bytes()).hexdigest(), flush=True)
    # UDS enforces owner/mode on all ancestors and Darwin limits socket paths.
    options = {} if os.name == "nt" else {"dir": Path.home()}
    with tempfile.TemporaryDirectory(prefix="Oc 中文 #&", **options) as directory:
        (windows if os.name == "nt" else unix)(Path(directory))
    print("desktop package smoke PASS", flush=True)
