import subprocess
import unittest
from unittest.mock import patch

from startup_report import markers
from test_desktop import MacCaptures


class DiagnosticTests(unittest.TestCase):
    def test_only_known_labels(self):
        raw = ("OctactStage bridge-delivered\n"
               "OctactStage service-ready private-data\n"
               "OctactStage arbitrary\n"
               "error ERR_AUTH_FAILED · private-data\n"
               "ERR_SECRET_PAYLOAD\n"
               "ERR_TIMEOUT_extra\n")
        self.assertEqual(list(markers(raw)), ["bridge-delivered", "ERR_AUTH_FAILED"])

    @patch("test_desktop.print", new=lambda *args, **kwargs: None)
    @patch("test_desktop.subprocess.run")
    def test_crash_is_deferred_and_first_failure_survives(self, run):
        run.side_effect = [subprocess.CompletedProcess([], -6), subprocess.TimeoutExpired([], 20)]
        shots = MacCaptures()
        shots.collect("capture", "123", "Octact · 工作台就绪", "ready.png", lambda: True)
        shots.collect("capture", "123", "Octact · 已急停", "paused.png", lambda: True)
        self.assertEqual(run.call_count, 2)
        with self.assertRaisesRegex(RuntimeError, "工作台就绪 .*exit=-6"):
            shots.verify()

    @patch("test_desktop.print")
    @patch("test_desktop.subprocess.run")
    def test_only_permission_denial_can_be_unverified(self, run, output):
        for code in (2, 3, 4, 5, 6, 10, 11, 12, 13, 14, 15):
            run.return_value = subprocess.CompletedProcess([], code, stdout=b"policy=prohibited\nprivate\n")
            shots = MacCaptures()
            shots.collect("capture", "123", "Octact · 工作台就绪", "ready.png", lambda: True)
            with self.assertRaisesRegex(RuntimeError, f"exit={code} stage="):
                shots.verify()
        self.assertNotIn("private", str(output.call_args_list))
        self.assertNotIn("CAPTURE_UNAVAILABLE", str(output.call_args_list))

    @patch("test_desktop.print", new=lambda *args, **kwargs: None)
    @patch("test_desktop.save_window")
    @patch("test_desktop.subprocess.run")
    def test_no_permission_or_changed_owner_never_saves(self, run, save):
        run.side_effect = [subprocess.CompletedProcess([], 77), subprocess.CompletedProcess([], 0)]
        shots = MacCaptures()
        shots.collect("capture", "123", "Octact · 工作台就绪", "ready.png", lambda: True)
        shots.verify()
        shots.collect("capture", "123", "Octact · 已急停", "paused.png", lambda: False)
        with self.assertRaisesRegex(RuntimeError, "window changed"):
            shots.verify()
        save.assert_not_called()


if __name__ == "__main__":
    unittest.main()
