import UIKit
import XCTest

extension Agent {
    /// Scroll containers clip their descendants.
    private static let clippingTypes: Set<XCUIElement.ElementType> = [.scrollView, .table, .collectionView, .webView]

    /// Prefer fast snapshots when available.
    /// Retry transient failures briefly. Falling back immediately can stall
    /// on XCTest quiescence while the screen is animating.
    func snapshot(_ app: XCUIApplication) throws -> XCUIElementSnapshot {
        if canSnapshotFast {
            do {
                return try ReinSnapshot.snapshot(of: app)
            } catch {
                Thread.sleep(forTimeInterval: 0.2)
                return try ReinSnapshot.snapshot(of: app)
            }
        }
        return try app.snapshot()
    }

    /// Clip to the intersection of the screen and ancestor scroll frames.
    /// When requested, retain only visible nodes and their ancestors.
    func node(
        _ s: XCUIElementSnapshot,
        clip: CGRect,
        visibleOnly: Bool = false,
        insideInteractive: Bool = false,
        map: (CGRect) -> CGRect = { $0 }
    ) -> [String: Any]? {
        let frame = map(s.frame)
        let visible = !frame.intersection(clip).isEmpty
        let value = s.value.map { "\($0)" } ?? ""
        let isInput = [.textField, .secureTextField, .textView, .searchField].contains(s.elementType)
        let displayText = !s.label.isEmpty ? s.label : s.title
        let text = isInput ? value : displayText
        let role = roleName(s, text: text, insideInteractive: insideInteractive)
        let nextInside = insideInteractive || (role == "tap" || role == "input" || role == "toggle")

        var children: [[String: Any]] = []
        if !s.children.isEmpty {
            let inner = Self.clippingTypes.contains(s.elementType) ? clip.intersection(frame) : clip
            children = s.children.compactMap {
                node($0, clip: inner, visibleOnly: visibleOnly, insideInteractive: nextInside, map: map)
            }
        }
        if visibleOnly && !visible && children.isEmpty {
            return nil
        }

        var o: [String: Any] = [
            "type": typeName(s.elementType),
            "enabled": s.isEnabled,
            // Estimate visibility by frame intersection because public snapshots omit it.
            "visible": visible,
            "frame": ["x": frame.minX, "y": frame.minY, "width": frame.width, "height": frame.height],
        ]
        if !role.isEmpty { o["role"] = role }
        if !s.identifier.isEmpty { o["id"] = s.identifier }
        if !text.isEmpty { o["text"] = text }
        if !s.label.isEmpty { o["label"] = s.label }
        if !value.isEmpty { o["value"] = value }
        if s.isSelected { o["selected"] = true }
        if s.hasFocus { o["focused"] = true }
        if role == "toggle" && value == "1" { o["checked"] = true }
        var attrs: [String: String] = [:]
        if let p = s.placeholderValue, !p.isEmpty { attrs["placeholder"] = p }
        if !s.title.isEmpty { attrs["title"] = s.title }
        if !attrs.isEmpty { o["attrs"] = attrs }
        if !children.isEmpty { o["children"] = children }
        return o
    }

    func emptyRoot(_ s: XCUIElementSnapshot, map: (CGRect) -> CGRect = { $0 }) -> [String: Any] {
        let frame = map(s.frame)
        return [
            "type": typeName(s.elementType),
            "enabled": s.isEnabled,
            "visible": false,
            "frame": ["x": frame.minX, "y": frame.minY, "width": frame.width, "height": frame.height],
        ]
    }

    private func roleName(_ s: XCUIElementSnapshot, text: String, insideInteractive: Bool) -> String {
        switch s.elementType {
        case .button, .cell, .link, .menuItem, .tab, .key, .icon, .segmentedControl,
             .stepper, .slider, .pickerWheel, .datePicker, .popUpButton:
            return "tap"
        case .textField, .secureTextField, .textView, .searchField:
            return "input"
        case .switch, .toggle, .checkBox, .radioButton:
            return "toggle"
        case .scrollView, .table, .collectionView, .webView:
            return "scroll"
        case .image:
            if !insideInteractive && (!s.identifier.isEmpty || !s.label.isEmpty || !text.isEmpty) {
                return "tap"
            }
            return ""
        case .staticText:
            return text.isEmpty ? "" : "text"
        default:
            return ""
        }
    }

    func typeName(_ t: XCUIElement.ElementType) -> String {
        switch t {
        case .application: return "Application"
        case .window: return "Window"
        case .alert: return "Alert"
        case .sheet: return "Sheet"
        case .button: return "Button"
        case .navigationBar: return "NavigationBar"
        case .tabBar: return "TabBar"
        case .tab: return "Tab"
        case .toolbar: return "Toolbar"
        case .statusBar: return "StatusBar"
        case .table: return "Table"
        case .collectionView: return "CollectionView"
        case .cell: return "Cell"
        case .scrollView: return "ScrollView"
        case .staticText: return "StaticText"
        case .textField: return "TextField"
        case .secureTextField: return "SecureTextField"
        case .searchField: return "SearchField"
        case .textView: return "TextView"
        case .image: return "Image"
        case .icon: return "Icon"
        case .link: return "Link"
        case .switch: return "Switch"
        case .toggle: return "Toggle"
        case .checkBox: return "CheckBox"
        case .radioButton: return "RadioButton"
        case .popUpButton: return "PopUpButton"
        case .slider: return "Slider"
        case .segmentedControl: return "SegmentedControl"
        case .picker: return "Picker"
        case .pickerWheel: return "PickerWheel"
        case .pageIndicator: return "PageIndicator"
        case .progressIndicator: return "ProgressIndicator"
        case .activityIndicator: return "ActivityIndicator"
        case .keyboard: return "Keyboard"
        case .key: return "Key"
        case .map: return "Map"
        case .webView: return "WebView"
        case .menu: return "Menu"
        case .menuItem: return "MenuItem"
        case .group: return "Group"
        case .stepper: return "Stepper"
        case .datePicker: return "DatePicker"
        case .other: return "Other"
        default: return "Other"
        }
    }
}
