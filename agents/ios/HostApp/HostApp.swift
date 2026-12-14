import AVFAudio
import ReplayKit
import SwiftUI
import UIKit

// Host the UI test bundle and mirror the Android touch fixture.
// The E2E tests read each touch report through the UI hierarchy.
//
// Report active and peak touches and total touch-downs.
// Report pinch scale, focus and lift position in screen points.
//
// Open the detail page with Next or reinfixture://detail
// to test back navigation and URL handling.
@main
struct HostApp: App {
    var body: some Scene {
        WindowGroup { RootView() }
    }
}

struct RootView: View {
    @State private var status = TouchPadView.initialStatus
    @State private var path: [String] = []

    var body: some View {
        NavigationStack(path: $path) {
            ZStack(alignment: .top) {
                TouchPad(status: $status).ignoresSafeArea()
                Text(status)
                    .font(.system(size: 12, design: .monospaced))
                    .padding(8)
                    .allowsHitTesting(false)
            }
            .overlay(alignment: .bottom) {
                NavigationLink("Next", value: "detail")
                    .padding(.bottom, 60)
            }
            .navigationTitle("rein fixture")
            .navigationBarTitleDisplayMode(.inline)
            .navigationDestination(for: String.self) { _ in DetailView() }
        }
        .onOpenURL { url in
            if url.host == "detail" { path = ["detail"] }
        }
    }
}

/// Exercise text input and the microphone permission dialog.
struct DetailView: View {
    @State private var mic = DetailView.micStatus()
    @State private var input = ""

    var body: some View {
        VStack(spacing: 24) {
            Text("detail-page").font(.title)
            TextField("input", text: $input)
                .textFieldStyle(.roundedBorder)
                .frame(width: 240)
            Text("mic=\(mic)")
            Button("Request mic") {
                AVAudioApplication.requestRecordPermission { _ in
                    DispatchQueue.main.async { mic = DetailView.micStatus() }
                }
            }
            BroadcastPicker().frame(width: 60, height: 60).accessibilityIdentifier("broadcast-picker")
        }
    }

    static func micStatus() -> String {
        switch AVAudioApplication.shared.recordPermission {
        case .granted: return "granted"
        case .denied: return "denied"
        default: return "undetermined"
        }
    }
}

/// Open the system broadcast picker.
struct BroadcastPicker: UIViewRepresentable {
    func makeUIView(context: Context) -> RPSystemBroadcastPickerView {
        RPSystemBroadcastPickerView(frame: CGRect(x: 0, y: 0, width: 60, height: 60))
    }

    func updateUIView(_ uiView: RPSystemBroadcastPickerView, context: Context) {}
}

struct TouchPad: UIViewRepresentable {
    @Binding var status: String

    func makeUIView(context: Context) -> TouchPadView {
        let v = TouchPadView()
        v.report = { s in status = s }
        return v
    }

    func updateUIView(_ uiView: TouchPadView, context: Context) {}
}

/// Capture and report touches across the screen.
final class TouchPadView: UIView {
    static let initialStatus = "touches=0 max=0 downs=0 scale=1.00 focus=- up=-"

    var report: (String) -> Void = { _ in }
    private var active = Set<UITouch>()
    private var maxTouches = 0
    private var downs = 0
    private var scale: CGFloat = 1
    private var focus = "-"
    private var up = "-"

    override init(frame: CGRect) {
        super.init(frame: frame)
        isMultipleTouchEnabled = true
        backgroundColor = .systemBackground
        let pinch = UIPinchGestureRecognizer(target: self, action: #selector(onPinch(_:)))
        pinch.cancelsTouchesInView = false
        addGestureRecognizer(pinch)
        // Expose quadrants for the element-centered pinch fallback.
        for i in 0..<4 {
            let q = UIView()
            q.isUserInteractionEnabled = false
            q.isAccessibilityElement = true
            q.accessibilityIdentifier = "quadrant-\(i)"
            q.tag = 100 + i
            addSubview(q)
        }
    }

    required init?(coder: NSCoder) { fatalError("not used") }

    override func layoutSubviews() {
        super.layoutSubviews()
        let w = bounds.width / 2, h = bounds.height / 2
        for i in 0..<4 {
            viewWithTag(100 + i)?.frame = CGRect(x: CGFloat(i % 2) * w, y: CGFloat(i / 2) * h, width: w, height: h)
        }
    }

    @objc private func onPinch(_ g: UIPinchGestureRecognizer) {
        guard g.state == .changed || g.state == .ended else { return }
        scale = g.scale
        let p = g.location(in: nil)
        focus = "\(Int(p.x)),\(Int(p.y))"
        emit()
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        downs += touches.count
        active.formUnion(touches)
        maxTouches = max(maxTouches, active.count)
        emit()
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) { lift(touches) }
    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) { lift(touches) }

    private func lift(_ touches: Set<UITouch>) {
        if let t = touches.first {
            let p = t.location(in: nil)
            up = "\(Int(p.x)),\(Int(p.y))"
        }
        active.subtract(touches)
        emit()
    }

    private func emit() {
        report(String(format: "touches=%d max=%d downs=%d scale=%.2f focus=%@ up=%@",
                      active.count, maxTouches, downs, Double(scale), focus, up))
    }
}
