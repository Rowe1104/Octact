"""Exercise the desktop Python entrypoint with fake OS and desktop providers."""
from io import BytesIO, StringIO
import json
from pathlib import Path
import stat
import struct
from types import SimpleNamespace as NS
import unittest
from unittest.mock import Mock


def frame(channel, message):
    body = json.dumps(message).encode()
    return struct.pack(">IBI", len(body), 1, channel) + body


class Helper(unittest.TestCase):
    def run_session(self, *, exe="/usr/lib/octact-desktop/octact", uid=1000, owner=0,
                    backend="wayland", locked=False, nonce="test", display=True, refuse=False):
        init = dict(instance="test-id", parent=42, nonce="test", generation=1, backend=backend)
        hello = dict(instance="test-id", nonce=nonce, generation=1, op="hello", v=1, role="daemon")
        incoming = BytesIO(frame(0, hello) + frame(1, dict(op="call", generation=1, method="session", payload={})))
        replies = []
        sock = NS(recv=incoming.read, sendall=replies.append)
        os = NS(getppid=lambda: 42, geteuid=lambda: uid,
                fdopen=lambda *a, **kw: StringIO(json.dumps(init)), path=NS(exists=lambda p: False),
                stat=lambda p: NS(st_uid=1000), readlink=lambda p: exe, environ={"XDG_SESSION_ID": "1"},
                lstat=lambda p: NS(st_uid=owner, st_mode=stat.S_IFREG | 0o755 if p == exe else stat.S_IFDIR | 0o755))
        login = dict(Active=True, User=(1000, "/"), Type=backend, State="active", LockedHint=locked)
        bus = Mock()
        bus.call_sync.return_value.unpack.side_effect = [("/",), (login,), ("/",), (login,)]
        repo = Mock()
        repo.GLib.Error = RuntimeError
        repo.Gio.bus_get_sync.return_value = bus
        repo.Gtk.init_check.return_value = display
        screen = repo.Gdk.Display.get_default.return_value
        screen.__gtype__ = NS(name="GdkWaylandDisplay")
        monitors = screen.get_monitors.return_value
        monitors.get_n_items.return_value = 1
        monitor = monitors.get_item.return_value
        monitor.get_scale_factor.return_value = 1
        monitor.get_geometry.return_value = NS(x=-1920, y=0, width=1920, height=1080)
        mocks = {"os": os, "sys": NS(path=[]), "socket": NS(socket=lambda **kw: sock),
                 "gi": Mock(), "gi.repository": repo, "PIL": Mock()}

        def load(name, *args, **kwargs):
            return mocks[name] if name in mocks else __import__(name, *args, **kwargs)

        # Execute the original handshake and framing code, never a rewritten copy.
        namespace = {"__builtins__": {**vars(__import__("builtins")), "__import__": load}}
        path = Path("platform/linux/helper/gui-helper")
        code = compile(path.read_bytes(), str(path), "exec")
        try:
            exec(code, namespace)
        except Exception as err:
            if not refuse or not isinstance(err, namespace["Refusal"]):
                raise
            self.assertLessEqual(len(replies), 1)
            return
        self.assertFalse(refuse)
        self.assertEqual(len(replies), 2)
        for i, data in enumerate(replies):
            self.assertEqual(struct.unpack(">IBI", data[:9]), (len(data) - 9, 1, i))
        self.assertEqual(json.loads(replies[0][9:]), {**hello, "role": "gui"})
        return json.loads(replies[1][9:])

    def test_installed_parent_and_handshake(self):
        result = self.run_session()["result"]
        self.assertEqual(result["Generation"], "test-id")
        self.assertEqual(result["Displays"][0]["physical"]["x"], -1920)
        for args in (dict(exe="/usr/bin/octact"), dict(exe="/tmp/octact"), dict(owner=1000),
                     dict(uid=0), dict(uid=1001), dict(nonce="wrong")):
            with self.subTest(**args):
                self.run_session(refuse=True, **args)

    def test_desktop_denials(self):
        self.assertEqual(self.run_session(backend="x11"), {"error": "ERR_OS_PERMISSION_REQUIRED"})
        self.assertEqual(self.run_session(locked=True), {"error": "ERR_DESKTOP_LOCKED"})
        self.assertEqual(self.run_session(display=False), {"error": "ERR_HEADLESS_DISPLAY"})
