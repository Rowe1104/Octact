import unittest

from startup_report import markers


class DiagnosticTests(unittest.TestCase):
    def test_only_known_labels(self):
        raw = ("OctactStage bridge-delivered\n"
               "OctactStage service-ready private-data\n"
               "OctactStage arbitrary\n"
               "error ERR_AUTH_FAILED · private-data\n"
               "ERR_SECRET_PAYLOAD\n"
               "ERR_TIMEOUT_extra\n")
        self.assertEqual(list(markers(raw)), ["bridge-delivered", "ERR_AUTH_FAILED"])


if __name__ == "__main__":
    unittest.main()
