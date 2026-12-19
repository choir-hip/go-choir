// NATIVE CODE — platform-only reason beside this file (AGENTS.md): binds Exact's `simplex-view` anchor to the
// continuous 120 Hz off-main-thread CAMetalLayer GPU renderer + CADisplayLink + atomic simplex.bin persistence
// that shared Exact code cannot drive. The anchor is a transparent, zero-ink, non-interactive view that only
// publishes its window-space rectangle and props (phase, mode, impulse, reduceMotion, hidden) into the lock-protected
// SimplexMailbox; it never intercepts touches, so bar-mark's Exact button press is untouched and accessibility
// semantics stay on the Exact button.
import Foundation
import ExactPackage

#if os(iOS)
import UIKit

final class SimplexAnchorUIView: UIView {
    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        isOpaque = false
        isUserInteractionEnabled = false
        isAccessibilityElement = false
        accessibilityElementsHidden = true
    }

    required init?(coder: NSCoder) { fatalError("SimplexAnchorUIView is programmatic only") }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? { nil }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil {
            SimplexMetalHost.shared.registerAnchor(self)
            SimplexMetalHost.shared.anchorGeometryChanged(self)
        } else {
            SimplexMetalHost.shared.unregisterAnchor(self)
        }
    }

    override func didMoveToSuperview() {
        super.didMoveToSuperview()
        if window != nil { SimplexMetalHost.shared.anchorGeometryChanged(self) }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        SimplexMetalHost.shared.anchorGeometryChanged(self)
    }

    func apply(_ props: SimplexViewProps) {
        SimplexMetalHost.shared.updateProps(props)
    }

    func detach() {
        SimplexMetalHost.shared.unregisterAnchor(self)
    }
}
#else
import AppKit

final class SimplexAnchorView_: NSView {
    override var isOpaque: Bool { false }
    override func hitTest(_ point: NSPoint) -> NSView? { nil }
    func apply(_ props: SimplexViewProps) {}
    func detach() {}
}
#endif

final class SimplexAnchorView: NSObject, ExactPackageView {
    #if os(iOS)
    private let anchor = SimplexAnchorUIView(frame: .zero)
    #else
    private let anchor = SimplexAnchorView_(frame: .zero)
    #endif

    init(id: String) {
        super.init()
    }

    var view: ExactPackagePlatformView { anchor }

    func setProps(_ props: [String: String]) throws {
        var parsed = SimplexViewProps()
        parsed.phase = props["phase"] ?? "loading"
        parsed.mode = props["mode"] ?? "paused"
        parsed.impulse = Int(Double(props["impulse"] ?? "0") ?? 0)
        let reduce = (props["reduceMotion"] ?? "false").lowercased()
        parsed.reduceMotion = reduce == "true" || reduce == "1"
        let hidden = (props["hidden"] ?? "false").lowercased()
        parsed.hidden = hidden == "true" || hidden == "1"
        anchor.apply(parsed)
    }

    func destroy() {
        anchor.detach()
    }
}
