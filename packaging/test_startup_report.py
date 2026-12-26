import subprocess
import unittest
from unittest.mock import patch

from PIL import Image, ImageDraw

from startup_report import markers
from test_desktop import MacCaptures, paint_error


class ActionRegionTests(unittest.TestCase):
    # Synthetic color masks for the detector only, never used for evidence.
    def frame(self, mac, stop=False, restore=False, badge=False):
        frame = Image.new("RGB", (320, 200), "#161b22")
        draw = ImageDraw.Draw(frame)
        x = 266 if mac else 230
        if mac:
            draw.rectangle((2, 2, 4, 4), fill="#ff604d")
            draw.rectangle((8, 2, 10, 4), fill="#ffbf20")
        else:
            draw.rectangle((306, 1, 319, 10), fill="#c42b1c")
        draw.rectangle((180, 110, 210, 118), fill="#00d4ff")
        if stop:
            draw.rectangle((x, 3, x + 18, 6), fill="#be123c")
        if restore:
            draw.rectangle((x, 7, x + 18, 10), fill="#00d4ff")
        if badge:
            draw.rectangle((x - 16, 5, x - 6, 7), fill="#ffbf20")
        return frame

    def test_chrome_never_counts_as_an_action(self):
        for platform in ("darwin", "win32", "linux"):
            mac = platform == "darwin"
            ready = self.frame(mac, stop=True)
            paused = self.frame(mac, restore=True, badge=True)
            self.assertIsNone(paint_error(ready, False, platform))
            self.assertIsNone(paint_error(paused, True, platform))
            self.assertEqual(paint_error(ready, True, platform), "stop-still-visible")
            self.assertIsNotNone(paint_error(paused, False, platform))
            self.assertIsNotNone(paint_error(self.frame(mac), False, platform))
            self.assertEqual(paint_error(self.frame(mac, restore=True), True, platform), "pause-status-missing")
            self.assertEqual(paint_error(self.frame(mac, badge=True), True, platform), "restore-missing")
            self.assertIsNotNone(paint_error(self.frame(mac, True, True, True), True, platform))
            self.assertIsNotNone(paint_error(self.frame(mac, True, True, True), False, platform))

    def test_wrong_action_region(self):
        self.assertIsNotNone(paint_error(self.frame(False, stop=True), False, "darwin"))
        self.assertIsNotNone(paint_error(self.frame(True, restore=True, badge=True), True, "linux"))

    @patch("test_desktop.print")
    @patch("test_desktop.subprocess.run")
    @patch("PIL.Image.open")
    def test_failed_frame_reports_only_the_stage(self, opened, run, output):
        opened.return_value.__enter__.return_value = self.frame(True, stop=True).resize((960, 600))
        run.return_value = subprocess.CompletedProcess([], 0)
        shots = MacCaptures()
        with patch("test_desktop.sys.platform", "darwin"):
            shots.collect("capture", "123", "Octact · 已急停", "private.png", lambda: True)
        with self.assertRaisesRegex(RuntimeError, "stop-still-visible"):
            shots.verify()
        self.assertNotIn("private.png", str(output.call_args_list))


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
