"""Compile an independent Windows SDK control in a disposable directory."""
import hashlib
import os
import re
from pathlib import Path
import struct
import subprocess
from typing import NamedTuple, Optional

from windows_artifacts import VerificationError, execute_once, identity, phase, workspace


def matches_pe(data, arch):
    if len(data) < 64 or data[:2] != b"MZ":
        return False
    offset, = struct.unpack_from("<I", data, 60)
    machine = {"amd64": 0x8664, "arm64": 0xaa64}[arch]
    return 64 <= offset <= len(data) - 6 and struct.unpack_from("<4sH", data, offset) == (b"PE\0\0", machine)


def build(files, arch):
    folder = files.root
    source = Path("platform/windows/testdata/tray_probe.cpp").resolve()
    (folder / "probe.cpp").write_bytes(source.read_bytes())
    vswhere = Path(os.environ["ProgramFiles(x86)"]) / "Microsoft Visual Studio/Installer/vswhere.exe"
    installs = subprocess.check_output(
        [vswhere, "-products", "*", "-prerelease", "-utf8", "-property", "installationPath"],
        timeout=20, encoding="utf-8").splitlines()
    if not installs:
        for key in ("ProgramW6432", "ProgramFiles", "ProgramFiles(x86)"):
            if key in os.environ:
                installs.extend((Path(os.environ[key]) / "Microsoft Visual Studio").glob("*/*"))
    targets = ("arm64", "amd64_arm64", "x86_arm64") if arch == "arm64" else ("amd64",)
    for install in installs:
        setup = Path(install) / "VC/Auxiliary/Build/vcvarsall.bat"
        if not setup.is_file():
            continue
        for target in targets:
            script = ('@echo off\ncall "%VC_SETUP%" ' + target + ' >nul\n'
                      'if errorlevel 1 exit /b 1\n'
                      'cl /nologo /MT /EHsc probe.cpp /link user32.lib shell32.lib ole32.lib\n')
            (folder / "build.cmd").write_text(script, encoding="ascii")
            result = subprocess.run(["cmd.exe", "/d", "/c", "build.cmd"], cwd=folder,
                                    env={**os.environ, "VC_SETUP": str(setup)},
                                    capture_output=True, timeout=90)
            if result.returncode:
                continue
            binary = folder / "probe.exe"
            original = identity(binary)
            image = files.read(binary, original, "build")
            if matches_pe(image, arch):
                print("tray control MSVC target", arch, flush=True)
                return binary, original, hashlib.sha256(image).hexdigest()
    raise RuntimeError("Windows SDK control build failed or wrong PE architecture")


def record_result(log, record):
    with phase("console"):
        print(record, end="", flush=True)
    if log is not None:
        with phase("log-write"):
            if log.write(record) != len(record):
                raise RuntimeError("short write")
        with phase("log-flush"):
            log.flush()


def run(arch, hosted, log):
    with workspace("octact-tray-") as files:
        with phase("build"):
            exe, original, stamp = build(files, arch)
        with phase("pre-digest"):
            image = files.read(exe, original, "pre-digest")
            if not matches_pe(image, arch) or hashlib.sha256(image).hexdigest() != stamp:
                raise RuntimeError("SDK image changed before launch")
        result = execute_once([exe, "--hosted"] if hosted else [exe], timeout=20)
        with phase("output"):
            output = result.stdout.decode("ascii").replace("\r\n", "\n")
        record_result(log, f"MSVC PE={arch} sha256={stamp}\n{output}exit={result.returncode}\n")
        with phase("stderr"):
            if result.stderr:
                raise RuntimeError("unexpected SDK stderr")
        with phase("post-digest"):
            after = hashlib.sha256(files.read(exe, original, "post-digest")).hexdigest()
            if after != stamp:
                raise RuntimeError("SDK image changed")
        record_result(log, f"SDK target={arch} handle_closed=1 stderr_empty=1 post_sha256={after}\n")
    record_result(log, f"SDK target={arch} cleanup=complete\n")
    return result.returncode, output


def eligible(env, version):
    # OCTACT_ARM_GATE is bound by the workflow to the runner context,
    # matrix entry and successful native safety tests, never a PR input.
    required = dict(GITHUB_ACTIONS="true", RUNNER_ENVIRONMENT="github-hosted",
                    RUNNER_OS="Windows", RUNNER_ARCH="ARM64", OCTACT_ARM_GATE="true",
                    GOOS="windows", GOARCH="arm64")
    return (all(env.get(k) == v for k, v in required.items())
            and version.major == 10 and version.build >= 22000 and version.product_type == 1)


def rejected(arch, result):
    # Validate the entire ordered stdout from this subprocess. Never
    # deserialize a previous job's file or infer a stage from LastError.
    if result is None:
        return False
    code, output = result
    wow = "0" if arch == "arm64" else "(?:0|34404)"
    add = r"tray control stage=add ok=0 error_hint=[0-9]{1,10}"
    records = [
        "tray control shell=1 taskbar=1 visible=1 same_session=1 default_input=1 job=1",
        # Hidden or zero-sized is an observation, not an API error. If no
        # child exists, require both a clean direct lookup and a readable,
        # independently witnessed enumeration. Unknowns never match either.
        r"tray layout bar_rect=1 bar_width=[1-9][0-9]* bar_height=[1-9][0-9]* "
        r"(?:present=1 lookup_error=0 scan_readable=1 witness=1 matches=1 agrees=1 "
        r"owner=1 visible=[01] rect=1 width=[0-9]+ height=[0-9]+|"
        r"present=0 lookup_error=0 scan_readable=1 witness=1 matches=0 agrees=1 "
        r"owner=-1 visible=-1 rect=0 width=-1 height=-1)",
        "tray context shell_owns_taskbar=1 hung=0 remote_session=0 tray_hidden_policy=0 notification_state=[56]",
        "tray control sta=1 owned=1 stock_icon=1 size=976",
        "tray control queue=1",
        "tray control identity=hwnd flags=3", add,
        "tray control identity=guid flags=35", add,
        f"tray host native=43620 wow={wow} shell_host=43620 shell_wow=0 same_logon=1 elevated=1 shell_elevated=1 job_ui=0",
        "tray host interactive=1 drive_type=3 explorer=1",
        "tray host client_cbs=1 xaml_cbs=1 client_core=1 monitors=[1-9][0-9]*",
    ]
    return (code == 3 and re.fullmatch("\n".join(records) + "\n", output) is not None
            and all(int(n) <= 0xffffffff for n in re.findall(r"error_hint=(\d+)", output)))


class Controls(NamedTuple):
    arch: str
    anchor: Optional[tuple]
    native: Optional[tuple]
    other: Optional[tuple]

    @property
    def observation(self):
        # This only chooses which evidence to collect. It never grants PASS.
        return self.anchor if self.native is None or self.native[0] != 0 else None


def collect(arch, anchor, probe):
    native = probe(arch)
    other = None
    if arch == "arm64" and anchor is not None and (native is None or native[0] != 0):
        other = probe("amd64")
    return Controls(arch, anchor, native, other)


def select_mode(evidence):
    arch, anchor, native, other = evidence
    if native is not None and native[0] == 0 and other is None:
        stages = [f"tray control stage={op} ok=1 error_hint=0"
                  for op in ("add", "version", "modify", "delete")]
        records = native[1].splitlines()
        expected = ["tray control sta=1 owned=1 stock_icon=1 size=976", "tray control queue=1",
                    "tray control identity=hwnd flags=3", *stages]
        if (records[3:10] != expected or len(records) not in (10, 13)
                or not records[0].startswith("tray control shell=")
                or " same_session=1 default_input=1 " not in records[0]
                or not records[1].startswith("tray layout bar_rect=")
                or not records[2].startswith("tray context shell_owns_taskbar=")
                or any(not s.startswith("tray host ") for s in records[10:])):
            raise RuntimeError("incomplete SDK success")
        return "desktop"
    if arch == "arm64" and anchor is not None and rejected(arch, native):
        if rejected("amd64", other):
            # Same Shell, notification state and hosted context, apart from
            # the process WOW field. Both independent PE checks are required.
            def context(output):
                return [re.sub(r" wow=\d+ ", " ", s) for s in output.splitlines()
                        if not s.startswith("tray control stage=")]
            if context(native[1]) == context(other[1]):
                return "refusal"
    raise RuntimeError("SDK registration failed without matching hosted controls")


def controls():
    import sys
    from windows_refusal import session

    arch = os.environ["GOARCH"]
    allow = eligible(os.environ, sys.getwindowsversion())
    anchor = session(os.getpid()) if allow else None

    with phase("log-open"):
        log = Path("dist/tray-control.log").open("x", encoding="ascii")
    try:
        def probe(target):
            try:
                result = run(target, os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted", log)
            except (OSError, RuntimeError, subprocess.SubprocessError, UnicodeError) as exc:
                if not allow:
                    raise
                # Retain a hard failure and collect independent evidence if
                # the session is still safe. Missing results can never pass.
                reason = str(exc) if isinstance(exc, VerificationError) else type(exc).__name__
                record_result(log, f"SDK target={target} unavailable {reason}\n")
                result = None
            if allow and session(os.getpid()) != anchor:
                raise RuntimeError("Shell changed during SDK checks")
            return result

        evidence = collect(arch, anchor, probe)
    finally:
        with phase("log-close"):
            log.close()
    if not allow:
        select_mode(evidence)  # unchanged strict standalone/full path
    return evidence


if __name__ == "__main__":
    # The standalone SDK check always requires real registration.
    code, _ = run(os.environ["GOARCH"], os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted", None)
    raise SystemExit(code)
