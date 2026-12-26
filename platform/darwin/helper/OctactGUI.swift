import AppKit
import ApplicationServices
import CryptoKit
import Darwin
import Foundation
import ScreenCaptureKit
import Vision

typealias Object = [String: Any]

enum Failure: String, Error {
    case permission = "ERR_OS_PERMISSION_REQUIRED"
    case locked = "ERR_DESKTOP_LOCKED"
    case session = "ERR_SESSION_UNAVAILABLE"
    case window = "ERR_WINDOW_NOT_FOUND"
    case stale = "ERR_ELEMENT_STALE"
    case busy = "ERR_BUSY"
    case unavailable = "ERR_UNAVAILABLE"
    case limit = "ERR_LIMIT"
    case input = "ERR_INPUT_FAILED"
    case invalid = "ERR_CAPTURE_INVALID"
}

func ensure(_ condition: Bool, _ error: Failure = .unavailable) throws {
    if !condition { throw error }
}

struct Channel {
    let socket = FileHandle(fileDescriptor: 3, closeOnDealloc: true)
    func read(_ count: Int) throws -> Data {
        var data = Data()
        while data.count < count {
            guard let part = try socket.read(upToCount: count - data.count), !part.isEmpty else {
                throw Failure.session
            }
            data.append(part)
        }
        return data
    }
    func receive(_ id: UInt32) throws -> Object {
        let h = try read(9)
        let length = h.prefix(4).reduce(0) { ($0 << 8) | Int($1) }
        let n = h.suffix(4).reduce(UInt32(0)) { ($0 << 8) | UInt32($1) }
        try ensure(length > 0 && length <= 1048576 && h[4] == 1 && id == n)
        guard let obj = try JSONSerialization.jsonObject(with: read(length)) as? Object else {
            throw Failure.session
        }
        return obj
    }
    func frame(_ n: UInt32, _ kind: UInt8, _ data: Data) throws {
        try ensure(data.count <= 1048576, .limit)
        var header = withUnsafeBytes(of: UInt32(data.count).bigEndian) { Data($0) }
        header.append(kind)
        header.append(withUnsafeBytes(of: n.bigEndian) { Data($0) })
        try socket.write(contentsOf: header + data)
    }
    func send(_ id: UInt32, _ value: Object) throws {
        try frame(id, 1, JSONSerialization.data(withJSONObject: value))
    }
    func sendImage(_ n: UInt32, _ image: CGImage) throws {
        guard let data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])
            else { throw Failure.invalid }
        try ensure(data.count <= 4194304, .limit)
        let hash = SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
        try send(n, ["bytes": data.count, "sha256": hash])
        for i in stride(from: 0, to: data.count, by: 65536) {
            try frame(n, 2, data.subdata(in: i..<min(i+65536, data.count)))
        }
        try frame(n, 3, Data())
    }
}

func attribute(_ item: AXUIElement, _ key: String) -> CFTypeRef? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(item, key as CFString, &value) == .success else { return nil }
    return value
}

func rect(_ item: AXUIElement) -> CGRect? {
    guard let p = attribute(item, kAXPositionAttribute), let s = attribute(item, kAXSizeAttribute),
          CFGetTypeID(p) == AXValueGetTypeID(), CFGetTypeID(s) == AXValueGetTypeID() else { return nil }
    var point = CGPoint.zero, size = CGSize.zero
    guard AXValueGetValue(unsafeBitCast(p, to: AXValue.self), .cgPoint, &point),
          AXValueGetValue(unsafeBitCast(s, to: AXValue.self), .cgSize, &size) else { return nil }
    return CGRect(origin: point, size: size)
}

func bounds(_ r: CGRect, _ base: CGRect) -> Object {
    func point(_ x: CGFloat, _ y: CGFloat) -> Object {
        ["x": (x-base.minX)/base.width, "y": (y-base.minY)/base.height]
    }
    return ["start": point(r.minX,r.minY), "end": point(r.maxX,r.maxY)]
}
func box(_ r: CGRect, _ scale: CGFloat = 1) -> Object {
    ["x": Int(r.minX*scale), "y": Int(r.minY*scale),
     "width": Int(r.width*scale), "height": Int(r.height*scale)]
}

@MainActor
final class Desktop {
    var generation: String
    init(_ epoch: String) { generation = epoch }

    func preflight() throws {
        guard let state = CGSessionCopyCurrentDictionary() as? Object,
              state["kCGSessionUserIDKey"] as? Int == Int(getuid()),
              state["kCGSessionOnConsoleKey"] as? Bool == true else { throw Failure.session }
        try ensure(state["CGSSessionScreenIsLocked"] as? Bool != true, .locked)
        try ensure(AXIsProcessTrusted(), .permission)
    }

    func session() throws -> Object {
        try preflight()
        let displays: [Object] = NSScreen.screens.compactMap { screen in
            guard let id = screen.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? UInt32
                else { return nil }
            let frame = CGDisplayBounds(id)
            return ["id": String(id), "logical": box(frame),
                    "physical": box(frame, screen.backingScaleFactor), "scale_factor": screen.backingScaleFactor]
        }
        return ["Generation": generation, "Displays": displays, "Primary": "Meta"]
    }
    struct Window {
        let pid: pid_t
        let number: CGWindowID
        let area: CGRect
        let title: String
        let scale: CGFloat
        func wire(_ epoch: String) -> Object {
            ["Session": epoch, "ID": String(number), "PID": pid, "Title": title,
             "Elevated": false, "Minimized": false, "Logical": box(area),
             "Physical": box(area,scale), "Scale": scale]
        }
        func element() throws -> AXUIElement {
            let app = AXUIElementCreateApplication(pid)
            guard let windows = attribute(app, kAXWindowsAttribute) as? [AXUIElement] else {
                throw Failure.permission
            }
            let matches = windows.filter {
                rect($0) == area && (title.isEmpty || (attribute($0,kAXTitleAttribute) as? String) == title)
            }
            guard matches.count == 1, let result = matches.first else { throw Failure.window }
            return result
        }
    }
    func windows() throws -> [Window] {
        try preflight()
        guard let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly,.excludeDesktopElements],
                                                    kCGNullWindowID) as? [Object] else { throw Failure.session }
        return list.compactMap { item in
            guard item[kCGWindowLayer as String] as? Int == 0,
                  let pid = item[kCGWindowOwnerPID as String] as? pid_t,
                  let number = item[kCGWindowNumber as String] as? UInt32,
                  let data = item[kCGWindowBounds as String] as? NSDictionary,
                  let area = CGRect(dictionaryRepresentation: data as CFDictionary), !area.isEmpty,
                  let screen = NSScreen.screens.first(where: {
                      guard let id = $0.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? UInt32 else {return false}
                      return CGDisplayBounds(id).contains(area.origin)
                  }) else { return nil }
            return Window(pid: pid, number: number, area: area,
                          title: item[kCGWindowName as String] as? String ?? "", scale: screen.backingScaleFactor)
        }
    }
    func controls(_ win: Window) throws -> [(AXUIElement,Object)] {
        var items: [(AXUIElement,Object)] = []
        let roles = ["AXButton":"button","AXTextField":"input","AXStaticText":"text",
                     "AXCheckBox":"checkbox","AXRadioButton":"radio","AXList":"list","AXGroup":"unknown"]
        func walk(_ base: AXUIElement, _ parent: String, _ depth: Int) throws {
            try ensure(depth < 32, .limit)
            let children = attribute(base,kAXChildrenAttribute) as? [AXUIElement] ?? []
            for (i,item) in children.enumerated() {
                try ensure(items.count < 4096, .limit)
                guard let frame = rect(item),
                      (attribute(item,kAXSubroleAttribute) as? String) != "AXSecureTextField" else {continue}
                let region = frame.intersection(win.area)
                if region.isEmpty {continue}
                let path = parent + "_" + String(i)
                let role = attribute(item,kAXRoleAttribute) as? String ?? ""
                let name = attribute(item,kAXTitleAttribute) as? String ??
                    attribute(item,kAXDescriptionAttribute) as? String ??
                    attribute(item,kAXValueAttribute) as? String ?? ""
                items.append((item,["ID":path,"Parent":parent,"Role":roles[role] ?? "unknown",
                                    "Name":name,"Enabled":attribute(item,kAXEnabledAttribute) as? Bool ?? false,
                                    "Bounds":bounds(region,win.area)]))
                try walk(item,path,depth+1)
            }
        }
        try walk(win.element(),"",0)
        return items
    }
    func capture(_ window: Window) async throws -> CGImage {
        try ensure(CGPreflightScreenCaptureAccess(),.permission)
        let content = try await SCShareableContent.excludingDesktopWindows(true,onScreenWindowsOnly:true)
        guard let target = content.windows.first(where: {
            $0.windowID == window.number && $0.owningApplication?.processID == window.pid
        }) else { throw Failure.window }
        let filter = SCContentFilter(desktopIndependentWindow: target)
        let config = SCStreamConfiguration()
        config.width = Int(target.frame.width*window.scale)
        config.height = Int(target.frame.height*window.scale)
        try ensure(config.width * config.height <= 24*1024*1024, .limit)
        config.showsCursor = false
        let image = try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: config)
        try preflight()
        try ensure(CGPreflightScreenCaptureAccess(),.permission)
        return image
    }
    func recognize(_ image: CGImage, _ region: Object?) throws -> [Object] {
        let task = VNRecognizeTextRequest()
        if let a = region?["start"] as? [String:Double], let b = region?["end"] as? [String:Double],
           let x = a["x"], let y = a["y"], let x2 = b["x"], let y2 = b["y"] {
            task.regionOfInterest = CGRect(x:x,y:1-y2,width:x2-x,height:y2-y)
        }
        try VNImageRequestHandler(cgImage:image,options:[:]).perform([task])
        return (task.results ?? []).compactMap { item in
            guard let candidate = item.topCandidates(1).first else { return nil }
            let frame = item.boundingBox
            let top = CGRect(x:frame.minX,y:1-frame.maxY,width:frame.width,height:frame.height)
            return ["text":candidate.string,"bounds":bounds(top,CGRect(x:0,y:0,width:1,height:1))]
        }
    }
    func act(_ win: Window, _ p: Object) throws -> Bool {
        guard let action = p["action"] as? Object, let op = action["Action"] as? String,
              let block = p["block_ms"] as? Int else { throw Failure.input }
        func gate() throws {
            try preflight()
            try ensure(CGEventSource.secondsSinceLastEventType(.combinedSessionState,
                       eventType: .init(rawValue: UInt32.max) ?? .null)*1000 >= Double(block),.busy)
            let target = try win.element()
            try ensure(NSWorkspace.shared.frontmostApplication?.processIdentifier == win.pid &&
                attribute(target,kAXMainAttribute) as? Bool == true, .stale)
        }
        try gate()
        if let node = action["Target"] as? Object {
            guard let (element,_) = try controls(win).first(where:{ NSDictionary(dictionary:$0.1).isEqual(to:node) })
                else {throw Failure.stale}
            try gate()
            switch op {
            case "click": return AXUIElementPerformAction(element,kAXPressAction as CFString) == .success
            case "focus": return AXUIElementSetAttributeValue(element,kAXFocusedAttribute as CFString,kCFBooleanTrue) == .success
            case "set_value","type_text":
                guard let text = action["Text"] as? String else {throw Failure.input}
                let key = op == "set_value" ? kAXValueAttribute : kAXSelectedTextAttribute
                return AXUIElementSetAttributeValue(element,key as CFString,text as CFString) == .success
            default: throw Failure.unavailable
            }
        }
        try ensure(CGPreflightPostEventAccess(),.permission)
        var events: [CGEvent] = []
        if op == "press_key" || op == "hotkey" {
            let keys: [String:CGKeyCode] = ["a":0,"c":8,"v":9,"x":7,"z":6,"s":1,"Enter":36,
                                             "Tab":48,"Escape":53," ":49,"Backspace":51]
            guard let name = action["Key"] as? String, let code = keys[name] else {throw Failure.unavailable}
            var flags: CGEventFlags = []
            for mod in action["Modifiers"] as? [String] ?? [] {
                switch mod {
                case "Meta","Primary":flags.insert(.maskCommand)
                case "Ctrl":flags.insert(.maskControl)
                case "Shift":flags.insert(.maskShift)
                case "Alt":flags.insert(.maskAlternate)
                default:throw Failure.input
                }
            }
            for down in [true,false] {
                guard let ev = CGEvent(keyboardEventSource:nil,virtualKey:code,keyDown:down) else {throw Failure.input}
                ev.flags = flags
                events.append(ev)
            }
        } else {
            guard let point = action["Point"] as? [String:Double], let x = point["x"], let y = point["y"],
                  ["click","double_click","right_click"].contains(op) else {throw Failure.unavailable}
            let pos = CGPoint(x:win.area.minX+min(win.area.width-1/win.scale,x*win.area.width),
                              y:win.area.minY+min(win.area.height-1/win.scale,y*win.area.height))
            var hit: AXUIElement?
            var pid: pid_t = 0
            guard AXUIElementCopyElementAtPosition(AXUIElementCreateSystemWide(),Float(pos.x),Float(pos.y),&hit) == .success,
                  let hit, AXUIElementGetPid(hit,&pid) == .success, pid == win.pid else {throw Failure.stale}
            let right = op == "right_click"
            for count in 1...(op == "double_click" ? 2 : 1) {
                let kinds: [CGEventType] = right ? [.rightMouseDown,.rightMouseUp] : [.leftMouseDown,.leftMouseUp]
                for type in kinds {
                    guard let ev = CGEvent(mouseEventSource:nil,mouseType:type,mouseCursorPosition:pos,
                                           mouseButton:right ? .right : .left) else {throw Failure.input}
                    ev.setIntegerValueField(.mouseEventClickState,value:Int64(count))
                    events.append(ev)
                }
            }
        }
        try gate()
        for event in events {event.postToPid(win.pid)}
        return true
    }
}

@main
struct Helper {
    @MainActor static func main() async throws {
        let boot = FileHandle(fileDescriptor:4,closeOnDealloc:true)
        let data = try boot.readToEnd() ?? Data()
        guard let initData = try JSONSerialization.jsonObject(with:data) as? Object,
              let parent = initData["parent"] as? pid_t, parent == getppid(), getuid() != 0,
              let path = NSRunningApplication(processIdentifier:parent)?.executableURL?.path,
              path == "/Applications/Octact.app/Contents/MacOS/octact",
              let nonce = initData["nonce"] as? String, let epoch = initData["instance"] as? String,
              let gen = initData["generation"] as? Int else {throw Failure.session}
        let channel = Channel()
        var hello: Object = ["op":"hello","v":1,"role":"gui","instance":epoch,"generation":gen,"nonce":nonce]
        try channel.send(0,hello)
        hello["role"] = "daemon"
        let answer = try channel.receive(0)
        try ensure(NSDictionary(dictionary:hello).isEqual(to:answer),.session)
        let desktop = Desktop(epoch)
        var seq: UInt32 = 0
        while getppid() == parent {
            seq += 1
            let req = try channel.receive(seq)
            guard req["op"] as? String == "call", req["generation"] as? Int == gen,
                  let method = req["method"] as? String, let payload = req["payload"] as? Object else {break}
            do {
                if method == "session" {
                    try channel.send(seq,["result":try desktop.session()])
                    continue
                }
                try ensure(payload["session"] as? String == desktop.generation,.session)
                let windows = try desktop.windows()
                if method == "gui.windows" {
                    try channel.send(seq,["result":windows.map{$0.wire(desktop.generation)}])
                    continue
                }
                guard let w = windows.first(where:{String($0.number) == payload["window"] as? String &&
                        $0.pid == payload["pid"] as? pid_t}) else {throw Failure.window}
                switch method {
                case "gui.snapshot":try channel.send(seq,["result":try desktop.controls(w).map{$0.1}])
                case "gui.capture":try channel.sendImage(seq,try await desktop.capture(w))
                case "gui.ocr":
                    let frame = try await desktop.capture(w)
                    try channel.send(seq,["result":try desktop.recognize(frame,payload["region"] as? Object)])
                case "gui.act":try channel.send(seq,["result":try desktop.act(w,payload)])
                default:throw Failure.unavailable
                }
            } catch let error as Failure {
                try channel.send(seq,["error":error.rawValue])
            } catch {
                try channel.send(seq,["error":Failure.unavailable.rawValue])
            }
        }
    }
}
