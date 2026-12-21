import Foundation
import AVFoundation

// Finding a podcast clip again in the file the host serves now (docs/reference/PODCAST-CLIP-FINGERPRINT.md section 2).
// The owner's decision (2026-11-17): fetch one window by byte range, find the clip in it by fingerprint, and play THE BYTES JUST FETCHED AND
// MEASURED. The host is not asked again (one host serves a different file on every request). One path for every host.
//
// CALLED by the deck: Deck.swift relocates a podcast clip by fingerprint here before playback (prefetched while the
// preceding entry plays), plays the exact cut local bytes, logs the measured offset in its journal (`clip-located offset_s=...`),
// and on "Keep listening" continues the full episode at `clipEndInEpisode` (the measured end in the served file).

// MARK: The clip, as the locator needs it (the server's row, handed whole by shared code; there is no native store of clips any more)

/// One clip the server cut from a podcast episode for a story.
public struct PodcastClip: Sendable, Equatable {
    public var clipID: String
    public var route: String            // the story's bare route, without a leading slash
    public var version: Int
    public var storyTitle: String
    public var show: String
    public var episodeTitle: String
    public var episodeGUID: String
    public var feedURL: URL?
    public var published: String
    public var audioURL: URL
    public var duration: Double
    public var start: Double
    public var end: Double
    public var quote: String
    public var support: Double
    /// The audio signature the phone finds the clip by (docs/reference/PODCAST-CLIP-FINGERPRINT.md); nil on an old record.
    public var fingerprint: ClipFingerprintRecord? = nil

    /// The clip a shared page handed over: the server's row as JSON. nil when it is not one.
    public static func parse(record: String) -> PodcastClip? {
        (try? JSONSerialization.jsonObject(with: Data(record.utf8))).flatMap { $0 as? [String: Any] }.flatMap { parse($0) }
    }

    /// The phone can find this clip in a served file: it has both fingerprints and the file is seekable by bitrate. A clip that is not
    /// relocatable is never played as a clip (its row offers the episode).
    public var isRelocatable: Bool { fingerprint?.isUsable ?? false }

    public var seconds: Double { end - start }
    static func bare(_ route: String) -> String { route.hasPrefix("/") ? String(route.dropFirst()) : route }

    /// nil when the row is unusable (no id, no http(s) audio, an empty or negative range).
    public static func parse(_ o: [String: Any]) -> PodcastClip? {
        guard let id = o["clip_id"] as? String, !id.isEmpty,
              let a = (o["audio_url"] as? String).flatMap(URL.init(string:)), let scheme = a.scheme?.lowercased(), scheme == "http" || scheme == "https", a.host != nil,
              let start = (o["start"] as? NSNumber)?.doubleValue, let end = (o["end"] as? NSNumber)?.doubleValue,
              start.isFinite, end.isFinite, start >= 0, end > start else { return nil }
        let story = (o["story"] as? [String: Any]) ?? [:]
        func num(_ v: Any?) -> Double { (v as? NSNumber)?.doubleValue ?? 0 }
        let route = bare((story["route"] as? String) ?? "")
        return PodcastClip(clipID: id, route: route, version: Int(exactly: num(story["version"]).rounded(.towardZero)) ?? 0, storyTitle: (story["title"] as? String) ?? "",
                           show: (o["show"] as? String) ?? "", episodeTitle: (o["episode_title"] as? String) ?? "",
                           episodeGUID: (o["episode_guid"] as? String) ?? "", feedURL: (o["feed_url"] as? String).flatMap(URL.init(string:)),
                           published: (o["published"] as? String) ?? "", audioURL: a, duration: num(o["duration_seconds"]), start: start, end: end,
                           quote: (o["quote"] as? String) ?? "", support: num(o["support"]),
                           fingerprint: (o["fingerprint"] as? [String: Any]).flatMap(ClipFingerprintRecord.parse))
    }
}

/// The record's `fingerprint` object (all additive and optional on the wire; the whole object is dropped when it does not decode).
public struct ClipFingerprintRecord: Sendable, Equatable {
    public var version: Int
    public var head: [UInt8], tail: [UInt8]             // packed fingerprints
    public var headAt: Double, tailAt: Double           // where head and tail begin in the fingerprinted file
    public var start: Double, end: Double               // the clip's bounds in the fingerprinted file
    public var fileBytes: Int64, fileSeconds: Double
    public var firstFrameOffset: Int
    public var bitrateKbps: Int
    public var seekableByBitrate: Bool

    /// A head or tail is always 120 frames (12 s).
    public static let frames = 120
    public var isUsable: Bool {
        guard version == ClipFingerprint.version, seekableByBitrate, bitrateKbps > 0, end > start,
              let h = ClipFingerprint.unpack(head), let t = ClipFingerprint.unpack(tail) else { return false }
        return h.count == Self.frames * ClipFingerprint.bands && t.count == Self.frames * ClipFingerprint.bands      // 12 s each; a shorter clip has none
    }
    /// The byte of a file, by its constant bitrate: first audio frame offset plus seconds at bitrate (spec section 3).
    public func byte(at seconds: Double) -> Int { firstFrameOffset + Int(min(9e15, (max(0, seconds) * Double(bitrateKbps) * 125).rounded())) }

    static func parse(_ o: [String: Any]) -> ClipFingerprintRecord? {
        func num(_ k: String) -> Double? { (o[k] as? NSNumber).map(\.doubleValue).flatMap { $0.isFinite ? $0 : nil } }
        func bytes(_ k: String) -> [UInt8]? { (o[k] as? String).flatMap { Data(base64Encoded: $0) }.map { [UInt8]($0) } }
        guard let v = num("version"), let head = bytes("head"), let tail = bytes("tail"), let ha = num("head_at"), let ta = num("tail_at"),
              let s = num("start"), let e = num("end") else { return nil }
        // A finite number outside the Int range would trap in Int(Double): such a record is no fingerprint.
        func whole(_ x: Double) -> Int? { x.rounded(.towardZero) == x && x >= -9e15 && x <= 9e15 ? Int(x) : nil }
        guard let version = whole(v), let ffo = whole(num("first_frame_offset") ?? 0), let kbps = whole(num("bitrate_kbps") ?? 0),
              let fb = whole(num("file_bytes") ?? 0) else { return nil }
        return ClipFingerprintRecord(version: version, head: head, tail: tail, headAt: ha, tailAt: ta, start: s, end: e,
                                     fileBytes: Int64(fb), fileSeconds: num("file_seconds") ?? 0,
                                     firstFrameOffset: ffo, bitrateKbps: kbps,
                                     seekableByBitrate: (o["seekable_by_bitrate"] as? Bool) ?? false)
    }
}


/// What a located clip is: a playable file holding exactly the clip.
public struct LocatedClip: Sendable, Equatable {
    public var file: URL
    public var seconds: Double
    /// Where the clip starts in the served file minus where it started in the file the fingerprint was cut from (an estimate for the log).
    public var offsetSeconds: Double
    public var bytes: Int
    /// The URL the host finally served after redirects, when the fetcher can tell (nil: the record's audioURL is used).
    public var resolvedURL: URL? = nil
    /// Where the clip ends in the episode the host serves now: `fingerprint.start + offsetSeconds + clip length`.
    public var clipEndInEpisode: Double = 0
}

public enum ClipLocation: Sendable, Equatable {
    case located(LocatedClip)
    case refused(String)
}

public protocol ClipLocating: Sendable {
    func locate(_ clip: PodcastClip) async -> ClipLocation
    /// Forget the file made for this clip (the entry ended, or was dropped).
    func discard(_ clip: PodcastClip)
    /// Sign-out: every file the locator holds.
    func wipe()
}
public extension ClipLocating { func wipe() {} }

/// The container of the fetched bytes: where a frame boundary is, and how to cut a playable file out of aligned bytes.
public protocol ClipContainer: Sendable {
    var fileExtension: String { get }
    /// The bytes from the first frame boundary on (leading bytes of a cut frame dropped); nil when there is no audio in them.
    func align(_ window: Data) -> Data?
    /// A playable file of the seconds [from, to) of aligned bytes (counted from the start of `aligned`).
    func cut(_ aligned: Data, from: Double, to: Double) -> Data?
}

public protocol ClipRangeFetching: Sendable {
    /// One ranged GET (redirects followed by the transport), streamed. Throws `ClipFetchError`.
    func fetch(url: URL, range: ClosedRange<Int>, deadline: TimeInterval) async throws -> Data
}
public enum ClipFetchError: Error, Equatable { case status(Int), deadline, transport(String) }

public protocol ClipDecoding: Sendable {
    /// 16 kHz mono s16 samples of the audio file at `file`.
    func pcm16k(file: URL) throws -> [Int16]
}

// MARK: The real parts

/// The final URL each ranged request landed on after redirects (a host may serve the episode from another address).
public final class ClipURLBox: @unchecked Sendable {
    private let lock = NSLock()
    private var urls: [String: URL] = [:]
    func set(_ from: URL, _ to: URL) { lock.lock(); urls[from.absoluteString] = to; lock.unlock() }
    func get(_ from: URL) -> URL? { lock.lock(); defer { lock.unlock() }; return urls[from.absoluteString] }
}
/// A fetcher that can report the final URL a request landed on (redirects followed). Fetchers that cannot (test doubles) need only ClipRangeFetching.
public protocol ClipURLReporting: Sendable {
    func resolvedURL(for url: URL) -> URL?
}

/// One ranged GET, collected in whole chunks (a per-byte `AsyncBytes` loop took 29.8 s for 7.68 MB: 7.7M async iterations). The response callback
/// refuses anything but 206 before any body arrives (a host that ignores the range would send the whole file); data stops at the range length.
final class ClipChunkCollector: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    enum Outcome { case done(Data), failed(ClipFetchError, transient: Bool) }
    private let lock = NSLock()
    private let limit: Int
    private let onLanded: @Sendable (URL) -> Void
    private var data = Data()
    private var finished = false
    private var continuation: CheckedContinuation<Outcome, Never>?
    private var early: Outcome?
    private weak var task: URLSessionTask?
    init(limit: Int, onLanded: @escaping @Sendable (URL) -> Void) { self.limit = limit; self.onLanded = onLanded; data.reserveCapacity(min(limit, 32 << 20)) }

    func wait(_ task: URLSessionTask) async -> Outcome {
        await withCheckedContinuation { (c: CheckedContinuation<Outcome, Never>) in
            lock.lock(); self.task = task
            if let o = early { lock.unlock(); task.cancel(); c.resume(returning: o) } else { continuation = c; lock.unlock() }
        }
    }
    /// The first outcome wins; the task is cancelled so no more bytes are read.
    func finish(_ o: Outcome) {
        lock.lock()
        if finished { lock.unlock(); return }
        finished = true
        let c = continuation; continuation = nil; if c == nil { early = o }
        let t = task
        lock.unlock()
        t?.cancel()
        c?.resume(returning: o)
    }
    func cancel() { finish(.failed(.deadline, transient: false)) }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse, completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
        let code = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard code == 206 else {                                              // 200: the host ignored the range; the whole file is not fetched
            completionHandler(.cancel)
            finish(.failed(.status(code), transient: [502, 503, 504].contains(code)))
            return
        }
        if let landed = response.url { onLanded(landed) }
        completionHandler(.allow)
    }
    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive chunk: Data) {
        lock.lock()
        if finished { lock.unlock(); return }
        data.append(chunk)
        let full = data.count >= limit
        let out = full ? data.prefix(limit) : Data()
        lock.unlock()
        if full { finish(.done(Data(out))) }
    }
    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        lock.lock(); let d = data; lock.unlock()
        guard let error else { finish(.done(d)); return }
        let code = (error as? URLError)?.code
        let transient = [URLError.networkConnectionLost, .timedOut, .cannotConnectToHost, .dnsLookupFailed].contains { $0 == code }
        finish(.failed(code == .cancelled ? .deadline : .transport((error as NSError).localizedDescription), transient: transient && code != .cancelled))
    }
}

public struct URLSessionClipFetcher: ClipRangeFetching, ClipURLReporting {
    public var session: URLSession
    /// Wait before the one retry of a transient failure.
    public var retryBackoff: TimeInterval = 0.5
    private let urls = ClipURLBox()
    public init(session: URLSession = .shared) { self.session = session }
    public func resolvedURL(for url: URL) -> URL? { urls.get(url) }

    private func attempt(url: URL, range: ClosedRange<Int>, timeout: TimeInterval) async -> ClipChunkCollector.Outcome {
        var req = URLRequest(url: url)
        req.setValue("bytes=\(range.lowerBound)-\(range.upperBound)", forHTTPHeaderField: "Range")
        req.timeoutInterval = timeout
        let box = urls
        let collector = ClipChunkCollector(limit: range.count) { box.set(url, $0) }
        // A delegate session over the injected session's configuration (a stub protocol in tests rides along); it lives for this one request.
        let own = URLSession(configuration: session.configuration, delegate: collector, delegateQueue: nil)
        defer { own.finishTasksAndInvalidate() }
        let task = own.dataTask(with: req)
        return await withTaskCancellationHandler {
            task.resume()
            return await collector.wait(task)
        } onCancel: { collector.cancel() }
    }

    public func fetch(url: URL, range: ClosedRange<Int>, deadline: TimeInterval) async throws -> Data {
        let began = Date(), backoff = retryBackoff
        let timeout = max(10, min(deadline, 60))
        return try await withThrowingTaskGroup(of: Data.self) { group in
            group.addTask {
                var retried = false
                while true {
                    if Task.isCancelled { throw ClipFetchError.deadline }
                    switch await self.attempt(url: url, range: range, timeout: timeout) {
                    case .done(let d): return d
                    case .failed(let e, let transient):
                        // One retry of a 502/503/504 or a transient transport error, if the deadline has room; never a 200, a 4xx or a cancellation.
                        guard transient, !retried, deadline - Date().timeIntervalSince(began) > backoff else { throw e }
                        retried = true
                        do { try await Task.sleep(nanoseconds: UInt64(backoff * 1_000_000_000)) } catch { throw ClipFetchError.deadline }
                    }
                }
            }
            group.addTask { try await Task.sleep(nanoseconds: UInt64(max(0, deadline) * 1_000_000_000)); throw ClipFetchError.deadline }
            defer { group.cancelAll() }
            return try await group.next() ?? Data()
        }
    }
}

public struct AVClipDecoder: ClipDecoding {
    public init() {}
    public func pcm16k(file: URL) throws -> [Int16] {
        let f = try AVAudioFile(forReading: file)
        let inFmt = f.processingFormat
        guard let outFmt = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: 16_000, channels: 1, interleaved: false),
              let conv = AVAudioConverter(from: inFmt, to: outFmt),
              let inBuf = AVAudioPCMBuffer(pcmFormat: inFmt, frameCapacity: 32_768),
              let outBuf = AVAudioPCMBuffer(pcmFormat: outFmt, frameCapacity: 32_000) else { throw NSError(domain: "clip.decode", code: 1, userInfo: [NSLocalizedDescriptionKey: "no converter"]) }
        var out = [Int16](); out.reserveCapacity(Int(Double(f.length) / inFmt.sampleRate * 16_000) + 32_000)
        var eof = false
        while true {
            var err: NSError?
            let status = conv.convert(to: outBuf, error: &err) { _, st in
                if eof { st.pointee = .endOfStream; return nil }
                inBuf.frameLength = 0
                do { try f.read(into: inBuf) } catch { eof = true; st.pointee = .endOfStream; return nil }
                if inBuf.frameLength == 0 { eof = true; st.pointee = .endOfStream; return nil }
                st.pointee = .haveData; return inBuf
            }
            if status == .error { throw err ?? NSError(domain: "clip.decode", code: 2) }
            if let p = outBuf.floatChannelData?[0] {
                for i in 0..<Int(outBuf.frameLength) { out.append(Int16(max(-32768, min(32767, (p[i] * 32768).rounded())))) }
            }
            if status == .endOfStream || outBuf.frameLength == 0 { break }
        }
        return out
    }
}

/// MPEG audio layer III (mp3): frame boundaries by header sync, and a cut on whole frames.
public struct Mp3Container: ClipContainer {
    public init() {}
    public var fileExtension: String { "mp3" }

    struct Header { var length: Int, samples: Int, sampleRate: Int }
    private static let bitrates1: [Int] = [0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0]
    private static let bitrates2: [Int] = [0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0]
    private static let rates: [[Int]] = [[11025, 12000, 8000], [], [22050, 24000, 16000], [44100, 48000, 32000]]    // index by version bits

    /// The frame header at `i`, or nil when the four bytes are not a layer III header.
    static func header(_ b: UnsafeBufferPointer<UInt8>, _ i: Int) -> Header? {
        guard i >= 0, i + 4 <= b.count, b[i] == 0xFF, b[i + 1] & 0xE0 == 0xE0 else { return nil }
        let ver = Int(b[i + 1] >> 3) & 3, layer = Int(b[i + 1] >> 1) & 3
        guard ver != 1, layer == 1 else { return nil }                       // reserved version; layer III only
        let bi = Int(b[i + 2] >> 4), si = Int(b[i + 2] >> 2) & 3, pad = Int(b[i + 2] >> 1) & 1
        guard bi != 0, bi != 15, si != 3 else { return nil }                 // free format and bad index are not frames
        let kbps = (ver == 3 ? bitrates1 : bitrates2)[bi], sr = rates[ver][si]
        let mpeg1 = ver == 3
        let len = (mpeg1 ? 144 : 72) * kbps * 1000 / sr + pad
        return Header(length: len, samples: mpeg1 ? 1152 : 576, sampleRate: sr)
    }

    /// The offset of the first position that starts a run of frames (three in a row, or to the end of the data); nil when there is none.
    public static func firstFrame(in data: Data) -> Int? {
        data.withUnsafeBytes { raw -> Int? in
            let b = raw.bindMemory(to: UInt8.self)
            var i = 0
            while i + 4 <= b.count {
                if b[i] == 0xFF, b[i + 1] & 0xE0 == 0xE0, header(b, i) != nil {
                    var j = i, run = 0
                    while let hh = header(b, j) { run += 1; j += hh.length; if run >= 3 || j >= b.count { break } }
                    if run >= 3 || (run >= 1 && j + 4 > b.count && j <= b.count) { return i }
                }
                i += 1
            }
            return nil
        }
    }

    public func align(_ window: Data) -> Data? {
        guard let i = Self.firstFrame(in: window) else { return nil }
        return window.subdata(in: window.startIndex.advanced(by: i)..<window.endIndex)
    }

    /// Whole frames for [from, to), with two frames before `from` (the bit reservoir: they decode as silence when their own data is missing,
    /// so the clip's first sound is intact).
    public func cut(_ aligned: Data, from: Double, to: Double) -> Data? {
        aligned.withUnsafeBytes { raw -> Data? in
            let b = raw.bindMemory(to: UInt8.self)
            var offsets: [Int] = [], times: [Double] = []
            var i = 0, t = 0.0
            while let h = Self.header(b, i), i + h.length <= b.count { offsets.append(i); times.append(t); i += h.length; t += Double(h.samples) / Double(h.sampleRate) }
            offsets.append(i)
            guard offsets.count > 1 else { return nil }
            let n = offsets.count - 1
            let first = (times.lastIndex(where: { $0 <= from }) ?? 0)
            let lastEx = times.firstIndex(where: { $0 >= to }) ?? n
            let a = max(0, first - 2)
            guard lastEx > first else { return nil }
            return Data(bytes: b.baseAddress! + offsets[a], count: offsets[lastEx] - offsets[a])
        }
    }
}

// MARK: The locator

public final class ClipLocator: ClipLocating, @unchecked Sendable {
    public static let shared = ClipLocator()
    public let fetcher: ClipRangeFetching
    public let decoder: ClipDecoding
    public let container: ClipContainer
    public let directory: URL
    /// Seconds either side of the stored clip that the window covers (live DAI pre-roll shifts up to +246 s observed; 300 s covers 5 min each side).
    public var margin = 300.0
    public var fetchDeadline: TimeInterval = 90
    /// One window never exceeds this (32 MiB, covering 15-minute clips plus margins even at 256 kbps).
    public static let maxWindowBytes = 32 << 20
    public var log: @Sendable (String) -> Void = { print($0) }

    public init(fetcher: ClipRangeFetching = URLSessionClipFetcher(), decoder: ClipDecoding = AVClipDecoder(), container: ClipContainer = Mp3Container(), directory: URL? = nil) {
        self.fetcher = fetcher; self.decoder = decoder; self.container = container
        self.directory = directory ?? FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("autoradio-clips", isDirectory: true)
        try? FileManager.default.removeItem(at: self.directory)            // what a crash left behind
        try? FileManager.default.createDirectory(at: self.directory, withIntermediateDirectories: true)
    }

    private func path(_ id: String, _ ext: String) -> URL { directory.appendingPathComponent(id.filter { $0.isLetter || $0.isNumber || $0 == "-" } + "." + ext) }
    /// Sign-out: every window file the locator holds.
    public func wipe() {
        try? FileManager.default.removeItem(at: directory)
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    }
    public func discard(_ clip: PodcastClip) { try? FileManager.default.removeItem(at: path(clip.clipID, container.fileExtension)) }

    public func locate(_ clip: PodcastClip) async -> ClipLocation {
        guard let rec = clip.fingerprint, clip.isRelocatable,
              let head = ClipFingerprint.unpack(rec.head), let tail = ClipFingerprint.unpack(rec.tail) else { return refuse(clip, "the clip has no usable fingerprint") }
        let t0 = Date()
        func ms(_ since: Date) -> Int { Int(Date().timeIntervalSince(since) * 1000) }
        // The RECORD's bounds, never the clip's top-level times: margin before its start to margin after its END (a clip longer than the margin
        // has its tail beyond start + margin). One window; capped at maxWindowBytes (the longest live clip, 898.6 s, is far below it).
        let from = max(0, rec.start - margin), to = rec.end + margin
        var hi = rec.byte(at: to)
        if rec.fileBytes > 0 { hi = min(hi, Int(rec.fileBytes) - 1) }
        let lo = rec.byte(at: from)
        hi = min(hi, lo + Self.maxWindowBytes - 1)
        guard hi > lo else { return refuse(clip, "the window is empty") }

        var raw: Data
        do { raw = try await fetcher.fetch(url: clip.audioURL, range: lo...hi, deadline: fetchDeadline) }
        catch { return refuse(clip, "fetch failed (\(error))", fetchMs: ms(t0)) }
        let fetchMs = ms(t0)
        let resolved = (fetcher as? ClipURLReporting)?.resolvedURL(for: clip.audioURL)
        guard let aligned = container.align(raw) else { return refuse(clip, "no audio frame in the fetched bytes", bytes: raw.count, fetchMs: fetchMs) }
        raw = Data()

        let t1 = Date()
        let tmp = path("window-" + UUID().uuidString.prefix(8), container.fileExtension)
        let pcm: [Int16]
        do {
            try aligned.write(to: tmp)
            defer { try? FileManager.default.removeItem(at: tmp) }
            pcm = try decoder.pcm16k(file: tmp)
        } catch { return refuse(clip, "decode failed (\((error as NSError).localizedDescription))", bytes: aligned.count, fetchMs: fetchMs, decodeMs: ms(t1)) }
        let decodeMs = ms(t1)

        let t2 = Date()
        // Frame hop is 1600 samples (100 ms) while frameLen is 1024 samples (64 ms), leaving a 36 ms gap between frames:
        // an arbitrary DAI ad length can shift the served audio by ~50 ms (half a hop), dropping correlation from ~0.97 to ~0.68.
        // Try phase 0 first (zero extra cost when both ends are `found` and agree); otherwise probe 25 ms quarter-hop phases (800, 400, 1200)
        // and prefer the highest-scoring aligned phase (always preferring a strong both-found match over a weaker joint match).
        var bestH: ClipFingerprint.Match?
        var bestT: ClipFingerprint.Match?
        var bestPhase = 0
        var bestRefusal: String? = "the window is shorter than the fingerprint"
        var bestScore = -1.0
        for phase in [0, ClipFingerprint.hop / 2, ClipFingerprint.hop / 4, (ClipFingerprint.hop * 3) / 4] {
            guard pcm.count > phase + ClipFingerprint.frameLen else { continue }
            let slice = phase == 0 ? pcm : Array(pcm[phase...])
            let track = ClipFingerprint.track(slice)
            guard let ch = ClipFingerprint.locate(template: head, in: track),
                  let ct = ClipFingerprint.locate(template: tail, in: track) else { continue }
            let phaseSec = Double(phase) / Double(ClipFingerprint.sampleRate)
            let offH = ch.seconds + phaseSec - rec.headAt
            let offT = ct.seconds + phaseSec - rec.tailAt
            let ref = Self.jointRefusal(head: ch, tail: ct, offHead: offH, offTail: offT)
            let score = min(ch.peak, ct.peak)
            if ref == nil && ch.found && ct.found {
                bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = nil
                break
            }
            if ref == nil && (bestRefusal != nil || score > bestScore) {
                bestScore = score; bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = nil
            } else if bestRefusal != nil && score > bestScore {
                bestScore = score; bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = ref
            }
        }
        let fpMs = ms(t2)
        guard let h = bestH, let t = bestT else {
            return refuse(clip, "the window is shorter than the fingerprint", bytes: aligned.count, fetchMs: fetchMs, decodeMs: decodeMs, fpMs: fpMs)
        }
        let phaseSec = Double(bestPhase) / Double(ClipFingerprint.sampleRate)
        // Spec section 2: off = window_t0 + pos/10 + phase - head_at (tail_at); played from head_at + off_head to tail_at + 12 + off_tail.
        let offHead = h.seconds + phaseSec - rec.headAt
        let est = from + offHead
        func fail(_ why: String) -> ClipLocation { refuse(clip, why, bytes: aligned.count, fetchMs: fetchMs, decodeMs: decodeMs, fpMs: fpMs, h: h, t: t, offset: est) }
        if let why = bestRefusal { return fail(why) }
        let s0 = h.seconds + phaseSec, s1 = t.seconds + phaseSec + Double(tail.count / ClipFingerprint.bands) / ClipFingerprint.fps, length = s1 - s0
        guard length > 0, s1 <= Double(pcm.count) / 16_000 + 0.2 else { return fail("the clip runs past the window") }
        guard let bytes = container.cut(aligned, from: s0, to: s1) else { return fail("no whole frames for the clip") }
        if Task.isCancelled { return refuse(clip, "cancelled") }             // a wipe mid-locate leaves no orphan cut file for the next account
        let file = path(clip.clipID, container.fileExtension)
        do { try bytes.write(to: file) } catch { return fail("could not keep the clip (\((error as NSError).localizedDescription))") }
        log("AUTORADIO clip locate id=\(clip.clipID) bytes=\(aligned.count) fetch_ms=\(fetchMs) decode_ms=\(decodeMs) fp_ms=\(fpMs) head_peak=\(f(h.peak)) head_margin=\(f(h.margin)) tail_peak=\(f(t.peak)) offset_s=\(f(est)) ok=true why=")
        let clipEnd = max(0, rec.start + est + length)
        return .located(LocatedClip(file: file, seconds: length, offsetSeconds: est, bytes: bytes.count, resolvedURL: resolved, clipEndInEpisode: clipEnd))
    }

    /// The weaker end of a joint match when the other end is `found`: still a clear peak with room over its runner-up.
    public static let weakPeak = 0.68, weakMargin = 0.15
    /// Symmetric joint match when neither end alone clears 0.80 (e.g. re-encoded CDN feed) but both independently clear 0.72/0.18 and agree within `agreeSeconds`.
    public static let symmetricPeak = 0.72, symmetricMargin = 0.18

    /// nil when head and tail together locate the clip, else why not. Accepts:
    ///   1) both ends `found` and offsets agree within `agreeSeconds`,
    ///   2) one end `found`, the other at least `(weakPeak, weakMargin)`, and offsets agree within `agreeSeconds`, or
    ///   3) both ends at least `(symmetricPeak, symmetricMargin)` and offsets agree within `agreeSeconds`.
    /// Ends that disagree by more than `agreeSeconds` are always refused (an ad inside the clip), whatever their peaks.
    static func jointRefusal(head h: ClipFingerprint.Match, tail t: ClipFingerprint.Match, offHead: Double, offTail: Double) -> String? {
        let gap = abs(offHead - offTail)
        let agree = gap <= ClipFingerprint.agreeSeconds
        if h.found && t.found {
            return agree ? nil : "head and tail disagree by \(String(format: "%.1f", gap)) s (something is inside the clip)"
        }
        if h.found || t.found {
            let weak = h.found ? t : h
            let end = h.found ? "tail" : "head"
            guard weak.peak >= weakPeak, weak.margin >= weakMargin else { return "the \(end) of the clip is not in the window" }
            guard agree else { return "head and tail disagree by \(String(format: "%.1f", gap)) s (something is inside the clip)" }
            return nil
        }
        if h.peak >= symmetricPeak && h.margin >= symmetricMargin && t.peak >= symmetricPeak && t.margin >= symmetricMargin {
            return agree ? nil : "head and tail disagree by \(String(format: "%.1f", gap)) s (something is inside the clip)"
        }
        return h.peak <= t.peak ? "the head of the clip is not in the window" : "the tail of the clip is not in the window"
    }

    private func f(_ v: Double) -> String { String(format: "%.2f", v) }

    private func refuse(_ clip: PodcastClip, _ why: String, bytes: Int = 0, fetchMs: Int = 0, decodeMs: Int = 0, fpMs: Int = 0,
                        h: ClipFingerprint.Match? = nil, t: ClipFingerprint.Match? = nil, offset: Double = 0) -> ClipLocation {
        log("AUTORADIO clip locate id=\(clip.clipID) bytes=\(bytes) fetch_ms=\(fetchMs) decode_ms=\(decodeMs) fp_ms=\(fpMs) head_peak=\(f(h?.peak ?? 0)) head_margin=\(f(h?.margin ?? 0)) tail_peak=\(f(t?.peak ?? 0)) offset_s=\(f(offset)) ok=false why=\(why)")
        return .refused(why)
    }
}
