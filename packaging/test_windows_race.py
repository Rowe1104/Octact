import unittest

from windows_race import CASES, assess


class TestRaceGate(unittest.TestCase):
    def test_exit_zero_is_insufficient(self):
        good = ""
        for package, cases in CASES.items():
            good += "".join("--- PASS: " + case + " (0.01s)\n" for case in cases)
            good += "PASS\nok  \toctact/" + package + "\t0.1s\n"
        log = []
        self.assertTrue(assess(0, good, log.append))
        self.assertFalse(assess(1, good, log.append))
        self.assertFalse(assess(0, good.split("\n", 1)[1], log.append))
        for tail in ("fatal error: exception", "runtime.racefini()", "WARNING: DATA RACE",
                     "panic: timeout", "Exception 0xc0000005", "--- SKIP: test"):
            self.assertFalse(assess(0, good + tail + " private-value", log.append))
        self.assertNotIn("private-value", "\n".join(log))


if __name__ == "__main__":
    unittest.main()
