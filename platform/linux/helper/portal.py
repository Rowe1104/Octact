"""Wayland portal sessions. Never retry denied access via XWayland."""
import os
import secrets
import gi
gi.require_version("Gst", "1.0")
gi.require_version("Secret", "1")
from gi.repository import Gio, GLib, Gst, Secret

BUS = "org.freedesktop.portal.Desktop"
ROOT = "/org/freedesktop/portal/desktop"
RD = "org.freedesktop.portal.RemoteDesktop"
SC = "org.freedesktop.portal.ScreenCast"
V = GLib.Variant
SCHEMA = Secret.Schema.new("org.octact.Portal", Secret.SchemaFlags.NONE,
                           {"kind": Secret.SchemaAttributeType.STRING,
                            "uid": Secret.SchemaAttributeType.STRING})


class Portal:
    def __init__(self, remote=False, remember=False):
        self.bus = Gio.bus_get_sync(Gio.BusType.SESSION)
        self.interface = RD if remote else SC
        self.attr = {"uid": str(os.geteuid()), "kind": self.interface}
        self.remember = remember
        self.session = None
        self.remote = remote

    def request(self, interface, method, signature, args, options):
        key = "octact" + secrets.token_hex(12)
        options["handle_token"] = V("s", key)
        path = ROOT + "/request/" + self.bus.get_unique_name()[1:].replace(".", "_") + "/" + key
        loop, response = GLib.MainLoop(), []
        def reply(_bus, _sender, _path, _iface, _name, params):
            response.extend(params.unpack())
            loop.quit()
        sub = self.bus.signal_subscribe(BUS, "org.freedesktop.portal.Request",
            "Response", path, None, Gio.DBusSignalFlags.NONE, reply)
        timer = GLib.timeout_add_seconds(8, lambda: loop.quit() or False)
        try:
            actual = self.bus.call_sync(BUS, ROOT, interface, method,
                V(signature, (*args, options)), GLib.VariantType.new("(o)"), Gio.DBusCallFlags.NONE,
                2500, None).unpack()[0]
            if actual != path:
                raise PermissionError
            if not response:
                loop.run()
            if not response or response[0] != 0:
                raise PermissionError
            return response[1]
        finally:
            self.bus.signal_unsubscribe(sub)
            if GLib.MainContext.default().find_source_by_id(timer):
                GLib.source_remove(timer)

    def start(self):
        version = self.bus.call_sync(BUS, ROOT, "org.freedesktop.DBus.Properties",
            "Get", V("(ss)", (self.interface, "version")), None,
            Gio.DBusCallFlags.NONE, 2000, None).unpack()[0]
        persist = self.remember and version >= (2 if self.remote else 4)
        options = {}
        if persist:
            options["persist_mode"] = V("u", 2)
            token = Secret.password_lookup_sync(SCHEMA, self.attr, None)
            if token:
                options["restore_token"] = V("s", token)
                if not Secret.password_clear_sync(SCHEMA, self.attr, None):
                    raise PermissionError
        try:
            info = self.request(self.interface, "CreateSession", "(a{sv})", (),
                {"session_handle_token": V("s", "session" + secrets.token_hex(12))})
            self.session = info["session_handle"]
            if self.remote:
                self.request(RD, "SelectDevices", "(oa{sv})", (self.session,),
                             dict(options, types=V("u", 3)))
                options = {}
            self.request(SC, "SelectSources", "(oa{sv})", (self.session,),
                         dict(options, types=V("u", 2), multiple=V("b", False)))
            result = self.request(self.interface, "Start", "(osa{sv})", (self.session, ""), {})
            streams = result["streams"]
            if len(streams) != 1 or streams[0][1].get("source_type") != 2:
                raise PermissionError
            if self.remote and result.get("devices", 0) & 3 != 3:
                raise PermissionError
            self.node, self.meta = streams[0]
            if persist and result.get("restore_token"):
                if not Secret.password_store_sync(SCHEMA, self.attr, Secret.COLLECTION_DEFAULT,
                        "Octact " + self.interface, result["restore_token"], None):
                    raise PermissionError
        except (GLib.Error, KeyError, PermissionError):
            self.close()
            raise PermissionError from None

    def frame(self):
        Gst.init(None)
        result, fds = self.bus.call_with_unix_fd_list_sync(BUS, ROOT, SC,
            "OpenPipeWireRemote", V("(oa{sv})", (self.session, {})), None,
            Gio.DBusCallFlags.NONE, 2000, None, None)
        fd = fds.get(result.unpack()[0])
        pipe = None
        try:
            pipe = Gst.parse_launch("pipewiresrc fd=%d path=%d ! videoconvert ! pngenc snapshot=true ! appsink name=sink max-buffers=1" % (fd, self.node))
            pipe.set_state(Gst.State.PLAYING)
            sample = pipe.get_by_name("sink").emit("try-pull-sample", 2*Gst.SECOND)
            if not sample:
                raise PermissionError
            buf = sample.get_buffer()
            return buf.extract_dup(0, buf.get_size())
        finally:
            if pipe:
                pipe.set_state(Gst.State.NULL)
            os.close(fd)

    def click(self, x, y, button):
        if not self.remote:
            raise PermissionError
        for op, signature, args in [
            ("NotifyPointerMotionAbsolute", "(oa{sv}udd)", (self.node, x, y)),
            ("NotifyPointerButton", "(oa{sv}iu)", (button, 1)),
            ("NotifyPointerButton", "(oa{sv}iu)", (button, 0))]:
            self.bus.call_sync(BUS, ROOT, RD, op,
                V(signature, (self.session, {}, *args)), None, Gio.DBusCallFlags.NONE, 500, None)

    def close(self):
        if self.session:
            self.bus.call(BUS, self.session, "org.freedesktop.portal.Session",
                          "Close", None, None, Gio.DBusCallFlags.NONE, 500, None, None)
            self.session = None
