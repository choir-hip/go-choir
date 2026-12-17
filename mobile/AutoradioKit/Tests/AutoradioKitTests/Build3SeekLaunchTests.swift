import XCTest
@testable import AutoradioKit

// Autoradio v1.1 Build 3 native voice/audio regression tests:
//  S1. ProgrammePlayer.splitFirstSentence & withFastLeadBlock: splits multi-sentence block 0 of a deck-sourced
//      single-segment document at sentence 0 while keeping UTF-16 unitRanges, sourceDigest, and unitServerBlocks exact.
//  S2. ProgrammePlayer.remainingText() caching and invalidation across setDocument, appendSegment, endAfterCurrentBlock.
//  S3. ChoirPlaybackEngine.spokenReport() keeps before + inBlock in consistent wall-clock seconds at 1.0x, 1.5x, 2.0x.
//  S4. LabRuntime.phase matches snapshot().phase without hitting mach residentBytes().
//  S5. Playhead + LiveAudio virtual playback at 1.0x, 1.5x, 2.0x advances wall-clock seconds 1:1 when divided by rate.

final class Build3SeekLaunchTests: XCTestCase {
    private func preparedDoc(id: String, title: String, entryID: String, paragraphs: [String]) -> ProgrammeDocument {
        let source = paragraphs.joined(separator: "\n\n")
        let inc = IncomingSegment(stretchID: "rs", segmentID: entryID, kind: "story", title: title, text: source, cites: [], blockCount: nil, source: source)
        let prep = SegmentPrep.prepare(inc)!
        return ProgrammeDocument(id: id, title: title, blocks: prep.blocks, segments: [prep.segment])
    }

    func testS1_FastLeadSentenceSplitPreservesUTF16RangesAndServerBlocks() throws {
        let p0 = "First sentence is short and punchy. Second sentence stretches the opening paragraph well past one hundred twenty characters so the voice speaks sentence zero immediately while lookahead synthesizes the rest."
        let p1 = "Second paragraph follows right after."
        let doc = preparedDoc(id: "pub:/test/fast-lead", title: "Fast Lead", entryID: "e-1", paragraphs: [p0, p1])
        XCTAssertEqual(doc.blocks.count, 2)
        let originalDigest = doc.segments[0].sourceDigest

        let split = ProgrammePlayer.withFastLeadBlock(doc)
        XCTAssertEqual(split.blocks.count, 3, "block 0 splits into sentence 0 + tail")
        XCTAssertEqual(split.blocks[0].spokenText, "First sentence is short and punchy.")
        XCTAssertTrue((split.blocks[1].spokenText ?? "").hasPrefix("Second sentence stretches"))
        XCTAssertEqual(split.blocks[2].spokenText, p1)

        // UTF-16 unitRanges must index directly into the untouched original source text and digest!
        let joined = [p0, p1].joined(separator: "\n\n") as NSString
        XCTAssertEqual(split.segments[0].sourceDigest, originalDigest)
        let ranges = try XCTUnwrap(split.segments[0].unitRanges)
        XCTAssertEqual(ranges.count, 3)
        XCTAssertEqual(split.segments[0].unitServerBlocks, [0, 0, 1])

        let r0 = ranges[0]
        let r1 = ranges[1]
        let r2 = ranges[2]
        XCTAssertEqual(joined.substring(with: NSRange(location: r0.start, length: r0.length)), split.blocks[0].spokenText)
        XCTAssertEqual(joined.substring(with: NSRange(location: r1.start, length: r1.length)), split.blocks[1].spokenText)
        XCTAssertEqual(joined.substring(with: NSRange(location: r2.start, length: r2.length)), split.blocks[2].spokenText)

        // Short block (< 120 chars) is NOT split
        let shortDoc = preparedDoc(id: "pub:/test/short", title: "Short", entryID: "e-2", paragraphs: ["Short first. Short second."])
        XCTAssertEqual(ProgrammePlayer.withFastLeadBlock(shortDoc).blocks.count, 1)
        XCTAssertEqual(ProgrammePlayer.leadUtterance(of: [p0, p1]), "First sentence is short and punchy.")
        XCTAssertEqual(ProgrammePlayer.leadUtterance(of: ["Short first. Short second."]), "Short first. Short second.")
    }

    func testS2_RemainingTextCacheInvalidatesOnDocumentMutations() {
        let docA = preparedDoc(id: "choir:cache-a", title: "A", entryID: "e-a", paragraphs: ["Alpha one.", "Alpha two."])
        let reg = StageRegistry.builtIn()
        let p = ProgrammePlayer(audio: virtualAudio(), registry: reg, log: EventLog(clock: LabClock()), configuration: StageRegistry.defaultConfiguration(), document: docA)
        XCTAssertEqual(p.remainingText(), "Alpha one. Alpha two.")
        // Cache hit returns identical string
        XCTAssertEqual(p.remainingText(), "Alpha one. Alpha two.")

        // appendSegment invalidates cache
        let incB = IncomingSegment(stretchID: "rs", segmentID: "e-b", kind: "story", title: "B", text: "Beta three.", cites: [], blockCount: nil, source: "Beta three.")
        XCTAssertTrue(p.appendSegment(SegmentPrep.prepare(incB)!, toDocument: "choir:cache-a"))
        XCTAssertEqual(p.remainingText(), "Alpha one. Alpha two. Beta three.")

        // endAfterCurrentBlock invalidates cache
        p.endAfterCurrentBlock()
        XCTAssertEqual(p.remainingText(), "Alpha one.")

        // setDocument invalidates cache
        p.setDocument(ProgrammeDocument(id: "choir:cache-b", title: "B", blocks: [.speech(text: "Gamma only.")]))
        XCTAssertEqual(p.remainingText(), "Gamma only.")
    }

    @MainActor
    func testS3_SpokenReportUsesConsistentWallClockUnitsAcrossSpeeds() async {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("b3-s3-\(UUID().uuidString)")
        let rt = LabRuntime(supportDir: dir, session: NullSessionOwner())
        rt.registry.register(.voice, LongVoice.self) { LongVoice($0) }
        rt.setStage(.voice, id: "long-voice")
        let app = ChoirApp(runtime: rt, keys: InMemoryKeyStore([:]))
        let engine = ChoirPlaybackEngine(app: app)

        // Block 0: 26 words (~10 s at 1.0x, ~6.67 s at 1.5x, ~5 s at 2.0x)
        let b0 = (1...26).map { "w\($0)" }.joined(separator: " ")
        let b1 = "Second block words here."
        rt.player.setDocument(ProgrammeDocument(id: "choir:rate", title: "Rate", blocks: [.speech(text: b0), .speech(text: b1)]))
        // Move to block 1 with no rendered inBlock audio yet: check `before` scales cleanly by rate
        rt.player.setRate(1.0)
        rt.player.start(at: 1)
        let moved1 = await poll(2) { rt.player.blockIndex == 1 }
        XCTAssertTrue(moved1)
        rt.player.pause()
        let rep1 = engine.spokenReport()

        rt.player.setRate(1.5)
        let rep15 = engine.spokenReport()

        rt.player.setRate(2.0)
        let rep2 = engine.spokenReport()

        // At 1.5x, reported wall-clock seconds should be ~rep1/1.5; at 2.0x, ~rep1/2.0 (both `before` AND `inBlock` divided by speed).
        XCTAssertEqual(rep15.seconds, rep1.seconds / 1.5, accuracy: 0.05)
        XCTAssertEqual(rep2.seconds, rep1.seconds / 2.0, accuracy: 0.05)

        // When withFastLeadBlock splits a 1-paragraph document into 2 local units (block 0 + block 1),
        // BOTH spokenReport().block AND spokenPosition().block map local index 1 back to server block 0 (never out-of-range 1).
        let longSingle = "First sentence is short and punchy. Second sentence stretches the opening paragraph well past one hundred twenty characters so block zero splits into two local units while serverBlockCount stays one."
        let splitDoc = preparedDoc(id: "pub:/test/single-split", title: "Single", entryID: "e-split", paragraphs: [longSingle])
        rt.player.setDocument(splitDoc)
        XCTAssertEqual(rt.player.document.blocks.count, 2)
        rt.player.start(at: 1)
        let movedSplit = await poll(2) { rt.player.blockIndex == 1 }
        XCTAssertTrue(movedSplit)
        rt.player.pause()
        XCTAssertEqual(engine.spokenReport().block, 0)
        XCTAssertEqual(engine.spokenReport().final, 0)
        XCTAssertEqual(engine.spokenPosition().block, 0, "Deck journal block must stay mapped to server block 0, not local split index 1")
    }

    @MainActor
    func testS4_LabRuntimePhaseMatchesSnapshot() async {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("b3-s4-\(UUID().uuidString)")
        let rt = LabRuntime(supportDir: dir, session: NullSessionOwner())
        XCTAssertEqual(rt.phase, rt.snapshot().phase)
        await rt.start(virtual: true)
        XCTAssertEqual(rt.phase, rt.snapshot().phase)
        rt.stop()
        XCTAssertEqual(rt.phase, rt.snapshot().phase)
    }

    func testS5_VirtualLiveAudioScalesWallClockAcrossRates() async {
        // Play a 0.6 s tone in virtual LiveAudio at 1.0x, 1.5x, and 2.0x and verify elapsed wall time tracks sourceDuration / rate.
        let sampleRate = 16_000
        let samples = [Float](repeating: 0, count: Int(Double(sampleRate) * 0.6))
        var wallByRate: [Double: Double] = [:]
        for rate in [1.0, 1.5, 2.0] {
            let audio = virtualAudio()
            audio.programmePlay()
            audio.setProgrammeRate(rate)
            let t0 = Date()
            let ok = await audio.playProgramme(samples, rate: Double(sampleRate), tag: 0, gen: 1)
            wallByRate[rate] = Date().timeIntervalSince(t0)
            XCTAssertTrue(ok)
        }
        XCTAssertGreaterThan(wallByRate[1.0]!, wallByRate[1.5]! * 1.15, "1.5x must finish faster in wall time than 1.0x: \(wallByRate)")
        XCTAssertGreaterThan(wallByRate[1.5]!, wallByRate[2.0]! * 1.10, "2.0x must finish faster in wall time than 1.5x: \(wallByRate)")
    }
}
