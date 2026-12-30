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

    /// nil when the row is unusable (no id, no https audio, an empty or negative range).
    public static func parse(_ o: [String: Any]) -> PodcastClip? {
        guard let id = o["clip_id"] as? String, !id.isEmpty,
              let a = (o["audio_url"] as? String).flatMap(URL.init(string:)), let scheme = a.scheme?.lowercased(), scheme == "https", a.host != nil,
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
    /// Seconds in the fingerprinted file for a byte (the inverse of `byte(at:)`).
    public func seconds(atByte byte: Int) -> Double {
        let rate = Double(bitrateKbps) * 125
        return rate > 0 ? Double(byte - firstFrameOffset) / rate : 0
    }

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
/// A fetcher that can report the final URL a request landed on (redirects followed) and the live total file size in its
/// `Content-Range` (206 `bytes lo-hi/total` or 416 `bytes */total`). Fetchers that cannot (test doubles) need only ClipRangeFetching.
public protocol ClipURLReporting: Sendable {
    func resolvedURL(for url: URL) -> URL?
    func totalBytes(for url: URL) -> Int64?
}
public extension ClipURLReporting {
    func totalBytes(for url: URL) -> Int64? { nil }
}

/// The live total length each requested URL reported in `Content-Range`.
final class ClipTotalBox: @unchecked Sendable {
    private let lock = NSLock()
    private var totals: [String: Int64] = [:]
    func clear(_ from: URL) { lock.lock(); totals.removeValue(forKey: from.absoluteString); lock.unlock() }
    func set(_ from: URL, _ total: Int64) { lock.lock(); totals[from.absoluteString] = total; lock.unlock() }
    func get(_ from: URL) -> Int64? { lock.lock(); defer { lock.unlock() }; return totals[from.absoluteString] }
}

/// One ranged GET, collected in whole chunks (a per-byte `AsyncBytes` loop took 29.8 s for 7.68 MB: 7.7M async iterations). The response callback
/// refuses anything but 206 before any body arrives (a host that ignores the range would send the whole file); data stops at the range length.
final class ClipChunkCollector: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    enum Outcome { case done(Data), failed(ClipFetchError, transient: Bool) }
    private let lock = NSLock()
    private let limit: Int
    private let onLanded: @Sendable (URL) -> Void
    private let onTotal: @Sendable (Int64) -> Void
    private var data = Data()
    private var finished = false
    private var redirectCount = 0
    private var continuation: CheckedContinuation<Outcome, Never>?
    private var early: Outcome?
    private weak var task: URLSessionTask?
    init(limit: Int, onLanded: @escaping @Sendable (URL) -> Void, onTotal: @escaping @Sendable (Int64) -> Void) {
        self.limit = limit; self.onLanded = onLanded; self.onTotal = onTotal; data.reserveCapacity(min(limit, 32 << 20))
    }

    /// Upper bound on an accepted `Content-Range` total (1 TiB): bounds hostile headers and prevents shift-window overflow.
    static let maxPlausibleTotalBytes: Int64 = 1 << 40

    /// The concrete total in a `Content-Range` header (`bytes 0-99/12345` or `bytes */9876`); nil for `*`, implausible (> 1 TiB), or malformed values.
    static func contentRangeTotal(_ value: String?) -> Int64? {
        guard let header = value?.trimmingCharacters(in: .whitespacesAndNewlines) else { return nil }
        let fields = header.split(separator: " ", maxSplits: 1, omittingEmptySubsequences: true)
        guard fields.count == 2, fields[0].lowercased() == "bytes" else { return nil }
        let rangeAndTotal = String(fields[1]).trimmingCharacters(in: .whitespaces)
        let slash = rangeAndTotal.split(separator: "/", omittingEmptySubsequences: false)
        guard slash.count == 2 else { return nil }
        let range = String(slash[0]).trimmingCharacters(in: .whitespaces)
        let totalText = String(slash[1]).trimmingCharacters(in: .whitespaces)
        guard let total = decimal(totalText), total > 0, total <= maxPlausibleTotalBytes else { return nil }
        if range == "*" { return total }
        let bounds = range.split(separator: "-", omittingEmptySubsequences: false)
        guard bounds.count == 2, let lo = decimal(String(bounds[0])), let hi = decimal(String(bounds[1])), hi >= lo else { return nil }
        return total
    }
    private static func decimal(_ s: String) -> Int64? {
        guard !s.isEmpty, s.utf8.allSatisfy({ $0 >= 48 && $0 <= 57 }) else { return nil }
        return Int64(s)
    }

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

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        lock.lock()
        redirectCount += 1
        let count = redirectCount
        lock.unlock()
        guard count <= 8,
              let next = request.url,
              next.scheme?.lowercased() == "https",
              next.host != nil else {
            completionHandler(nil)
            finish(.failed(.transport("redirect refused"), transient: false))
            return
        }
        completionHandler(request)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse, completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
        let http = response as? HTTPURLResponse
        let code = http?.statusCode ?? 0
        if code == 206 || code == 416, let total = Self.contentRangeTotal(http?.value(forHTTPHeaderField: "Content-Range")) {
            onTotal(total)
        }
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
    private let totals = ClipTotalBox()
    public init(session: URLSession = .shared) { self.session = session }
    public func resolvedURL(for url: URL) -> URL? { urls.get(url) }
    public func totalBytes(for url: URL) -> Int64? { totals.get(url) }

    private func attempt(url: URL, range: ClosedRange<Int>, timeout: TimeInterval) async -> ClipChunkCollector.Outcome {
        guard url.scheme?.lowercased() == "https", url.host != nil else {
            return .failed(.transport("non-https url"), transient: false)
        }
        totals.clear(url)
        var req = URLRequest(url: url)
        req.setValue("bytes=\(range.lowerBound)-\(range.upperBound)", forHTTPHeaderField: "Range")
        req.timeoutInterval = timeout
        let box = urls, totalBox = totals
        let collector = ClipChunkCollector(limit: range.count, onLanded: { box.set(url, $0) }, onTotal: { totalBox.set(url, $0) })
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
        // Matches AndroidClipDecoder MAX_CLIP_PCM_SAMPLES (30 min at 16 kHz = 1800 s),
        // covering clips up to 15 min plus ±300 s search margins.
        let maxClipPcmSamples = 16_000 * 60 * 30
        let est = max(0, min(maxClipPcmSamples, Int(Double(f.length) / inFmt.sampleRate * 16_000) + 32_000))
        var out = [Int16](); out.reserveCapacity(est)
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
                let count = Int(outBuf.frameLength)
                if out.count + count > maxClipPcmSamples {
                    throw NSError(domain: "clip.decode", code: 3, userInfo: [NSLocalizedDescriptionKey: "decoded pcm exceeds bound"])
                }
                for i in 0..<count { out.append(Int16(max(-32768, min(32767, (p[i] * 32768).rounded())))) }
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

    private struct PassResult {
        enum Outcome {
            case located(LocatedClip)
            /// A non-cancellation miss a file-size shift may repair: head/tail absent, clip past the window, or a 416 on a shrunk file.
            case miss(String)
            case refused(String)
        }
        var outcome: Outcome
        var bytes = 0
        var fetchMs = 0
        var decodeMs = 0
        var fpMs = 0
        var h: ClipFingerprint.Match?
        var t: ClipFingerprint.Match?
        var offset = 0.0
        var resolved: URL?
        var liveTotalBytes: Int64?
        var isRetryableMiss: Bool { if case .miss = outcome { return true }; return false }
    }

    public func locate(_ clip: PodcastClip) async -> ClipLocation {
        guard let rec = clip.fingerprint, clip.isRelocatable,
              let head = ClipFingerprint.unpack(rec.head), let tail = ClipFingerprint.unpack(rec.tail) else { return refuse(clip, "the clip has no usable fingerprint") }
        let t0 = Date()
        // The RECORD's bounds, never the clip's top-level times: margin before its start to margin after its END (a clip longer than the margin
        // has its tail beyond start + margin). One window; capped at maxWindowBytes (the longest live clip, 898.6 s, is far below it).
        // The live served file can be larger than the fingerprinted file (DAI ad insertion): never clamp the request to rec.fileBytes here.
        let baseFrom = max(0, rec.start - margin), baseTo = rec.end + margin
        let lo = rec.byte(at: baseFrom)
        var hi = rec.byte(at: baseTo)
        hi = min(hi, lo + Self.maxWindowBytes - 1)
        guard hi > lo else { return refuse(clip, "the window is empty") }

        var result = await runWindow(clip: clip, rec: rec, head: head, tail: tail, lo: lo, hi: hi, from: baseFrom, deadline: fetchDeadline)
        var shiftedDelta: Int64? = nil
        // A DAI-inserted or expired ad changes the live total file size (from Content-Range). If pass 1 missed and the observed total
        // drifted by at least 64 KiB (within a plausible file size), one shifted window recovers the clip at its live episode timestamp.
        if result.isRetryableMiss, !Task.isCancelled, let liveTotal = result.liveTotalBytes,
           liveTotal > 0, liveTotal <= ClipChunkCollector.maxPlausibleTotalBytes, rec.fileBytes > 0 {
            let delta = liveTotal - rec.fileBytes
            if abs(delta) >= 65_536 {
                let (rawLo2, loOv) = Int64(rec.byte(at: baseFrom)).addingReportingOverflow(delta)
                let (rawHi2, hiOv) = Int64(rec.byte(at: baseTo)).addingReportingOverflow(delta)
                let lo2_64 = loOv ? 0 : max(Int64(0), rawLo2)
                let (maxHi2, maxOv) = lo2_64.addingReportingOverflow(Int64(Self.maxWindowBytes - 1))
                let lastLiveByte = liveTotal - 1
                let hi2_64 = min(lastLiveByte, min(hiOv ? lastLiveByte : rawHi2, maxOv ? lastLiveByte : maxHi2))
                if !loOv, hi2_64 > lo2_64, let lo2 = Int(exactly: lo2_64), let hi2 = Int(exactly: hi2_64) {
                    let from2 = max(0, rec.seconds(atByte: lo2))
                    let remaining = fetchDeadline - Date().timeIntervalSince(t0)
                    if (lo2 != lo || hi2 != hi), remaining > 0 {
                        shiftedDelta = delta
                        result = await runWindow(clip: clip, rec: rec, head: head, tail: tail, lo: lo2, hi: hi2, from: from2, deadline: remaining)
                    }
                }
            }
        }
        let shiftField = shiftedDelta.map { " shifted_delta_bytes=\($0)" } ?? ""
        switch result.outcome {
        case .located(let located):
            log("AUTORADIO clip locate id=\(clip.clipID) bytes=\(result.bytes) fetch_ms=\(result.fetchMs) decode_ms=\(result.decodeMs) fp_ms=\(result.fpMs) head_peak=\(f(result.h?.peak ?? 0)) head_margin=\(f(result.h?.margin ?? 0)) tail_peak=\(f(result.t?.peak ?? 0)) offset_s=\(f(result.offset))\(shiftField) ok=true why=")
            return .located(located)
        case .miss(let why), .refused(let why):
            return refuse(clip, why, bytes: result.bytes, fetchMs: result.fetchMs, decodeMs: result.decodeMs, fpMs: result.fpMs,
                          h: result.h, t: result.t, offset: result.offset, shiftedDeltaBytes: shiftedDelta)
        }
    }

    /// One ranged window: fetch, align, decode and match the clip's head and tail, cutting the kept file on success.
    private func runWindow(clip: PodcastClip, rec: ClipFingerprintRecord, head: [UInt8], tail: [UInt8],
                           lo: Int, hi: Int, from: Double, deadline: TimeInterval) async -> PassResult {
        let t0 = Date()
        func ms(_ since: Date) -> Int { Int(Date().timeIntervalSince(since) * 1000) }
        let reporting = fetcher as? ClipURLReporting
        func result(_ outcome: PassResult.Outcome, bytes: Int = 0, fetchMs: Int, decodeMs: Int = 0, fpMs: Int = 0,
                    h: ClipFingerprint.Match? = nil, t: ClipFingerprint.Match? = nil, offset: Double = 0,
                    resolved: URL? = nil, liveTotal: Int64? = nil) -> PassResult {
            PassResult(outcome: outcome, bytes: bytes, fetchMs: fetchMs, decodeMs: decodeMs, fpMs: fpMs,
                       h: h, t: t, offset: offset, resolved: resolved, liveTotalBytes: liveTotal)
        }

        var raw: Data
        do { raw = try await fetcher.fetch(url: clip.audioURL, range: lo...hi, deadline: deadline) }
        catch {
            let liveTotal = reporting?.totalBytes(for: clip.audioURL)
            let resolved = reporting?.resolvedURL(for: clip.audioURL)
            let why = "fetch failed (\(error))"
            var outcome = PassResult.Outcome.refused(why)
            if let fe = error as? ClipFetchError, case .status(416) = fe, let liveTotal, rec.fileBytes > 0, liveTotal < rec.fileBytes {
                outcome = .miss(why)                                          // the file shrank; a backward-shifted window can fit
            }
            return result(outcome, fetchMs: ms(t0), resolved: resolved, liveTotal: liveTotal)
        }
        let fetchMs = ms(t0)
        let resolved = reporting?.resolvedURL(for: clip.audioURL)
        let liveTotal = reporting?.totalBytes(for: clip.audioURL)
        guard let aligned = container.align(raw) else {
            return result(.miss("no audio frame in the fetched bytes"), bytes: raw.count, fetchMs: fetchMs, resolved: resolved, liveTotal: liveTotal)
        }
        raw = Data()

        let t1 = Date()
        let tmp = path("window-" + UUID().uuidString.prefix(8), container.fileExtension)
        let pcm: [Int16]
        do {
            try aligned.write(to: tmp)
            defer { try? FileManager.default.removeItem(at: tmp) }
            pcm = try decoder.pcm16k(file: tmp)
        } catch {
            return result(.refused("decode failed (\((error as NSError).localizedDescription))"), bytes: aligned.count, fetchMs: fetchMs, decodeMs: ms(t1), resolved: resolved, liveTotal: liveTotal)
        }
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
            return result(.miss("the window is shorter than the fingerprint"), bytes: aligned.count, fetchMs: fetchMs, decodeMs: decodeMs, fpMs: fpMs, resolved: resolved, liveTotal: liveTotal)
        }
        let phaseSec = Double(bestPhase) / Double(ClipFingerprint.sampleRate)
        // Spec section 2: off = window_t0 + pos/10 + phase - head_at (tail_at); played from head_at + off_head to tail_at + 12 + off_tail.
        let offHead = h.seconds + phaseSec - rec.headAt
        let est = from + offHead
        func fail(_ why: String, retryable: Bool) -> PassResult {
            result(retryable ? .miss(why) : .refused(why), bytes: aligned.count, fetchMs: fetchMs, decodeMs: decodeMs, fpMs: fpMs,
                   h: h, t: t, offset: est, resolved: resolved, liveTotal: liveTotal)
        }
        if let why = bestRefusal {
            let retryable = why == "the head of the clip is not in the window" || why == "the tail of the clip is not in the window"
            return fail(why, retryable: retryable)
        }
        let s0 = h.seconds + phaseSec, s1 = t.seconds + phaseSec + Double(tail.count / ClipFingerprint.bands) / ClipFingerprint.fps, length = s1 - s0
        guard length > 0, s1 <= Double(pcm.count) / 16_000 + 0.2 else { return fail("the clip runs past the window", retryable: true) }
        guard let bytes = container.cut(aligned, from: s0, to: s1) else { return fail("no whole frames for the clip", retryable: false) }
        if Task.isCancelled {
            return result(.refused("cancelled"), bytes: aligned.count, fetchMs: fetchMs, decodeMs: decodeMs, fpMs: fpMs,
                          h: h, t: t, offset: est, resolved: resolved, liveTotal: liveTotal)             // a wipe mid-locate leaves no orphan cut file
        }
        let file = path(clip.clipID, container.fileExtension)
        do { try bytes.write(to: file) } catch { return fail("could not keep the clip (\((error as NSError).localizedDescription))", retryable: false) }
        let clipEnd = max(0, rec.start + est + length)
        let located = LocatedClip(file: file, seconds: length, offsetSeconds: est, bytes: bytes.count, resolvedURL: resolved, clipEndInEpisode: clipEnd)
        return result(.located(located), bytes: aligned.count, fetchMs: fetchMs, decodeMs: decodeMs, fpMs: fpMs,
                      h: h, t: t, offset: est, resolved: resolved, liveTotal: liveTotal)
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
                        h: ClipFingerprint.Match? = nil, t: ClipFingerprint.Match? = nil, offset: Double = 0,
                        shiftedDeltaBytes: Int64? = nil) -> ClipLocation {
        let shiftField = shiftedDeltaBytes.map { " shifted_delta_bytes=\($0)" } ?? ""
        log("AUTORADIO clip locate id=\(clip.clipID) bytes=\(bytes) fetch_ms=\(fetchMs) decode_ms=\(decodeMs) fp_ms=\(fpMs) head_peak=\(f(h?.peak ?? 0)) head_margin=\(f(h?.margin ?? 0)) tail_peak=\(f(t?.peak ?? 0)) offset_s=\(f(offset))\(shiftField) ok=false why=\(why)")
        return .refused(why)
    }
}
