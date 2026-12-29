"""Convert verified intermediate packages into the only runnable release assets."""
import argparse
from pathlib import Path
import re

import bundle
import installers
from version import checked_notes, clean, require


def build(stage, output, tag, sha, system, arch):
    require(re.fullmatch("[0-9a-f]{40}", sha), "full SHA required")
    if tag != "dev":
        checked_notes(tag, sha)
    output.mkdir(parents=True, exist_ok=True)
    for kind in ("cli", "desktop"):
        dest = output / installers.name(kind, tag, system, arch)
        require(not dest.exists(), "installer already exists")
        if kind == "cli":
            binary = bundle.WINDOWS_CLI if system == "windows" else "octact"
            archive = stage / bundle.staging_cli(tag, system, arch)
            files = bundle.unpack(archive.read_bytes(), system)
            bundle.validate_payload(files, binary)
            bundle.verify_binary(files, "", tag, sha, system, arch)
            payload = {key: files[key] for key in (binary, "LICENSE", "THIRD_PARTY_NOTICES.txt", "SBOM.json")}
        else:
            archive = stage / bundle.staging_desktop(tag, system, arch)
            files = bundle.unpack(archive.read_bytes(), system)
            bundle.verify_desktop_files(files, tag, sha, system, arch)
            payload = {key.removeprefix("Octact/"): data for key, data in files.items()}
        if system == "windows":
            installers.windows(dest, payload, kind, tag, sha, arch)
        else:
            dest.write_bytes(installers.deb(payload, kind, tag, arch))
        data = dest.read_bytes()
        require(installers.read(data, kind, tag, sha, system, arch) == payload, "installer read-back mismatch")
        bundle.verify_installer(data, kind, tag, sha, system, arch)
        print(bundle.digest(data), dest.name)
        if (system, kind) == ("linux", "cli"):
            portable = output / bundle.tar_name(tag, arch)
            with portable.open("xb") as out:
                out.write(bundle.portable_cli(payload))
            data = portable.read_bytes()
            bundle.verify_portable(data, payload)
            print(bundle.digest(data), portable.name)
    if tag != "dev":
        clean(sha)


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("stage", type=Path)
    p.add_argument("output", type=Path)
    p.add_argument("tag")
    p.add_argument("sha")
    p.add_argument("system", choices=["windows", "linux"])
    p.add_argument("arch", choices=["amd64", "arm64"])
    build(**vars(p.parse_args()))
