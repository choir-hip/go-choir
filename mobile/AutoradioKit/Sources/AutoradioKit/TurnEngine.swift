import Foundation

// MARK: Host-supplied seams

public enum AudioState: String, Codable, Sendable {
    /// Playback only, no microphone: the state whenever voice is off. The session is a playback one (so audio goes on in the
    /// background and with the screen locked) and nothing is recorded.
    case playing
    /// Full-quality playback, no voice processing. Mic feeds detectors only.
    case listening
    /// Programme paused or ducked, voice processing on, so the listener can interrupt a spoken answer.
    case talking
}

/// The only thing that touches the system audio session. The kit never calls AVAudioSession itself:
/// the Exact app adapts Exact's session claims to this protocol; the Mac replay command uses `NullSessionOwner`.
public protocol AudioSessionOwner: AnyObject, Sendable {
    /// Make the session `state`. A change of state is release-then-claim (the first claim's mode wins in Exact).
    func claim(_ state: AudioState, preferBuiltInMic: Bool, reason: String) async throws
    /// What the session is now, for the trace: category, mode, input and output ports.
    func describe() -> String
    /// Give the claim up (Stop). The session falls back to what the app's own sound wants.
    func release()
    /// The owner holds a live claim in `state`: nothing needs taking again, only asserting (no release).
    func holds(_ state: AudioState) -> Bool
    /// Activate the session again without giving it up (after the background, an interruption). Throws with the system's error code.
    func reassert() async throws
    /// The system told the claim something: "interrupted", "resumed", "reset", "route" (detail: the route now).
    func observe(_ handler: @escaping @Sendable (_ kind: String, _ detail: String) -> Void)
}
public extension AudioSessionOwner {
    func describe() -> String { "" }
    func release() {}
    func holds(_ state: AudioState) -> Bool { false }
    func reassert() async throws {}
    func observe(_ handler: @escaping @Sendable (String, String) -> Void) {}
}

/// Used by the macOS replay command and tests: there is no session to claim.
public final class NullSessionOwner: AudioSessionOwner, @unchecked Sendable {
    public init() {}
    public func claim(_ state: AudioState, preferBuiltInMic: Bool, reason: String) async throws {}
}

public struct ProgramPosition: Codable, Sendable, Equatable {
    public var programmeID: String
    public var blockIndex: Int
    public var context: String
    public var questions: [Question]
    public init(programmeID: String, blockIndex: Int, context: String, questions: [Question] = Question.defaults) {
        self.programmeID = programmeID; self.blockIndex = blockIndex; self.context = context; self.questions = questions
    }
}
extension Question {
    /// Early structure lives in questions, not types (turns note). These are examples the desk package will own.
    public static let defaults = [
        Question(id: "asks_for_something", text: "Does the listener ask for something to be done or looked up?", options: ["yes", "no"],
                 criteria: ["yes": "The listener asks for something to be done, looked up, changed or explained.",
                            "no": "The listener only comments, reacts or asks nothing that needs doing."]),
        Question(id: "answer_in_prepared", text: "Is the answer in the prepared material for this passage?", options: ["yes", "no"],
                 criteria: ["yes": "The context already contains what the listener asks about.",
                            "no": "The context does not contain what the listener asks about."]),
        Question(id: "carry_on", text: "Should the programme carry on meanwhile?", options: ["yes", "no"],
                 criteria: ["yes": "The programme can keep playing while the request is handled.",
                            "no": "The programme should stay paused until the request is handled."]),
    ]
}

/// The player, as the engine sees it.
public protocol PlaybackControl: AnyObject, Sendable {
    func position() async -> ProgramPosition
    func setLevel(_ level: PlayLevel) async
    /// Play voice frames (acknowledgement, holding lines) now, independent of the programme level. Returns when done.
    func speak(_ frames: AsyncThrowingStream<AudioFrame, Error>) async
    /// The desk revised the document from a place onward.
    func apply(_ revision: Revision) async
    /// Return to the programme at the right place.
    func resume() async
    /// The programme line being spoken this instant and how much of it has been heard; nil when nothing is being spoken
    /// (paused, a clip, nothing playing). Asked by the engine at the moment a listener begins, so a turn knows what it cut into.
    func spoken() async -> SpokenCut?
    /// Stop the voice (an acknowledgement, a holding line, the desk's answer) at once: the listener spoke over it.
    func stopVoice() async
}
public extension PlaybackControl { func spoken() async -> SpokenCut? { nil }; func stopVoice() async {} }

/// Replay's player: nothing audible, the document is tracked.
public final class SimulatedPlayback: PlaybackControl, @unchecked Sendable {
    public var pos: ProgramPosition
    public private(set) var spokenSeconds = 0.0
    public private(set) var revisions: [Revision] = []
    public init(position: ProgramPosition) { pos = position }
    public func position() async -> ProgramPosition { pos }
    public func setLevel(_ level: PlayLevel) async {}
    public func speak(_ frames: AsyncThrowingStream<AudioFrame, Error>) async {
        do { for try await f in frames { spokenSeconds += f.duration } } catch {}
    }
    public func apply(_ r: Revision) async { revisions.append(r) }
    public func resume() async {}
}

// MARK: Engine

public enum TurnPhase: String, Codable, Sendable {
    case playing, candidate, addressed, capturing, ended, acknowledging, holding, revised
}

public struct EngineEnvironment: Sendable {
    public var registry: StageRegistry
    public var log: EventLog
    public var playback: PlaybackControl
    public var session: AudioSessionOwner
    public var device: DeviceInfo
    public var onRecord: @Sendable (TurnRecord) -> Void
    public var onOutcome: @Sendable (String, Outcome) -> Void
    /// The reader's learned voice: with one, a hands-free turn in another voice (a TV) is not shown and not sent.
    public var speakerGate: SpeakerGate = .shared
    /// Where what the radio said aloud goes for the desk's next request. A test gives its own: the shared one carries lines from turns another test left running.
    public var turnHistory: TurnHistory = .shared
    /// The page in front of the listener right now (title and kind), for the acknowledgement to name. nil: none known.
    public var frontPage: @Sendable () -> FrontPage?
    /// The text of the page at an address, as far as the phone has it (the local stream may say something from it).
    public var pageText: @Sendable (String) async -> String
    public init(registry: StageRegistry, log: EventLog, playback: PlaybackControl, session: AudioSessionOwner = NullSessionOwner(),
                device: DeviceInfo = .current, onRecord: @escaping @Sendable (TurnRecord) -> Void = { _ in },
                onOutcome: @escaping @Sendable (String, Outcome) -> Void = { _, _ in },
                frontPage: @escaping @Sendable () -> FrontPage? = { nil },
                pageText: @escaping @Sendable (String) async -> String = { _ in "" }) {
        self.registry = registry; self.log = log; self.playback = playback; self.session = session
        self.device = device; self.onRecord = onRecord; self.onOutcome = onOutcome; self.frontPage = frontPage; self.pageText = pageText
    }
}

/// Tunables of the engine itself (not stages).
public struct EngineLimits: Sendable {
    public var prerollSeconds = 0.5
    // No deadline around any model call (owner ruling 28, 2026-11-11): what ends a stage is its own end, a real error, or the listener's
    // Cancel. Every stage's time is still recorded in the timeline.
    public var spokeAgainWindow = 15.0
    public init() {}
}

public actor TurnEngine {
    let env: EngineEnvironment
    /// Set while voice enrolment listens: the microphone's frames go there and are not looked at for turns (HandsFree.swift `ingestHandsFree`).
    var enrolmentTap: (@Sendable (AudioFrame) -> Void)?
    let limits: EngineLimits
    var config: LabConfiguration
    var configVersion = 0, idleVersion = -1
    public private(set) var phase: TurnPhase = .playing
    var addressing: Addressing?
    var bounds: SpeechBounds?
    var preroll: [AudioFrame] = []
    var turn: Turn?
    var level: PlayLevel = .play
    var idleWaiters: [CheckedContinuation<Void, Never>] = []
    var lastFinished: (id: String, t: Double)?
    var lastFrameT = 0.0
    var buttonDownAt: Double?
    /// A cancelled hold's release must not start a turn.
    var ignoreNextButtonUp = false
    var pipeline: Task<Void, Never>?
    /// Hands-free listening state (HandsFree.swift): the turn policy, the open transcription session, what the radio has said aloud.
    var hf = HandsFreeState()

    final class Turn {
        let id: String
        let config: LabConfiguration
        let transcriber: Transcriber
        let yield: YieldPolicy
        let session: TranscriptionSession
        let firstEventIndex: Int
        var addressed = false
        var speechSeen = false
        var addressedAt = 0.0
        var partialTask: Task<Void, Never>?
        var ended = false
        /// What the listener cut into when this turn began (nil: the radio was not speaking).
        var cut: SpokenCut?
        /// The page in front when the listener asked (a typed turn names it; a spoken one is read from the environment).
        var front: FrontPage?
        /// The audio of a hands-free turn (when a voice model listens), kept only to learn the reader's voice from a turn that was answered.
        var speakerSamples: [Float] = []
        /// The account generation when this turn was committed: the later adaptation of the learned voice carries it, so a sign-out in between refuses the write.
        var generation = AccountWipe.generation
        /// The sign-out epoch this turn began under (set by its entry before it first waited): a turn whose epoch moved sends and says nothing more.
        var epoch = TurnGate.shared.epoch
        /// K21 O3: a signed-out turn, answered on the phone alone. Decided where the turn is committed (before any await) and re-checked where the pipeline starts; it never makes a desk, System 1 or any request, never writes a kept turn and never teaches the learned voice.
        var localOnly = false
        init(id: String, config: LabConfiguration, transcriber: Transcriber, yield: YieldPolicy, session: TranscriptionSession, firstEventIndex: Int) {
            self.id = id; self.config = config; self.transcriber = transcriber; self.yield = yield; self.session = session; self.firstEventIndex = firstEventIndex
        }
    }

    public init(env: EngineEnvironment, configuration: LabConfiguration, limits: EngineLimits = EngineLimits()) {
        self.env = env; self.config = configuration; self.limits = limits
        ChoirEnvironment.shared.log = env.log   // the Choir stages record request timings on this turn's log
    }

    // MARK: Public API

    /// Applies to the next turn (idle stages are re-resolved when the engine is next idle).
    public func setConfiguration(_ c: LabConfiguration) {
        config = c; configVersion += 1
        env.log.emit(.configurationChanged(c.name))
    }
    public var configuration: LabConfiguration { config }

    public func buttonDown() async {
        let now = env.log.clock.now
        ignoreNextButtonUp = false          // a new press: the release of a cancelled hold that never came must not swallow this turn's Send
        buttonDownAt = now
        if phase == .acknowledging || phase == .holding || phase == .revised { await interruptPipeline() }
        await prepareIdle()
        await route(.buttonDown, now: now)
    }
    /// A typed question (the bar's text field): the same pipeline as a spoken turn (System 1, the holder's acknowledgement, the
    /// desk), with the words given instead of heard, so there is no microphone session and nothing to transcribe.
    /// WAYS THIS CAN FAIL (written first): empty text: ignored; a spoken turn is already open: ignored (the voice wins, the
    /// text stays in the field); the radio is mid-acknowledgement: that pipeline is interrupted like a new button press does;
    /// a stage cannot be made: the error is logged and no turn starts (never a stuck phase).
    /// Returns whether a turn started.
    @discardableResult
    public func typedTurn(_ text: String, front: FrontPage? = nil) async -> Bool {
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let epoch = TurnGate.shared.epoch
        guard !words.isEmpty, TurnGate.shared.admits(epoch) else { return false }      // signing out: no turn (a screen's hold is not a reason: typing works during the microphone check)
        // Signed in: the turn goes to the desk as ever. Signed out (K21 O3): it is a local turn when the phone's own model is ready, and no turn at all when it is not.
        let allowCloud = TurnGate.shared.hasAccountKey
        let localOnly = !allowCloud && TurnGate.shared.localOnlyAllowed
        guard allowCloud || localOnly else { return false }
        let now = env.log.clock.now
        // A question still being answered (even one whose pipeline has not yet left `ended`) is over: two questions in quick succession
        // must not run two pipelines at once.
        if pipeline != nil || phase == .acknowledging || phase == .holding || phase == .revised { await interruptPipeline() }
        await prepareIdle()
        // Hands-free was listening (a TV, the room) when the reader typed: that half-heard turn is dropped, so it cannot commit a second
        // question on top of this one. The typed words win.
        if hf.session != nil || phase == .capturing { await hfDropTurn(requireQuiet: false) }
        guard turn == nil else { return false }
        let cfg = config
        let cut = await env.playback.spoken()
        guard TurnGate.shared.admits(epoch) else { return false }      // sign-out began while this waited
        do {
            let transcriber = try env.registry.make(.transcriber, as: Transcriber.self, cfg)
            let yield = try env.registry.make(.yieldPolicy, as: YieldPolicy.self, cfg)
            let t = Turn(id: "turn-" + UUID().uuidString.prefix(8).lowercased(), config: cfg, transcriber: transcriber, yield: yield,
                         session: EmptyTranscription(), firstEventIndex: env.log.count)
            t.epoch = epoch; t.localOnly = localOnly
            t.cut = cut; t.addressed = true; t.addressedAt = now; t.front = front
            HandsFreeSwitch.shared.readerSpoke()          // a typed question is the reader's turn too
            turn = t
            setPhase(.candidate)
            // The turn ends the moment it is sent; its words follow, as for a heard turn (the trace anchors on `turnEnded`).
            t.ended = true; setPhase(.ended); env.log.emit(.turnEnded)
            env.log.emit(.finalTranscript(words))
            await runTurn(t, transcript: words)
            return true
        } catch {
            env.log.emit(.error(stage: "turn-start", message: "\(error)"))
            return false
        }
    }

    /// `held` overrides the measured hold (replay passes the recorded one: compute time must not count as holding).
    public func buttonUp(held explicit: Double? = nil) async {
        if ignoreNextButtonUp { ignoreNextButtonUp = false; buttonDownAt = nil; return }
        let now = env.log.clock.now
        let held = explicit ?? (now - (buttonDownAt ?? now))
        buttonDownAt = nil
        await route(.buttonUp(heldSeconds: held), now: now)
    }

    /// Discard the turn the listener is talking (Cancel while listening). The microphone capture and the words so far are dropped; nothing
    /// is sent to the desk, System 1 or the local model; the programme carries on. WAYS THIS CAN FAIL (each has a test): nothing to
    /// cancel (no event, no change); the release of the same hold arrives afterwards (ignored, it must not start a turn); a turn already
    /// sent (the pipeline is running) is not cancelled here: that is the listener speaking again, which already interrupts it.
    public func cancelTurn() async {
        // A turn already sent: Cancel is the listener's stop. The pipeline (desk, System 1, the local voice) is cancelled with everything it started.
        if phase == .acknowledging || phase == .holding || phase == .revised {
            env.log.emit(.turnCancelled)
            await interruptPipeline()
            // The cancelled pipeline never reaches its own tail, so the hands-free answer ends here (it would otherwise stay "being answered",
            // and a listener change waiting for a quiet moment would never find one).
            if let id = hf.answerTurnID { await hfAnswerEnded(turnID: id) }
            await restoreProgramme(reason: "turn cancelled")
            return
        }
        // Hands-free: the turn being heard is the session (no `turn` exists until it is committed). Drop it and stay on.
        if hf.session != nil || phase == .capturing {
            env.log.emit(.turnCancelled)
            await hfDropTurn(requireQuiet: true)
            return
        }
        guard turn != nil || buttonDownAt != nil else { return }
        if buttonDownAt != nil { ignoreNextButtonUp = true }
        buttonDownAt = nil
        env.log.emit(.turnCancelled)
        if turn != nil { await dropTurn(reason: nil) }
        else { await bounds?.reset(); setPhase(.playing) }
    }

    /// Sign-out, before the key goes. First, within one actor turn and before any await, everything that could start or go on is shut: hands-free off (frames are ignored), the enrolment tap gone, the turn sent cancelled with everything it started, the half-heard turn
    /// and the button hold dropped; the sign-out epoch (TurnGate) already makes every re-entrant entry return at once. Then the awaits: the listening state reset and the voice cut. Nothing is sent or said after this returns.
    public func endForSignOut() async {
        hf.enabled = false; enrolmentTap = nil; buttonDownAt = nil
        hfEndSession(cancel: true)
        if let t = turn { t.session.cancel(); t.partialTask?.cancel(); turn = nil }
        await interruptPipeline()
        await hfDropTurn(requireQuiet: false)
        if let id = hf.answerTurnID { await hfAnswerEnded(turnID: id) }
        await env.playback.stopVoice()
    }

    /// One mic frame, in order. The engine is frame-driven so replay can run in lockstep.
    public func ingest(_ f: AudioFrame) async {
        lastFrameT = f.t
        await prepareIdle()
        if phase == .acknowledging || phase == .holding || phase == .revised || phase == .ended { return }
        if turn == nil {
            preroll.append(f)
            var total = preroll.reduce(0.0) { $0 + $1.duration }
            while total > limits.prerollSeconds, preroll.count > 1 { total -= preroll.removeFirst().duration }
        } else {
            turn!.session.append(f)
        }
        guard let bounds else { return }
        switch await bounds.feed(f) {
        case .speechStarted: await onSpeechStarted(f)
        case .speechEnded(_, let secs): await onSpeechEnded(secs, now: f.t + f.duration)
        case .none: break
        }
        await tickYield(now: f.t + f.duration)
        if let t = turn, t.addressed, !t.speechSeen, let a = addressing, f.t - t.addressedAt > a.noSpeechTimeout {
            await dropTurn(reason: "no speech after being addressed")
        }
    }

    /// Wait until no turn is in flight (used by replay after the audio ends).
    public func waitUntilIdle() async {
        if phase == .playing && turn == nil && pipeline == nil { return }
        await withCheckedContinuation { idleWaiters.append($0) }
    }
    public func noteOutcome(_ o: Outcome) { if let l = lastFinished { env.onOutcome(l.id, o) } }

    // MARK: Idle stages

    func prepareIdle() async {
        guard turn == nil, phase == .playing, idleVersion != configVersion else { return }
        do {
            addressing = try env.registry.make(.addressing, as: Addressing.self, config)
            bounds = try env.registry.make(.speechBounds, as: SpeechBounds.self, config)
            await bounds?.reset()
            idleVersion = configVersion
        } catch { env.log.emit(.error(stage: "idle-stages", message: "\(error)")); idleVersion = configVersion }
    }

    func setPhase(_ p: TurnPhase) {
        guard p != phase else { return }
        env.log.emit(.phase(from: phase.rawValue, to: p.rawValue))
        phase = p
        if p == .playing && turn == nil && pipeline == nil { let w = idleWaiters; idleWaiters = []; for c in w { c.resume() } }
    }

    // MARK: Routing

    func route(_ input: AddressInput, now: Double) async {
        guard let addressing else { return }
        let d = await addressing.decide(input, now: now)
        switch d {
        case .none: break
        case .candidate:
            if turn == nil { await beginTurn(addressed: false, now: now) }
        case .addressed(let by):
            if turn == nil { await beginTurn(addressed: true, now: now) }
            if let t = turn, !t.addressed { t.addressed = true; t.addressedAt = now; env.log.emit(.addressed(by: by)); setPhase(t.speechSeen ? .capturing : .addressed); await claimTalking() }
        case .endTurn:
            if turn != nil { await endTurn() }
        }
    }

    func onSpeechStarted(_ f: AudioFrame) async {
        env.log.emit(.speechStarted)
        if let t = turn { t.speechSeen = true; if t.addressed { setPhase(.capturing) }; return }
        await route(.speechStarted, now: f.t)
        if let t = turn { t.speechSeen = true }
    }

    func onSpeechEnded(_ secs: Double, now: Double) async {
        env.log.emit(.speechEnded(seconds: secs))
        guard let t = turn else { return }
        if t.addressed {
            if addressing?.holdsTurnOpen == true { return }   // the hand keeps the turn open
            await endTurn()
            return
        }
        // Candidate: judge it by its words.
        let text = await finalTranscript(t)
        guard let addressing else { return }
        switch await addressing.decide(.finalTranscript(text, speechSeconds: secs), now: now) {
        case .addressed(let by):
            t.addressed = true; t.addressedAt = now
            env.log.emit(.addressed(by: by)); await claimTalking()
            await runTurn(t, transcript: text)
        default:
            env.log.emit(.notATurn(reason: "candidate speech did not count (\(text.count) chars)"))
            await dropTurn(reason: nil, notATurn: true)
        }
    }

    func claimTalking() async {
        do { try await env.session.claim(.talking, preferBuiltInMic: false, reason: "addressed") }
        catch { env.log.emit(.error(stage: "audio-session", message: "\(error)")) }
    }

    // MARK: Turn lifecycle

    func beginTurn(addressed: Bool, now: Double) async {
        let epoch = TurnGate.shared.epoch
        // K21 O3: cloud or local is decided here, before any await, as for the other two ways a turn is made (`typedTurn`, `hfCommit`). A capture heard with no account is a local turn for good: a sign-in
        // before its pipeline starts must not turn signed-out audio into a cloud turn. Signed out with no ready local model there is no turn at all (it never started, as on main).
        let allowCloud = TurnGate.shared.hasAccountKey
        let localOnly = !allowCloud
        guard allowCloud || TurnGate.shared.localOnlyAllowed else { return }
        let id = "turn-" + UUID().uuidString.prefix(8).lowercased()
        let cfg = config
        // First, before anything else takes time or yields the programme: what was being said, and how far.
        let cut = await env.playback.spoken()
        do {
            let transcriber = try env.registry.make(.transcriber, as: Transcriber.self, cfg)
            let yield = try env.registry.make(.yieldPolicy, as: YieldPolicy.self, cfg)
            // A transcriber that cannot start (no permission, no model) must not end the turn: the turn goes on with an
            // empty transcript, the error is on the record, and the button-addressed path still works.
            let session: TranscriptionSession
            do { session = try await env.log.timed("transcriber.begin") { try await transcriber.begin() } }
            catch {
                env.log.emit(.error(stage: "transcriber", message: "\(error); this turn has no transcript"))
                session = EmptyTranscription()
            }
            let t = Turn(id: id, config: cfg, transcriber: transcriber, yield: yield, session: session, firstEventIndex: env.log.count)
            guard TurnGate.shared.admits(epoch) else { session.cancel(); return }      // sign-out began while the transcriber started
            t.epoch = epoch; t.localOnly = localOnly
            for f in preroll { session.append(f) }
            preroll = []
            t.partialTask = Task { [log = env.log] in for await p in session.partials { log.emit(.partialTranscript(p)) } }
            t.cut = cut
            turn = t
            if let l = lastFinished, now - l.t < limits.spokeAgainWindow { env.onOutcome(l.id, .spokeAgain); lastFinished = nil }
            setPhase(.candidate)
        } catch {
            env.log.emit(.error(stage: "turn-start", message: "\(error)"))
        }
    }

    func finalTranscript(_ t: Turn) async -> String {
        let log = env.log
        // The recogniser finishes when it finishes (or throws); the listener's Cancel or speaking again cancels the turn.
        let text: String? = try? await log.timed("transcribe") { try await t.session.finish() }
        let s = (text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        log.emit(.finalTranscript(s))
        return s
    }

    func endTurn() async {
        guard let t = turn, !t.ended else { return }
        t.ended = true
        setPhase(.ended)
        env.log.emit(.turnEnded)
        let text = await finalTranscript(t)
        if text.isEmpty { env.log.emit(.notATurn(reason: "empty transcript")); t.ended = false; await dropTurn(reason: nil, notATurn: true); return }
        await runTurn(t, transcript: text)
    }

    /// A candidate that counted becomes ended, then the pipeline.
    func runTurn(_ t: Turn, transcript: String) async {
        guard TurnGate.shared.admits(t.epoch) else { t.session.cancel(); t.partialTask?.cancel(); turn = nil; hf.answerTurnID = nil; setPhase(.playing); return }      // the last point before anything leaves the phone
        if !t.ended { t.ended = true; setPhase(.ended); env.log.emit(.turnEnded) }
        if let a = addressing { _ = await a.decide(.turnFinished, now: env.log.clock.now) }
        guard TurnGate.shared.admits(t.epoch) else { t.session.cancel(); t.partialTask?.cancel(); turn = nil; hf.answerTurnID = nil; return }      // sign-out began while it waited: no pipeline, no phase
        let endedAt = env.log.clock.now
        turn = nil
        t.partialTask?.cancel()
        pipeline = Task { [self] in await TurnGate.$turnEpoch.withValue(t.epoch) { await self.runPipeline(t, transcript: transcript, endedAt: endedAt) } }      // the turn's epoch travels with every request its tasks make
    }

    /// A command turn is over: shown as a one-line answer, the programme carries on, the microphone goes back to listening.
    func dropTurn(reason: String?, notATurn: Bool = false) async {
        if let r = reason { env.log.emit(.notATurn(reason: r)) }
        if let t = turn { t.session.cancel(); t.partialTask?.cancel() }
        if let a = addressing { _ = await a.decide(.turnFinished, now: env.log.clock.now) }
        turn = nil
        await setLevelTo(.play, reason: .resume)
        do { try await env.session.claim(.listening, preferBuiltInMic: false, reason: "not a turn") } catch {}
        setPhase(.playing)
        await bounds?.reset()
    }

    // MARK: Yield

    func tickYield(now: Double) async {
        guard let t = turn, let bounds else { return }
        let secs = await bounds.speechSeconds(now: now)
        let target = t.yield.target(for: YieldSituation(current: level, speechSeconds: secs, addressed: t.addressed, notATurn: false))
        if target != level {
            await setLevelTo(target, reason: target == .play ? .resume : (target == .dip ? .dip : .pause))
        }
    }

    func setLevelTo(_ l: PlayLevel, reason: YieldKind) async {
        guard l != level else { return }
        level = l
        env.log.emit(.yielded(reason))
        await env.playback.setLevel(l)
        env.log.emit(.playbackState(l == .play ? .playing : (l == .dip ? .dipped : .paused)))
    }

    // MARK: After the turn: acknowledge, hold, revise

    func interruptPipeline() async {
        pipeline?.cancel(); pipeline = nil
        Conversation.shared.cancelOpen()
        if let l = lastFinished { env.onOutcome(l.id, .spokeAgain) }
        setPhase(.playing)
    }

    /// The pipeline was cancelled before it reached its own tail (which resumes the programme and takes the listening session back):
    /// do what the tail would have done. Not part of `interruptPipeline`: a new press or typed turn starts straight into the next turn.
    func restoreProgramme(reason: String) async {
        await setLevelTo(.play, reason: .resume)
        await env.playback.resume()
        do { try await env.session.claim(.listening, preferBuiltInMic: false, reason: reason) } catch {
            env.log.emit(.error(stage: "audio-session", message: "\(error)"))
        }
        if let b = bounds { await b.reset() }
    }

    /// The pipeline and every task it starts live and die together: when the pipeline is cancelled (the listener spoke again)
    /// or ends, the desk, System 1, the relay, the voice and the verdict tasks are cancelled with it, so a revision that
    /// arrives late for an interrupted turn is never applied to the next one.
    func runPipeline(_ t: Turn, transcript: String, endedAt: Double) async {
        let kids = TaskBag()
        await withTaskCancellationHandler {
            // Child tasks inherit the turn's output lifetime through synthesis,
            // including desk handover cues and delayed local answers.
            let token = (env.playback as? ProgrammePlayer)?.audio.voiceToken(account: t.generation, epoch: t.epoch)
            await LiveAudio.$producerToken.withValue(token) {
                await runPipelineBody(t, transcript: transcript, endedAt: endedAt, kids: kids)
            }
        } onCancel: { kids.cancelAll() }
        kids.cancelAll()
        if !Task.isCancelled {
            await hfAnswerEnded(turnID: t.id)
            // A turn that led to an answer the reader did not cancel is the reader's voice: it keeps improving the learned voice.
            // Only a voice the person taught in onboarding adapts; nothing is learned from turns before that (owner, 2026-11-24: the voice is learned in voice onboarding).
            if env.speakerGate.learned, !t.localOnly, !t.speakerSamples.isEmpty, Conversation.shared.entry(t.id)?.status == "answered" {      // never from a signed-out (local-only) turn
                let (gate, samples) = (env.speakerGate, t.speakerSamples)
                let gen = t.generation
                Task { await gate.learn(samples, generation: gen) }
            }
        }
    }

    private func runPipelineBody(_ t: Turn, transcript: String, endedAt: Double, kids: TaskBag) async {
        let log = env.log
        let cfg = t.config
        guard TurnGate.shared.admits(t.epoch) else { return }
        // K21 O3: no account key means no desk and no System 1, however the turn was committed: the whole turn runs on the phone (below), or does not run.
        if t.localOnly || !TurnGate.shared.hasAccountKey {
            t.localOnly = true; t.speakerSamples = []
            await runLocalOnlyBody(t, transcript: transcript, endedAt: endedAt, kids: kids)
            return
        }
        let pos = await env.playback.position()
        guard TurnGate.shared.admits(t.epoch) else { return }      // sign-out began while the position was read: nothing is begun on the conversation
        let front = t.front ?? env.frontPage()
        setPhase(.acknowledging)
        Conversation.shared.begin(id: t.id, question: transcript)       // the question is on screen at once, whatever else happens

        var system1: System1?, holder: Holder?, voice: Voice?, desk: Desk?
        do {
            system1 = try env.registry.make(.system1, as: System1.self, cfg)
            holder = try env.registry.make(.holder, as: Holder.self, cfg)
            voice = try env.registry.makeSpeaker(cfg, log: log)
            desk = try env.registry.make(.desk, as: Desk.self, cfg)
        } catch { log.emit(.error(stage: "resolve", message: "\(error)")) }

        // What the phone holds for this question, searched once: the local model and the server desk are shown the same passages.
        let retrieved = await holder?.retrieve(words: transcript, pageTitle: front?.title ?? "", pageAddress: front?.address ?? "")
        print(DeskContext.turnLine(desk: desk != nil ? "server" : "local", retrieved: retrieved))
        guard TurnGate.shared.admits(t.epoch) else { return }      // immediately before the desk request is made (the client's own check is the second thing that stops it)

        // The desk starts at once; System 1 and the acknowledgement do not wait for it.
        let revisionSeen = Flag()
        let cutLocal = Flag()                 // set the moment real desk speech is ready: the local stream stops at a sentence end
        let heard = HeardLines()              // what the phone actually said aloud, handed to the desk source
        var relayTask: Task<Void, Never>?
        var deskTask: Task<Void, Never>?
        var deskSpeakTask: Task<Void, Never>?
        let deskHeard = HeardLines()                                   // what the streamed desk said aloud
        hfWatchHeard([heard, deskHeard])
        let localPlay = Locked<Task<Void, Never>?>(nil)                // the local stream's player and speaker: the desk's speaker waits for them
        let localSpeakerBox = Locked<LocalSpeaker?>(nil)
        var streaming = false
        if let desk {
            let baseReq = DeskTurn(turnID: t.id, programmeID: pos.programmeID, blockIndex: pos.blockIndex, listenerWords: transcript,
                                 interrupted: t.cut != nil, spokenText: t.cut?.spoken ?? "", cutBlockIndex: t.cut?.blockIndex)
            if let sd = desk as? StreamingDesk {
                // A streamed desk: each sentence is spoken as it arrives, in order, after the local stream's sentence in flight.
                streaming = true
                let (deskOut, deskCont) = AsyncStream.makeStream(of: String.self)
                let pageFetch = env.pageText
                deskTask = Task { [self] in
                    var turnReq = baseReq
                    let own = front != nil ? await pageFetch(front!.address) : ""
                    turnReq.page = DeskContext.page(front: front, pageText: own, brief: retrieved?.brief ?? "", retrieved: retrieved)
                    turnReq.queue = await QueueVoice.hooks.snapshot?()
                    turnReq.candidates = (QueueVoice.hooks.candidates?() ?? []).prefix(40).map { DeskCandidate(route: $0.route, title: $0.title) }
                    var firstSeen = false
                    // The desk's first speech (its answer or its own plain error line) ends the local holding talk, unless the local talk is
                    // itself an answer from saved stories: that one is heard to its end and the desk speaks after it.
                    func deskSpeaks() async {
                        guard !firstSeen else { return }
                        firstSeen = true
                        log.emit(.deskFirstToken(msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
                        revisionSeen.set()
                        if !(holder?.keepsSpeakingForDesk ?? false) { cutLocal.set(); relayTask?.cancel(); holder?.cancel() }
                        await self.markRevised()
                    }
                    do {
                        answers: for try await e in sd.speech(turnReq, heard: heard) {
                            if Task.isCancelled || !TurnGate.shared.admits(t.epoch) { break }
                            switch e {
                            case .sentence(_, let text):
                                await deskSpeaks()
                                guard TurnGate.shared.admits(t.epoch) else { break answers }      // checked again directly before the write and the hand-off to speech: deskSpeaks waited for the engine
                                Conversation.shared.addAnswer(id: t.id, sentence: text)
                                deskCont.yield(text)
                            case .failed(let text, _):
                                await deskSpeaks()
                                guard TurnGate.shared.admits(t.epoch) else { break answers }
                                Conversation.shared.fail(id: t.id, note: text)
                                deskCont.yield(text)
                            case .done(let status, let n, let a, let b):
                                log.emit(.deskDone(status: status, sentences: n, serverFirstSentenceMs: a, serverDoneMs: b))
                                Conversation.shared.finishAnswer(id: t.id, status: status)
                            case .queueOps(let json):
                                log.emit(.note("desk: queue_ops, \(json.count) bytes, handed to the queue"))
                                await QueueVoice.hooks.applyServerOps?(json)         // the server speaks its own confirmation
                            }
                        }
                    } catch {
                        log.emit(.error(stage: "desk", message: "\(error)"))
                        // A failure with nothing said is said, in plain words, and kept with a way to ask again (never a silent turn).
                        if !Task.isCancelled, Conversation.shared.entry(t.id)?.answer.isEmpty ?? true {
                            let line = Conversation.plain(error)
                            await deskSpeaks()
                            Conversation.shared.fail(id: t.id, note: line)
                            deskCont.yield(line)
                        }
                    }
                    deskCont.finish()
                }
                if let d = deskTask { kids.add(d) }
                if let voice {
                    let spD = LocalSpeaker(voice: voice, playback: env.playback, log: log, endedAt: endedAt, heard: deskHeard, cut: Flag(), local: false)
                    deskSpeakTask = Task { [self] in
                        await spD.run(cue: [], sentences: deskOut, before: {
                            await localPlay.value?.value                       // the local sentence in flight finishes, then
                            if let sp = localSpeakerBox.value, sp.sentencesHeard > 0 {
                                log.emit(.transitionPlayed(msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
                                await self.env.playback.speak(LocalSpeaker.stream(NonVerbalCue.handover()))
                            }
                        })
                    }
                    if let d = deskSpeakTask { kids.add(d) }
                }
            } else {
                deskTask = Task { [self] in
                    do {
                        var firstSeen = false
                        print("AUTORADIO turn desk=\(type(of: desk).stageID) asked chars=\(transcript.count)")
                        for try await r in desk.submit(baseReq, heard: heard) {
                            if Task.isCancelled || !TurnGate.shared.admits(t.epoch) { break }       // an interrupted turn's revision is not applied
                            if !firstSeen { firstSeen = true; log.emit(.deskFirstToken(msSinceTurnEnd: (log.clock.now - endedAt) * 1000)) }
                            await self.onRevision(r, epoch: t.epoch, flag: revisionSeen, endedAt: endedAt, relay: { cutLocal.set(); relayTask?.cancel(); holder?.cancel() })   // real desk speech is ready: the local stream stops
                        }
                    } catch { log.emit(.error(stage: "desk", message: "\(error)")) }
                }
                if let d = deskTask { kids.add(d) }
            }
        }

        // The acknowledgement is asked for BEFORE System 1 starts, so when both want the phone's one language model the
        // acknowledgement goes first (the model announces it synchronously; a decision waits until no acknowledgement is pending).
        let immediate = cfg.ack == .immediate
        let s1Box = Locked<Task<[System1Answer], Never>?>(nil)
        let pageTitle = front?.title ?? "", pageKind = front?.kind ?? ""
        var pageTextSource: (@Sendable () async -> String)?
        if let f = front { let fetch = env.pageText; pageTextSource = { await fetch(f.address) } }
        var earlySrc: AsyncStream<String>?
        if immediate, let holder, voice != nil {
            earlySrc = holder.lines(for: HolderInput(listenerWords: transcript, answers: [], pageTitle: pageTitle, pageKind: pageKind, pageAddress: front?.address ?? "", pageText: pageTextSource, retrieved: retrieved),
                                    later: { await s1Box.value?.value ?? [] })
        }

        // System 1 runs as a task beside the acknowledgement; it has no deadline. The acknowledgement and the desk never wait for it (only
        // the `afterSystem1` timing does, by choice), and its time is recorded.
        let s1Task: Task<[System1Answer], Never> = Task {
            guard let system1 else { return [] }
            let input = System1Input(context: pos.context, listenerWords: transcript, questions: pos.questions)
            var got: [System1Answer] = []
            do { got = try await log.timed("system1") { try await system1.answer(input) } }
            catch is CancellationError {}
            catch { log.emit(.error(stage: "system1", message: "\(error)")) }
            for a in got { log.emit(.system1Answer(questionID: a.questionID, option: a.option, score: a.score, ms: a.ms)) }
            return got
        }
        s1Box.value = s1Task
        kids.add(s1Task)
        var answers: [System1Answer] = []
        if !immediate { answers = await s1Task.value }   // afterSystem1: the line is chosen from the answers

        // Acknowledge, then think aloud until the desk speaks.
        var playTask: Task<Void, Never>?
        var verdictTask: Task<Void, Never>?
        var speaker: LocalSpeaker?
        if let holder, let voice {
            let (relayOut, relayCont) = AsyncStream.makeStream(of: String.self)
            // "Heard you": the soft cue plays at once at the end of speech, whatever the model does; the model's sentences follow
            // as they are ready (unless the desk speaks first). No timer decides between them.
            log.emit(.cueStarted(msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
            log.emit(.ackStarted(msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
            let src = earlySrc ?? holder.lines(for: HolderInput(listenerWords: transcript, answers: answers, pageTitle: pageTitle, pageKind: pageKind, pageAddress: front?.address ?? "", pageText: pageTextSource, retrieved: retrieved))
            relayTask = Task {
                var said = 0
                for await l in src {
                    said += 1
                    log.emit(.localAckReady(text: l, msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
                    log.emit(.holdingSaid(l)); relayCont.yield(l)
                }
                if let r = holder.report() {
                    log.emit(.localPrefill(promptTokens: r.promptTokens, prefixTokens: r.prefixTokens, reusedTokens: r.reusedTokens, prefillMs: r.prefillMs))
                }
                // No sentence at all (model not loaded, it failed, or the desk spoke first): say why in the trace.
                if said == 0, !Task.isCancelled {
                    let why = holder.diagnostics()
                    log.emit(.localAckSkipped(reason: why.isEmpty ? "no line" : why, msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
                }
                relayCont.finish()
            }
            if let r = relayTask { kids.add(r) }
            let rt = relayTask
            relayCont.onTermination = { _ in rt?.cancel() }
            setPhase(.holding)
            let sp = LocalSpeaker(voice: voice, playback: env.playback, log: log, endedAt: endedAt, heard: heard, cut: cutLocal)
            speaker = sp
            localSpeakerBox.value = sp
            let cue = NonVerbalCue.frames()
            let play = Task { await sp.run(cue: cue, sentences: relayOut) }
            playTask = play
            localPlay.value = play
            kids.add(play)
            if immediate {
                // System 1 selects what follows. If it says the turn needs nothing, the local stream stops at the end of the
                // sentence being heard, and the desk is not engaged.
                let (dt, rl) = (deskTask, relayTask)
                verdictTask = Task {
                    let a = await s1Task.value
                    guard Self.needsNothing(a) else { return }
                    log.emit(.ackCancelled(reason: "System 1: the listener asked for nothing", audible: true))
                    cutLocal.set(); holder.cancel(); rl?.cancel()
                    Conversation.shared.cancelOpen()
                    if let dt { log.emit(.note("desk not engaged: System 1 said nothing was asked")); dt.cancel() }
                }
                if let v = verdictTask { kids.add(v) }
            }
            await withTaskCancellationHandler { await play.value } onCancel: { play.cancel() }
            if cutLocal.isSet {
                log.emit(.localCut(afterSentences: sp.sentencesHeard, reason: revisionSeen.isSet ? "the desk's speech was ready" : "System 1: nothing was asked",
                                   msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
            }
        } else { setPhase(.holding) }
        if immediate, holder == nil || voice == nil {
            let a = await s1Task.value
            if Self.needsNothing(a) { log.emit(.note("desk not engaged: System 1 said nothing was asked")); Conversation.shared.cancelOpen(); deskTask?.cancel() }
        }

        // Hold until the desk's stream ends. No timer: the desk ends its stream, fails with a real error, or the listener cancels or
        // speaks again (which cancels this pipeline and everything in it, System 1 included).
        if let deskTask { await deskTask.value }
        if let deskSpeakTask { await deskSpeakTask.value }
        relayTask?.cancel()
        _ = playTask
        if Task.isCancelled { return }
        Conversation.shared.settle(id: t.id)

        // The transition: if the phone spoke, a soft falling pair so the switch to the desk's answer sounds intended.
        if !streaming, let sp = speaker, sp.sentencesHeard > 0, revisionSeen.isSet {
            log.emit(.transitionPlayed(msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
            await env.playback.speak(LocalSpeaker.stream(NonVerbalCue.handover()))
        }
        await env.playback.resume()
        // What the radio said aloud this turn goes to the desk's next request as history.
        env.turnHistory.add(listener: transcript, radio: heard.snapshot + deskHeard.snapshot)
        let tid = t.id
        let events = Array(log.events(since: t.firstEventIndex))
        let rec = TurnRecord.fold(id: tid, configuration: cfg, device: env.device, events: events)
        env.onRecord(rec)
        lastFinished = (tid, log.clock.now)
        pipeline = nil
        await setLevelTo(.play, reason: .resume)
        do { try await env.session.claim(.listening, preferBuiltInMic: false, reason: "turn over") } catch {
            log.emit(.error(stage: "audio-session", message: "\(error)"))
        }
        if let b = bounds { await b.reset() }
        setPhase(.playing)
    }

    /// A signed-out turn (K21 O3), start to finish on the phone. WAYS THIS CAN FAIL (each has a test in SignedOutLocalTurnTests):
    ///  L1 Anything leaves the phone: the desk and System 1 are never made here (only the holder, for its `retrieve` over what the phone holds, and the voice, which is on the phone), so no request can be made.
    ///  L2 The phone's own model is not ready (or fails, or writes nothing): the turn says so on screen and is closed, never left open; nothing is spoken from a stock list.
    ///  L3 A sign-out begins: the epoch is asked again directly before each write to the conversation and the pipeline's tasks are cancelled with it; nothing is said or written after.
    ///  L4 Something of a signed-out listener is kept: no kept turn (`onRecord`), no history for a later desk, no learning of the voice, a fresh line history that dies with the turn.
    private func runLocalOnlyBody(_ t: Turn, transcript: String, endedAt: Double, kids: TaskBag) async {
        let log = env.log
        let cfg = t.config
        guard TurnGate.shared.admits(t.epoch) else { return }
        let front = t.front ?? env.frontPage()
        // Re-asked where the pipeline starts: a turn committed as a cloud turn whose key has since gone is local only if the phone can answer it, else it is refused in plain words.
        // EVERY write to the conversation below goes through `guardedWrite`: it is wholly before or wholly after a sign-out (which takes the same lock), so none can land after one began.
        guard TurnGate.shared.localOnlyAllowed else {
            guard TurnGate.shared.admits(t.epoch) else { return }      // a sign-out (the epoch moved or it is running): not one write, not even the refusal
            pipeline = nil
            if !TurnGate.shared.hasAccountKey, !(TurnGate.shared.localTurnReady?() ?? false) {      // genuinely: no model on the phone to answer with
                TurnGate.shared.guardedWrite(t.epoch) {
                    Conversation.shared.begin(id: t.id, question: transcript)
                    Conversation.shared.fail(id: t.id, note: "Sign in first, then ask.")
                }
            }
            await restoreProgramme(reason: "no local turn")
            setPhase(.playing)
            return
        }
        setPhase(.acknowledging)
        guard TurnGate.shared.guardedWrite(t.epoch, { Conversation.shared.begin(id: t.id, question: transcript) }) else { return }
        log.emit(.note("local-only turn: signed out, desk and system1 not engaged"))

        var holder: Holder?, voice: Voice?
        do { holder = try env.registry.make(.holder, as: Holder.self, cfg) } catch { log.emit(.error(stage: "resolve", message: "\(error)")) }
        do { voice = try env.registry.makeSpeaker(cfg, log: log) } catch { log.emit(.error(stage: "resolve", message: "\(error)")) }
        // What the phone holds (the open page, the paper's stories on this phone), searched once.
        let retrieved = await holder?.retrieve(words: transcript, pageTitle: front?.title ?? "", pageAddress: front?.address ?? "")
        guard TurnGate.shared.admits(t.epoch) else { return }

        var pageTextSource: (@Sendable () async -> String)?
        if let f = front { let fetch = env.pageText; pageTextSource = { await fetch(f.address) } }
        let local = LocalAckHolder(StageParams(), history: AckHistory())      // a line history of its own: it is gone when the turn is
        let src = local.lines(for: HolderInput(listenerWords: transcript, answers: [], pageTitle: front?.title ?? "", pageKind: front?.kind ?? "", pageAddress: front?.address ?? "",
                                               pageText: pageTextSource, retrieved: retrieved, localOnly: true))
        let heard = HeardLines()
        hfWatchHeard([heard])
        let written = Locked<Int>(0)
        let (relayOut, relayCont) = AsyncStream.makeStream(of: String.self)
        let relayTask = Task {
            for await l in src {
                guard !Task.isCancelled, TurnGate.shared.guardedWrite(t.epoch, { Conversation.shared.addAnswer(id: t.id, sentence: l) }) else { break }      // check and write are one step under the gate's lock
                written.write { $0 += 1 }
                log.emit(.localAckReady(text: l, msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
                relayCont.yield(l)
            }
            local.cancel()
            relayCont.finish()
        }
        kids.add(relayTask)
        relayCont.onTermination = { _ in relayTask.cancel() }
        setPhase(.holding)
        if let voice {
            let sp = LocalSpeaker(voice: voice, playback: env.playback, log: log, endedAt: endedAt, heard: heard, cut: Flag())
            let play = Task { await sp.run(cue: NonVerbalCue.frames(), sentences: relayOut) }
            kids.add(play)
            await withTaskCancellationHandler { await play.value } onCancel: { play.cancel() }
        }
        await withTaskCancellationHandler { await relayTask.value } onCancel: { relayTask.cancel() }
        if Task.isCancelled { return }
        guard TurnGate.shared.admits(t.epoch) else { return }
        if written.value > 0 { guard TurnGate.shared.guardedWrite(t.epoch, { Conversation.shared.finishAnswer(id: t.id, status: "answered") }) else { return } }
        else {
            log.emit(.localAckSkipped(reason: local.diagnostics().isEmpty ? "no line" : local.diagnostics(), msSinceTurnEnd: (log.clock.now - endedAt) * 1000))
            guard TurnGate.shared.guardedWrite(t.epoch, { Conversation.shared.fail(id: t.id, note: "The model on this phone had nothing to say to that. Sign in to ask your computer.") }) else { return }
        }
        await env.playback.resume()
        pipeline = nil
        await setLevelTo(.play, reason: .resume)
        do { try await env.session.claim(.listening, preferBuiltInMic: false, reason: "turn over") } catch {
            log.emit(.error(stage: "audio-session", message: "\(error)"))
        }
        if let b = bounds { await b.reset() }
        setPhase(.playing)
    }

    /// System 1 answered "asks_for_something: no": the utterance needs nothing, the programme carries on.
    static func needsNothing(_ answers: [System1Answer]) -> Bool {
        answers.first { $0.questionID == "asks_for_something" }?.option == "no"
    }

    func markRevised() { setPhase(.revised) }

    func onRevision(_ r: Revision, epoch: Int, flag: Flag, endedAt: Double, relay: () -> Void) async {
        guard TurnGate.shared.admits(epoch) else { return }      // directly before the revision is applied (handed to the player)
        env.log.emit(.revisionArrived(id: r.id, fromBlock: r.fromBlock, blocks: r.blocks.count, summary: r.blocks.first?.summary ?? "(empty)"))
        flag.set()
        relay()    // no new holding lines; the one in flight finishes
        setPhase(.revised)
        await env.playback.apply(r)
    }
}

final class Flag: @unchecked Sendable {
    private let l = NSLock(); private var v = false
    func set() { l.lock(); v = true; l.unlock() }
    var isSet: Bool { l.lock(); defer { l.unlock() }; return v }
}

/// Stands in when the transcriber could not start: hears nothing, says nothing.
final class EmptyTranscription: TranscriptionSession, @unchecked Sendable {
    let partials = AsyncStream<String> { $0.finish() }
    func append(_ frame: AudioFrame) {}
    func finish() async throws -> String { "" }
    func cancel() {}
}
