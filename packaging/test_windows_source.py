"""Exercise real Windows module staging without mutating the checkout."""
from concurrent.futures import ThreadPoolExecutor
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

from PIL import Image
from desktop import windows_resource, windows_source


class ExpectedBuildFailure(Exception):
    pass


class WindowsSourceTests(unittest.TestCase):
    def test_concurrent_staging_and_failure_cleanup(self):
        env = {**os.environ, "GOOS": "windows", "CGO_ENABLED": "0", "GOWORK": "off"}
        packages = ("./platform/windows", "./platform/windows/launcher")
        host = subprocess.check_output(["go", "env", "GOHOSTARCH"], text=True).strip()
        env.setdefault("GOARCH", host)

        def objects(cwd=None):
            return subprocess.check_output(
                ["go", "list", "-mod=readonly", "-f", "{{len .SysoFiles}}", *packages],
                env=env, cwd=cwd, text=True).splitlines()

        self.assertEqual(objects(), ["0", "0"])
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with Image.open("assets/brand/octact-app-icon.jpg") as image:
                windows_resource(root, image, env["GOARCH"])
            icon = root / "icon.syso"
            with windows_source(icon, env) as first:
                transport = first / "core/internal/transport"
                self.assertTrue((transport / "easytier.go").is_file())
                self.assertFalse((transport / "overlay_disabled.go").exists())
                with self.assertRaises(ExpectedBuildFailure):
                    with windows_source(icon, env) as second:
                        self.assertNotEqual(first, second)
                        launcher = root / "OctactDesktop.exe"
                        test_args = ["go", "test", "-mod=readonly", "-count=1", "-run", "^TestTrayLayout$"]
                        if os.name != "nt" or env["GOARCH"] != host:
                            test_args += ["-c", "-o", root / "windows.test.exe"]
                        with ThreadPoolExecutor(2) as pool:
                            test = pool.submit(subprocess.run, [*test_args, packages[0]],
                                               env=env, check=True, timeout=120)
                            build = pool.submit(subprocess.run, [
                                "go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath",
                                "-ldflags", "-H windowsgui", "-o", launcher, packages[1]],
                                cwd=first, env=env, check=True, timeout=120)
                            self.assertEqual(objects(), ["0", "0"])
                            self.assertEqual(objects(first), ["1", "1"])
                            self.assertEqual(objects(second), ["1", "1"])
                            test.result()
                            build.result()
                            self.assertIn(b".rsrc\0", launcher.read_bytes())
                        # Deliberately fail a build in just one staging directory.
                        failed = subprocess.run(["go", "build", "./no-such-package"], cwd=second,
                                                env=env, capture_output=True)
                        self.assertNotEqual(failed.returncode, 0)
                        self.assertIn(b"no-such-package", failed.stderr)
                        raise ExpectedBuildFailure
                self.assertFalse(second.exists())
                self.assertEqual(objects(first), ["1", "1"])
            self.assertFalse(first.exists())
        self.assertEqual(objects(), ["0", "0"])


if __name__ == "__main__":
    unittest.main()
