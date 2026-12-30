"""GTK4 / WebKitGTK 6, loaded only by the desktop package under Python -I."""
import base64
import json
import os
import secrets
import sys

try:
    import gi
    gi.require_version("Gtk", "4.0")
    gi.require_version("Gdk", "4.0")
    from gi.repository import Gdk, GLib, Gtk, Gio
except (ImportError, ValueError):
    sys.exit("ERR_UNAVAILABLE · GTK4 / PyGObject")

if not Gtk.init_check() or not Gdk.Display.get_default():
    sys.exit("ERR_HEADLESS_DISPLAY")

URL = "https://octact.invalid/index.html"
loop = GLib.MainLoop()
mode = sys.argv[1]
window = Gtk.Window(title="Octact")
Gtk.IconTheme.get_for_display(Gdk.Display.get_default()).add_search_path(os.path.dirname(__file__))
window.set_icon_name("octact")
if mode == "view":
    window.connect("close-request", lambda *_: emit("closing") or True)
else:
    window.connect("close-request", lambda *_: loop.quit() or True)
drag = [0, 0]


def emit(value):
    print(value, flush=True)


def encode(value):
    return base64.b64encode(value.encode()).decode("ascii")


def line():
    data = sys.stdin.buffer.readline(2 << 20)
    if not data:
        raise EOFError
    return base64.b64decode(data.rstrip(), validate=True).decode()


def listen(receive):
    # Keep the pipe on the GTK loop. A daemon thread blocked in a buffered
    # readline can abort CPython at shutdown, even after sending "closed".
    fd = sys.stdin.fileno()
    pending = bytearray()

    def read(_, condition):
        try:
            if condition & (GLib.IO_HUP | GLib.IO_ERR | GLib.IO_NVAL):
                os._exit(1)
            chunk = os.read(fd, 16384)
            if not chunk:
                os._exit(1)
            pending.extend(chunk)
            while b"\n" in pending:
                end = pending.index(10)
                if end > 8 << 20:
                    os._exit(1)
                message = base64.b64decode(pending[:end], validate=True).decode()
                del pending[:end + 1]
                receive(message)
            if len(pending) > 8 << 20:
                os._exit(1)
            return True
        except Exception:
            os._exit(1)

    GLib.io_add_watch(fd, GLib.PRIORITY_DEFAULT,
                      GLib.IO_IN | GLib.IO_HUP | GLib.IO_ERR | GLib.IO_NVAL, read)


def system_locale():
    for key in ("LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"):
        value = os.environ.get(key, "").strip()
        if value:
            return "zh-CN" if value.lower().startswith("zh") else "en-US"
    return "en-US"


def panel(label):
    box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=16)
    for edge in ("start", "end", "top", "bottom"):
        box.set_property("margin-" + edge, 20)
    window.set_default_size(480, -1)
    window.set_child(box)
    box.append(Gtk.Label(label=label, wrap=True, xalign=0))
    close = Gtk.Button(label="关闭" if system_locale() == "zh-CN" else "Close")
    close.connect("clicked", lambda *_: loop.quit())
    box.append(close)
    window.present()


def frameless(web):
    # Use the compositor's current device, event serial and surface coordinates.
    # Absolute pointer polling and positioning would break on Wayland.
    window.set_decorated(False)
    window.set_resizable(True)
    window.set_size_request(720, 480)
    edges = {
        (-1, -1): Gdk.SurfaceEdge.NORTH_WEST, (0, -1): Gdk.SurfaceEdge.NORTH,
        (1, -1): Gdk.SurfaceEdge.NORTH_EAST, (-1, 0): Gdk.SurfaceEdge.WEST,
        (1, 0): Gdk.SurfaceEdge.EAST, (-1, 1): Gdk.SurfaceEdge.SOUTH_WEST,
        (0, 1): Gdk.SurfaceEdge.SOUTH, (1, 1): Gdk.SurfaceEdge.SOUTH_EAST,
    }
    cursors = {(-1, -1): "nw", (0, -1): "n", (1, -1): "ne", (-1, 0): "w",
               (1, 0): "e", (-1, 1): "sw", (0, 1): "s", (1, 1): "se"}

    def edge(x, y):
        if window.is_maximized() or window.is_fullscreen():
            return (0, 0)
        def axis(pos, length):
            return -1 if pos < 5 else 1 if pos >= length - 5 else 0
        return axis(x, window.get_width()), axis(y, window.get_height())

    def press(gesture, count, x, y):
        surface = window.get_surface()
        device = gesture.get_current_event_device()
        stamp = gesture.get_current_event_time()
        button = gesture.get_current_button()
        if not device or window.is_fullscreen():
            return
        zone = edge(x, y)
        # Renderer reports the actual empty caption area, zero during dialogs.
        if zone in edges and button == 1:
            gesture.set_state(Gtk.EventSequenceState.CLAIMED)
            surface.begin_resize(edges[zone], device, button, x, y, stamp)
        elif x < drag[0] and y < drag[1]:
            gesture.set_state(Gtk.EventSequenceState.CLAIMED)
            if button == 3:
                surface.show_window_menu(gesture.get_current_event())
            elif button == 1 and count == 2:
                window.unmaximize() if window.is_maximized() else window.maximize()
            elif button == 1:
                surface.begin_move(device, button, x, y, stamp)

    click = Gtk.GestureClick()
    click.set_button(0)
    click.set_propagation_phase(Gtk.PropagationPhase.CAPTURE)
    click.connect("pressed", press)
    window.add_controller(click)
    motion = Gtk.EventControllerMotion()
    motion.set_propagation_phase(Gtk.PropagationPhase.CAPTURE)
    def pointer(_, x, y):
        direction = cursors.get(edge(x, y))
        web.set_cursor_from_name(direction + "-resize" if direction else None)
    motion.connect("motion", pointer)
    window.add_controller(motion)
    keys = Gtk.EventControllerKey()
    keys.set_propagation_phase(Gtk.PropagationPhase.CAPTURE)
    def key(_, keyval, code, state):
        if keyval == Gdk.KEY_F11:
            window.unfullscreen() if window.is_fullscreen() else window.fullscreen()
        elif keyval == Gdk.KEY_F4 and state & Gdk.ModifierType.ALT_MASK:
            window.close()
        else:
            return False
        return True
    keys.connect("key-pressed", key)
    window.add_controller(keys)


class StatusItem:
    """StatusNotifierItem and dbusmenu on the GTK main loop, no daemon."""
    item = "org.kde.StatusNotifierItem"
    menu = "com.canonical.dbusmenu"
    watcher = "org.kde.StatusNotifierWatcher"
    xml = """<node>
    <interface name="org.kde.StatusNotifierItem">
      <property name="Category" type="s" access="read"/>
      <property name="Id" type="s" access="read"/>
      <property name="Title" type="s" access="read"/>
      <property name="Status" type="s" access="read"/>
      <property name="WindowId" type="u" access="read"/>
      <property name="IconName" type="s" access="read"/>
      <property name="IconPixmap" type="a(iiay)" access="read"/>
      <property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
      <property name="Menu" type="o" access="read"/>
      <property name="ItemIsMenu" type="b" access="read"/>
      <method name="Activate"><arg type="i"/><arg type="i"/></method>
      <method name="SecondaryActivate"><arg type="i"/><arg type="i"/></method>
      <method name="ContextMenu"><arg type="i"/><arg type="i"/></method>
      <signal name="NewIcon"/><signal name="NewToolTip"/>
    </interface>
    <interface name="com.canonical.dbusmenu">
      <property name="Version" type="u" access="read"/>
      <property name="TextDirection" type="s" access="read"/>
      <property name="Status" type="s" access="read"/>
      <property name="IconThemePath" type="as" access="read"/>
      <method name="GetLayout"><arg type="i"/><arg type="i"/><arg type="as"/>
        <arg direction="out" type="u"/><arg direction="out" type="(ia{sv}av)"/></method>
      <method name="GetGroupProperties"><arg type="ai"/><arg type="as"/>
        <arg direction="out" type="a(ia{sv})"/></method>
      <method name="GetProperty"><arg type="i"/><arg type="s"/><arg direction="out" type="v"/></method>
      <method name="Event"><arg type="i"/><arg type="s"/><arg type="v"/><arg type="u"/></method>
      <method name="AboutToShow"><arg type="i"/><arg direction="out" type="b"/></method>
      <signal name="LayoutUpdated"><arg type="u"/><arg type="i"/></signal>
    </interface></node>"""

    def __init__(self, version):
        self.version = version
        self.locale = system_locale()
        self.enabled = self.light = False
        self.revision = 1
        self.peers = self.sessions = 0
        self.exports = []
        self.generation = 0
        self.bus = None

    def start(self):
        try:
            gi.require_version("GdkPixbuf", "2.0")
            from gi.repository import GdkPixbuf
            self.icons = {}
            for background in ("dark", "light"):
                for suffix in ("", "-active"):
                    name = "octact-tray-" + background + suffix + ".png"
                    image = GdkPixbuf.Pixbuf.new_from_file(os.path.join(os.path.dirname(__file__), name))
                    if (image.get_width(), image.get_height(), image.get_n_channels()) != (128, 128, 4):
                        raise ValueError(name)
                    # SNI pixels are ARGB in network order, GdkPixbuf is RGBA.
                    rgba = image.get_pixels()
                    argb = bytearray(len(rgba))
                    for i in range(4):
                        argb[i::4] = rgba[(i - 1) % 4::4]
                    self.icons[background == "light", bool(suffix)] = [(128, 128, bytes(argb))]
            self.bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
            info = Gio.DBusNodeInfo.new_for_xml(self.xml)
            for path, interface in (("/StatusNotifierItem", self.item), ("/Menu", self.menu)):
                self.exports.append(self.bus.register_object(path, info.lookup_interface(interface),
                                                             self.call, self.get, None))
            self.proxy = Gio.DBusProxy.new_sync(self.bus, Gio.DBusProxyFlags.DO_NOT_AUTO_START, None,
                                               self.watcher, "/StatusNotifierWatcher", self.watcher, None)
            self.proxy.connect("notify::g-name-owner", self.register)
            self.proxy.connect("g-signal", self.host_changed)
            self.bus.connect("closed", lambda *_: self.available(False))
            self.register()
        except (GLib.Error, ValueError, ImportError, OSError) as error:
            print("Octact tray unavailable:", error, file=sys.stderr)
            self.close()

    def host_changed(self, _, sender, signal, params):
        if signal == "StatusNotifierHostRegistered" and not self.enabled:
            self.register(host_ready=True)
        elif signal == "StatusNotifierHostUnregistered":
            self.generation += 1
            self.available(False)

    def register(self, *_, host_ready=False):
        self.generation += 1
        generation = self.generation
        self.available(False)
        if not self.proxy.get_name_owner():
            return
        host = self.proxy.get_cached_property("IsStatusNotifierHostRegistered")
        if not host_ready and host is not None and not host.unpack():
            return

        def registered(proxy, result, *_):
            try:
                proxy.call_finish(result)
                if self.generation == generation:
                    self.available(True)
            except GLib.Error as error:
                print("Octact tray registration failed:", error, file=sys.stderr)

        self.proxy.call("RegisterStatusNotifierItem", GLib.Variant("(s)", ("/StatusNotifierItem",)),
                        Gio.DBusCallFlags.NONE, 3000, None, registered, None)

    def available(self, value):
        if value != self.enabled:
            self.enabled = value
            emit("tray:on" if value else "tray:off")
            if not value and not window.get_visible():
                window.present()

    def close(self):
        self.generation += 1
        for handle in self.exports:
            self.bus.unregister_object(handle)
        self.exports.clear()
        self.enabled = False

    def update(self, peers, sessions, light):
        if (peers, sessions, light) == (self.peers, self.sessions, self.light):
            return
        self.peers, self.sessions, self.light = peers, sessions, light
        self.refresh()

    def set_locale(self, locale):
        if locale in ("zh-CN", "en-US") and self.locale != locale:
            self.locale = locale
            self.refresh()

    def refresh(self):
        self.revision += 1
        if self.enabled:
            try:
                for signal in ("NewIcon", "NewToolTip"):
                    self.bus.emit_signal(None, "/StatusNotifierItem", self.item, signal, None)
                self.bus.emit_signal(None, "/Menu", self.menu, "LayoutUpdated",
                                     GLib.Variant("(ui)", (self.revision, 0)))
            except GLib.Error:
                self.available(False)

    def heading(self):
        state = "服务运行中" if self.locale == "zh-CN" else "Running"
        return f"Octact {self.version} · {state}"

    def exit_label(self):
        return "退出 Octact" if self.locale == "zh-CN" else "Exit Octact"

    def translate_confirm(self, dialog):
        zh = self.locale == "zh-CN"
        dialog.set_title(self.exit_label())
        dialog.set_property("text", "仍有活动入站连接。退出 Octact 会中断远程任务，确认关闭？" if zh else
                            "There are active inbound connections. Exiting Octact will interrupt remote tasks. Exit anyway?")
        dialog.get_widget_for_response(Gtk.ResponseType.NO).set_label("取消" if zh else "Cancel")
        dialog.get_widget_for_response(Gtk.ResponseType.YES).set_label(self.exit_label())

    def status(self):
        if self.locale == "en-US":
            if self.peers:
                return "1 device connected" if self.peers == 1 else f"{self.peers} devices connected"
            if self.sessions:
                return "1 active connection" if self.sessions == 1 else f"{self.sessions} active connections"
            return "No remote connections"
        if self.peers:
            return f"已被 {self.peers} 台设备连接"
        return f"有 {self.sessions} 个活动连接" if self.sessions else "当前无远程连接"

    def get(self, bus, sender, path, interface, key):
        if interface == self.menu:
            data = {"Version": ("u", 3), "TextDirection": ("s", "ltr"),
                    "Status": ("s", "normal"), "IconThemePath": ("as", [])}
        else:
            data = {"Category": ("s", "ApplicationStatus"), "Id": ("s", "octact"),
                    "Title": ("s", "Octact"), "Status": ("s", "Active"), "WindowId": ("u", 0),
                    "IconName": ("s", ""), "Menu": ("o", "/Menu"), "ItemIsMenu": ("b", False),
                    "IconPixmap": ("a(iiay)", self.icons[self.light, bool(self.peers or self.sessions)]),
                    "ToolTip": ("(sa(iiay)ss)", ("", [], self.heading(), self.status()))}
        return GLib.Variant(*data[key])

    def call(self, bus, sender, path, interface, method, args, invocation):
        v = GLib.Variant
        values = args.unpack()
        result = None
        if interface == self.item:
            if method in ("Activate", "SecondaryActivate"):
                window.unminimize()
                window.present()
        else:
            rows = {0: {"children-display": v("s", "submenu")}}
            open_label = "打开 Octact" if self.locale == "zh-CN" else "Open Octact"
            for i, label in enumerate((self.heading(), self.status(), None, open_label, None, self.exit_label()), 1):
                rows[i] = ({"label": v("s", label), "enabled": v("b", i in (4, 6))}
                           if label else {"type": v("s", "separator")})
            if method == "GetLayout":
                root, depth, _ = values
                children = [v("(ia{sv}av)", (i, props, [])) for i, props in rows.items() if i and not root and depth]
                result = v("(u(ia{sv}av))", (self.revision, (root, rows.get(root, {}), children)))
            elif method == "AboutToShow":
                result = v("(b)", (False,))
            elif method == "GetGroupProperties":
                result = v("(a(ia{sv}))", ([(i, rows[i]) for i in values[0] or rows if i in rows],))
            elif method == "GetProperty":
                result = v("(v)", (rows.get(values[0], {}).get(values[1], v("s", "")),))
            elif method == "Event" and values[1] == "clicked":
                if values[0] == 4:
                    window.present()
                elif values[0] == 6:
                    emit("exit")
        invocation.return_value(result)


def sync_locale(text, tray, confirm):
    tray.set_locale(text[len("window:locale:"):])
    if confirm is not None:
        tray.translate_confirm(confirm)


def view():
    try:
        gi.require_version("WebKit", "6.0")
        from gi.repository import WebKit
    except (ImportError, ValueError):
        panel("无法加载 WebKitGTK 6 · ERR_UNAVAILABLE" if system_locale() == "zh-CN" else
              "Could not load WebKitGTK 6 · ERR_UNAVAILABLE")
        loop.run()
        sys.exit(1)
    manager = WebKit.UserContentManager()
    # GTK does not expose WKFrameInfo. Bind an independent capability only
    # in the top frame at document start, before the application module.
    token = secrets.token_hex(32)
    source = """if (self === top && location.origin === 'https://octact.invalid') {
        Object.defineProperty(window, 'octactFrame', {value: Object.freeze({
          postMessage: data => window.webkit.messageHandlers.octact.postMessage('%s' + data)
        })});
    }""" % token
    manager.add_script(WebKit.UserScript.new(source, WebKit.UserContentInjectedFrames.TOP_FRAME,
                                             WebKit.UserScriptInjectionTime.START, None, None))
    web = WebKit.WebView(user_content_manager=manager,
                         network_session=WebKit.NetworkSession.new_ephemeral())
    settings = web.get_settings()
    settings.set_enable_developer_extras(False)
    settings.set_javascript_can_open_windows_automatically(False)
    settings.set_javascript_can_access_clipboard(False)
    web.connect("context-menu", lambda *_: True)
    web.connect("permission-request", lambda _, req: req.deny() or True)
    web.connect("web-process-terminated", lambda *_: os._exit(1))
    web.get_network_session().connect("download-started", lambda _, d: d.cancel())
    loaded = False

    def decide(_, decision, kind):
        nonlocal loaded
        if kind == WebKit.PolicyDecisionType.NAVIGATION_ACTION and not loaded:
            if decision.get_navigation_action().get_request().get_uri() == URL:
                loaded = True
                decision.use()
                return True
        if kind == WebKit.PolicyDecisionType.RESPONSE:
            if decision.get_request().get_uri() == URL and decision.is_mime_type_supported():
                decision.use()
                return True
        decision.ignore()
        return True

    def posted(_, value):
        if web.get_uri() != URL or not value.is_string():
            return
        text = value.to_string()
        if not text.startswith(token):
            return
        text = text[len(token):]
        if len(text.encode()) <= 65537 and text[:1] in ("A", "W"):
            emit(encode(text))

    # Only this in-memory document receives the random capability. No
    # subframe can load (CSP frame-src none, one navigation, no subresources).
    web.connect("decide-policy", decide)
    manager.connect("script-message-received::octact", posted)
    if not manager.register_script_message_handler("octact", None):
        sys.exit("ERR_UNAVAILABLE")
    display = window.get_display()
    # XWayland may have WAYLAND_DISPLAY set while GTK uses an X11 display.
    wayland = os.environ.get("WAYLAND_DISPLAY") and "Wayland" in type(display).__name__
    composite = bool(wayland or (display.is_composited() and display.is_rgba()))
    provider = Gtk.CssProvider()
    provider.load_from_data(b"""
        window.octact { background: #202123; border: 1px solid #3f4043; border-radius: 0; }
        window.octact.light { background: #ffffff; border-color: #dddee1; }
        window.octact-rounded { border-radius: 12px; }
        window.octact.octact-rounded { background: transparent; }
        window.octact.expanded { border-width: 0; }
    """)
    Gtk.StyleContext.add_provider_for_display(display, provider, Gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
    window.add_css_class("octact")

    def theme(light):
        if light:
            window.add_css_class("light")
        else:
            window.remove_css_class("light")
        color = Gdk.RGBA()
        color.parse("transparent" if composite else ("#ffffff" if light else "#202123"))
        web.set_background_color(color)

    def shape():
        expanded = window.is_maximized() or window.is_fullscreen()
        for name, enabled in (("octact-rounded", composite and not expanded), ("expanded", expanded)):
            if enabled:
                window.add_css_class(name)
            else:
                window.remove_css_class(name)
        return expanded

    theme(False)
    shape()
    frameless(web)
    state = json.loads(line())
    html = line()
    tray = StatusItem(state.get("Version", ""))
    tray.start()
    window.set_default_size(state["Width"], state["Height"])
    if state["Maximized"]:
        window.maximize()
    window.set_child(web)
    web.load_bytes(GLib.Bytes.new(html.encode()), "text/html", "UTF-8", URL)
    if state.get("Background"):
        # Registration is asynchronous. Never strand the workbench without
        # a registered tray host, or hide a window opened by a second launch.
        def recover():
            if not tray.enabled and not window.get_visible():
                window.present()
            return False

        GLib.timeout_add(3200, recover)
    else:
        window.present()

    def post(text):
        if web.get_uri() == URL:
            script = 'window.postMessage(' + json.dumps(text) + ',"https://octact.invalid")'
            web.evaluate_javascript(script, -1, None, None, None, None, None)
        return False

    confirm = None

    def answered(dialog, response):
        nonlocal confirm
        dialog.destroy()
        confirm = None
        if response == Gtk.ResponseType.YES:
            loop.quit()

    def reply(text):
        nonlocal confirm
        if text.startswith("window:drag:"):
            drag[:] = map(int, text.split(":")[2:])
            return False
        if text == "window:show":
            window.unminimize()
            window.present()
            return False
        if text == "window:hide":
            # The watcher may have disappeared while the request was in flight.
            if tray.enabled:
                window.hide()
            else:
                window.present()
            return False
        if text.startswith("window:locale:"):
            sync_locale(text, tray, confirm)
            return False
        if text.startswith("window:inbound:"):
            peers, sessions = map(int, text.split(":")[2:])
            tray.update(peers, sessions, tray.light)
            return False
        if text == "window:quit":
            loop.quit()
            return False
        if text == "window:confirm":
            window.present()
            if confirm is None:
                confirm = Gtk.MessageDialog(transient_for=window, modal=True,
                    buttons=Gtk.ButtonsType.NONE, message_type=Gtk.MessageType.QUESTION)
                confirm.add_button("", Gtk.ResponseType.NO)
                confirm.add_button("", Gtk.ResponseType.YES)
                tray.translate_confirm(confirm)
                confirm.set_default_response(Gtk.ResponseType.NO)
                confirm.connect("response", answered)
            confirm.present()
            return False
        if text.startswith("window:clipboard:"):
            # Only the validated, authenticated native adapter can send this frame.
            packet = json.loads(text[len("window:clipboard:"):])
            value = packet.pop("text")
            packet["v"] = 1
            try:
                if web.get_uri() != URL or not 0 < len(value.encode()) <= 49152:
                    raise ValueError()
                clipboard = Gdk.Display.get_default().get_clipboard()
                clipboard.set(value)
                if not clipboard.is_local():
                    raise ValueError()
                packet["result"] = {"ok": True}
            except Exception:
                packet["error"] = {"code": "ERR_UNAVAILABLE"}
            return post(json.dumps(packet))
        controls = {"window:minimize": window.minimize,
                    "window:maximize": window.maximize,
                    "window:restore": window.unfullscreen if window.is_fullscreen() else window.unmaximize,
                    "window:close": window.close}
        if text in ("window:light", "window:dark"):
            # Don't override GTK's system preference, which drives matchMedia.
            theme(text == "window:light")
            tray.update(tray.peers, tray.sessions, text == "window:light")
        elif text in controls:
            controls[text]()
        else:
            post(text)
        return False

    def resized(*_):
        expanded = shape()
        post("window:rounded:gtk" if composite else "window:rounded:none")
        post("window:maximized" if expanded else "window:normal")

    web.connect("load-changed", lambda _, event: resized() if event == WebKit.LoadEvent.FINISHED else None)
    window.connect("notify::maximized", resized)
    window.connect("notify::fullscreened", resized)
    listen(reply)
    return tray


if mode == "view":
    tray = view()
elif mode == "info":
    panel(line())
else:
    sys.exit(1)
loop.run()
if mode == "view":
    tray.close()
    width, height = window.get_default_size()
    emit("closed:" + json.dumps({"Width": width, "Height": height,
                                 "Maximized": window.is_maximized()}))
