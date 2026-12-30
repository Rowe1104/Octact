"""Build the desktop edition. Portable updater archives use release/bundle.py."""
import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile


sys.path.insert(0, str(Path(__file__).resolve().parent / "release"))
import ocr
from bundle import (WINDOWS_CLI, WINDOWS_GUI, desktop_member, staging_desktop, inventory,
                    skills, verify_desktop, verify_easytier, verify_x11)
from icons import linux_icons, windows_resource, windows_source
from version import checked_notes, clean, require

SDK = "5ea526bbd728adda0da4d31219267e96460494a427e4894c4e09d9f320f4b9aa"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def build_linux_helper(home, arch):
    # Dynamic dependencies belong exclusively to the helper's X11 adapter.
    # CC may include a target and sysroot for cross-builds.
    helper = home / "helper"
    helper.mkdir()
    source = Path("platform/linux/helper")
    for name in ("gui-helper", "portal.py"):
        shutil.copyfile(source / name, helper / name)
    cc = shlex.split(os.environ.get("CC", "cc"))
    require(cc, "missing Linux X11 compiler")
    subprocess.run([*cc, "-std=c17", "-O2", "-Wall", "-Wextra", "-Werror", "-fPIC", "-shared",
                    "-Wl,-z,defs", "-Wl,-z,relro,-z,now", "-o", helper / "x11.so", source / "x11.c",
                    "-lX11", "-lXext", "-lXtst", "-lXss"], check=True)
    verify_x11((helper / "x11.so").read_bytes(), arch)
    return "".join(" -X main." + var + "=" + digest(helper / file)
                   for var, file in (("helperSHA256", "gui-helper"), ("portalSHA256", "portal.py"),
                                     ("x11SHA256", "x11.so")))


def build(args, root):
    verify_easytier()
    system, arch = args.system, args.arch
    win = system == "windows"
    home = root / "Octact"
    home.mkdir()

    def member(name):
        path = home / desktop_member(system, name)
        path.parent.mkdir(parents=True, exist_ok=True)
        return path

    for name, data in skills().items():
        member(name).write_bytes(data)
    html = member("workbench.html")
    shutil.copyfile("desktop/dist/workbench.html", html)
    if b"OCTACT_DOCUMENT_TOKEN" not in html.read_bytes():
        raise ValueError("run pnpm native first")
    native = member("WebView2Loader.dll" if win else "workbench.py")
    if win:
        if not args.sdk or digest(args.sdk) != SDK:
            raise ValueError("expected Microsoft.Web.WebView2 1.0.3537.50 nupkg")
        cpu = "x64" if arch == "amd64" else "arm64"
        with zipfile.ZipFile(args.sdk) as sdk:
            native.write_bytes(sdk.read("build/native/" + cpu + "/WebView2Loader.dll"))
            member("WebView2-LICENSE.txt").write_bytes(sdk.read("LICENSE.txt"))
    else:
        for name, data in linux_icons().items():
            member(name).write_bytes(data)
        shutil.copyfile("platform/linux/helper/workbench.py", native)
        entry = Path("packaging/linux/Octact.desktop").read_bytes()
        if args.tag:
            entry += f"\nX-Octact-Version={args.tag}\n".encode()
        (home / "Octact.desktop").write_bytes(entry)
    runtime = ocr.build(args, root)
    for key, data in runtime.items():
        path = member("ocr/" + key)
        path.write_bytes(data)
        if not win and key == ocr.helper_name((system, arch)):
            path.chmod(0o755)
    ocr.smoke(member("ocr/models/keys.txt").parents[1], (system, arch))
    binary = home / (WINDOWS_CLI if win else "octact")
    flags = ("-s -w -X octact/core/app.revision=" + args.sha +
             " -X octact/core/app.modified=false -X octact/core/app.DesktopHash=" +
             digest(html) + " -X octact/core/app.NativeHash=" + digest(native))

    flags += " -X octact/core/internal/node.ocrBundleHash=" + ocr.binding(runtime)
    if args.tag:
        flags += " -X octact/core/app.Version=" + args.tag

    env = {**os.environ, "GOARCH": arch, "GOOS": system, "CGO_ENABLED": "0"}

    def compile_go(package, path, link, cwd=None):
        subprocess.run(["go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath",
                        "-ldflags", link, "-o", path, package], check=True,
                       env=env, cwd=cwd)

    if win:
        windows_resource(root, arch, args.tag, desktop=True)
        env["GOWORK"] = "off"
        with windows_source(root / "icon.syso", env) as module:
            compile_go("./platform/windows", binary, flags, module)
            compile_go("./platform/windows/launcher", home / WINDOWS_GUI,
                       "-s -w -H windowsgui -X main.digest=" + digest(binary), module)
    else:
        compile_go("./platform/" + system, binary, flags + build_linux_helper(home, arch))
    payload = inventory(binary, args.tag or "dev", args.sha, system, arch,
                        Path("desktop/dist/THIRD-PARTY.txt").read_bytes())
    sbom = json.loads(payload.pop("SBOM.json"))
    for name, data in payload.items():
        member(name).write_bytes(data)
    member("REVISION").write_bytes((args.sha + "\n").encode())
    shutil.copy("docs/easytier.md", member("easytier.md"))
    shutil.copy("packaging/GPL-3.0.txt", member("GPL-3.0.txt"))
    shutil.copy("docs/desktop.md", member("README.md"))
    if win:
        sbom["components"].append({"type": "library", "name": "Microsoft.Web.WebView2Loader",
                                   "version": "1.0.3537.50", "hashes": [{"alg": "SHA-256", "content": digest(native)}]})
    sbom["components"].extend(ocr.components(runtime, (system, arch), args.sha))
    member("SBOM.json").write_bytes((json.dumps(sbom, indent=2) + "\n").encode())
    if subprocess.check_output(["go", "env", "GOHOSTOS"], text=True).strip() == system and \
            subprocess.check_output(["go", "env", "GOHOSTARCH"], text=True).strip() == arch:
        version = subprocess.check_output([binary, "version"]).decode()
        require(version.startswith(f"Octact {args.tag or 'dev'} {system}/{arch} go1.27.5 revision={args.sha} modified=false "),
                "wrong native version")
    return home


def package(args):
    if not re.fullmatch("[a-f0-9]{40}", args.sha):
        raise ValueError("full revision required")
    if args.tag:
        checked_notes(args.tag, args.sha)
        staging_desktop(args.tag, args.system, args.arch)
        require(subprocess.check_output(["go", "env", "GOVERSION"], text=True).strip() == "go1.27.5", "Go version")
        subprocess.run(["go", "mod", "verify"], check=True)
    args.out.mkdir(exist_ok=True, parents=True)
    if args.tag:
        name = staging_desktop(args.tag, args.system, args.arch)
    else:
        ext = ".zip" if args.system == "windows" else ".tar.gz"
        name = f"Octact-desktop-{args.system}-{args.arch}{ext}"
    archive = args.out / name
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        base = build(args, root)
        files = {p.relative_to(root).as_posix(): p for p in base.rglob("*") if p.is_file()}
        if args.system == "windows":
            with zipfile.ZipFile(archive, "x", zipfile.ZIP_DEFLATED) as z:
                for key in sorted(files):
                    z.writestr(zipfile.ZipInfo(key), files[key].read_bytes(), zipfile.ZIP_DEFLATED)
        else:
            with archive.open("xb") as stream, gzip.GzipFile(fileobj=stream, mode="wb", mtime=0, filename="") as gz, tarfile.open(fileobj=gz, mode="w", format=tarfile.USTAR_FORMAT) as z:
                for key in sorted(files):
                    info = z.gettarinfo(str(files[key]), key)
                    info.mode = 0o755 if files[key].name in ("octact", "Octact.desktop", "gui-helper", "octact-ocr-helper") else 0o644
                    info.uid = info.gid = info.mtime = 0
                    info.uname = info.gname = ""
                    with files[key].open("rb") as f:
                        z.addfile(info, f)
        data = archive.read_bytes()
        verify_desktop(data, args.tag or "dev", args.sha, args.system, args.arch)
        if args.tag:
            clean(args.sha)
        print(digest(archive), archive.name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("system", choices=["windows", "linux"])
    parser.add_argument("arch", choices=["amd64", "arm64"])
    parser.add_argument("out", type=Path)
    parser.add_argument("--tag", help="reviewed stable version, requires a clean complete checkout")
    parser.add_argument("--ocr-cache", type=Path, help="directory of hash-pinned OCR build inputs")
    parser.add_argument("--offline", action="store_true", help="require existing OCR build inputs")
    parser.add_argument("--sdk", type=Path)
    parser.add_argument("--sha", required=True)
    package(parser.parse_args())
