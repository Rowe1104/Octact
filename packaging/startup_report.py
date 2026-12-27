"""Closed diagnostic vocabulary. Never echo native messages, titles or paths."""
import re

STAGES = frozenset("""
    session environment resources loader-verify client-config service-config service-lock
    service-initialize listen-stop listen-api listen-admin indicator-register indicator-watch
    indicator-registration-failed indicator-ready bar-session bar-image bar-spawn bar-bootstrap
    bar-subscribe bar-await-notice
    policy-activate service-ready admin-authenticated loader com window-create window-frame
    webview-environment webview-controller webview-configure webview-bridge mac-start
    instance-prepared indicator-launch bar-parent bar-stop bar-window tray-add bar-watch bar-exit
    tray-com tray-bitmap tray-icon tray-icon-info tray-window
    tray-no-taskbar tray-add-timeout tray-add-denied tray-version tray-modify tray-taskbar-event tray-receiver tray-configure
    bar-presented bar-visible bar-session-denied
    bar-not-visible window-presented navigation-complete web-process-lost bridge-request
    bridge-delivery-failed bridge-delivered view-not-visible webview-runtime
""".split())
CODES = frozenset("""
    ERR_UNAVAILABLE ERR_AUTH_FAILED ERR_DESKTOP_LOCKED ERR_SESSION_UNAVAILABLE
    ERR_HEADLESS_DISPLAY ERR_OS_PERMISSION_REQUIRED ERR_HASH_MISMATCH ERR_INVALID_PARAMS
    ERR_IO ERR_AUDIT ERR_BUSY ERR_REMOTE_PAUSED ERR_VERSION ERR_TIMEOUT ERR_STREAM
""".split())


def markers(text):
    for line in text.splitlines():
        prefix, _, label = line.partition(" ")
        if prefix == "OctactStage" and label in STAGES:
            yield label
        for token in re.findall(r"\bERR_[A-Z_]+\b", line):
            if token in CODES:
                yield token


def instance_state(instance):
    # Presence only, no directory listing, contents, names or raw errors.
    return " ".join(f"{label}={int((instance / name).exists())}" for label, name in (
        ("instance", "."), ("installed", "installed"), ("policy", "policy.yaml"),
        ("audit", "audit"), ("webview", "webview")))
