"""Offline protocol checks for the GTK helper. No session bus or display."""
import ast
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import Mock, patch
from xml.etree import ElementTree


class Tray(unittest.TestCase):
    def setUp(self):
        path = Path(__file__).resolve().parents[1] / "platform/linux/helper/workbench.py"
        source = ast.parse(path.read_bytes(), filename=str(path))
        # The entry point requires a live GTK connection. Exercise its exact
        # item class with fake Gio callbacks instead of launching the helper.
        item = next(n for n in source.body if isinstance(n, ast.ClassDef) and n.name == "StatusItem")
        self.window, self.emit, self.gio = Mock(), Mock(), Mock()
        self.window.get_visible.return_value = False
        self.proxy = self.gio.DBusProxy.new_sync.return_value
        self.proxy.get_cached_property.return_value = None
        self.bus = self.gio.bus_get_sync.return_value
        scope = dict(window=self.window, emit=self.emit, Gio=self.gio, gi=Mock(), os=os, sys=sys,
                     GLib=Mock(Variant=lambda sig, value: (sig, value), Error=ValueError), __file__=str(path))
        exec(compile(ast.Module(body=[item], type_ignores=[]), str(path), "exec"), scope)
        self.item = scope["StatusItem"]("v0.3.0")
        self.assertEqual(len(ElementTree.fromstring(self.item.xml).findall("interface")), 2)

    def start(self, owner):
        self.proxy.get_name_owner.return_value = owner
        repo = Mock()
        png = repo.GdkPixbuf.Pixbuf.new_from_file.return_value
        png.get_width.return_value = png.get_height.return_value = 128
        png.get_n_channels.return_value = 4
        png.get_pixels.return_value = bytes([1, 2, 3, 4]) * 16384
        with patch.dict(sys.modules, {"gi.repository": repo}):
            self.item.start()
        self.assertEqual(repo.GdkPixbuf.Pixbuf.new_from_file.call_count, 4)

    def test_no_watcher(self):
        self.start(None)
        self.assertFalse(self.item.enabled)
        self.proxy.call.assert_not_called()
        self.item.close()
        self.assertEqual(self.bus.unregister_object.call_count, 2)

    def test_registration_menu_and_loss(self):
        self.start(":1.9")
        args = self.proxy.call.call_args.args
        self.assertEqual(args[:2], ("RegisterStatusNotifierItem", ("(s)", ("/StatusNotifierItem",))))
        self.assertFalse(self.item.enabled)
        args[-2](self.proxy, Mock())
        self.emit.assert_called_once_with("tray:on")
        self.item.update(2, 3, True)
        self.assertEqual(self.item.status(), "已被 2 台设备连接")
        self.assertEqual(self.bus.emit_signal.call_count, 3)
        icon = self.item.get(None, None, None, self.item.item, "IconPixmap")
        self.assertEqual(icon[1][0][2][:4], bytes([4, 1, 2, 3]))
        params, reply = Mock(), Mock()
        params.unpack.return_value = (0, -1, [])
        self.item.call(None, None, None, self.item.menu, "GetLayout", params, reply)
        rows = reply.return_value.call_args.args[0][1][1][2]
        self.assertEqual(len(rows), 6)
        for action in [4, 6]:
            params.unpack.return_value = (action, "clicked", 0, 0)
            self.item.call(None, None, None, self.item.menu, "Event", params, reply)
        self.window.present.assert_called_once()
        self.emit.assert_called_with("exit")
        self.proxy.get_name_owner.return_value = None
        self.item.register()
        args[-2](self.proxy, Mock())
        self.assertFalse(self.item.enabled)
        self.emit.assert_called_with("tray:off")
        self.assertEqual(self.window.present.call_count, 2)

    def test_failed_registration(self):
        self.start(":1.8")
        self.proxy.call_finish.side_effect = ValueError("denied")
        with patch("sys.stderr"):
            self.proxy.call.call_args.args[-2](self.proxy, Mock())
        self.assertFalse(self.item.enabled)


if __name__ == "__main__":
    unittest.main()
