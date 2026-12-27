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

/// One voice engine on its own serial queue and its own JSContext. A JSContext
/// is never shared across threads; the promise pump runs only on this queue.
final class MesmWorker: @unchecked Sendable {
    let voice: String
    let assets: URL
    let bundle: URL
    let root: URL
    private let queue: DispatchQueue
    private var ctx: JSContext?
    private var loaded = false
    private var lastError: String = ""

    init(voice: String, root: URL, assets: URL, bundle: URL) {
        self.voice = voice
        self.root = root
        self.assets = assets
        self.bundle = bundle
        self.queue = DispatchQueue(label: "choir.mesm.\(voice)", qos: .userInitiated)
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
            if rel.isEmpty || rel.contains("..") || rel.hasPrefix("/") { return "" }
            let file = assets.appendingPathComponent(rel)
            guard let data = try? Data(contentsOf: file) else { return "" }
            return data.base64EncodedString()
        }
        ctx.setObject(unsafeBitCast(read, to: JSValue.self), forKeyedSubscript: "__mesmReadBase64" as NSString)
        let source = try String(contentsOf: bundle, encoding: .utf8)
        lastError = ""
        ctx.evaluateScript(source)
        if !lastError.isEmpty { throw MesmError.script(lastError) }
        self.ctx = ctx
    }

    private func pump(_ ctx: JSContext, what: String, timeout: TimeInterval, busy: String) throws -> JSValue? {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            RunLoop.current.run(until: Date().addingTimeInterval(0.005))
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

    private func ensureLoaded() throws {
        if loaded { return }
        if ctx == nil { try createContext() }
        guard let ctx else { throw MesmError.script("no JavaScript context") }
        let voiceJSON = scriptString(voice)
        let script = """
        globalThis.__mesmErr = null; globalThis.__mesmOut = null; globalThis.__mesmBusy = true; globalThis.__mesmHandle = null;
        MesmNative.createMesm(\(voiceJSON), 1).then(h => { globalThis.__mesmHandle = h; globalThis.__mesmBusy = false; },
          e => { globalThis.__mesmErr = String(e && e.stack || e); globalThis.__mesmBusy = false; });
        """
        ctx.evaluateScript(script)
        _ = try pump(ctx, what: "prepare \(voice)", timeout: 30, busy: "__mesmBusy")
        let h = ctx.evaluateScript("globalThis.__mesmHandle")
        if h == nil || h!.isNull || h!.isUndefined { throw MesmError.script("Mesm did not create a handle") }
        loaded = true
    }

    /// Call only on `queue`.
    private func synthOnQueue(_ text: String, rate: Float) throws -> [Float] {
        try ensureLoaded()
        guard let ctx else { throw MesmError.script("no JavaScript context") }
        let textJSON = scriptString(text)
        let speed = max(0.5, min(3.0, Double(rate)))
        let script = """
        globalThis.__mesmErr = null; globalThis.__mesmOut = null; globalThis.__mesmBusy = true;
        MesmNative.synthBase64(globalThis.__mesmHandle, \(textJSON), \(speed)).then(b64 => { globalThis.__mesmOut = b64; globalThis.__mesmBusy = false; },
          e => { globalThis.__mesmErr = String(e && e.stack || e); globalThis.__mesmBusy = false; });
        """
        ctx.evaluateScript(script)
        let out = try pump(ctx, what: "synthesizing \(voice)", timeout: 30, busy: "__mesmBusy")
        guard let b64 = out?.toString(), !b64.isEmpty, let data = Data(base64Encoded: b64), data.count >= 4 else {
            throw MesmError.noAudio(text.prefix(80).description)
        }
        let count = data.count / MemoryLayout<Float>.size
        let samples: [Float] = data.withUnsafeBytes { raw in
            let buffer = raw.bindMemory(to: Float.self)
            return Array(buffer.prefix(count))
        }
        if samples.isEmpty { throw MesmError.noAudio(text.prefix(80).description) }
        return samples
    }

    func synth(_ text: String, rate: Float, cancelled: @escaping @Sendable () -> Bool) async throws -> [Float] {
        try await withCheckedThrowingContinuation { (cont: CheckedContinuation<[Float], Error>) in
            queue.async {
                if cancelled() { cont.resume(throwing: CancellationError()); return }
                do {
                    let out = try self.synthOnQueue(text, rate: rate)
                    if cancelled() { cont.resume(throwing: CancellationError()); return }
                    cont.resume(returning: out)
                } catch {
                    cont.resume(throwing: error)
                }
            }
        }
    }
}

public final class MesmRuntime: @unchecked Sendable {
    public static let shared = MesmRuntime()
    private let lock = NSLock()
    private var workers: [String: MesmWorker] = [:]

    public func bundledVoices() -> [String] {
        guard let r = MesmResources.locate() else { return [] }
        let fm = FileManager.default
        return MesmCast.bundled.filter { v in
            v == "heart" || fm.fileExists(atPath: r.assets.appendingPathComponent("voices/\(v).pdn").path)
        }
    }

    func worker(voice: String) throws -> MesmWorker {
        let v = MesmCast.normalized(voice)
        guard let r = MesmResources.locate() else {
            throw MesmError.resourcesMissing("Resources/Mesm and Resources/MesmGlue (v3/, pv/, voices/, LICENSE, NOTICE, mesm.bundle.js)")
        }
        let fm = FileManager.default
        guard v == "heart" || fm.fileExists(atPath: r.assets.appendingPathComponent("voices/\(v).pdn").path) else {
            throw MesmError.voiceNotInstalled(v)
        }
        lock.lock(); defer { lock.unlock() }
        if let w = workers[v] { return w }
        let w = MesmWorker(voice: v, root: r.root, assets: r.assets, bundle: r.bundle)
        workers[v] = w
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
        return AsyncThrowingStream { c in
            let task = Task {
                do {
                    let worker = try MesmRuntime.shared.worker(voice: voiceID)
                    for await line in text {
                        if Task.isCancelled { break }
                        for sentence in sentences(line) {
                            if Task.isCancelled { break }
                            let samples = try await worker.synth(sentence, rate: rate) { Task.isCancelled }
                            if Task.isCancelled { break }
                            frames24k(samples, rate: 24000, into: c)
                        }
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
        let w = try MesmRuntime.shared.worker(voice: voice)
        let samples = try await w.synth(text, rate: 1) { false }
        return (samples, 24000, nowMs() - t0)
    }
}
