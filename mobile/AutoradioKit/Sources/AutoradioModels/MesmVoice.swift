import Foundation
import JavaScriptCore
import AutoradioKit

// Native local Mesm voices on iOS. The publisher ships a JavaScript text
// front end and import-free WebAssembly engines plus .pdn weights, with no
// native iOS library. This runs the unmodified publisher modules inside an
// in-process JavaScriptCore context (no WKWebView/WebContent process) and
// returns 24 kHz mono Float32 PCM to AutoradioKit's voice pipeline. The
// compact cast (Heart, Miles, Maeve, Hadley) is bundled; all files are read
// from verified app resources by the native block __mesmReadBase64(path).
//
// Memory: one JSContext and one Heart/front-end runtime are shared by all
// voices (only one Phonon engine is created per installed Phonon voice), so
// Rotating voices does not duplicate the Heart engine; matches mesm-tts.ts.

public enum MesmError: Error, CustomStringConvertible, LocalizedError {
    case resourcesMissing(String)
    case bundleMissing(String)
    case voiceNotInstalled(String)
    case script(String)
    case timedOut(String)
    case noAudio(String)
    public var description: String {
        switch self {
        case .resourcesMissing(let m): return "Mesm resources are missing (\(m))"
        case .bundleMissing(let m): return "Mesm glue is missing (\(m))"
        case .voiceNotInstalled(let v): return "Mesm voice \(v) is not installed on this phone"
        case .script(let m): return "Mesm engine error: \(m)"
        case .timedOut(let m): return "Mesm engine timed out: \(m)"
        case .noAudio(let m): return "Mesm made no sound: \(m)"
        }
    }
    public var errorDescription: String? { description }
}

public enum MesmResources {
    /// The checked asset tree {v3,pv,voices,LICENSE,NOTICE} and the generated JS glue, which stays outside that tree:
    /// the signed app has ExactResources/Resources/Mesm (verified assets) and ExactResources/Resources/MesmGlue/mesm.bundle.js.
    public static func locate() -> (root: URL, assets: URL, bundle: URL)? {
        let fm = FileManager.default
        let main = Bundle.main.bundleURL
        var assetCandidates: [URL] = []
        var envRoot: URL?
        if let env = ProcessInfo.processInfo.environment["MESM_RESOURCE_ROOT"], !env.isEmpty {
            let r = URL(fileURLWithPath: env, isDirectory: true)
            envRoot = r
            assetCandidates.append(r.appendingPathComponent("Mesm", isDirectory: true))
            assetCandidates.append(r)
            assetCandidates.append(r.appendingPathComponent("ExactResources/Resources/Mesm", isDirectory: true))
        }
        assetCandidates.append(main.appendingPathComponent("ExactResources/Resources/Mesm", isDirectory: true))
        assetCandidates.append(main.appendingPathComponent("Resources/Mesm", isDirectory: true))
        assetCandidates.append(main.appendingPathComponent("Mesm", isDirectory: true))
        if let res = Bundle.main.resourceURL {
            assetCandidates.append(res.appendingPathComponent("ExactResources/Resources/Mesm", isDirectory: true))
            assetCandidates.append(res.appendingPathComponent("Resources/Mesm", isDirectory: true))
            assetCandidates.append(res.appendingPathComponent("Mesm", isDirectory: true))
        }
        func validAssets(_ dir: URL) -> Bool {
            fm.fileExists(atPath: dir.appendingPathComponent("v3/models/v3.pdn").path)
                && fm.fileExists(atPath: dir.appendingPathComponent("v3/frontend/tokenizer.json").path)
        }
        func validBundle(_ u: URL) -> Bool {
            guard let attrs = try? fm.attributesOfItem(atPath: u.path),
                  let size = attrs[.size] as? NSNumber else { return false }
            return size.intValue > 0
        }
        var seen = Set<String>()
        let parent = { (assets: URL) -> URL in assets.deletingLastPathComponent() }
        for assets in assetCandidates where validAssets(assets) {
            if seen.contains(assets.path) { continue }
            seen.insert(assets.path)
            let p = parent(assets)
            var bundles: [URL] = [
                p.appendingPathComponent("MesmGlue/mesm.bundle.js"),
                p.appendingPathComponent("glue/mesm.bundle.js"),
                p.appendingPathComponent("mesm.bundle.js"),
            ]
            if let e = envRoot {
                bundles.append(contentsOf: [
                    e.appendingPathComponent("MesmGlue/mesm.bundle.js"),
                    e.appendingPathComponent("glue/mesm.bundle.js"),
                    e.appendingPathComponent("mesm.bundle.js"),
                ])
            }
            if let b = bundles.first(where: validBundle) {
                return (p, assets, b)
            }
        }
        return nil
    }
}

public enum MesmCast {
    /// The compact rotation cast bundled in the app (shared COMPACT_ROTATION_CAST).
    public static let bundled: [String] = VoiceCatalog.bundledMesmCast
    public static let labels: [String: String] = [
        "heart": "Heart", "miles": "Miles", "maeve": "Maeve", "hadley": "Hadley",
        "wren": "Wren", "everly": "Everly", "trevor": "Trevor", "bryony": "Bryony",
        "edwin": "Edwin", "hugh": "Hugh",
    ]
    public static func normalized(_ raw: String) -> String {
        let v = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return labels[v] != nil ? v : "heart"
    }
}

/// Per-voice level and join settings, matching `voice-choice.ts` `VOICES` (the publisher's voices.json).
struct MesmVoiceProfile: Sendable {
    var gainDb: Double
    var leadingSilenceMs: Double
    var trailingGapScale: Double
    private static let profiles: [String: MesmVoiceProfile] = [
        "heart": .init(gainDb: 2.4, leadingSilenceMs: 20, trailingGapScale: 1),
        "wren": .init(gainDb: 1.4, leadingSilenceMs: 20, trailingGapScale: 0.787),
        "everly": .init(gainDb: 1.7, leadingSilenceMs: 20, trailingGapScale: 0.741),
        "hadley": .init(gainDb: 2.2, leadingSilenceMs: 20, trailingGapScale: 0.496),
        "miles": .init(gainDb: 2.8, leadingSilenceMs: 20, trailingGapScale: 0.597),
        "trevor": .init(gainDb: 1.2, leadingSilenceMs: 20, trailingGapScale: 0.905),
        "bryony": .init(gainDb: 0.1, leadingSilenceMs: 20, trailingGapScale: 0.75),
        "maeve": .init(gainDb: 1.4, leadingSilenceMs: 20, trailingGapScale: 0.756),
        "edwin": .init(gainDb: -1.8, leadingSilenceMs: 20, trailingGapScale: 0.92),
        "hugh": .init(gainDb: -1.8, leadingSilenceMs: 20, trailingGapScale: 0.898),
    ]
    static func forVoice(_ raw: String) -> MesmVoiceProfile {
        profiles[MesmCast.normalized(raw)] ?? profiles["heart"]!
    }
}

/// Text and level rules mirrored from `mobile/AutoradioLab/mesm-tts.ts` (`splitSentences`, `joinSentence`,
/// `applyVoiceGainAndJoins`, `hasWords`, `firstLoud`) so native output matches the Web adapter.
enum MesmText {
    static let sampleRate = 24_000
    static let frame = 240
    static let silentPeak: Float = 0.005
    private static let abbrev = try! NSRegularExpression(pattern: #"(?:^|[\s"“(])(?:Mr|Mrs|Ms|Dr|St|Jr|Sr|Prof|Rev|Gen|Gov|Sen|Rep|Capt|Lt|Col|Sgt|Adm|Mt|Ft|No|Nos|vs|etc|Inc|Ltd|Co|Corp|Bros|Jan|Feb|Mar|Apr|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec|[A-Z]|(?:[A-Za-z]\.)+[A-Za-z])\.$"#)

    static func hasWords(_ s: String) -> Bool {
        s.unicodeScalars.contains { sc in
            switch sc.properties.generalCategory {
            case .uppercaseLetter, .lowercaseLetter, .titlecaseLetter, .modifierLetter, .otherLetter,
                 .decimalNumber, .letterNumber, .otherNumber: return true
            default: return false
            }
        }
    }

    static func firstLoud(_ y: [Float]) -> Int? {
        for (i, s) in y.enumerated() {
            let a = abs(s)
            if a >= silentPeak && a != .infinity { return i }
        }
        return nil
    }

    static func splitSentences(_ text: String) -> [String] {
        let normalized = text.split(whereSeparator: { $0.isWhitespace }).joined(separator: " ")
        guard !normalized.isEmpty else { return [] }
        let chars = Array(normalized)
        let punct: Set<Character> = [".", "!", "?", "…"]
        let closers: Set<Character> = ["\"", "”", "’", "'", ")", "]"]
        func starter(_ c: Character) -> Bool {
            if c == "\"" || c == "“" || c == "(" { return true }
            guard c.unicodeScalars.count == 1 else { return false }
            let v = c.unicodeScalars.first!.value
            return (v >= 65 && v <= 90) || (v >= 48 && v <= 57)
        }
        var pieces: [String] = []
        var start = 0, i = 0
        while i < chars.count {
            if punct.contains(chars[i]) {
                var j = i + 1
                while j < chars.count && closers.contains(chars[j]) { j += 1 }
                var k = j
                while k < chars.count && chars[k].isWhitespace { k += 1 }
                if k > j && k < chars.count && starter(chars[k]) {
                    let part = String(chars[start..<j]).trimmingCharacters(in: .whitespacesAndNewlines)
                    if !part.isEmpty { pieces.append(part) }
                    start = k
                    i = k
                    continue
                }
            }
            i += 1
        }
        if start < chars.count {
            let part = String(chars[start...]).trimmingCharacters(in: .whitespacesAndNewlines)
            if !part.isEmpty { pieces.append(part) }
        }
        var out: [String] = []
        for p in pieces {
            if let last = out.last,
               abbrev.firstMatch(in: last, options: [], range: NSRange(location: 0, length: (last as NSString).length)) != nil {
                out[out.count - 1] = last + " " + p
            } else { out.append(p) }
        }
        return out
    }

    static func edges(_ y: [Float]) -> (Int, Int)? {
        guard y.count >= frame else { return nil }
        var db: [Double] = []
        db.reserveCapacity(y.count / frame)
        var o = 0
        while o + frame <= y.count {
            var sum = 0.0
            for i in o..<(o + frame) { let s = Double(y[i]); sum += s * s }
            db.append(10 * log10(sum / Double(frame) + 1e-12))
            o += frame
        }
        guard let peak = db.max() else { return nil }
        let floor = peak - 35
        guard let first = db.firstIndex(where: { $0 > floor }),
              let last = db.lastIndex(where: { $0 > floor }) else { return nil }
        return (first * frame, (last + 1) * frame)
    }

    private static func fadeIn(_ i: Int) -> Float { Float(i) / Float(frame - 1) }

    static func joinSentence(_ raw: [Float], index: Int, last: Bool, profile: MesmVoiceProfile) -> [Float] {
        var y = raw.map { $0.isFinite ? $0 : 0 }
        if profile.trailingGapScale != 1, let e = edges(y) {
            let lead = Int((profile.leadingSilenceMs / 1000.0 * Double(sampleRate)).rounded())
            if index > 0 && e.0 > lead {
                y = Array(y[(e.0 - lead)...])
                for k in 0..<min(frame, y.count) { y[k] *= fadeIn(k) }
            }
            let end = edges(y)?.1 ?? y.count
            let keep = Int(Double(y.count - end) * profile.trailingGapScale)
            if !last && keep < y.count - end {
                y = Array(y[0..<(end + keep)])
                for k in 0..<min(frame, y.count) { y[y.count - 1 - k] *= fadeIn(k) }
            }
        }
        let gain = pow(10.0, profile.gainDb / 20.0)
        for i in 0..<y.count {
            let s = Float(Double(y[i]) * gain)
            let a = abs(s)
            if a <= 0.9 { y[i] = s }
            else {
                let sign: Double = s < 0 ? -1 : (s > 0 ? 1 : 0)
                let lim = sign * (0.9 + 0.1 * tanh(Double(a - 0.9) / 0.1))
                y[i] = Float(max(-1.0, min(1.0, lim)))
            }
        }
        return y
    }
}

private final class CancelFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var value = false
    func cancel() { lock.lock(); value = true; lock.unlock() }
    var isCancelled: Bool { lock.lock(); defer { lock.unlock() }; return value }
}

/// One JSContext on one dedicated thread shared by every voice: one Heart/front-end runtime, one Phonon engine per voice
/// (created lazily). A serial GCD queue does not pin a JSContext to one OS thread across blocks, and JavaScriptCore's
/// VM/run-loop timers are thread-affine; the dedicated NSThread keeps every JS call and its RunLoop on that thread.
final class MesmWorker: @unchecked Sendable {
    let assets: URL
    let bundle: URL
    private let stateLock = NSLock()
    private let cond = NSCondition()
    private var pending: [() -> Void] = []
    private var threadStarted = false
    private var ctx: JSContext?
    private var lastError = ""

    private func ensureThread() {
        stateLock.lock(); defer { stateLock.unlock() }
        if threadStarted { return }
        threadStarted = true
        let t = Thread { [weak self] in
            guard let self else { return }
            while true {
                self.cond.lock()
                while self.pending.isEmpty { self.cond.wait() }
                let task = self.pending.removeFirst()
                self.cond.unlock()
                task()
            }
        }
        t.name = "choir.mesm.engine"
        t.qualityOfService = .userInitiated
        t.start()
    }

    private func enqueue(_ task: @escaping () -> Void) {
        cond.lock(); pending.append(task); cond.signal(); cond.unlock()
    }

    init(root: URL, assets: URL, bundle: URL) {
        self.assets = assets
        self.bundle = bundle
    }

    private func scriptString(_ text: String) -> String {
        if let d = try? JSONSerialization.data(withJSONObject: [text], options: []),
           let s = String(data: d, encoding: .utf8), s.count >= 2 {
            return String(s.dropFirst().dropLast())
        }
        return "\"\""
    }

    private func createContext() throws {
        let ctx = JSContext()!
        ctx.exceptionHandler = { [weak self] _, e in self?.lastError = e?.toString() ?? "JavaScript exception" }
        let assets = self.assets
        let read: @convention(block) (String) -> String = { path in
            var rel = path
            while rel.hasPrefix("/") { rel.removeFirst() }
            if rel.isEmpty || rel.contains("..") { return "" }
            let file = assets.appendingPathComponent(rel)
            guard let data = try? Data(contentsOf: file) else { return "" }
            return data.base64EncodedString()
        }
        ctx.setObject(unsafeBitCast(read, to: JSValue.self), forKeyedSubscript: "__mesmReadBase64" as NSString)
        let source = try String(contentsOf: bundle, encoding: .utf8)
        lastError = ""
        ctx.evaluateScript(source)
        if !lastError.isEmpty { let e = lastError; lastError = ""; throw MesmError.script(e) }
        self.ctx = ctx
    }

    private func resetContext() { ctx = nil; lastError = "" }

    private func pump(_ ctx: JSContext, what: String, timeout: TimeInterval, busy: String, cancelled: @escaping @Sendable () -> Bool) throws -> JSValue? {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if cancelled() { throw CancellationError() }
            RunLoop.current.run(until: Date().addingTimeInterval(0.005))
            if cancelled() { throw CancellationError() }
            if let err = ctx.evaluateScript("globalThis.\(busy)"), err.isBoolean, err.toBool() == false {
                if let e = ctx.evaluateScript("globalThis.__mesmErr"), !e.isNull, !e.isUndefined {
                    throw MesmError.script(e.toString() ?? "unknown error")
                }
                return ctx.evaluateScript("globalThis.__mesmOut")
            }
            let exc = ctx.evaluateScript("globalThis.__mesmErr")
            if let e = exc, !e.isNull, !e.isUndefined, let s = e.toString(), !s.isEmpty { throw MesmError.script(s) }
        }
        throw MesmError.timedOut(what)
    }

    /// Call only on the worker's dedicated thread.
    private func synthOnQueue(_ text: String, voice: String, rate: Float, cancelled: @escaping @Sendable () -> Bool) throws -> [Float] {
        if cancelled() { throw CancellationError() }
        if ctx == nil { try createContext() }
        guard let ctx else { throw MesmError.script("no JavaScript context") }
        let voiceJSON = scriptString(voice)
        let textJSON = scriptString(text)
        let speed = max(0.5, min(3.0, Double(rate)))
        let script = """
        globalThis.__mesmErr = null; globalThis.__mesmOut = null; globalThis.__mesmBusy = true;
        MesmNative.synthBase64(\(voiceJSON), \(textJSON), \(speed)).then(b64 => { globalThis.__mesmOut = b64; globalThis.__mesmBusy = false; },
          e => { globalThis.__mesmErr = String(e && e.stack || e); globalThis.__mesmBusy = false; });
        """
        ctx.evaluateScript(script)
        if !lastError.isEmpty { let e = lastError; lastError = ""; resetContext(); throw MesmError.script(e) }
        let out: JSValue?
        do { out = try pump(ctx, what: "synthesize \(voice)", timeout: 120, busy: "__mesmBusy", cancelled: cancelled) }
        catch { resetContext(); throw error }
        if cancelled() { throw CancellationError() }
        guard let b64 = out?.toString() else { throw MesmError.noAudio(text.prefix(80).description) }
        if b64.isEmpty { return [] }
        guard let data = Data(base64Encoded: b64), data.count >= 4 else {
            throw MesmError.noAudio(text.prefix(80).description)
        }
        let count = data.count / MemoryLayout<Float>.size
        let samples: [Float] = data.withUnsafeBytes { raw in
            let buffer = raw.bindMemory(to: Float.self)
            return Array(buffer.prefix(count))
        }
        return samples
    }

    func synth(_ text: String, voice: String, rate: Float) async throws -> [Float] {
        let flag = CancelFlag()
        return try await withTaskCancellationHandler(operation: {
            if Task.isCancelled { throw CancellationError() }
            ensureThread()
            return try await withCheckedThrowingContinuation { (cont: CheckedContinuation<[Float], Error>) in
                enqueue { [self] in
                    if flag.isCancelled { cont.resume(throwing: CancellationError()); return }
                    do {
                        let out = try synthOnQueue(text, voice: voice, rate: rate, cancelled: { flag.isCancelled })
                        if flag.isCancelled { cont.resume(throwing: CancellationError()) } else { cont.resume(returning: out) }
                    } catch { cont.resume(throwing: error) }
                }
            }
        }, onCancel: { flag.cancel() })
    }
}

public final class MesmRuntime: @unchecked Sendable {
    public static let shared = MesmRuntime()
    private let lock = NSLock()
    private var workerInstance: MesmWorker?

    public func bundledVoices() -> [String] {
        guard let r = MesmResources.locate() else { return [] }
        let fm = FileManager.default
        return MesmCast.bundled.filter { v in
            v == "heart" || fm.fileExists(atPath: r.assets.appendingPathComponent("voices/\(v).pdn").path)
        }
    }

    func worker(for voice: String) throws -> MesmWorker {
        let v = MesmCast.normalized(voice)
        guard let r = MesmResources.locate() else {
            throw MesmError.resourcesMissing("Resources/Mesm and Resources/MesmGlue (v3/, pv/, voices/, LICENSE, NOTICE, mesm.bundle.js)")
        }
        let fm = FileManager.default
        guard v == "heart" || fm.fileExists(atPath: r.assets.appendingPathComponent("voices/\(v).pdn").path) else {
            throw MesmError.voiceNotInstalled(v)
        }
        lock.lock(); defer { lock.unlock() }
        if let w = workerInstance { return w }
        let w = MesmWorker(root: r.root, assets: r.assets, bundle: r.bundle)
        workerInstance = w
        return w
    }
}

public final class MesmVoice: Voice, @unchecked Sendable {
    public static let stageID = "mesm"
    public static var descriptor: StageDescriptor {
        StageDescriptor(
            displayName: "Mesm on-device voice",
            summary: "Local 24 kHz Mesm voice via the in-process JavaScriptCore/WASM engine; compact cast bundled.",
            params: [.text("voice", "Voice", "heart"), .number("speed", "Speed", 1.0, 0.5, 3.0)],
            needsModels: [])
    }
    let voice: String
    let speed: Float
    public init(_ p: StageParams) {
        voice = MesmCast.normalized(p.string("voice", "heart"))
        speed = Float(p.double("speed", 1.0))
    }

    public func speak(_ text: AsyncStream<String>) -> AsyncThrowingStream<AudioFrame, Error> {
        let voiceID = voice
        let rate = speed
        let profile = MesmVoiceProfile.forVoice(voiceID)
        return AsyncThrowingStream { c in
            let task = Task {
                do {
                    let worker = try MesmRuntime.shared.worker(for: voiceID)
                    for await line in text {
                        if Task.isCancelled { break }
                        let all = MesmText.splitSentences(line)
                        if all.isEmpty { continue }
                        let words = all.contains { MesmText.hasWords($0) }
                        var sounded = false
                        var silentWords = 0
                        for (index, sentence) in all.enumerated() {
                            if Task.isCancelled { break }
                            if !MesmText.hasWords(sentence) { continue }      // punctuation-only: nothing to synthesize, never a failure
                            let raw = try await worker.synth(sentence, voice: voiceID, rate: rate)
                            if Task.isCancelled { break }
                            if MesmText.firstLoud(raw) == nil {
                                silentWords += 1
                                if silentWords >= 3 { throw MesmError.noAudio("three silent sentences") }
                                continue
                            }
                            silentWords = 0
                            sounded = true
                            let shaped = MesmText.joinSentence(raw, index: index, last: index == all.count - 1, profile: profile)
                            if !shaped.isEmpty { frames24k(shaped, rate: 24_000, into: c) }
                        }
                        if Task.isCancelled { break }
                        if words && !sounded { throw MesmError.noAudio("the voice made no sound") }
                    }
                    c.finish()
                } catch is CancellationError {
                    c.finish()
                } catch {
                    c.finish(throwing: error)
                }
            }
            c.onTermination = { _ in task.cancel() }
        }
    }

    public static func synthesizeOnce(_ text: String, voice: String = "heart") async throws -> (samples: [Float], rate: Double, ms: Double) {
        let t0 = nowMs()
        let w = try MesmRuntime.shared.worker(for: voice)
        let raw = try await w.synth(text, voice: MesmCast.normalized(voice), rate: 1)
        let samples = MesmText.joinSentence(raw, index: 0, last: true, profile: MesmVoiceProfile.forVoice(voice))
        return (samples, 24_000, nowMs() - t0)
    }
}
