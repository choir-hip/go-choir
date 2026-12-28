import XCTest
@testable import AutoradioKit

/// Records every synthesis call with the voice parameter the stage was made with. A stage made for `alpha` or `slow`
/// delays briefly (and honours cancellation), so a rapid pin/document change can be tested while synthesis is in flight.
final class VoiceLog: @unchecked Sendable {
    private let lock = NSLock()
    private var _started: [(voice: String, text: String)] = []
    private var _finished: [(voice: String, text: String)] = []
    private var _cancelled = 0
    func start(_ voice: String, _ text: String) { lock.lock(); _started.append((voice, text)); lock.unlock() }
    func finish(_ voice: String, _ text: String) { lock.lock(); _finished.append((voice, text)); lock.unlock() }
    func cancel() { lock.lock(); _cancelled += 1; lock.unlock() }
    var started: [(voice: String, text: String)] { lock.lock(); defer { lock.unlock() }; return _started }
    var finished: [(voice: String, text: String)] { lock.lock(); defer { lock.unlock() }; return _finished }
    var cancelled: Int { lock.lock(); defer { lock.unlock() }; return _cancelled }
}

/// A test voice stage whose `voice` parameter names its output tag and can delay for tests.
final class RecordingVoice: Voice, @unchecked Sendable {
    static let stageID = "rec-voice"
    static var descriptor: StageDescriptor {
        StageDescriptor(displayName: "recording voice", params: [.text("voice", "Voice", "heart"), .number("speed", "Speed", 1.0, 0.5, 3.0)])
    }
    let voice: String
    let speed: Double
    let log: VoiceLog
    init(_ p: StageParams, log: VoiceLog) {
        voice = p.string("voice", "heart")
        speed = p.double("speed", 1.0)
        self.log = log
    }
    func speak(_ text: AsyncStream<String>) -> AsyncThrowingStream<AudioFrame, Error> {
        let v = voice
        let log = self.log
        return AsyncThrowingStream { c in
            let t = Task {
                for await line in text {
                    log.start(v, line)
                    if v == "alpha" || v == "slow" {
                        try? await Task.sleep(nanoseconds: 250_000_000)
                    }
                    if Task.isCancelled { log.cancel(); c.finish(); return }
                    let tag: Float = v == "alpha" ? 1 : (v == "beta" ? 2 : (v == "maeve" ? 3 : 4))
                    log.finish(v, line)
                    c.yield(AudioFrame(samples: [tag] + [Float](repeating: 0, count: 24_000), sampleRate: 24000, t: 0))
                }
                c.finish()
            }
            c.onTermination = { _ in t.cancel() }
        }
    }
}

final class MesmVoiceNativeTests: XCTestCase {
    override func setUp() { super.setUp(); LabEnvironment.virtualAudio = false; LabEnvironment.promptsAllowed = true }
    override func tearDown() { LabEnvironment.virtualAudio = false; LabEnvironment.promptsAllowed = true; super.tearDown() }

    func testResolveVoiceSettingKeepsPinOtherParamsAndNonMesmStage() {
        let autoWithSpeed = StageSetting(id: VoiceCatalog.bundledStageID, params: ["voice": .string("auto"), "speed": .number(1.5)])
        let resolved = ChoirApp.resolveVoiceSetting(autoWithSpeed, requested: "miles")
        XCTAssertEqual(resolved.id, VoiceCatalog.bundledStageID)
        XCTAssertEqual(resolved.params["voice"], .string("miles"))
        XCTAssertEqual(resolved.params["speed"], .number(1.5), "other saved parameters survive the per-segment voice override")

        let pinned = StageSetting(id: VoiceCatalog.bundledStageID, params: ["voice": .string("maeve"), "speed": .number(1.25)])
        XCTAssertEqual(ChoirApp.resolveVoiceSetting(pinned, requested: "miles"), pinned, "an explicit pin wins over the shared rotation id")

        let bare = StageSetting(id: VoiceCatalog.bundledStageID)
        XCTAssertEqual(ChoirApp.resolveVoiceSetting(bare, requested: "miles").params["voice"], .string("miles"), "a bare StageSetting(mesm) from Components means natural rotation, not Heart")
        XCTAssertEqual(ChoirApp.resolveVoiceSetting(bare, requested: "").params["voice"], .string("auto"))
        XCTAssertEqual(ChoirApp.resolveVoiceSetting(bare, requested: "auto").params["voice"], .string("auto"))
        let downloaded = StageSetting(id: "kokoro", params: ["voice": .string("af_heart")])
        XCTAssertEqual(ChoirApp.resolveVoiceSetting(downloaded, requested: "miles"), downloaded, "a platform-only downloaded voice stays configured")
    }

    @MainActor func testDeckHandsTheSharedVoiceIdToTheEngine() async {
        let deck = Deck(journal: DeckJournal())
        let engine = FakeEngine()
        deck.engine = engine
        var item = DeckItem(id: "e1", kind: "speech")
        item.paragraphs = "One."
        item.voice = "miles"
        _ = await deck.play(item)
        XCTAssertEqual(engine.voices, ["miles"])
    }

    private func player(_ log: VoiceLog, voice: StageSetting, doc: ProgrammeDocument) -> ProgrammePlayer {
        let r = StageRegistry.builtIn()
        r.register(.voice, RecordingVoice.self) { RecordingVoice($0, log: log) }
        var cfg = StageRegistry.defaultConfiguration()
        cfg.set(.voice, voice)
        return ProgrammePlayer(audio: virtualAudio(), registry: r, log: EventLog(clock: LabClock()), configuration: cfg, document: doc)
    }

    func testPrefetchBindsTheImmutableVoiceEvenWhenPinChangesBeforeItRuns() async {
        let log = VoiceLog()
        let p = player(log, voice: StageSetting(id: "rec-voice", params: ["voice": .string("beta")]),
                       doc: ProgrammeDocument(id: "none", title: "", blocks: []))
        p.prefetchFirstSentence(of: ["Hello there."], voice: StageSetting(id: "rec-voice", params: ["voice": .string("alpha")]))
        let beta = StageSetting(id: "rec-voice", params: ["voice": .string("beta")])
        p.setDocument(ProgrammeDocument(id: "d1", title: "D", blocks: [.speech(text: "Hello there.")]), voice: beta)
        p.begin(at: 0)
        let ok = await poll(30) { p.renderPosition() != nil || log.finished.contains { $0.voice == "beta" } }
        XCTAssertTrue(ok)
        _ = await poll(30) { log.started.contains { $0.voice == "alpha" } }
        XCTAssertTrue(log.started.contains { $0.voice == "alpha" }, "the prefetch task kept its captured alpha config: \(log.started)")
        XCTAssertTrue(log.started.contains { $0.voice == "beta" }, "the document block spoke with the new beta voice: \(log.started)")
    }

    func testSetDocumentCancelsTheOldDocumentsLookahead() async {
        let log = VoiceLog()
        let alpha = StageSetting(id: "rec-voice", params: ["voice": .string("alpha")])
        let beta = StageSetting(id: "rec-voice", params: ["voice": .string("beta")])
        let p = player(log, voice: alpha, doc: ProgrammeDocument(id: "none", title: "", blocks: []))
        let first = ProgrammeDocument(id: "d1", title: "D1", blocks: [.speech(text: "Opening block."), .speech(text: "Second block waits.")])
        p.setDocument(first, voice: alpha)
        p.begin(at: 0)
        let looked = await poll(30) { log.started.contains { $0.voice == "alpha" && $0.text == "Second block waits." } }
        XCTAssertTrue(looked, "block 0 scheduled the lookahead with alpha: \(log.started)")
        // Rapid Next/document change while alpha lookahead runs: old document lookahead is cancelled, new doc uses beta.
        let next = ProgrammeDocument(id: "d2", title: "D2", blocks: [.speech(text: "New block.")])
        p.setDocument(next, voice: beta)
        p.begin(at: 0)
        let spoke = await poll(30) { log.finished.contains { $0.voice == "beta" && $0.text == "New block." } }
        XCTAssertTrue(spoke, "new document speaks with beta: \(log.finished)")
        let cancelled = await poll(5) { log.cancelled >= 1 }
        XCTAssertTrue(cancelled, "old lookahead was cancelled")
        XCTAssertFalse(log.finished.contains { $0.voice == "alpha" && $0.text == "Second block waits." })
    }

    func testPrefetchCommitAfterResetIsDropped() async {
        let log = VoiceLog()
        let alpha = StageSetting(id: "rec-voice", params: ["voice": .string("alpha")])
        let p = player(log, voice: alpha, doc: ProgrammeDocument(id: "none", title: "", blocks: []))
        p.beforePrefetchInstallForTesting = { [weak p] in
            p?.beforePrefetchInstallForTesting = nil
            p?.resetForAccountSwitch()
        }
        p.prefetchFirstSentence(of: ["Stale prefetch."], voice: alpha)
        XCTAssertFalse(p.hasAheadForTesting, "a prefetch whose commit races reset installs nothing")
        try? await Task.sleep(nanoseconds: 350_000_000)
        XCTAssertFalse(log.finished.contains { $0.text == "Stale prefetch." }, "the dropped prefetch task was cancelled")
    }

    func testOldLoopLookaheadCommitAfterResetIsDropped() async {
        let log = VoiceLog()
        let alpha = StageSetting(id: "rec-voice", params: ["voice": .string("alpha")])
        let p = player(log, voice: alpha, doc: ProgrammeDocument(id: "none", title: "", blocks: []))
        p.setDocument(ProgrammeDocument(id: "d1", title: "D", blocks: [.speech(text: "First block."), .speech(text: "Second block waits.")]), voice: alpha)
        p.beforeLookaheadInstallForTesting = { [weak p] in
            p?.beforeLookaheadInstallForTesting = nil
            p?.resetForAccountSwitch()
        }
        p.begin(at: 0)
        let reset = await poll(5) { p.document.id == "none" }
        XCTAssertTrue(reset)
        try? await Task.sleep(nanoseconds: 350_000_000)
        XCTAssertFalse(p.hasAheadForTesting, "the old loop's lookahead cannot install after reset")
        XCTAssertFalse(log.finished.contains { $0.text == "Second block waits." }, "the dropped lookahead was cancelled")
    }

    func testStopWinsWithoutDocumentChange() {
        for full in [false, true] {
            let p = player(VoiceLog(), voice: StageSetting(id: "rec-voice"), doc: ProgrammeDocument(id: "prior", title: "", blocks: []))
            p.audio.beforeProgrammeScheduleForTesting = { [weak p] in
                if full { p?.audio.stop() } else { p?.audio.programmeStop() }
            }
            XCTAssertFalse(p.audio.commitProgrammeBuffer(valid: { true }) { XCTFail("late PCM") })
        }
    }

    func testPreviewCanBindAfterStartupButNeverAfterExplicitStop() {
        let audio = virtualAudio()
        let request = audio.voiceToken()
        audio.interrupted()
        XCTAssertNotNil(audio.bindAfterStartup(request))
        audio.stopVoice()
        XCTAssertNil(audio.bindAfterStartup(request))
    }

    func testLateProducerCannotEnterAfterResetOrInterruption() async {
        let p = player(VoiceLog(), voice: StageSetting(id: "rec-voice"), doc: ProgrammeDocument(id: "prior", title: "", blocks: []))
        let before = p.audio.voiceToken()
        p.resetForAccountSwitch()
        let holds = Locked<Int>(0)
        p.audio.onVoiceHold = { on in if on { holds.write { $0 += 1 } } }
        await LiveAudio.$producerToken.withValue(before) {
            await p.speak(LocalSpeaker.stream([]))
        }
        XCTAssertEqual(holds.value, 0)
        let oldNode = p.audio.voiceToken()
        p.audio.interrupted()
        XCTAssertFalse(p.audio.commitVoiceFrame(oldNode) { XCTFail("frame crossed engine lifetime") })
        let oldAccount = p.audio.voiceToken()
        AccountWipe.bumpGeneration()
        XCTAssertFalse(p.audio.commitVoiceFrame(oldAccount) { XCTFail("frame crossed account lifetime") })
    }

    func testStopReleasesVoiceWaitingForFirstFrame() async {
        let a = virtualAudio()
        let held = Locked<Bool>(false)
        a.onVoiceHold = { value in held.write { $0 = value } }
        let (stream, producer) = AsyncThrowingStream<AudioFrame, Error>.makeStream()
        let playing = Task { await a.playVoice(stream) }
        let started = await poll(1) { held.value }
        XCTAssertTrue(started)
        a.stopVoice()
        let released = await poll(0.5) { !held.value }
        producer.finish()
        await playing.value
        XCTAssertTrue(released)
    }

    func testVirtualStopReleasesVoiceHoldPromptly() async {
        let a = virtualAudio()
        let held = Locked<Bool>(false)
        a.onVoiceHold = { value in held.write { $0 = value } }
        let task = Task { await a.playVoice(LocalSpeaker.stream([AudioFrame(samples: Array(repeating: 0, count: 48000), sampleRate: 16000, t: 0)])) }
        let started = await poll(1) { held.value }
        XCTAssertTrue(started)
        a.stopVoice()
        let stopped = await poll(0.5) { !held.value }
        task.cancel()
        await task.value
        XCTAssertTrue(stopped)
    }

    func testVoiceStopRejectsLateFrameButAcceptsFreshStream() {
        let p = player(VoiceLog(), voice: StageSetting(id: "rec-voice"), doc: ProgrammeDocument(id: "prior", title: "", blocks: []))
        let old = p.audio.voiceToken()
        p.audio.stopVoice()
        XCTAssertFalse(p.audio.commitVoiceFrame(old) { XCTFail("late voice frame") })
        XCTAssertTrue(p.audio.commitVoiceFrame(p.audio.voiceToken()) {})
        let fresh = p.audio.voiceToken()
        p.audio.stop()
        XCTAssertFalse(p.audio.commitVoiceFrame(fresh) { XCTFail("late frame after teardown") })
    }

    func testResetJustBeforeScheduleRefusesOldPCM() async {
        let p = player(VoiceLog(), voice: StageSetting(id: "rec-voice"), doc: ProgrammeDocument(id: "prior", title: "", blocks: []))
        var scheduled = false
        p.audio.beforeProgrammeScheduleForTesting = { [weak p] in p?.resetForAccountSwitch() }
        let accepted = p.audio.commitProgrammeBuffer(valid: { p.document.id == "prior" }) {
            scheduled = true
        }
        XCTAssertEqual(p.document.id, "none")
        XCTAssertFalse(accepted)
        XCTAssertFalse(scheduled)
    }

    func testOldLoopPlayheadInstallAfterResetIsRefused() async {
        let log = VoiceLog()
        let alpha = StageSetting(id: "rec-voice", params: ["voice": .string("alpha")])
        let p = player(log, voice: alpha, doc: ProgrammeDocument(id: "none", title: "", blocks: []))
        p.setDocument(ProgrammeDocument(id: "d1", title: "D", blocks: [.speech(text: "Hello playhead.")]), voice: alpha)
        p.audio.beforePlayheadInstallForTesting = { [weak p] in
            p?.audio.beforePlayheadInstallForTesting = nil
            p?.resetForAccountSwitch()
        }
        p.begin(at: 0)
        let reset = await poll(5) { p.document.id == "none" }
        XCTAssertTrue(reset)
        XCTAssertNil(p.renderPosition(), "no stale playhead is installed after reset")
        XCTAssertEqual(p.audio.programmeSamplesHanded, 0, "the reset-fenced block hands no PCM to the output")
    }

    func testAccountResetRemovesCompletedPrefetchedPCMAndDocumentVoiceWithNoDeckCurrent() async {
        let log = VoiceLog()
        let alpha = StageSetting(id: "rec-voice", params: ["voice": .string("alpha")])
        let beta = StageSetting(id: "rec-voice", params: ["voice": .string("beta")])
        let old = ProgrammeDocument(id: "old", title: "Old", blocks: [.speech(text: "Old account words.")])
        let p = player(log, voice: beta, doc: old)
        p.setDocument(old, voice: alpha)
        p.prefetchFirstSentence(of: ["Hello there."], voice: alpha)
        let completed = await poll(10) { log.finished.contains { $0.voice == "alpha" && $0.text == "Hello there." } }
        XCTAssertTrue(completed, "prefetch completed into the ahead PCM cache")
        XCTAssertTrue(p.hasAheadForTesting)
        p.resetForAccountSwitch()
        XCTAssertFalse(p.hasAheadForTesting, "completed prefetched PCM is removed by account reset")
        XCTAssertEqual(p.document.id, "none")
        XCTAssertTrue(p.document.blocks.isEmpty, "document is cleared even with no deck current")
        XCTAssertEqual(p.voiceKey, String(describing: Optional(beta)), "document voice is cleared back to the configured voice")
        XCTAssertNil(p.renderPosition(), "playhead/PCM position is cleared")
        // The same text now has to synthesize again: the old completed PCM was not reused.
        p.setDocument(ProgrammeDocument(id: "new", title: "New", blocks: [.speech(text: "Hello there.")]), voice: alpha)
        p.begin(at: 0)
        let again = await poll(10) { log.finished.filter { $0.voice == "alpha" && $0.text == "Hello there." }.count >= 2 }
        XCTAssertTrue(again, "the completed prefetch PCM was dropped, so the line was synthesized afresh")
        p.resetForAccountSwitch()
    }

    func testAccountResetCancelsInFlightPrefetchWithNoDeckCurrentAndNextSynthesisWorks() async {
        let log = VoiceLog()
        let alpha = StageSetting(id: "rec-voice", params: ["voice": .string("alpha")])
        let p = player(log, voice: alpha, doc: ProgrammeDocument(id: "none", title: "", blocks: []))
        p.prefetchFirstSentence(of: ["Still being synthesized."], voice: alpha)
        let started = await poll(5) { log.started.contains { $0.voice == "alpha" && $0.text == "Still being synthesized." } }
        XCTAssertTrue(started)
        XCTAssertTrue(p.hasAheadForTesting)
        p.resetForAccountSwitch()
        XCTAssertFalse(p.hasAheadForTesting, "in-flight prefetch is removed from ahead")
        let cancelled = await poll(2) { log.cancelled >= 1 }
        XCTAssertTrue(cancelled, "the in-flight prefetch task was cancelled")
        try? await Task.sleep(nanoseconds: 350_000_000)
        XCTAssertFalse(log.finished.contains { $0.text == "Still being synthesized." }, "a cancelled prefetch yields nothing after reset")
        let made = await p.synthesize("After reset.")
        XCTAssertNotNil(made, "synthesis works after account reset")
    }

    @MainActor func testDeckWipeStopsEngineEvenWithNoCurrentItem() {
        let deck = Deck(journal: DeckJournal())
        let engine = FakeEngine()
        deck.engine = engine
        XCTAssertNil(deck.current)
        deck.wipe()
        XCTAssertTrue(engine.log.contains("stopSpoken"), "wipe stops spoken audio independent of Deck.current")
        XCTAssertTrue(engine.log.contains("stopRemote"), "wipe stops remote audio independent of Deck.current")
    }

    @MainActor func testAccountSwitchClearsVoiceChoiceConfigAndHeldDeckButKeepsModels() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("voice-wipe-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let choice = dir.appendingPathComponent("voice-choice.json")
        try Data(#"{"id":"mesm","params":{"voice":"miles"}}"#.utf8).write(to: choice)
        let models = dir.appendingPathComponent("models/kokoro.bin")
        try FileManager.default.createDirectory(at: models.deletingLastPathComponent(), withIntermediateDirectories: true)
        try Data("weights".utf8).write(to: models)
        let r = StageRegistry.builtIn()
        r.register(.voice, id: VoiceCatalog.bundledStageID, descriptor: StageDescriptor(displayName: "Mesm")) { _ in FakeVoice(.ok) }
        let rt = LabRuntime(supportDir: dir, session: NullSessionOwner(), registry: r)
        XCTAssertEqual(rt.configuration.setting(.voice)?.params["voice"], .string("miles"), "the saved pin is active before the account switch")
        let deck = Deck(journal: DeckJournal(storage: dir.appendingPathComponent("deck.json")))
        let engine = FakeEngine()
        deck.engine = engine
        var item = DeckItem(id: "old-a", kind: "speech"); item.paragraphs = "Old account."
        _ = await deck.play(item)
        var held = DeckItem(id: "old-b", kind: "speech"); held.paragraphs = "Still old."
        deck.enqueue(held)
        rt.player.setDocument(ProgrammeDocument(id: "old-player", title: "Old", blocks: [.speech(text: "Old account.")]),
                             voice: StageSetting(id: "mesm", params: ["voice": .string("miles")]))
        rt.player.prefetchFirstSentence(of: ["Old account."], voice: StageSetting(id: "mesm", params: ["voice": .string("miles")]))
        let wipe = AccountWipe()
        wipe.registerStandard(legacyTakeFiles: [], tempDirectory: dir.appendingPathComponent("tmp"), deck: deck, voiceReset: { rt.resetVoiceForAccountSwitch() })
        await wipe.run()
        XCTAssertFalse(FileManager.default.fileExists(atPath: choice.path), "voice-choice.json is cleared at account switch")
        XCTAssertEqual(rt.configuration.setting(.voice), VoiceCatalog.defaultOption.setting, "the live runtime configuration returns to bundled natural rotation")
        XCTAssertEqual(rt.player.queuedTexts, [], "queued read-aloud documents of the old account are cleared")
        XCTAssertEqual(deck.snapshot().held, [], "the deck's held queue is cleared")
        XCTAssertNil(deck.current, "nothing of the old account stays on the deck")
        XCTAssertEqual(rt.player.document.id, "none", "the player document is cleared independent of the deck")
        XCTAssertTrue(rt.player.document.blocks.isEmpty)
        XCTAssertFalse(rt.player.hasAheadForTesting, "no lookahead/prefetch PCM survives an account switch")
        XCTAssertEqual(rt.player.voiceKey, String(describing: Optional(VoiceCatalog.defaultOption.setting)), "document voice is cleared back to the default")
        XCTAssertTrue(FileManager.default.fileExists(atPath: models.path), "downloaded model files stay")
    }
}
