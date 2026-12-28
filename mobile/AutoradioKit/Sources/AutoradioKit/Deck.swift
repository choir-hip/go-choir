import Foundation

// The deck (station X4): the small native audio surface UNDER shared code. Shared code (TypeScript, the same on both phones) decides what plays
// next, what counts as heard and what is posted; the deck plays what it is handed, applies a short list of named rules that cannot wait for
// shared code, keeps ONE state for why it is silent, and keeps a journal of what started and ended with the device's time, the place reached
// and whether sound was rendered. The names and shapes are docs/reference/exact/deck.md, mobile/exact-package/interface/deck.json and
// mobile/AutoradioLab/deck.ts; Kotlin implements the same.
//
// The sound is behind `PlaybackEngine` (the Swift engine that already exists, unchanged). Today the Swift run sheet player still decides, and it
// reports to the deck what it started and how it ended (`began`, `soundBegan`, `ended`), so the journal is the evidence from the first day;
// when the decisions move to shared code, shared code commands the deck (`play`, `enqueue`, `act`) and the player is deleted.
//
// The rules the deck applies by itself (design, "The deck applies named rules"):
//  1. An item with `requiresPreviousHeard` plays only if the item before it ended finished with sound rendered; otherwise it is dropped from
//     the held list (no journal line; the state's `held` shows it gone).
//  2. When the audio session cannot be taken the item stays on air with no outcome and is tried again at 1, 2, 4, 8, 15 s (the last repeats).
//  3. A route loss or the listener's pause is not undone by a timer; the system's interruption ending is.
//  4. Two items in a row that made no sound stop the deck (state `stopped`); a dead engine must not burn the queue.
//  5. The deck plays on through the held items with shared code not running.
// Barge-in (the voice lowering the deck) and one-voice-at-a-time stay in SessionCoordinator and the engine: they are native to native.
//
// Ways this can fail, and what is done (each has a test in DeckTests):
//  - sound that was not made journalled as heard: `rendered` is true only after `soundBegan`, or when the host says played; a finish with none is "failed".
//  - a kill leaves an item open: the next launch closes it first, as failed ("interrupted by a restart"), before anything is restored.
//  - journal numbers reused after a relaunch: the number is stored with the lines and acknowledged lines leave but the number never falls.
//  - the journal grows without bound: it keeps the newest 2000 lines.
//  - two flags that disagree about why it is silent: one state, set only by the methods below.
//  - a late end from an item that was replaced closes the new one: an end names the item it is for and is ignored when it is not the current one.

/// What plays the sound. Spoken things go through the programme player; remote audio through AVPlayer.
@MainActor public protocol PlaybackEngine: AnyObject {
    /// Speak `paragraphs` as the document `documentID` (one segment named by what it is: `kind` is opening, transition, answer, result, mail; "" a story), replacing what is playing. False: nothing started.
    /// `source` is the item's `paragraphs` string exactly as the deck received it: the place reported while it speaks is a range into it.
    /// `voice` is the shared voice-choice.ts voice id for this segment (pin/replay/rotation); empty means the configured voice.
    func speak(documentID: String, entryID: String, title: String, kind: String, paragraphs: [String], source: String, artwork: String, voice: String) async -> Bool
    /// The spoken entry from the block that did not play (the engine was lost mid-entry and is back).
    func resumeSpoken()
    /// The spoken entry from its start.
    func restartSpoken()
    /// Where the spoken entry is: the server block being spoken, the last server block it has, and the seconds into it.
    func spokenReport() -> (block: Int, final: Int, seconds: Double)
    /// Where the voice is in the text the deck was handed (the unit being spoken, as a range into it), read once: voice, because only the player knows what it is saying and how far. Empty when it cannot be told.
    func spokenPlace() -> DeckPlace
    /// The block of the spoken entry and the seconds into it.
    func spokenPosition() -> (block: Int, seconds: Double)
    /// Silence the spoken entry (something else is starting, or it was skipped).
    func stopSpoken()
    /// Why the last spoken block could not be made (nil: it was).
    func speakFailure() -> String?
    /// What of the spoken entry is still to be said, from the start of the sentence it is in; nil when unknown.
    func spokenRemainder() -> String?
    /// The spoken entry says no more than the block it is on (the rest is replaced): whole sentences, no word cut.
    func endSpokenAfterCurrentBlock()
    /// Play remote audio from `start` (seconds) and stop at `end` when there is one.
    func playRemote(url: URL, title: String, show: String, start: Double?, end: Double?, artwork: String, initiallyPaused: Bool) async -> Bool
    func pauseRemote()
    func cancelPendingRemoteResume()
    func resumeRemote()
    func requestRemoteResume(onRefusal: @escaping @MainActor () -> Void)
    /// Silence remote audio.
    func stopRemote()
    func seekRemote(by seconds: Double)
    func seekRemote(to seconds: Double)
    /// The playing clip no longer ends: the episode carries on from where it is, with no gap or restart.
    func clearRemoteEnd()
    func remotePosition() -> (elapsed: Double, duration: Double?)?
    func setRemoteRate(_ r: Double)
    func setRemoteLevel(_ l: PlayLevel)
    /// The length of the audio at `url`, read without playing it; nil when unknown within `deadline` seconds.
    func remoteDuration(url: URL, deadline: TimeInterval) async -> Double?
    /// Pause the spoken entry (the listener's pause, or the system's).
    func pauseSpoken()
    /// Sound is reaching the output for what is playing now (spoken: rendered seconds past zero; remote: the position is moving). The deck's
    /// evidence that an item was heard; a deck that cannot tell says false and nothing is ever journalled as rendered by it.
    func rendering() -> Bool
}
extension PlaybackEngine {
    public func requestRemoteResume(onRefusal: @escaping @MainActor () -> Void) { resumeRemote() }
    public func cancelPendingRemoteResume() { pauseRemote() }
    public func pauseSpoken() {}
    public func rendering() -> Bool { false }
    public func remoteDuration(url: URL, deadline: TimeInterval) async -> Double? { nil }
    public func restartSpoken() {}
    public func resumeSpoken() {}
    public func spokenReport() -> (block: Int, final: Int, seconds: Double) { (0, 0, 0) }
    public func spokenPosition() -> (block: Int, seconds: Double) { (0, 0) }
    public func spokenPlace() -> DeckPlace { DeckPlace() }
    public func stopSpoken() {}
    public func endSpokenAfterCurrentBlock() {}
}

public extension PlaybackEngine { func speakFailure() -> String? { nil }; func spokenRemainder() -> String? { nil } }

public enum DeckWhy: String, Codable, Sendable {
    case playing, pausedListener = "paused_listener", pausedSystem = "paused_system", heldSession = "held_session", heldEngine = "held_engine", stopped, empty
}

public struct DeckItem: Equatable, Sendable {
    public var id: String
    public var kind: String                 // "speech" or "audio"
    public var title = "", show = "", document = ""
    /// The text in one string, a blank line between paragraphs.
    public var paragraphs = ""
    public var url = ""
    public var start = 0.0, end = 0.0
    public var block = 0
    public var seconds = 0.0
    public var requiresPreviousHeard = false
    /// What a speech item is for the voice's segment naming: opening, transition, answer, result, mail; "" is a story.
    public var segment = ""
    /// The https address of the picture the lock screen and the Dynamic Island show while this plays; "" is the app icon. Shared code chooses it (artwork.ts); native only shows it.
    public var artwork = ""
    /// A podcast clip's server row as JSON (fingerprint included), when this audio item is a clip; native relocates it before playing. Empty for everything else.
    public var clipRecord = ""
    /// The Mesm voice id shared code chose for this speech item using voice-choice.ts (pin wins, stable replay, natural rotation); empty means use the configured voice.
    public var voice = ""
    public init(id: String, kind: String) { self.id = id; self.kind = kind }
    var paragraphList: [String] { paragraphs.components(separatedBy: "\n\n").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty } }
    var documentID: String { document.isEmpty ? "deck:" + id : document }
}

/// One line of the journal (the wire shape of `DeckEvent`).
public struct DeckLine: Codable, Equatable, Sendable {
    public var seq: Int
    public var type: String                 // started, sounding, ended, remote, system
    public var item: String
    public var at: String                   // RFC 3339, the device's clock
    public var block: Int
    public var seconds: Double
    public var final: Int
    public var rendered: Bool
    public var end: String                  // finished, skipped, replaced, stopped, failed
    public var command: String
    public var reason: String
}

extension DeckLine {
    /// What the run sheet is told of an `ended` line: the twin of deck-ops.ts (the fixtures in mobile/fixtures/deck hold both to one answer).
    /// Heard only with sound; a finish with none is "could not play".
    var airedEnd: (state: RunSheetState, outcome: RunSheetOutcome, lastBlock: Int, seconds: Double, reason: String?)? {
        guard type == "ended" else { return nil }
        switch end {
        case "finished": return rendered ? (.heard, .finished, final, seconds, nil) : (.skipped, .failed, 0, 0, "ended with no sound rendered")
        case "skipped": return (.skipped, .skipped, block, seconds, nil)
        case "replaced": return (.skipped, .cut, block, seconds, nil)
        case "stopped": return rendered ? (.heard, .left, block, seconds, nil) : (.skipped, .failed, 0, 0, "stopped before it made a sound")
        default: return (.skipped, .failed, block, seconds, reason.isEmpty ? "could not play" : reason)
        }
    }
}

/// The journal: ordered, durable, acknowledged by shared code once the server has the ops. A file of its own that survives a kill and is
/// readable after the first unlock, so it can be written with the screen locked.
@MainActor public final class DeckJournal {
    public static let maxLines = 2000
    public private(set) var lines: [DeckLine] = []
    public private(set) var seq = 0
    public private(set) var acked = 0
    /// How many unacknowledged lines the cap has dropped, ever (each drop writes a `system` line that says how many).
    public private(set) var dropped = 0
    /// Saves that failed (a full disk, a protected file). The whole journal is written again at the next event.
    public private(set) var saveFailures = 0
    public var log: (String) -> Void = { _ in }
    public var now: () -> Date = { Date() }
    private let storage: URL?
    /// False while the file is there and could not be read (a background launch before the first unlock): the lines made meanwhile are held in
    /// memory, nothing is saved over the file, and they are merged after it once it reads. An ABSENT file is a fresh journal.
    public private(set) var isLoaded = true
    private var floor = 0           // the numbers known before the file could be read: lines held meanwhile are numbered after the larger of this and the file's

    public init(storage: URL? = nil) {
        self.storage = storage
        guard storage != nil else { return }
        switch read() {
        case .absent: break
        case .ok(let s): lines = s.lines; seq = s.seq; acked = s.acked
        case .unreadable: isLoaded = false
        case .corrupt: setAside()
        }
        // The numbers have a file of their own: a lost or unreadable lines file never makes them start again.
        if let n = readNumbers() { seq = max(seq, n.seq); acked = max(acked, n.acked) }
        floor = seq; lines.removeAll { $0.seq <= acked }
        if aside { append("system", item: "", command: "journal-corrupt", reason: "the journal file could not be decoded and was moved aside") }
    }

    public static func applicationSupportFile() -> URL? {
        guard let d = try? FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true) else { return nil }
        let dir = d.appendingPathComponent("Autoradio", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir.appendingPathComponent("deck-journal.json")
    }
    /// The small file beside the journal that holds `seq` and `acked`.
    static func seqFile(for storage: URL) -> URL { storage.deletingPathExtension().appendingPathExtension("seq.json") }

    struct Saved: Codable { var seq: Int; var acked: Int; var lines: [DeckLine] }
    struct Numbers: Codable { var seq: Int; var acked: Int }
    private enum Read { case absent, ok(Saved), unreadable, corrupt }
    private var aside = false, bootPending = false

    private func read() -> Read {
        guard let storage else { return .absent }
        guard FileManager.default.fileExists(atPath: storage.path) else { return .absent }
        guard let d = try? Data(contentsOf: storage) else { return .unreadable }          // cannot be read now (protected data): kept, tried again
        guard let s = try? JSONDecoder().decode(Saved.self, from: d) else { return .corrupt }   // read, and still no journal: it would wedge journalling for good
        return .ok(s)
    }
    /// A file that reads and cannot be decoded is moved aside (`.bad`), never deleted, and the numbers file carries on.
    private func setAside() {
        guard let storage else { return }
        let bad = storage.deletingPathExtension().appendingPathExtension("bad")
        try? FileManager.default.removeItem(at: bad); try? FileManager.default.moveItem(at: storage, to: bad); aside = true
    }
    private func readNumbers() -> Numbers? {
        guard let storage, let d = try? Data(contentsOf: Self.seqFile(for: storage)) else { return nil }
        return try? JSONDecoder().decode(Numbers.self, from: d)
    }

    /// Try the unreadable file again. When it reads, the lines made meanwhile follow it, numbered after it.
    private func ensureLoaded() {
        guard !isLoaded else { return }
        let held = lines
        switch read() {
        case .unreadable: return
        case .absent: lines = []; seq = floor
        case .corrupt: setAside(); lines = []; seq = floor
        case .ok(let s): lines = s.lines; seq = max(floor, s.seq); acked = max(acked, s.acked)
        }
        lines.removeAll { $0.seq <= acked }
        seq = max(seq, lines.last?.seq ?? 0, acked)
        for var l in held { seq += 1; l.seq = seq; lines.append(l) }
        isLoaded = true
        if aside { aside = false; append("system", item: "", command: "journal-corrupt", reason: "the journal file could not be decoded and was moved aside") }
        if bootPending { bootPending = false; closeOpenAtBoot() }          // the launch found the file unreadable: the item a kill left open is closed now
    }

    static func stamp(_ d: Date) -> String {
        let f = ISO8601DateFormatter(); f.formatOptions = [.withInternetDateTime]
        return f.string(from: d)
    }

    @discardableResult
    func append(_ type: String, item: String, block: Int = 0, seconds: Double = 0, final: Int = 0, rendered: Bool = false, end: String = "",
                command: String = "", reason: String = "") -> DeckLine {
        ensureLoaded()
        seq += 1
        let l = DeckLine(seq: seq, type: type, item: item, at: Self.stamp(now()), block: block, seconds: seconds, final: final, rendered: rendered, end: end, command: command, reason: reason)
        lines.append(l)
        if lines.count > Self.maxLines {
            // Every line here is unacknowledged (an acknowledged one has already gone): the cap is hit by unacknowledged lines alone. The oldest go,
            // and a `system` line says how many, so shared code sees the gap (never a silent drop).
            // It cuts a tenth at once, so the marker is one line and not one per event.
            let cut = lines.count - Self.maxLines + Self.maxLines / 10
            lines.removeFirst(cut); dropped += cut
            seq += 1
            lines.append(DeckLine(seq: seq, type: "system", item: "", at: Self.stamp(now()), block: 0, seconds: 0, final: 0, rendered: false, end: "", command: "dropped", reason: "dropped \(cut) unacknowledged lines"))
        }
        save()
        return l
    }

    /// Shared code (or the player) has what is up to `n`: those lines go. The number never falls.
    public func ack(through n: Int) {
        ensureLoaded()
        guard n > acked else { return }
        acked = min(n, seq)
        lines.removeAll { $0.seq <= acked }
        save()
    }

    /// The item started and not yet ended, if any.
    public var openItem: String? {
        var open: String?
        for l in lines {
            if l.type == "started" { open = l.item } else if l.type == "ended", l.item == open { open = nil }
        }
        return open
    }

    /// A launch finds an item open (the app was killed): it is closed as failed before anything else reads the journal. A restart is no verdict,
    /// however much sound there was.
    @discardableResult
    public func closeOpenAtBoot() -> DeckLine? {
        ensureLoaded()
        if !isLoaded { bootPending = true; return nil }
        guard let item = openItem else { return nil }
        let last = lines.last { $0.item == item && ($0.type == "sounding" || $0.type == "started") }
        let sounded = lines.contains { $0.item == item && $0.type == "sounding" }
        return append("ended", item: item, block: last?.block ?? 0, seconds: last?.seconds ?? 0, final: last?.final ?? 0, rendered: sounded, end: "failed", reason: "interrupted by a restart")
    }

    public func wipe() {
        lines = []; seq = 0; acked = 0; dropped = 0; isLoaded = true
        if let storage { try? FileManager.default.removeItem(at: storage); try? FileManager.default.removeItem(at: Self.seqFile(for: storage))
            try? FileManager.default.removeItem(at: storage.deletingPathExtension().appendingPathExtension("bad")) }   // the set-aside journal holds the account's lines too
    }

    /// Nothing is written while the file could not be read (it would destroy what it holds). A failed write is counted and logged with counts only;
    /// the next event writes everything held again.
    private func save() {
        guard let storage, isLoaded else { return }
        do {
            let d = try JSONEncoder().encode(Saved(seq: seq, acked: acked, lines: lines)), n = try JSONEncoder().encode(Numbers(seq: seq, acked: acked))
            #if os(iOS)
            try n.write(to: Self.seqFile(for: storage), options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
            try d.write(to: storage, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
            #else
            try n.write(to: Self.seqFile(for: storage), options: .atomic)
            try d.write(to: storage, options: .atomic)
            #endif
        } catch {
            saveFailures += 1
            log("deck journal: save failed (\(saveFailures) failures, \(lines.count) lines held)")
        }
    }
}

/// Where the voice is in the entry's text (interface/deck.json `DeckPlace`; shared code makes the sentence from it: AutoradioLab/radio-follow.ts). `entry` is the id the deck was given for the item (empty: no place);
/// `digest` is `DeckDigest.of` the item's `paragraphs` as received; `start` and `length` are the unit being spoken, in UTF-16 code units of that string; `seconds` and `total` are media seconds in the unit (0 when not known yet).
public struct DeckPlace: Codable, Equatable, Sendable {
    public var entry = "", digest = ""
    public var start = 0, length = 0
    public var seconds = 0.0, total = 0.0
    public init() {}
    public init(entry: String, digest: String, start: Int, length: Int, seconds: Double, total: Double) {
        self.entry = entry; self.digest = digest; self.start = start; self.length = length; self.seconds = seconds; self.total = total
    }
}

/// A unit's range in the text it was cut from, in UTF-16 code units.
public struct UnitRange: Codable, Sendable, Equatable {
    public var start: Int, length: Int
    public init(start: Int, length: Int) { self.start = start; self.length = length }
}

/// The digest of an entry's text, and where each spoken unit lies in it. Voice: the cut is the voice engine's own bound, so only native knows where each unit begins.
public enum DeckDigest {
    /// The length in UTF-16 code units, a colon, and the 32-bit FNV-1a of those code units in eight hex digits (AutoradioLab/radio-follow.ts `digestOf` and Android's `DeckDigest` make the same string).
    public static func of(_ s: String) -> String {
        var h: UInt32 = 0x811c9dc5, n = 0
        for u in s.utf16 { h = (h ^ UInt32(u)) &* 0x01000193; n += 1 }
        let hex = String(h, radix: 16)
        return "\(n):" + String(repeating: "0", count: 8 - hex.count) + hex
    }
    /// Each unit's range in `source`, in order. The units are `source` cut and trimmed, with a run of white space (a newline joined to a space) standing for the run it came from, so a unit is matched
    /// character by character, a run of white space only against a run of white space. Nil when any unit cannot be found that way: no place is reported rather than a wrong one.
    public static func ranges(of units: [String], in source: String) -> [UnitRange]? {
        let src = Array(source.unicodeScalars)
        var offset = [Int](); offset.reserveCapacity(src.count + 1)
        var o = 0
        for u in src { offset.append(o); o += u.utf16.count }
        offset.append(o)
        func blank(_ u: Unicode.Scalar) -> Bool { u.properties.isWhitespace }
        var i = 0, out: [UnitRange] = []
        for unit in units {
            let us = Array(unit.unicodeScalars)
            guard !us.isEmpty else { return nil }
            while i < src.count, blank(src[i]) { i += 1 }
            let start = i
            var j = 0
            while j < us.count {
                if blank(us[j]) {
                    while j < us.count, blank(us[j]) { j += 1 }
                    guard i < src.count, blank(src[i]) else { return nil }
                    while i < src.count, blank(src[i]) { i += 1 }
                } else {
                    guard i < src.count, src[i] == us[j] else { return nil }      // a blank in the source stands for a blank in the unit: "ab" is not found in "a b"
                    i += 1; j += 1
                }
            }
            out.append(UnitRange(start: offset[start], length: offset[i] - offset[start]))
        }
        return out
    }
}

/// Minimal read-only audio clock observation for the native visual track (RadioPiPController.swift): where the deck is
/// without writing a journal line or touching audio. `seconds` is the rendered position (spoken: entry-relative wall
/// seconds including prior blocks; audio: the player's media time), separated from clip-local/absolute semantics.
public struct DeckClock: Codable, Equatable, Sendable {
    public var item = ""
    public var kind = ""
    public var why: DeckWhy = .empty
    public var block = 0
    public var seconds = 0.0
    public var duration = 0.0
    public var playing = false
    public init() {}
}

/// What `deckState` answers.
public struct DeckSnapshot: Codable, Equatable, Sendable {
    public var why: DeckWhy
    public var item: String
    public var block: Int
    public var seconds: Double
    public var duration: Double
    public var place: DeckPlace
    public var held: [String]
    public var seq: Int
    public var acked: Int
    public var journal: [DeckLine]
}

@MainActor public final class Deck {
    public static let shared = Deck(journal: DeckJournal(storage: DeckJournal.applicationSupportFile()))
    /// Every entry the run sheet can have ahead (its own bound, 100): shared code hands over each ready entry whose sound is in the entry, so the deck plays on through all of them with shared code not running. Memory is bounded by that
    /// bound times an entry's own bounds (a text or an address, the server's entry limits): a few hundred kilobytes at most.
    public static let heldMax = 100

    public let journal: DeckJournal
    public var engine: PlaybackEngine?
    /// Relocates a podcast clip by fingerprint before playback (ClipLocator.shared in the app; injectable for tests).
    public var locator: ClipLocating = ClipLocator.shared
    /// Called before every start the deck makes itself: the host claims the audio session and readies the engine. nil: ready; else why not.
    public var sessionReady: ((String) async -> String?)?
    public var onChange: (() -> Void)?
    /// Seconds between tries when the session cannot be taken (the last repeats).
    public var retryDelays: [TimeInterval] = [1, 2, 4, 8, 15]

    public private(set) var current: DeckItem?
    public private(set) var held: [DeckItem] = []
    private struct Prefetch {
        let token: UUID
        let task: Task<ClipLocation, Never>
        init(_ task: Task<ClipLocation, Never>) { self.token = UUID(); self.task = task }
    }
    /// Deduplicated in-flight/completed clip locations by clip id (prefetched while the entry before the clip plays).
    private var prefetchedClips: [String: Prefetch] = [:]
    /// The located clip on air: the exact cut local file being played, and whether "Keep listening" was asked.
    private var activeClip: (itemId: String, clip: PodcastClip, located: LocatedClip, kept: Bool)? = nil
    /// Where the relocated clip begins in the served episode after "Keep listening" hands off to the full stream (for remotePrevious).
    private var continuedClipStart: (itemId: String, episodeStart: Double)? = nil
    /// Latest audio control intent while an audio item is starting, locating its clip or handing off to the episode. Cleared on end/stop/replacement.
    private struct PendingAudio {
        enum Phase { case starting, locating, handingOff }
        var itemId: String
        var generation: Int
        var phase: Phase
        var anchor: Double
        var seek: Double? = nil
        var keep = false
    }
    private var pendingAudio: PendingAudio? = nil
    /// The generation of the item being started (session hold or slow clip locate): a late end of the previous engine is not this item's.
    private var startingGeneration: Int? = nil
    /// The one state of why the deck is silent. `playing` when an item is on and nothing holds it; `empty` with nothing.
    public private(set) var why: DeckWhy = .empty
    /// The current item was started by `play` or by playing on (shared code commands the deck), not by the Swift player.
    public private(set) var commanded = false
    private var sounded = false
    private var silentRun = 0
    private var lastHeard = false           // the item before ended finished with sound
    private var attempts = 0
    private var retryTask: Task<Void, Never>?
    private var generation = 0

    public init(journal: DeckJournal) { self.journal = journal }

    /// Sign-out: the item on air, the held items and the reason go with the journal, the engine stops: a late end writes nothing for the next account.
    public func wipe() {
        retryTask?.cancel(); retryTask = nil; generation += 1
        for t in prefetchedClips.values { t.task.cancel() }
        prefetchedClips = [:]
        activeClip = nil; continuedClipStart = nil; pendingAudio = nil
        current = nil; held = []; why = .empty; sounded = false; commanded = false; silentRun = 0; lastHeard = false; attempts = 0
        stopEngine()                                          // unconditionally: a voice/programme can still be sounding with no current item
        locator.wipe()
        journal.wipe()
        changed()
    }

    /// At launch, before the run sheet is restored: an item the kill left open is closed in the journal.
    @discardableResult public func boot() -> DeckLine? { journal.closeOpenAtBoot() }

    // MARK: What the Swift player reports (it still decides)

    /// The player started `id` (sound is expected, none yet).
    public func began(id: String, kind: String = "speech", block: Int = 0, seconds: Double = 0) {
        if current?.id == id { return }
        if current != nil { ended(.replaced) }
        var i = DeckItem(id: id, kind: kind); i.block = block; i.seconds = seconds
        current = i; sounded = false; commanded = false; why = .playing; attempts = 0
        journal.append("started", item: id, block: block, seconds: seconds)
        changed()
    }

    /// Sound reached the output for the current item. Written once per item.
    public func soundBegan(block: Int = 0, seconds: Double = 0, final: Int = 0) {
        guard let c = current, !sounded else { return }
        sounded = true
        journal.append("sounding", item: c.id, block: block, seconds: seconds, final: final, rendered: true)
    }

    public enum How: String { case finished, skipped, replaced, stopped, failed }

    /// The current item left the air. `played`: the host says a block made sound (a finish counts as sound even if `soundBegan` was never seen).
    @discardableResult
    public func ended(_ how: How, played: Bool? = nil, block: Int = 0, seconds: Double = 0, final: Int = 0, reason: String = "", id: String? = nil) -> DeckLine? {
        guard let c = current, id == nil || id == c.id else { return nil }
        if played == true { sounded = true }
        let rendered = sounded
        let how = (how == .finished && !rendered) ? How.failed : how
        let line = journal.append("ended", item: c.id, block: block, seconds: seconds, final: final, rendered: rendered, end: how.rawValue,
                                  reason: how == .failed && reason.isEmpty ? "ended with no sound rendered" : reason)
        if let active = activeClip, active.itemId == c.id {
            locator.discard(active.clip)
            prefetchedClips[active.clip.clipID]?.task.cancel()
            prefetchedClips[active.clip.clipID] = nil
            activeClip = nil
        }
        if let clip = clipOf(c) {
            prefetchedClips[clip.clipID]?.task.cancel()
            prefetchedClips[clip.clipID] = nil
        }
        continuedClipStart = nil; pendingAudio = nil
        current = nil; sounded = false; commanded = false; retryTask?.cancel(); retryTask = nil; attempts = 0; generation += 1
        lastHeard = how == .finished && rendered
        silentRun = rendered ? 0 : silentRun + 1
        if why != .stopped { why = .empty }
        changed()
        return line
    }

    /// A transport or system word worth keeping in the journal (the lock screen's pause, an interruption beginning).
    /// A remote line carries where the item was when the command came (block and seconds), so shared code reports the cut where it happened even if the deck has moved on.
    public func note(remote command: String) {
        let p = current != nil ? position() : (block: 0, seconds: 0.0)
        journal.append("remote", item: current?.id ?? "", block: p.block, seconds: p.seconds, command: command)
    }
    public func note(system command: String) { journal.append("system", item: current?.id ?? "", command: command) }

    // MARK: Commands (shared code)

    /// Play this item now, cutting what is playing.
    @discardableResult
    public func play(_ item: DeckItem) async -> Bool {
        if current != nil { ended(.replaced, block: engine?.spokenPosition().block ?? 0, seconds: position().seconds, final: engine?.spokenReport().final ?? 0) }
        silentRun = 0
        return await start(item, commanded: true)
    }

    /// Hold `item` after the playing one at place `at` (nil: the end). Items from `at` on are dropped first; an id already held is removed first;
    /// a place beyond the limit is refused.
    public func enqueue(_ item: DeckItem, at: Int? = nil) {
        held.removeAll { $0.id == item.id }
        if let at, at >= 0, at < held.count { held.removeSubrange(at...) }
        guard held.count < Self.heldMax else { prunePrefetched(); changed(); return }
        held.append(item)
        if let clip = clipOf(item), prefetchedClips[clip.clipID] == nil {
            let loc = locator
            prefetchedClips[clip.clipID] = Prefetch(Task { await loc.locate(clip) })
        }
        prunePrefetched()
        if current == nil, why != .stopped { Task { @MainActor in await self.playOn() } }
        changed()
    }

    public func trim(keeping n: Int) { if held.count > max(0, n) { held.removeSubrange(max(0, n)...); prunePrefetched(); changed() } }

    public func act(_ op: String, value: Double = 0) async {
        switch op {
        case "pause": listenerPaused()
        case "resume": await resumed()
        case "stop":
            if current != nil { ended(.stopped, block: engine?.spokenPosition().block ?? 0, seconds: position().seconds) }
            held = []; prunePrefetched(); stopEngine(); why = .stopped; changed()
        case "skip":
            if current != nil { ended(.skipped, block: engine?.spokenPosition().block ?? 0, seconds: position().seconds, final: engine?.spokenReport().final ?? 0); stopEngine() }
            await playOn()
        case "seekStart": if current?.kind == "audio" { previousItemPosition() }
        case "seekTo":
            if var pending = pendingAudio, pending.itemId == current?.id, pending.generation == generation {
                pending.seek = max(0, value)
                pendingAudio = pending
            } else if let c = clipOnAir() {
                engine?.seekRemote(to: value >= c.baseStart ? max(0, min(c.located.seconds, value - c.baseStart)) : 0)
            } else {
                engine?.seekRemote(to: value)
            }
        case "seekBy":
            if var pending = pendingAudio, pending.itemId == current?.id, pending.generation == generation {
                pending.seek = max(0, (pending.seek ?? pending.anchor) + value)
                pendingAudio = pending
            } else {
                engine?.seekRemote(by: value)
            }
        case "trim": trim(keeping: Int(value))
        case "clearEnd":
            // "Keep listening" to a located clip: let the local cut file play to its end with no restart; the episode continues at clipEndInEpisode.
            if var pending = pendingAudio, pending.itemId == current?.id, pending.generation == generation {
                pending.keep = true
                pendingAudio = pending
                // Keep the fingerprint through session retries until the cut is located.
            } else if var active = activeClip, active.itemId == current?.id {
                active.kept = true
                activeClip = active
                current?.clipRecord = ""      // a heldSession retry calls begin(c): it must not re-locate and restart the clip from 0
            } else {
                engine?.clearRemoteEnd()          // a plain stream: the clip's end is lifted in place
            }
        default: break
        }
    }

    /// The lock screen's and the headset's next: acts at once on the held list (the deck skips and plays on), and the journal says so first, so shared code, when it runs, records one skip of the entry that was on
    /// air (where it was cut) and finds the next already playing. With shared code not running this is all that happens, and the radio goes on.
    public func remoteNext() async {
        note(remote: "next")
        guard current != nil else { return }
        await act("skip")
    }
    /// The lock screen's previous: audio goes back to its start and a spoken entry that has gone on (past its first block, or 3 s) starts again, at once. A spoken entry just begun means the entry before it,
    /// which only shared code knows (the sheet's heard list): the line is journalled and shared code does it when it runs.
    public func remotePrevious() {
        note(remote: "previous")
        previousItemPosition()
    }

    private func previousItemPosition() {
        guard let c = current else { return }
        if c.kind == "audio", var pending = pendingAudio, pending.itemId == c.id, pending.generation == generation {
            switch pending.phase {
            case .locating:
                let clip = clipOf(c)
                pending.seek = clip.map { $0.fingerprint?.start ?? $0.start } ?? c.start
            case .handingOff:
                if let cont = continuedClipStart, cont.itemId == c.id { pending.seek = max(0, cont.episodeStart) } else { pending.seek = max(0, c.start) }
            case .starting:
                pending.seek = max(0, c.start)
            }
            pendingAudio = pending
            return
        }
        let p = position()
        if c.kind == "audio" {
            // A located clip is its own local cut file: its beginning is 0, not the entry's episode start.
            if let active = activeClip, active.itemId == c.id {
                engine?.seekRemote(to: 0)
            } else if let cont = continuedClipStart, cont.itemId == c.id {
                engine?.seekRemote(to: cont.episodeStart)
            } else {
                engine?.seekRemote(to: c.start)
            }
        } else if p.block > 0 || p.seconds >= 3 { engine?.restartSpoken() }
    }

    public func ack(through n: Int) { journal.ack(through: n); changed() }

    public func listenerPaused() {
        guard current != nil else { return }
        engine?.pauseRemote(); engine?.pauseSpoken(); why = .pausedListener; note(remote: "pause"); changed()
    }
    /// The system took the audio (an interruption began, a route was lost): not undone by a timer.
    /// Never overwrites a listener pause, explicit stop, or `.heldSession` (which has not yet begun on the engine and needs `begin(c)`).
    public func systemPaused(routeLost: Bool = false) {
        guard current != nil, why == .playing || why == .heldEngine else { return }
        if current?.kind == "audio" { engine?.cancelPendingRemoteResume() }
        why = .pausedSystem; note(system: routeLost ? "route-lost" : "interruption-began"); changed()
    }
    /// The listener pressed play, or the system said to resume.
    public func resumed() async {
        guard let c = current else { await playOn(); return }
        why = .playing; note(remote: "play")
        if attempts > 0 {
            changed()
            retryTask?.cancel(); retryTask = nil
            if startingGeneration == nil { _ = await begin(c, explicitResume: true) }
            return
        }
        if c.kind == "audio" {
            let expected = generation
            engine?.requestRemoteResume { [weak self] in
                guard let self, self.generation == expected, self.current?.id == c.id, self.why == .playing else { return }
                self.why = .pausedSystem
                self.note(system: "resume-session-refused")
                self.changed()
            }
        } else { engine?.resumeSpoken() }
        changed()
    }
    /// The system's interruption ended: resumes only when the system paused it, never over the listener's pause.
    public func systemMayResume() async {
        guard why == .pausedSystem || why == .heldSession || why == .heldEngine else { return }
        note(system: "interruption-ended")
        if why == .heldSession, let c = current { retryTask?.cancel(); retryTask = nil; await begin(c) } else { await resumed() }
    }

    // MARK: What the engine reports (commanded items)

    /// The spoken document `id` ran out of blocks.
    public func documentEnded(id: String, anyPlayed: Bool) {
        guard let c = current, commanded, c.kind == "speech", c.documentID == id else { return }
        finish(anyPlayed: anyPlayed)
    }
    /// Remote audio reached its end.
    public func remoteEnded() {
        guard let c = current, commanded, c.kind == "audio", startingGeneration != generation else { return }
        if let active = activeClip, active.itemId == c.id, active.kept {
            // "Keep listening" on a located clip: the local cut file ran out; continue the full episode at the measured clip end.
            let clip = active.clip, loc = active.located
            let baseStart = clip.fingerprint?.start ?? clip.start
            activeClip = nil
            continuedClipStart = (itemId: c.id, episodeStart: baseStart + loc.offsetSeconds)
            locator.discard(clip)
            prefetchedClips[clip.clipID]?.task.cancel()
            prefetchedClips[clip.clipID] = nil
            let url = loc.resolvedURL ?? clip.audioURL
            let start = loc.clipEndInEpisode
            let my = generation
            pendingAudio = PendingAudio(itemId: c.id, generation: my, phase: .handingOff, anchor: start)
            Task { @MainActor [weak self] in
                guard let self else { return }
                guard my == self.generation, self.current?.id == c.id, self.pendingHandoff(itemId: c.id, generation: my) != nil else { return }
                var attemptStart = self.pendingHandoff(itemId: c.id, generation: my)?.seek ?? start
                var ok = await self.engine?.playRemote(url: url, title: c.title, show: c.show, start: attemptStart, end: nil, artwork: c.artwork, initiallyPaused: self.startPaused) ?? false
                guard my == self.generation, self.current?.id == c.id else { if ok, self.current == nil { self.stopEngine() }; return }
                // NB-3: a redirected URL the engine rejects falls back once to the record's own audio URL, carrying the latest intent.
                if !ok, let resolved = loc.resolvedURL, resolved != clip.audioURL {
                    attemptStart = self.pendingHandoff(itemId: c.id, generation: my)?.seek ?? attemptStart
                    ok = await self.engine?.playRemote(url: clip.audioURL, title: c.title, show: c.show, start: attemptStart, end: nil, artwork: c.artwork, initiallyPaused: self.startPaused) ?? false
                    guard my == self.generation, self.current?.id == c.id else { if ok, self.current == nil { self.stopEngine() }; return }
                }
                if !ok {
                    self.pendingAudio = nil
                    self.finish(anyPlayed: true, seconds: baseStart + loc.seconds)      // the clip itself was heard: end normally as finished
                    return
                }
                let latest = self.pendingHandoff(itemId: c.id, generation: my)
                if let target = latest?.seek, target != attemptStart { self.engine?.seekRemote(to: max(0, target)) }
                if latest?.keep == true { self.engine?.clearRemoteEnd() }
                self.pendingAudio = nil
                self.reapplyRemotePause()
            }
            return
        }
        let r = engine?.remotePosition()
        let seconds: Double
        if let c = clipOnAir() { seconds = c.baseStart + (r?.elapsed ?? 0) } else { seconds = r?.elapsed ?? 0 }
        engine?.stopRemote()
        finish(anyPlayed: true, seconds: seconds)
    }
    /// The engine was lost in the middle of an actively playing item: held, and tried again when the session is back.
    /// Never overwrites a listener pause, system pause, or stop (otherwise an interruption ending after another app records audio would auto-resume).
    public func engineLost() {
        guard current != nil, commanded, why == .playing else { return }
        if current?.kind == "audio" { engine?.cancelPendingRemoteResume() }
        why = .heldEngine; note(system: "engine-lost"); changed()
    }

    private func finish(anyPlayed: Bool, seconds: Double = 0) {
        senseSound()
        let rep = engine?.spokenReport() ?? (block: 0, final: 0, seconds: 0)
        ended(anyPlayed ? .finished : .failed, played: anyPlayed, block: rep.final, seconds: seconds > 0 ? seconds : rep.seconds, final: rep.final,
              reason: anyPlayed ? "" : "its document ended with no block heard")
        Task { @MainActor in await self.playOn() }
    }

    /// Play on: the first held item the rules allow.
    private func playOn() async {
        guard current == nil else { return }
        if silentRun >= 2 { why = .stopped; changed(); return }
        while let next = held.first {
            held.removeFirst()
            if next.requiresPreviousHeard && !lastHeard { continue }       // rule 1: dropped, no line
            _ = await start(next, commanded: true)
            return
        }
        if why != .stopped { note(system: "held-dry") }                 // nothing held to play on (shared code was not there to refill): journalled, so it is known the radio ran dry
        why = .empty; changed()
    }

    private func start(_ item: DeckItem, commanded cmd: Bool) async -> Bool {
        generation += 1
        pendingAudio = nil
        current = item; sounded = false; commanded = cmd; why = .playing; attempts = 0
        if item.kind == "audio" {
            let clip = clipOf(item)
            let baseStart = clip.map { $0.fingerprint?.start ?? $0.start } ?? item.start
            let locating = !item.clipRecord.isEmpty
            let anchor = locating ? (item.seconds > baseStart ? item.seconds : baseStart)
                                  : (item.seconds > 0 ? item.seconds : (item.start > 0 ? item.start : 0))
            pendingAudio = PendingAudio(itemId: item.id, generation: generation, phase: locating ? .locating : .starting, anchor: anchor)
        }
        journal.append("started", item: item.id, block: item.block, seconds: item.seconds)
        changed()
        return await begin(item)
    }

    private func reapplyRemotePause() {
        if why == .pausedSystem { engine?.cancelPendingRemoteResume() }
        else if why == .pausedListener { engine?.pauseRemote() }
    }

    private var startPaused: Bool { why == .pausedListener || why == .pausedSystem }

    private func begin(_ item: DeckItem, explicitResume: Bool = false) async -> Bool {
        let my = generation
        startingGeneration = my
        defer { if startingGeneration == my { startingGeneration = nil } }
        if let notReady = await sessionReady?(explicitResume ? "resume" : item.kind) {
            guard my == generation, current?.id == item.id else { return false }
            hold(item, why: notReady)
            return false
        }
        guard my == generation, current?.id == item.id, let engine else { return false }
        if startPaused && item.kind == "speech" { attempts += 1; return false }
        if attempts > 0 { note(system: "session-back") }
        attempts = 0
        if why == .heldSession || why == .playing { why = .playing }      // preserve a pause set during the async start
        var ok = false
        if item.kind == "audio", !item.clipRecord.isEmpty {
            guard let clip = PodcastClip.parse(record: item.clipRecord), clip.isRelocatable else {
                if let broken = PodcastClip.parse(record: item.clipRecord) {
                    prefetchedClips[broken.clipID]?.task.cancel()
                    prefetchedClips[broken.clipID] = nil
                }
                ended(.failed, reason: "clip fingerprint unusable")
                await playOn()
                return false
            }
            let task: Prefetch
            if let existing = prefetchedClips[clip.clipID] {
                task = existing
            } else {
                let loc = locator
                task = Prefetch(Task { await loc.locate(clip) })
                prefetchedClips[clip.clipID] = task
            }
            // NB-1: stop the previous engine before a slow locate; its end must never be taken for this clip's.
            stopEngine()
            let result = await task.task.value
            guard my == generation, current?.id == item.id else {
                if case .located = result { locator.discard(clip) }
                if prefetchedClips[clip.clipID]?.token == task.token { prefetchedClips[clip.clipID] = nil }
                return false
            }
            switch result {
            case .refused(let why):
                if prefetchedClips[clip.clipID]?.token == task.token { prefetchedClips[clip.clipID] = nil }
                locator.discard(clip)
                ended(.failed, reason: "clip locate failed: \(why)")
                await playOn()
                return false
            case .located(let loc):
                let pending = pendingAudio.flatMap { $0.itemId == item.id && $0.generation == my ? $0 : nil }
                let baseStart = clip.fingerprint?.start ?? clip.start
                // Resume position is episode-time: map it back into the cut file's own seconds without seeking past its end.
                let resumeStart = item.seconds > baseStart ? min(max(0, loc.seconds - 0.5), item.seconds - baseStart) : 0
                let clipStart: Double
                if let target = pending?.seek {
                    clipStart = target >= baseStart ? max(0, min(loc.seconds, target - baseStart)) : 0
                } else {
                    clipStart = resumeStart
                }
                let kept = pending?.keep ?? false
                activeClip = (itemId: item.id, clip: clip, located: loc, kept: kept)
                if kept { current?.clipRecord = "" }
                pendingAudio = nil
                note(system: "clip-located offset_s=\(String(format: "%.2f", loc.offsetSeconds))")
                if startingGeneration == my { startingGeneration = nil }      // ultra-short audio may end before playRemote returns
                ok = await engine.playRemote(url: loc.file, title: item.title, show: item.show, start: clipStart, end: nil, artwork: item.artwork, initiallyPaused: startPaused)
                guard my == generation, current?.id == item.id else { if ok, current == nil { stopEngine() }; return ok }
                if ok {
                    if !startPaused { soundBegan(block: 0, seconds: baseStart + clipStart) }
                    reapplyRemotePause()
                } else {
                    if let active = activeClip, active.itemId == item.id {
                        locator.discard(active.clip)
                        if prefetchedClips[active.clip.clipID]?.token == task.token { prefetchedClips[active.clip.clipID] = nil }
                        activeClip = nil
                    }
                    ended(.failed, reason: "the engine could not start it")
                    await playOn()
                }
                return ok
            }
        }
        var audioStartSeconds = item.start
        var audioKept = false
        if item.kind == "audio", let url = URL(string: item.url) {
            let pending = pendingAudio.flatMap { $0.itemId == item.id && $0.generation == my ? $0 : nil }
            let startArg: Double? = pending?.seek.map { max(0, $0) } ?? (item.seconds > 0 ? item.seconds : (item.start > 0 ? item.start : nil))
            let endArg: Double? = pending?.keep == true ? nil : (item.end > 0 ? item.end : nil)
            audioStartSeconds = pending?.seek ?? item.start
            audioKept = pending?.keep == true
            pendingAudio = nil
            if startingGeneration == my { startingGeneration = nil }      // ultra-short audio may end before playRemote returns
            ok = await engine.playRemote(url: url, title: item.title, show: item.show, start: startArg, end: endArg, artwork: item.artwork, initiallyPaused: startPaused)
        } else if item.kind == "speech" {
            ok = await engine.speak(documentID: item.documentID, entryID: item.id, title: item.title, kind: item.segment, paragraphs: item.paragraphList, source: item.paragraphs, artwork: item.artwork, voice: item.voice)
        }
        guard my == generation, current?.id == item.id else { if ok, current == nil { stopEngine() }; return ok }       // wiped while it started: no sound for the next account
        if ok, item.kind == "audio" {
            if audioKept { engine.clearRemoteEnd() }
            reapplyRemotePause()
            if !startPaused { soundBegan(block: 0, seconds: audioStartSeconds) }        // the player took the audio and started it: the journal's `sounding` line (speech: `senseSound`, from what the engine renders)
        }
        if !ok {
            ended(.failed, reason: "the engine could not start it")
            await playOn()
        }
        return ok
    }

    private func pendingHandoff(itemId: String, generation: Int) -> PendingAudio? {
        guard let p = pendingAudio, p.itemId == itemId, p.generation == generation, p.phase == .handingOff else { return nil }
        return p
    }

    /// The podcast clip a deck item is, when it carries a parsed clip record.
    private func clipOf(_ item: DeckItem) -> PodcastClip? {
        guard item.kind == "audio", !item.clipRecord.isEmpty else { return nil }
        return PodcastClip.parse(record: item.clipRecord)
    }

    /// Drop prefetched clips that are neither the item on air nor any held item.
    private func prunePrefetched() {
        var keep = Set<String>()
        if let cur = current, let c = clipOf(cur) { keep.insert(c.clipID) }
        for item in held { if let c = clipOf(item) { keep.insert(c.clipID) } }
        for id in Array(prefetchedClips.keys) where !keep.contains(id) {
            prefetchedClips[id]?.task.cancel()
            prefetchedClips.removeValue(forKey: id)
        }
    }

    /// The session cannot be taken: the item stays on air, held, no outcome; tried again at 1, 2, 4, 8, 15 s.
    private func hold(_ item: DeckItem, why reason: String) {
        if startPaused { attempts += 1; changed(); return }
        if why != .heldSession { note(system: "session-held") }
        why = .heldSession
        attempts += 1
        let wait = retryDelays[min(attempts - 1, retryDelays.count - 1)]
        changed()
        retryTask?.cancel()
        retryTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(wait * 1_000_000_000))
            guard let self, !Task.isCancelled, self.why == .heldSession, self.current?.id == item.id else { return }
            _ = await self.begin(item)
        }
    }

    private func stopEngine() { engine?.stopRemote(); engine?.stopSpoken() }

    /// The located clip on air, when the current item is playing its cut file: its episode-time start and episode duration.
    private func clipOnAir() -> (clip: PodcastClip, located: LocatedClip, baseStart: Double, episodeDuration: Double)? {
        guard let a = activeClip, a.itemId == current?.id else { return nil }
        let baseStart = a.clip.fingerprint?.start ?? a.clip.start
        let fileSeconds = a.clip.fingerprint?.fileSeconds ?? 0
        let duration = fileSeconds > 0 ? fileSeconds : baseStart + a.located.seconds
        return (a.clip, a.located, baseStart, duration)
    }

    private func position() -> (block: Int, seconds: Double) {
        if current?.kind == "audio" {
            let local = engine?.remotePosition()?.elapsed ?? 0
            if let c = clipOnAir() { return (0, c.baseStart + local) }
            return (0, local)
        }
        let r = engine?.spokenReport() ?? (block: 0, final: 0, seconds: 0)
        return (r.block, r.seconds)
    }

    // MARK: What shared code reads

    /// Read-only clock observation for PiP/frame sync: no journal line, no `senseSound`, no audio mutation.
    public func clock() -> DeckClock {
        var c = DeckClock()
        c.why = why
        guard let cur = current else { return c }
        c.item = cur.id; c.kind = cur.kind; c.playing = why == .playing
        if cur.kind == "audio" {
            let r = engine?.remotePosition()
            if let clip = clipOnAir() {
                c.seconds = max(0, clip.baseStart + (r?.elapsed ?? 0))
                c.duration = max(0, clip.episodeDuration)
            } else {
                c.seconds = max(0, r?.elapsed ?? 0)
                c.duration = max(0, r?.duration ?? 0)
            }
        } else {
            let r = engine?.spokenReport() ?? (block: 0, final: 0, seconds: 0)
            c.block = r.block
            c.seconds = max(0, r.seconds)
        }
        return c
    }

    public func snapshot() -> DeckSnapshot {
        senseSound()
        let p = position()
        let dur = current?.kind == "audio" ? (clipOnAir()?.episodeDuration ?? engine?.remotePosition()?.duration ?? 0) : 0
        var place = current?.kind == "speech" ? engine?.spokenPlace() ?? DeckPlace() : DeckPlace()
        if place.entry != current?.id { place = DeckPlace() }       // the place is for the item on air, or nothing
        return DeckSnapshot(why: why, item: current?.id ?? "", block: p.block, seconds: current == nil ? 0 : p.seconds, duration: dur, place: place,
                            held: held.map(\.id), seq: journal.seq, acked: journal.acked, journal: journal.lines)
    }

    /// Spoken sound reached the output: the engine renders audio for the item on air (it is asked whenever shared code reads the state, about once a second, and before an end is written), so the journal gets its `sounding` line.
    /// Nothing is written for an item the engine has not rendered, so a silent item is never journalled as heard.
    private func senseSound() {
        guard let c = current, !sounded, why == .playing, engine?.rendering() == true else { return }
        if c.kind == "audio" {
            // A cut prepared while paused is first heard after resume.
            guard pendingAudio == nil, startingGeneration == nil else { return }
            soundBegan(seconds: position().seconds)
            return
        }
        guard c.kind == "speech" else { return }
        let r = engine?.spokenReport() ?? (block: 0, final: 0, seconds: 0)
        soundBegan(block: r.block, seconds: r.seconds, final: r.final)
    }

    private func changed() { onChange?() }
}
