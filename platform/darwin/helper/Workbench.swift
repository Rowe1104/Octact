import AppKit
import WebKit

let document = URL(string: "https://octact.invalid/index.html")!
let mode = CommandLine.arguments.last!
let app = NSApplication.shared
func emit(_ text: String) {
    FileHandle.standardOutput.write(Data((text + "\n").utf8))
}

func input() -> String {
    guard let line = readLine(), line.utf8.count < 2 << 20,
          let data = Data(base64Encoded: line),
          let value = String(data: data, encoding: .utf8) else { exit(1) }
    return value
}

func listen(_ receive: @escaping (String) -> Void) {
    DispatchQueue.global().async {
        while true {
            let value = input()
            DispatchQueue.main.async { receive(value) }
        }
    }
}

// Only fixed lifecycle tokens cross the diagnostic stream. Never include
// command arguments, rendered content or raw WebKit errors.
func checkpoint(_ value: String) {
    FileHandle.standardError.write(Data(("OctactStage " + value + "\n").utf8))
}

func sessionSafe() -> Bool {
    // CGSession.h uses different string prefixes for these two keys.
    guard let session = CGSessionCopyCurrentDictionary() as? [String: Any],
          session["kCGSSessionOnConsoleKey"] as? Bool == true,
          session["kCGSessionLoginDoneKey"] as? Bool == true else { return false }
    return session["CGSSessionScreenIsLocked"] as? Bool != true
}

// The native title buttons remain in AppKit's titlebar view above this
// transparent strip. Restrict dragging to branding and the static heading.
final class DragStrip: NSView {
    override var acceptsFirstResponder: Bool { false }
    override func mouseDown(with event: NSEvent) {
        guard let window = self.window, !window.styleMask.contains(.fullScreen) else { return }
        if event.clickCount == 2 {
            window.performZoom(nil)
        } else {
            window.performDrag(with: event)
        }
    }
    override func hitTest(_ point: NSPoint) -> NSView? {
        guard let window = self.window else { return nil }
        let local = convert(point, from: superview)
        let right: CGFloat = window.frame.width > 900 ? 320 : 140
        guard local.x >= 78, local.x < right, local.y > 0, local.y < 44 else { return nil }
        return self
    }
}

final class Controller: NSObject, NSWindowDelegate, WKNavigationDelegate,
                        WKUIDelegate, WKScriptMessageHandler, NSApplicationDelegate {
    // NSApplication.delegate and NSWindow.delegate are weak. The process
    // retains this controller for the event loop, and it owns both surfaces.
    private let window: NSWindow
    private var browser: WKWebView?
    private var titleObservation: NSKeyValueObservation?
    private var visibilityTimer: Timer?
    private var lastState = ""
    private var delivered = false
    private var received = false
    private var reportedHidden = false
    var initial = true
    var controlled = false
    let stop = NSButton(title: "Octact · 点击急停", target: nil, action: nil)

    override init() {
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1180, height: 780),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable],
                          backing: .buffered, defer: false)
        super.init()
        window.isReleasedWhenClosed = false
        window.delegate = self
    }

    private func closeView() {
        guard let web = browser else { return }
        visibilityTimer?.invalidate()
        titleObservation?.invalidate()
        titleObservation = nil
        web.configuration.userContentController.removeScriptMessageHandler(forName: "octact")
        browser = nil
        emit("closed")
    }

    func windowWillClose(_ notification: Notification) {
        closeView()
        exit(0)
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        closeView()
        return .terminateNow
    }

    func webView(_ view: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard initial, action.targetFrame?.isMainFrame == true,
              action.request.url == document, !action.shouldPerformDownload else {
            decisionHandler(.cancel)
            return
        }
        initial = false
        decisionHandler(.allow)
    }

    func webView(_ view: WKWebView, decidePolicyFor response: WKNavigationResponse,
                 decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        decisionHandler(response.isForMainFrame && response.canShowMIMEType &&
                        response.response.url == document ? .allow : .cancel)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        checkpoint("web-process-lost")
        exit(1)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        checkpoint("navigation-complete")
        updateTitle()
    }

    // A page can finish before AppKit puts its window on the active space.
    // Reconcile again on visibility changes and after the first bridge reply.
    private func updateTitle() {
        guard let web = browser, web.url == document, let title = web.title,
              ["Octact · 工作台就绪", "Octact · 已急停", "Octact · 服务不可用"].contains(title),
              delivered, title != lastState else { return }
        guard window.isVisible, window.isOnActiveSpace, window.occlusionState.contains(.visible),
              !window.isMiniaturized, window.screen != nil else {
            if !reportedHidden { checkpoint("view-not-visible"); reportedHidden = true }
            return
        }
        reportedHidden = false
        lastState = title
        window.title = title
        FileHandle.standardError.write(Data((title + "\n").utf8))
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        let origin = message.frameInfo.securityOrigin
        guard let web = browser, message.webView === web, message.frameInfo.isMainFrame, web.url == document,
              origin.protocol == "https", origin.host == "octact.invalid",
              origin.port == 0 || origin.port == 443,
              let value = message.body as? String, value.utf8.count <= 65537,
              value.hasPrefix("A") || value.hasPrefix("S") else { return }
        if !received { checkpoint("bridge-request"); received = true }
        emit(Data(value.utf8).base64EncodedString())
    }

    func webView(_ webView: WKWebView, requestMediaCapturePermissionFor origin: WKSecurityOrigin,
                 initiatedByFrame frame: WKFrameInfo, type: WKMediaCaptureType,
                 decisionHandler: @escaping (WKPermissionDecision) -> Void) {
        decisionHandler(.deny)
    }

    func view() {
        window.styleMask.insert(.fullSizeContentView)
        window.titleVisibility = .hidden
        window.titlebarAppearsTransparent = true
        window.titlebarSeparatorStyle = .none
        window.isMovableByWindowBackground = false
        window.collectionBehavior.insert(.fullScreenPrimary)
        window.contentMinSize = NSSize(width: 720, height: 460)
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        config.userContentController.add(self, name: "octact")
        let web = WKWebView(frame: window.contentView!.bounds, configuration: config)
        browser = web
        web.navigationDelegate = self
        web.uiDelegate = self
        web.allowsLinkPreview = false
        web.allowsBackForwardNavigationGestures = false
        let content = window.contentView!
        web.autoresizingMask = [.width, .height]
        content.addSubview(web)
        let strip = DragStrip(frame: NSRect(x: 0, y: content.bounds.height - 48,
                                           width: 320, height: 44))
        strip.autoresizingMask = [.minYMargin]
        strip.setAccessibilityElement(false)
        content.addSubview(strip, positioned: .above, relativeTo: web)
        window.title = "Octact · 私网工作台"
        window.center()
        window.makeKeyAndOrderFront(nil)
        checkpoint("window-presented")
        titleObservation = web.observe(\WKWebView.title, options: [.new]) { [weak self] _, _ in
            DispatchQueue.main.async { self?.updateTitle() }
        }
        visibilityTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] _ in
            self?.updateTitle()
        }
        guard web.loadHTMLString(input(), baseURL: document) != nil else { exit(1) }
        listen { [weak self] value in
            guard let self = self, let web = self.browser, web.url == document else { exit(1) }
            web.callAsyncJavaScript("window.postMessage(reply,'https://octact.invalid'); return true",
                                    arguments: ["reply": value], in: nil, in: .page,
                                    completionHandler: { result in
                guard case .success(let ack) = result, ack as? Bool == true else {
                    checkpoint("bridge-delivery-failed")
                    exit(1)
                }
                if !self.delivered { checkpoint("bridge-delivered"); self.delivered = true }
                self.updateTitle()
            })
        }
    }

    @objc func pause() { emit("stop") }

    func ensureVisible() {
        guard sessionSafe() else { checkpoint("bar-session-denied"); exit(1) }
        guard window.isVisible, window.occlusionState.contains(.visible),
              !window.isMiniaturized, window.isOnActiveSpace, window.screen != nil else {
            checkpoint("bar-not-visible")
            exit(1)
        }
    }

    func bar() {
        window.styleMask = [.borderless]
        window.level = .statusBar
        window.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary]
        window.setContentSize(NSSize(width: 510, height: 48))
        guard let frame = NSScreen.main?.visibleFrame else { exit(1) }
        window.setFrameTopLeftPoint(NSPoint(x: frame.minX + 12, y: frame.maxY - 12))
        stop.target = self
        stop.action = #selector(pause)
        stop.bezelStyle = .regularSquare
        window.contentView = stop
        window.orderFrontRegardless()
        checkpoint("bar-presented")
        var first = true
        Timer.scheduledTimer(withTimeInterval: 0.4, repeats: true) { _ in
            self.ensureVisible()
            if first { checkpoint("bar-visible") }
            emit(first ? "ready" : "live")
            first = false
            if self.controlled && !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
                self.stop.alphaValue = self.stop.alphaValue == 1 ? 0.88 : 1
            }
        }
        listen { value in
            self.controlled = value != "idle"
            let parts = value.split(separator: "\t", maxSplits: 1)
            if self.controlled && (parts.count != 2 || UInt64(parts[0]) == nil) { exit(1) }
            self.stop.title = self.controlled ? "受控中 · " + String(parts[1]) + " · 急停" : "Octact · 点击急停"
            self.stop.bezelColor = self.controlled ? NSColor(srgbRed: 244/255, green: 63/255, blue: 94/255, alpha: 1) : nil
            self.window.display()
            self.ensureVisible()
            if self.controlled { emit("visible:" + String(parts[0])) }
        }
    }
}

final class InvitationCopy: NSObject {
    let field: NSTextField
    let feedback = NSTextField(labelWithString: "")
    init(field: NSTextField) { self.field = field; super.init() }

    @objc func copyInvitation(_ sender: NSButton) {
        guard sessionSafe() else { feedback.stringValue = "复制失败，请重试"; return }
        let board = NSPasteboard.general
        board.clearContents()
        feedback.stringValue = board.setString(field.stringValue, forType: .string)
            ? "已复制邀请" : "复制失败，请重试"
    }
}

func panel() {
    let alert = NSAlert()
    let content = input()
    let reveal = mode == "reveal"
    alert.messageText = "Octact · 本机确认"
    alert.informativeText = reveal ? "一次性邀请 · 仅通过可信渠道传递" : content
    alert.addButton(withTitle: "关闭")
    if !reveal { alert.addButton(withTitle: "确认") }
    let field: NSTextField = mode == "secret" ? NSSecureTextField() : NSTextField()
    let copier = InvitationCopy(field: field)
    if reveal || mode == "secret" || mode == "input" {
        field.frame = NSRect(x: 0, y: 0, width: 480, height: 28)
        field.isEditable = !reveal
        field.isSelectable = true
        if reveal {
            field.stringValue = content
            let button = NSButton(title: "复制邀请", target: copier, action: #selector(InvitationCopy.copyInvitation(_:)))
            button.keyEquivalent = "c"
            button.keyEquivalentModifierMask = [.command]
            let stack = NSStackView(views: [field, button, copier.feedback])
            stack.orientation = .vertical
            stack.alignment = .leading
            field.widthAnchor.constraint(equalToConstant: 480).isActive = true
            stack.frame = NSRect(x: 0, y: 0, width: 480, height: 100)
            alert.accessoryView = stack
        } else {
            alert.accessoryView = field
            alert.window.initialFirstResponder = field
        }
    }
    if reveal {
        alert.window.sharingType = .none
        alert.window.makeKeyAndOrderFront(nil)
        alert.window.display()
        guard alert.window.isVisible, sessionSafe() else { exit(1) }
        emit("shown")
    }
    let response = withExtendedLifetime(copier) { alert.runModal() }
    if !reveal && response == .alertSecondButtonReturn && sessionSafe() {
        emit("ok:" + Data(field.stringValue.utf8).base64EncodedString())
    }
    exit(0)
}

let controller = Controller()
app.delegate = controller
app.setActivationPolicy(mode == "view" ? .regular : .accessory)
if mode != "bar" {
    let menu = NSMenu()
    let application = NSMenu()
    application.addItem(withTitle: "退出 Octact", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
    let appMenu = NSMenuItem()
    menu.addItem(appMenu)
    appMenu.submenu = application
    let edit = NSMenu(title: "编辑")
    edit.addItem(withTitle: "拷贝", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
    edit.addItem(withTitle: "粘贴", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
    edit.addItem(withTitle: "全选", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
    let editMenu = NSMenuItem()
    menu.addItem(editMenu)
    editMenu.submenu = edit
    app.mainMenu = menu
    app.activate(ignoringOtherApps: true)
}
switch mode {
case "view": controller.view()
case "bar": controller.bar()
default: panel()
}
withExtendedLifetime(controller) { app.run() }
