"""Compile an independent Windows SDK control in a disposable directory."""
import os
from pathlib import Path
import struct
import subprocess
import tempfile


def build(folder, arch):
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
            data = binary.read_bytes()
            offset, = struct.unpack_from("<I", data, 60)
            if struct.unpack_from("<4sH", data, offset) == (b"PE\0\0", {"amd64": 0x8664, "arm64": 0xaa64}[arch]):
                print("tray control MSVC target", arch, flush=True)
                return binary
    raise RuntimeError("Windows SDK control build failed or wrong PE architecture")


def run(arch, hosted):
    with tempfile.TemporaryDirectory(prefix="octact-tray-") as temp:
        exe = build(Path(temp).resolve(), arch)
        args = [exe, "--hosted"] if hosted else [exe]
        result = subprocess.run(args, timeout=20, stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        print("tray control exit", result.returncode)
        return result.returncode


def main():
    arch = os.environ["GOARCH"]
    hosted = os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted"
    native = run(arch, hosted)
    if hosted and arch == "arm64" and native == 3:
        # Same logged-in Shell, independent SDK client under x64 emulation.
        # This comparison cannot replace or rescue the failed native run.
        print("tray diagnostic only: amd64 on arm64, native control FAILED", flush=True)
        run("amd64", hosted)
    return native


if __name__ == "__main__":
    raise SystemExit(main())
