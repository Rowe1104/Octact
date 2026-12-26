"""Run only the Windows desktop race suite. Never emit raw diagnostic text."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys

CASES = {
    "core/app": (
        "TestDocumentRejectsUntrustedMessages", "TestWindowCommandsAreBounded",
        "TestNativeReceiptRejectsStaleMissingAndDuplicate",
    ),
    "core/internal/runtime": (
        "TestRestrictedDesktopCannotAttachOrManageInbound", "TestIncomingAliasIsLocalAndDistinct",
    ),
    "core/internal/ipc": (
        "TestVisibleRequiredEachTime", "TestIndicatorLossAfterVisibleFencesControlledInterval",
        "TestGateFailures",
    ),
    "platform/windows": (
        "TestRestrictedWorkbenchRealIPC", "TestPipeEndpointsAndSaturatedStop", "TestFrameHitZones",
    ),
}
ERRORS = {
    "race": r"DATA RACE|race detected|ThreadSanitizer:|RACE detector",
    "racefini": r"runtime\.racefini",
    "crash": r"fatal error|panic:|SIG(?:SEGV|ABRT|BUS|ILL)|access violation|exception 0x|unexpected fault|stack overflow|runtime error:|exit status [1-9]",
    "incomplete": r"(?m)^FAIL\b|--- (?:SKIP|FAIL):|no tests to run|test timed out|build failed",
}


def assess(code, text, report=print):
    """Validate the complete merged stream, including text AFTER PASS."""
    failures = [key for key, pattern in ERRORS.items() if re.search(pattern, text, re.I)]
    if code:
        failures.append("nonzero-exit")
    for package, names in CASES.items():
        if not re.search(r"(?m)^ok\s+octact/" + re.escape(package) + r"\s+", text):
            failures.append("package:" + package)
        for name in names:
            passes = re.findall(r"(?m)^--- PASS: " + name + r" \(([0-9.]+s)\)", text)
            if len(passes) != 1:
                failures.append("missing-or-duplicate:" + name)
            else:
                report(name + " PASS " + passes[0])
    report("exit=" + str(code) + " findings=" + (",".join(failures) or "none"))
    return not failures


def run():
    def output(*args):
        return subprocess.check_output(args, stderr=subprocess.STDOUT, timeout=20, text=True).strip()

    keys = "GOHOSTOS GOHOSTARCH GOOS GOARCH GOVERSION CGO_ENABLED".split()
    if output("go", "env", *keys).split() != ["windows", "amd64"] * 2 + ["go1.27.5", "1"]:
        raise RuntimeError("unexpected Go environment")
    cc = shutil.which("gcc")
    if not cc or output(cc, "-dumpmachine") != "x86_64-w64-mingw32":
        raise RuntimeError("required x64 MinGW-w64 GCC unavailable")
    library = Path(output(cc, "--print-file-name=libsynchronization.a"))
    if not library.is_file():
        raise RuntimeError("missing MinGW-w64 synchronization library")
    version = output(cc, "-dumpfullversion")
    if not re.fullmatch(r"\d+(\.\d+)*", version):
        raise RuntimeError("unexpected GCC version")
    print("windows/amd64 go1.27.5 CGO_ENABLED=1 MinGW-w64 GCC " + version)
    env = dict(os.environ, CC="gcc", GOTOOLCHAIN="local", GOFLAGS="", GORACE="halt_on_error=1 exitcode=66")
    pattern = "^(" + "|".join(n for names in CASES.values() for n in names) + ")$"
    cmd = ["go", "test", "-mod=readonly", "-count=1", "-race", "-v", "-timeout=90s",
           "-run", pattern, *("./" + p for p in CASES)]
    result = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=env, timeout=420)
    return assess(result.returncode, result.stdout.decode("utf-8", errors="replace"))


if __name__ == "__main__":
    try:
        passed = run()
    except subprocess.TimeoutExpired:
        print("Windows race timeout", flush=True)
        sys.exit(1)
    except (subprocess.SubprocessError, OSError, RuntimeError) as error:
        print("Windows race toolchain or execution failure", type(error).__name__)
        sys.exit(1)
    sys.exit(0 if passed else 1)
