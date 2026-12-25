import Foundation
import AVFoundation
import CoreGraphics
import MediaPlayer
#if canImport(UIKit)
import UIKit
#endif
#if canImport(ImageIO)
import ImageIO
#endif

// Playback through the background, the lock screen, an interruption and a route change (owner, 2026-11-16: "podcasts and everything else
// should play in the background ... once you backgrounded the app and moved it back, you can't resume playing").
//
// WAYS THIS CAN FAIL (written before the code; each has a test in PlaybackContinuityTests unless it says "phone"):
//  B1 An interruption (a call, Siri, another app) stops the engine and the player; the bar still says "playing", so the next tap on
//     Play is a Pause and the one after finds no engine. The state must say paused, and say what was playing.
//  B2 An interruption ends WITHOUT the system's recommendation to resume (the person started other audio): the app must not take the
//     session back by itself; the session and the engine are re-established by the next Play.
//  B3 An interruption ends WITH the recommendation: the session is taken again, the engine is back, and what was playing plays on.
//  B4 Play after the background: the claim may be dead and the engine down with nothing said. Play asks for the session first
//     (`ensureReady`) and does not trust the remembered state.
//  B5 Headphones or the Bluetooth route go away: the radio pauses and stays paused (the platform convention), it does not move to the speaker.
//  B6 Return to the foreground with the radio meant to be playing but the engine down: the session is claimed again; when that fails the
//     bar says paused (never "playing" over silence).
//  B7 An interruption's memory of what was playing outlives the interruption and resumes something the reader paused: it is consumed
//     once, and cleared by the reader's own tap.
//  B8 (phone) The system suspends the process, a synthesizer or a model cannot run without the foreground: events record it.

/// What the system's notifications mean, as pure functions (the raw values are `AVAudioSession`'s).
public enum SessionNotices {
    /// `AVAudioSessionInterruptionOptionKey` carries `shouldResume` (1) when the system recommends going on.
    public static func shouldResume(optionsRaw: UInt?) -> Bool { ((optionsRaw ?? 0) & 1) != 0 }
    /// `AVAudioSessionRouteChangeReason.oldDeviceUnavailable` (2): headphones unplugged, a Bluetooth route lost.
    public static func routeLost(reasonRaw: UInt?) -> Bool { reasonRaw == 2 }
}

/// What was playing when an interruption began, and what to play again when it ends. Consumed once.
public struct InterruptionMemory: Equatable, Sendable {
    public private(set) var programme = false
    public private(set) var remote = false
    public private(set) var open = false
    public init() {}
    /// A second "began" before the end keeps the first memory (the first one saw the playing state; the second sees the pause).
    public mutating func began(programmePlaying: Bool, remotePlaying: Bool) {
        if !open { open = true; programme = programmePlaying; remote = remotePlaying; return }
        programme = programme || programmePlaying; remote = remote || remotePlaying
    }
    /// The system paused the remote player by itself (it may be before the interruption's own notice).
    public mutating func remoteSystemPaused() { remote = true }
    /// The end. With the system's recommendation what was playing plays again; without it nothing does. Either way the memory is gone.
    public mutating func ended(shouldResume: Bool) -> (programme: Bool, remote: Bool) {
        defer { self = InterruptionMemory() }
        return shouldResume ? (programme, remote) : (false, false)
    }
    /// The reader tapped Play or Pause, or the route was lost: the memory no longer says what they want.
    public mutating func forget() { self = InterruptionMemory() }
}

#if os(iOS)
/// Observes the system's notices that the session owner (Exact) does not hand on in detail, and the app's lifecycle, and logs each.
/// It sets nothing on the session: it reads, tells the coordinator, and tells the host.
public final class SessionWatcher: @unchecked Sendable {
    private var tokens: [NSObjectProtocol] = []
    private let log: EventLog
    private let describe: @Sendable () -> String
    public var onRecommendation: (@Sendable (Bool) -> Void)?
    public var onRouteLost: (@Sendable () -> Void)?
    /// "willResignActive", "didEnterBackground", "willEnterForeground", "didBecomeActive", "protectedDataWillBecomeUnavailable" ...
    public var onLifecycle: (@Sendable (String) -> Void)?

    public init(log: EventLog, describe: @escaping @Sendable () -> String) {
        self.log = log; self.describe = describe
        let nc = NotificationCenter.default
        func add(_ n: Notification.Name, _ f: @escaping @Sendable (Notification) -> Void) { tokens.append(nc.addObserver(forName: n, object: nil, queue: .main) { f($0) }) }
        for (name, label) in [(UIApplication.willResignActiveNotification, "willResignActive"), (UIApplication.didEnterBackgroundNotification, "didEnterBackground"),
                              (UIApplication.willEnterForegroundNotification, "willEnterForeground"), (UIApplication.didBecomeActiveNotification, "didBecomeActive"),
                              (UIApplication.protectedDataWillBecomeUnavailableNotification, "screenLocking"),
                              (UIApplication.protectedDataDidBecomeAvailableNotification, "screenUnlocked")] {
            add(name) { [weak self] _ in
                guard let self else { return }
                self.log.emit(.audioNotice(kind: "lifecycle", detail: "\(label); \(self.describe())"))
                self.onLifecycle?(label)
            }
        }
        // The system's own recommendation at the end of an interruption (iOS 27 and later: a resumption recommendation; before: the
        // interruption's options). Exact reads the same notices to tell its claims; this is where the recommendation itself is kept.
        if #available(iOS 27, *) {
            add(AVAudioSession.resumptionRecommendationNotification) { [weak self] n in
                let ctx = n.userInfo?[AVAudioSession.resumptionContextKey] as? AVAudioSession.ResumptionContext
                let go = ctx?.recommendation == .shouldResume
                self?.log.emit(.audioNotice(kind: "interruption-recommendation", detail: "shouldResume=\(go)"))
                self?.onRecommendation?(go)
            }
            add(AVAudioSession.didBecomeInactiveNotification) { [weak self] n in
                let ctx = n.userInfo?[AVAudioSession.deactivationContextKey] as? AVAudioSession.DeactivationContext
                self?.log.emit(.audioNotice(kind: "session-inactive", detail: "source=\(ctx.map { "\($0.source)" } ?? "unknown")"))
            }
        } else {
            add(AVAudioSession.interruptionNotification) { [weak self] n in
                guard let raw = n.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt, let type = AVAudioSession.InterruptionType(rawValue: raw) else { return }
                if type == .began { self?.log.emit(.audioNotice(kind: "interruption-began", detail: "reason=\(n.userInfo?[AVAudioSessionInterruptionReasonKey] as? UInt ?? 0)")); return }
                let go = SessionNotices.shouldResume(optionsRaw: n.userInfo?[AVAudioSessionInterruptionOptionKey] as? UInt)
                self?.log.emit(.audioNotice(kind: "interruption-recommendation", detail: "shouldResume=\(go)"))
                self?.onRecommendation?(go)
            }
        }
        add(AVAudioSession.routeChangeNotification) { [weak self] n in
            let raw = n.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt
            guard let self else { return }
            self.log.emit(.audioNotice(kind: "route-change", detail: "reason=\(raw ?? 0); \(self.describe())"))
            if SessionNotices.routeLost(reasonRaw: raw) { self.onRouteLost?() }
        }
        add(AVAudioSession.mediaServicesWereResetNotification) { [weak self] _ in self?.log.emit(.audioNotice(kind: "media-services-reset", detail: "")) }
    }
    deinit { for t in tokens { NotificationCenter.default.removeObserver(t) } }
}
#endif

/// Joins the session coordinator, the programme player and the queue's remote player: what an interruption, a lost route, a return to the
/// foreground and a press of Play do to all three. The decisions are in `InterruptionMemory` and the coordinator; this is the wiring.
@MainActor public final class PlaybackContinuity {
    private let runtime: LabRuntime
    private var memory = InterruptionMemory()
    #if os(iOS)
    private var watcher: SessionWatcher?
    #endif

    public init(runtime: LabRuntime) {
        self.runtime = runtime
        let coordinator = runtime.coordinator
        coordinator.onInterruption = { [weak self] began, go in Task { @MainActor in self?.interruption(began: began, shouldResume: go) } }
        #if os(iOS)
        let w = SessionWatcher(log: runtime.log, describe: { [weak coordinator] in coordinator?.describe() ?? "" })
        w.onRecommendation = { [weak coordinator] go in coordinator?.noteRecommendation(shouldResume: go) }
        w.onRouteLost = { [weak self] in Task { @MainActor in self?.routeLost() } }
        w.onLifecycle = { [weak self] name in Task { @MainActor in self?.lifecycle(name) } }
        watcher = w
        let modes = (Bundle.main.object(forInfoDictionaryKey: "UIBackgroundModes") as? [String]) ?? []
        runtime.log.emit(.audioNotice(kind: "background-modes", detail: modes.isEmpty ? "NONE declared: the system will suspend the app in the background" : modes.joined(separator: ",")))
        #endif
    }

    var programmePlaying: Bool { !runtime.player.userPaused }
    /// Audio of its own (a clip, an episode, a take) is what the deck is playing and nothing holds it.
    var remotePlaying: Bool { Deck.shared.current?.kind == "audio" && Deck.shared.why == .playing }

    /// The remote player says the system paused it.
    public func remoteSystemPaused() {
        memory.remoteSystemPaused()
        Deck.shared.systemPaused()
    }

    /// The reader's own tap on Play or Pause: what was remembered no longer says what they want.
    public func readerTapped() { memory.forget() }

    func interruption(began: Bool, shouldResume: Bool) {
        let deckActive = Deck.shared.current != nil
        if began {
            if deckActive {
                let why = Deck.shared.why
                let deckWasActive = why == .playing || why == .heldEngine
                // Deck is the single authority when it owns an item: never record duplicate memory or overwrite .pausedListener / .heldSession.
                memory.forget()
                if deckWasActive {
                    // Always pause spoken player too so userPaused never stays stale across remote/speech transitions or engineLost races.
                    runtime.player.pause(reason: "system interruption")
                    Deck.shared.systemPaused()
                }
                runtime.log.emit(.audioNotice(kind: "interruption", detail: "began; deckWasActive=\(deckWasActive) why=\(Deck.shared.why.rawValue)"))
                return
            }
            memory.began(programmePlaying: programmePlaying, remotePlaying: remotePlaying)
            if programmePlaying { runtime.player.pause(reason: "system interruption") }                       // B1: the state says what is true
            if remotePlaying { Deck.shared.systemPaused() }
            runtime.log.emit(.audioNotice(kind: "interruption", detail: "began; will resume programme=\(memory.programme) remote=\(memory.remote)"))
            return
        }
        if shouldResume { Task { @MainActor in await Deck.shared.systemMayResume() } }      // without the recommendation the listener's Play asks
        let again = memory.ended(shouldResume: shouldResume)
        runtime.log.emit(.audioNotice(kind: "interruption", detail: "ended; shouldResume=\(shouldResume) deckActive=\(deckActive) programme=\(again.programme) remote=\(again.remote)"))
        if !deckActive, again.programme { runtime.player.play() }
        if !deckActive, again.remote { Task { @MainActor in await Deck.shared.resumed() } }
    }

    func routeLost() {
        // The radio's own session change (voice on moves a Bluetooth headset from A2DP to the hands-free profile) removes the old route: that is
        // not the headset going away, and the radio does not pause for it.
        if runtime.coordinator.changedWithin(4) {
            print("AUTORADIO route change ignored: the radio's own session change ms_since_session_change=\(runtime.coordinator.msSinceSessionChange)")
            return
        }
        memory.forget()
        if Deck.shared.current != nil {
            let why = Deck.shared.why
            let deckWasActive = why == .playing || why == .heldEngine
            runtime.log.emit(.audioNotice(kind: "route-lost", detail: "pausing deck (wasActive=\(deckWasActive) why=\(why.rawValue))"))
            if deckWasActive {
                runtime.player.pause(reason: "route lost")
                Deck.shared.systemPaused(routeLost: true)
            }
            return
        }
        runtime.log.emit(.audioNotice(kind: "route-lost", detail: "pausing (programme playing \(programmePlaying), remote playing \(remotePlaying))"))
        if programmePlaying { runtime.player.pause(reason: "route lost") }        // the listener's Play ends this one, as the system's recommendation never comes
        if remotePlaying { Deck.shared.systemPaused(routeLost: true) }
    }

    func lifecycle(_ name: String) {
        switch name {
        case "didEnterBackground":
            runtime.coordinator.markSuspect("app in the background")
            runtime.coordinator.noteBackgrounded(true)                      // the fact now, in the order of the notices
            Task { await runtime.coordinator.applyBackgrounded() }          // voice on: the microphone is given up, the radio plays on
            Task { await SetupMicLease.releaseLive() }                       // a setup screen's microphone lease too (learning the voice)
        case "didBecomeActive":
            runtime.coordinator.noteBackgrounded(false)
            Task { @MainActor in
                await runtime.coordinator.applyBackgrounded()
                returnedToForeground()
            }
        default: break
        }
    }

    /// B6: back in front. A programme that should be playing and has no engine gets its session again; failing that, it says paused.
    /// A podcast or story the system paused (.pausedSystem) or listener paused (.pausedListener) is NEVER revived by opening the app.
    func returnedToForeground() {
        let rt = runtime
        if let cur = Deck.shared.current {
            let why = Deck.shared.why
            guard why == .playing || why == .heldEngine || why == .heldSession else { return }
            if why == .heldEngine || why == .heldSession {
                Task { @MainActor in await Deck.shared.systemMayResume() }
                return
            }
            guard cur.kind == "speech" else { return }
        } else {
            guard programmePlaying else { return }                  // a paused programme (the listener's, or an interruption that gave no go-ahead) is not revived by opening the app
        }
        if !rt.audio.needsRecovery { if rt.audio.programmeAudible { rt.coordinator.confirmHealthy() }; return }
        Task { @MainActor in
            let ok = await rt.ensureSessionReady(reason: "foreground")
            rt.log.emit(.audioNotice(kind: "foreground-recover", detail: ok ? "session and engine are back" : "could not recover; showing paused"))
            if !ok { rt.player.pause(reason: "foreground recovery failed") }
        }
    }
}


// MARK: The lock screen's and the Dynamic Island's picture
// Native because only the platform's Now Playing center (MPNowPlayingInfoCenter, MPMediaItemArtwork) can show it, and the app's own icon is in the app bundle. WHICH picture is shared code's
// (artwork.ts chooses an https address from what the phone already holds and hands it on the deck item); native never searches. It shows the app icon at once and swaps in the item's own
// picture when its address has been fetched, so the Dynamic Island is never blank.
// Failure list for lock screen / Dynamic Island artwork framing (tests in NowPlayingArtworkTests):
//  A11 non-square story/editorial artwork is matted aspect-fit (contain) on a square #141213 canvas so the Lock Screen and Dynamic Island show the whole photo uncropped; square artwork (podcast covers) is returned unchanged full-bleed.

/// An artwork address is used only when it is an https URL with a host (http, file and other schemes are refused: the app icon shows).
public enum NowPlayingArtworkAddress {
    public static let maxLength = 2048
    public static func url(_ s: String?) -> URL? {
        guard let t = s?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty, t.count <= maxLength,
              let u = URL(string: t), u.scheme?.lowercased() == "https", let h = u.host, !h.isEmpty else { return nil }
        return u
    }
}

/// Pure CoreGraphics framing for Now Playing artwork. The Lock Screen and Dynamic Island center-crop a non-square picture,
/// so non-square story/editorial photos are centered aspect-fit (contain) on a square canvas matte `#141213` (the whole
/// photo stays visible); artwork already square within 1 px (podcast cover art) is returned unchanged full-bleed.
/// Available on both macOS and iOS so the package tests pixel-verify it on the Mac.
public enum NowPlayingArtworkFraming {
    public static let maxCanvasSide = 1024
    public static let matteRed: CGFloat = CGFloat(0x14) / 255.0
    public static let matteGreen: CGFloat = CGFloat(0x12) / 255.0
    public static let matteBlue: CGFloat = CGFloat(0x13) / 255.0

    /// Square canvas side for an image, capped at `maxCanvasSide` (1024 px, 4 MiB RGBA): nil when either dimension is degenerate (non-positive).
    public static func canvasSide(width: Int, height: Int) -> Int? {
        guard width > 0, height > 0 else { return nil }
        return min(max(width, height), maxCanvasSide)
    }

    /// True when the image already fills the square Now Playing slot without meaningful cropping (within 1 px).
    public static func isSquare(width: Int, height: Int) -> Bool {
        guard width > 0, height > 0 else { return false }
        return abs(width - height) <= 1
    }

    /// Returns `image` unchanged when square (full-bleed); otherwise a square `min(max(width, height), maxCanvasSide)` CGImage with the whole
    /// image centered aspect-fit (contain) over the dark neutral matte. Degenerate dimensions or allocation failure fall back
    /// safely to the original image.
    public static func framed(_ image: CGImage) -> CGImage {
        let iw = image.width, ih = image.height
        guard let side = canvasSide(width: iw, height: ih), !isSquare(width: iw, height: ih) else { return image }
        let space = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB()
        let bitmapInfo = CGBitmapInfo(rawValue: CGBitmapInfo.byteOrder32Little.rawValue | CGImageAlphaInfo.premultipliedFirst.rawValue)
        guard let ctx = CGContext(data: nil, width: side, height: side, bitsPerComponent: 8, bytesPerRow: 0,
                                  space: space, bitmapInfo: bitmapInfo.rawValue) else { return image }
        let sidePixels = CGFloat(side)
        let matte = CGColor(colorSpace: space, components: [matteRed, matteGreen, matteBlue, 1])
            ?? CGColor(red: matteRed, green: matteGreen, blue: matteBlue, alpha: 1)
        ctx.setFillColor(matte)
        ctx.fill(CGRect(x: 0, y: 0, width: sidePixels, height: sidePixels))
        ctx.interpolationQuality = .high
        let scale = min(sidePixels / CGFloat(iw), sidePixels / CGFloat(ih))
        let dw = CGFloat(iw) * scale, dh = CGFloat(ih) * scale
        let rect = CGRect(x: (sidePixels - dw) / 2, y: (sidePixels - dh) / 2, width: dw, height: dh)
        ctx.draw(image, in: rect)
        return ctx.makeImage() ?? image
    }
}

/// A bounded in-memory cache of fetched pictures with one fetch per address in flight. `Value` is the platform picture (an `MPMediaItemArtwork`); a test uses a plain object.
/// A fetch that fails is remembered (bounded) so the once-a-second lock-screen publish does not ask again.
@MainActor public final class ArtworkLoader<Value: AnyObject> {
    nonisolated public static var countLimit: Int { 40 }
    nonisolated public static var totalCostLimit: Int { 24 * 1024 * 1024 }
    nonisolated public static var maxBytes: Int { 4 * 1024 * 1024 }
    private let cache = NSCache<NSString, Value>()
    private var waiting: [String: [@MainActor (String, Value) -> Void]] = [:]
    private var failed: [String] = []
    private let fetch: @Sendable (URL) async -> Data?
    private let decode: @MainActor (Data) -> Value?
    public var fetchesStarted = 0

    public init(fetch: @escaping @Sendable (URL) async -> Data?, decode: @escaping @MainActor (Data) -> Value?) {
        self.fetch = fetch; self.decode = decode
        cache.countLimit = Self.countLimit; cache.totalCostLimit = Self.totalCostLimit
    }

    public func cached(_ address: String) -> Value? { cache.object(forKey: address as NSString) }
    public func insert(_ value: Value, for address: String, cost: Int = 0) { cache.setObject(value, forKey: address as NSString, cost: cost) }
    public var inFlight: Int { waiting.count }

    /// The picture when it is held; else nil (the caller shows the app icon) and one fetch is started, whose end calls `onReady` on the main actor with the address it was for.
    /// The caller decides whether that address is still the one it wants: a late answer for a picture no longer wanted must change nothing.
    @discardableResult
    public func resolve(_ address: String?, onReady: @escaping @MainActor (String, Value) -> Void) -> Value? {
        guard let url = NowPlayingArtworkAddress.url(address) else { return nil }
        let key = url.absoluteString
        if let hit = cached(key) { return hit }
        if failed.contains(key) { return nil }
        if waiting[key] != nil { waiting[key]?.append(onReady); return nil }       // one fetch per address; every asker is told
        waiting[key] = [onReady]
        fetchesStarted += 1
        let get = fetch
        Task { @MainActor [weak self] in
            let data = await get(url)
            self?.finish(key, data)
        }
        return nil
    }

    private func finish(_ key: String, _ data: Data?) {
        let askers = waiting.removeValue(forKey: key) ?? []
        guard let data, data.count <= Self.maxBytes, let value = decode(data) else {
            failed.append(key); if failed.count > 64 { failed.removeFirst(failed.count - 64) }
            return
        }
        cache.setObject(value, forKey: key as NSString, cost: data.count)
        for ask in askers { ask(key, value) }
    }
}

/// The picture for Now Playing: the segment's own when it is held, else the app icon. Compiles everywhere; the pictures themselves exist where UIKit does (the phone).
@MainActor public enum NowPlayingArtwork {
    #if canImport(UIKit)
    private static var icon: MPMediaItemArtwork?
    private static var iconLoaded = false
    private static let session: URLSession = {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 8
        cfg.timeoutIntervalForResource = 12
        cfg.urlCache = nil
        cfg.httpMaximumConnectionsPerHost = 2
        return URLSession(configuration: cfg)
    }()
    private static let loader = ArtworkLoader<MPMediaItemArtwork>(
        fetch: { url in
            var req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 8)
            req.setValue("image/*", forHTTPHeaderField: "Accept")
            let cap = ArtworkLoader<MPMediaItemArtwork>.maxBytes
            guard let (bytes, resp) = try? await session.bytes(for: req),
                  let http = resp as? HTTPURLResponse, http.statusCode == 200 else { return nil }
            if resp.expectedContentLength > Int64(cap) { return nil }
            return try? await Self.readBounded(bytes, maxBytes: cap)
        },
        decode: { data in
            guard let cg = Self.decodeBoundedCGImage(data, maxPixelSize: 1024) else { return nil }
            return make(UIImage(cgImage: cg))
        })

    /// Square framing keeps Lock Screen / Dynamic Island artwork uncropped; square images pass through untouched and
    /// `boundsSize` is the framed square image's own size.
    private static func make(_ image: UIImage) -> MPMediaItemArtwork {
        let display = framedAspectFit(image)
        return MPMediaItemArtwork(boundsSize: display.size) { _ in display }
    }

    private static func framedAspectFit(_ image: UIImage) -> UIImage {
        guard let cg = image.cgImage, !NowPlayingArtworkFraming.isSquare(width: cg.width, height: cg.height) else { return image }
        let framed = NowPlayingArtworkFraming.framed(cg)
        guard framed !== cg else { return image }
        return UIImage(cgImage: framed, scale: image.scale, orientation: image.imageOrientation)
    }

    /// The app's icon, loaded once: the bundled `assets/appicon/default.png`, else the app's `AppIcon`, else the largest icon the Info.plist names.
    public static func defaultArtwork() -> MPMediaItemArtwork? {
        if iconLoaded { return icon }
        iconLoaded = true
        var image: UIImage?
        if let u = Bundle.main.url(forResource: "default", withExtension: "png", subdirectory: "assets/appicon"), let d = try? Data(contentsOf: u) { image = UIImage(data: d) }
        if image == nil { image = UIImage(named: "AppIcon") }
        if image == nil,
           let icons = Bundle.main.infoDictionary?["CFBundleIcons"] as? [String: Any], let primary = icons["CFBundlePrimaryIcon"] as? [String: Any],
           let files = primary["CFBundleIconFiles"] as? [String], let last = files.last { image = UIImage(named: last) }
        icon = image.map { make($0) }
        return icon
    }

    /// What Now Playing shows for `urlString` right now: the item's picture when it is cached, else the app icon. A miss starts one fetch whose end calls `onReady(address, artwork)`.
    public static func resolve(urlString: String?, onReady: @escaping @MainActor (String, MPMediaItemArtwork) -> Void) -> MPMediaItemArtwork? {
        loader.resolve(urlString, onReady: onReady) ?? defaultArtwork()
    }
    #else
    public static func defaultArtwork() -> MPMediaItemArtwork? { nil }
    public static func resolve(urlString: String?, onReady: @escaping @MainActor (String, MPMediaItemArtwork) -> Void) -> MPMediaItemArtwork? { nil }
    #endif

    /// Reads at most `maxBytes` from a byte stream; stops and returns nil the instant the stream exceeds the cap so a hostile/broken response is never buffered whole.
    public nonisolated static func readBounded<S: AsyncSequence>(_ stream: S, maxBytes: Int) async throws -> Data? where S.Element == UInt8 {
        var out = Data()
        for try await byte in stream {
            if out.count >= maxBytes { return nil }
            out.append(byte)
        }
        return out
    }

    #if canImport(ImageIO)
    /// Decodes compressed image data directly into a bounded thumbnail (`<= maxPixelSize` on its longest side) without first allocating a full uncompressed bitmap.
    public nonisolated static func decodeBoundedCGImage(_ data: Data, maxPixelSize: Int = 1024) -> CGImage? {
        let createOpts: [CFString: Any] = [kCGImageSourceShouldCache: false]
        guard let src = CGImageSourceCreateWithData(data as CFData, createOpts as CFDictionary) else { return nil }
        let thumbOpts: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixelSize,
            kCGImageSourceShouldCacheImmediately: true,
        ]
        return CGImageSourceCreateThumbnailAtIndex(src, 0, thumbOpts as CFDictionary)
    }
    #endif
}
