import XCTest
@testable import AutoradioKit
@testable import AutoradioModels

/// Real engine tests against the staged compact cast when MESM_RESOURCE_ROOT points at mobile/AutoradioLab/mesm-resources.
final class MesmVoiceTests: XCTestCase {
    private var unstaged: Bool {
        ProcessInfo.processInfo.environment["MESM_RESOURCE_ROOT"]?.isEmpty != false || MesmResources.locate() == nil
    }
    private let F = 240

    private func speech(lead: Int, speech: Int, tail: Int) -> [Float] {
        var y = [Float](repeating: 0, count: (lead + speech + tail) * F)
        for i in (lead * F)..<((lead + speech) * F) { y[i] = 0.5 }
        return y
    }

    func testSplitSentencesMatchesWebAbbreviationsAndPunctuation() {
        XCTAssertEqual(MesmText.splitSentences("  Dr. Smith met J. R. Tolkien.   He left! \"Why?\" she asked. "),
                       ["Dr. Smith met J. R. Tolkien.", "He left!", "\"Why?\" she asked."])
        XCTAssertEqual(MesmText.splitSentences("   "), [])
        XCTAssertFalse(MesmText.hasWords("... — !!!"))
        XCTAssertTrue(MesmText.hasWords("Hello"))
        XCTAssertTrue(MesmText.hasWords("2026"))
    }

    func testJoinsAndGainMatchWebRules() {
        let hadley = MesmText.joinSentence(speech(lead: 10, speech: 5, tail: 10), index: 0, last: false, profile: MesmVoiceProfile.forVoice("hadley"))
            + MesmText.joinSentence(speech(lead: 10, speech: 5, tail: 10), index: 1, last: true, profile: MesmVoiceProfile.forVoice("hadley"))
        let first = 10 * F + 5 * F + Int(Double(10 * F) * 0.496)
        let second = 480 + 5 * F + 10 * F
        XCTAssertEqual(hadley.count, first + second)
        XCTAssertEqual(hadley[10 * F - 1], 0, accuracy: 0.0001)
        XCTAssertEqual(hadley[10 * F], Float(0.5 * pow(10, 2.2 / 20)), accuracy: 0.0001)
        XCTAssertEqual(hadley[first + 480], Float(0.5 * pow(10, 2.2 / 20)), accuracy: 0.0001)
        let heart = MesmText.joinSentence(speech(lead: 10, speech: 5, tail: 10), index: 0, last: false, profile: MesmVoiceProfile.forVoice("heart"))
            + MesmText.joinSentence(speech(lead: 10, speech: 5, tail: 10), index: 1, last: true, profile: MesmVoiceProfile.forVoice("heart"))
        XCTAssertEqual(heart.count, 50 * F, "Heart gap scale 1 is plain concatenation")
        let raw = [Float.nan, .infinity, -.infinity, 40, -40, 1.5, -1.5, 0.1]
        let level = MesmText.joinSentence(raw, index: 0, last: true, profile: MesmVoiceProfile.forVoice("edwin"))
        XCTAssertTrue(level.allSatisfy { $0.isFinite && abs($0) <= 1 })
        XCTAssertEqual(level[7], Float(0.1 * pow(10, -1.8 / 20)), accuracy: 0.0001)
    }

    func testCompactCastAssetsAndGlueOutsideCheckedTree() throws {
        try XCTSkipIf(unstaged, "MESM_RESOURCE_ROOT is not staged")
        let r = try XCTUnwrap(MesmResources.locate())
        XCTAssertTrue(r.assets.lastPathComponent == "Mesm", r.assets.path)
        XCTAssertFalse(r.bundle.path.hasPrefix(r.assets.path + "/"), "generated glue stays outside the verified asset tree")
        XCTAssertTrue(r.bundle.lastPathComponent == "mesm.bundle.js")
        XCTAssertEqual(MesmRuntime.shared.bundledVoices(), ["heart", "miles", "maeve", "hadley"])
        let worker = try MesmRuntime.shared.worker(for: "heart")
        for v in ["heart", "miles", "maeve", "hadley"] {
            XCTAssertTrue(try MesmRuntime.shared.worker(for: v) === worker, "one shared JS context/Heart runtime for every voice")
        }
    }

    func testAvailableVoicesReportsOnlyCompleteAssets() throws {
        let fm = FileManager.default
        let root = fm.temporaryDirectory.appendingPathComponent("mesm-assets-\(UUID().uuidString)")
        defer { try? fm.removeItem(at: root) }
        let assets = root.appendingPathComponent("Mesm")
        let files = ["v3/paradee.mjs", "v3/engine/pdn.mjs", "v3/engine/pdn.wasm", "v3/engine/pdn_r.wasm", "v3/frontend/plx2.mjs", "v3/frontend/plx2_nn.wasm",
                     "v3/frontend/us.plx2", "v3/frontend/misaki_lite.mjs", "v3/frontend/misaki.js", "v3/frontend/espeak_chain.mjs",
                     "v3/frontend/tokenizer.mjs", "v3/frontend/tokenizer.json", "v3/models/v3.pdn",
                     "pv/engine/pdn.mjs", "pv/engine/pdn.wasm", "pv/engine/pdn_r.wasm", "voices/miles.pdn", "voices/maeve.pdn", "voices/hadley.pdn"]
        for rel in files {
            let u = assets.appendingPathComponent(rel)
            try fm.createDirectory(at: u.deletingLastPathComponent(), withIntermediateDirectories: true)
            try Data("x".utf8).write(to: u)
        }
        try fm.createDirectory(at: root.appendingPathComponent("glue"), withIntermediateDirectories: true)
        try Data("glue".utf8).write(to: root.appendingPathComponent("glue/mesm.bundle.js"))
        let old = getenv("MESM_RESOURCE_ROOT").map { String(cString: $0) }
        setenv("MESM_RESOURCE_ROOT", root.path, 1)
        defer {
            if let old { setenv("MESM_RESOURCE_ROOT", old, 1) } else { unsetenv("MESM_RESOURCE_ROOT") }
        }
        XCTAssertEqual(MesmRuntime.shared.bundledVoices(), ["heart", "miles", "maeve", "hadley"])
        try fm.removeItem(at: assets.appendingPathComponent("voices/maeve.pdn"))
        XCTAssertEqual(MesmRuntime.shared.bundledVoices(), ["heart", "miles", "hadley"], "a missing weight removes that voice from the reported cast")
        try fm.removeItem(at: assets.appendingPathComponent("pv/engine/pdn_r.wasm"))
        XCTAssertEqual(MesmRuntime.shared.bundledVoices(), ["heart"], "a missing pv relaxed-SIMD module makes every Phonon voice unavailable")
        try fm.removeItem(at: assets.appendingPathComponent("v3/engine/pdn_r.wasm"))
        XCTAssertEqual(MesmRuntime.shared.bundledVoices(), [], "a missing Heart relaxed-SIMD module reports no available voices")
    }

    func testDirectUnavailableVoicePinFallsBackToInstalledHeart() {
        XCTAssertEqual(MesmVoice(StageParams(["voice": .string("wren")])).voice, "heart")
        XCTAssertEqual(MesmVoice(StageParams(["voice": .string("heart")])).voice, "heart")
    }

    func testAllFourCompactVoicesSynthesizeOnTheSharedWorker() async throws {
        try XCTSkipIf(unstaged, "MESM_RESOURCE_ROOT is not staged")
        let worker = try MesmRuntime.shared.worker(for: "heart")
        for v in ["heart", "miles", "maeve", "hadley", "heart"] {
            let (samples, rate, _) = try await MesmVoice.synthesizeOnce("Ready.", voice: v)
            XCTAssertEqual(rate, 24_000)
            XCTAssertGreaterThan(samples.count, 0, "\(v) should synthesize on the shared Mesm worker")
            XCTAssertTrue(samples.allSatisfy { $0.isFinite }, "\(v) samples are finite")
            let engines = await worker.debugEngineCount()
            XCTAssertEqual(engines, v == "heart" ? 1 : 2, "one shared Heart engine plus only the active PV engine for \(v)")
        }
    }

    func testHeartSpeaksSkipsPunctuationOnlyAndCancellationMakesNoFrames() async throws {
        try XCTSkipIf(unstaged, "MESM_RESOURCE_ROOT is not staged")
        let voice = MesmVoice(StageParams(["voice": .string("heart"), "speed": .number(1.0)]))
        var frames = 0
        for try await f in voice.speak(AsyncStream<String> { c in
            c.yield("Good morning. ... — !!! This is Autoradio on this phone.")
            c.finish()
        }) {
            frames += f.samples.count
        }
        XCTAssertGreaterThan(frames, 0, "Heart produced audio samples and skipped punctuation-only sentences")
        var punctuationFrames = 0
        for try await f in voice.speak(AsyncStream<String> { c in c.yield(" ... — !!! "); c.finish() }) { punctuationFrames += f.samples.count }
        XCTAssertEqual(punctuationFrames, 0, "a punctuation-only line needs no synthesis and makes no audio")

        let cancelled = Task<Int, Error> {
            var n = 0
            for try await f in voice.speak(AsyncStream<String> { c in
                c.yield("This sentence must never reach the output after cancellation.")
                c.finish()
            }) { n += f.samples.count }
            return n
        }
        cancelled.cancel()
        let made = try await cancelled.value
        XCTAssertEqual(made, 0, "a cancelled segment yields no audio")
    }

    func testInFlightCancellationStopsAndNextSynthesisStillWorks() async throws {
        try XCTSkipIf(unstaged, "MESM_RESOURCE_ROOT is not staged")
        let voice = MesmVoice(StageParams(["voice": .string("heart"), "speed": .number(1.0)]))
        let long = Array(repeating: "The harbor opened early this morning and the first boats went out before sunrise.", count: 8).joined(separator: " ")
        let lock = NSLock(); var frames = 0
        let task = Task {
            do {
                for try await f in voice.speak(AsyncStream<String> { c in c.yield(long); c.finish() }) {
                    lock.lock(); frames += f.samples.count; lock.unlock()
                }
            } catch is CancellationError {}
            catch { XCTFail("cancelled stream threw \(error)") }
        }
        try await Task.sleep(nanoseconds: 20_000_000)           // during synthesis/load on the worker queue
        task.cancel()
        let start = Date()
        await task.value
        let after = lock.withLock { frames }
        XCTAssertLessThan(Date().timeIntervalSince(start), 3.0, "cancellation returns promptly")
        try await Task.sleep(nanoseconds: 120_000_000)
        XCTAssertEqual(lock.withLock { frames }, after, "no stale frames arrive after cancellation")
        let (samples, rate, _) = try await MesmVoice.synthesizeOnce("Ready.", voice: "heart")
        XCTAssertEqual(rate, 24_000)
        XCTAssertGreaterThan(samples.count, 0, "the worker recovers after an in-flight cancellation")
    }
}
