import Foundation

// One catalog, one saved choice, one readiness record. The compact Mesm cast (Heart, Miles, Maeve, Hadley) is bundled and is the only automatic fallback.
//
// WAYS THIS CAN FAIL (each has a test in VoiceChoiceTests):
//  1. No choice saved (or an obsolete Apple speech choice): use bundled Mesm natural rotation.
//  2. The saved file is garbage or names a stage nobody registered: the default is used, nothing throws.
//  3. The chosen model is not ready: the bundled voice speaks, with a trace explaining why.
//  4. A chosen download throws or makes no sound: the bundled voice speaks that line. Failure of the bundled voice is reported.
//  5. A chosen download is too slow to a first sound: the bundled voice speaks that line.
//  6. The neural voice fails partway through a line: what it made is kept, the failure is logged, the next line tries it again.
//  7. The listener cuts in (the caller cancels): nothing more is made, nothing falls back, nothing is logged as a failure.
//  8. Other stages (such as a fixture) are returned as they are. Apple speech is not a stage.
//  9. Two speakers at once: each one is its own object, and the models are shared through the stage's own slot.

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

    /// Voices that can actually be synthesized from the resources present now: the Heart v3 stack must be complete, and a
    /// Phonon voice also needs the pv engine files and its own weight file. The native facts report exactly this list.
    public static func availableVoices() -> [String] {
        guard let r = locate() else { return [] }
        let fm = FileManager.default
        func file(_ rel: String) -> Bool {
            var isDir: ObjCBool = false
            let path = r.assets.appendingPathComponent(rel).path
            return fm.fileExists(atPath: path, isDirectory: &isDir) && !isDir.boolValue
        }
        let heartFiles = ["v3/paradee.mjs", "v3/engine/pdn.mjs", "v3/engine/pdn.wasm", "v3/engine/pdn_r.wasm", "v3/frontend/plx2.mjs", "v3/frontend/plx2_nn.wasm",
                          "v3/frontend/us.plx2", "v3/frontend/misaki_lite.mjs", "v3/frontend/misaki.js", "v3/frontend/espeak_chain.mjs",
                          "v3/frontend/tokenizer.mjs", "v3/frontend/tokenizer.json", "v3/models/v3.pdn"]
        guard heartFiles.allSatisfy(file) else { return [] }
        let pv = file("pv/engine/pdn.mjs") && file("pv/engine/pdn.wasm") && file("pv/engine/pdn_r.wasm")
        return MesmCast.bundled.filter { v in
            if v == "heart" { return true }
            return pv && file("voices/\(v).pdn")
        }
    }

    /// The cast a runtime setting is normalized against: the actual complete voices when the app's Mesm resource tree is
    /// present, else the declared compact cast (a test host with no resource bundle still rejects voices outside the compact cast).
    public static func installedCast() -> [String] {
        locate() != nil ? availableVoices() : VoiceCatalog.bundledMesmCast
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

/// One voice the listener can pick: a stage of the registry and its `voice` parameter, with a short friendly sample.
public struct VoiceOption: Codable, Equatable, Sendable, Identifiable {
    public var id: String
    public var stageID: String
    /// The stage's `voice` parameter; a Mesm voice id ("auto" or heart/miles/maeve/hadley bundled, etc.) for the bundled stage, which needs no download.
    public var voice: String
    public var name: String
    public var blurb: String
    /// What it says when tapped.
    public var sample: String
    /// The model that must be on the phone first; empty when nothing is downloaded.
    public var modelID: String
    public init(id: String, stageID: String, voice: String, name: String, blurb: String, sample: String, modelID: String) {
        self.id = id; self.stageID = stageID; self.voice = voice; self.name = name; self.blurb = blurb; self.sample = sample; self.modelID = modelID
    }
    /// A named sample must never silently substitute the default speaker.
    public func canPreview(withMesmCast cast: [String]) -> Bool {
        stageID != VoiceCatalog.bundledStageID || cast.contains(voice == "auto" ? "heart" : voice)
    }

    public var setting: StageSetting {
        voice.isEmpty ? StageSetting(id: stageID) : StageSetting(id: stageID, params: ["voice": .string(voice)])
    }
    /// Display group and licence attribution for the model that makes this voice. The bundled voices are their own group ("Mesm voices");
    /// every other row groups under its model.
    public var group: String {
        if stageID == VoiceCatalog.bundledStageID { return VoiceCatalog.bundledGroup }
        return VoiceRows.all.first { $0.id == id }?.group ?? (modelID == VoiceCatalog.pocketModel ? "PocketTTS 100M" : "")
    }
    public var credit: String {
        if stageID == VoiceCatalog.bundledStageID { return VoiceCatalog.bundledCredit }
        return VoiceRows.all.first { $0.id == id }?.credit ?? KnownModels.managed.first { $0.id == modelID }?.credit ?? ""
    }
    /// "About 350 MB" for a download, "Built in" for the bundled voice.
    public var sizeLabel: String {
        guard !modelID.isEmpty, let m = KnownModels.managed.first(where: { $0.id == modelID }) else { return "Built in" }
        return SetupCatalog.sizeLabel(m.approxBytes)
    }
}

public enum VoiceCatalog {
    public static let kokoroModel = "kokoro-82m-ane"
    public static let pocketModel = "pocket-tts"
    /// Gradium's Phonon 31M English voice (Apache-2.0), the Core ML pack that FluidInference publishes in `pocket-tts-coreml/phonon/phonon-31m-en`.
    public static let phononModel = "phonon-31m"
    /// The same bundled stage is the default and the fallback when an optional voice is unavailable.
    public static let bundledStageID = "mesm"
    /// The compact Mesm rotation cast bundled on iOS (the shared COMPACT_ROTATION_CAST verified by check-mesm-assets.py).
    public static let bundledMesmCast: [String] = ["heart", "miles", "maeve", "hadley"]
    /// The group heading the bundled voices' cards sit under (the shared interface's `voiceCards` contract).
    public static let bundledGroup = "Mesm voices"
    public static let bundledCredit = "Mesm TTS (Apache-2.0) — Heart, Miles, Maeve and Hadley bundled; engine and weights from mesmertech/mesm-tts."
    /// Stages that need a model on the phone; only these get the readiness check and the fall back.
    public static let neuralStageIDs: Set<String> = ["kokoro", "phonon", "pocket-tts"]

    /// The cards the person is shown: a voice whose model no download group contains is not offered (it could never be fetched).
    public static func offered(by door: DownloadDoor = .shared) -> [VoiceOption] { options.filter { $0.modelID.isEmpty || door.group(ofModel: $0.modelID) != nil } }
    /// The bundled Mesm voices have no model download. The other rows come from the model packs' own metadata.
    public static let options: [VoiceOption] = [
        VoiceOption(id: "mesm:auto", stageID: bundledStageID, voice: "auto", name: "Natural rotation", blurb: "Rotates Heart, Miles, Maeve and Hadley · Mesm, included with Autoradio",
                    sample: "Good morning. This is Autoradio. My voice changes with each segment.", modelID: ""),
        VoiceOption(id: "mesm:heart", stageID: bundledStageID, voice: "heart", name: "Heart", blurb: "American English · Mesm, included with Autoradio",
                    sample: "Good morning. This is Autoradio, in the Mesm Heart voice.", modelID: ""),
        VoiceOption(id: "mesm:miles", stageID: bundledStageID, voice: "miles", name: "Miles", blurb: "American English · Mesm, included with Autoradio",
                    sample: "Good morning. This is Autoradio, in the Mesm Miles voice.", modelID: ""),
        VoiceOption(id: "mesm:maeve", stageID: bundledStageID, voice: "maeve", name: "Maeve", blurb: "British English · Mesm, included with Autoradio",
                    sample: "Good morning. This is Autoradio, in the Mesm Maeve voice.", modelID: ""),
        VoiceOption(id: "mesm:hadley", stageID: bundledStageID, voice: "hadley", name: "Hadley", blurb: "American English · Mesm, included with Autoradio",
                    sample: "Good morning. This is Autoradio, in the Mesm Hadley voice.", modelID: ""),
    ] + VoiceRows.all.map {
        VoiceOption(id: $0.id, stageID: $0.stageID, voice: $0.voice, name: $0.name, blurb: $0.blurb, sample: $0.sample, modelID: $0.modelID)
    } + [
        VoiceOption(id: "pocket-tts:alba", stageID: "pocket-tts", voice: "alba", name: "Alba", blurb: "Light and quick to start",
                    sample: "Hello, I'm Alba. I start talking quickly.", modelID: pocketModel),
    ]
    public static var defaultOption: VoiceOption { options[0] }
    public static func option(id: String) -> VoiceOption? { options.first { $0.id == id } }
    /// The option a saved stage setting means, if it is one of ours.
    public static func option(matching s: StageSetting) -> VoiceOption? {
        var wanted = ""
        if case .string(let t)? = s.params["voice"] { wanted = t }
        let ofStage = options.filter { $0.stageID == s.id }
        // A setting with no voice parameter (the Components page picks a stage only) means the stage's first voice.
        return ofStage.first { $0.voice == wanted } ?? (wanted.isEmpty ? ofStage.first : nil)
    }
}

/// The voice stage setting that survives a relaunch. A fresh install has none, and gets the catalog's default.
public final class VoiceChoiceStore: @unchecked Sendable {
    /// Stage ids from retired builds that must upgrade to the bundled Mesm default instead of being spoken.
    public static let retiredStageIDs: Set<String> = ["avspeech", "tiny-voca"]
    /// Which session a write started in: a runtime account reset rotates both the generation and the session, and saves
    /// that began in an older session (or while a reset is in progress) are refused.
    public struct WriteToken: Sendable, Equatable {
        fileprivate let generation: UInt64
        fileprivate let session: UInt64
    }
    public let file: URL
    private let lock = NSLock()
    private var stateGeneration: UInt64 = 0
    private var sessionEpoch: UInt64 = 0
    private var resetting = false
    public init(file: URL) { self.file = file }

    /// Normalize one setting used directly (boot, listener configuration, speaker, preview, per-item resolution): retired stages
    /// fall back to bundled natural rotation; a Mesm pin not in the installed cast also becomes natural rotation "auto"; a bare
    /// Mesm setting (no voice parameter) means "auto"; every other setting and other parameters are kept.
    public static func normalized(_ setting: StageSetting) -> StageSetting {
        guard !retiredStageIDs.contains(setting.id) else { return VoiceCatalog.defaultOption.setting }
        var out = setting
        if out.id == VoiceCatalog.bundledStageID {
            let current: String? = {
                if case .string(let v)? = out.params["voice"], !v.isEmpty { return v }
                return nil
            }()
            if let current, current == "auto" || MesmResources.installedCast().contains(current) { return out }
            out.params["voice"] = .string("auto")
        }
        return out
    }

    /// What was saved, nil when nothing usable is there (no file, garbage, an empty stage id).
    public func saved() -> StageSetting? {
        lock.lock(); defer { lock.unlock() }
        guard let d = try? Data(contentsOf: file), let s = try? JSONDecoder().decode(StageSetting.self, from: d), !s.id.isEmpty else { return nil }
        return s
    }
    /// The setting to speak with: the saved one if it is not retired and the registry knows its stage, else the bundled Mesm default.
    /// A bare StageSetting(id: "mesm") (the Components page saved no voice parameter) means natural rotation ("auto"), never a silent single Heart pin.
    public func current(knownStages: Set<String>? = nil) -> StageSetting {
        if let s = saved(), !Self.retiredStageIDs.contains(s.id), knownStages?.contains(s.id) ?? true { return Self.normalized(s) }
        return VoiceCatalog.defaultOption.setting
    }
    /// The wipe generation: a save that started before an account wipe carries an older generation and is refused, so a stale
    /// in-flight save can never resurrect the previous account's choice after `wipe()`.
    public var generation: UInt64 { lock.lock(); defer { lock.unlock() }; return stateGeneration }
    /// The token for a write that starts now; nil while an account reset is in progress (the reset fences every write entering
    /// during it, even after the generation has already been bumped).
    public func writeToken() -> WriteToken? {
        lock.lock(); defer { lock.unlock() }
        guard !resetting else { return nil }
        return WriteToken(generation: stateGeneration, session: sessionEpoch)
    }
    public func isCurrent(_ token: WriteToken) -> Bool {
        lock.lock(); defer { lock.unlock() }
        return !resetting && token.generation == stateGeneration && token.session == sessionEpoch
    }
    /// Account switch: forget the saved choice file (downloaded models are model-store data and stay), serialized with saves.
    /// The generation bumps now and the session rotates at `endAccountReset`; every write token captured before or during
    /// the reset is therefore stale once the reset completes.
    public func beginAccountReset() {
        lock.lock(); defer { lock.unlock() }
        resetting = true
        stateGeneration &+= 1
        try? FileManager.default.removeItem(at: file)
    }
    public func endAccountReset() {
        lock.lock(); defer { lock.unlock() }
        sessionEpoch &+= 1
        resetting = false
    }
    /// A standalone wipe (tests and non-runtime callers): one atomic reset with a new generation and session.
    public func wipe() {
        lock.lock(); defer { lock.unlock() }
        stateGeneration &+= 1
        sessionEpoch &+= 1
        resetting = false
        try? FileManager.default.removeItem(at: file)
    }
    @discardableResult
    public func save(_ s: StageSetting, expecting generation: UInt64? = nil) -> Bool {
        lock.lock(); defer { lock.unlock() }
        guard !resetting else { return false }
        if let generation, generation != stateGeneration { return false }
        return writeLocked(s)
    }
    @discardableResult
    public func save(_ s: StageSetting, token: WriteToken) -> Bool {
        lock.lock(); defer { lock.unlock() }
        guard !resetting, token.generation == stateGeneration, token.session == sessionEpoch else { return false }
        return writeLocked(s)
    }
    /// Caller holds `lock`.
    private func writeLocked(_ s: StageSetting) -> Bool {
        try? FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        guard let d = try? JSONEncoder().encode(s) else { return false }
        do { try d.write(to: file, options: .atomic); return true } catch { return false }
    }
}
/// Which models are on the phone and have been loaded and heard to work. Written when a fetch ends in a working model; read before the
/// neural voice is preferred. A model the library had cached by itself (an earlier launch's pick) is not ready until it has been prepared
/// once through setup or the voice cards: a partly downloaded folder is not evidence.
public protocol VoiceReadiness: Sendable {
    func isReady(model: String) -> Bool
}
/// The same record with its writes. ONLY `ReadinessVerifier` holds one (review round 3: ONE readiness writer): the engine, the Downloads page, the voice cards and every other reader have `VoiceReadiness` and cannot write.
public protocol VoiceReadinessRecord: VoiceReadiness {
    /// Mark ready (sealing a library model's files first). false: it could not be sealed, so it is not ready.
    @discardableResult func markReady(model: String) -> Bool
    func markNotReady(model: String)
    /// A check failed: what to tell the person, and what to do with files that cannot be trusted. Called under the door's exclusive slot, before the demotion.
    func diagnose(model: String, note: String, outcome: CheckOutcome) async -> String
}
/// How a check ended: it did not run (cancelled, timed out), it ran and the model failed to load, or it ran and judged the output.
public enum CheckOutcome: Sendable { case neverRan, loadFailed, judged }
public extension VoiceReadinessRecord { func diagnose(model: String, note: String, outcome: CheckOutcome) async -> String { note } }

/// The ONE writer of readiness. A model is marked ready here, after `check` said it works on this phone, and nowhere else; a failed check demotes it. A fetch, a download card or a leftover from an older build cannot make a model ready.
///
/// WAYS THIS CAN GO WRONG (tests in ReadinessVerifierTests):
///  W1 A model whose check fails is not ready, and one that was marked before is demoted.
///  W2 A model whose check throws is not ready.
///  W3 A pass marks the model and returns the measurement; a companion is checked itself (VoiceSetup), never marked on its primary's pass.
public final class ReadinessVerifier: @unchecked Sendable {
    private let record: VoiceReadinessRecord
    public init(record: VoiceReadinessRecord) { self.record = record }
    /// What everything else reads.
    public var reading: VoiceReadiness { record }
    /// Run the check; mark on a pass only. Returns the measurement (a thrown check is a failed one).
    public func verify(model id: String, check: () async throws -> SetupCheck) async -> SetupCheck {
        let result: SetupCheck
        var outcome = CheckOutcome.judged
        do { result = try await check() }
        catch {
            outcome = (error is CancellationError || (error as? DownloadDoor.Refusal) == .timedOut) ? .neverRan : .loadFailed
            result = SetupCheck(loadMs: 0, speed: 0, unit: "", memoryMB: 0, outputOK: false, note: "\(error)")
        }
        if result.outputOK {
            if record.markReady(model: id) { return result }
            var failed = result; failed.outputOK = false; failed.note = "Its files could not be sealed (a file could not be read, or is not a plain file), so it is not marked ready."
            return failed
        }
        var failed = result
        let rec = record
        // The words and any clean-up happen holding the door's slot: no window can be open and no fetch can start in between.
        failed.note = (try? await DownloadDoor.shared.exclusive(model: id) { await rec.diagnose(model: id, note: result.note, outcome: outcome) }) ?? result.note
        record.markNotReady(model: id)
        return failed
    }
    /// The files of a model are going: it is not ready any more.
    public func demote(model id: String) { record.markNotReady(model: id) }
}

/// In memory only (a virtual engine, tests).
public final class MemoryVoiceReadiness: VoiceReadinessRecord, @unchecked Sendable {
    private let lock = NSLock(); private var ids = Set<String>()
    public init() {}
    public func isReady(model: String) -> Bool { lock.lock(); defer { lock.unlock() }; return ids.contains(model) }
    @discardableResult public func markReady(model: String) -> Bool { lock.lock(); ids.insert(model); lock.unlock(); return true }
    public func markNotReady(model: String) { lock.lock(); ids.remove(model); lock.unlock() }
}

/// Readiness that survives a relaunch, DERIVED from the files: a model is ready only when a check passed for the pin it has NOW (`ModelPins`) and every file of it is on disk. A pin change (an app update) or a missing file makes it not
/// ready with no writer involved. The record is `id -> pin of the pass`.
public final class FileVoiceReadiness: VoiceReadinessRecord, @unchecked Sendable {
    private let file: URL
    private let lock = NSLock()
    private let pins: @Sendable (String) -> ModelPin?
    public init(file: URL, pins: @escaping @Sendable (String) -> ModelPin? = { ModelPins.current($0) }) { self.file = file; self.pins = pins }
    private func read() -> [String: String] {
        guard let d = try? Data(contentsOf: file), let a = try? JSONDecoder().decode([String: String].self, from: d) else { return [:] }     // an older file (a list of ids) is no record: nothing is ready until it passes again
        return a
    }
    private func write(_ s: [String: String]) {
        try? FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        if let d = try? JSONEncoder().encode(s) { try? d.write(to: file, options: .atomic) }
    }
    public func isReady(model: String) -> Bool {
        lock.lock(); let passed = read()[model]; lock.unlock()
        guard let passed, let p = pins(model), p.pin == passed else { return false }
        return p.present()
    }
    @discardableResult public func markReady(model: String) -> Bool {
        lock.lock(); defer { lock.unlock() }
        guard let p = pins(model) else { return false }
        if let seal = p.seal, !seal() { return false }                 // a library-managed model is sealed in its manifest (every file, exact length and digest) at the pass; nothing to seal, not ready
        var s = read(); s[model] = p.pin; s["~last:" + model] = p.pin; write(s)          // `~last` survives a demotion: it is the pin of the last pass, to tell a layout that changed
        return true
    }
    public func diagnose(model: String, note: String, outcome: CheckOutcome) async -> String {
        if outcome == .neverRan { return "The check did not run (it was cancelled or timed out), so nothing was changed. Try again." }
        guard let p = pins(model), p.purge != nil else { return note.isEmpty ? "It did not load from this phone's files." : note }
        if outcome == .judged { return note }                                                     // it loaded: its files are whole; the check judged the output and says what it found
        // It did not load. Whether files are deleted is `ModelDeletion`'s one rule (a fetch that finished: only digests that read to the end and differ). Everything else is kept and said.
        lock.lock(); let last = read()["~last:" + model]; lock.unlock()
        let updated = last.map { $0 != p.pin } ?? false
        if await ModelDeletion.reconcile(model: model, pin: p, fetch: .finished) {
            lock.lock(); var s = read(); s["~last:" + model] = nil; s[model] = nil; write(s); lock.unlock()
            return "Its files on this phone were damaged, so they were deleted. Download it again."
        }
        switch p.proof?() {
        case .intact?: return "Its files are intact; the phone could not load it now." + (updated ? " (The app was updated since they were fetched.)" : "") + " Try again."
        case .unreadable?: return "Its files could not be read just now, so nothing was deleted. Try again."
        default: return "It did not load from this phone's files. Nothing shows them damaged, so they were kept." + (updated ? " (The app was updated since they were fetched.)" : "") + " Try again."
        }
    }
    public func markNotReady(model: String) {
        lock.lock(); defer { lock.unlock() }
        pins(model)?.unseal?()                                         // a fetch or a failed check deletes the manifest: the files that are still there are not ready
        var s = read(); if s.removeValue(forKey: model) != nil { write(s) }
    }
}

public enum Voices {
    /// The record the app uses (next to the model files).
    public static let verifier = ReadinessVerifier(record: FileVoiceReadiness(file: KnownModels.storeRoot.appendingPathComponent("voice-ready.json")))
    /// Read-only: the engine, the pages and the cards read this; only `verifier` writes it.
    public static var readiness: VoiceReadiness { verifier.reading }
    /// Slower than this to a first sound and the line is spoken by the bundled voice (the chosen model may still be compiling on its first
    /// use; it goes on loading and the next line uses it).
    public static let firstSoundSeconds: Double = 25
}

// MARK: The speaker

enum SpeakFailure: Error, CustomStringConvertible {
    case silent, slow(Double)
    var description: String {
        switch self { case .silent: return "it made no sound"; case .slow(let s): return "no sound within \(Int(s)) seconds" }
    }
}

/// Speaks with the chosen download and, line by line, with the bundled voice when it cannot. Not a stage anyone selects: the
/// registry's `makeSpeaker` builds it around the configured stage.
public final class SpeakingVoice: Voice, @unchecked Sendable {
    public static let stageID = "speaking-voice"
    public static var descriptor: StageDescriptor {
        StageDescriptor(displayName: "The radio's voice", summary: "The chosen voice, with bundled Mesm voices when it cannot speak.")
    }
    private let primary: Voice
    private let name: String
    private let fallback: () throws -> Voice
    private let log: EventLog
    private let deadline: Double

    init(primary: Voice, name: String, fallback: @escaping () throws -> Voice, log: EventLog, firstSoundSeconds: Double = Voices.firstSoundSeconds) {
        self.primary = primary; self.name = name; self.fallback = fallback; self.log = log; self.deadline = firstSoundSeconds
    }

    public func speak(_ text: AsyncStream<String>) -> AsyncThrowingStream<AudioFrame, Error> {
        let (primary, name, fallback, log, deadline) = (self.primary, self.name, self.fallback, self.log, self.deadline)
        return AsyncThrowingStream { cont in
            let task = Task {
                var byPrimary = 0, byFallback = 0
                for await line in text {
                    if Task.isCancelled { break }
                    let one = AsyncStream<String> { $0.yield(line); $0.finish() }
                    let got = Locked<Int>(0)
                    var why: String?
                    do {
                        try await Self.race(primary.speak(one), got: got, deadline: deadline) { cont.yield($0) }
                    } catch is CancellationError { break }
                    catch { why = "\(error)" }
                    if Task.isCancelled { break }                                    // failure 7: a cut is not a failure
                    guard let reason = why else { byPrimary += 1; continue }
                    if got.value > 0 {                                               // failure 6: keep what it made
                        log.emit(.note("voice: \(name) stopped partway (\(reason)); what it made is kept"))
                        byPrimary += 1; continue
                    }
                    log.emit(.note("voice: \(name) could not speak this line (\(reason)); bundled Mesm voices speak it"))
                    do {
                        for try await f in try fallback().speak(AsyncStream<String> { $0.yield(line); $0.finish() }) { cont.yield(f) }
                        byFallback += 1
                    } catch { cont.finish(throwing: error); return }
                }
                if byPrimary + byFallback > 0 {
                    log.emit(.note("voice: spoke \(byPrimary) line(s) with \(name)" + (byFallback > 0 ? " and \(byFallback) with bundled Mesm voices" : "")))
                }
                cont.finish()
            }
            cont.onTermination = { _ in task.cancel() }
        }
    }

    /// Forward `stream`'s frames to `sink`; throw `SpeakFailure.slow` if none has come within `deadline` seconds, `.silent` if it ended
    /// with none, and whatever the stream throws.
    static func race(_ stream: AsyncThrowingStream<AudioFrame, Error>, got: Locked<Int>, deadline: Double, sink: @escaping @Sendable (AudioFrame) -> Void) async throws {
        try await withThrowingTaskGroup(of: Bool.self) { g in
            g.addTask {
                for try await f in stream { if !f.samples.isEmpty { got.write { $0 += f.samples.count }; sink(f) } }
                if got.value == 0 { throw SpeakFailure.silent }
                return true
            }
            g.addTask {
                try await Task.sleep(nanoseconds: UInt64(deadline * 1e9))
                if got.value == 0 { throw SpeakFailure.slow(deadline) }
                return false
            }
            for try await isStream in g { if isStream { g.cancelAll(); break } }
        }
    }
}

/// Only the Exact agent needs silent frames: its virtual deck still advances without touching audio hardware or models.
private final class VirtualSpeech: Voice {
    static let stageID = "virtual-speech"
    static var descriptor: StageDescriptor { StageDescriptor(displayName: "Virtual speech") }
    func speak(_ text: AsyncStream<String>) -> AsyncThrowingStream<AudioFrame, Error> {
        AsyncThrowingStream { cont in
            let task = Task {
                for await line in text {
                    if Task.isCancelled { break }
                    let n = Int(max(0.4, Double(line.count) / 14) * 24_000)
                    cont.yield(AudioFrame(samples: [Float](repeating: 0, count: n), sampleRate: 24_000, t: 0))
                }
                cont.finish()
            }
            cont.onTermination = { _ in task.cancel() }
        }
    }
}

public extension StageRegistry {
    /// Construct the configured speaker. Optional downloads can fall back to the bundled Mesm voices; the cache can require the exact voice.
    func makeSpeaker(_ config: LabConfiguration, log: EventLog, readiness: VoiceReadiness = Voices.readiness,
                     firstSoundSeconds: Double = Voices.firstSoundSeconds, allowFallback: Bool = true) throws -> Voice {
        if LabEnvironment.virtualAudio { return VirtualSpeech() }
        var config = config
        if let v = config.setting(.voice) { config.set(.voice, VoiceChoiceStore.normalized(v)) }      // direct retired settings cannot reach a retired stage
        var bundled = config
        bundled.set(.voice, VoiceCatalog.defaultOption.setting)
        let fallback: () throws -> Voice = { [self] in try make(.voice, as: Voice.self, bundled) }
        guard let s = config.setting(.voice), VoiceCatalog.neuralStageIDs.contains(s.id) else { return try make(.voice, as: Voice.self, config) }
        let name = VoiceCatalog.option(matching: s)?.id ?? s.id
        guard let registered = stages(.voice).first(where: { $0.id == s.id }) else {
            guard allowFallback else { throw LabError.unavailable("voice \(name) is not in this build") }
            log.emit(.note("voice: \(name) is not in this build; bundled Mesm voices speak"))
            return try fallback()
        }
        let missing = registered.descriptor.needsModels.filter { !readiness.isReady(model: $0) }
        if !missing.isEmpty {                                                // failure 3
            guard allowFallback else { throw LabError.unavailable("voice \(name) is not ready") }
            log.emit(.note("voice: \(name) is not ready (\(missing.joined(separator: ", ")) is not on this phone yet); bundled Mesm voices speak"))
            return try fallback()
        }
        let primary: Voice
        do { primary = try make(.voice, as: Voice.self, config) }
        catch {
            guard allowFallback else { throw error }
            log.emit(.note("voice: \(name) could not be made (\(error)); bundled Mesm voices speak"))
            return try fallback()
        }
        return allowFallback ? SpeakingVoice(primary: primary, name: name, fallback: fallback, log: log, firstSoundSeconds: firstSoundSeconds) : primary
    }
}

/// The native side of the shared per-item voice: shared code (radio-runtime.ts via voice-choice.ts) chooses the per-segment Mesm voice
/// (pin, replay, rotation) and sends it on DeckItem.voice. Native applies that id only while the listener's Mesm voice is on natural
/// rotation, preserving any saved pin and every other parameter; a downloaded non-Mesm voice (Kokoro/Phonon/Pocket) is a platform-only
/// stage and stays the configured speaker for every segment. Live in VoiceChoice.swift so the voice boundary owns the voice decision.
public extension ChoirApp {
    func voiceSetting(for voice: String) -> StageSetting {
        let known = Set(runtime.registry.stages(.voice).map(\.id))
        return Self.resolveVoiceSetting(runtime.voiceStore.current(knownStages: known), requested: voice)
    }

    static func resolveVoiceSetting(_ preference: StageSetting, requested: String) -> StageSetting {
        var out = VoiceChoiceStore.normalized(preference)
        if out.id == VoiceCatalog.bundledStageID {
            let current = mesmVoiceParam(out)
            if current == nil || current == "auto" || current == "" {
                let candidate = requested.isEmpty ? "auto" : requested
                let usable = candidate == "auto" || MesmResources.installedCast().contains(candidate)
                out.params["voice"] = .string(usable ? candidate : "auto")
            }
        }
        return out
    }

    private static func mesmVoiceParam(_ s: StageSetting) -> String? {
        if case .string(let value)? = s.params["voice"] { return value }
        return nil
    }
}
