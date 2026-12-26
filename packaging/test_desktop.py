"""Native CI smoke. Never install, contact GitHub, or grant inbound access."""
import base64
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import threading
import time
import zipfile
import tarfile


def windows(stage):
    with zipfile.ZipFile(next(Path("dist").glob("*.zip"))) as src:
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


def unix(stage):
    # Exercise the real renderer under the OS WebView. No response fixtures
    # or developer ports. Require both expected initial messages.
    with tarfile.open(next(Path("dist").glob("*.tar.gz"))) as src:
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
    subprocess.run([exe, "version"], check=True)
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


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="Octact 中文 # & ") as directory:
        (windows if os.name == "nt" else unix)(Path(directory))
