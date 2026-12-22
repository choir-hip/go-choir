// Platform-only reason: AVSampleBufferDisplayLayer, AVPictureInPictureController,
// AVPictureInPictureSampleBufferPlaybackDelegate, CMTimebase and Deck.swift's rendered audio clock are platform APIs
// shared Exact code cannot reach. All visual planning, privacy, theme palette, captions and item choice arrive from
// Exact (`mobile/AutoradioLab/pip-plan.ts`, `pip-bridge.ts`).
//
// THE AUDIO INVARIANT: the visual track is disposable. Losing, failing or closing PiP never stops, restarts or advances
// audio on Deck.swift. Only explicit user transport requests from the active PiP controls (`setPlaying`, bounded
// `skipByInterval`) route through the existing deck path; teardown, failure, suspension and delegate stop ignore them.
//
// Ways this can fail (tests in RadioPiPTests):
//  C1 unsupported host refuses start and touches nothing; a started track renders the first frame before `start`.
//  C2 stop/failure/user-close flush the surface, clear the plan/cache and never call the audio transport.
//  C3 item/generation/entry change flushes stale frames, invalidates AVKit playback state and re-renders immediately.
//  C4 a private plan clears decoded artwork/frames at once and renders only the generic Color Field slide.
//  C5 pause/interruption freezes the frame clock; play/seek re-anchors; timeRangeForPlayback returns a finite range
//     containing the current position when duration is known and the live range otherwise; skip is bounded and its
//     completion always runs (even when suppressed or cancelled).
//  C6 low power / fair+ heat stop decorative motion (no timer; change-only stills); serious heat/memory warning
//     degrades to 320x180 still and evicts artwork; critical heat or repeated renderer failure stops PiP cleanly with
//     audio untouched; rebuilding happens only on a fresh start.
//  C7 a fresh controller is inactive: no boot-time auto-resumer exists and no persistence is read or written.
import Foundation
import AVFoundation
import CoreMedia
#if os(iOS)
import UIKit
#endif
#if canImport(AVKit)
import AVKit
#endif

public struct RadioPiPState: Codable, Equatable, Sendable {
    public var supported = false
    public var active = false
    public var pending = false
    public var entry = ""
    public var generation = 0
    public var revision = 0
    public var privacy = ""
    public var degraded = false
    public var playing = false
    public var seconds = 0.0
    public var duration = 0.0
    public var error = ""
    public init() {}
}

public struct RadioPiPAudioObservation: Equatable, Sendable {
    public var item = ""
    public var kind = ""
    public var why = "empty"
    public var block = 0
    public var seconds = 0.0
    public var duration = 0.0
    public var playing = false
    public init() {}
    public var isEmpty: Bool { item.isEmpty }
}

public struct RadioPiPTransport {
    public var isPaused: @MainActor () -> Bool
    public var setPlaying: @MainActor (Bool) -> Void
    public var skip: @MainActor (Double) -> Void
    public init(isPaused: @escaping @MainActor () -> Bool, setPlaying: @escaping @MainActor (Bool) -> Void, skip: @escaping @MainActor (Double) -> Void) {
        self.isPaused = isPaused; self.setPlaying = setPlaying; self.skip = skip
    }
    public static let live = RadioPiPTransport(
        isPaused: { Deck.shared.why != .playing },
        setPlaying: { playing in
            if playing { Task { @MainActor in await Deck.shared.resumed() } } else { Deck.shared.listenerPaused() }
        },
        skip: { seconds in
            let clamped = max(-60, min(60, seconds))
            if abs(clamped) > 0 { Task { @MainActor in await Deck.shared.act("seekBy", value: clamped) } }
        })
}

@MainActor
public protocol RadioPiPSurface: AnyObject {
    var isActive: Bool { get }
    var failed: Bool { get }
    func enqueue(_ sampleBuffer: CMSampleBuffer)
    func flush()
    func setClock(mediaSeconds: Double, rate: Double, playing: Bool)
    func invalidatePlaybackState()
    func start()
    func stop()
}

#if canImport(AVKit)
/// The disposable AVKit surface: one sample-buffer display layer, one PiP controller, one content source.
@MainActor
final class RadioPiPAVKitSurface: NSObject, RadioPiPSurface, @preconcurrency AVPictureInPictureControllerDelegate, @preconcurrency AVPictureInPictureSampleBufferPlaybackDelegate {
    private var layer: AVSampleBufferDisplayLayer?
    private var controller: AVPictureInPictureController?
    private weak var owner: RadioPiPController?
    private var timebase: CMTimebase?
    #if os(iOS)
    private var hostView: UIView?
    #endif
    private var possibleObservation: NSKeyValueObservation?
    private var startTimeout: DispatchWorkItem?
    private var startPending = false
    private var stopped = false

    init?(owner: RadioPiPController) {
        guard AVPictureInPictureController.isPictureInPictureSupported() else { return nil }
        self.owner = owner
        super.init()
        let displayLayer = AVSampleBufferDisplayLayer()
        layer = displayLayer
        var tb: CMTimebase?
        if CMTimebaseCreateWithMasterClock(allocator: kCFAllocatorDefault, masterClock: CMClockGetHostTimeClock(), timebaseOut: &tb) == noErr, let tb {
            CMTimebaseSetTime(tb, time: .zero)
            CMTimebaseSetRate(tb, rate: 0)
            displayLayer.controlTimebase = tb
            timebase = tb
        }
        let source = AVPictureInPictureController.ContentSource(sampleBufferDisplayLayer: displayLayer, playbackDelegate: self)
        let c = AVPictureInPictureController(contentSource: source)
        c.delegate = self
        controller = c
    }

    var isActive: Bool { controller?.isPictureInPictureActive ?? false }
    var failed: Bool { layer?.status == .failed }

    func enqueue(_ sampleBuffer: CMSampleBuffer) {
        guard let layer else { return }
        if layer.status == .failed { layer.flush() }
        layer.enqueue(sampleBuffer)
    }
    func flush() { layer?.flush() }
    func setClock(mediaSeconds: Double, rate: Double, playing: Bool) {
        guard let tb = timebase else { return }
        CMTimebaseSetTime(tb, time: CMTime(seconds: max(0, mediaSeconds), preferredTimescale: 600))
        CMTimebaseSetRate(tb, rate: playing ? max(0.5, min(3, rate)) : 0)
    }
    func invalidatePlaybackState() { controller?.invalidatePlaybackState() }
    func start() {
        guard let c = controller, !stopped else { return }
        guard attachHostLayer() else {
            stop()
            owner?.surfaceDidFail(self, reason: "Picture in Picture needs a visible window to present in.")
            return
        }
        if c.isPictureInPicturePossible {
            requestStart()
            return
        }
        // AVKit reports possible only after the display layer is in the active window's hierarchy: observe it and
        // start once it turns true, with a bounded fallback that fails cleanly instead of calling a silent no-op.
        startPending = true
        possibleObservation = c.observe(\.isPictureInPicturePossible, options: [.new]) { [weak self] _, _ in
            Task { @MainActor [weak self] in
                guard let self, self.startPending, !self.stopped, self.controller?.isPictureInPicturePossible == true else { return }
                self.requestStart()
            }
        }
        let timeout = DispatchWorkItem { [weak self] in
            Task { @MainActor [weak self] in
                guard let self, self.startPending, !self.stopped else { return }
                guard self.controller?.isPictureInPicturePossible == true else {
                    self.stop()
                    self.owner?.surfaceDidFail(self, reason: "Picture in Picture is not available right now.")
                    return
                }
                self.requestStart()
            }
        }
        startTimeout = timeout
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.0, execute: timeout)
    }
    private func requestStart() {
        startPending = false
        possibleObservation?.invalidate(); possibleObservation = nil
        startTimeout?.cancel(); startTimeout = nil
        guard !stopped, let c = controller else { return }
        guard c.isPictureInPicturePossible else {
            stop()
            owner?.surfaceDidFail(self, reason: "Picture in Picture is not available right now.")
            return
        }
        c.startPictureInPicture()
    }
    func stop() {
        stopped = true
        startPending = false
        possibleObservation?.invalidate(); possibleObservation = nil
        startTimeout?.cancel(); startTimeout = nil
        let wasActive = controller?.isPictureInPictureActive == true
        controller?.delegate = nil
        if wasActive { controller?.stopPictureInPicture() }
        controller = nil
        timebase = nil
        layer?.flush()
        layer?.removeFromSuperlayer()
        layer = nil
        detachHostLayer()
    }

    // MARK: host layer attachment (a layer in no window cannot present PiP)

    private func attachHostLayer() -> Bool {
        #if os(iOS)
        if let existing = hostView {
            layer?.removeFromSuperlayer()
            existing.removeFromSuperview()
            hostView = nil
        }
        guard let window = Self.activeKeyWindow() else { return false }
        guard let layer else { return false }
        // A real 16:9 presentation frame, behind the app's own content (never seen): AVKit presents from a laid-out, visible layer.
        let view = UIView(frame: CGRect(x: 0, y: 0, width: 320, height: 180))
        view.backgroundColor = .clear
        view.isUserInteractionEnabled = false
        view.clipsToBounds = true
        view.layer.addSublayer(layer)
        window.insertSubview(view, at: 0)
        layer.frame = view.bounds
        window.layoutIfNeeded()
        hostView = view
        return true
        #else
        return true
        #endif
    }
    private func detachHostLayer() {
        #if os(iOS)
        layer?.removeFromSuperlayer()
        hostView?.removeFromSuperview()
        hostView = nil
        #endif
    }
    #if os(iOS)
    private static func activeKeyWindow() -> UIWindow? {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        if let key = scenes.flatMap({ $0.windows }).first(where: { $0.isKeyWindow }) { return key }
        return scenes.first?.windows.first
    }
    #endif

    // MARK: AVPictureInPictureControllerDelegate — teardown/failure never touches audio.

    func pictureInPictureControllerDidStartPictureInPicture(_ pictureInPictureController: AVPictureInPictureController) {
        owner?.surfaceDidStart(self)
    }
    func pictureInPictureController(_ pictureInPictureController: AVPictureInPictureController, failedToStartPictureInPictureWithError error: any Error) {
        stop()
        owner?.surfaceDidFail(self, reason: "Picture in Picture could not start.")
    }
    func pictureInPictureControllerWillStopPictureInPicture(_ pictureInPictureController: AVPictureInPictureController) {
        owner?.surfaceWillStop(self)
    }
    func pictureInPictureControllerDidStopPictureInPicture(_ pictureInPictureController: AVPictureInPictureController) {
        owner?.surfaceDidStop(self)
    }

    // MARK: AVPictureInPictureSampleBufferPlaybackDelegate — only explicit user transport requests reach Deck.

    func pictureInPictureController(_ pictureInPictureController: AVPictureInPictureController, setPlaying playing: Bool) {
        owner?.userRequestedPlaying(playing)
    }
    func pictureInPictureControllerTimeRangeForPlayback(_ pictureInPictureController: AVPictureInPictureController) -> CMTimeRange {
        owner?.playbackTimeRange() ?? .invalid
    }
    func pictureInPictureControllerIsPlaybackPaused(_ pictureInPictureController: AVPictureInPictureController) -> Bool {
        owner?.isPlaybackPaused() ?? true
    }
    func pictureInPictureController(_ pictureInPictureController: AVPictureInPictureController, skipByInterval skipInterval: CMTime, completion completionHandler: @escaping () -> Void) {
        owner?.userRequestedSkip(by: skipInterval.seconds, completion: completionHandler) ?? completionHandler()
    }
    func pictureInPictureController(_ pictureInPictureController: AVPictureInPictureController, didTransitionToRenderSize newRenderSize: CMVideoDimensions) {
        owner?.renderSizeChanged(width: Int(newRenderSize.width), height: Int(newRenderSize.height))
    }
}
#endif

@MainActor
public final class RadioPiPController {
    public static let shared = RadioPiPController()

    public private(set) var state = RadioPiPState()
    /// Pushed to the Exact host whenever a surface callback or start/stop mutates state (no pulse wait).
    public var onStateChange: (() -> Void)?
    public var emptyGraceSeconds: TimeInterval = 5.0
    public private(set) var plan: RadioPiPPlan?
    public private(set) var clock = RadioPiPFrameClock()
    public private(set) var framesEmitted = 0
    public private(set) var flushes = 0
    public private(set) var rendererFailures = 0
    public private(set) var lastRenderSize = (width: RadioPiPPressure.standardWidth, height: RadioPiPPressure.standardHeight)

    public let renderer = RadioPiPRenderer()
    public let artworkStore = RadioPiPArtworkStore()
    public var pacer = RadioPiPFramePacer(motionEnabled: false)
    public var transport: RadioPiPTransport = .live

    private var thermal: RadioPiPThermal = .nominal
    private var lowPowerMode = false
    private var memoryWarning = false
    private var isClosing = false
    private var surface: RadioPiPSurface?
    private var motionTimer: Timer?
    private var deferredPause: DispatchWorkItem?
    private let deferredPauseDelay: TimeInterval = 0.15
    private var emptySince: Double?
    private var emptyTimer: DispatchWorkItem?
    private var automaticTicking = true
    private var supportedProvider: () -> Bool
    private var surfaceFactory: (RadioPiPController) -> RadioPiPSurface?
    private var observationProvider: () -> RadioPiPAudioObservation
    var hostTime: () -> Double = RadioPiPController.hostNow

    public convenience init() {
        #if canImport(AVKit)
        self.init(supported: { AVPictureInPictureController.isPictureInPictureSupported() },
                  surfaceFactory: { RadioPiPAVKitSurface(owner: $0) })
        #else
        self.init(supported: { false }, surfaceFactory: { _ in nil })
        #endif
    }

    init(supported: @escaping () -> Bool,
         surfaceFactory: @escaping (RadioPiPController) -> RadioPiPSurface?,
         observation: (() -> RadioPiPAudioObservation)? = nil,
         automaticTicking: Bool = true) {
        self.supportedProvider = supported
        self.surfaceFactory = surfaceFactory
        self.observationProvider = observation ?? { RadioPiPController.deckObservation() }
        self.automaticTicking = automaticTicking
        self.state.supported = supported()
        self.thermal = RadioPiPPressure.currentThermal()
        self.lowPowerMode = RadioPiPPressure.isLowPowerMode
        configureNotifications()
    }

    deinit { motionTimer?.invalidate(); deferredPause?.cancel() }

    var isMotionTimerRunning: Bool { motionTimer != nil }

    public static func hostNow() -> Double { CMClockGetTime(CMClockGetHostTimeClock()).seconds }

    static func deckObservation() -> RadioPiPAudioObservation {
        let c = Deck.shared.clock()
        var o = RadioPiPAudioObservation()
        o.item = c.item; o.kind = c.kind; o.why = c.why.rawValue
        o.block = c.block; o.seconds = c.seconds; o.duration = c.duration; o.playing = c.playing
        return o
    }

    // MARK: public native names (AutoradioModule+PiP.swift)

    public func snapshot() -> RadioPiPState {
        state.supported = supportedProvider()
        if !state.active { state.playing = false; state.seconds = 0; state.duration = 0 }
        return state
    }

    /// Start the disposable visual track with the first rendered frame ready before AVKit is asked to present it.
    @discardableResult
    public func start(plan newPlan: RadioPiPPlan) -> RadioPiPState {
        guard supportedProvider() else {
            resetTrack(error: "Picture in Picture is not supported on this device.")
            state.supported = false
            return state
        }
        tearDownSurface()
        cancelEmptyStop()
        isClosing = false
        rendererFailures = 0
        memoryWarning = false
        thermal = RadioPiPPressure.currentThermal()
        lowPowerMode = RadioPiPPressure.isLowPowerMode
        artworkStore.clear()
        clock = RadioPiPFrameClock()
        let obs = observationProvider()
        let host = hostTime()
        clock.anchor(entryId: newPlan.entryId, generation: newPlan.generation,
                     mediaSeconds: newPlan.playing ? (obs.item == newPlan.entryId ? obs.seconds : newPlan.seconds) : newPlan.seconds,
                     hostSeconds: host, rate: 1, playing: newPlan.playing,
                     duration: newPlan.duration > 0 ? newPlan.duration : obs.duration)
        plan = newPlan
        state = RadioPiPState()
        state.supported = true
        state.active = false
        state.pending = true
        state.entry = newPlan.entryId
        state.generation = newPlan.generation
        state.revision = newPlan.revision
        state.privacy = newPlan.privacy
        state.playing = newPlan.playing
        state.seconds = clock.mediaTime(atHost: host)
        state.duration = newPlan.duration > 0 ? newPlan.duration : obs.duration
        applyPressure(resetRendererFailure: false)
        guard RadioPiPPressure.mode(thermal: thermal, lowPowerMode: lowPowerMode, memoryWarning: memoryWarning, rendererFailures: rendererFailures) != .stopped else {
            resetTrack(error: "")
            return state
        }
        guard let s = surfaceFactory(self) else {
            resetTrack(error: "the visual surface could not be created.")
            return state
        }
        surface = s
        isClosing = false
        configureArtwork(for: newPlan)
        previewArtworkForPlan(newPlan)
        guard emitFrame(changed: true, host: host) else {
            rendererFailures += 1
            if rendererFailures >= RadioPiPPressure.maxRendererFailures { resetTrack(error: "the visual renderer failed.") }
            else { state.pending = false; state.error = "the visual renderer failed."; tearDownSurface(); notifyStateChange() }
            return state
        }
        s.setClock(mediaSeconds: clock.mediaTime(atHost: host), rate: 1, playing: newPlan.playing)
        s.invalidatePlaybackState()
        s.start()
        updateMotionTimer()
        notifyStateChange()
        return state
    }

    /// Reconcile the active or pending track with the current plan; stale generations are flushed and private plans cleared at once.
    @discardableResult
    public func update(plan newPlan: RadioPiPPlan) -> RadioPiPState {
        guard (state.active || state.pending), let s = surface, !isClosing else { return state }
        let old = plan
        let entryChanged = old?.entryId != newPlan.entryId
        let generationChanged = old?.generation != newPlan.generation
        let becamePrivate = newPlan.isPrivate || newPlan.privacy == "private"
        let wasPrivate = old?.isPrivate == true
        let contentChanged = old != newPlan
        let host = hostTime()
        let obs = observationProvider()
        if !Self.deckIsEmpty(obs) {
            cancelEmptyStop()
        } else if state.active && newPlan.entryId.isEmpty && emptySince == nil {
            emptySince = host
            scheduleEmptyStop(after: emptyGraceSeconds)
        }
        let activeItem = obs.isEmpty ? newPlan.entryId : obs.item
        let deckItemChanged = !obs.isEmpty && activeItem != newPlan.entryId
        let identityChanged = entryChanged || generationChanged || becamePrivate || deckItemChanged
        if identityChanged {
            s.flush()
            flushes += 1
            artworkStore.clear()
            let media = (newPlan.playing && obs.item == newPlan.entryId) ? obs.seconds : newPlan.seconds
            clock.anchor(entryId: newPlan.entryId, generation: newPlan.generation, mediaSeconds: media, hostSeconds: host,
                         rate: 1, playing: newPlan.playing,
                         duration: newPlan.duration > 0 ? newPlan.duration : obs.duration)
            s.invalidatePlaybackState()
        } else if let old, old.privacy == "private", !becamePrivate { artworkStore.clear() }
        if old?.playing != newPlan.playing && !identityChanged {
            if newPlan.playing {
                clock.resume(mediaSeconds: clock.mediaTime(atHost: host), atHost: host, rate: 1, playing: true)
            } else if obs.item == newPlan.entryId {
                clock.seek(to: obs.seconds, atHost: host, playing: false)
            } else {
                clock.seek(to: newPlan.seconds, atHost: host, playing: false)
            }
            s.invalidatePlaybackState()
            updateMotionTimer()
        }
        let targetSeconds = newPlan.playing && obs.item == newPlan.entryId ? obs.seconds : newPlan.seconds
        if !identityChanged && abs(targetSeconds - clock.mediaTime(atHost: host)) > 1.5 {
            clock.seek(to: targetSeconds, atHost: host, playing: newPlan.playing)
            s.flush()
            flushes += 1
            artworkStore.clear()
            s.invalidatePlaybackState()
        }
        plan = newPlan
        state.entry = newPlan.entryId
        state.generation = newPlan.generation
        state.revision = newPlan.revision
        state.privacy = newPlan.privacy
        state.playing = newPlan.playing
        state.duration = newPlan.duration > 0 ? newPlan.duration : obs.duration
        state.seconds = clock.mediaTime(atHost: host)
        applyPressure(resetRendererFailure: false)
        guard state.active || state.pending else { return state }
        if becamePrivate != wasPrivate || entryChanged { s.invalidatePlaybackState() }
        configureArtwork(for: newPlan)
        if contentChanged || entryChanged || generationChanged || becamePrivate || deckItemChanged {
            _ = emitFrame(changed: true, host: host)
        }
        s.setClock(mediaSeconds: clock.mediaTime(atHost: host), rate: 1, playing: newPlan.playing)
        updateMotionTimer()
        return state
    }

    /// Close the visual track cleanly. Audio is never touched.
    @discardableResult
    public func stop() -> RadioPiPState {
        cancelDeferredPause()
        cancelEmptyStop()
        isClosing = true
        if let s = surface {
            surface = nil
            s.stop()
            s.flush()
            flushes += 1
        }
        artworkStore.clear()
        plan = nil
        clock = RadioPiPFrameClock()
        pacer = RadioPiPFramePacer(motionEnabled: false)
        let supported = supportedProvider()
        state = RadioPiPState()
        state.supported = supported
        state.active = false
        state.pending = false
        updateMotionTimer()
        isClosing = false
        notifyStateChange()
        return state
    }

    // MARK: audio bridge (user transport only; teardown never calls this)

    public func isPlaybackPaused() -> Bool {
        if let plan, !plan.playing { return true }
        return !observationProvider().playing
    }

    /// AVKit asks before it reports PiP possible, so a pending track answers too: `.invalid` means "no content" and the start never happens.
    public func playbackTimeRange() -> CMTimeRange {
        guard state.active || state.pending else { return .invalid }
        let host = hostTime()
        let obs = observationProvider()
        let position = max(0, clock.mediaTime(atHost: host))
        let planned = plan?.duration ?? 0
        let duration = max(planned, plan?.playing == true ? obs.duration : 0)
        guard duration.isFinite, duration > 0 else {
            return CMTimeRange(start: .zero, duration: .positiveInfinity)       // live/indefinite: no unsupported seeking
        }
        let d = max(duration, position + 0.05)
        return CMTimeRange(start: .zero, duration: CMTime(seconds: d, preferredTimescale: 600))
    }

    /// AVKit's user request to play or pause. Ignored during teardown/failure so closing PiP never changes audio.
    /// A pause is deferred past the PiP close gesture: AVKit can deliver `setPlaying(false)` just before
    /// `willStopPictureInPicture` when the user taps the close button, and closing PiP must never pause audio.
    public func userRequestedPlaying(_ playing: Bool) {
        guard !isClosing, state.active, surface != nil else { return }
        let currentlyPlaying = observationProvider().playing
        if playing {
            cancelDeferredPause()
            guard !currentlyPlaying else { surface?.invalidatePlaybackState(); return }
            transport.setPlaying(true)
            surface?.invalidatePlaybackState()
            return
        }
        guard currentlyPlaying else { cancelDeferredPause(); surface?.invalidatePlaybackState(); return }
        scheduleDeferredPause()
        surface?.invalidatePlaybackState()
    }

    private func scheduleDeferredPause() {
        cancelDeferredPause()
        let item = DispatchWorkItem { [weak self] in
            Task { @MainActor [weak self] in
                guard let self, !self.isClosing, self.state.active, self.surface != nil else { return }
                self.deferredPause = nil
                self.transport.setPlaying(false)
                self.surface?.invalidatePlaybackState()
            }
        }
        deferredPause = item
        DispatchQueue.main.asyncAfter(deadline: .now() + deferredPauseDelay, execute: item)
    }

    private func cancelDeferredPause() {
        deferredPause?.cancel()
        deferredPause = nil
    }

    /// AVKit's user skip request, bounded to ±60 s and suppressed for live/unknown duration. Completion always runs once.
    public func userRequestedSkip(by interval: Double, completion: @escaping () -> Void) {
        guard !isClosing, state.active, surface != nil else { completion(); return }
        let host = hostTime()
        let known = playbackTimeRange()
        let knownSeconds = known.duration.seconds
        guard known.duration.isNumeric, knownSeconds.isFinite, knownSeconds > 0 else { completion(); return }
        let now = clock.mediaTime(atHost: host)
        let target = max(0, min(knownSeconds, now + max(-60, min(60, interval.isFinite ? interval : 0))))
        let delta = target - now
        guard abs(delta) > 0.05 else { completion(); return }
        clock.seek(to: target, atHost: host, playing: observationProvider().playing)
        transport.skip(delta)
        surface?.invalidatePlaybackState()
        completion()
    }

    // MARK: surface callbacks (never audio)

    func surfaceDidStart(_ s: RadioPiPSurface) {
        guard surface === s, !isClosing, !s.failed else { return }
        cancelEmptyStop()
        state.pending = false
        state.active = true
        updateMotionTimer()
        notifyStateChange()
    }
    func surfaceWillStop(_ s: RadioPiPSurface) {
        guard surface === s else { return }
        cancelDeferredPause()
        isClosing = true
    }
    func surfaceDidStop(_ s: RadioPiPSurface) {
        guard surface === s else { return }
        cancelDeferredPause()
        cancelEmptyStop()
        // User closed PiP: dispose the visual track and keep audio exactly as it is.
        finishClosedTrack(error: "")
    }
    func surfaceDidFail(_ s: RadioPiPSurface, reason: String) {
        guard surface === s else { return }
        cancelDeferredPause()
        cancelEmptyStop()
        rendererFailures += 1
        // Deactivate before updating the timer: the 6 Hz timer must stop when the surface fails.
        state.active = false
        state.pending = false
        flushAndClearForFailure()
        let message = reason.isEmpty ? "the visual track failed." : reason
        if rendererFailures >= RadioPiPPressure.maxRendererFailures {
            finishClosedTrack(error: message)
        } else {
            // Failed surface is disposable: stop it and drop its host view/KVO/controller so nothing leaks.
            tearDownSurface()
            state.error = message
            notifyStateChange()
        }
    }
    private func notifyStateChange() {
        onStateChange?()
    }
    func renderSizeChanged(width: Int, height: Int) {
        guard state.active, width > 0, height > 0 else { return }
        lastRenderSize = (width, height)
    }

    // MARK: pressure / memory / thermal

    public func handlePressure(thermal newThermal: RadioPiPThermal, lowPowerMode: Bool, memoryWarning: Bool) {
        thermal = newThermal
        self.lowPowerMode = lowPowerMode
        if memoryWarning { self.memoryWarning = true }
        applyPressure(resetRendererFailure: false)
    }

    private func applyPressure(resetRendererFailure: Bool) {
        let mode = RadioPiPPressure.mode(thermal: thermal, lowPowerMode: lowPowerMode, memoryWarning: memoryWarning, rendererFailures: rendererFailures)
        state.degraded = mode == .degraded
        if mode == .stopped {
            if state.active || surface != nil { stop() }
            return
        }
        let motion = RadioPiPPressure.motionAllowed(thermal: thermal, lowPowerMode: lowPowerMode, mode: mode)
        pacer.motionEnabled = motion
        if mode == .degraded || memoryWarning {
            artworkStore.clear()
        }
        if state.active {
            updateMotionTimer()
            if mode == .degraded || !motion {
                // Emit one still at the reduced resolution (changed=true) and then only on change.
                let host = hostTime()
                _ = emitFrame(changed: true, host: host)
            }
        }
    }

    // MARK: rendering loop

    /// One frame decision. Tests call this directly; the live timer calls it at most 6 times a second.
    /// Also reconciles the frame clock with Deck.swift's actual playback clock: buffering, interruption or pause
    /// freezes it even while shared Exact code is suspended; resuming re-anchors from the rendered position.
    public func tick(atHost host: Double) {
        guard state.active, let s = surface, let plan, !isClosing else { return }
        let obs = observationProvider()
        if Self.deckIsEmpty(obs) {
            handleTransientEmptyDeck(obs, surface: s, host: host)
            return
        }
        cancelEmptyStop()
        if obs.item != plan.entryId {
            // Deck moved on while Exact has not sent the new plan yet: never show the old item's frame/artwork.
            s.flush()
            flushes += 1
            artworkStore.clear()
            clock.invalidate(generation: plan.generation + 1, entryId: obs.item)
            clock.anchor(entryId: obs.item, generation: plan.generation + 1, mediaSeconds: obs.seconds, hostSeconds: host,
                         rate: 1, playing: obs.playing, duration: obs.duration)
            var neutral = RadioPiPPlan()
            neutral.entryId = obs.item
            neutral.generation = plan.generation + 1
            neutral.privacy = "public"
            neutral.title = ""
            neutral.paper = plan.paper; neutral.paper2 = plan.paper2; neutral.ink = plan.ink; neutral.accent = plan.accent; neutral.glow = plan.glow
            self.plan = neutral
            state.entry = obs.item
            state.privacy = "public"
            state.playing = obs.playing
            _ = emitFrame(changed: true, host: host)
            s.setClock(mediaSeconds: clock.mediaTime(atHost: host), rate: 1, playing: obs.playing)
            updateMotionTimer()
            s.invalidatePlaybackState()
            return
        }
        if s.failed {
            rendererFailures += 1
            if rendererFailures >= RadioPiPPressure.maxRendererFailures { finishClosedTrack(error: "the visual track failed.") }
            return
        }
        if obs.playing != !clock.anchor.paused {
            if obs.playing {
                clock.resume(mediaSeconds: obs.seconds, atHost: host, rate: 1, playing: true)
            } else {
                clock.seek(to: obs.item == plan.entryId ? obs.seconds : clock.mediaTime(atHost: host), atHost: host, playing: false)
            }
            state.playing = obs.playing
            s.setClock(mediaSeconds: clock.mediaTime(atHost: host), rate: 1, playing: obs.playing)
            s.invalidatePlaybackState()
        }
        if obs.seconds >= 0, clock.anchor.entryId == obs.item {
            clock.observe(mediaSeconds: obs.seconds, atHost: host)
        }
        state.seconds = clock.mediaTime(atHost: host)
        state.duration = plan.duration > 0 ? plan.duration : obs.duration
        state.playing = obs.playing
        updateMotionTimer()
        guard state.playing else { return }
        guard pacer.due(atHost: host, changed: false) else { return }
        _ = emitFrame(changed: false, host: host)
    }

    private static func deckIsEmpty(_ obs: RadioPiPAudioObservation) -> Bool {
        obs.isEmpty || obs.why == "empty" || obs.why == "stopped"
    }

    /// Between deck items `current` is briefly nil/empty: keep PiP on a neutral continuity slide for a grace
    /// window instead of closing the visual track, then stop cleanly if the deck stays empty past it.
    private func handleTransientEmptyDeck(_ obs: RadioPiPAudioObservation, surface s: RadioPiPSurface, host: Double) {
        if emptySince == nil {
            emptySince = host
            scheduleEmptyStop(after: emptyGraceSeconds)
        }
        if host - (emptySince ?? host) >= emptyGraceSeconds {
            cancelEmptyStop()
            _ = stop()
            return
        }
        guard let current = plan else { return }
        if current.entryId == "" && current.title == "" && current.caption.isEmpty && !state.playing { return }
        s.flush()
        flushes += 1
        artworkStore.clear()
        if !clock.anchor.paused { clock.freeze(atHost: host) }
        var neutral = RadioPiPPlan()
        neutral.entryId = ""
        neutral.generation = current.generation + 1
        neutral.revision = current.revision
        neutral.privacy = "public"
        neutral.title = ""
        neutral.caption = ""
        neutral.paper = current.paper; neutral.paper2 = current.paper2; neutral.ink = current.ink
        neutral.accent = current.accent; neutral.glow = current.glow
        neutral.playing = false
        neutral.seconds = clock.mediaTime(atHost: host)
        neutral.duration = current.duration
        plan = neutral
        state.entry = ""
        state.generation = neutral.generation
        state.privacy = "public"
        state.playing = false
        state.seconds = neutral.seconds
        updateMotionTimer()
        _ = emitFrame(changed: true, host: host)
        s.setClock(mediaSeconds: clock.mediaTime(atHost: host), rate: 1, playing: false)
        s.invalidatePlaybackState()
    }

    private func scheduleEmptyStop(after delay: TimeInterval) {
        emptyTimer?.cancel()
        let item = DispatchWorkItem { [weak self] in
            Task { @MainActor [weak self] in
                guard let self, self.emptySince != nil, self.state.active, !self.isClosing else { return }
                self.emptyTimer = nil
                _ = self.stop()
            }
        }
        emptyTimer = item
        DispatchQueue.main.asyncAfter(deadline: .now() + max(0, delay), execute: item)
    }

    private func cancelEmptyStop() {
        emptySince = nil
        emptyTimer?.cancel()
        emptyTimer = nil
    }

    private func emitFrame(changed: Bool, host: Double) -> Bool {
        guard let plan, let s = surface else { return false }
        let mode = RadioPiPPressure.mode(thermal: thermal, lowPowerMode: lowPowerMode, memoryWarning: memoryWarning, rendererFailures: rendererFailures)
        guard mode != .stopped else { return false }
        let motion = RadioPiPPressure.motionAllowed(thermal: thermal, lowPowerMode: lowPowerMode, mode: mode)
        let phase = (!changed && motion && plan.playing) ? clock.mediaTime(atHost: host) : 0
        let art = plan.isPrivate ? nil : artworkStore.image(for: plan)
        guard let buffer = renderer.render(plan: plan, artwork: art, motionPhase: phase, degraded: mode == .degraded) else {
            rendererFailures += 1
            if rendererFailures >= RadioPiPPressure.maxRendererFailures { finishClosedTrack(error: "the visual renderer failed.") }
            return false
        }
        lastRenderSize = (width: CVPixelBufferGetWidth(buffer), height: CVPixelBufferGetHeight(buffer))
        let pts = CMTime(seconds: max(0, clock.mediaTime(atHost: host)), preferredTimescale: 600)
        guard let sb = renderer.sampleBuffer(from: buffer, presentationTime: pts) else {
            rendererFailures += 1
            if rendererFailures >= RadioPiPPressure.maxRendererFailures { finishClosedTrack(error: "the visual renderer failed.") }
            return false
        }
        s.enqueue(sb)
        framesEmitted += 1
        return true
    }

    private func configureArtwork(for plan: RadioPiPPlan) {
        artworkStore.onReady = { [weak self] _, _ in
            Task { @MainActor [weak self] in
                guard let self, self.state.active, let current = self.plan, current.entryId == plan.entryId, !current.isPrivate else { return }
                _ = self.emitFrame(changed: true, host: self.hostTime())
            }
        }
        guard !plan.isPrivate else { artworkStore.clear(); return }
        if RadioPiPPressure.mode(thermal: thermal, lowPowerMode: lowPowerMode, memoryWarning: memoryWarning, rendererFailures: rendererFailures) == .degraded { return }
        artworkStore.update(plan: plan)
    }
    /// Start the bounded fetch after the first frame is shown, so network never delays first presentation.
    private func previewArtworkForPlan(_ plan: RadioPiPPlan) {
        guard !plan.isPrivate else { return }
        artworkStore.update(plan: plan)
    }

    // MARK: timer (no timer when inactive, paused, degraded or Low Power)

    private func updateMotionTimer() {
        let mode = RadioPiPPressure.mode(thermal: thermal, lowPowerMode: lowPowerMode, memoryWarning: memoryWarning, rendererFailures: rendererFailures)
        // No timer when inactive, degraded, under Low Power Mode, or under fair/serious heat. While active and
        // nominal the timer also reconciles the frame clock with Deck's pause/interruption/resume (still no frames
        // are drawn unless playing and a pacer slot is due).
        let keepAlive = state.active && mode == .standard && thermal == .nominal && !lowPowerMode
        if keepAlive && automaticTicking {
            if motionTimer == nil {
                let interval = 1.0 / RadioPiPFramePacer.maxAnimatedFPS
                let timer = Timer(timeInterval: interval, repeats: true) { [weak self] _ in
                    Task { @MainActor [weak self] in self?.tick(atHost: RadioPiPController.hostNow()) }
                }
                RunLoop.main.add(timer, forMode: .common)
                motionTimer = timer
            }
        } else {
            motionTimer?.invalidate()
            motionTimer = nil
        }
        pacer.motionEnabled = state.playing && RadioPiPPressure.motionAllowed(thermal: thermal, lowPowerMode: lowPowerMode, mode: mode)
    }

    // MARK: teardown helpers

    private func finishClosedTrack(error: String) {
        cancelDeferredPause()
        cancelEmptyStop()
        isClosing = true
        let s = surface
        surface = nil
        s?.stop()
        s?.flush()
        flushes += 1
        artworkStore.clear()
        plan = nil
        clock = RadioPiPFrameClock()
        pacer = RadioPiPFramePacer(motionEnabled: false)
        let supported = supportedProvider()
        state = RadioPiPState()
        state.supported = supported
        state.active = false
        state.pending = false
        state.error = error
        updateMotionTimer()
        isClosing = false
        notifyStateChange()
    }

    private func flushAndClearForFailure() {
        if let s = surface { s.flush(); flushes += 1 }
        artworkStore.clear()
        updateMotionTimer()
    }

    private func resetTrack(error: String) {
        cancelDeferredPause()
        cancelEmptyStop()
        tearDownSurface()
        artworkStore.clear()
        plan = nil
        clock = RadioPiPFrameClock()
        state = RadioPiPState()
        state.supported = supportedProvider()
        state.active = false
        state.pending = false
        state.error = error
        notifyStateChange()
    }

    private func tearDownSurface() {
        cancelDeferredPause()
        cancelEmptyStop()
        motionTimer?.invalidate(); motionTimer = nil
        if let s = surface { surface = nil; s.stop(); s.flush(); flushes += 1 }
    }

    private func configureNotifications() {
        #if os(iOS)
        NotificationCenter.default.addObserver(forName: UIApplication.didReceiveMemoryWarningNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.handlePressure(thermal: RadioPiPPressure.currentThermal(), lowPowerMode: RadioPiPPressure.isLowPowerMode, memoryWarning: true)
            }
        }
        #endif
        NotificationCenter.default.addObserver(forName: ProcessInfo.thermalStateDidChangeNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.handlePressure(thermal: RadioPiPPressure.currentThermal(), lowPowerMode: RadioPiPPressure.isLowPowerMode, memoryWarning: self.memoryWarning)
            }
        }
        #if os(iOS)
        NotificationCenter.default.addObserver(forName: NSNotification.Name("NSProcessInfoPowerStateDidChange"), object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                self.handlePressure(thermal: RadioPiPPressure.currentThermal(), lowPowerMode: RadioPiPPressure.isLowPowerMode, memoryWarning: self.memoryWarning)
            }
        }
        #endif
    }
}
