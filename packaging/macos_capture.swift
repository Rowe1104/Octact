// CI only. No permission request, display capture or title-based fallback.
import AppKit
import ScreenCaptureKit

@MainActor
final class CaptureDelegate: NSObject, NSApplicationDelegate {
    func applicationDidFinishLaunching(_ notification: Notification) {
        guard #available(macOS 14.0, *) else { exit(77) }
        Task { @MainActor in
            do { try await Self.capture() } catch { exit(5) }
            exit(0)
        }
    }

    @available(macOS 14.0, *)
    static func capture() async throws {
        let args = CommandLine.arguments
        guard args.count == 4, let pid = Int32(args[1]), pid > 0,
              ["Octact · 工作台就绪", "Octact · 已急停"].contains(args[2]) else { exit(2) }
        guard Thread.isMainThread, !NSScreen.screens.isEmpty else { exit(6) }
        guard CGPreflightScreenCaptureAccess() else { exit(77) }
        let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
        let matches = content.windows.filter {
            $0.owningApplication?.processID == pid && $0.title == args[2] && $0.windowLayer == 0 && $0.isOnScreen
        }
        guard matches.count == 1, let target = matches.first else { exit(3) }
        let filter = SCContentFilter(desktopIndependentWindow: target)
        let config = SCStreamConfiguration()
        config.showsCursor = false
        config.ignoreShadowsSingleWindow = true
        config.width = Int(target.frame.width * CGFloat(filter.pointPixelScale))
        config.height = Int(target.frame.height * CGFloat(filter.pointPixelScale))
        let image = try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: config)
        guard let data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])
        else { exit(4) }
        try data.write(to: URL(fileURLWithPath: args[3]), options: .withoutOverwriting)
    }
}

@main
struct Capture {
    @MainActor static func main() {
        // This executable has its own WindowServer connection. Establish it on
        // the main thread before preflight, and keep AppKit pumping events.
        let app = NSApplication.shared
        guard app.setActivationPolicy(.prohibited) else { exit(6) }
        let delegate = CaptureDelegate()
        app.delegate = delegate
        withExtendedLifetime(delegate) { app.run() }
        exit(6)
    }
}
