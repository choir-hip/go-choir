// NATIVE CODE — platform-only reason beside this file (AGENTS.md): the continuous 120 Hz off-main-thread
// CAMetalLayer GPU renderer + CADisplayLink + atomic simplex.bin persistence that shared Exact code cannot
// drive. Persistent scene-owned transparent SimplexOverlayView (isOpaque = false, presentsWithTransaction =
// false, isUserInteractionEnabled = false), dedicated background Thread + RunLoop + CADisplayLink, triple
// buffered Metal submission, background save/pause and seamless foreground resume. iOS only; the physics,
// snapshot codec, luminance invariant and MSL source are tested cross-platform.
#if os(iOS)
import Foundation
import UIKit
import Metal
import QuartzCore

private final class WeakAnchor {
    weak var view: UIView?
    init(_ view: UIView) { self.view = view }
}

/// Two independent background-task slots: a `willResignActive` save can finish without ending the
/// `didEnterBackground` background task (and vice versa).
fileprivate enum SimplexBackgroundSlot: Hashable {
    case resign
    case enterBackground
}

final class SimplexOverlayView: UIView {
    override class var layerClass: AnyClass { CAMetalLayer.self }
    var metalLayer: CAMetalLayer { layer as! CAMetalLayer }
    var onLayout: ((CGSize, CGFloat) -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        isOpaque = false
        isUserInteractionEnabled = false
        isAccessibilityElement = false
        accessibilityElementsHidden = true
        contentScaleFactor = UIScreen.main.scale
    }

    required init?(coder: NSCoder) { fatalError("SimplexOverlayView is programmatic only") }

    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool { false }

    override func layoutSubviews() {
        super.layoutSubviews()
        let scale = window?.screen.scale ?? contentScaleFactor
        let size = bounds.size
        let drawable = CGSize(width: max(1, size.width * scale), height: max(1, size.height * scale))
        if metalLayer.drawableSize != drawable { metalLayer.drawableSize = drawable }
        onLayout?(size, scale)
    }
}

public final class SimplexMetalHost: NSObject, @unchecked Sendable {
    public static let shared = SimplexMetalHost()

    fileprivate let mailbox = SimplexMailbox()
    private let store: SimplexStore
    private let persistence: SimplexPersistence

    // Main-thread UI state.
    private weak var overlay: SimplexOverlayView?
    private weak var launchCurtain: UIImageView?
    private var firstFramePresented = false
    private weak var window: UIWindow?
    private var anchors: [WeakAnchor] = []
    private var pollTimer: Timer?
    private var notificationsObserved = false
    private var lastRawProps = SimplexViewProps()
    private var overlayHidden = false
    private var resignBackgroundTask: UIBackgroundTaskIdentifier = .invalid
    private var enterBackgroundTask: UIBackgroundTaskIdentifier = .invalid
    private var pendingSave = false
    private var pendingSavePause = false
    private var pendingSaveSlots: Set<SimplexBackgroundSlot> = []
    private var pendingResume = false

    // Synchronous lifecycle pause: set on the main thread in willResignActive/didEnterBackground
    // and checked on the render thread before any drawable acquisition or command encoding.
    private let lifecycleLock = NSLock()
    private var backgrounded = false

    // Background MSL warm-up (started as early as AutoradioModule init).
    private let warmLock = NSLock()
    private var warmupStarted = false
    private var warmLibrary: MTLLibrary?

    // Render-thread lifecycle / cold-start snapshot mailbox.
    private let renderLock = NSLock()
    private var renderThread: Thread?
    private var renderRunLoop: CFRunLoop?
    private var renderEngine: RenderEngine?

    private let coldLock = NSLock()
    private var coldReady = false
    private var coldSnapshot: SimplexSnapshot?

    public override init() {
        self.store = SimplexStore.defaultStore()
        self.persistence = SimplexPersistence(store: store)
        super.init()
        // Cold launch read is parallel to Metal setup and never on the rendering critical path.
        let store = self.store
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let snapshot = store.load()
            guard let self else { return }
            self.coldLock.lock()
            self.coldSnapshot = snapshot
            self.coldReady = true
            self.coldLock.unlock()
        }
        startMetalWarmupIfNeeded()
    }

    deinit {
        pollTimer?.invalidate()
        NotificationCenter.default.removeObserver(self)
    }

    // MARK: - Eager pre-warm (called from AutoradioModule init)

    /// Touch the shared host as early as the package module initialises: start the background MSL
    /// compile and cold `simplex.bin` load, observe the app lifecycle, and attach the overlay to the
    /// key window as soon as one exists so the native Cinnabar+Simplex surface is up with zero porcelain cut.
    public func warmUp() {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.warmUp() }; return }
        startMetalWarmupIfNeeded()
        observeNotificationsIfNeeded()
        startPollTimerIfNeeded()
        if let win = keyWindow() { _ = ensureOverlay(in: win) }
    }

    private func startMetalWarmupIfNeeded() {
        warmLock.lock()
        let already = warmupStarted
        warmupStarted = true
        warmLock.unlock()
        guard !already else { return }
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let library = MTLCreateSystemDefaultDevice().flatMap {
                try? $0.makeLibrary(source: SimplexMetalShaders.source, options: nil)
            }
            guard let self else { return }
            self.warmLock.lock()
            self.warmLibrary = library
            self.warmLock.unlock()
        }
    }

    fileprivate func cachedMetalLibrary() -> MTLLibrary? {
        warmLock.lock()
        defer { warmLock.unlock() }
        return warmLibrary
    }

    private func setBackgrounded(_ value: Bool) {
        lifecycleLock.lock()
        backgrounded = value
        lifecycleLock.unlock()
    }

    fileprivate func isBackgrounded() -> Bool {
        lifecycleLock.lock()
        defer { lifecycleLock.unlock() }
        return backgrounded
    }

    // MARK: - Exact anchor registration (main thread)

    public func registerAnchor(_ anchor: UIView) {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.registerAnchor(anchor) }; return }
        if !anchors.contains(where: { $0.view === anchor }) { anchors.append(WeakAnchor(anchor)) }
        observeNotificationsIfNeeded()
        if anchor.window != nil { attachOverlayIfNeeded(for: anchor) }
        publishGeometry(for: anchor)
        startPollTimerIfNeeded()
        flushPendingLifecycle()
    }

    public func unregisterAnchor(_ anchor: UIView) {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.unregisterAnchor(anchor) }; return }
        anchors.removeAll { $0.view == nil || $0.view === anchor }
        // The renderer stays alive when the anchor is unmounted; hold the current camera until a replacement appears.
        if anchors.isEmpty {
            mailbox.publishGeometry(rect: .zero, scale: window?.screen.scale ?? 2, visible: false)
        } else if let next = anchors.compactMap(\.view).first {
            publishGeometry(for: next)
        }
        flushPendingLifecycle()
    }

    public func anchorGeometryChanged(_ anchor: UIView) {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.anchorGeometryChanged(anchor) }; return }
        if anchor.window != nil { attachOverlayIfNeeded(for: anchor) }
        publishGeometry(for: anchor)
        flushPendingLifecycle()
    }

    public func updateProps(_ props: SimplexViewProps) {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.updateProps(props) }; return }
        lastRawProps = props
        var combined = props
        combined.reduceMotion = props.reduceMotion || UIAccessibility.isReduceMotionEnabled
        mailbox.publishProps(combined)
        applyOverlayHidden(combined.hidden)
    }

    // MARK: - Overlay installation

    private func rootView(for window: UIWindow) -> UIView {
        window.rootViewController?.view ?? window
    }

    private func keyWindow() -> UIWindow? {
        if let window, window.windowScene != nil { return window }
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        for scene in scenes {
            if let key = scene.windows.first(where: { $0.isKeyWindow }) { return key }
        }
        for scene in scenes {
            if let visible = scene.windows.first(where: { !$0.isHidden && $0.windowLevel == .normal }) { return visible }
        }
        return nil
    }

    private static func loadLaunchScreenImage() -> UIImage? {
        if let screen = Bundle.main.infoDictionary?["UILaunchScreen"] as? [String: Any],
           let name = screen["UIImageName"] as? String, !name.isEmpty,
           let img = UIImage(named: name) {
            return img
        }
        return nil
    }

    private func ensureLaunchCurtain(in root: UIView, bounds: CGRect) {
        guard !firstFramePresented else { return }
        let curtain: UIImageView
        if let existing = launchCurtain {
            curtain = existing
            if curtain.superview !== root {
                curtain.removeFromSuperview()
                curtain.frame = bounds
                curtain.autoresizingMask = [.flexibleWidth, .flexibleHeight]
                root.addSubview(curtain)
            }
        } else {
            let created = UIImageView(frame: bounds)
            created.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            // Match the static UILaunchScreen Rothko Chardonnay surround so no yellow page frame can
            // flash while the Metal pipeline compiles and presents frame 0.
            created.backgroundColor = UIColor(red: 219 / 255, green: 184 / 255, blue: 107 / 255, alpha: 1)
            created.image = Self.loadLaunchScreenImage()
            // UILaunchScreen draws UIImageName at 1:1 point size centered; the curtain must match it
            // (and the centered 440x956 Metal reference crop) exactly across every iPhone size.
            created.contentMode = .center
            created.clipsToBounds = true
            created.isOpaque = true
            created.isUserInteractionEnabled = false
            created.isAccessibilityElement = false
            created.accessibilityElementsHidden = true
            created.layer.zPosition = 9998
            root.addSubview(created)
            launchCurtain = created
            curtain = created
        }
        curtain.layer.zPosition = 9998
    }

    fileprivate func dismissLaunchCurtain() {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { [weak self] in self?.dismissLaunchCurtain() }
            return
        }
        firstFramePresented = true
        guard let curtain = launchCurtain else { return }
        launchCurtain = nil
        curtain.removeFromSuperview()
    }

    private func ensureOverlay(in win: UIWindow) -> SimplexOverlayView? {
        if window !== win { window = win }
        let root = rootView(for: win)
        let targetBounds = root.bounds.width > 0.5 && root.bounds.height > 0.5 ? root.bounds : win.bounds
        // Install the opaque launch curtain synchronously BEFORE Metal compiles/presents frame 0, so
        // Exact's underlying Rothko Daylight yellow page never flashes between UILaunchScreen and Metal.
        ensureLaunchCurtain(in: root, bounds: targetBounds)
        let ov: SimplexOverlayView
        if let existing = overlay {
            ov = existing
            if ov.superview !== root {
                ov.removeFromSuperview()
                ov.frame = targetBounds
                ov.autoresizingMask = [.flexibleWidth, .flexibleHeight]
                root.addSubview(ov)
            }
            ov.layer.zPosition = 9999
            ov.metalLayer.contentsScale = win.screen.scale
        } else {
            let created = SimplexOverlayView(frame: targetBounds)
            created.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            created.layer.zPosition = 9999
            created.isHidden = overlayHidden
            created.alpha = overlayHidden ? 0 : 1
            created.onLayout = { [weak self] size, scale in
                self?.mailbox.publishSurface(size: size, scale: scale)
                self?.refreshGeometry()
            }
            root.addSubview(created)
            overlay = created
            ov = created
            if let device = MTLCreateSystemDefaultDevice() {
                let layer = created.metalLayer
                layer.device = device
                layer.pixelFormat = .bgra8Unorm
                layer.isOpaque = false
                layer.backgroundColor = UIColor.clear.cgColor
                layer.framebufferOnly = true
                layer.presentsWithTransaction = false
                layer.maximumDrawableCount = 3
                layer.allowsNextDrawableTimeout = true
                layer.colorspace = CGColorSpace(name: CGColorSpace.sRGB)
                layer.contentsScale = win.screen.scale
                layer.drawableSize = CGSize(width: max(1, created.bounds.width * win.screen.scale),
                                            height: max(1, created.bounds.height * win.screen.scale))
                mailbox.publishSurface(size: created.bounds.size, scale: win.screen.scale)
                startRenderThread(layer: layer)
            } else {
                dismissLaunchCurtain()
            }
        }
        if ov.superview?.subviews.last !== ov { ov.superview?.bringSubviewToFront(ov) }
        return ov
    }

    private func attachOverlayIfNeeded(for anchor: UIView) {
        guard let win = anchor.window ?? window ?? keyWindow(),
              let ov = ensureOverlay(in: win) else { return }
        ov.setNeedsLayout()
        ov.layoutIfNeeded()
        mailbox.publishSurface(size: ov.bounds.size, scale: win.screen.scale)
    }

    private func applyOverlayHidden(_ hidden: Bool) {
        guard hidden != overlayHidden else { return }
        overlayHidden = hidden
        launchCurtain?.isHidden = hidden
        guard let overlay else { return }
        if hidden {
            UIView.animate(withDuration: 0.18, delay: 0, options: [.beginFromCurrentState, .allowUserInteraction], animations: {
                overlay.alpha = 0
            }, completion: { [weak self, weak overlay] _ in
                guard let self, let overlay, self.overlayHidden else { return }
                overlay.isHidden = true
            })
        } else {
            overlay.isHidden = false
            UIView.animate(withDuration: 0.18, delay: 0, options: [.beginFromCurrentState, .allowUserInteraction], animations: {
                overlay.alpha = 1
            })
        }
    }

    private func startPollTimerIfNeeded() {
        guard pollTimer == nil else { return }
        let timer = Timer(timeInterval: 0.1, repeats: true) { [weak self] _ in self?.refreshGeometry() }
        RunLoop.main.add(timer, forMode: .common)
        pollTimer = timer
    }

    private func refreshGeometry() {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.refreshGeometry() }; return }
        let live = anchors.compactMap(\.view)
        guard let anchor = live.first(where: { $0.window != nil }) ?? live.first else {
            if let win = keyWindow() { _ = ensureOverlay(in: win) }
            mailbox.publishGeometry(rect: .zero, scale: window?.screen.scale ?? 2, visible: false)
            return
        }
        if let win = anchor.window {
            let root = rootView(for: win)
            if overlay == nil || overlay?.superview !== root || win !== window {
                attachOverlayIfNeeded(for: anchor)
            }
        }
        if let overlay, let superview = overlay.superview, superview.subviews.last !== overlay {
            superview.bringSubviewToFront(overlay)
        }
        publishGeometry(for: anchor)
    }

    private func publishGeometry(for anchor: UIView) {
        guard let overlay, let win = anchor.window ?? window else {
            mailbox.publishGeometry(rect: .zero, scale: window?.screen.scale ?? 2, visible: false)
            return
        }
        guard anchor.window != nil, !anchor.isHidden, anchor.alpha > 0.01, anchor.bounds.width > 0.5, anchor.bounds.height > 0.5 else {
            mailbox.publishGeometry(rect: .zero, scale: win.screen.scale, visible: false)
            return
        }
        let rect = anchor.convert(anchor.bounds, to: overlay)
        mailbox.publishGeometry(rect: rect, scale: win.screen.scale, visible: rect.width > 0.5 && rect.height > 0.5)
    }

    // MARK: - Lifecycle (main thread)

    private func observeNotificationsIfNeeded() {
        guard !notificationsObserved else { return }
        notificationsObserved = true
        let center = NotificationCenter.default
        center.addObserver(self, selector: #selector(willResignActive), name: UIApplication.willResignActiveNotification, object: nil)
        center.addObserver(self, selector: #selector(didEnterBackground), name: UIApplication.didEnterBackgroundNotification, object: nil)
        center.addObserver(self, selector: #selector(didBecomeActive), name: UIApplication.didBecomeActiveNotification, object: nil)
        center.addObserver(self, selector: #selector(reduceMotionChanged), name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)
        center.addObserver(self, selector: #selector(windowBecameAvailable(_:)), name: UIWindow.didBecomeKeyNotification, object: nil)
        center.addObserver(self, selector: #selector(windowBecameAvailable(_:)), name: UIWindow.didBecomeVisibleNotification, object: nil)
    }

    @objc private func windowBecameAvailable(_ note: Notification) {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.windowBecameAvailable(note) }; return }
        let win = (note.object as? UIWindow) ?? keyWindow()
        guard let win, win.windowLevel == .normal else { return }
        _ = ensureOverlay(in: win)
        refreshGeometry()
    }

    @objc private func reduceMotionChanged() {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.reduceMotionChanged() }; return }
        var combined = lastRawProps
        combined.reduceMotion = lastRawProps.reduceMotion || UIAccessibility.isReduceMotionEnabled
        mailbox.publishProps(combined)
    }

    @objc private func willResignActive() {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.willResignActive() }; return }
        setBackgrounded(true)
        _ = beginBackgroundTask(slot: .resign)
        scheduleLifecycle(pause: false, slot: .resign)
    }

    @objc private func didEnterBackground() {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.didEnterBackground() }; return }
        setBackgrounded(true)
        _ = beginBackgroundTask(slot: .enterBackground)
        scheduleLifecycle(pause: true, slot: .enterBackground)
    }

    @objc private func didBecomeActive() {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.didBecomeActive() }; return }
        setBackgrounded(false)
        refreshGeometry()
        if performOnRenderThread({ engine in engine.resume() }) { return }
        pendingResume = true
    }

    private func scheduleLifecycle(pause: Bool, slot: SimplexBackgroundSlot) {
        let scheduled = performOnRenderThread { [weak self] engine in
            guard self != nil else { return }
            if pause { engine.saveAndPause(finishSlots: [slot]) } else { engine.persistSnapshot(finishSlots: [slot]) }
        }
        guard !scheduled else { return }
        pendingSave = true
        pendingSavePause = pendingSavePause || pause
        pendingSaveSlots.insert(slot)
    }

    private func flushPendingLifecycle() {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.flushPendingLifecycle() }; return }
        guard pendingResume || pendingSave || pendingSavePause || !pendingSaveSlots.isEmpty else { return }
        let resume = pendingResume
        let save = pendingSave || !pendingSaveSlots.isEmpty
        let pause = pendingSavePause
        let slots = Array(pendingSaveSlots)
        let scheduled = performOnRenderThread { engine in
            if pause {
                engine.saveAndPause(finishSlots: slots)
            } else if save {
                engine.persistSnapshot(finishSlots: slots)
            }
            if resume { engine.resume() }
        }
        guard scheduled else { return }
        pendingResume = false
        pendingSave = false
        pendingSavePause = false
        pendingSaveSlots.removeAll()
    }

    private func beginBackgroundTask(slot: SimplexBackgroundSlot) -> UIBackgroundTaskIdentifier {
        switch slot {
        case .resign:
            if resignBackgroundTask == .invalid {
                resignBackgroundTask = UIApplication.shared.beginBackgroundTask(withName: "SimplexResignSave") { [weak self] in
                    self?.endBackgroundTask(slot: .resign)
                }
            }
            return resignBackgroundTask
        case .enterBackground:
            if enterBackgroundTask == .invalid {
                enterBackgroundTask = UIApplication.shared.beginBackgroundTask(withName: "SimplexBackgroundSave") { [weak self] in
                    self?.endBackgroundTask(slot: .enterBackground)
                }
            }
            return enterBackgroundTask
        }
    }

    private func endBackgroundTask(slot: SimplexBackgroundSlot) {
        guard Thread.isMainThread else { DispatchQueue.main.async { [weak self] in self?.endBackgroundTask(slot: slot) }; return }
        var id: UIBackgroundTaskIdentifier = .invalid
        switch slot {
        case .resign:
            id = resignBackgroundTask
            resignBackgroundTask = .invalid
        case .enterBackground:
            id = enterBackgroundTask
            enterBackgroundTask = .invalid
        }
        guard id != .invalid else { return }
        UIApplication.shared.endBackgroundTask(id)
    }

    private func endBackgroundTasks(slots: [SimplexBackgroundSlot]) {
        for slot in slots { endBackgroundTask(slot: slot) }
    }

    fileprivate func persist(_ snapshot: SimplexSnapshot, finishSlots: [SimplexBackgroundSlot]) {
        persistence.write(snapshot) { [weak self] _ in
            guard !finishSlots.isEmpty else { return }
            DispatchQueue.main.async { self?.endBackgroundTasks(slots: finishSlots) }
        }
    }

    fileprivate func coldStartResult() -> (ready: Bool, snapshot: SimplexSnapshot?) {
        coldLock.lock()
        defer { coldLock.unlock() }
        return (coldReady, coldSnapshot)
    }

    fileprivate static func wallMillis() -> Int64 {
        Int64((Date().timeIntervalSince1970 * 1000).rounded())
    }

    // MARK: - Render thread plumbing

    private func startRenderThread(layer: CAMetalLayer) {
        renderLock.lock()
        let already = renderThread != nil
        renderLock.unlock()
        guard !already else { return }
        let thread = Thread { [weak self] in
            guard let self else { return }
            guard let engine = RenderEngine(layer: layer, host: self) else {
                self.renderLock.lock()
                self.renderRunLoop = nil
                self.renderThread = nil
                self.renderLock.unlock()
                self.dismissLaunchCurtain()
                return
            }
            self.renderLock.lock()
            self.renderEngine = engine
            self.renderRunLoop = CFRunLoopGetCurrent()
            self.renderThread = Thread.current
            self.renderLock.unlock()
            engine.start()
            DispatchQueue.main.async { [weak self] in self?.flushPendingLifecycle() }
            // Keep the dedicated run loop alive independent of the display link's paused state.
            RunLoop.current.add(NSMachPort(), forMode: .default)
            RunLoop.current.run()
        }
        thread.name = "news.choir.autoradio.simplex.render"
        thread.qualityOfService = .userInteractive
        thread.stackSize = 1 << 20
        renderLock.lock()
        renderThread = thread
        renderLock.unlock()
        thread.start()
    }

    @discardableResult
    private func performOnRenderThread(_ block: @escaping (RenderEngine) -> Void) -> Bool {
        renderLock.lock()
        let runLoop = renderRunLoop
        let engine = renderEngine
        renderLock.unlock()
        guard let runLoop, let engine else { return false }
        CFRunLoopPerformBlock(runLoop, CFRunLoopMode.commonModes.rawValue as CFString) {
            block(engine)
        }
        CFRunLoopWakeUp(runLoop)
        return true
    }
}

// MARK: - Render thread engine

private final class RenderEngine: NSObject {
    private let device: MTLDevice
    private let queue: MTLCommandQueue
    private let layer: CAMetalLayer
    private weak var host: SimplexMetalHost?
    private let semaphore = DispatchSemaphore(value: 3)
    private let physics = SimplexPhysics()
    private var trajectory = SimplexTrajectorySolver()
    private var displayLink: CADisplayLink?
    private var lastFrameTime: CFTimeInterval = 0
    private var lastProps = SimplexViewProps()
    private var paused = false
    private var coldStartApplied = false
    private var frameIndex = 0
    private var firstFrameSignaled = false
    private var lastPeriodicSave: CFTimeInterval = 0

    private var washPipeline: MTLRenderPipelineState?
    private var strokePipeline: MTLRenderPipelineState?
    private var quantumPipeline: MTLRenderPipelineState?
    private var bridgePipeline: MTLRenderPipelineState?

    private struct SlotBuffers {
        var uniforms: MTLBuffer?
        var strokes: MTLBuffer?
        var freeQuanta: MTLBuffer?
        var bridges: MTLBuffer?
    }
    private var slots = [SlotBuffers(), SlotBuffers(), SlotBuffers()]

    init?(layer: CAMetalLayer, host: SimplexMetalHost) {
        guard let device = layer.device ?? MTLCreateSystemDefaultDevice(),
              let queue = device.makeCommandQueue() else { return nil }
        self.layer = layer
        self.host = host
        self.device = device
        self.queue = queue
        super.init()
    }

    func start() {
        buildPipelines()
        let link = CADisplayLink(target: self, selector: #selector(tick(_:)))
        if #available(iOS 15.0, *) {
            link.preferredFrameRateRange = CAFrameRateRange(minimum: 60, maximum: 120, preferred: 120)
        }
        link.add(to: RunLoop.current, forMode: .common)
        displayLink = link
        lastFrameTime = CACurrentMediaTime()
        lastPeriodicSave = lastFrameTime
    }

    private func buildPipelines() {
        let library: MTLLibrary
        if let cached = host?.cachedMetalLibrary() {
            library = cached
        } else if let compiled = try? device.makeLibrary(source: SimplexMetalShaders.source, options: nil) {
            library = compiled
        } else {
            NSLog("AUTORADIO simplex Metal source failed to compile")
            host?.dismissLaunchCurtain()
            return
        }
        let format = layer.pixelFormat
        washPipeline = makePipeline(library, vertex: SimplexMetalShaders.washVertex, fragment: SimplexMetalShaders.washFragment, format: format)
        strokePipeline = makePipeline(library, vertex: SimplexMetalShaders.strokeVertex, fragment: SimplexMetalShaders.strokeFragment, format: format)
        quantumPipeline = makePipeline(library, vertex: SimplexMetalShaders.quantumVertex, fragment: SimplexMetalShaders.quantumFragment, format: format)
        bridgePipeline = makePipeline(library, vertex: SimplexMetalShaders.bridgeVertex, fragment: SimplexMetalShaders.bridgeFragment, format: format)
        if washPipeline == nil || strokePipeline == nil || quantumPipeline == nil || bridgePipeline == nil {
            host?.dismissLaunchCurtain()
        }
    }

    private func makePipeline(_ library: MTLLibrary, vertex: String, fragment: String, format: MTLPixelFormat) -> MTLRenderPipelineState? {
        guard let vf = library.makeFunction(name: vertex), let ff = library.makeFunction(name: fragment) else { return nil }
        let desc = MTLRenderPipelineDescriptor()
        desc.vertexFunction = vf
        desc.fragmentFunction = ff
        desc.colorAttachments[0].pixelFormat = format
        desc.colorAttachments[0].isBlendingEnabled = true
        desc.colorAttachments[0].rgbBlendOperation = .add
        desc.colorAttachments[0].alphaBlendOperation = .add
        desc.colorAttachments[0].sourceRGBBlendFactor = .one
        desc.colorAttachments[0].destinationRGBBlendFactor = .oneMinusSourceAlpha
        desc.colorAttachments[0].sourceAlphaBlendFactor = .one
        desc.colorAttachments[0].destinationAlphaBlendFactor = .oneMinusSourceAlpha
        return try? device.makeRenderPipelineState(descriptor: desc)
    }

    @objc private func tick(_ link: CADisplayLink) {
        autoreleasepool {
            guard !paused else { return }
            guard let host else { return }
            // Synchronous lifecycle gate: zero GPU work is submitted once the app resigns active or
            // enters the background, even before the render-thread pause block is processed.
            guard !host.isBackgrounded() else { return }
            let now = CACurrentMediaTime()
            let dt = lastFrameTime == 0 ? 1.0 / 120.0 : min(max(0, now - lastFrameTime), 0.1)
            lastFrameTime = now

            let mailbox = host.mailbox.snapshot()
            if mailbox.surfaceSize.width > 0.5, mailbox.surfaceSize.height > 0.5 {
                if trajectory.surfaceSize != mailbox.surfaceSize { trajectory.resize(mailbox.surfaceSize) }
            }
            let geometry = mailbox.geometry
            let props = mailbox.props
            if props != lastProps {
                let old = lastProps
                lastProps = props
                if props.impulse != old.impulse { physics.applyTap() }
                physics.setReduceMotion(props.reduceMotion)
                if props.phase == "loading" {
                    physics.setMode(.loading)
                } else {
                    physics.setMode(SimplexMode.from(props.mode))
                }
            } else {
                physics.setReduceMotion(props.reduceMotion)
            }
            // Modal/auth sheet covering the bar: skip all draw submission (the main thread fades the
            // overlay layer out/in, and `overlay.isHidden = true` once fully hidden).
            if props.hidden { return }

            if !coldStartApplied {
                let cold = host.coldStartResult()
                if cold.ready {
                    coldStartApplied = true
                    if let saved = cold.snapshot {
                        physics.restore(from: saved, nowWallMillis: SimplexMetalHost.wallMillis(), nowSeconds: now, duration: 0.6)
                    }
                }
            }

            let surfaceSize = mailbox.surfaceSize.width > 0.5 ? mailbox.surfaceSize : CGSize(width: 390, height: 844)
            let reduceMotion = props.reduceMotion
            let targetRect: CGRect? = geometry.visible ? geometry.rect : nil
            let phase = SimplexViewPhase(rawValue: props.phase) ?? .docked
            // A drawable may be unavailable on the first tick, or Exact may already have
            // published the dock. The first submitted drawable still starts on the launch art.
            let pose = firstFrameSignaled
                ? trajectory.pose(at: now, targetRect: targetRect, generation: geometry.generation,
                                  reduceMotion: reduceMotion, phase: phase)
                : SimplexTrajectorySolver.loadingPose(elapsed: 0, size: surfaceSize, reduceMotion: reduceMotion).pose
            physics.advance(by: dt)
            let frame = physics.makeFrame(time: now, surfaceSize: surfaceSize, surfaceScale: mailbox.surfaceScale,
                                          camera: pose, anchorRect: geometry.rect, anchorVisible: geometry.visible,
                                          reduceMotion: reduceMotion)
            render(frame, layer: layer)

            // Periodic checkpoint while active and changing.
            if now - lastPeriodicSave > 5.0 {
                lastPeriodicSave = now
                if physics.state.energy > 0.2 || !physics.quanta.isEmpty {
                    persistSnapshot(finishSlots: [])
                }
            }
        }
    }

    func persistSnapshot(finishSlots: [SimplexBackgroundSlot]) {
        let snapshot = physics.makeSnapshot(at: SimplexMetalHost.wallMillis())
        host?.persist(snapshot, finishSlots: finishSlots)
    }

    func saveAndPause(finishSlots: [SimplexBackgroundSlot]) {
        persistSnapshot(finishSlots: finishSlots)
        paused = true
        displayLink?.isPaused = true
    }

    func resume() {
        if paused {
            paused = false
            displayLink?.isPaused = false
        }
        lastFrameTime = CACurrentMediaTime()
    }

    // MARK: - Metal drawing (wash, stroke, free-quantum, bridge pipelines in one pass, premultiplied source-over)

    private func render(_ frame: SimplexFrame, layer: CAMetalLayer) {
        guard let host, !host.isBackgrounded() else { return }
        guard let washPipeline, let strokePipeline, let quantumPipeline, let bridgePipeline else { return }
        let empty = frame.washAlpha <= 0.0001 && frame.strokes.isEmpty && frame.freeQuanta.isEmpty && frame.bridges.isEmpty
        if empty { return }
        // Final synchronous gate before acquiring a drawable / encoding any Metal command.
        guard !host.isBackgrounded() else { return }
        guard let drawable = layer.nextDrawable() else { return }
        semaphore.wait()
        guard let commandBuffer = queue.makeCommandBuffer() else {
            semaphore.signal()
            return
        }
        let sem = semaphore
        commandBuffer.addCompletedHandler { _ in sem.signal() }
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = drawable.texture
        pass.colorAttachments[0].loadAction = .clear
        pass.colorAttachments[0].storeAction = .store
        pass.colorAttachments[0].clearColor = MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0)
        guard let encoder = commandBuffer.makeRenderCommandEncoder(descriptor: pass) else {
            commandBuffer.commit()
            return
        }
        let slotIndex = frameIndex % 3
        frameIndex &+= 1
        var u = frame.uniforms
        guard let uniformBuffer = uploadUniforms(&u, into: &slots[slotIndex].uniforms) else {
            encoder.endEncoding()
            commandBuffer.present(drawable)
            commandBuffer.commit()
            return
        }

        if frame.washAlpha > 0.0001 {
            encoder.setRenderPipelineState(washPipeline)
            encoder.setFragmentBuffer(uniformBuffer, offset: 0, index: 0)
            encoder.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 3)
        }

        if !frame.strokes.isEmpty, let strokeBuffer = upload(frame.strokes, into: &slots[slotIndex].strokes) {
            encoder.setRenderPipelineState(strokePipeline)
            encoder.setVertexBuffer(uniformBuffer, offset: 0, index: 0)
            encoder.setVertexBuffer(strokeBuffer, offset: 0, index: 1)
            encoder.setFragmentBuffer(uniformBuffer, offset: 0, index: 0)
            encoder.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: SimplexMetalShaders.strokeSegments * 6, instanceCount: frame.strokes.count)
        }

        if !frame.freeQuanta.isEmpty, let freeBuffer = upload(frame.freeQuanta, into: &slots[slotIndex].freeQuanta) {
            encoder.setRenderPipelineState(quantumPipeline)
            encoder.setVertexBuffer(uniformBuffer, offset: 0, index: 0)
            encoder.setVertexBuffer(freeBuffer, offset: 0, index: 1)
            encoder.setFragmentBuffer(uniformBuffer, offset: 0, index: 0)
            encoder.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 6, instanceCount: frame.freeQuanta.count)
        }

        if !frame.bridges.isEmpty, let bridgeBuffer = upload(frame.bridges, into: &slots[slotIndex].bridges) {
            encoder.setRenderPipelineState(bridgePipeline)
            encoder.setVertexBuffer(uniformBuffer, offset: 0, index: 0)
            encoder.setVertexBuffer(bridgeBuffer, offset: 0, index: 1)
            encoder.setFragmentBuffer(uniformBuffer, offset: 0, index: 0)
            encoder.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: SimplexMetalShaders.bridgeSegments * 6, instanceCount: frame.bridges.count)
        }

        encoder.endEncoding()
        if !firstFrameSignaled {
            firstFrameSignaled = true
            #if targetEnvironment(simulator)
            // MTLDrawable.addPresentedHandler is unavailable on the iOS Simulator SDK.
            commandBuffer.addCompletedHandler { [weak host] _ in
                host?.dismissLaunchCurtain()
            }
            #else
            drawable.addPresentedHandler { [weak host] _ in
                host?.dismissLaunchCurtain()
            }
            // GPU completion can precede presentation. Keep the curtain until the
            // drawable is on screen, except if the command buffer itself failed.
            commandBuffer.addCompletedHandler { [weak host] buffer in
                if buffer.status == .error { host?.dismissLaunchCurtain() }
            }
            #endif
        }
        commandBuffer.present(drawable)
        commandBuffer.commit()
    }

    private func uploadUniforms(_ uniforms: inout SimplexUniforms, into slot: inout MTLBuffer?) -> MTLBuffer? {
        let length = MemoryLayout<SimplexUniforms>.stride
        var buffer = slot
        if buffer == nil || buffer!.length < length {
            buffer = device.makeBuffer(length: length, options: .storageModeShared)
        }
        guard let b = buffer else { return nil }
        slot = b
        withUnsafeBytes(of: &uniforms) { raw in
            if let base = raw.baseAddress { memcpy(b.contents(), base, min(length, raw.count)) }
        }
        return b
    }

    private func upload<T>(_ items: [T], into slot: inout MTLBuffer?) -> MTLBuffer? {
        guard !items.isEmpty else { return nil }
        let length = items.count * MemoryLayout<T>.stride
        var buffer = slot
        if buffer == nil || buffer!.length < length {
            buffer = device.makeBuffer(length: max(length, MemoryLayout<T>.stride), options: .storageModeShared)
        }
        guard let b = buffer else { return nil }
        slot = b
        items.withUnsafeBufferPointer { ptr in
            if let base = ptr.baseAddress { memcpy(b.contents(), base, length) }
        }
        return b
    }
}

#endif
