"""Preserve go test -v output and require the actual Windows safety cases."""
import re
import sys

CASES = {
    "TestIndicatorLossAfterVisibleFencesControlledInterval", "TestStopOrderResumeAndRestart",
    "TestGUIStop", "TestIndependentIndicatorExit", "TestPipeEndpointsAndSaturatedStop",
    "TestStopWhileWriterBlocked", "TestRestrictedWorkbenchRealIPC", "TestTrayLayout",
    "TestIndicatorStartupMessages", "TestTrayReceiver", "TestTrayIconAndCallback",
}


def verify(lines):
    seen = set()
    for line in lines:
        sys.stdout.buffer.write(line)
        match = re.fullmatch(rb"--- (PASS|SKIP|FAIL): (\w+) \([0-9.]+s\)", line.rstrip(b"\r\n"))
        if match and match[2].decode() in CASES:
            case = match[2].decode()
            if match[1] != b"PASS" or case in seen:
                raise RuntimeError("failed, skipped or duplicate native safety test")
            seen.add(case)
    if seen != CASES:
        raise RuntimeError("incomplete native safety tests")


if __name__ == "__main__":
    verify(sys.stdin.buffer)
