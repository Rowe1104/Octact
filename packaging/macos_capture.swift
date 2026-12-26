// CI only. No permission request, display capture or title-based fallback.
import AppKit
import ScreenCaptureKit

@main
struct Capture {
    @available(macOS 14.0, *)
    static func capture() async throws {
        let args = CommandLine.arguments
        guard args.count == 4, let pid = Int32(args[1]), pid > 0,
              ["Octact · 工作台就绪", "Octact · 已急停"].contains(args[2]) else { exit(2) }
        guard CGPreflightScreenCaptureAccess() else { exit(77) }
        let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
        let matches = content.windows.filter {
            $0.owningApplication?.processID == pid && $0.title == args[2] && $0.windowLayer == 0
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

    static func main() async {
        guard #available(macOS 14.0, *) else { exit(77) }
        do { try await capture() } catch { exit(5) }
    }
}
