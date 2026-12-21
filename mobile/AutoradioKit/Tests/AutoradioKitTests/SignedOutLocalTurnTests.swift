import XCTest
@testable import AutoradioKit

// K21 O3: a signed-out listener's voice turn is answered by the phone's own model over what the phone holds, and sends nothing.
// The failure list (written first; each has a test below):
//  T1 A signed-out turn (typed or hands-free) makes a desk or System 1, or leaves the phone in any way; it must make neither, retrieve once, speak, and leave an answered entry.
//  T2 No local model is ready: the turn must be refused cleanly (hands-free stays off, no conversation entry, no stage made).
//  T3 A sign-out begins while a local turn runs: nothing may be written or said after it, and every gate reads shut at once.
//  T4 A signed-out turn teaches the learned voice something (or its voice is even judged): it must not.
//  T5 The local prompt tells the listener a desk is coming (it IS the answer here), or leaves out the open page or the retrieved passages.
//  T6 The signed-in path moves: the existing suites (HandsFree, HandsFreeToggle, LocalAck, ListenerPipeline, AccountWipe, ChoirClient) stay green.
//  T8 Audio of a signed-out listener is retained before the turn commits, or the learned voice is judged/adapted from >= 1.2 s of it (the voice model must be asked nothing, nothing kept).
//  T9 A conversation write (begin, sentence, finish, fail, the refusal) lands after a sign-out began.
//  T10 A capture begun by push-to-talk or the VAD (`beginTurn`) is not decided cloud-or-local before its first await, so a sign-in before its pipeline starts sends signed-out audio to the cloud.
//  T7 Gate accessors disagree with each other (`accountOpen` must still mean "a key"; sign-out shuts every one of them).

/// Counts how often the engine made it and used it. A signed-out turn must not even resolve these.
final class SpyDesk: Desk, @unchecked Sendable {
    static let stageID = "spy-desk"
    static var descriptor: StageDescriptor { StageDescriptor(displayName: "spy desk") }
    nonisolated(unsafe) static var made = 0, submitted = 0
    init(_ p: StageParams) { Self.made += 1 }
    func submit(_ turn: DeskTurn) -> AsyncThrowingStream<Revision, Error> { Self.submitted += 1; return AsyncThrowingStream { $0.finish() } }
}
final class SpySystem1: System1, @unchecked Sendable {
    static let stageID = "spy-s1"
    static var descriptor: StageDescriptor { StageDescriptor(displayName: "spy s1") }
    nonisolated(unsafe) static var made = 0, asked = 0
    init(_ p: StageParams) { Self.made += 1 }
    func answer(_ input: System1Input) async throws -> [System1Answer] { Self.asked += 1; return [] }
}
/// The registry's holder in these tests: records the retrieval ask. The engine uses it for `retrieve` only; a signed-out turn's lines are written by the on-device model.
final class SpyHolder: Holder, @unchecked Sendable {
    static let stageID = "spy-holder"
    static var descriptor: StageDescriptor { StageDescriptor(displayName: "spy holder") }
    nonisolated(unsafe) static var asks: [(words: String, title: String, address: String)] = []
    nonisolated(unsafe) static var linesAsked = 0
    init(_ p: StageParams) {}
    func retrieve(words: String, pageTitle: String, pageAddress: String) async -> RetrievalContext? {
        Self.asks.append((words, pageTitle, pageAddress))
        return FakeRetrieval.context([FakeDoc(id: "d1", title: "Harbour bridge repairs", address: "pub:bridge", text: "The council approved repairs to the harbour bridge on Tuesday.")], words, onAir: pageTitle)
    }
    func lines(for input: HolderInput) -> AsyncStream<String> { Self.linesAsked += 1; return AsyncStream { $0.finish() } }
}

final class SpokenPlayback: PlaybackControl, @unchecked Sendable {
    private let lock = NSLock()
    private var _speaks = 0
    var speaks: Int { lock.lock(); defer { lock.unlock() }; return _speaks }
    func position() async -> ProgramPosition { ProgramPosition(programmeID: "p", blockIndex: 1, context: "ctx") }
    func setLevel(_ level: PlayLevel) async {}
    func speak(_ frames: AsyncThrowingStream<AudioFrame, Error>) async { lock.lock(); _speaks += 1; lock.unlock(); do { for try await _ in frames {} } catch {} }
    func apply(_ revision: Revision) async {}
    func resume() async {}
    func stopVoice() async {}
}

/// Counts what the voice model is asked to embed.
final class CountingEmbedder: VoiceEmbedder, @unchecked Sendable {
    private let inner = FakeEmbedder()
    private let lock = NSLock()
    private var _n = 0
    var count: Int { lock.lock(); defer { lock.unlock() }; return _n }
    func reset() { lock.lock(); _n = 0; lock.unlock() }
    var isReady: Bool { true }
    func embed(_ samples: [Float]) async -> [Float]? { lock.lock(); _n += 1; lock.unlock(); return await inner.embed(samples) }
}

final class SignedOutLocalTurnTests: XCTestCase {
    static let page = FrontPage(address: "pub:front", title: "The Front Page", kind: "paper")
    let reply = "The council approved repairs to the harbour bridge.\nIt is the lead story on the front page.\n"

    override func setUp() {
        TurnGate.shared.resetForTests(); HandsFreeSwitch.shared.set(false)
        Conversation.shared.clear(); LocalLanguage.model = nil
        SpyDesk.made = 0; SpyDesk.submitted = 0; SpySystem1.made = 0; SpySystem1.asked = 0; SpyHolder.asks = []; SpyHolder.linesAsked = 0
        ScriptedTranscriber.finals = []; ScriptedTranscriber.sessions = []
    }
    override func tearDown() {
        HandsFreeSwitch.shared.set(false); TurnGate.shared.resetForTests(); LocalLanguage.model = nil; Conversation.shared.clear()
    }

    func signedOut(modelReady: Bool = true) {
        TurnGate.shared.keyPresent = { false }
        TurnGate.shared.localTurnReady = { modelReady }
    }

    func make(gate: SpeakerGate? = nil, pb: PlaybackControl = SpokenPlayback()) -> (TurnEngine, EventLog) {
        let r = StageRegistry.builtIn()
        r.register(.system1, SpySystem1.self) { SpySystem1($0) }
        r.register(.desk, SpyDesk.self) { SpyDesk($0) }
        r.register(.holder, SpyHolder.self) { SpyHolder($0) }
        r.register(.voice, StubVoice.self) { StubVoice($0) }
        r.register(.speechBounds, LoudBounds.self) { LoudBounds($0) }
        r.register(.transcriber, ScriptedTranscriber.self) { ScriptedTranscriber($0) }
        var cfg = StageRegistry.defaultConfiguration()
        cfg.set(.addressing, .init(id: "open")); cfg.set(.speechBounds, .init(id: "loud-bounds")); cfg.set(.transcriber, .init(id: "scripted-tr"))
        cfg.set(.system1, .init(id: SpySystem1.stageID)); cfg.set(.voice, .init(id: "stub-voice"))
        cfg.set(.holder, .init(id: SpyHolder.stageID)); cfg.set(.desk, .init(id: SpyDesk.stageID))
        let log = EventLog(clock: LabClock())
        var env = EngineEnvironment(registry: r, log: log, playback: pb, frontPage: { Self.page }, pageText: { _ in "Council approves harbour bridge repairs." })
        if let gate { env.speakerGate = gate }
        return (TurnEngine(env: env, configuration: cfg), log)
    }

    private var t = 0.0
    func frame(loud: Bool) -> AudioFrame {
        defer { t += 0.032 }
        return AudioFrame(samples: [Float](repeating: loud ? 0.5 : 0, count: 512), sampleRate: 16000, t: t)
    }
    func push(_ e: TurnEngine, loud: Bool, _ n: Int) async { for _ in 0..<n { await e.ingestHandsFree(frame(loud: loud)) } }
    func askByVoice(_ e: TurnEngine, _ words: String) async {
        ScriptedTranscriber.finals = [words]
        await push(e, loud: true, 20); await push(e, loud: false, 45)
    }
    func noCloudWasTouched(_ why: String = "") {
        XCTAssertEqual(SpyDesk.made, 0, "the desk is never made \(why)"); XCTAssertEqual(SpyDesk.submitted, 0)
        XCTAssertEqual(SpySystem1.made, 0, "System 1 is never made \(why)"); XCTAssertEqual(SpySystem1.asked, 0)
    }

    // T1 (typed)
    func testATypedSignedOutTurnIsAnsweredOnThePhoneWithNoDeskAndNoSystem1() async throws {
        signedOut(); LocalLanguage.model = FakeLocalModel(reply: reply)
        let pb = SpokenPlayback()
        let (engine, log) = make(pb: pb)
        let started = await engine.typedTurn("what is the front page about", front: Self.page)
        XCTAssertTrue(started)
        await engine.waitUntilIdle()
        noCloudWasTouched("for a signed-out typed turn")
        XCTAssertEqual(SpyHolder.asks.count, 1, "the phone's holdings are searched once")
        XCTAssertEqual(SpyHolder.asks.first?.title, "The Front Page"); XCTAssertEqual(SpyHolder.asks.first?.address, "pub:front")
        XCTAssertEqual(SpyHolder.linesAsked, 0, "the registry's holder only retrieves; the on-device model writes the lines")
        let e = try XCTUnwrap(Conversation.shared.entries().last)
        XCTAssertEqual(e.status, "answered")
        XCTAssertEqual(e.answer, "The council approved repairs to the harbour bridge. It is the lead story on the front page.")
        XCTAssertGreaterThanOrEqual(pb.speaks, 2, "the cue and the answer are spoken")
        XCTAssertTrue(log.events(since: 0).contains { if case .note(let n) = $0.event { return n.hasPrefix("local-only turn") } else { return false } })
    }

    // T1 (hands-free)
    func testASpokenSignedOutTurnIsAnsweredOnThePhoneWithNoDeskAndNoSystem1() async throws {
        signedOut(); LocalLanguage.model = FakeLocalModel(reply: reply)
        let (engine, _) = make()
        await askByVoice(engine, "what is the front page about")
        let done = await poll(8) { Conversation.shared.entries().last?.status == "answered" }
        XCTAssertTrue(done, "the spoken question is answered: \(Conversation.shared.entries())")
        await engine.waitUntilIdle()
        noCloudWasTouched("for a signed-out spoken turn")
        XCTAssertEqual(SpyHolder.asks.count, 1)
        XCTAssertEqual(Conversation.shared.entries().last?.question, "what is the front page about")
        XCTAssertEqual(Conversation.shared.entries().count, 1)
    }

    func testHandsFreeCanBeSwitchedOnSignedOutOnlyWhenTheLocalModelIsReady() {
        signedOut(modelReady: true)
        HandsFreeSwitch.shared.set(true)
        XCTAssertTrue(HandsFreeSwitch.shared.isOn, "signed out with the model ready: the radio may listen for a local turn")
        HandsFreeSwitch.shared.set(false)
        signedOut(modelReady: false)
        HandsFreeSwitch.shared.set(true)
        XCTAssertFalse(HandsFreeSwitch.shared.isOn, "no model: it only listens, as before")
    }

    // T2
    func testWithNoLocalModelAnythingSignedOutIsRefusedCleanly() async throws {
        signedOut(modelReady: false); LocalLanguage.model = FakeLocalModel(reply: reply)
        let (engine, _) = make()
        HandsFreeSwitch.shared.set(true)
        XCTAssertFalse(HandsFreeSwitch.shared.isOn)
        let typed = await engine.typedTurn("what is the front page about", front: Self.page)
        XCTAssertFalse(typed, "a typed turn is not started")
        await askByVoice(engine, "what is the front page about")
        await engine.waitUntilIdle()
        try await Task.sleep(nanoseconds: 300_000_000)
        noCloudWasTouched("when nothing can answer")
        XCTAssertTrue(SpyHolder.asks.isEmpty, "nothing is searched either")
        XCTAssertTrue(Conversation.shared.entries().isEmpty, "no entry: the turn never began")
        let phase = await engine.phase
        XCTAssertEqual(phase, .playing)
    }

    func testASwitchOffEngineRefusesALocalTurnToo() async throws {
        signedOut(); LocalLanguage.model = FakeLocalModel(reply: reply)
        TurnGate.shared.allowed = false
        let (engine, _) = make()
        let typed = await engine.typedTurn("what is the front page about", front: Self.page)
        XCTAssertFalse(typed)
        XCTAssertFalse(TurnGate.shared.localOnlyAllowed); XCTAssertFalse(TurnGate.shared.canAcceptTurn); XCTAssertFalse(TurnGate.shared.handsFreeOpen)
        noCloudWasTouched()
    }

    // T3
    func testASignOutDuringALocalTurnStopsItAndNothingIsWrittenAfter() async throws {
        signedOut(); LocalLanguage.model = FakeLocalModel(pieces: ["First the council voted.\n", "Then the bridge was closed.\n", "Then the harbour reopened.\n"], pieceDelay: 0.25)
        let (engine, _) = make()
        let epoch = TurnGate.shared.epoch
        let started = await engine.typedTurn("what happened at the harbour", front: Self.page)
        XCTAssertTrue(started)
        let first = await poll(6) { !(Conversation.shared.entries().last?.answer ?? "").isEmpty }
        XCTAssertTrue(first, "the answer began")
        let release = Locked<Bool>(false)
        let task = TurnGate.shared.signOut { await engine.endForSignOut(); while !release.value { try? await Task.sleep(nanoseconds: 10_000_000) } }
        XCTAssertFalse(TurnGate.shared.admits(epoch), "the turn's epoch is refused at once")
        XCTAssertFalse(TurnGate.shared.allowed); XCTAssertFalse(TurnGate.shared.localOnlyAllowed)
        XCTAssertFalse(TurnGate.shared.canAcceptTurn); XCTAssertFalse(TurnGate.shared.handsFreeOpen); XCTAssertFalse(TurnGate.shared.hasAccountKey)
        HandsFreeSwitch.shared.set(true)
        XCTAssertFalse(HandsFreeSwitch.shared.isOn, "voice cannot be switched on while the account signs out")
        let typed = await engine.typedTurn("and then", front: Self.page)
        XCTAssertFalse(typed, "no new local turn starts during the sign-out")
        let atSignOut = Conversation.shared.entries().last?.answer ?? ""
        try await Task.sleep(nanoseconds: 800_000_000)
        XCTAssertEqual(Conversation.shared.entries().last?.answer ?? "", atSignOut, "not one word is written after the sign-out began")
        release.value = true; await task.value
        XCTAssertFalse(TurnGate.shared.admits(epoch), "the old turn stays refused after the sequence ends")
        XCTAssertNotEqual(Conversation.shared.entries().last?.status, "answered")
        await engine.waitUntilIdle()
        noCloudWasTouched()
    }

    // T4 / T8
    private func loudSpeech(_ e: TurnEngine, seconds: Double) async { await push(e, loud: true, Int((seconds / 0.032).rounded(.up))) }
    func testASignedOutTurnNeverTeachesOrJudgesTheLearnedVoice() async throws {
        signedOut(); LocalLanguage.model = FakeLocalModel(reply: reply)
        let embedder = CountingEmbedder()
        let gate = SpeakerGate(url: nil, embedder: embedder)
        for i in 0..<3 { await gate.learn([Float](repeating: 0.1, count: 32_000 + i * 160)) }
        XCTAssertTrue(gate.learned, "the voice is learned (the precondition for adaptation)")
        embedder.reset()
        let (engine, log) = make(gate: gate)
        // Well past the 1.2 s / 16,000 samples at which a signed-in turn's voice is judged: 45 frames of 0.032 s = 1.44 s = 23,040 samples.
        ScriptedTranscriber.finals = ["what is the front page about"]
        await push(engine, loud: true, 45)
        let kept = await engine.hf.samples.count
        XCTAssertEqual(kept, 0, "no audio of a signed-out listener is retained while the turn is heard")
        await push(engine, loud: false, 45)
        let done = await poll(8) { Conversation.shared.entries().last?.status == "answered" }
        XCTAssertTrue(done, "an answered turn is exactly what would adapt the voice when signed in")
        await engine.waitUntilIdle()
        try await Task.sleep(nanoseconds: 300_000_000)
        XCTAssertEqual(embedder.count, 0, "the voice model was never asked about a signed-out turn (no judge, no learn)")
        XCTAssertFalse(log.events(since: 0).contains { if case .note(let n) = $0.event { return n.hasPrefix("speaker:") } else { return false } }, "no speaker verdict is logged for a signed-out turn")
        noCloudWasTouched()
    }
    func testASignedInListenersAudioIsStillKeptAndJudged() async throws {
        TurnGate.shared.keyPresent = { true }; TurnGate.shared.localTurnReady = { true }
        let embedder = CountingEmbedder()
        let gate = SpeakerGate(url: nil, embedder: embedder)
        for i in 0..<3 { await gate.learn([Float](repeating: 0.1, count: 32_000 + i * 160)) }
        embedder.reset()
        let (engine, _) = make(gate: gate)
        await push(engine, loud: true, 45)
        let kept = await engine.hf.samples.count
        XCTAssertGreaterThanOrEqual(kept, 21_000, "the control: signed in, the audio is kept for the learned voice")
        let judged = await poll(4) { embedder.count > 0 }
        XCTAssertTrue(judged, "the control: signed in, the voice is judged after about a second")
    }

    // T5
    func testTheLocalPromptAnswersDirectlyFromThePageAndPassagesAndPromisesNoDesk() async throws {
        signedOut(); let model = FakeLocalModel(reply: reply); LocalLanguage.model = model
        let (engine, _) = make()
        _ = await engine.typedTurn("what did the council say about the harbour bridge", front: Self.page)
        await engine.waitUntilIdle()
        let asked = try XCTUnwrap(model.asked.first)
        XCTAssertEqual(asked.system, AckPrompt.localOnlySystem())
        XCTAssertTrue(asked.system.contains("what you say now is the whole answer"))
        XCTAssertFalse(asked.system.contains("the desk's answer is ready"), "it does not hold for a desk")
        XCTAssertFalse(asked.system.contains("working on the answer"))
        XCTAssertTrue(asked.prefix.contains("The Front Page"), "the open page")
        XCTAssertTrue(asked.prefix.contains("Council approves harbour bridge repairs."), "the open page's text")
        XCTAssertTrue(asked.prefix.contains("Passages this phone holds"), "the retrieved passages")
        XCTAssertTrue(asked.prefix.contains("Harbour bridge repairs"))
        XCTAssertTrue(asked.suffix.contains("what did the council say about the harbour bridge"))
    }

    func testTheSignedInPromptIsUnchanged() async throws {
        let model = FakeLocalModel(reply: reply); LocalLanguage.model = model
        let holder = LocalAckHolder(StageParams(), history: AckHistory())
        var got: [String] = []
        for await l in holder.lines(for: HolderInput(listenerWords: "what is up", answers: [], pageTitle: "The Front Page", pageKind: "paper", retrieved: nil)) { got.append(l) }
        XCTAssertFalse(got.isEmpty)
        XCTAssertEqual(model.asked.first?.system, AckPrompt.system())
        XCTAssertFalse(model.asked.first?.prefix.contains("Passages this phone holds") ?? true)
    }

    func testWhenNothingIsHeldTheLocalPromptCarriesTheRetrievalsOwnNothingFoundWords() async throws {
        let model = FakeLocalModel(reply: "The page and what this phone holds do not cover that."); LocalLanguage.model = model
        let none = FakeRetrieval.context([], "tell me about quantum gardens")
        let holder = LocalAckHolder(StageParams(), history: AckHistory())
        for await _ in holder.lines(for: HolderInput(listenerWords: "tell me about quantum gardens", answers: [], pageTitle: "The Front Page", pageKind: "paper", retrieved: none, localOnly: true)) {}
        XCTAssertTrue(model.asked.first?.prefix.contains("Nothing on this phone matches") ?? false)
    }

    // L2: the model writes nothing, or is not loaded: the turn is closed with a plain note, never left open or answered
    func testALocalModelThatSaysNothingEndsTheTurnWithANoteNotAnOpenCard() async throws {
        signedOut(); LocalLanguage.model = FakeLocalModel(reply: "")
        let (engine, _) = make()
        _ = await engine.typedTurn("what is the front page about", front: Self.page)
        await engine.waitUntilIdle()
        let e = try XCTUnwrap(Conversation.shared.entries().last)
        XCTAssertEqual(e.status, "failed"); XCTAssertFalse(e.note.isEmpty); XCTAssertTrue(e.answer.isEmpty)
        noCloudWasTouched()
    }
    func testAModelThatUnloadsAfterTheGateSaidYesEndsTheTurnWithANote() async throws {
        signedOut(); LocalLanguage.model = FakeLocalModel(reply: reply, loaded: false)
        let (engine, _) = make()
        _ = await engine.typedTurn("what is the front page about", front: Self.page)
        await engine.waitUntilIdle()
        XCTAssertEqual(Conversation.shared.entries().last?.status, "failed")
        noCloudWasTouched()
    }

    // T7
    func testTheGateAccessorsAgree() {
        let g = TurnGate.shared
        // Engine alone (no reader wired): signed in as far as the gate knows.
        XCTAssertTrue(g.hasAccountKey); XCTAssertTrue(g.accountOpen); XCTAssertTrue(g.allowed); XCTAssertFalse(g.localOnlyAllowed); XCTAssertTrue(g.canAcceptTurn); XCTAssertTrue(g.handsFreeOpen)
        // Signed in.
        g.keyPresent = { true }; g.localTurnReady = { true }
        XCTAssertTrue(g.hasAccountKey); XCTAssertTrue(g.accountOpen); XCTAssertFalse(g.localOnlyAllowed, "a signed-in turn is never a local one")
        // Signed out, model not ready.
        g.keyPresent = { false }; g.localTurnReady = nil
        XCTAssertFalse(g.hasAccountKey); XCTAssertFalse(g.accountOpen, "accountOpen still means a key"); XCTAssertFalse(g.allowed); XCTAssertFalse(g.localOnlyAllowed)
        XCTAssertFalse(g.canAcceptTurn); XCTAssertFalse(g.handsFreeOpen)
        // Signed out, model ready.
        g.localTurnReady = { true }
        XCTAssertFalse(g.hasAccountKey); XCTAssertFalse(g.accountOpen); XCTAssertFalse(g.allowed)
        XCTAssertTrue(g.localOnlyAllowed); XCTAssertTrue(g.canAcceptTurn); XCTAssertTrue(g.handsFreeOpen)
        // A screen holding turns back (the microphone check) holds local turns too, but not the switch.
        g.hold(); XCTAssertFalse(g.localOnlyAllowed); XCTAssertFalse(g.canAcceptTurn); XCTAssertTrue(g.handsFreeOpen); g.release()
        // Switched off.
        g.allowed = false; XCTAssertFalse(g.localOnlyAllowed); XCTAssertFalse(g.handsFreeOpen); XCTAssertFalse(g.hasAccountKey); g.allowed = true
        // Reset forgets the readiness reader.
        g.resetForTests(); XCTAssertNil(g.localTurnReady); XCTAssertNil(g.keyPresent)
    }

    func testASignOutShutsEveryAccessorAndAnOldEpochStaysRefusedAfterIt() async {
        let g = TurnGate.shared
        g.keyPresent = { false }; g.localTurnReady = { true }
        let e0 = g.epoch
        XCTAssertTrue(g.admits(e0)); XCTAssertTrue(g.localOnlyAllowed)
        let release = Locked<Bool>(false)
        let task = g.signOut { while !release.value { try? await Task.sleep(nanoseconds: 10_000_000) } }
        XCTAssertFalse(g.admits(e0)); XCTAssertFalse(g.localOnlyAllowed); XCTAssertFalse(g.canAcceptTurn); XCTAssertFalse(g.handsFreeOpen); XCTAssertFalse(g.hasAccountKey); XCTAssertFalse(g.allowed)
        release.value = true; await task.value
        XCTAssertFalse(g.admits(e0), "the epoch moved: the turn that began before is refused for good")
        XCTAssertTrue(g.localOnlyAllowed, "a later signed-out turn, under the new epoch, may run locally")
        XCTAssertTrue(g.admits(g.epoch))
    }

    // T9: a sign-out that begins after the turn was committed but before the pipeline's first conversation write: the refusal branch writes nothing at all
    func testASignOutBeforeTheRefusalWritesNothingToTheConversation() async throws {
        TurnGate.shared.keyPresent = { false }
        let calls = Locked<Int>(0)
        let release = Locked<Bool>(false)
        let task = Locked<Task<Void, Never>?>(nil)
        let (engine, _) = make()
        // 1st read: the typed turn's own check (ready). 2nd: the pipeline's re-ask: the sign-out begins and the model reads as gone.
        TurnGate.shared.localTurnReady = {
            let n = calls.write { $0 += 1; return $0 }
            if n == 2 { task.write { $0 = TurnGate.shared.signOut { await engine.endForSignOut(); while !release.value { try? await Task.sleep(nanoseconds: 10_000_000) } } } }
            return n < 2
        }
        LocalLanguage.model = FakeLocalModel(reply: reply)
        let epoch = TurnGate.shared.epoch
        let started = await engine.typedTurn("what is the front page about", front: Self.page)
        XCTAssertTrue(started)
        let shut = await poll(4) { TurnGate.shared.signedOutShut }
        XCTAssertTrue(shut, "the sign-out began at the pipeline's re-ask")
        XCTAssertFalse(TurnGate.shared.admits(epoch))
        try await Task.sleep(nanoseconds: 300_000_000)
        XCTAssertTrue(Conversation.shared.entries().isEmpty, "neither the question nor a refusal is written once the sign-out began: \(Conversation.shared.entries())")
        release.value = true; await (task.value)?.value
        await engine.waitUntilIdle()
        XCTAssertTrue(Conversation.shared.entries().isEmpty)
        noCloudWasTouched()
    }

    // The refusal, when the phone's model is really gone and nothing signs out, is still written (inside the gate), plainly.
    func testAModelThatIsGoneWhenThePipelineStartsRefusesInPlainWords() async throws {
        TurnGate.shared.keyPresent = { false }
        let calls = Locked<Int>(0)
        TurnGate.shared.localTurnReady = { calls.write { $0 += 1; return $0 } < 2 }
        LocalLanguage.model = FakeLocalModel(reply: reply)
        let (engine, _) = make()
        let started = await engine.typedTurn("what is the front page about", front: Self.page)
        XCTAssertTrue(started)
        await engine.waitUntilIdle()
        let e = try XCTUnwrap(Conversation.shared.entries().last)
        XCTAssertEqual(e.status, "failed"); XCTAssertEqual(e.note, "Sign in first, then ask.")
        noCloudWasTouched()
    }

    // T9: the sign-out begins when the model is about to produce its first sentence: no sentence, no finish, no spoken word after it
    func testASignOutRightBeforeALocalSentenceMeansNoSentenceAndNoFinish() async throws {
        signedOut()
        let release = Locked<Bool>(false)
        let task = Locked<Task<Void, Never>?>(nil)
        let epoch = TurnGate.shared.epoch
        LocalLanguage.model = SignOutBeforeFirstPieceModel(reply: reply) {
            task.write { $0 = TurnGate.shared.signOut { while !release.value { try? await Task.sleep(nanoseconds: 10_000_000) } } }
        }
        let pb = SpokenPlayback()
        let (engine2, _) = make(pb: pb)
        let started = await engine2.typedTurn("what is the front page about", front: Self.page)
        XCTAssertTrue(started)
        let began = await poll(6) { TurnGate.shared.signedOutShut }
        XCTAssertTrue(began, "the sign-out began just before the first sentence")
        try await Task.sleep(nanoseconds: 400_000_000)
        let e = Conversation.shared.entries().last
        XCTAssertEqual(e?.answer ?? "", "", "not one sentence was written after the sign-out began")
        XCTAssertNotEqual(e?.status, "answered", "no finish was written either")
        XCTAssertFalse(TurnGate.shared.admits(epoch))
        release.value = true; await (task.value)?.value
        await engine2.endForSignOut()
        await engine2.waitUntilIdle()
        XCTAssertEqual(Conversation.shared.entries().last?.answer ?? "", "")
        XCTAssertNotEqual(Conversation.shared.entries().last?.status, "answered")
        XCTAssertLessThanOrEqual(pb.speaks, 1, "at most the cue; no answer is spoken after the sign-out began")
        noCloudWasTouched()
    }

    // T10: the capture's kind is stamped where it begins
    func testAPushToTalkCaptureSignedOutWithNoLocalModelIsRefused() async throws {
        TurnGate.shared.keyPresent = { false }; TurnGate.shared.localTurnReady = { false }
        LocalLanguage.model = FakeLocalModel(reply: reply)
        let (engine, _) = make()
        await engine.beginTurn(addressed: true, now: 0)
        let t = await engine.turn
        XCTAssertNil(t, "no turn is begun: nothing can answer it")
        let p = await engine.phase
        XCTAssertEqual(p, .playing)
        XCTAssertEqual(ScriptedTranscriber.sessions.count, 0, "the transcriber was not even started")
        noCloudWasTouched()
    }
    func testAPushToTalkCaptureSignedOutIsStampedLocalBeforeAnyAwaitSoASignInCannotMakeItACloudTurn() async throws {
        TurnGate.shared.keyPresent = { false }; TurnGate.shared.localTurnReady = { true }
        LocalLanguage.model = FakeLocalModel(reply: reply)
        let (engine, _) = make()
        await engine.beginTurn(addressed: true, now: 0)
        let t0 = await engine.turn
        let t = try XCTUnwrap(t0)
        XCTAssertTrue(t.localOnly, "signed-out audio is a local turn from its first moment")
        // The listener signs in while the capture is still open; the turn is still a local one and still reaches no desk.
        TurnGate.shared.keyPresent = { true }
        XCTAssertTrue(TurnGate.shared.hasAccountKey)
        await engine.runTurn(t, transcript: "what is the front page about")
        await engine.waitUntilIdle()
        noCloudWasTouched("though the key arrived mid-capture")
        XCTAssertTrue(SpyHolder.asks.count <= 1)
    }
    func testAPushToTalkCaptureSignedInIsACloudTurn() async throws {
        TurnGate.shared.keyPresent = { true }; TurnGate.shared.localTurnReady = { false }
        let (engine, _) = make()
        await engine.beginTurn(addressed: true, now: 0)
        let t0 = await engine.turn
        let t = try XCTUnwrap(t0)
        XCTAssertFalse(t.localOnly)
    }
}

/// A model whose stream runs `hook` (the sign-out) right before it yields its first piece.
final class SignOutBeforeFirstPieceModel: LocalLanguageModel, @unchecked Sendable {
    private let inner: FakeLocalModel
    private let hook: @Sendable () -> Void
    init(reply: String, hook: @escaping @Sendable () -> Void) { inner = FakeLocalModel(reply: reply); self.hook = hook }
    var isLoaded: Bool { true }
    func generate(system: String, user: String, temperature: Double) async throws -> String { try await inner.generate(system: system, user: user, temperature: temperature) }
    func stream(system: String, userPrefix: String, userSuffix: String, temperature: Double) -> AsyncThrowingStream<String, Error> {
        let src = inner.stream(system: system, userPrefix: userPrefix, userSuffix: userSuffix, temperature: temperature)
        return AsyncThrowingStream { c in
            let t = Task { [hook] in
                var first = true
                do { for try await p in src { if first { first = false; hook() }; c.yield(p) }; c.finish() } catch { c.finish(throwing: error) }
            }
            c.onTermination = { _ in t.cancel() }
        }
    }
    func prefill(system: String, userPrefix: String) async {}
    func lastReport() -> GenerationReport? { nil }
    func lastPrefill() -> GenerationReport? { nil }
}
