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
    from gi.repository import Gdk, GLib, Gtk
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


def panel(label):
    box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=16)
    for edge in ("start", "end", "top", "bottom"):
        box.set_property("margin-" + edge, 20)
    window.set_default_size(480, -1)
    window.set_child(box)
    box.append(Gtk.Label(label=label, wrap=True, xalign=0))
    close = Gtk.Button(label="关闭")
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


def view():
    try:
        gi.require_version("WebKit", "6.0")
        from gi.repository import WebKit
    except (ImportError, ValueError):
        panel("ERR_UNAVAILABLE · WebKitGTK 6")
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
        window.octact { background: #10141a; border: 1px solid #2c3543; border-radius: 0; }
        window.octact.light { background: #fafbfd; border-color: #dee5ee; }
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
        color.parse("transparent" if composite else ("#fafbfd" if light else "#10141a"))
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
    window.set_default_size(state["Width"], state["Height"])
    if state["Maximized"]:
        window.maximize()
    window.set_child(web)
    web.load_bytes(GLib.Bytes.new(line().encode()), "text/html", "UTF-8", URL)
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
        if text == "window:quit":
            loop.quit()
            return False
        if text == "window:confirm":
            if confirm is None:
                confirm = Gtk.MessageDialog(transient_for=window, modal=True,
                    buttons=Gtk.ButtonsType.YES_NO, message_type=Gtk.MessageType.QUESTION,
                    text="仍有活动入站连接。退出 Octact 会中断远程任务，确认关闭？")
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


if mode == "view":
    view()
elif mode == "info":
    panel(line())
else:
    sys.exit(1)
loop.run()
if mode == "view":
    width, height = window.get_default_size()
    emit("closed:" + json.dumps({"Width": width, "Height": height,
                                 "Maximized": window.is_maximized()}))
