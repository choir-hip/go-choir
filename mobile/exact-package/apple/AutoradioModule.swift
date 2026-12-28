// NATIVE CODE — platform-only seam: this host registers the Exact package names; the diagnostics bridge registered here
// (AutoradioModule+Diagnostics.swift / DiagnosticsCollector.swift) exists only because MetricKit and AVAudioSession are
// iOS system frameworks that shared Exact TypeScript cannot access. UI, ring buffer, redaction, upload and wipes are shared.
// The Exact side of the lab: AutoradioKit (copied in as Kit/*.swift by scripts/sync-exact-package.sh) behind
// the @choir/autoradio interface. Exact owns the audio session; the kit only asks this adapter for a claim.
import AVFoundation
import ExactPackage
import Foundation

/// Adapts Exact's session claims to the kit's AudioSessionOwner. One standing capture claim at a time:
/// listening (mode default, A2DP, speaker, no voice processing) or talking (voiceChat, HFP, speaker). A change of
/// state is release, then claim, because the first claim's mode wins in Exact (AudioSession.swift:238-262). Options
/// are always explicit: an empty list silently means defaultToSpeaker + allowBluetoothHFP (NativeHatches.swift:239-243).
#if os(iOS)
final class ExactSessionOwner: AudioSessionOwner, @unchecked Sendable {
    private let context: ExactPackageContext
    private var claim: ExactSubscription?
    private var held: AudioState?
    private let note: (String) -> Void
    private let lock = NSLock()
    private var handler: (@Sendable (String, String) -> Void)?
    /// A capture claim's activation, awaited before `claim` returns (below): which claim (`generation`), what it heard
    /// (true `active`, false `refused` or the deadline), and who waits. Guarded by `lock`.
    private var generation = 0
    private var activation: (generation: Int, outcome: Bool?, waiter: CheckedContinuation<Bool, Never>?)?
    /// How long a capture claim waits for the session to activate. Exact says activation "can take hundreds of
    /// milliseconds" (AudioSession.swift, the serial queue); this is a deadline on a promise Exact makes (`active` or
    /// `refused`, once), so a lost event fails the claim instead of holding the coordinator's mutex for ever.
    static let activationDeadline: UInt64 = 5_000_000_000
    init(context: ExactPackageContext, note: @escaping (String) -> Void) { self.context = context; self.note = note }

    static func spec(_ s: AudioState) -> (mode: String, options: [String], expected: AVAudioSession.Mode) {
        switch s {
        case .playing: return ("speech-playback", [], .spokenAudio)   // a playback session, no microphone (Exact's speech claim: .playback, spokenAudio, runs in the background)
        case .listening: return ("default", ["defaultToSpeaker", "allowBluetoothA2DP"], .default)
        case .talking: return ("voiceChat", ["defaultToSpeaker", "allowBluetoothHFP"], .voiceChat)
        }
    }

    func observe(_ h: @escaping @Sendable (String, String) -> Void) { lock.lock(); handler = h; lock.unlock() }

    // THE RULE (docs/reference/exact/audio.md "What keeps shared code running in the background"): while the radio is on this claim is held CONTINUOUSLY, from the first start until the listener stops it
    // (`release()` below, reached from LabRuntime.stop and a sign-out) and never between entries: on iOS the page is frozen the moment no claim is held (Exact AudioSession.swift:148-157), and shared code
    // is what writes ahead and hands the deck its next entries. The deck (Deck.swift) never releases it between items; a change of state is release-then-claim in ONE main-actor step, with no await between.
    func claim(_ state: AudioState, preferBuiltInMic: Bool, reason: String) async throws {
        let spec = Self.spec(state)
        // A capture claim (`default`, `voiceChat`) returns before the session is active where Exact `defersActivation` (iOS, since
        // upstream fe5c5b916): it hears `active` once the session is active, or `refused`, and only then may the engine start
        // (ExactPackage.swift, `ExactAudioSession`). A speech claim (`speech-playback`) is not a capture and is not deferred.
        let deferred = context.audioSession.defersActivation && !spec.mode.hasPrefix("speech-")
        let claimed: Int? = await MainActor.run {
            lock.lock()
            if claim != nil, held == state { lock.unlock(); return 0 }
            let prev = claim; let prevState = held
            claim = nil; held = nil
            generation += 1; let gen = generation; activation = deferred ? (gen, nil, nil) : nil
            lock.unlock()
            if prev != nil { print("AUTORADIO released reason=state change \(prevState?.rawValue ?? "?") -> \(state.rawValue)") }
            prev?.cancel()                                    // release first: the first claim's mode wins
            let sub = context.audioSession.claim(mode: spec.mode, options: spec.options, background: true, events: { [weak self] e in
                guard let self else { return }
                if e == "active" || e == "refused" { self.settle(gen, active: e == "active") }
                self.lock.lock(); let h = self.handler; self.lock.unlock()
                h?(e, self.describe())
            })
            guard let sub else {
                settle(gen, active: false)
                return nil
            }
            lock.lock()
            // release() may have run while context.audioSession.claim was in progress: do not install a stale claim.
            guard generation == gen else {
                lock.unlock()
                sub.cancel()
                return nil
            }
            claim = sub; held = state
            lock.unlock()
            return gen
        }
        guard let gen = claimed else {
            // Exact answers 0 without the system's reason: ask the session once, so the notice and the log carry the real code.
            var code = ""
            do { try AVAudioSession.sharedInstance().setActive(true) } catch { let ns = error as NSError; code = " (setActive: \(ns.domain) \(ns.code))" }
            throw LabError.unavailable("Exact refused the audio session claim for \(state.rawValue)\(code)")
        }
        if gen == 0 { return }                                // already held in this state
        if deferred {
            let deadline = Task { [weak self] in
                try? await Task.sleep(nanoseconds: Self.activationDeadline)
                self?.settle(gen, active: false)
            }
            let active = await withCheckedContinuation { (c: CheckedContinuation<Bool, Never>) in
                lock.lock()
                if let a = activation, a.generation == gen, a.outcome == nil { activation = (gen, nil, c); lock.unlock() }
                else { let outcome = activation?.generation == gen ? activation?.outcome ?? false : false; lock.unlock(); c.resume(returning: outcome) }
            }
            deadline.cancel()
            if !active {
                await MainActor.run {
                    lock.lock()
                    let drop = (generation == gen && held == state) ? claim : nil
                    if drop != nil { claim = nil; held = nil }
                    lock.unlock()
                    drop?.cancel()
                }
                throw LabError.unavailable("the audio session did not activate for \(state.rawValue) (Exact said refused, or nothing within the deadline)")
            }
        }
        let stillHeld: Bool = await MainActor.run {
            lock.lock()
            let ok = generation == gen && claim != nil && held == state
            lock.unlock()
            guard ok else { return false }
            let s = AVAudioSession.sharedInstance()
            note("claimed \(state.rawValue) (\(reason)): \(describe())")
            if s.mode != spec.expected && !context.agent { note("MODE MISMATCH: asked \(spec.mode), session has \(s.mode.rawValue)") }
            return true
        }
        if !stillHeld {
            throw LabError.unavailable("the audio session claim for \(state.rawValue) was released before activation completed")
        }
    }
    /// The capture claim `gen` heard whether the session activated (or its deadline passed); the first word counts.
    private func settle(_ gen: Int, active: Bool) {
        lock.lock()
        guard let a = activation, a.generation == gen, a.outcome == nil else { lock.unlock(); return }
        activation = (gen, active, nil)
        lock.unlock()
        a.waiter?.resume(returning: active)
    }
    func holds(_ state: AudioState) -> Bool { lock.lock(); defer { lock.unlock() }; return claim != nil && held == state }
    /// Assert the session again without giving the claim up (the claim is Exact's; this only asks the system to be active).
    func reassert() async throws { try await MainActor.run { try AVAudioSession.sharedInstance().setActive(true) } }
    func release() {
        // Bump generation and wake any pending deferred claim immediately so release() never stalls SessionCoordinator.mutex for 5s or lets a late "active" succeed with no claim.
        lock.lock()
        generation += 1
        let pending = activation
        activation = nil
        lock.unlock()
        if let pending, pending.outcome == nil { pending.waiter?.resume(returning: false) }
        let drop = { [self] in
            lock.lock()
            let sub = claim; claim = nil; held = nil
            lock.unlock()
            sub?.cancel()
            note("released")
        }
        if Thread.isMainThread { drop() } else { DispatchQueue.main.async(execute: drop) }       // in order with the claim that follows
    }
    func describe() -> String {
        let s = AVAudioSession.sharedInstance()
        let cat = s.category.rawValue.replacingOccurrences(of: "AVAudioSessionCategory", with: "")
        let mode = s.mode.rawValue.replacingOccurrences(of: "AVAudioSessionMode", with: "")
        return "cat=\(cat) mode=\(mode) in=\(s.currentRoute.inputs.map { $0.portType.rawValue }) out=\(s.currentRoute.outputs.map { $0.portType.rawValue })"
    }
}

#endif

/// A handler for one source or send name. Lanes register theirs from their own AutoradioModule+<Lane>.swift.
public typealias AutoradioHandler = ([String: Any], @escaping ([String: Any]) -> Void) -> Void

public final class AutoradioModule: ExactPackage {
    // Internal (not private) so the per-lane extension files can reach them.
    let context: ExactPackageContext
    /// The folder on disk that a page reads as `app:/cache/files`. Not `context.file(...)`: that names a file and answers nil for a path that is
    /// an existing folder, so on every launch after the first the copy went to a folder no page can read, and a PDF, a picture or a recording
    /// opened from Files or the Reader drew a blank frame (owner, 2026-11-18).
    var filesCacheDisk: URL {
        let u = context.cache.appendingPathComponent("files", isDirectory: true)
        try? FileManager.default.createDirectory(at: u, withIntermediateDirectories: true)
        return u
    }
    var runtime: LabRuntime!
    var owner: PlatformSessionOwner!
    var choir: ChoirApp!
    /// Thin platform-only seam for MetricKit crash/hang payloads and AVAudioSession notices (DiagnosticsCollector.swift).
    let diagnostics: DiagnosticsCollector
    /// The last page a native module asked to open (see `requestPage`).
    var pageRequestState: (id: Int, address: String, title: String) = (0, "", "")
    /// name -> handler. Looked up first in `later`; the integrator's switch below answers the rest.
    var handlers: [String: AutoradioHandler] = [:]
    private var dirty = Set<String>()
    private var scheduled = false
    private var turnArg: [String: Any] = [:]

    /// The one handle the app module (modules/apple/ModelsEntry.swift) uses to run the native half of sign-out, which shared code leads
    /// (AutoradioLab/account.ts). Weak: the module owns its life; this is set at init and read on the main thread.
    nonisolated(unsafe) public static weak var current: AutoradioModule?

    /// The native half of sign-out: playback stops, the Swift run sheet posts what it holds under the old key, the key goes, the Swift
    /// stores are wiped, the server revoke is shared code's, made after this with the key it read before (account.ts `revokeDirect`). Answers when that has finished.
    /// `keepKey`: the account CHANGED (a different key is stored): only the old account's Swift stores go, the key stays. Otherwise the whole sign-out.
    public func signOutForShared(keepKey: Bool = false) async {
        VoiceController.shared?.sampler.stop()
        if keepKey {
            await choir?.runtime.closeVoiceForSignOut()
            await choir?.accountWipe.run()
        } else { await choir?.signOut() }
    }

    public init(context: ExactPackageContext) {
        self.context = context
        let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("Autoradio")
        self.diagnostics = DiagnosticsCollector(directory: support)
        Self.current = self
        #if os(iOS)
        // Pre-warm the continuous Metal Simplex host as early as module init: background MSL compile,
        // cold simplex.bin load and key-window overlay attachment so launch shows no porcelain cut.
        SimplexMetalHost.shared.warmUp()
        #endif
        #if os(macOS)
        ConsoleFile.install(directory: support)
        owner = PlatformSessionOwner(context: context) { [weak self] s in self?.context.log("AUTORADIO \(s)"); print("AUTORADIO \(s)") }
        #else
        ConsoleFile.install(directory: support)
        owner = PlatformSessionOwner(context: context) { [weak self] s in self?.context.log("AUTORADIO \(s)"); NSLog("AUTORADIO %@", s); ConsoleFile.write("AUTORADIO \(s)") }
        #endif
        runtime = LabRuntime(supportDir: support, session: owner, emptyProgramme: true)
        runtime.onChange = { [weak self] in DispatchQueue.main.async { self?.touch(["choirPlayer", "barFacts", "radioView"]) } }
        HandsFreeSwitch.shared.onChange = { [weak self] in DispatchQueue.main.async { self?.touch(["barFacts"], now: true) } }
        // The listener path: sign-in (Keychain), the front page, the real stages.
        let appKeys: KeyStore = KeychainKeyStore()
        #if targetEnvironment(simulator)
        // Real-data proof only (compiled out of device builds): a `proof-key` file in Documents becomes the stored key, then is deleted.
        if let docs = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first {
            ProofKey.importIfPresent(documents: docs, into: appKeys)
        }
        #endif
        choir = ChoirApp(runtime: runtime, keys: appKeys)
        choir.onChange = { [weak self] in DispatchQueue.main.async { self?.touch(["choirPlayer", "barFacts", "radioView"]) } }
        // The spine's objects.
        // The phone's copy of the computer's text (stories, documents, files) is shared code (AutoradioLab/content-run.ts); nothing here opens it. Radio demand is player state, copied across every two seconds.
        Task { @MainActor in
            while true { RadioDemand.shared.setRemotePlaying(Deck.shared.current?.kind == "audio" && Deck.shared.why == .playing); try? await Task.sleep(nanoseconds: 2_000_000_000) }
        }
        // Sign-out wipes through the Kit's AccountWipe (ChoirApp registers every Kit store); the stores below live in this target.
        // Kit methods called: OpenPageFacts.wipe(), AccountWipe.removeFiles(_:), AccountWipe.removeContents(of:), AccountWipe.register(_:_:).
        let filesCache = filesCacheDisk
        // The folder the old lookup fell back to: copies no page could read. Removed once; nothing writes there now.
        try? FileManager.default.removeItem(at: FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("Autoradio/files"))
        // The Swift build's run sheet, steer queue, opening cache and front titles: shared code keeps its own now, nothing reads these, and they hold the old account's text. Removed once at boot (and at sign-out).
        AccountWipe.removeOldBuildFiles(support: support, caches: FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0])
        choir.accountWipe.register("diagnostics") { [diagnostics] in diagnostics.wipe() }
        choir.accountWipe.register("open-pages") { OpenPageFacts.shared.wipe() }
        choir.accountWipe.register("app-files") {
            AccountWipe.removeFiles(["onboarding.json", "recent-files.json"].map { support.appendingPathComponent($0) })
            AccountWipe.removeContents(of: support.appendingPathComponent("books")); AccountWipe.removeContents(of: filesCache)
            AccountWipe.removeContents(of: support.appendingPathComponent("content"))      // the pre-release content store's folder (the phone's copy is shared code's app:/data/content.db now): never read, only removed
        }
        // Registration: the spine, then one line per lane (each defined in that lane's own file).
        registerSpine()
        registerBar()
        registerReader()
        registerSettings()
        registerOnboarding()
        registerVoice()
        registerQueue()          // lane autoradio-queue
        registerDeck()           // the deck: shared code commands it and reads its journal (Deck.swift)
        registerPiP()            // Universal Radio Picture-in-Picture: disposable visual track (no boot auto-resume)
        registerDiagnostics()    // MetricKit/AVAudioSession platform seam read/ack/wipe by shared telemetry
        registerTakes()          // takes: record, review, publish (station L7)
        registerTalk()
        registerRetrieval()     // the voice turn's ask for passages (shared code answers) and the embedding model's ops
        Task { [choir] in await choir?.refresh() }
    }

    /// Register a handler for a source or send name.
    func handle(_ name: String, _ h: @escaping AutoradioHandler) { handlers[name] = h }

    /// Coalesce change notifications to a few per second. `names` are source names without the "autoradio." prefix.
    /// `now`: the change goes out on the next turn of the main loop instead of after the 0.2 s coalescing wait (the page list: a swipe
    /// must not wait for it; the open-page list changes once per gesture, so there is no storm to coalesce).
    /// `pump`: the change wakes the radio's pump (`radioNote`) when it touches `radioView` or `barFacts`. The engine's 0.4 s progress timer and the microphone's level touch them for the screens' sake only and pass false: the pump
    /// asks the desk, the deck and four screens each time it runs, and was woken two and a half times a second by them while the programme played.
    func touch(_ names: [String], now: Bool = false, pump: Bool = true) {
        // `dirty` is only touched on the main thread: a background caller (found by a real-data run: readServerBuild called this from a
        // cooperative thread and crashed in Set.insert, EXC_BAD_ACCESS) is moved over first.
        if !Thread.isMainThread { DispatchQueue.main.async { [weak self] in self?.touch(names, now: now, pump: pump) }; return }
        // The queue and the Autoradio page are shared code's now: what the screens used to ask of the queue, the page and the bar's run sheet facts is `radioNote` (the pump looks again). Old names still work.
        dirty.formUnion(names.map { ["queueView": "radioNote", "radioPage": "radioNote", "radioPageFacts": "radioNote"][$0] ?? $0 })
        if pump, names.contains(where: { $0 == "radioView" || $0 == "barFacts" }) { dirty.insert("radioNote") }
        if now {
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                let d = self.dirty; self.dirty = []
                for n in d { self.context.changed("autoradio.\(n)") }
            }
            return
        }
        guard !scheduled else { return }
        scheduled = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) { [weak self] in
            guard let self else { return }
            self.scheduled = false
            let d = self.dirty; self.dirty = []
            for n in d { self.context.changed("autoradio.\(n)") }
        }
    }

    func json<T: Encodable>(_ v: T) -> [String: Any] {
        guard let d = try? JSONEncoder().encode(v), let o = try? JSONSerialization.jsonObject(with: d) as? [String: Any] else { return [:] }
        return o
    }

    /// The app came back to the foreground. Voice is not touched: it stays as the listener left it (off unless they turned it on). Main thread.
    public func foreground(_ shown: Bool) {
        if shown { touch(["barFacts"], now: true) }
    }

    public func later(_ name: String, _ args: [String: Any], preferred: Any?, reply plain: @escaping ([String: Any]) -> Void) {
        let reply = NativeOpLog.shared.wrap(op: name, reply: plain)      // the ledger: a reply never called is named (NativeOpLog.swift)
        let state = { [unowned self] in self.json(self.runtime.snapshot()) }
        if let h = handlers[name] { h(args, reply); return }
        switch name {
        case "choirPlayer": reply(json(choir.playerView()))
        case "choirTalkCancel": runtime.cancelTalk(); reply(state())      // Cancel beside Send while listening: discard, call nothing
        default: reply(["error": "NotSupportedError"])
        }
    }
}
