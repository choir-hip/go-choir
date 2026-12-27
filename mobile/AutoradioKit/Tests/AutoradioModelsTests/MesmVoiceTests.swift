import XCTest
import AutoradioKit
import AutoradioModels

/// Real engine tests against the staged compact cast when MESM_RESOURCE_ROOT points at mobile/AutoradioLab/mesm-resources.
final class MesmVoiceTests: XCTestCase {
    private var unstaged: Bool {
        ProcessInfo.processInfo.environment["MESM_RESOURCE_ROOT"]?.isEmpty != false || MesmResources.locate() == nil
    }

    func testCompactCastAssetsAndGlueOutsideCheckedTree() throws {
        try XCTSkipIf(unstaged, "MESM_RESOURCE_ROOT is not staged")
        let r = try XCTUnwrap(MesmResources.locate())
        XCTAssertTrue(r.assets.lastPathComponent == "Mesm", r.assets.path)
        XCTAssertFalse(r.bundle.path.hasPrefix(r.assets.path + "/"), "generated glue stays outside the verified asset tree")
        XCTAssertTrue(r.bundle.lastPathComponent == "mesm.bundle.js")
        XCTAssertEqual(MesmRuntime.shared.bundledVoices(), ["heart", "miles", "maeve", "hadley"])
    }

    func testHeartSpeaksAndCancellationMakesNoFrames() async throws {
        try XCTSkipIf(unstaged, "MESM_RESOURCE_ROOT is not staged")
        let voice = MesmVoice(StageParams(["voice": .string("heart"), "speed": .number(1.0)]))
        var frames = 0
        for try await f in voice.speak(AsyncStream<String> { c in
            c.yield("Good morning. This is Autoradio on this phone.")
            c.finish()
        }) {
            frames += f.samples.count
            if frames > 0 { break }
        }
        XCTAssertGreaterThan(frames, 0, "Heart produced audio samples")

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
}
