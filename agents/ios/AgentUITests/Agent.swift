import UIKit
import XCTest

/// iOS implementation of docs/agent-protocol.md.
/// Use XCTest with optional runtime support for synthesized events.
final class Agent {
    static let platform = "ios"
    /// Read the agent version from MARKETING_VERSION.
    static let version = Bundle(for: Agent.self).infoDictionary?["CFBundleShortVersionString"] as? String ?? ""
    /// Map protocol names to device orientations.
    static let orientations: [String: UIDeviceOrientation] = [
        "portrait": .portrait, "landscapeLeft": .landscapeLeft,
        "landscapeRight": .landscapeRight, "portraitUpsideDown": .portraitUpsideDown,
    ]

    /// Check whether XCTest supports arbitrary pointer paths.
    let canSynthesize: Bool = {
        if ProcessInfo.processInfo.environment["REIN_DISABLE_PRIVATE_API"] == "1" { return false }
        return ReinEventSynthesizer.isAvailable()
    }()
    /// Check for the fast snapshot API at runtime.
    let canSnapshotFast: Bool = {
        if ProcessInfo.processInfo.environment["REIN_DISABLE_PRIVATE_API"] == "1" { return false }
        return ReinSnapshot.isAvailable()
    }()
    let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
    /// Remember the last app launched or activated.
    var currentApp: XCUIApplication?
    var currentAppID: String?
    /// Reuse bounds from the most recent hierarchy or device query.
    var lastScreenSize: CGSize?

    func handle(_ req: Request) -> Response {
        AgentTests.lastIssue = nil
        do {
            let resp = try route(req)
            // XCTest may record a failure without throwing.
            if let issue = AgentTests.lastIssue {
                return APIError.internalError(issue).response
            }
            return resp
        } catch let e as APIError {
            return e.response
        } catch {
            return APIError.internalError("\(error)").response
        }
    }

    private func route(_ req: Request) throws -> Response {
        switch (req.method, req.path) {
        case ("GET", "/status"):
            var status: [String: Any] = [
                "ready": true,
                "platform": Agent.platform,
                "agentVersion": Agent.version,
                "features": canSynthesize ? ["gesture"] : [String](),
                "currentApp": activeAppID(),
            ]
            // Distinguish simulators sharing the host's loopback ports.
            if let udid = ProcessInfo.processInfo.environment["SIMULATOR_UDID"] { status["simulatorUDID"] = udid }
            return .json(status)
        case ("GET", "/info"):
            return .json(try info())
        case ("GET", "/screenshot"):
            return try screenshot(req.query)
        case ("GET", "/tree"):
            if let fresh = req.query["fresh"], fresh != "0" {
                guard fresh == "1" else { throw APIError.badRequest("fresh must be 0 or 1") }
                throw APIError.unsupported("XCTest does not support a confirmed accessibility cache reset")
            }
            let visibleOnly = req.query["visible"] == "1"
            let includeOverlays = req.query["overlays"] != "0"
            let app = try target(req.query["app"])
            let snap = try snapshot(app)
            // Use the root snapshot frame as screen bounds.
            // A separate frame query can block while the app is busy.
            let screen = snap.frame.isEmpty ? try screen() : snap.frame
            if !screen.isEmpty { lastScreenSize = screen.size }
            var root = node(snap, clip: screen, visibleOnly: visibleOnly) ?? emptyRoot(snap)
            // Mark snapshot boundaries without changing paths or copying labels.
            func marked(_ node: [String: Any], source: String) -> [String: Any] {
                var result = node
                var attrs = node["attrs"] as? [String: String] ?? [:]
                attrs["treeSource"] = source
                result["attrs"] = attrs
                return result
            }
            root = marked(root, source: app === springboard ? "springboard" : "application")
            // Include system dialogs and sharing sheets from SpringBoard
            // alongside app windows, as Android does.
            // Convert SpringBoard's portrait coordinates to the current orientation.
            if includeOverlays, app !== springboard, let overlay = try? snapshot(springboard),
               let sb = node(overlay, clip: screen, visibleOnly: visibleOnly, map: orientationTransform(screen.size).toInterfaceRect) {
                let windows = sb["children"] as? [[String: Any]] ?? []
                let existing = root["children"] as? [[String: Any]] ?? []
                let combined = windows.map { marked($0, source: "springboard") } + existing
                if !combined.isEmpty { root["children"] = combined }
            }
            return .json(root)
        case ("POST", "/input/tap"):
            let b = try req.json()
            let pt = CGPoint(x: try num(b, "x"), y: try num(b, "y"))
            if canSynthesize {
                try synthesize([[(pt, 0)]])
            } else {
                try coordinate(pt, appID: b["appId"] as? String).tap()
            }
            return .ok
        case ("POST", "/input/double-tap"):
            let b = try req.json()
            try coordinate(b, "x", "y").doubleTap()
            return .ok
        case ("POST", "/input/long-press"):
            let b = try req.json()
            try coordinate(b, "x", "y").press(forDuration: seconds(b, default: 1.0))
            return .ok
        case ("POST", "/input/swipe"):
            let b = try req.json()
            let from = CGPoint(x: try num(b, "fromX"), y: try num(b, "fromY"))
            let to = CGPoint(x: try num(b, "toX"), y: try num(b, "toY"))
            let duration = max(seconds(b, default: 0.3), 0.05)
            if canSynthesize {
                // Public drag APIs can block on app quiescence.
                // Prefer synthesized events when available.
                try synthesize([[(from, 0), (from, 0.05), (to, 0.05 + duration)]])
            } else {
                try drag(from: from, to: to, duration: duration, appID: b["appId"] as? String)
            }
            return .ok
        case ("POST", "/input/pinch"):
            let b = try req.json()
            let scale = try num(b, "scale")
            guard scale > 0 else { throw APIError.badRequest("scale must be positive") }
            try pinch(at: CGPoint(x: try num(b, "x"), y: try num(b, "y")), scale: scale,
                      duration: max(seconds(b, default: 0.5), 0.1),
                      appID: b["appId"] as? String)
            return .ok
        case ("POST", "/input/gesture"):
            guard canSynthesize else {
                throw APIError.unsupported("multi-pointer gestures need XCTest's private event API, which is unavailable")
            }
            var paths = try parseGesture(try req.json())
            // Reject staggered touch-downs. On device, testmanagerd treats each path
            // as a continuous contact and inserts a spurious tap at time zero for
            // late fingers. Splitting the recording or padding paths does not reliably
            // prevent the extra tap.
            let starts = Set(paths.map { $0[0].1 })
            if paths.count > 1 && starts.count > 1 {
                throw APIError.unsupported("on iOS, all pointers of a multi-pointer gesture must start at the same t")
            }
            // Wait once for a shared delay and shift all start times to zero.
            if let start = starts.first, start > 0 {
                Thread.sleep(forTimeInterval: start)
                paths = paths.map { $0.map { ($0.0, $0.1 - start) } }
            }
            try synthesize(paths)
            return .ok
        case ("POST", "/input/text"):
            let b = try req.json()
            try typeText(try str(b, "text"), appID: b["appId"] as? String)
            return .ok
        case ("POST", "/input/clear"):
            let b = try req.json()
            try clearText(appID: b["appId"] as? String)
            return .ok
        case ("POST", "/input/key"):
            let b = try req.json()
            try pressKey(try str(b, "key"), appID: b["appId"] as? String)
            return .ok
        case ("POST", "/app/launch"):
            let b = try req.json()
            let id = try str(b, "appId")
            let app = XCUIApplication(bundleIdentifier: id)
            app.launchArguments = b["arguments"] as? [String] ?? []
            app.launch()
            try ensureForeground(app)
            currentApp = app
            currentAppID = id
            lastScreenSize = nil
            return .ok
        case ("POST", "/app/activate"):
            let id = try str(try req.json(), "appId")
            let app = XCUIApplication(bundleIdentifier: id)
            app.activate()
            try ensureForeground(app)
            currentApp = app
            currentAppID = id
            lastScreenSize = nil
            return .ok
        case ("POST", "/app/terminate"):
            let id = try str(try req.json(), "appId")
            XCUIApplication(bundleIdentifier: id).terminate()
            if currentAppID == id {
                currentApp = nil
                currentAppID = nil
            }
            return .ok
        case ("POST", "/app/open-url"):
            let b = try req.json()
            let link = try str(b, "url")
            guard let url = URL(string: link), url.scheme != nil else { throw APIError.badRequest("bad url: \(link)") }
            if let id = b["appId"] as? String, !id.isEmpty {
                let app = XCUIApplication(bundleIdentifier: id)
                app.open(url)
                try ensureForeground(app)
                currentApp = app
                currentAppID = id
            } else {
                // The OS chooses the handler, so the previous target may be stale.
                XCUIDevice.shared.system.open(url)
            }
            return .ok
        case ("GET", "/orientation"):
            return .json(["orientation": Agent.orientations.first { $0.value == XCUIDevice.shared.orientation }?.key ?? "unknown"])
        case ("POST", "/orientation"):
            let name = try str(try req.json(), "orientation")
            guard let o = Agent.orientations[name] else {
                throw APIError.badRequest("unknown orientation: \(name) (one of \(Agent.orientations.keys.sorted().joined(separator: ", ")))")
            }
            XCUIDevice.shared.orientation = o
            lastScreenSize = nil
            return .ok
        case ("GET", "/app/state"):
            guard let id = req.query["appId"], !id.isEmpty else {
                throw APIError.badRequest("missing appId")
            }
            return .json(["state": stateName(XCUIApplication(bundleIdentifier: id).state)])
        default:
            throw APIError.notFound("no route for \(req.method) \(req.path)")
        }
    }

    // MARK: - Target app, coordinates and device information

    func activeAppID() -> String {
        if let app = currentApp, let id = currentAppID, app.state == .runningForeground {
            return id
        }
        return "com.apple.springboard"
    }

    /// Resolve the target app, falling back to the foreground app.
    func target(_ bundleID: String?) throws -> XCUIApplication {
        if let id = bundleID, !id.isEmpty {
            return id == "com.apple.springboard" ? springboard : XCUIApplication(bundleIdentifier: id)
        }
        if let app = currentApp, app.state == .runningForeground { return app }
        return springboard
    }

    /// Screen bounds in points, adjusted for the foreground orientation.
    /// SpringBoard always reports a portrait frame.
    func screen() throws -> CGRect {
        let frame = try target(nil).frame
        return frame.isEmpty ? springboard.frame : frame
    }

    /// Capture PNG or JPEG with optional cropping and downsampling.
    /// Interpret the crop in screen points.
    private func screenshot(_ query: [String: String]) throws -> Response {
        let formatName = (query["format"] ?? "png").lowercased()
        let isJpeg: Bool
        switch formatName {
        case "png": isJpeg = false
        case "jpeg", "jpg": isJpeg = true
        default: throw APIError.badRequest("unknown format: \(formatName) (use png or jpeg)")
        }
        let quality: CGFloat
        if let qStr = query["quality"] {
            guard let q = Int(qStr), q >= 1, q <= 100 else {
                throw APIError.badRequest("quality must be in 1..100")
            }
            quality = CGFloat(q) / 100.0
        } else {
            quality = 0.75
        }
        let scaleFactor: CGFloat
        if let s = query["scale"] {
            guard let v = Double(s), v > 0, v <= 1 else {
                throw APIError.badRequest("scale must be in (0, 1]")
            }
            scaleFactor = CGFloat(v)
        } else {
            scaleFactor = 1.0
        }
        let hasRegion = ["x", "y", "w", "h"].contains { query[$0] != nil }
        let shot = XCUIScreen.main.screenshot()
        let size: CGSize
        if let cached = lastScreenSize {
            size = cached
        } else {
            size = try screen().size
        }
        let isLandscape = size.width > size.height
        if !isLandscape && !hasRegion && scaleFactor == 1.0 {
            if isJpeg {
                guard let data = shot.image.jpegData(compressionQuality: quality) else {
                    throw APIError.internalError("failed to encode jpeg")
                }
                return .jpeg(data)
            }
            return .png(shot.pngRepresentation)
        }
        var image = shot.image
        if isLandscape, let cg = image.cgImage {
            image = UIImage(cgImage: cg, scale: image.scale, orientation: orientationTransform(size).imageOrientation)
        }
        let bounds = CGRect(origin: .zero, size: image.size)
        var crop = bounds
        if hasRegion {
            let x = try qnum(query, "x"), y = try qnum(query, "y")
            let w = try qnum(query, "w"), h = try qnum(query, "h")
            guard w > 0, h > 0 else { throw APIError.badRequest("w and h must be positive") }
            crop = CGRect(x: x, y: y, width: w, height: h).intersection(bounds)
            guard !crop.isEmpty else { throw APIError.badRequest("region is outside the screen") }
        }
        let format = UIGraphicsImageRendererFormat()
        format.scale = max(image.scale * scaleFactor, 0.1)
        let renderer = UIGraphicsImageRenderer(size: crop.size, format: format)
        if isJpeg {
            let data = renderer.jpegData(withCompressionQuality: quality) { _ in
                image.draw(at: CGPoint(x: -crop.minX, y: -crop.minY))
            }
            return .jpeg(data)
        }
        let data = renderer.pngData { _ in
            image.draw(at: CGPoint(x: -crop.minX, y: -crop.minY))
        }
        return .png(data)
    }

    /// Convert screen points to XCUICoordinate.
    /// Use SpringBoard coordinates for system dialogs so XCTest does not
    /// bring the underlying app forward during the action.
    func coordinate(_ p: CGPoint, appID: String? = nil) throws -> XCUICoordinate {
        var base = try target(appID)
        // Avoid enumerating every alert to test for existence.
        if base !== springboard && springboard.alerts.firstMatch.exists { base = springboard }
        let origin = base.coordinate(withNormalizedOffset: CGVector(dx: 0, dy: 0))
        return origin.withOffset(CGVector(dx: p.x, dy: p.y))
    }

    func coordinate(_ b: [String: Any], _ kx: String, _ ky: String) throws -> XCUICoordinate {
        try coordinate(CGPoint(x: try num(b, kx), y: try num(b, ky)), appID: b["appId"] as? String)
    }

    private func ensureForeground(_ app: XCUIApplication) throws {
        if app.state != .runningForeground && !app.wait(for: .runningForeground, timeout: 10) {
            throw APIError.notFound("the app did not come to the foreground (is it installed?)")
        }
    }

    private func info() throws -> [String: Any] {
        let frame = try screen()
        if !frame.isEmpty { lastScreenSize = frame.size }
        return [
            "platform": Agent.platform,
            "osVersion": UIDevice.current.systemVersion,
            "model": UIDevice.current.model,
            "name": UIDevice.current.name,
            "screen": ["width": frame.width, "height": frame.height, "scale": UIScreen.main.scale],
        ]
    }

    private func stateName(_ s: XCUIApplication.State) -> String {
        switch s {
        case .notRunning: return "notRunning"
        case .runningBackground, .runningBackgroundSuspended: return "background"
        case .runningForeground: return "foreground"
        default: return "unknown"
        }
    }

    // MARK: - Arguments

    func num(_ b: [String: Any], _ k: String) throws -> CGFloat {
        guard let v = b[k] as? NSNumber else {
            throw APIError.badRequest("missing \"\(k)\"")
        }
        return CGFloat(v.doubleValue)
    }

    func qnum(_ q: [String: String], _ k: String) throws -> CGFloat {
        guard let s = q[k], let v = Double(s) else {
            throw APIError.badRequest("missing or bad \"\(k)\"")
        }
        return CGFloat(v)
    }

    func str(_ b: [String: Any], _ k: String) throws -> String {
        guard let v = b[k] as? String, !v.isEmpty else {
            throw APIError.badRequest("missing \"\(k)\"")
        }
        return v
    }

    func seconds(_ b: [String: Any], default d: Double) -> Double {
        (b["durationMs"] as? NSNumber).map { $0.doubleValue / 1000 } ?? d
    }
}
