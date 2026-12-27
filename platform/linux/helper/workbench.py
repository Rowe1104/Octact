"""GTK4 / WebKitGTK 6, loaded only by the desktop package under Python -I."""
import base64
import ctypes as C
import json
import os
import secrets
import sys

try:
    import gi
    gi.require_version("Gtk", "4.0")
    gi.require_version("Gdk", "4.0")
    from gi.repository import Gdk, Gio, GLib, Gtk, GObject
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
window.connect("close-request", lambda *_: loop.quit() or True)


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
                if end > 96 << 10:
                    os._exit(1)
                message = base64.b64decode(pending[:end], validate=True).decode()
                del pending[:end + 1]
                receive(message)
            if len(pending) > 96 << 10:
                os._exit(1)
            return True
        except Exception:
            os._exit(1)

    GLib.io_add_watch(fd, GLib.PRIORITY_DEFAULT,
                      GLib.IO_IN | GLib.IO_HUP | GLib.IO_ERR | GLib.IO_NVAL, read)


def panel(kind, label):
    box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=16)
    for edge in ("start", "end", "top", "bottom"):
        box.set_property("margin-" + edge, 20)
    window.set_default_size(520, -1)
    window.set_child(box)
    reveal = kind == "reveal"
    title = "一次性邀请 · 仅通过可信渠道传递" if reveal else label
    box.append(Gtk.Label(label=title, wrap=True, xalign=0))
    entry = Gtk.Entry()
    if kind in ("input", "secret", "reveal"):
        entry.set_visibility(kind != "secret")
        entry.set_editable(not reveal)
        entry.set_max_length(2048)
        if reveal:
            entry.set_text(label)
        box.append(entry)
    buttons = Gtk.Box(spacing=12)
    box.append(buttons)
    cancel = Gtk.Button(label="关闭")
    cancel.connect("clicked", lambda *_: loop.quit())
    buttons.append(cancel)
    if reveal:
        copy = Gtk.Button(label="复制邀请")
        feedback = Gtk.Label(label="")
        def copy_invite(_):
            try:
                value = GObject.Value(GObject.TYPE_STRING, entry.get_text())
                provider = Gdk.ContentProvider.new_for_value(value)
                copied = window.get_clipboard().set_content(provider)
            except Exception:
                copied = False
            feedback.set_label("已复制，请保持窗口打开直到粘贴" if copied else "复制失败，请重试")
        copy.connect("clicked", copy_invite)
        buttons.append(copy)
        box.append(feedback)
    if not reveal:
        approve = Gtk.Button(label="确认")
        approve.connect("clicked", lambda *_: (emit("ok:" + encode(entry.get_text())), loop.quit()))
        buttons.append(approve)
    window.present()
    (entry if kind in ("input", "secret") else cancel).grab_focus()
    if reveal:
        def shown():
            if not window.get_mapped() or not entry.get_mapped():
                os._exit(1)
            emit("shown")
            return False
        GLib.timeout_add(150, shown)


def frameless(web):
    # Use the compositor's current device, event serial and surface coordinates.
    # Absolute pointer polling and positioning would break on Wayland.
    window.set_decorated(False)
    window.set_resizable(True)
    window.set_size_request(720, 460)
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
        # A collapsed rail can be only 64 logical pixels wide. Reserve
        # the brand and an empty band above the toggle and toolbar buttons.
        if zone in edges and button == 1:
            gesture.set_state(Gtk.EventSequenceState.CLAIMED)
            surface.begin_resize(edges[zone], device, button, x, y, stamp)
        elif (y < 48 and x < 64) or (y < 12 and x < window.get_width() - 150):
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


def view():
    try:
        gi.require_version("WebKit", "6.0")
        from gi.repository import WebKit
    except (ImportError, ValueError):
        panel("info", "ERR_UNAVAILABLE · WebKitGTK 6")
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
        if len(text.encode()) <= 65537 and text[:1] in ("A", "S", "W"):
            emit(encode(text))

    # Only this in-memory document receives the random capability. No
    # subframe can load (CSP frame-src none, one navigation, no subresources).
    web.connect("decide-policy", decide)
    manager.connect("script-message-received::octact", posted)
    if not manager.register_script_message_handler("octact", None):
        sys.exit("ERR_UNAVAILABLE")
    frameless(web)
    window.set_default_size(1180, 780)
    window.set_title("Octact · 私网工作台")
    window.set_child(web)
    def title_changed(view, _):
        title = view.get_title()
        if (view.get_uri() == URL and window.get_mapped() and
                title in ("Octact · 工作台就绪", "Octact · 仅出站", "Octact · 已急停", "Octact · 服务不可用")):
            window.set_title(title)

    web.connect("notify::title", title_changed)
    web.load_bytes(GLib.Bytes.new(line().encode()), "text/html", "UTF-8", URL)
    window.present()

    def post(text):
        if web.get_uri() == URL:
            script = 'window.postMessage(' + json.dumps(text) + ',"https://octact.invalid")'
            web.evaluate_javascript(script, -1, None, None, None, None, None)
        return False

    def reply(text):
        controls = {"window:minimize": window.minimize,
                    "window:maximize": window.maximize,
                    "window:restore": window.unfullscreen if window.is_fullscreen() else window.unmaximize,
                    "window:close": window.close}
        if text in controls:
            controls[text]()
        else:
            post(text)
        return False

    def resized(*_):
        post("window:maximized" if window.is_maximized() or window.is_fullscreen() else "window:normal")

    window.connect("notify::maximized", resized)
    window.connect("notify::fullscreened", resized)
    listen(reply)


def bar():
    # X11 only. Never treat a Wayland compositor or unknown login as headless.
    if os.getenv("WAYLAND_DISPLAY") or os.getenv("XDG_SESSION_TYPE") != "x11":
        sys.exit("ERR_UNAVAILABLE")
    gi.require_version("GdkX11", "4.0")
    from gi.repository import GdkX11
    try:
        bus = Gio.bus_get_sync(Gio.BusType.SYSTEM, None)
    except GLib.Error:
        sys.exit("ERR_SESSION_UNAVAILABLE")

    def session_safe():
        try:
            props = bus.call_sync("org.freedesktop.login1",
                                  "/org/freedesktop/login1/session/self",
                                  "org.freedesktop.DBus.Properties", "GetAll",
                                  GLib.Variant("(s)", ("org.freedesktop.login1.Session",)),
                                  None, Gio.DBusCallFlags.NONE, 350, None).unpack()[0]
            return props.get("Active") and props.get("LockedHint") is False and props.get("Type") == "x11"
        except GLib.Error:
            return False

    x = C.CDLL("libX11.so.6")
    x.XOpenDisplay.restype = C.c_void_p
    display = C.c_void_p(x.XOpenDisplay(None))
    if not display or not session_safe():
        sys.exit("ERR_SESSION_UNAVAILABLE")
    button = Gtk.Button(label="Octact · 点击急停")
    button.connect("clicked", lambda *_: emit("stop"))
    window.set_decorated(False)
    window.set_child(button)
    window.set_default_size(490, 52)
    window.present()
    surface = window.get_surface()
    xid = C.c_ulong(GdkX11.X11Surface.get_xid(surface))
    x.XDefaultRootWindow.restype = C.c_ulong
    root = C.c_ulong(x.XDefaultRootWindow(display))
    css = Gtk.CssProvider()
    css.load_from_data(b".controlled { background: #F43F5E; color: black; font-weight: bold; }")
    Gtk.StyleContext.add_provider_for_display(Gdk.Display.get_default(), css, 801)

    def visible():
        if not window.get_mapped() or not button.get_mapped() or surface.get_state() & Gdk.ToplevelState.MINIMIZED:
            return False
        # Raise the WM frame, then verify the button lies in the topmost
        # root child. Compositors that deny the raise must not grant access.
        px, py, child = C.c_int(), C.c_int(), C.c_ulong()
        def translate(src, dst, a, b):
            return x.XTranslateCoordinates(display, src, dst, a, b, C.byref(px), C.byref(py), C.byref(child))
        if not translate(xid, root, 16, 16):
            return False
        sx, sy = px.value, py.value
        if not translate(root, xid, sx, sy):
            return False
        top = xid
        for _ in range(8):
            parent, win, children, count = C.c_ulong(), C.c_ulong(), C.c_void_p(), C.c_uint()
            if not x.XQueryTree(display, top, C.byref(win), C.byref(parent), C.byref(children), C.byref(count)):
                return False
            if children:
                x.XFree(children)
            if parent.value == root.value:
                break
            top = parent
        else:
            return False
        x.XRaiseWindow(display, top)
        x.XSync(display, False)
        return translate(root, root, sx, sy) and child.value == top.value

    first = True
    animated = Gtk.Settings.get_default().get_property("gtk-enable-animations")
    def beat():
        nonlocal first
        if not visible() or not session_safe():
            os._exit(1)
        if animated and button.has_css_class("controlled"):
            button.set_opacity(0.88 if button.get_opacity() == 1 else 1)
        emit("ready" if first else "live")
        first = False
        return True

    def change(text):
        if text == "idle":
            button.set_opacity(1)
            button.remove_css_class("controlled")
            button.set_label("Octact · 点击急停")
        else:
            generation, sep, text = text.partition("\t")
            if not sep or not generation.isdecimal():
                os._exit(1)
            button.add_css_class("controlled")
            button.set_label("受控中 · " + text + " · 急停")
            def acknowledge():
                if not visible() or not session_safe():
                    os._exit(1)
                emit("visible:" + generation)
                return False
            GLib.timeout_add(100, acknowledge)
        return False

    listen(change)
    GLib.timeout_add(400, beat)


if mode == "bar":
    bar()
elif mode == "view":
    view()
else:
    panel(mode, line())
loop.run()
if mode == "view":
    emit("closed")
