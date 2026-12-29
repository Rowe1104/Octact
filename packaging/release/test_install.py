"""Exercise the POSIX installer with local downloads and no system writes."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

import bundle


@unittest.skipUnless(shutil.which("sh"), "requires POSIX sh")
class Install(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        script = Path(__file__).resolve().parents[2] / "scripts/install.sh"
        shutil.copyfile(script, self.root / "install.sh")
        self.stub("uname", 'if [ "$1" = -s ]; then echo Linux; else echo "$CPU"; fi')
        self.stub("id", "echo 1000")
        self.stub("dpkg", 'test "$1" = -i && cp "$2" deb-installed')
        self.stub("sudo", 'test "$1" = dpkg && test "$2" = -i && cp "$3" deb-installed')
        self.stub("curl", """
echo "$@" >> requests
while [ "$1" != -o ]; do shift; done
case "$3" in
    -w) echo https://github.com/Rowe1104/Octact/releases/tag/v1.2.3 ;;
    https://github.com/Rowe1104/Octact/releases/download/v1.2.3/*) cp "${3##*/}" "$2" ;;
    *) exit 1 ;;
esac""")
        self.archive = bundle.tar_name("v1.2.3", "amd64")
        self.deb = bundle.filename("v1.2.3", "linux", "arm64")
        files = {self.archive: bundle.portable_cli({"octact": b"binary"}), self.deb: b"deb"}
        for name, data in files.items():
            (self.root / name).write_bytes(data)
        self.sums = self.root / "SHA256SUMS"
        self.sums.write_bytes(bundle.sums(files))

    def stub(self, name, body):
        path = self.root / name
        path.write_bytes(("#!/bin/sh\nset -eu\n" + body + "\n").encode())
        path.chmod(0o755)

    def install(self, *args, cpu="x86_64", success=True):
        result = subprocess.run(["sh", "-c",
                                 'export PATH="$PWD:$PATH" HOME="$PWD" TMPDIR="$PWD"; sh install.sh "$@"',
                                 "test", *args], env=dict(os.environ, CPU=cpu), cwd=self.root,
                                text=True, capture_output=True, timeout=20)
        self.assertEqual(result.returncode == 0, success, result.stderr)
        self.assertFalse(list(self.root.glob("octact.*")))
        return result.stdout

    def test_syntax_and_options(self):
        subprocess.run(["sh", "-n", "install.sh"], cwd=self.root, check=True)
        self.assertIn("--version", self.install("--help"))
        self.assertIn("linux/arm64 (tar) -> /opt/my cli/bin/octact",
                      self.install("--dry-run", "--prefix", "/opt/my cli", cpu="aarch64"))
        self.assertIn("(deb)", self.install("--method", "deb", "--dry-run"))
        for args in (("--method", "rpm"), ("--prefix",), ("--version", "v01.2.3"),
                     ("--version", "v1.2.3\nother"), ("--method", "deb", "--prefix", "/opt")):
            self.install("--dry-run", *args, success=False)
        self.install("--dry-run", cpu="i686", success=False)
        self.assertFalse((self.root / "requests").exists())

    def test_missing_dependencies_stop_before_latest_lookup(self):
        # Hide system tools, including any real sudo, even on a developer machine.
        (self.root / "sudo").unlink()
        for tool in ("sha256sum", "awk", "mktemp"):
            self.stub(tool, "exit 90")
        for method, missing in (("tar", "tar"), ("deb", "sudo"), ("deb", "dpkg")):
            with self.subTest(method=method, missing=missing):
                if missing == "dpkg":
                    (self.root / "dpkg").unlink()
                result = subprocess.run(["sh", "-c", 'PATH="$PWD"; . ./install.sh', "test", "--method", method],
                                        cwd=self.root, env=dict(os.environ, CPU="x86_64"),
                                        capture_output=True, text=True, timeout=20)
                self.assertEqual(result.returncode, 1, result.stderr)
                self.assertIn(f"Octact: {missing} required", result.stderr)
                self.assertFalse((self.root / "requests").exists())

    def test_deb_as_root_needs_no_sudo(self):
        self.stub("id", "echo 0")
        self.stub("sudo", "exit 90")
        self.install("--method", "deb", cpu="arm64")
        self.assertEqual((self.root / "deb-installed").read_bytes(), b"deb")

    def test_tar_latest(self):
        self.install("--method", "tar")
        binary = self.root / ".local/bin/octact"
        self.assertEqual(binary.read_bytes(), b"binary")
        if os.name != "nt":
            self.assertEqual(binary.stat().st_mode & 0o777, 0o755)
        requests = (self.root / "requests").read_text().splitlines()
        self.assertEqual([row.split("/")[-1] for row in requests], ["latest", "SHA256SUMS", self.archive])

    def test_deb_pinned(self):
        self.install("--version", "v1.2.3", "--method", "deb", cpu="arm64")
        self.assertEqual((self.root / "deb-installed").read_bytes(), b"deb")
        self.assertNotIn("/latest", (self.root / "requests").read_text())

    def test_checksum_required_before_install(self):
        valid = self.sums.read_bytes()
        for bad in (valid * 2, valid.replace(b"  ", b" "), b"", None):
            if bad is None:
                self.sums.unlink()
            else:
                self.sums.write_bytes(bad)
            self.install("--method", "tar", success=False)
        self.sums.write_bytes(valid)
        (self.root / self.archive).write_bytes(bundle.portable_cli({"octact": b"changed"}))
        (self.root / self.deb).write_bytes(b"changed")
        self.install("--method", "tar", success=False)
        self.install("--method", "deb", cpu="arm64", success=False)
        self.assertFalse((self.root / ".local").exists())
        self.assertFalse((self.root / "deb-installed").exists())
