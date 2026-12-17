// NATIVE CODE — platform-only reason (CLAUDE.md "only voice is native" as extended to platform system frameworks;
// scripts/autoradio-native-voice-list.txt):
//   MetricKit (MXMetricManagerSubscriber) crash/hang/CPU-exception/disk-write diagnostics and AVAudioSession
//   interruption/route-change/media-services-reset notifications are iOS-only system frameworks that shared Exact
//   TypeScript cannot access.
// This file is only the thin platform seam: capture and bounded persistence of those system callbacks until shared code
// uploads them. The ring buffer, playback-loop detection, diagnostic bundle schema, redaction allowlist, upload client,
// UI and sign-out account wipe live in shared Exact code (AutoradioLab/telemetry.ts, telemetry-report.ts, account.ts).
// Everything platform-independent here (persistence, capping, sanitization, ack-by-id semantics, audio-event ring) is
// testable on macOS; the MetricKit/AVAudioSession observers are compiled only on iOS.
import Foundation
#if os(iOS)
import AVFoundation
import MetricKit
#endif

public struct DiagnosticsMetricPayload: Codable, Equatable, Sendable {
    public var id: String
    public var kind: String
    public var receivedAt: Int64
    public var appVersion: String
    public var appBuild: String
    public var summary: String

    enum CodingKeys: String, CodingKey {
        case id, kind, summary
        case receivedAt = "received_at"
        case appVersion = "app_version"
        case appBuild = "app_build"
    }

    public func exactDictionary() -> [String: Any] {
        ["id": id, "kind": kind, "received_at": receivedAt, "app_version": appVersion, "app_build": appBuild, "summary": summary]
    }
}

public struct DiagnosticsAudioEvent: Codable, Equatable, Sendable {
    public var id: String
    public var at: Int64
    public var kind: String
    public var reason: Int
    public var category: String
    public var inputs: [String]
    public var outputs: [String]
}

public struct DiagnosticsSnapshot: Equatable, Sendable {
    public var metrics: [DiagnosticsMetricPayload]
    public var audio: [DiagnosticsAudioEvent]
}

public final class DiagnosticsCollector: NSObject, @unchecked Sendable {
    public static let maxPendingPayloads = 5
    public static let maxPayloadBytes = 64 * 1024
    public static let maxAudioEvents = 100
    public static let audioKinds: Set<String> = ["interruption_began", "interruption_ended", "route_change", "media_services_reset"]
    public static let metricKinds: Set<String> = ["crash", "hang", "cpu_exception", "disk_write_exception", "app_launch", "other"]

    public let directory: URL
    public var fileURL: URL { directory.appendingPathComponent("diagnostics.json") }

    private struct Stored: Codable {
        var version: Int = 1
        var nextId: Int = 1
        var metrics: [DiagnosticsMetricPayload] = []
        var audio: [DiagnosticsAudioEvent] = []
    }

    private let lock = NSLock()
    private var state = Stored()
    #if os(iOS)
    private var observerTokens: [NSObjectProtocol] = []
    #endif

    public init(directory: URL) {
        self.directory = directory
        super.init()
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        load()
        #if os(iOS)
        startPlatformCollection()
        #endif
    }

    deinit {
        #if os(iOS)
        for token in observerTokens { NotificationCenter.default.removeObserver(token) }
        observerTokens.removeAll()
        MXMetricManager.shared.remove(self)
        #endif
    }

    // MARK: - persistence

    private func load() {
        guard let data = try? Data(contentsOf: fileURL), let decoded = try? JSONDecoder().decode(Stored.self, from: data) else { return }
        var s = Stored()
        s.version = 1
        s.nextId = max(1, decoded.nextId)
        s.metrics = Array(decoded.metrics.map { Self.sanitizeMetric($0) }.suffix(Self.maxPendingPayloads))
        s.audio = Array(decoded.audio.map { Self.sanitizeAudio($0) }.suffix(Self.maxAudioEvents))
        for m in s.metrics { s.nextId = max(s.nextId, Self.idNumber(m.id, prefix: "m") + 1) }
        for a in s.audio { s.nextId = max(s.nextId, Self.idNumber(a.id, prefix: "a") + 1) }
        state = s
    }

    private static func idNumber(_ id: String, prefix: String) -> Int {
        guard id.hasPrefix(prefix) else { return 0 }
        return Int(id.dropFirst(prefix.count)) ?? 0
    }

    private func persistLocked() {
        guard let data = try? JSONEncoder().encode(state) else { return }
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? data.write(to: fileURL, options: .atomic)
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: fileURL.path)
    }

    // MARK: - sanitization (bounded, allowlist character sets, never port names or arbitrary text)

    private static let tokenSet = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.:+-")
    private static let portSet = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_.-")
    private static let reasonSet = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789 _.:()+-")

    /// Drop control characters and cap in UTF-8 bytes at a scalar boundary.
    static func cleanText(_ s: String, maxBytes: Int) -> String {
        var out = String.UnicodeScalarView()
        var used = 0
        for sc in s.unicodeScalars {
            let v = sc.value
            if v < 0x20 || (v >= 0x7f && v < 0xa0) { continue }
            let n = sc.utf8.count
            if used + n > maxBytes { break }
            out.append(sc); used += n
        }
        return String(out)
    }

    /// System token characters only (no control characters); filtered and capped in characters.
    static func cleanToken(_ s: String, max: Int) -> String {
        var out = ""
        for sc in s.unicodeScalars where tokenSet.contains(sc) {
            out.unicodeScalars.append(sc)
            if out.count >= max { break }
        }
        return out
    }

    /// Port types are strict: only system identifier characters, capped; anything else (e.g. an email or a port name) is dropped.
    static func cleanPort(_ s: String) -> String? {
        guard !s.isEmpty, s.unicodeScalars.count <= 32, s.unicodeScalars.allSatisfy({ portSet.contains($0) }) else { return nil }
        return s
    }

    static func cleanReason(_ s: String) -> String {
        guard !s.isEmpty, s.unicodeScalars.allSatisfy({ reasonSet.contains($0) }) else { return "" }
        return String(s.prefix(120))
    }

    static func cleanKind(_ kind: String, allowed: Set<String>) -> String {
        let filtered = cleanToken(kind, max: 32)
        return allowed.contains(filtered) ? filtered : (allowed.contains("other") ? "other" : "")
    }

    private static func sanitizeMetric(_ m: DiagnosticsMetricPayload) -> DiagnosticsMetricPayload {
        var out = m
        out.id = cleanToken(m.id, max: 64)
        out.kind = cleanKind(m.kind, allowed: metricKinds)
        out.receivedAt = max(0, m.receivedAt)
        out.appVersion = cleanText(m.appVersion, maxBytes: 32)
        out.appBuild = cleanText(m.appBuild, maxBytes: 32)
        out.summary = cleanText(m.summary, maxBytes: maxPayloadBytes)
        return out
    }

    private static func sanitizeAudio(_ a: DiagnosticsAudioEvent) -> DiagnosticsAudioEvent {
        var out = a
        out.id = cleanToken(a.id, max: 64)
        out.kind = audioKinds.contains(a.kind) ? a.kind : "media_services_reset"
        out.reason = max(0, min(999, a.reason))
        out.at = max(0, a.at)
        out.category = cleanToken(a.category, max: 64)
        var seenIn = Set<String>()
        out.inputs = a.inputs.compactMap(cleanPort).filter { seenIn.insert($0).inserted }.prefix(6).map { $0 }
        var seenOut = Set<String>()
        out.outputs = a.outputs.compactMap(cleanPort).filter { seenOut.insert($0).inserted }.prefix(6).map { $0 }
        return out
    }

    public static func nowMs() -> Int64 { Int64(Date().timeIntervalSince1970 * 1000) }

    // MARK: - recording API

    public func addMetric(kind: String, summary: String, receivedAt: Int64 = DiagnosticsCollector.nowMs(), appVersion: String? = nil, appBuild: String? = nil) -> String {
        let info = Bundle.main.infoDictionary ?? [:]
        let version = appVersion ?? (info["CFBundleShortVersionString"] as? String) ?? ""
        let build = appBuild ?? (info["CFBundleVersion"] as? String) ?? ""
        let cleanSummary = Self.cleanText(summary, maxBytes: Self.maxPayloadBytes)
        lock.lock(); defer { lock.unlock() }
        let id = "m\(state.nextId)"
        state.nextId += 1
        var m = DiagnosticsMetricPayload(id: id, kind: Self.cleanKind(kind, allowed: Self.metricKinds), receivedAt: max(0, receivedAt),
                                         appVersion: Self.cleanText(version, maxBytes: 32), appBuild: Self.cleanText(build, maxBytes: 32), summary: cleanSummary)
        if !Self.metricKinds.contains(m.kind) { m.kind = "other" }
        state.metrics.append(m)
        while state.metrics.count > Self.maxPendingPayloads { state.metrics.removeFirst() }
        persistLocked()
        return id
    }

    @discardableResult
    public func recordAudioEvent(kind: String, reason: Int = 0, category: String = "", inputs: [String] = [], outputs: [String] = [], at: Int64 = DiagnosticsCollector.nowMs()) -> String? {
        guard Self.audioKinds.contains(kind) else { return nil }
        let cleanCategory = Self.cleanToken(category, max: 64)
        var seenIn = Set<String>(); let cleanIn = inputs.compactMap(Self.cleanPort).filter { seenIn.insert($0).inserted }.prefix(6).map { $0 }
        var seenOut = Set<String>(); let cleanOut = outputs.compactMap(Self.cleanPort).filter { seenOut.insert($0).inserted }.prefix(6).map { $0 }
        lock.lock(); defer { lock.unlock() }
        let id = "a\(state.nextId)"
        state.nextId += 1
        let ev = DiagnosticsAudioEvent(id: id, at: max(0, at), kind: kind, reason: max(0, min(999, reason)), category: cleanCategory,
                                       inputs: Array(cleanIn), outputs: Array(cleanOut))
        state.audio.append(ev)
        while state.audio.count > Self.maxAudioEvents { state.audio.removeFirst() }
        persistLocked()
        return id
    }

    // MARK: - read / ack / wipe

    public func snapshot() -> DiagnosticsSnapshot {
        lock.lock(); defer { lock.unlock() }
        return DiagnosticsSnapshot(metrics: state.metrics, audio: state.audio)
    }

    /// Remove only the acknowledged payload ids (a payload that arrived after the snapshot is left pending). Returns the metrics still pending.
    public func ack(ids: [String]) -> Int {
        let drop = Set(ids)
        lock.lock(); defer { lock.unlock() }
        guard !drop.isEmpty else { return state.metrics.count }
        let beforeM = state.metrics.count, beforeA = state.audio.count
        state.metrics.removeAll { drop.contains($0.id) }
        state.audio.removeAll { drop.contains($0.id) }
        if state.metrics.count != beforeM || state.audio.count != beforeA { persistLocked() }
        return state.metrics.count
    }

    public func wipe() {
        lock.lock(); defer { lock.unlock() }
        let nextId = state.nextId
        state = Stored()
        state.nextId = nextId
        try? FileManager.default.removeItem(at: fileURL)
    }

    private static func jsonString(_ object: Any) -> String {
        guard JSONSerialization.isValidJSONObject(object), let data = try? JSONSerialization.data(withJSONObject: object, options: []),
              let s = String(data: data, encoding: .utf8) else { return "[]" }
        return s
    }

    /// The Exact package bridge shape (interface/diagnostics.json): native=ok, metrics/audio as JSON strings, remaining count.
    public func readForExact() -> [String: Any] {
        let snap = snapshot()
        return [
            "native": "ok",
            "metrics": Self.jsonString(snap.metrics.map { $0.exactDictionary() }),
            "audio": Self.jsonString(snap.audio.map { a in
                ["id": a.id, "at": a.at, "kind": a.kind, "reason": a.reason, "category": a.category, "inputs": a.inputs, "outputs": a.outputs] as [String: Any]
            }),
            "remaining": snap.metrics.count,
        ]
    }
}

#if os(iOS)
extension DiagnosticsCollector: MXMetricManagerSubscriber {
    private static func callStackSummary(_ tree: MXCallStackTree) -> [String: Any] {
        let data = tree.jsonRepresentation()
        var threads = 0, frames = 0
        var binaries: [String] = []
        func walk(_ nodes: [[String: Any]]) {
            for node in nodes {
                if frames >= 2000 { return }
                frames += 1
                if binaries.count < 12, let raw = node["binaryName"] as? String {
                    let clean = cleanToken(raw, max: 64)
                    if !clean.isEmpty && !binaries.contains(clean) { binaries.append(clean) }
                }
                if let subs = node["subFrames"] as? [[String: Any]] { walk(subs) }
            }
        }
        if let root = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] {
            let stacks = (root["callStacks"] as? [[String: Any]]) ?? []
            threads = stacks.count
            for s in stacks { walk((s["callStackRootFrames"] as? [[String: Any]]) ?? []) }
        }
        return ["threadCount": threads, "frameCount": frames, "binaries": binaries]
    }

    private static func summaryJSON(_ fields: [String: Any]) -> String {
        guard JSONSerialization.isValidJSONObject(fields), let data = try? JSONSerialization.data(withJSONObject: fields, options: []),
              let s = String(data: data, encoding: .utf8) else { return "{}" }
        return s
    }

    private static func bundleBuild() -> String { (Bundle.main.infoDictionary?["CFBundleVersion"] as? String) ?? "" }
    private static func bundleVersion() -> String { (Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String) ?? "" }

    public func didReceive(_ payloads: [MXDiagnosticPayload]) {
        let now = Int64(Date().timeIntervalSince1970 * 1000)
        for payload in payloads {
            for d in payload.crashDiagnostics ?? [] {
                var fields: [String: Any] = ["callStack": Self.callStackSummary(d.callStackTree)]
                if let v = d.exceptionType { fields["exceptionType"] = v.intValue }
                if let v = d.exceptionCode { fields["exceptionCode"] = v.intValue }
                if let v = d.signal { fields["signal"] = v.intValue }
                let reason = Self.cleanReason(d.terminationReason ?? "")
                if !reason.isEmpty { fields["terminationReason"] = reason }
                _ = addMetric(kind: "crash", summary: Self.summaryJSON(fields), receivedAt: now,
                              appVersion: d.applicationVersion.isEmpty ? Self.bundleVersion() : d.applicationVersion, appBuild: Self.bundleBuild())
            }
            for d in payload.hangDiagnostics ?? [] {
                var fields: [String: Any] = ["callStack": Self.callStackSummary(d.callStackTree)]
                fields["hangDurationMs"] = d.hangDuration.converted(to: .milliseconds).value
                _ = addMetric(kind: "hang", summary: Self.summaryJSON(fields), receivedAt: now,
                              appVersion: d.applicationVersion.isEmpty ? Self.bundleVersion() : d.applicationVersion, appBuild: Self.bundleBuild())
            }
            for d in payload.cpuExceptionDiagnostics ?? [] {
                var fields: [String: Any] = ["callStack": Self.callStackSummary(d.callStackTree)]
                fields["totalCPUTimeMs"] = d.totalCPUTime.converted(to: .milliseconds).value
                fields["totalSampledTimeMs"] = d.totalSampledTime.converted(to: .milliseconds).value
                _ = addMetric(kind: "cpu_exception", summary: Self.summaryJSON(fields), receivedAt: now,
                              appVersion: d.applicationVersion.isEmpty ? Self.bundleVersion() : d.applicationVersion, appBuild: Self.bundleBuild())
            }
            for d in payload.diskWriteExceptionDiagnostics ?? [] {
                var fields: [String: Any] = ["callStack": Self.callStackSummary(d.callStackTree)]
                fields["totalWritesBytes"] = d.totalWritesCaused.converted(to: .bytes).value
                _ = addMetric(kind: "disk_write_exception", summary: Self.summaryJSON(fields), receivedAt: now,
                              appVersion: d.applicationVersion.isEmpty ? Self.bundleVersion() : d.applicationVersion, appBuild: Self.bundleBuild())
            }
        }
    }

    private func currentPorts() -> (inputs: [String], outputs: [String]) {
        let route = AVAudioSession.sharedInstance().currentRoute
        return (route.inputs.map { $0.portType.rawValue }, route.outputs.map { $0.portType.rawValue })
    }

    private func startPlatformCollection() {
        MXMetricManager.shared.add(self)
        let nc = NotificationCenter.default
        observerTokens.append(nc.addObserver(forName: AVAudioSession.interruptionNotification, object: nil, queue: nil) { [weak self] note in
            guard let self else { return }
            let rawType = (note.userInfo?[AVAudioSessionInterruptionTypeKey] as? NSNumber)?.uintValue ?? UInt(AVAudioSession.InterruptionType.began.rawValue)
            let reason = (note.userInfo?[AVAudioSessionInterruptionReasonKey] as? NSNumber)?.intValue ?? 0
            let options = (note.userInfo?[AVAudioSessionInterruptionOptionKey] as? NSNumber)?.intValue ?? 0
            let cat = AVAudioSession.sharedInstance().category.rawValue
            let ports = self.currentPorts()
            if AVAudioSession.InterruptionType(rawValue: rawType) == .ended {
                _ = self.recordAudioEvent(kind: "interruption_ended", reason: options, category: cat, inputs: ports.inputs, outputs: ports.outputs)
            } else {
                _ = self.recordAudioEvent(kind: "interruption_began", reason: reason, category: cat, inputs: ports.inputs, outputs: ports.outputs)
            }
        })
        observerTokens.append(nc.addObserver(forName: AVAudioSession.routeChangeNotification, object: nil, queue: nil) { [weak self] note in
            guard let self else { return }
            let reason = (note.userInfo?[AVAudioSessionRouteChangeReasonKey] as? NSNumber)?.intValue ?? 0
            let cat = AVAudioSession.sharedInstance().category.rawValue
            let ports = self.currentPorts()
            _ = self.recordAudioEvent(kind: "route_change", reason: reason, category: cat, inputs: ports.inputs, outputs: ports.outputs)
        })
        observerTokens.append(nc.addObserver(forName: AVAudioSession.mediaServicesWereResetNotification, object: nil, queue: nil) { [weak self] _ in
            guard let self else { return }
            let cat = AVAudioSession.sharedInstance().category.rawValue
            _ = self.recordAudioEvent(kind: "media_services_reset", reason: 0, category: cat, inputs: [], outputs: [])
        })
    }
}
#endif
