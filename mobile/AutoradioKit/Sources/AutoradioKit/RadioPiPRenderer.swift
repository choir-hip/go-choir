// Platform-only reason: CoreGraphics/CoreText/CoreVideo rasterization into pooled IOSurface-backed CVPixelBuffers,
// ImageIO bounded artwork decode and CMSampleBuffer wrapping are platform APIs that shared Exact code cannot carry.
// Every decision shown (title, subtitle, credit, two-line caption, privacy, palette hexes) arrives from Exact
// (`mobile/AutoradioLab/pip-plan.ts`) as plain values; this file has no app logic and never touches audio or storage.
//
// Ways this can fail (tests in RadioPiPTests):
//  R1 a plan renders a 640x360 BGRA IOSurface-backed CVPixelBuffer; serious thermal/memory pressure uses 320x180.
//  R2 private plans never draw artwork; only the generic Color Field typographic slide.
//  R3 invalid or unreadable palette hexes fall back to Rothko Triad; ink/paper contrast is never low.
//  R4 a changed frame becomes a timestamped CMSampleBuffer; timestamps are preserved.
//  R5 artwork fetch is https-public only, bounded (4 MiB), single current-entry cache, off-main-thread and cancellable.
//  R6 the frame clock advances at the effective rate, freezes on pause/stall, re-anchors on seek/generation change,
//     clamps to duration, corrects drift only past tolerance, and motion emits at most 6 fps (none under degrade).
//  R7 artwork is drawn aspect-fit (uncropped, contain), centered over the Color Field ground: non-square portrait and
//     panoramic stills keep all four edges and corners inside the frame instead of being cropped out.
import Foundation
import CoreGraphics
import CoreMedia
import CoreText
import CoreVideo
import ImageIO
#if canImport(Darwin)
import Darwin
#elseif canImport(Glibc)
import Glibc
#endif

public struct RadioPiPPlan: Codable, Equatable, Sendable {
    public var entryId = ""
    public var generation = 0
    public var revision = 0
    public var title = ""
    public var subtitle = ""
    public var kind = ""
    public var artworkUrl = ""
    public var artworkAlt = ""
    public var artworkCredit = ""
    public var caption = ""
    public var privacy = "public"
    public var paper = "#3A070B"
    public var paper2 = "#560D13"
    public var ink = "#F4ECE2"
    public var accent = "#27B2AA"
    public var glow = "#DFAC54"
    public var playing = false
    public var seconds = 0.0
    public var duration = 0.0

    public init() {}

    public init?(args raw: [String: Any]?) {
        guard let raw else { return nil }
        func str(_ k: String) -> String { raw[k] as? String ?? "" }
        func int(_ k: String) -> Int { (raw[k] as? NSNumber)?.intValue ?? (raw[k] as? Int) ?? 0 }
        func dbl(_ k: String) -> Double { (raw[k] as? NSNumber)?.doubleValue ?? (raw[k] as? Double) ?? 0 }
        func bool(_ k: String) -> Bool { (raw[k] as? NSNumber)?.boolValue ?? (raw[k] as? Bool) ?? false }
        entryId = str("entryId")
        generation = max(0, int("generation"))
        revision = max(0, int("revision"))
        title = str("title")
        subtitle = str("subtitle")
        kind = str("kind")
        artworkUrl = str("artworkUrl")
        artworkAlt = str("artworkAlt")
        artworkCredit = str("artworkCredit")
        caption = str("caption")
        privacy = str("privacy") == "private" ? "private" : "public"
        paper = str("paper"); paper2 = str("paper2"); ink = str("ink"); accent = str("accent"); glow = str("glow")
        playing = bool("playing")
        seconds = max(0, dbl("seconds"))
        duration = max(0, dbl("duration"))
    }

    public var isPrivate: Bool { privacy == "private" || ["mail", "notebook", "imported", "document"].contains(kind.lowercased()) }
    public var captionLines: [String] {
        guard !isPrivate else { return [] }
        return caption.split(separator: "\n", omittingEmptySubsequences: true).prefix(2).map { String($0) }
    }
    public var displayTitle: String {
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        if isPrivate {
            // Only the generic titles shared code emits for private segments may frame a private slide.
            let allowed: Set<String> = ["Mail", "Notebook", "Document", "Take", "Podcast", "Story", "Answer", "Result", "Autoradio"]
            return allowed.contains(t) ? t : "Autoradio"
        }
        return t.isEmpty ? "Autoradio" : t
    }
    public var displaySubtitle: String { isPrivate ? "" : subtitle }
    public var displayCredit: String { isPrivate ? "" : artworkCredit }
    public var displayArtworkURL: String { isPrivate ? "" : artworkUrl }
}

public struct RadioPiPRGBA: Equatable, Sendable {
    public let r: CGFloat, g: CGFloat, b: CGFloat, a: CGFloat
    public init(r: CGFloat, g: CGFloat, b: CGFloat, a: CGFloat = 1) { self.r = r; self.g = g; self.b = b; self.a = a }
    public func withAlpha(_ alpha: CGFloat) -> RadioPiPRGBA { RadioPiPRGBA(r: r, g: g, b: b, a: alpha) }
    public var cgColor: CGColor { CGColor(red: r, green: g, blue: b, alpha: a) }
    public func luminance() -> CGFloat {
        func lin(_ c: CGFloat) -> CGFloat { c <= 0.03928 ? c / 12.92 : pow((c + 0.055) / 1.055, 2.4) }
        return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b)
    }
    public static func hex(_ raw: String) -> RadioPiPRGBA? {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard s.hasPrefix("#") else { return nil }
        s.removeFirst()
        if s.count == 3 { s = s.map { "\($0)\($0)" }.joined() }
        guard s.count == 6, let v = UInt32(s, radix: 16) else { return nil }
        return RadioPiPRGBA(r: CGFloat((v >> 16) & 0xff) / 255, g: CGFloat((v >> 8) & 0xff) / 255, b: CGFloat(v & 0xff) / 255, a: 1)
    }
}

public struct RadioPiPPalette: Equatable, Sendable {
    public let paper: RadioPiPRGBA
    public let paper2: RadioPiPRGBA
    public let ink: RadioPiPRGBA
    public let accent: RadioPiPRGBA
    public let glow: RadioPiPRGBA
    public init(paper: RadioPiPRGBA, paper2: RadioPiPRGBA, ink: RadioPiPRGBA, accent: RadioPiPRGBA, glow: RadioPiPRGBA) {
        self.paper = paper; self.paper2 = paper2; self.ink = ink; self.accent = accent; self.glow = glow
    }
    public static let rothkoTriad = RadioPiPPalette(
        paper: RadioPiPRGBA.hex("#3A070B")!, paper2: RadioPiPRGBA.hex("#560D13")!,
        ink: RadioPiPRGBA.hex("#F4ECE2")!, accent: RadioPiPRGBA.hex("#27B2AA")!, glow: RadioPiPRGBA.hex("#DFAC54")!)
    public static func contrast(_ a: RadioPiPRGBA, _ b: RadioPiPRGBA) -> CGFloat {
        let x = a.luminance(), y = b.luminance()
        return (max(x, y) + 0.05) / (min(x, y) + 0.05)
    }
    public init(plan: RadioPiPPlan) {
        let d = Self.rothkoTriad
        var paper = RadioPiPRGBA.hex(plan.paper) ?? d.paper
        var paper2 = RadioPiPRGBA.hex(plan.paper2) ?? d.paper2
        var ink = RadioPiPRGBA.hex(plan.ink) ?? d.ink
        let accent = RadioPiPRGBA.hex(plan.accent) ?? d.accent
        let glow = RadioPiPRGBA.hex(plan.glow) ?? d.glow
        if Self.contrast(ink, paper) < 4.5 || Self.contrast(ink, paper2) < 4.5 { paper = d.paper; paper2 = d.paper2; ink = d.ink }
        self.init(paper: paper, paper2: paper2, ink: ink, accent: accent, glow: glow)
    }
}

/// Thermal/memory policy for the disposable visual track. Critical heat or repeated renderer failure ends the track
/// cleanly (audio is untouched); serious heat or a memory warning drops resolution and stops decorative motion.
public enum RadioPiPThermal: String, Equatable, Sendable { case nominal, fair, serious, critical }
public enum RadioPiPLoadMode: String, Equatable, Sendable { case standard, degraded, stopped }

public enum RadioPiPPressure {
    public static let standardWidth = 640, standardHeight = 360
    public static let degradedWidth = 320, degradedHeight = 180
    public static let maxRendererFailures = 3

    public static func mode(thermal: RadioPiPThermal, lowPowerMode: Bool, memoryWarning: Bool, rendererFailures: Int) -> RadioPiPLoadMode {
        if thermal == .critical || rendererFailures >= maxRendererFailures { return .stopped }
        if thermal == .serious || memoryWarning { return .degraded }
        return .standard
    }
    /// Decorative motion stops under Low Power Mode, fair/serious heat, degrade or stop; still frames remain on change only.
    public static func motionAllowed(thermal: RadioPiPThermal, lowPowerMode: Bool, mode: RadioPiPLoadMode) -> Bool {
        if mode != .standard || lowPowerMode { return false }
        return thermal == .nominal
    }
    public static func currentThermal() -> RadioPiPThermal {
        switch ProcessInfo.processInfo.thermalState {
        case .nominal: return .nominal
        case .fair: return .fair
        case .serious: return .serious
        case .critical: return .critical
        @unknown default: return .fair
        }
    }
    public static var isLowPowerMode: Bool { ProcessInfo.processInfo.isLowPowerModeEnabled }
}

/// Anchored media clock for the visual track: derived from the deck's actual rendered position, never from wall time
/// advancing while stalled. Freezes on pause/interruption, re-anchors on seek/generation change, clamps to duration.
public struct RadioPiPFrameClock: Equatable, Sendable {
    public struct Anchor: Equatable, Sendable {
        public var entryId = ""
        public var generation = 0
        public var media: Double = 0
        public var host: Double = 0
        public var rate: Double = 1
        public var paused = true
        public var duration: Double = 0
        public var indefinite = false
    }
    public private(set) var anchor = Anchor()
    public private(set) var driftCorrections = 0
    public init() {}

    public mutating func anchor(entryId: String, generation: Int, mediaSeconds: Double, hostSeconds: Double, rate: Double, playing: Bool, duration: Double, indefinite: Bool = false) {
        self.anchor = Anchor(entryId: entryId, generation: generation, media: max(0, mediaSeconds), host: hostSeconds,
                             rate: rate.isFinite && rate > 0 ? rate : 1, paused: !playing,
                             duration: duration.isFinite && duration > 0 ? duration : 0, indefinite: indefinite)
    }
    public mutating func invalidate(generation: Int, entryId: String = "") {
        anchor.generation = max(0, generation)
        if !entryId.isEmpty { anchor.entryId = entryId }
        anchor.paused = true
    }
    public mutating func freeze(atHost host: Double) {
        guard !anchor.paused else { return }
        let m = mediaTime(atHost: host)
        anchor.media = m; anchor.host = host; anchor.paused = true
    }
    public mutating func resume(mediaSeconds: Double, atHost host: Double, rate: Double, playing: Bool) {
        anchor.media = max(0, mediaSeconds); anchor.host = host
        anchor.rate = rate.isFinite && rate > 0 ? rate : 1
        anchor.paused = !playing
    }
    public mutating func seek(to mediaSeconds: Double, atHost host: Double, playing: Bool) {
        anchor.media = max(0, mediaSeconds); anchor.host = host; anchor.paused = !playing
    }
    /// Correct drift only past `tolerance`; returns true when the anchor moved. A paused/stalled clock never corrects.
    @discardableResult
    public mutating func observe(mediaSeconds: Double, atHost host: Double, tolerance: Double = 0.15) -> Bool {
        guard !anchor.paused else { return false }
        let predicted = mediaTime(atHost: host)
        guard abs(predicted - mediaSeconds) > tolerance else { return false }
        anchor.media = max(0, mediaSeconds); anchor.host = host
        driftCorrections += 1
        return true
    }
    public func mediaTime(atHost host: Double) -> Double {
        guard !anchor.paused else { return clamp(anchor.media) }
        let elapsed = max(0, host - anchor.host)
        return clamp(anchor.media + elapsed * anchor.rate)
    }
    public func hostTime(forMedia media: Double) -> Double {
        guard anchor.rate > 0, !anchor.paused else { return anchor.host }
        return anchor.host + max(0, media - anchor.media) / anchor.rate
    }
    private func clamp(_ m: Double) -> Double {
        let v = max(0, m.isFinite ? m : 0)
        if !anchor.indefinite && anchor.duration > 0 { return min(anchor.duration, v) }
        return v
    }
}

/// Frame pacing: still frames on change only; subtle Simplex motion capped at 6 fps; no timer when disabled.
public struct RadioPiPFramePacer: Equatable, Sendable {
    public static let maxAnimatedFPS: Double = 6
    public var motionEnabled: Bool
    public private(set) var lastEmitHost: Double
    public init(motionEnabled: Bool) { self.motionEnabled = motionEnabled; self.lastEmitHost = -.infinity }
    public mutating func reset() { lastEmitHost = -.infinity }
    public mutating func due(atHost host: Double, changed: Bool) -> Bool {
        if changed { lastEmitHost = host; return true }
        guard motionEnabled else { return false }
        let interval = 1.0 / Self.maxAnimatedFPS
        if host - lastEmitHost >= interval - 1e-9 { lastEmitHost = host; return true }
        return false
    }
}

/// Applies the same public-https rule to every redirect target so a public artwork URL cannot bounce into a private host.
final class RadioPiPRedirectGuard: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        guard let url = request.url, RadioPiPArtworkStore.safeURL(url.absoluteString) != nil else {
            completionHandler(nil)           // refuse the redirect; the original non-200 reply fails the artwork fetch
            return
        }
        completionHandler(request)
    }
}

/// Bounded public-https artwork store: single current-entry cache, one fetch in flight, bounded bytes and pixels,
/// decoded off the main thread, cancelled on entry change/private/close. Never reads storage or blocks audio.
public final class RadioPiPArtworkStore: NSObject, @unchecked Sendable {
    public static let maxBytes = 4 * 1024 * 1024
    public static let maxPixelSize = 1024
    public var onReady: (@Sendable (String, CGImage) -> Void)?

    private let lock = NSLock()
    private var key = ""
    private var cached: CGImage?
    private var generation = 0
    private var task: Task<Void, Never>?
    private let redirectGuard: RadioPiPRedirectGuard
    private let session: URLSession

    public override init() {
        let guardDelegate = RadioPiPRedirectGuard()
        self.redirectGuard = guardDelegate
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 8
        cfg.timeoutIntervalForResource = 12
        cfg.urlCache = nil
        cfg.httpMaximumConnectionsPerHost = 1
        session = URLSession(configuration: cfg, delegate: guardDelegate, delegateQueue: nil)
        super.init()
    }
    deinit { task?.cancel(); session.invalidateAndCancel() }

    /// https only, public host only: never private IP, localhost, .local/.internal, credentials or non-https.
    /// IPv4/IPv6 literals are parsed into raw bytes with POSIX `inet_pton`/`inet_aton` and checked against the
    /// reserved/private/v4-mapped/v4-compatible/NAT64/6to4/site-local/ULA/link-local/multicast blocklist.
    public static func safeURL(_ raw: String) -> URL? {
        let t = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty, t.count <= 2048, !t.contains(" "), !t.contains("\\"),
              let u = URL(string: t), u.scheme?.lowercased() == "https",
              let host = u.host?.lowercased(), !host.isEmpty else { return nil }
        if t.unicodeScalars.contains(where: { $0.value < 0x20 || $0.value == 0x7f }) { return nil }
        if let c = URLComponents(url: u, resolvingAgainstBaseURL: false), (c.user != nil || c.password != nil) { return nil }
        let h = host.trimmingCharacters(in: CharacterSet(charactersIn: "."))
        if h.isEmpty || h == "localhost" || h.hasSuffix(".localhost") || h.hasSuffix(".local") || h.hasSuffix(".internal")
            || h.hasSuffix(".lan") || h.hasSuffix(".home") || h.hasSuffix(".arpa") || h == "ip6-localhost" { return nil }
        if h.contains(":") || h.hasPrefix("[") {
            guard let bytes = parseIPv6(h), !ipv6Blocked(bytes) else { return nil }
            return u
        }
        let parts = h.split(separator: ".", omittingEmptySubsequences: false)
        let last = parts.last.map(String.init) ?? ""
        if isNumericIPv4Label(last) {
            // A numeric-looking final label must be a canonical, public dotted-quad IPv4 literal: single-integer,
            // hex, octal and shorthand forms all fail closed.
            guard let v4 = parseStrictIPv4(h), !ipv4Blocked(v4) else { return nil }
            return u
        }
        // Belt and braces: anything inet_aton accepts as a legacy numeric IPv4 form is refused.
        if parseLooseIPv4(h) != nil { return nil }
        return u
    }

    private static func isNumericIPv4Label(_ label: String) -> Bool {
        if label.isEmpty { return false }
        let chars = Array(label)
        if chars.count >= 2, chars[0] == "0", chars[1] == "x" || chars[1] == "X" {
            return chars.dropFirst(2).allSatisfy { $0.isASCII && $0.isHexDigit } && chars.count > 2
        }
        return chars.allSatisfy { $0.isASCII && $0.isNumber }
    }

    /// Canonical dotted-quad IPv4 only (no leading zeros, no shorthand, exactly four decimal octets).
    private static func parseStrictIPv4(_ host: String) -> [UInt8]? {
        let parts = host.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 4 else { return nil }
        var out: [UInt8] = []
        for p in parts {
            guard !p.isEmpty, p.count <= 3, p.allSatisfy({ $0.isASCII && $0.isNumber }) else { return nil }
            if p.count > 1 && p.first == "0" { return nil }
            guard let n = Int(p), n >= 0, n <= 255 else { return nil }
            out.append(UInt8(n))
        }
        return out
    }

    private static func parseIPv6(_ host: String) -> [UInt8]? {
        var h = host
        if h.hasPrefix("[") && h.hasSuffix("]") { h = String(h.dropFirst().dropLast()) }
        guard !h.isEmpty, h.contains(":"), !h.contains("%") else { return nil }
        var addr = in6_addr()
        guard h.withCString({ inet_pton(AF_INET6, $0, &addr) == 1 }) else { return nil }
        return withUnsafeBytes(of: &addr) { Array($0.prefix(16)) }
    }

    private static func parseLooseIPv4(_ host: String) -> [UInt8]? {
        var addr = in_addr()
        guard host.withCString({ inet_aton($0, &addr) == 1 }) else { return nil }
        return withUnsafeBytes(of: &addr) { Array($0.prefix(4)) }
    }

    private static func ipv4Blocked(_ octets: [UInt8]) -> Bool {
        guard octets.count == 4 else { return true }
        let a = octets[0], b = octets[1], c = octets[2]
        return a == 0 || a == 10 || a == 127
            || (a == 100 && b >= 64 && b <= 127)
            || (a == 169 && b == 254)
            || (a == 172 && b >= 16 && b <= 31)
            || (a == 192 && b == 168)
            || (a == 192 && b == 0)
            || (a == 198 && (b == 18 || b == 19))
            || (a == 198 && b == 51 && c == 100)
            || (a == 203 && b == 0 && c == 113)
            || a >= 224
    }

    private static func ipv6Blocked(_ b: [UInt8]) -> Bool {
        guard b.count == 16 else { return true }
        func zero(_ from: Int, _ to: Int) -> Bool { b[from..<to].allSatisfy { $0 == 0 } }
        if zero(0, 12) { return true }                                       // ::/96: unspecified, loopback, IPv4-compatible
        if zero(0, 10) && b[10] == 0xff && b[11] == 0xff { return true }     // ::ffff:0:0/96 IPv4-mapped
        if b[0] == 0x00 && b[1] == 0x64 && b[2] == 0xff && b[3] == 0x9b {
            if zero(4, 12) { return true }                                   // 64:ff9b::/96 NAT64
            if b[4] == 0x00 && b[5] == 0x01 { return true }                  // 64:ff9b:1::/48 local-use NAT64
        }
        if b[0] == 0x20 && b[1] == 0x02 { return true }                      // 2002::/16 6to4
        if b[0] == 0x20 && b[1] == 0x01 && b[2] == 0x00 && b[3] == 0x00 { return true } // 2001:0000::/32 Teredo
        if b[0] == 0x20 && b[1] == 0x01 && b[2] == 0x0d && b[3] == 0xb8 { return true } // 2001:db8::/32 documentation
        if b[0] == 0x01 && b[1] == 0x00 && zero(2, 8) { return true }        // 100::/64 discard
        if b[0] == 0xfe && (b[1] & 0xc0) == 0x80 { return true }             // fe80::/10 link-local
        if b[0] == 0xfe && (b[1] & 0xc0) == 0xc0 { return true }             // fec0::/10 site-local
        if (b[0] & 0xfe) == 0xfc { return true }                             // fc00::/7 ULA
        if b[0] == 0xff { return true }                                      // ff00::/8 multicast
        return false
    }

    public func image(for plan: RadioPiPPlan) -> CGImage? {
        guard !plan.isPrivate, let url = Self.safeURL(plan.displayArtworkURL) else { return nil }
        let k = "\(plan.entryId)|\(url.absoluteString)"
        lock.lock(); defer { lock.unlock() }
        return key == k ? cached : nil
    }

    /// Reconcile the cache with the current plan. Private plans and non-https URLs clear the cached still immediately.
    public func update(plan: RadioPiPPlan) {
        guard !plan.isPrivate, let url = Self.safeURL(plan.displayArtworkURL) else { clear(); return }
        let k = "\(plan.entryId)|\(url.absoluteString)"
        lock.lock()
        if k == key { lock.unlock(); return }
        key = k; cached = nil; generation += 1; let gen = generation; task?.cancel(); lock.unlock()
        var req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalAndRemoteCacheData, timeoutInterval: 8)
        req.setValue("image/*", forHTTPHeaderField: "Accept")
        let s = session
        task = Task.detached(priority: .utility) { [weak self] in
            let data = await Self.fetchBounded(session: s, request: req)
            if Task.isCancelled { return }
            guard let data, let img = Self.decodeBounded(data) else { return }
            if Task.isCancelled { return }
            self?.finish(key: k, generation: gen, image: img)
        }
    }

    private func finish(key k: String, generation gen: Int, image img: CGImage) {
        lock.lock()
        let keep = generation == gen && key == k
        if keep { cached = img }
        lock.unlock()
        if keep { onReady?(k, img) }
    }

    public func clear() {
        lock.lock()
        generation += 1; key = ""; cached = nil; task?.cancel(); task = nil
        lock.unlock()
    }

    static func fetchBounded(session: URLSession, request: URLRequest) async -> Data? {
        guard let (stream, resp) = try? await session.bytes(for: request), let http = resp as? HTTPURLResponse,
              http.statusCode == 200 else { return nil }
        if resp.expectedContentLength > Int64(maxBytes) { return nil }
        var out = Data()
        out.reserveCapacity(min(Int(max(resp.expectedContentLength, 0)), 256 * 1024))
        var buffer: [UInt8] = []
        buffer.reserveCapacity(16 * 1024)
        do {
            for try await byte in stream {
                if Task.isCancelled { return nil }
                buffer.append(byte)
                if buffer.count >= 16 * 1024 {
                    if out.count + buffer.count > maxBytes { return nil }
                    out.append(contentsOf: buffer)
                    buffer.removeAll(keepingCapacity: true)
                }
            }
            if !buffer.isEmpty {
                if out.count + buffer.count > maxBytes { return nil }
                out.append(contentsOf: buffer)
            }
        } catch { return nil }
        return out
    }

    static func decodeBounded(_ data: Data) -> CGImage? {
        let srcOpts: [CFString: Any] = [kCGImageSourceShouldCache: false]
        guard let src = CGImageSourceCreateWithData(data as CFData, srcOpts as CFDictionary) else { return nil }
        let thumb: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixelSize,
            kCGImageSourceShouldCacheImmediately: true,
        ]
        return CGImageSourceCreateThumbnailAtIndex(src, 0, thumb as CFDictionary)
    }
}

/// Pure CoreGraphics rasterizer: Rothko Color Field ground, optional artwork still, editorial type (headline, credit,
/// two-line caption), subtle painted Verdigris Simplex mark. Renders directly into an IOSurface-backed BGRA buffer.
public final class RadioPiPRenderer {
    public init() {}

    public static func bufferIsIOSurfaceBacked(_ buffer: CVPixelBuffer) -> Bool {
        CVPixelBufferGetIOSurface(buffer) != nil
    }

    public func render(plan: RadioPiPPlan, artwork: CGImage? = nil, motionPhase: Double = 0, degraded: Bool = false) -> CVPixelBuffer? {
        let width = degraded ? RadioPiPPressure.degradedWidth : RadioPiPPressure.standardWidth
        let height = degraded ? RadioPiPPressure.degradedHeight : RadioPiPPressure.standardHeight
        var pb: CVPixelBuffer?
        let attrs: [CFString: Any] = [
            kCVPixelBufferIOSurfacePropertiesKey: [:] as [CFString: Any],
            kCVPixelBufferCGImageCompatibilityKey: true,
            kCVPixelBufferCGBitmapContextCompatibilityKey: true,
        ]
        guard CVPixelBufferCreate(kCFAllocatorDefault, width, height, kCVPixelFormatType_32BGRA, attrs as CFDictionary, &pb) == kCVReturnSuccess,
              let buffer = pb else { return nil }
        CVPixelBufferLockBaseAddress(buffer, [])
        defer { CVPixelBufferUnlockBaseAddress(buffer, []) }
        guard let base = CVPixelBufferGetBaseAddress(buffer),
              let ctx = CGContext(data: base, width: width, height: height, bitsPerComponent: 8,
                                  bytesPerRow: CVPixelBufferGetBytesPerRow(buffer), space: CGColorSpaceCreateDeviceRGB(),
                                  bitmapInfo: CGBitmapInfo.byteOrder32Little.rawValue | CGImageAlphaInfo.premultipliedFirst.rawValue)
        else { return nil }
        draw(in: ctx, width: CGFloat(width), height: CGFloat(height), plan: plan, artwork: plan.isPrivate ? nil : artwork,
             motionPhase: motionPhase, degraded: degraded)
        return buffer
    }

    public func sampleBuffer(from pixelBuffer: CVPixelBuffer, presentationTime: CMTime) -> CMSampleBuffer? {
        var format: CMVideoFormatDescription?
        guard CMVideoFormatDescriptionCreateForImageBuffer(allocator: kCFAllocatorDefault, imageBuffer: pixelBuffer,
                                                           formatDescriptionOut: &format) == noErr, let format else { return nil }
        var timing = CMSampleTimingInfo(duration: .invalid, presentationTimeStamp: presentationTime, decodeTimeStamp: .invalid)
        var out: CMSampleBuffer?
        guard CMSampleBufferCreateForImageBuffer(allocator: kCFAllocatorDefault, imageBuffer: pixelBuffer, dataReady: true,
                                                 makeDataReadyCallback: nil, refcon: nil, formatDescription: format,
                                                 sampleTiming: &timing, sampleBufferOut: &out) == noErr else { return nil }
        return out
    }

    // MARK: drawing

    private func draw(in ctx: CGContext, width w: CGFloat, height h: CGFloat, plan: RadioPiPPlan, artwork: CGImage?, motionPhase: Double, degraded: Bool) {
        let pal = RadioPiPPalette(plan: plan)
        let scale = w / CGFloat(RadioPiPPressure.standardWidth)
        ctx.setAllowsAntialiasing(true)
        ctx.setShouldAntialias(true)
        ctx.interpolationQuality = degraded ? .medium : .high

        // Color Field ground: paper to paper2 wash with a feathered underpainting glow.
        ctx.setFillColor(pal.paper.cgColor)
        ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
        let colorSpace = CGColorSpaceCreateDeviceRGB()
        let colors = [pal.paper.cgColor, pal.paper2.cgColor] as CFArray
        if let grad = CGGradient(colorsSpace: colorSpace, colors: colors, locations: [0, 1]) {
            ctx.saveGState()
            let drift = CGFloat(sin(motionPhase * 0.35)) * 6 * scale
            ctx.drawLinearGradient(grad, start: CGPoint(x: drift, y: 0), end: CGPoint(x: w + drift, y: h), options: [])
            ctx.restoreGState()
        }
        drawGlow(ctx, center: CGPoint(x: w * 0.16 + CGFloat(sin(motionPhase * 0.21)) * 10 * scale, y: h * 0.18), radius: w * 0.55, color: pal.glow.withAlpha(0.18))
        drawGlow(ctx, center: CGPoint(x: w * 0.90, y: h * 0.88), radius: w * 0.48, color: pal.accent.withAlpha(0.14))
        drawTooth(ctx, width: w, height: h, ink: pal.ink, alpha: 0.035, scale: scale)

        // Optional artwork still, aspect-fit (uncropped), centered under a paper scrim that keeps the typography high contrast.
        if let artwork, !plan.isPrivate {
            drawArtwork(artwork, in: ctx, width: w, height: h)
            let scrim = [pal.paper.withAlpha(0.78).cgColor, pal.paper.withAlpha(0.30).cgColor, pal.paper2.withAlpha(0.66).cgColor] as CFArray
            if let g = CGGradient(colorsSpace: colorSpace, colors: scrim, locations: [0, 0.48, 1]) {
                ctx.drawLinearGradient(g, start: CGPoint(x: 0, y: 0), end: CGPoint(x: 0, y: h), options: [])
            }
        } else {
            // Typographic Color Field slide: a quiet suspended pigment band and a vertical verdigris quote bar.
            let band = CGRect(x: 0, y: h * 0.56, width: w, height: h * 0.34)
            ctx.setFillColor(pal.paper2.withAlpha(0.36).cgColor)
            ctx.fill(band)
            drawGlow(ctx, center: CGPoint(x: w * 0.72, y: h * 0.72), radius: w * 0.32, color: pal.glow.withAlpha(0.12))
            let bar = CGRect(x: 34 * scale, y: 58 * scale, width: max(2, 4 * scale), height: min(h * 0.36, 134 * scale))
            ctx.setFillColor(pal.accent.withAlpha(0.85).cgColor)
            ctx.fill(bar)
        }

        // Subtle painted Verdigris Simplex mark (three blades from a shared heart).
        drawSimplexMark(ctx, width: w, height: h, scale: scale, accent: pal.accent, glow: pal.glow, motionPhase: degraded ? 0 : motionPhase)

        // Editorial typography: headline (serif), subtitle (sans label), credit (sans), two-line caption (serif).
        let margin = 34 * scale
        let maxTextWidth = max(40, w - margin * 2)
        let headSize = 34 * scale, subSize = 16 * scale, creditSize = 12 * scale, capSize = 21 * scale
        let headFont = serifFont(headSize, bold: true)
        let subFont = sansFont(subSize, semibold: false)
        let creditFont = sansFont(creditSize, semibold: false)
        let capFont = serifFont(capSize, bold: false)
        let titleLines = wrap(plan.displayTitle, font: headFont, maxWidth: maxTextWidth, maxLines: 2)
        var y = h - margin
        for line in titleLines {
            y -= headSize * 1.14
            draw(line: line, in: ctx, x: margin, baseline: y, maxWidth: maxTextWidth)
        }
        if !plan.displaySubtitle.isEmpty {
            y -= subSize * 1.55
            let sub = makeLine(plan.displaySubtitle, font: subFont)
            draw(line: truncated(sub, to: maxTextWidth), in: ctx, x: margin, baseline: y, maxWidth: maxTextWidth)
        }
        // Caption near the foot; credit just above it.
        let captionLines = Array(plan.captionLines.prefix(2))
        var captionBaseline = margin + CGFloat(max(0, captionLines.count - 1)) * (capSize * 1.28) + capSize * 0.2
        for line in captionLines {
            let l = truncated(makeLine(line, font: capFont), to: maxTextWidth)
            draw(line: l, in: ctx, x: margin, baseline: captionBaseline, maxWidth: maxTextWidth)
            captionBaseline -= capSize * 1.28
        }
        if !plan.displayCredit.isEmpty {
            let creditY = margin + CGFloat(captionLines.count) * (capSize * 1.28) + creditSize * 0.85
            let l = truncated(makeLine(plan.displayCredit, font: creditFont), to: maxTextWidth)
            draw(line: l, in: ctx, x: margin, baseline: creditY, maxWidth: maxTextWidth)
        }
    }

    private func drawGlow(_ ctx: CGContext, center: CGPoint, radius: CGFloat, color: RadioPiPRGBA) {
        let space = CGColorSpaceCreateDeviceRGB()
        let colors = [color.cgColor, color.withAlpha(0).cgColor] as CFArray
        guard let g = CGGradient(colorsSpace: space, colors: colors, locations: [0, 1]) else { return }
        ctx.drawRadialGradient(g, startCenter: center, startRadius: 0, endCenter: center, endRadius: radius, options: [])
    }

    private func drawTooth(_ ctx: CGContext, width: CGFloat, height: CGFloat, ink: RadioPiPRGBA, alpha: CGFloat, scale: CGFloat) {
        ctx.saveGState()
        ctx.setStrokeColor(ink.withAlpha(alpha).cgColor)
        ctx.setLineWidth(max(0.5, 1 * scale))
        let step = max(4, 12 * scale)
        var x: CGFloat = -height
        while x < width {
            ctx.move(to: CGPoint(x: x, y: 0)); ctx.addLine(to: CGPoint(x: x + height, y: height))
            ctx.move(to: CGPoint(x: x + height, y: 0)); ctx.addLine(to: CGPoint(x: x, y: height))
            x += step
        }
        ctx.strokePath()
        ctx.restoreGState()
    }

    private func drawArtwork(_ img: CGImage, in ctx: CGContext, width: CGFloat, height: CGFloat) {
        let iw = CGFloat(img.width), ih = CGFloat(img.height)
        guard iw > 0, ih > 0 else { return }
        let scale = min(width / iw, height / ih)
        let dw = iw * scale, dh = ih * scale
        let rect = CGRect(x: (width - dw) / 2, y: (height - dh) / 2, width: dw, height: dh)
        ctx.draw(img, in: rect)
    }

    private func drawSimplexMark(_ ctx: CGContext, width: CGFloat, height: CGFloat, scale: CGFloat, accent: RadioPiPRGBA, glow: RadioPiPRGBA, motionPhase: Double) {
        let cx = width - 64 * scale, cy = height - 64 * scale
        let radius = max(12, 26 * scale)
        let wiggle = CGFloat(sin(motionPhase * 0.9)) * 0.08
        ctx.saveGState()
        ctx.translateBy(x: cx, y: cy)
        ctx.rotate(by: wiggle)
        let angles: [CGFloat] = [.pi / 2, .pi * 7 / 6, .pi * 11 / 6]
        let points = angles.map { CGPoint(x: cos($0) * radius, y: sin($0) * radius) }
        // soft halo under the blades
        ctx.setStrokeColor(glow.withAlpha(0.22).cgColor)
        ctx.setLineWidth(max(3, 8 * scale))
        ctx.setLineCap(.round)
        for p in points {
            let start = CGPoint(x: p.x * 0.22, y: p.y * 0.22)
            ctx.move(to: start); ctx.addLine(to: p)
        }
        ctx.strokePath()
        // painted verdigris blades with inner chords
        ctx.setStrokeColor(accent.withAlpha(0.92).cgColor)
        ctx.setLineWidth(max(2, 4.5 * scale))
        for p in points {
            let start = CGPoint(x: p.x * 0.20, y: p.y * 0.20)
            ctx.move(to: start); ctx.addLine(to: p)
        }
        ctx.strokePath()
        ctx.setStrokeColor(accent.withAlpha(0.62).cgColor)
        ctx.setLineWidth(max(1, 2.2 * scale))
        let inner = points.map { CGPoint(x: $0.x * 0.78, y: $0.y * 0.78) }
        for i in 0..<3 {
            let a = inner[i], b = inner[(i + 1) % 3]
            ctx.move(to: a); ctx.addLine(to: b)
        }
        ctx.strokePath()
        ctx.restoreGState()
    }

    // MARK: text

    private func serifFont(_ size: CGFloat, bold: Bool) -> CTFont {
        CTFontCreateWithName((bold ? "Georgia-Bold" : "Georgia") as CFString, size, nil)
    }
    private func sansFont(_ size: CGFloat, semibold: Bool) -> CTFont {
        CTFontCreateWithName((semibold ? "HelveticaNeue-Medium" : "HelveticaNeue") as CFString, size, nil)
    }
    private func attributed(_ text: String, font: CTFont, color: CGColor) -> NSAttributedString {
        let attrs: [NSAttributedString.Key: Any] = [
            NSAttributedString.Key(kCTFontAttributeName as String): font,
            NSAttributedString.Key(kCTForegroundColorAttributeName as String): color,
        ]
        return NSAttributedString(string: text, attributes: attrs)
    }
    private func makeLine(_ text: String, font: CTFont) -> CTLine {
        CTLineCreateWithAttributedString(attributed(text, font: font, color: RadioPiPPalette.rothkoTriad.ink.cgColor))
    }
    private func width(of line: CTLine) -> CGFloat { CGFloat(CTLineGetTypographicBounds(line, nil, nil, nil)) }
    private func truncated(_ line: CTLine, to maxWidth: CGFloat) -> CTLine {
        if width(of: line) <= maxWidth { return line }
        return CTLineCreateTruncatedLine(line, maxWidth, .end, nil) ?? line
    }
    private func wrap(_ text: String, font: CTFont, maxWidth: CGFloat, maxLines: Int) -> [CTLine] {
        let clean = text.replacingOccurrences(of: "\n", with: " ").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty, maxLines > 0 else { return [] }
        let words = clean.split(whereSeparator: { $0 == " " || $0 == "\t" }).map(String.init)
        var out: [CTLine] = []
        var current = ""
        for word in words {
            let candidate = current.isEmpty ? word : current + " " + word
            let line = makeLine(candidate, font: font)
            if current.isEmpty || width(of: line) <= maxWidth {
                current = candidate
                if out.count == maxLines - 1 && width(of: line) > maxWidth {
                    out.append(truncated(line, to: maxWidth)); current = ""; break
                }
            } else {
                out.append(truncated(makeLine(current, font: font), to: maxWidth))
                if out.count >= maxLines { current = ""; break }
                current = word
            }
        }
        if !current.isEmpty && out.count < maxLines { out.append(truncated(makeLine(current, font: font), to: maxWidth)) }
        return Array(out.prefix(maxLines))
    }
    private func draw(line: CTLine, in ctx: CGContext, x: CGFloat, baseline: CGFloat, maxWidth: CGFloat) {
        ctx.saveGState()
        ctx.textMatrix = .identity
        ctx.textPosition = CGPoint(x: x, y: baseline)
        CTLineDraw(truncated(line, to: maxWidth), ctx)
        ctx.restoreGState()
    }
}
