import UIKit
import XCTest

extension Agent {
    /// One finger's path with time in seconds from gesture start.
    typealias Path = [(CGPoint, Double)]

    // MARK: - Touch and gestures

    /// Drag from one point to another using the public API.
    func drag(from: CGPoint, to: CGPoint, duration: Double, appID: String? = nil) throws {
        let velocity = max(hypot(to.x - from.x, to.y - from.y) / duration, 1)
        try coordinate(from, appID: appID).press(
            forDuration: 0.05,
            thenDragTo: try coordinate(to, appID: appID),
            withVelocity: XCUIGestureVelocity(velocity),
            thenHoldForDuration: 0
        )
    }

    /// Validate each pointer path in the request.
    func parseGesture(_ b: [String: Any]) throws -> [Path] {
        guard let pointers = b["pointers"] as? [[String: Any]], (1...10).contains(pointers.count) else {
            throw APIError.badRequest("need 1 to 10 pointers")
        }
        return try pointers.enumerated().map { i, p in
            guard let points = p["path"] as? [[String: Any]], !points.isEmpty else {
                throw APIError.badRequest("pointer \(i) has an empty path")
            }
            var path: Path = []
            for pt in points {
                let t = (pt["t"] as? NSNumber)?.doubleValue ?? 0
                guard t >= 0, t <= 60_000, t >= (path.last?.1 ?? 0) * 1000 else {
                    throw APIError.badRequest("pointer \(i): t must be in [0, 60000] and not decrease")
                }
                path.append((CGPoint(x: try num(pt, "x"), y: try num(pt, "y")), t / 1000))
            }
            return path
        }
    }

    /// Convert between oriented screen coordinates and physical portrait coordinates.
    struct OrientationTransform {
        let size: CGSize
        let deviceOrientation: UIDeviceOrientation

        var isLandscape: Bool { size.width > size.height }
        var isLandscapeRight: Bool { deviceOrientation == .landscapeRight }

        /// Rotate a portrait screenshot into the current orientation.
        /// Landscape left rotates the image counterclockwise.
        var imageOrientation: UIImage.Orientation {
            guard isLandscape else { return .up }
            return isLandscapeRight ? .right : .left
        }

        /// Transform portrait rectangles from SpringBoard to screen coordinates.
        func toInterfaceRect(_ r: CGRect) -> CGRect {
            guard isLandscape else { return r }
            let w = size.height, h = size.width
            if isLandscapeRight {
                return CGRect(x: h - r.maxY, y: r.minX, width: r.height, height: r.width)
            }
            return CGRect(x: r.minY, y: w - r.maxX, width: r.height, height: r.width)
        }

        /// Convert screen points to portrait for XCSynthesizedEventRecord.
        func toPortraitPoint(_ p: CGPoint) -> CGPoint {
            guard isLandscape else { return p }
            let w = size.height, h = size.width
            if isLandscapeRight {
                // Screen top maps to the left edge of the device.
                return CGPoint(x: p.y, y: h - p.x)
            }
            // Screen top maps to the right edge of the device.
            return CGPoint(x: w - p.y, y: p.x)
        }
    }

    func orientationTransform(_ size: CGSize) -> OrientationTransform {
        OrientationTransform(size: size, deviceOrientation: XCUIDevice.shared.orientation)
    }

    /// Give single-point taps a short hold before lifting.
    /// Convert points to portrait explicitly because the event record's
    /// interfaceOrientation does not reliably handle landscape coordinates.
    func synthesize(_ paths: [Path]) throws {
        let size: CGSize
        if let cached = lastScreenSize {
            size = cached
        } else {
            size = try screen().size
        }
        let transform = orientationTransform(size)
        let arrays: [[[NSNumber]]] = paths.map { path in
            var p = path
            if p.count == 1 { p.append((p[0].0, p[0].1 + 0.05)) }
            return p.map {
                let q = transform.toPortraitPoint($0.0)
                return [NSNumber(value: Double(q.x)), NSNumber(value: Double(q.y)), NSNumber(value: $0.1)]
            }
        }
        try ReinEventSynthesizer.synthesizePaths(arrays, orientation: UIInterfaceOrientation.portrait.rawValue)
    }

    /// Spread or close two fingers around center.
    /// Without private APIs, pinch around the center of the containing element.
    func pinch(at center: CGPoint, scale: CGFloat, duration: Double, appID: String? = nil) throws {
        guard canSynthesize else {
            let velocity = (scale >= 1 ? 1.0 : -1.0) * max(abs(log(scale)) / duration, 0.5)
            try element(at: center, appID: appID).pinch(withScale: scale, velocity: velocity)
            return
        }
        let width = try screen().width
        let room = 2 * min(center.x, width - center.x) * 0.95 // Leave room on both sides.
        let wide = max(min(width * 0.8, room), 20)
        let (startGap, endGap) = scale >= 1 ? (wide / scale, wide) : (wide, wide * scale)
        let paths: [Path] = [-1.0, 1.0].map { side in
            [(CGPoint(x: center.x + side * startGap / 2, y: center.y), 0),
             (CGPoint(x: center.x + side * endGap / 2, y: center.y), duration)]
        }
        try synthesize(paths)
    }

    /// Find the deepest element containing the requested point.
    /// Snapshot child order matches children(matching: .any).
    private func element(at point: CGPoint, appID: String?) throws -> XCUIElement {
        let app = try target(appID)
        var node = try app.snapshot()
        var element: XCUIElement = app
        while true {
            let hits = node.children.enumerated().filter { $0.element.frame.contains(point) }
            guard let best = hits.min(by: { $0.element.frame.width * $0.element.frame.height <
                                             $1.element.frame.width * $1.element.frame.height }) else { break }
            element = element.children(matching: .any).element(boundBy: best.offset)
            node = best.element
        }
        return element
    }

    // MARK: - Text input and keys

    /// Find the app whose focused field owns the keyboard.
    func appWithKeyboard(appID: String? = nil) throws -> XCUIApplication {
        let app = try target(appID)
        guard app.keyboards.count > 0 else {
            throw APIError.badRequest("no keyboard is shown; tap a text field first")
        }
        return app
    }

    /// Type into the focused field.
    /// Japanese keyboards on physical devices can drop batched non-ASCII text.
    /// Batch ASCII runs and send other characters individually.
    func typeText(_ text: String, appID: String? = nil) throws {
        let app = try appWithKeyboard(appID: appID)
        var ascii = ""
        for c in text {
            if c.isASCII {
                ascii.append(c)
                continue
            }
            if !ascii.isEmpty { app.typeText(ascii); ascii = "" }
            app.typeText(String(c))
        }
        if !ascii.isEmpty { app.typeText(ascii) }
    }

    /// Move to the end of the field and send one delete per character.
    func clearText(appID: String? = nil) throws {
        let app = try appWithKeyboard(appID: appID)
        let field = app.descendants(matching: .any).matching(NSPredicate(format: "hasKeyboardFocus == true")).firstMatch
        guard field.exists else { throw APIError.badRequest("no focused input field") }
        for _ in 0..<3 {
            let current = (field.value as? String) ?? ""
            if current.isEmpty || current == field.placeholderValue { return }
            // Tap the bottom-right corner to move the cursor to the end.
            field.coordinate(withNormalizedOffset: CGVector(dx: 0.98, dy: 0.9)).tap()
            app.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: current.count))
        }
        let rest = (field.value as? String) ?? ""
        if !rest.isEmpty && rest != field.placeholderValue {
            throw APIError.internalError("could not clear the field (left: \(rest))")
        }
    }

    func pressKey(_ key: String, appID: String? = nil) throws {
        switch key {
        case "home":
            XCUIDevice.shared.press(.home)
        case "back":
            // Prefer the navigation bar's back button.
            // Otherwise swipe right from the left edge.
            let app = try target(appID)
            let button = app.navigationBars.buttons.matching(identifier: "BackButton").firstMatch
            if button.exists && button.isHittable {
                button.tap()
                break
            }
            let size = try screen().size
            let from = CGPoint(x: 2, y: size.height / 2), to = CGPoint(x: size.width * 0.75, y: size.height / 2)
            if canSynthesize {
                // A brief hold lets physical devices recognize the edge gesture.
                try synthesize([[(from, 0), (from, 0.05), (to, 0.35)]])
            } else {
                // The public swipe API may miss the edge on physical devices.
                try drag(from: CGPoint(x: 1, y: from.y), to: to, duration: 0.3, appID: appID)
            }
        case "enter", "delete":
            try appWithKeyboard(appID: appID).typeText(key == "enter" ? "\n" : XCUIKeyboardKey.delete.rawValue)
        case "volumeUp", "volumeDown":
            #if targetEnvironment(simulator)
            throw APIError.unsupported("volume buttons are not available on the simulator")
            #else
            XCUIDevice.shared.press(key == "volumeUp" ? .volumeUp : .volumeDown)
            #endif
        default:
            throw APIError.unsupported("unsupported key on iOS: \(key)")
        }
    }
}
