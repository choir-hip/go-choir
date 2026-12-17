import XCTest
@testable import AutoradioKit

// Failure list (written before the code; each line has a test below):
//  D1 bounded persistence: pending MetricKit summaries and audio-session events survive a new collector instance.
//  D2 payload truncation/cap enforcement: each summary is <= 64 KiB, at most 5 pending payloads are kept (newest),
//     and stored fields are sanitized (no control characters, bounded lengths, unknown kinds refused).
//  D3 ack clears only acknowledged ids: a payload that arrives between snapshot and ack survives (no race losing it).
//  D4 wipe clears every stored MetricKit payload and audio-session event, in memory and on disk.
//  D5 the audio-session event ring buffer is capped at 100 events (newest kept) and sanitized to codes/categories/port
//     types only (no arbitrary text, no port names, no user data).
//  D6 readForExact answers the Exact bridge shape: native=ok, JSON strings for metrics and audio, remaining count.
final class DiagnosticsCollectorTests: XCTestCase {
    var dir: URL!

    override func setUp() {
        dir = FileManager.default.temporaryDirectory.appendingPathComponent("diag-\(UUID().uuidString)", isDirectory: true)
    }
    override func tearDown() {
        try? FileManager.default.removeItem(at: dir)
    }

    func testD1PersistenceSurvivesNewInstance() {
        let c = DiagnosticsCollector(directory: dir)
        let mid = c.addMetric(kind: "crash", summary: "{\"threadCount\":2,\"frameCount\":9}", receivedAt: 1_700_000_000_000, appVersion: "1.2.3", appBuild: "42")
        let aid = c.recordAudioEvent(kind: "interruption_began", reason: 1, category: "AVAudioSessionCategoryPlayback", inputs: [], outputs: ["Speaker"], at: 1_700_000_000_500)!
        XCTAssertFalse(mid.isEmpty); XCTAssertFalse(aid.isEmpty)
        let again = DiagnosticsCollector(directory: dir)
        let snap = again.snapshot()
        XCTAssertEqual(snap.metrics.map(\.id), [mid])
        XCTAssertEqual(snap.metrics.first?.kind, "crash")
        XCTAssertEqual(snap.metrics.first?.appVersion, "1.2.3")
        XCTAssertEqual(snap.audio.map(\.id), [aid])
        XCTAssertEqual(snap.audio.first?.kind, "interruption_began")
        XCTAssertEqual(snap.audio.first?.outputs, ["Speaker"])
    }

    func testD2PayloadCapTruncationAndSanitization() {
        let c = DiagnosticsCollector(directory: dir)
        let huge = String(repeating: "A", count: 100_000)
        let id = c.addMetric(kind: "crash", summary: huge, receivedAt: 1, appVersion: "1.0", appBuild: "1")
        let m = c.snapshot().metrics.first { $0.id == id }!
        XCTAssertLessThanOrEqual(m.summary.utf8.count, DiagnosticsCollector.maxPayloadBytes)
        XCTAssertGreaterThan(m.summary.utf8.count, 1000)
        // newest 5 kept, oldest evicted
        var ids: [String] = [id]
        for i in 0..<7 {
            ids.append(c.addMetric(kind: i % 2 == 0 ? "hang" : "cpu_exception", summary: "{\"i\":\(i)}", receivedAt: Int64(10 + i)))
        }
        let kept = c.snapshot().metrics
        XCTAssertEqual(kept.count, DiagnosticsCollector.maxPendingPayloads)
        XCTAssertEqual(kept.map(\.id), Array(ids.suffix(DiagnosticsCollector.maxPendingPayloads)))
        // unknown kind is recorded as "other"; control characters and overlong fields are cleaned/capped
        let other = c.addMetric(kind: "not_a_kind\u{0007}", summary: "ok\u{0000}\u{001b}summary", receivedAt: 50, appVersion: String(repeating: "9", count: 200), appBuild: "b\u{0007}")
        let om = c.snapshot().metrics.first { $0.id == other }!
        XCTAssertEqual(om.kind, "other")
        XCTAssertFalse(om.summary.contains("\u{0000}")); XCTAssertFalse(om.summary.contains("\u{001b}"))
        XCTAssertLessThanOrEqual(om.appVersion.count, 32)
        XCTAssertFalse(om.appBuild.contains("\u{0007}"))
        // the cap is enforced on reload of a tampered file too
        let before = DiagnosticsCollector(directory: dir)
        XCTAssertEqual(before.snapshot().metrics.count, DiagnosticsCollector.maxPendingPayloads)
        let big = ["version": 1, "nextId": 50, "metrics": (0..<9).map { ["id": "m\($0)", "kind": "crash", "received_at": 0, "app_version": "", "app_build": "", "summary": "{}"] as [String: Any] }, "audio": []] as [String: Any]
        try! JSONSerialization.data(withJSONObject: big).write(to: before.fileURL)
        let capped = DiagnosticsCollector(directory: dir)
        XCTAssertEqual(capped.snapshot().metrics.count, DiagnosticsCollector.maxPendingPayloads)
        XCTAssertEqual(capped.snapshot().metrics.map(\.id), ["m4", "m5", "m6", "m7", "m8"])
    }

    func testD3AckClearsOnlyAcknowledgedAndNewArrivalSurvives() {
        let c = DiagnosticsCollector(directory: dir)
        let first = c.addMetric(kind: "crash", summary: "{\"a\":1}", receivedAt: 10)
        let second = c.addMetric(kind: "hang", summary: "{\"b\":2}", receivedAt: 20)
        // a new payload arrives between the snapshot the caller read and its ack of the snapshot's ids
        let third = c.addMetric(kind: "disk_write_exception", summary: "{\"c\":3}", receivedAt: 30)
        let remaining = c.ack(ids: [first, second])
        XCTAssertEqual(remaining, 1)
        XCTAssertEqual(c.snapshot().metrics.map(\.id), [third])
        let reloaded = DiagnosticsCollector(directory: dir)
        XCTAssertEqual(reloaded.snapshot().metrics.map(\.id), [third])
        // acking an unknown id is a no-op
        XCTAssertEqual(c.ack(ids: ["nope"]), 1)
        XCTAssertEqual(c.snapshot().metrics.map(\.id), [third])
    }

    func testD4WipeClearsPayloadsEventsAndDisk() {
        let c = DiagnosticsCollector(directory: dir)
        let beforeId = c.addMetric(kind: "crash", summary: "{\"x\":1}", receivedAt: 1)
        _ = c.recordAudioEvent(kind: "media_services_reset", reason: 0, category: "Playback", inputs: [], outputs: ["Speaker"], at: 2)
        XCTAssertFalse(c.snapshot().metrics.isEmpty); XCTAssertFalse(c.snapshot().audio.isEmpty)
        c.wipe()
        XCTAssertTrue(c.snapshot().metrics.isEmpty); XCTAssertTrue(c.snapshot().audio.isEmpty)
        XCTAssertFalse(FileManager.default.fileExists(atPath: c.fileURL.path))
        // nextId stays monotonic across wipe so a late ack from an old account cannot collide with a new payload
        let afterId = c.addMetric(kind: "hang", summary: "{\"y\":2}", receivedAt: 3)
        XCTAssertNotEqual(afterId, beforeId)
        c.wipe()
        let again = DiagnosticsCollector(directory: dir)
        XCTAssertTrue(again.snapshot().metrics.isEmpty); XCTAssertTrue(again.snapshot().audio.isEmpty)
    }

    func testD5AudioRingCapSanitizationAndRejections() {
        let c = DiagnosticsCollector(directory: dir)
        let bad = c.recordAudioEvent(kind: "route_change", reason: 2, category: "AVAudioSessionCategoryPlayback\u{0007}", inputs: ["MicrophoneBuiltIn"], outputs: ["Speaker", "alice@example.com"], at: 1)!
        let ev = c.snapshot().audio.first { $0.id == bad }!
        XCTAssertFalse(ev.category.contains("\u{0007}"))
        XCTAssertLessThanOrEqual(ev.category.count, 64)
        // port types with disallowed characters (an email) are dropped; plain system port types stay
        XCTAssertEqual(ev.outputs, ["Speaker"])
        XCTAssertEqual(ev.inputs, ["MicrophoneBuiltIn"])
        // unknown event kinds are refused (nil)
        XCTAssertNil(c.recordAudioEvent(kind: "user_note", reason: 0, category: "x", inputs: [], outputs: [], at: 2))
        // cap at 100 events, newest kept
        var lastId = ""
        for i in 0..<150 {
            lastId = c.recordAudioEvent(kind: "interruption_ended", reason: i, category: "Playback", inputs: [], outputs: ["Speaker"], at: Int64(100 + i))!
        }
        let audio = c.snapshot().audio
        XCTAssertEqual(audio.count, DiagnosticsCollector.maxAudioEvents)
        XCTAssertEqual(audio.last?.id, lastId)
        XCTAssertEqual(audio.first?.at, 100 + 50)
        // overlong category is truncated and port count is bounded
        let long = c.recordAudioEvent(kind: "route_change", reason: 1, category: String(repeating: "X", count: 500), inputs: Array(repeating: "Speaker", count: 20), outputs: ["Headphones"], at: 999)!
        let le = c.snapshot().audio.first { $0.id == long }!
        XCTAssertLessThanOrEqual(le.category.count, 64)
        XCTAssertLessThanOrEqual(le.inputs.count, 6)
    }

    func testD6ReadForExactBridgeShape() throws {
        let c = DiagnosticsCollector(directory: dir)
        _ = c.addMetric(kind: "crash", summary: "{\"a\":1}", receivedAt: 1, appVersion: "1", appBuild: "1")
        _ = c.recordAudioEvent(kind: "route_change", reason: 2, category: "Playback", inputs: [], outputs: ["Speaker"], at: 2)
        let out = c.readForExact()
        XCTAssertEqual(out["native"] as? String, "ok")
        XCTAssertEqual(out["remaining"] as? Int, 1)
        let metricsData = (out["metrics"] as! String).data(using: .utf8)!
        let audioData = (out["audio"] as! String).data(using: .utf8)!
        let metrics = try JSONSerialization.jsonObject(with: metricsData) as! [[String: Any]]
        let audio = try JSONSerialization.jsonObject(with: audioData) as! [[String: Any]]
        XCTAssertEqual(metrics.count, 1); XCTAssertEqual(metrics[0]["id"] as? String, c.snapshot().metrics[0].id)
        XCTAssertEqual(metrics[0]["received_at"] as? Int, 1)
        XCTAssertEqual(metrics[0]["app_version"] as? String, "1")
        XCTAssertEqual(audio.count, 1); XCTAssertEqual(audio[0]["kind"] as? String, "route_change")
        XCTAssertEqual(audio[0]["outputs"] as? [String], ["Speaker"])
    }
}
