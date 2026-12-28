import XCTest
@testable import AutoradioKit

/// The engine the deck tests play through: it plays nothing, it records what it was asked.
@MainActor
final class FakeEngine: PlaybackEngine {
    var log: [String] = []
    var failSpeak: Set<String> = []
    var holdRemote: (() async -> Void)?
    var duration: Double?
    var elapsed = 0.0
    var position: (block: Int, seconds: Double) = (0, 0)
    var holdSpeak: (() async -> Void)?
    var sources: [String] = []
    /// The artwork address each start was handed, in order.
    var artworks: [String] = []
    /// The shared per-item voice id each speech start was handed, in order.
    var voices: [String] = []
    var place = DeckPlace()
    func spokenPlace() -> DeckPlace { place }
    func speak(documentID: String, entryID: String, title: String, kind: String, paragraphs: [String], source: String, artwork: String, voice: String) async -> Bool { await holdSpeak?(); artworks.append(artwork); voices.append(voice); sources.append(source); log.append("speak:\(entryID)"); return !failSpeak.contains(entryID) }
    var report: (block: Int, final: Int, seconds: Double) = (0, 0, 0)
    func spokenReport() -> (block: Int, final: Int, seconds: Double) { report }
    func restartSpoken() { log.append("restart") }
    func resumeSpoken() { log.append("resumeSpoken") }
    var remainder: String?
    var rendersSound = false
    func rendering() -> Bool { rendersSound }
    func pauseSpoken() { log.append("pauseSpoken") }
    func spokenRemainder() -> String? { remainder }
    func spokenPosition() -> (block: Int, seconds: Double) { position }
    func stopSpoken() { log.append("stopSpoken") }
    func endSpokenAfterCurrentBlock() { log.append("endAfterBlock") }
    func playRemote(url: URL, title: String, show: String, start: Double?, end: Double?, artwork: String, initiallyPaused: Bool) async -> Bool {
        if initiallyPaused { log.append("startPaused") }
        await holdRemote?()
        artworks.append(artwork)
        log.append("remote:\(url.lastPathComponent):\(start ?? -1):\(end ?? -1)"); return !failRemoteLastPath.contains(url.lastPathComponent)
    }
    func pauseRemote() { log.append("pauseRemote") }
    func cancelPendingRemoteResume() { log.append("systemPause") }
    var refuseResume = false
    func resumeRemote() { log.append("resumeRemote") }
    func requestRemoteResume(onRefusal: @escaping @MainActor () -> Void) {
        if refuseResume { onRefusal() } else { resumeRemote() }
    }
    func stopRemote() { log.append("stopRemote") }
    func seekRemote(by s: Double) { log.append("seekBy:\(s)") }
    func seekRemote(to s: Double) { log.append("seekTo:\(s)") }
    func clearRemoteEnd() { log.append("clearEnd") }
    func remotePosition() -> (elapsed: Double, duration: Double?)? { (elapsed, 600) }
    func setRemoteRate(_ r: Double) {}
    func setRemoteLevel(_ l: PlayLevel) {}
    func remoteDuration(url: URL, deadline: TimeInterval) async -> Double? { log.append("duration"); return duration }
    var speaks: [String] { log.filter { $0.hasPrefix("speak:") } }
    var failRemoteLastPath: Set<String> = []
}


/// A deterministic draggable clip locator for the deck tests: records each call, can hold `locate` on a continuation, and counts discards and wipes.
final class DeckFakeClipLocator: ClipLocating, @unchecked Sendable {
    private let lock = NSLock()
    private var _located: [String] = [], _discarded: [String] = [], _cancelled: [String] = [], _wiped = 0
    private let result: ClipLocation
    var hold: (() async -> Void)?
    var holds: [String: () async -> Void] = [:]
    var respectCancellation = false
    init(_ result: ClipLocation) { self.result = result }
    var located: [String] { lock.lock(); defer { lock.unlock() }; return _located }
    var discarded: [String] { lock.lock(); defer { lock.unlock() }; return _discarded }
    var cancelled: [String] { lock.lock(); defer { lock.unlock() }; return _cancelled }
    var wiped: Int { lock.lock(); defer { lock.unlock() }; return _wiped }
    func locate(_ clip: PodcastClip) async -> ClipLocation {
        lock.lock(); _located.append(clip.clipID); let h = holds[clip.clipID] ?? hold; let r = result; lock.unlock()
        await h?()
        if respectCancellation && Task.isCancelled { lock.lock(); _cancelled.append(clip.clipID); lock.unlock(); return .refused("cancelled") }
        return r
    }
    func discard(_ clip: PodcastClip) { lock.lock(); _discarded.append(clip.clipID); lock.unlock() }
    func wipe() { lock.lock(); _wiped += 1; lock.unlock() }
}

// The deck (station X4). No audio is played: the engine is the run sheet tests' FakeEngine, and nothing here reaches a device.
// Failure list, written before the code (each is a test below):
//  1  the journal's numbers never fall or repeat, across a relaunch and an acknowledgement; acknowledged lines leave
//  2  an item a kill left open is closed at the next launch as failed ("interrupted by a restart"), with sound noted, and only once
//  3  heard needs sound: a finish with none is journalled failed; the Swift reading of an ended line agrees with mobile/fixtures/deck
//  4  shared code's play cuts what is playing (replaced); a late end of the cut item closes nothing
//  5  held items play on by themselves; at most three; an id once; `at` makes the list in order; trim
//  6  a transition after an item that was not heard to its end is dropped, with no line
//  7  two items in a row that made no sound stop the deck; its state says stopped
//  8  the session cannot be taken: the item stays on air with no outcome, one state, tried again, then plays
//  9  one state for why it is silent: pause, system pause, resume
// 10  the player journals what it starts and how it ends, and an end written before the app died is read before the run sheet is restored
// 11  the journal is wiped at sign-out
// 17  the whole deck is wiped at sign-out; 18 no level op, no rate field
// 39  Keep listening while a clip is still locating survives the locate and still hands off to the episode
// 40  pause while a clip is still locating starts it paused and resume plays it
// 41  seekTo and seekBy while a clip is still locating map into the cut file and start there
// 42  Previous/seekStart while a clip is still locating returns to the cut start, not the resume position
// 43  pause during the async Keep listening handoff survives ready/initial seek/unconditional play
// 44  seekTo and Previous during the async Keep listening handoff win over the initial start
// 45  Keep listening fallback starts at the latest seek/Previous intent, not the original handoff start
// 46  pause during the first handoff attempt survives the fallback URL
// 47  stop or replacement during the async handoff never starts the stale fallback, and stale intents never leak to replacement
@MainActor
final class DeckTests: XCTestCase {
    func tmp() -> URL { FileManager.default.temporaryDirectory.appendingPathComponent("deck-\(UUID().uuidString).json") }
    func makeDeck(_ journal: DeckJournal? = nil) -> (Deck, FakeEngine) {
        let d = Deck(journal: journal ?? DeckJournal()); let e = FakeEngine(); d.engine = e; d.retryDelays = [0.01]
        return (d, e)
    }

    func speech(_ id: String, requires: Bool = false) -> DeckItem {
        var i = DeckItem(id: id, kind: "speech"); i.paragraphs = "One.\n\nTwo."; i.requiresPreviousHeard = requires; return i
    }
    func ends(_ d: Deck) -> [String] { d.journal.lines.filter { $0.type == "ended" }.map { "\($0.item):\($0.end):\($0.rendered)" } }
    // 25 clip relocation by fingerprint: prefetch, play the cut file, refusals, stale locates, Keep listening, previous
    func test26_AHeldClipIsPrefetchedOnceAndPlayedFromTheLocatedFileWithItsOffsetLogged() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 12.34, bytes: 4096, clipEndInEpisode: 142.34)))
        d.locator = loc
        let item = clipItem("c1", recordID: "clip-0000000000c1")
        _ = await d.play(speech("a"))
        d.enqueue(item)
        await settle()
        XCTAssertEqual(loc.located, ["clip-0000000000c1"], "prefetched while the preceding speech plays")
        d.soundBegan()
        d.documentEnded(id: "deck:a", anyPlayed: true)
        await settle(); await settle()
        XCTAssertEqual(d.current?.id, "c1")
        XCTAssertEqual(loc.located, ["clip-0000000000c1"], "the prefetched location is reused, not fetched again")
        XCTAssertTrue(e.log.contains("remote:clip-clip-0000000000c1.mp3:0.0:-1.0"), "plays the cut local file from 0 to its end: \(e.log)")
        let note = d.journal.lines.first { $0.type == "system" && $0.command.hasPrefix("clip-located ") }
        XCTAssertEqual(note?.command, "clip-located offset_s=12.34")
        XCTAssertTrue(d.journal.lines.contains { $0.type == "sounding" && $0.item == "c1" && $0.seconds == 100 }, "sounding reports episode-time seconds (baseStart 100)")
        d.remoteEnded(); await settle()
        XCTAssertEqual(ends(d).last, "c1:finished:true")
        XCTAssertEqual(loc.discarded, ["clip-0000000000c1"], "the cut file is discarded when the clip ends")
    }

    func test27_ARefusedClipFailsCleanlyAndAdvancesNeverPlayingTheRawEpisodeStart() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.refused("not in the window"))
        d.locator = loc
        _ = await d.play(speech("a"))
        d.enqueue(clipItem("c1", recordID: "clip-0000000000c1"))
        d.enqueue(speech("b"))
        await settle()
        d.soundBegan()
        d.documentEnded(id: "deck:a", anyPlayed: true)
        await settle(); await settle(); await settle()
        XCTAssertEqual(d.current?.id, "b")
        let failed = d.journal.lines.first { $0.type == "ended" && $0.item == "c1" }
        XCTAssertEqual(failed?.end, "failed")
        XCTAssertEqual(failed?.reason, "clip locate failed: not in the window")
        XCTAssertFalse(e.log.contains { $0.hasPrefix("remote:") }, "never plays the raw DAI stream: \(e.log)")
    }

    func test28_AnUnusableClipRecordFailsCleanlyAndNeverPlaysRemote() async {
        let (d, e) = makeDeck()
        var bad = DeckItem(id: "c1", kind: "audio"); bad.title = "Ep"; bad.url = "https://cdn.example/ep.mp3"; bad.start = 100; bad.end = 130; bad.clipRecord = "{not json"
        let playedBad = await d.play(bad)
        XCTAssertFalse(playedBad)
        let line = d.journal.lines.last { $0.type == "ended" && $0.item == "c1" }
        XCTAssertEqual(line?.end, "failed"); XCTAssertEqual(line?.reason, "clip fingerprint unusable")
        var noFp = clipItem("c2", recordID: "clip-0000000000c2")
        noFp.clipRecord = clipRecordJSON(id: "clip-0000000000c2", fingerprint: false)
        let playedNoFp = await d.play(noFp)
        XCTAssertFalse(playedNoFp)
        let line2 = d.journal.lines.last { $0.type == "ended" && $0.item == "c2" }
        XCTAssertEqual(line2?.end, "failed"); XCTAssertEqual(line2?.reason, "clip fingerprint unusable")
        XCTAssertFalse(e.log.contains { $0.hasPrefix("remote:") }, "never plays an unrelocatable clip: \(e.log)")
    }

    func test29_SkipOrWipeWhileLocatingIgnoresTheLateResultAndWipeClearsTheLocator() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 1, bytes: 10, clipEndInEpisode: 131)))
        d.locator = loc
        var release: CheckedContinuation<Void, Never>?
        loc.hold = { await withCheckedContinuation { release = $0 } }
        let playing = Task { @MainActor in await d.play(self.clipItem("c1", recordID: "clip-0000000000c1")) }
        await settle()
        XCTAssertEqual(loc.located, ["clip-0000000000c1"])
        await d.act("skip")
        release?.resume(); release = nil
        _ = await playing.value
        await settle()
        XCTAssertNil(d.current)
        XCTAssertFalse(e.log.contains { $0.hasPrefix("remote:") }, "a skipped clip is never started late: \(e.log)")
        XCTAssertEqual(loc.discarded, ["clip-0000000000c1"], "the late located file is discarded")

        let loc2 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c2.mp3"), seconds: 30, offsetSeconds: 1, bytes: 10, clipEndInEpisode: 131)))
        d.locator = loc2
        var release2: CheckedContinuation<Void, Never>?
        loc2.hold = { await withCheckedContinuation { release2 = $0 } }
        let playing2 = Task { @MainActor in await d.play(self.clipItem("c2", recordID: "clip-0000000000c2")) }
        await settle()
        XCTAssertEqual(loc2.located, ["clip-0000000000c2"])
        d.wipe()
        XCTAssertEqual(loc2.wiped, 1, "wipe clears the locator's files")
        release2?.resume(); release2 = nil
        _ = await playing2.value
        await settle()
        XCTAssertNil(d.current); XCTAssertTrue(d.held.isEmpty)
        XCTAssertFalse(e.log.contains { $0.hasPrefix("remote:") }, "a wiped deck never plays the old account's clip: \(e.log)")
    }

    func test30_KeepListeningOnALocatedClipDoesNotInterruptAndContinuesTheEpisodeAtTheMeasuredEnd() async {
        let (d, e) = makeDeck()
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: -60, bytes: 1000, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d.locator = loc
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1"))
        XCTAssertEqual(e.log.filter { $0.hasPrefix("remote:") }.count, 1)
        e.log = []
        await d.act("clearEnd")
        XCTAssertTrue(e.log.isEmpty, "Keep listening never restarts or interrupts the local clip: \(e.log)")
        d.remoteEnded(); await settle(); await settle()
        XCTAssertTrue(e.log.contains("remote:redirected.mp3:342.5:-1.0"), "continues on the resolved URL at clipEndInEpisode with no end: \(e.log)")
        XCTAssertEqual(d.current?.id, "c1", "the entry continues on air through the episode")
        XCTAssertTrue(loc.discarded.contains("clip-0000000000c1"), "the local clip file is discarded after handoff")

        // A located clip with no resolved URL falls back to the record's audio URL; a plain stream keeps clearRemoteEnd unchanged.
        let (d2, e2) = makeDeck()
        let loc2 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c2.mp3"), seconds: 30, offsetSeconds: 0, bytes: 1000, resolvedURL: nil, clipEndInEpisode: 130)))
        d2.locator = loc2
        _ = await d2.play(clipItem("c2", recordID: "clip-0000000000c2"))
        await d2.act("clearEnd")
        d2.remoteEnded(); await settle(); await settle()
        XCTAssertTrue(e2.log.contains("remote:ep.mp3:130.0:-1.0"), "falls back to the record's audio_url: \(e2.log)")
        let (d3, e3) = makeDeck()
        var plain = DeckItem(id: "plain", kind: "audio"); plain.url = "https://cdn.example/ep.mp3"; plain.start = 10; plain.end = 40
        _ = await d3.play(plain)
        await d3.act("clearEnd")
        XCTAssertTrue(e3.log.contains("clearEnd"), "a non-located stream still clears the remote end in place")
    }

    func test31_RemotePreviousOnALocatedClipSeeksToZeroNotTheEpisodeStart() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d.locator = loc
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130))
        e.elapsed = 22
        d.remotePrevious()
        XCTAssertTrue(e.log.contains("seekTo:0.0"), "the local cut clip restarts at 0: \(e.log)")
        XCTAssertFalse(e.log.contains("seekTo:100.0"), "never seeks to the episode's start in the local cut file")
    }

    func test32_ALocatedClipReportsEpisodeTimeAndDurationAndResumesAtItsPlace() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d.locator = loc
        var item = clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130)
        item.seconds = 112
        _ = await d.play(item)
        XCTAssertTrue(e.log.contains("remote:clip-clip-0000000000c1.mp3:12.0:-1.0"), "resume mapped from episode time into the cut file: \(e.log)")
        XCTAssertEqual(d.journal.lines.first { $0.type == "sounding" && $0.item == "c1" }?.seconds, 112)
        e.elapsed = 12.5
        let snap = d.snapshot()
        XCTAssertEqual(snap.seconds, 112.5, accuracy: 0.001)
        XCTAssertEqual(snap.duration, 900, accuracy: 0.001, "the episode's own file length")
        let ck = d.clock()
        XCTAssertEqual(ck.seconds, 112.5, accuracy: 0.001)
        XCTAssertEqual(ck.duration, 900, accuracy: 0.001)
        d.remoteEnded(); await settle()
        let end = d.journal.lines.last { $0.type == "ended" && $0.item == "c1" }
        XCTAssertEqual(end?.seconds ?? 0, 112.5, accuracy: 0.001, "settle sees episode-time position")

        let (d2, e2) = makeDeck()
        let loc2 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c2.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d2.locator = loc2
        var late = clipItem("c2", recordID: "clip-0000000000c2", start: 100, end: 130)
        late.seconds = 200
        _ = await d2.play(late)
        XCTAssertTrue(e2.log.contains("remote:clip-clip-0000000000c2.mp3:29.5:-1.0"), "resume never seeks past the cut file's end: \(e2.log)")
    }

    func test33_PlayStopsTheOldEngineBeforeASlowLocateAndIgnoresItsLateEnd() async {
        let (d, e) = makeDeck()
        var old = DeckItem(id: "old", kind: "audio"); old.url = "https://cdn.example/old.mp3"
        _ = await d.play(old)
        e.log = []
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d.locator = loc
        var release: CheckedContinuation<Void, Never>?
        loc.hold = { await withCheckedContinuation { release = $0 } }
        let playing = Task { @MainActor in await d.play(self.clipItem("c1", recordID: "clip-0000000000c1")) }
        await settle()
        XCTAssertEqual(loc.located, ["clip-0000000000c1"])
        XCTAssertTrue(e.log.contains("stopRemote"), "the old audio is stopped before the locate await: \(e.log)")
        XCTAssertLessThan(e.log.firstIndex(of: "stopRemote") ?? Int.max, e.log.firstIndex { $0.hasPrefix("remote:") } ?? Int.max)
        d.remoteEnded()      // the old track's end arrives late while the clip is still being located
        XCTAssertEqual(d.current?.id, "c1")
        XCTAssertFalse(d.journal.lines.contains { $0.type == "ended" && $0.item == "c1" }, "a late end during the locate never completes the clip")
        release?.resume(); release = nil
        _ = await playing.value
        await settle()
        XCTAssertEqual(d.journal.lines.filter { $0.type == "ended" && $0.item == "c1" }.count, 0)
        XCTAssertEqual(d.current?.id, "c1")
        XCTAssertTrue(e.log.contains("remote:clip-clip-0000000000c1.mp3:0.0:-1.0"))
    }

    func test34_KeepListeningFallsBackToTheClipAudioURLAndPreviousSeeksToTheRelocatedStart() async {
        let (d, e) = makeDeck()
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d.locator = loc
        e.failRemoteLastPath = ["redirected.mp3"]
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130))
        await d.act("clearEnd")
        e.log = []
        d.remoteEnded(); await settle(); await settle()
        XCTAssertEqual(e.log.filter { $0.hasPrefix("remote:") }, ["remote:redirected.mp3:342.5:-1.0", "remote:ep.mp3:342.5:-1.0"], "one fallback to the record's own audio URL: \(e.log)")
        e.log = []
        await d.act("seekStart")
        XCTAssertEqual(e.log.last, "seekTo:40.0")
        e.log = []
        d.remotePrevious()
        XCTAssertTrue(e.log.contains("seekTo:40.0"), "previous returns to the relocated clip start (baseStart 100 plus offset -60): \(e.log)")
        XCTAssertFalse(e.log.contains("seekTo:0.0")); XCTAssertFalse(e.log.contains("seekTo:100.0"))
    }

    func test35_WipeCancelsAPrefetchAndNothingPlaysLate() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        loc.respectCancellation = true
        d.locator = loc
        _ = await d.play(speech("a"))
        var release: CheckedContinuation<Void, Never>?
        loc.hold = { await withCheckedContinuation { release = $0 } }
        d.enqueue(clipItem("c1", recordID: "clip-0000000000c1"))
        await settle()
        XCTAssertEqual(loc.located, ["clip-0000000000c1"])
        d.wipe()
        XCTAssertEqual(loc.wiped, 1)
        release?.resume(); release = nil
        await settle()
        XCTAssertEqual(loc.cancelled, ["clip-0000000000c1"], "the prefetch task is cancelled before writing")
        XCTAssertFalse(e.log.contains { $0.hasPrefix("remote:") }, "nothing plays for the old account: \(e.log)")
        XCTAssertNil(d.current)
    }

    func test36_ClearEndClearsCurrentClipRecordSoARetryNeverRelocatesTheClip() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d.locator = loc
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1"))
        XCTAssertFalse(d.current?.clipRecord.isEmpty ?? true)
        await d.act("clearEnd")
        XCTAssertEqual(d.current?.clipRecord, "", "keep listening clears the record so a heldSession retry calls begin as a plain continuation")
        e.elapsed = 10
        d.remotePrevious()
        XCTAssertTrue(e.log.contains("seekTo:0.0"), "the active located clip still rewinds to its own start: \(e.log)")
        d.remoteEnded(); await settle(); await settle()
        XCTAssertTrue(e.log.contains("remote:ep.mp3:130.0:-1.0"), "keep listening still hands off to the episode: \(e.log)")
    }

    func test37_AStaleBeginExitingDoesNotClearTheActiveStartingGeneration() async {
        let (d, e) = makeDeck()
        var release1: CheckedContinuation<Void, Never>?
        var release2: CheckedContinuation<Void, Never>?
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        loc.holds = [
            "clip-0000000000c1": { await withCheckedContinuation { release1 = $0 } },
            "clip-0000000000c2": { await withCheckedContinuation { release2 = $0 } },
        ]
        d.locator = loc
        let first = Task { @MainActor in await d.play(self.clipItem("c1", recordID: "clip-0000000000c1")) }
        await settle()
        XCTAssertEqual(loc.located, ["clip-0000000000c1"])
        let second = Task { @MainActor in await d.play(self.clipItem("c2", recordID: "clip-0000000000c2")) }
        await settle()
        XCTAssertEqual(loc.located, ["clip-0000000000c1", "clip-0000000000c2"])
        XCTAssertNotNil(release1); XCTAssertNotNil(release2)
        XCTAssertEqual(d.current?.id, "c2")
        release1?.resume(); release1 = nil          // the superseded c1 locate returns and its begin exits
        _ = await first.value
        await settle()
        XCTAssertEqual(d.current?.id, "c2")
        XCTAssertFalse(e.log.contains { $0.hasPrefix("remote:") }, "the superseded c1 never starts: \(e.log)")
        d.remoteEnded()               // ignored while c2 is still locating: startingGeneration must still be c2's
        XCTAssertFalse(d.journal.lines.contains { $0.type == "ended" && $0.item == "c2" }, "the stale begin never cleared c2's starting generation")
        release2?.resume(); release2 = nil
        _ = await second.value
        await settle()
        XCTAssertEqual(d.current?.id, "c2")
        XCTAssertEqual(e.log.filter { $0.hasPrefix("remote:") }, ["remote:clip-clip-0000000000c1.mp3:0.0:-1.0"], "c2 plays the located file once located: \(e.log)")
    }

    func test38_RemoteEndWhilePlayRemoteIsStartingIsNotDropped() async {
        let (d, e) = makeDeck()
        var release: CheckedContinuation<Void, Never>?
        e.holdRemote = { await withCheckedContinuation { release = $0 } }
        var plain = DeckItem(id: "p", kind: "audio"); plain.url = "https://cdn.example/ep.mp3"
        let playing = Task { @MainActor in await d.play(plain) }
        await settle()
        d.remoteEnded()               // ultra-short audio ends before playRemote returns
        await settle()
        XCTAssertEqual(ends(d).last, "p:finished:true", "an end during playRemote is this item's own")
        release?.resume(); release = nil
        _ = await playing.value
        await settle()
        XCTAssertNil(d.current)
    }

    // 39
    func test39_PendingKeepWhileLocatingAClipStillHandsOffToTheEpisode() async {
        let (d, e) = makeDeck()
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d.locator = loc
        var release: CheckedContinuation<Void, Never>?
        loc.hold = { await withCheckedContinuation { release = $0 } }
        let playing = Task { @MainActor in await d.play(self.clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130)) }
        await settle()
        XCTAssertEqual(loc.located, ["clip-0000000000c1"])
        await d.act("clearEnd")
        XCTAssertFalse(d.current?.clipRecord.isEmpty ?? true, "session retry still needs the fingerprint")
        release?.resume(); release = nil
        _ = await playing.value
        await settle()
        XCTAssertEqual(d.current?.id, "c1")
        e.log = []
        d.remoteEnded(); await settle(); await settle()
        XCTAssertEqual(e.log.filter { $0.hasPrefix("remote:") }, ["remote:redirected.mp3:342.5:-1.0"],
                       "pending Keep survives locate and hands off at the measured clip end: \(e.log)")
    }

    // 40
    func test40_PendingPauseWhileLocatingAClipStartsItPausedAndResumes() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d.locator = loc
        var release: CheckedContinuation<Void, Never>?
        loc.hold = { await withCheckedContinuation { release = $0 } }
        let playing = Task { @MainActor in await d.play(self.clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130)) }
        await settle()
        await d.act("pause")
        XCTAssertEqual(d.why, .pausedListener)
        release?.resume(); release = nil
        _ = await playing.value
        await settle()
        XCTAssertEqual(d.current?.id, "c1")
        XCTAssertTrue(e.log.contains("startPaused"))
        XCTAssertFalse(d.journal.lines.contains { $0.type == "sounding" })
        XCTAssertEqual(d.why, .pausedListener, "pause during locate is not overwritten by the cut start")
        guard let remoteIndex = e.log.firstIndex(where: { $0.hasPrefix("remote:") }),
              let lastPause = e.log.lastIndex(of: "pauseRemote") else {
            return XCTFail("missing remote start or pause: \(e.log)")
        }
        XCTAssertGreaterThan(lastPause, remoteIndex, "the located clip is paused after it is handed to the engine: \(e.log)")
        await d.act("resume")
        XCTAssertEqual(d.why, .playing)
        e.rendersSound = true
        _ = d.snapshot()
        XCTAssertEqual(d.journal.lines.filter { $0.type == "sounding" }.count, 1)
        XCTAssertTrue(e.log.contains("resumeRemote"), "resume plays the loaded cut: \(e.log)")
    }

    // 41
    func test41_PendingSeekToAndByWhileLocatingAClipMapIntoTheCutFile() async {
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 130)))
        d.locator = loc
        var release: CheckedContinuation<Void, Never>?
        loc.hold = { await withCheckedContinuation { release = $0 } }
        let playing = Task { @MainActor in await d.play(self.clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130)) }
        await settle()
        await d.act("seekTo", value: 112)
        release?.resume(); release = nil
        _ = await playing.value
        await settle()
        XCTAssertTrue(e.log.contains("remote:clip-clip-0000000000c1.mp3:12.0:-1.0"),
                      "pending seekTo maps episode 112 to cut file 12: \(e.log)")
        let sounding = d.journal.lines.first { $0.type == "sounding" && $0.item == "c1" }
        XCTAssertEqual(sounding?.seconds ?? 0, 112, accuracy: 0.001)

        let (d2, e2) = makeDeck()
        let loc2 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c2.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 130)))
        d2.locator = loc2
        var release2: CheckedContinuation<Void, Never>?
        loc2.hold = { await withCheckedContinuation { release2 = $0 } }
        let playing2 = Task { @MainActor in await d2.play(self.clipItem("c2", recordID: "clip-0000000000c2", start: 100, end: 130)) }
        await settle()
        await d2.act("seekBy", value: 5)
        release2?.resume(); release2 = nil
        _ = await playing2.value
        await settle()
        XCTAssertTrue(e2.log.contains("remote:clip-clip-0000000000c2.mp3:5.0:-1.0"),
                      "pending seekBy maps +5 from the clip start into the cut file: \(e2.log)")
    }

    // 42
    func test42_PendingPreviousWhileLocatingReturnsToTheCutStartNotTheResumePosition() async {
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d.locator = loc
        var release: CheckedContinuation<Void, Never>?
        loc.hold = { await withCheckedContinuation { release = $0 } }
        var item = clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130)
        item.seconds = 112
        let playing = Task { @MainActor in await d.play(item) }
        await settle()
        d.remotePrevious()
        release?.resume(); release = nil
        _ = await playing.value
        await settle()
        XCTAssertTrue(e.log.contains("remote:clip-clip-0000000000c1.mp3:0.0:-1.0"),
                      "Previous while locating starts the cut at 0, not the resume position 12: \(e.log)")

        let (d2, e2) = makeDeck()
        let loc2 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c2.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d2.locator = loc2
        var release2: CheckedContinuation<Void, Never>?
        loc2.hold = { await withCheckedContinuation { release2 = $0 } }
        var item2 = clipItem("c2", recordID: "clip-0000000000c2", start: 100, end: 130)
        item2.seconds = 112
        let playing2 = Task { @MainActor in await d2.play(item2) }
        await settle()
        await d2.act("seekStart")
        release2?.resume(); release2 = nil
        _ = await playing2.value
        await settle()
        XCTAssertTrue(e2.log.contains("remote:clip-clip-0000000000c2.mp3:0.0:-1.0"),
                      "seekStart while locating also starts the cut at 0: \(e2.log)")
    }

    // 43
    func test43_PauseDuringTheAsyncKeepListeningHandoffSurvivesReadySeekAndUnconditionalPlay() async {
        let (d, e) = makeDeck()
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d.locator = loc
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130))
        await d.act("clearEnd")
        e.log = []
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        e.holdRemote = {
            if !entered { entered = true; await withCheckedContinuation { release = $0 } }
        }
        d.remoteEnded(); await settle()
        XCTAssertTrue(entered, "handoff playRemote started")
        await d.act("pause")
        XCTAssertEqual(d.why, .pausedListener)
        release?.resume(); release = nil
        await settle(); await settle()
        XCTAssertEqual(d.current?.id, "c1")
        XCTAssertEqual(d.why, .pausedListener, "pause during handoff is not overwritten by the start")
        XCTAssertEqual(e.log.filter { $0.hasPrefix("remote:") }, ["remote:redirected.mp3:342.5:-1.0"])
        guard let remoteIndex = e.log.firstIndex(where: { $0.hasPrefix("remote:") }),
              let lastPause = e.log.lastIndex(of: "pauseRemote") else {
            return XCTFail("missing remote start or pause: \(e.log)")
        }
        XCTAssertGreaterThan(lastPause, remoteIndex, "the handoff player is paused after it starts: \(e.log)")
    }

    // 44
    func test44_SeekAndPreviousDuringTheAsyncKeepListeningHandoffWinOverTheInitialStart() async {
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        let (d, e) = makeDeck()
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d.locator = loc
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130))
        await d.act("clearEnd")
        e.log = []
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        e.holdRemote = {
            if !entered { entered = true; await withCheckedContinuation { release = $0 } }
        }
        d.remoteEnded(); await settle()
        XCTAssertTrue(entered)
        await d.act("seekTo", value: 400)
        release?.resume(); release = nil
        await settle(); await settle()
        let remote = e.log.firstIndex(where: { $0.hasPrefix("remote:") }) ?? Int.max
        let sought = e.log.lastIndex(of: "seekTo:400.0") ?? Int.min
        XCTAssertGreaterThan(sought, remote, "the latest seek is applied after the handoff player is ready: \(e.log)")

        let (d2, e2) = makeDeck()
        let loc2 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c2.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d2.locator = loc2
        _ = await d2.play(clipItem("c2", recordID: "clip-0000000000c2", start: 100, end: 130))
        await d2.act("clearEnd")
        e2.log = []
        var entered2 = false
        var release2: CheckedContinuation<Void, Never>?
        e2.holdRemote = {
            if !entered2 { entered2 = true; await withCheckedContinuation { release2 = $0 } }
        }
        d2.remoteEnded(); await settle()
        XCTAssertTrue(entered2)
        d2.remotePrevious()
        release2?.resume(); release2 = nil
        await settle(); await settle()
        let remote2 = e2.log.firstIndex(where: { $0.hasPrefix("remote:") }) ?? Int.max
        let sought2 = e2.log.lastIndex(of: "seekTo:40.0") ?? Int.min
        XCTAssertGreaterThan(sought2, remote2, "Previous returns to the measured excerpt start after handoff starts: \(e2.log)")
        XCTAssertFalse(e2.log.contains("seekTo:0.0")); XCTAssertFalse(e2.log.contains("seekTo:100.0"))
    }

    // 45
    func test45_KeepListeningFallbackStartsAtTheLatestSeekAndPreviousIntent() async {
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        let (d, e) = makeDeck()
        e.failRemoteLastPath = ["redirected.mp3"]
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d.locator = loc
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130))
        await d.act("clearEnd")
        e.log = []
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        e.holdRemote = {
            if !entered { entered = true; await withCheckedContinuation { release = $0 } }
        }
        d.remoteEnded(); await settle()
        XCTAssertTrue(entered)
        await d.act("seekTo", value: 400)
        release?.resume(); release = nil
        await settle(); await settle()
        XCTAssertEqual(e.log.filter { $0.hasPrefix("remote:") }, ["remote:redirected.mp3:342.5:-1.0", "remote:ep.mp3:400.0:-1.0"],
                       "fallback starts at the latest seek, not the original handoff start: \(e.log)")

        let (d2, e2) = makeDeck()
        e2.failRemoteLastPath = ["redirected.mp3"]
        let loc2 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c2.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d2.locator = loc2
        _ = await d2.play(clipItem("c2", recordID: "clip-0000000000c2", start: 100, end: 130))
        await d2.act("clearEnd")
        e2.log = []
        var entered2 = false
        var release2: CheckedContinuation<Void, Never>?
        e2.holdRemote = {
            if !entered2 { entered2 = true; await withCheckedContinuation { release2 = $0 } }
        }
        d2.remoteEnded(); await settle()
        XCTAssertTrue(entered2)
        d2.remotePrevious()
        release2?.resume(); release2 = nil
        await settle(); await settle()
        XCTAssertEqual(e2.log.filter { $0.hasPrefix("remote:") }, ["remote:redirected.mp3:342.5:-1.0", "remote:ep.mp3:40.0:-1.0"],
                       "fallback starts at the measured excerpt start after Previous: \(e2.log)")
    }

    // 46
    func test46_PauseDuringTheFirstHandoffAttemptSurvivesTheFallbackURL() async {
        let (d, e) = makeDeck()
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        e.failRemoteLastPath = ["redirected.mp3"]
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d.locator = loc
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130))
        await d.act("clearEnd")
        e.log = []
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        e.holdRemote = {
            if !entered { entered = true; await withCheckedContinuation { release = $0 } }
        }
        d.remoteEnded(); await settle()
        XCTAssertTrue(entered)
        await d.act("pause")
        release?.resume(); release = nil
        await settle(); await settle()
        XCTAssertEqual(d.why, .pausedListener)
        let lastRemote = e.log.lastIndex(where: { $0.hasPrefix("remote:") }) ?? Int.min
        let lastPause = e.log.lastIndex(of: "pauseRemote") ?? Int.min
        XCTAssertGreaterThan(lastPause, lastRemote, "the fallback player is paused after it starts: \(e.log)")
        XCTAssertEqual(e.log.filter { $0.hasPrefix("remote:") }.last, "remote:ep.mp3:342.5:-1.0")
    }

    // 47
    func test47_StopOrReplacementDuringTheAsyncHandoffNeverStartsTheStaleFallback() async {
        let resolved = URL(string: "https://cdn.example/redirected.mp3")!
        let (d, e) = makeDeck()
        e.failRemoteLastPath = ["redirected.mp3"]
        let loc = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c1.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d.locator = loc
        _ = await d.play(clipItem("c1", recordID: "clip-0000000000c1", start: 100, end: 130))
        await d.act("clearEnd")
        e.log = []
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        e.holdRemote = {
            if !entered { entered = true; await withCheckedContinuation { release = $0 } }
        }
        d.remoteEnded(); await settle()
        XCTAssertTrue(entered)
        await d.act("stop")
        XCTAssertNil(d.current); XCTAssertEqual(d.why, .stopped)
        release?.resume(); release = nil
        await settle(); await settle()
        XCTAssertFalse(e.log.contains { $0.hasPrefix("remote:ep.mp3") }, "a stopped handoff never starts the fallback: \(e.log)")

        let (d2, e2) = makeDeck()
        e2.failRemoteLastPath = ["redirected.mp3"]
        let loc2 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c2.mp3"), seconds: 30, offsetSeconds: -60, bytes: 100, resolvedURL: resolved, clipEndInEpisode: 342.5)))
        d2.locator = loc2
        _ = await d2.play(clipItem("c2", recordID: "clip-0000000000c2", start: 100, end: 130))
        await d2.act("clearEnd")
        e2.log = []
        var entered2 = false
        var release2: CheckedContinuation<Void, Never>?
        e2.holdRemote = {
            if !entered2 { entered2 = true; await withCheckedContinuation { release2 = $0 } }
        }
        d2.remoteEnded(); await settle()
        XCTAssertTrue(entered2)
        var other = DeckItem(id: "other", kind: "audio"); other.url = "https://cdn.example/other.mp3"; other.start = 5; other.end = 10
        _ = await d2.play(other)
        XCTAssertEqual(d2.current?.id, "other")
        release2?.resume(); release2 = nil
        await settle(); await settle()
        XCTAssertEqual(d2.current?.id, "other")
        XCTAssertFalse(e2.log.contains("remote:ep.mp3:342.5:-1.0"), "a replaced handoff never starts the stale fallback over the new item: \(e2.log)")

        // Pending Keep, pause and seek on a locating clip never leak into its replacement.
        let (d3, e3) = makeDeck()
        let loc3 = DeckFakeClipLocator(.located(LocatedClip(file: URL(fileURLWithPath: "/tmp/clip-clip-0000000000c3.mp3"), seconds: 30, offsetSeconds: 0, bytes: 100, clipEndInEpisode: 130)))
        d3.locator = loc3
        var release3: CheckedContinuation<Void, Never>?
        loc3.hold = { await withCheckedContinuation { release3 = $0 } }
        let playing3 = Task { @MainActor in await d3.play(self.clipItem("c3", recordID: "clip-0000000000c3", start: 100, end: 130)) }
        await settle()
        await d3.act("clearEnd")
        await d3.act("seekTo", value: 112)
        await d3.act("pause")
        var next = DeckItem(id: "next", kind: "audio"); next.url = "https://cdn.example/next.mp3"; next.start = 5; next.end = 10
        _ = await d3.play(next)
        XCTAssertEqual(d3.current?.id, "next")
        XCTAssertEqual(d3.why, .playing, "a new item does not inherit the old item's pause")
        XCTAssertTrue(e3.log.contains("remote:next.mp3:5.0:10.0"), "a new item starts at its own start and end: \(e3.log)")
        release3?.resume(); release3 = nil
        _ = await playing3.value
        await settle()
        XCTAssertEqual(d3.current?.id, "next", "the stale locate never replaces the new item")
        XCTAssertFalse(e3.log.contains { $0.hasPrefix("remote:clip-clip-0000000000c3") }, "the stale located clip never starts: \(e3.log)")
    }

    func clipRecordJSON(id: String, start: Double = 100, end: Double = 130, fingerprint: Bool = true) -> String {
        var row: [String: Any] = ["clip_id": id, "show": "Show", "episode_title": "Ep", "episode_guid": "g", "feed_url": "https://feed.example/x.xml",
                                  "audio_url": "https://cdn.example/ep.mp3", "duration_seconds": 900, "start": start, "end": end, "quote": "q", "support": 0.9,
                                  "story": ["route": "/a", "version": 1, "title": "S"]]
        if fingerprint {
            let packed = ClipFingerprint.pack([UInt8](repeating: 8, count: ClipFingerprintRecord.frames * ClipFingerprint.bands))!
            let b64 = Data(packed).base64EncodedString()
            row["fingerprint"] = ["version": 1, "head": b64, "tail": b64, "head_at": start, "tail_at": end - 12, "start": start, "end": end,
                                  "file_bytes": 1_000_000, "file_seconds": 900, "first_frame_offset": 44, "bitrate_kbps": 128, "seekable_by_bitrate": true]
        }
        return String(data: try! JSONSerialization.data(withJSONObject: row), encoding: .utf8)!
    }

    func clipItem(_ id: String, recordID: String, start: Double = 100, end: Double = 130) -> DeckItem {
        var i = DeckItem(id: id, kind: "audio")
        i.title = "Ep"; i.show = "Show"; i.url = "https://cdn.example/ep.mp3"; i.start = start; i.end = end
        i.clipRecord = clipRecordJSON(id: recordID, start: start, end: end)
        return i
    }

    func settle() async { for _ in 0..<5 { await Task.yield() }; try? await Task.sleep(nanoseconds: 30_000_000) }

    // 1
    func test01_NumbersNeverFallOrRepeat() {
        let f = tmp(); defer { try? FileManager.default.removeItem(at: f) }
        let j = DeckJournal(storage: f)
        j.append("started", item: "a"); j.append("ended", item: "a", end: "skipped"); j.ack(through: 2)
        XCTAssertEqual(j.lines.count, 0); XCTAssertEqual(j.seq, 2); XCTAssertEqual(j.acked, 2)
        let j2 = DeckJournal(storage: f)
        XCTAssertEqual(j2.seq, 2); XCTAssertEqual(j2.append("started", item: "b").seq, 3)
        j2.ack(through: 1); XCTAssertEqual(j2.acked, 2, "an acknowledgement never goes back")
        XCTAssertEqual(DeckJournal(storage: f).lines.map(\.seq), [3])
    }

    // 2
    func test02_AnItemLeftOpenByAKillIsClosedAsFailedOnce() {
        let j = DeckJournal()
        j.append("started", item: "a"); j.append("sounding", item: "a", block: 2, seconds: 8, rendered: true)
        let l = j.closeOpenAtBoot()
        XCTAssertEqual(l?.end, "failed"); XCTAssertEqual(l?.reason, "interrupted by a restart"); XCTAssertEqual(l?.rendered, true); XCTAssertEqual(l?.block, 2)
        XCTAssertNil(j.closeOpenAtBoot(), "closed once")
        XCTAssertNil(DeckJournal().closeOpenAtBoot())
    }

    // 3
    func test03_HeardNeedsSound() {
        let (d, _) = makeDeck()
        d.began(id: "a"); d.soundBegan(); d.ended(.finished)
        d.began(id: "b"); d.ended(.finished)                         // finished, no sound ever
        XCTAssertEqual(ends(d), ["a:finished:true", "b:failed:false"])
        d.began(id: "c"); d.ended(.finished, played: true)           // the host says a block made sound
        XCTAssertEqual(ends(d).last, "c:finished:true")
        XCTAssertEqual(d.journal.lines.filter { $0.type == "sounding" }.count, 1)
    }
    func test03_TheSwiftReadingAgreesWithTheSharedFixtures() throws {
        let dir = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().appendingPathComponent("fixtures/deck")
        let files = try FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil).filter { $0.pathExtension == "json" }
        XCTAssertGreaterThanOrEqual(files.count, 10)
        for f in files {
            let o = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(contentsOf: f)) as? [String: Any])
            let lines = try JSONDecoder().decode([DeckLine].self, from: JSONSerialization.data(withJSONObject: o["journal"] as Any))
            let ops = try XCTUnwrap(o["ops"] as? [[String: Any]])
            for l in lines {
                guard let end = l.airedEnd else { continue }
                // the op the fixture carries for this line: the one whose op_id starts with its number
                guard let op = ops.first(where: { ($0["op_id"] as? String)?.hasPrefix("j\(l.seq).") == true }) else {
                    XCTAssertFalse((o["anomalies"] as? [String] ?? []).isEmpty, "\(f.lastPathComponent) line \(l.seq) has no op and no anomaly")
                    continue          // an anomaly stopped the build before this line
                }
                let ended = try XCTUnwrap(op["ended"] as? [String: Any])
                XCTAssertEqual(op["state"] as? String, end.state.rawValue, f.lastPathComponent)
                XCTAssertEqual(ended["outcome"] as? String, end.outcome.rawValue, f.lastPathComponent)
                XCTAssertEqual(ended["last_block"] as? Int, end.lastBlock, f.lastPathComponent)
                XCTAssertEqual((op["position_seconds"] as? Double) ?? 0, end.seconds, accuracy: 0.001, f.lastPathComponent)
                XCTAssertEqual(op["reason"] as? String, end.reason, f.lastPathComponent)
            }
        }
    }

    // 4
    // The place in the deck's state (docs/design/sentence-follow-in-shared-code-2026-11-28.md): the engine's, only while it is for the item on air; the engine is handed the text exactly as the deck received it.
    func test04b_ThePlaceIsTheEnginesForTheItemOnAirAndNothingElse() async {
        let (d, e) = makeDeck()
        _ = await d.play(speech("a"))
        XCTAssertEqual(e.sources, ["One.\n\nTwo."], "the source is the item's paragraphs string as received")
        e.place = DeckPlace(entry: "a", digest: DeckDigest.of("One.\n\nTwo."), start: 0, length: 4, seconds: 1, total: 2)
        XCTAssertEqual(d.snapshot().place, e.place)
        e.place = DeckPlace(entry: "other", digest: "x", start: 0, length: 4, seconds: 1, total: 2)
        XCTAssertEqual(d.snapshot().place, DeckPlace(), "a place for another entry is no place")
        d.wipe()
        XCTAssertEqual(d.snapshot().place, DeckPlace())
    }

    func test04_PlayCutsWhatIsPlayingAndALateEndClosesNothing() async {
        let (d, e) = makeDeck()
        _ = await d.play(speech("a")); d.soundBegan()
        _ = await d.play(speech("b"))
        XCTAssertEqual(ends(d), ["a:replaced:true"]); XCTAssertEqual(d.current?.id, "b")
        XCTAssertEqual(e.speaks, ["speak:a", "speak:b"])
        d.documentEnded(id: "deck:a", anyPlayed: true)               // the cut item's end arrives late
        XCTAssertEqual(d.current?.id, "b"); XCTAssertEqual(ends(d).count, 1)
    }

    // 5
    func test05_HeldItemsPlayOnUpToTheSheetsBoundAndInOrder() async {
        let (d, e) = makeDeck()
        _ = await d.play(speech("a"))
        d.enqueue(speech("b")); d.enqueue(speech("c")); d.enqueue(speech("d")); d.enqueue(speech("e"))
        XCTAssertEqual(d.snapshot().held, ["b", "c", "d", "e"], "every ready entry is held")
        for n in 0..<(Deck.heldMax + 5) { d.enqueue(speech("m\(n)")) }
        XCTAssertEqual(d.snapshot().held.count, Deck.heldMax, "one past the sheet's bound is refused")
        d.trim(keeping: 0); d.enqueue(speech("b")); d.enqueue(speech("c"))
        d.enqueue(speech("x"), at: 1)
        XCTAssertEqual(d.snapshot().held, ["b", "x"], "the held items from the place on are dropped first")
        d.enqueue(speech("b"))
        XCTAssertEqual(d.snapshot().held, ["x", "b"], "an id once")
        d.trim(keeping: 1); XCTAssertEqual(d.snapshot().held, ["x"])
        d.soundBegan(); d.documentEnded(id: "deck:a", anyPlayed: true); await settle()
        XCTAssertEqual(d.current?.id, "x"); XCTAssertEqual(e.speaks.last, "speak:x")
        XCTAssertEqual(ends(d), ["a:finished:true"])
    }

    // the lock screen acts on the deck at once; the journal says so first, with where the item was
    func test23_TheLockScreensNextSkipsAndPlaysOnAtOnceAndIsJournalledFirstWithThePlace() async {
        let (d, e) = makeDeck()
        _ = await d.play(speech("a")); d.enqueue(speech("b")); d.enqueue(speech("c"))
        e.report = (block: 3, final: 5, seconds: 11)
        await d.remoteNext(); await settle()
        XCTAssertEqual(d.current?.id, "b"); XCTAssertEqual(e.speaks.last, "speak:b"); XCTAssertEqual(d.snapshot().held, ["c"])
        let l = d.journal.lines.filter { $0.type == "remote" || $0.type == "ended" }
        XCTAssertEqual(l.first?.type, "remote"); XCTAssertEqual(l.first?.command, "next"); XCTAssertEqual(l.first?.item, "a")
        XCTAssertEqual(l.first?.block, 3); XCTAssertEqual(l.first?.seconds, 11)
        XCTAssertEqual(l.last?.end, "skipped")
    }
    func testSystemPauseWhileStartingDoesNotBecomeAListenerTap() async {
        let (d, e) = makeDeck()
        var release: CheckedContinuation<Void, Never>?
        e.holdRemote = { await withCheckedContinuation { release = $0 } }
        var a = DeckItem(id: "au", kind: "audio")
        a.url = "https://x/a.mp3"
        let playing = Task { @MainActor in await d.play(a) }
        await settle()
        e.log = []
        d.systemPaused()
        release?.resume()
        _ = await playing.value
        XCTAssertTrue(e.log.contains("systemPause"))
        XCTAssertFalse(e.log.contains("pauseRemote"))
        XCTAssertEqual(d.why, .pausedSystem)
    }

    func testSessionRefusalLeavesRemotePausedAndRetryable() async {
        let (d, e) = makeDeck()
        var a = DeckItem(id: "au", kind: "audio")
        a.url = "https://x/a.mp3"
        _ = await d.play(a)
        d.systemPaused()
        e.refuseResume = true
        await d.resumed()
        XCTAssertEqual(d.why, .pausedSystem)
        e.refuseResume = false
        await d.resumed()
        XCTAssertEqual(d.why, .playing)
    }

    func testRouteLossAndEngineLossCancelDeferredRemoteResume() async {
        for route in [true, false] {
            let (d, e) = makeDeck()
            var a = DeckItem(id: "au", kind: "audio")
            a.url = "https://x/a.mp3"
            _ = await d.play(a)
            e.log = []
            if route { d.systemPaused(routeLost: true) } else { d.engineLost() }
            XCTAssertTrue(e.log.contains("systemPause"))
        }
    }

    func test24_TheLockScreensPreviousRestartsAudioAndAnEntryThatHasGoneOnAndLeavesAJustBegunOneToSharedCode() async {
        let (d, e) = makeDeck()
        var a = DeckItem(id: "au", kind: "audio"); a.url = "https://x/a.mp3"; a.start = 12
        _ = await d.play(a); e.elapsed = 40
        d.remotePrevious(); XCTAssertTrue(e.log.contains("seekTo:12.0"), "audio goes back to where it began")
        _ = await d.play(speech("s")); e.report = (block: 2, final: 5, seconds: 9)
        d.remotePrevious(); XCTAssertEqual(e.log.filter { $0 == "restart" }.count, 1)
        _ = await d.play(speech("t")); e.report = (block: 0, final: 5, seconds: 1)
        d.remotePrevious(); XCTAssertEqual(e.log.filter { $0 == "restart" }.count, 1, "an entry just begun: the entry before it is shared code's")
        XCTAssertEqual(d.journal.lines.filter { $0.command == "previous" }.count, 3)
    }
    func test25_ARunDryListHasALineAndAudioAndHeardSpeechJournalSounding() async {
        let (d, e) = makeDeck()
        _ = await d.play(speech("a")); e.rendersSound = true
        _ = d.snapshot(); _ = d.snapshot()
        XCTAssertEqual(d.journal.lines.filter { $0.type == "sounding" }.count, 1, "written once, when the engine renders")
        d.documentEnded(id: "deck:a", anyPlayed: true); await settle()
        XCTAssertTrue(d.journal.lines.contains { $0.command == "held-dry" }, "nothing held to play on")
        var au = DeckItem(id: "au", kind: "audio"); au.url = "https://x/a.mp3"
        _ = await d.play(au)
        XCTAssertEqual(d.journal.lines.filter { $0.type == "sounding" && $0.item == "au" }.count, 1)
    }

    // 6
    func test06_ATransitionAfterASkipIsDropped() async {
        let (d, e) = makeDeck()
        _ = await d.play(speech("a")); d.soundBegan()
        d.enqueue(speech("t", requires: true)); d.enqueue(speech("n"))
        await d.act("skip"); await settle()
        XCTAssertEqual(d.current?.id, "n"); XCTAssertFalse(e.speaks.contains("speak:t"))
        XCTAssertEqual(ends(d).first, "a:skipped:true")
        XCTAssertFalse(d.journal.lines.contains { $0.item == "t" }, "dropped without a line")
        // after an item heard to its end it plays
        d.soundBegan(); d.enqueue(speech("t2", requires: true)); d.documentEnded(id: "deck:n", anyPlayed: true); await settle()
        XCTAssertEqual(d.current?.id, "t2")
    }

    // 7
    func test07_TwoSilentItemsInARowStopTheDeck() async {
        let (d, e) = makeDeck()
        e.failSpeak = ["a", "b"]
        _ = await d.play(speech("a"))
        d.enqueue(speech("b")); d.enqueue(speech("c"))
        await settle()
        XCTAssertEqual(d.why, .stopped); XCTAssertNil(d.current)
        XCTAssertEqual(ends(d), ["a:failed:false", "b:failed:false"]); XCTAssertEqual(d.snapshot().held, ["c"])
    }

    // 8
    func testPauseDuringSessionRefusalRequiresExplicitResume() async {
        let (d, e) = makeDeck()
        d.sessionReady = { _ in d.listenerPaused(); return "busy" }
        _ = await d.play(speech("held"))
        XCTAssertEqual(d.why, .pausedListener)
        XCTAssertTrue(e.speaks.isEmpty)
        d.sessionReady = { reason in XCTAssertEqual(reason, "resume"); return nil }
        await d.resumed()
        XCTAssertEqual(e.speaks, ["speak:held"])
    }

    func test08_TheSessionCannotBeTakenSoTheItemStaysOnAirWithNoOutcome() async {
        let (d, e) = makeDeck()
        var tries = 0
        d.sessionReady = { _ in tries += 1; return tries < 3 ? "another app has the session" : nil }
        _ = await d.play(speech("a"))
        XCTAssertEqual(d.why, .heldSession); XCTAssertEqual(d.current?.id, "a"); XCTAssertTrue(ends(d).isEmpty, "held is no outcome")
        await settle(); await settle()
        XCTAssertEqual(d.why, .playing); XCTAssertEqual(e.speaks, ["speak:a"]); XCTAssertEqual(tries, 3)
        XCTAssertEqual(d.journal.lines.filter { $0.type == "system" }.map(\.command), ["session-held", "session-back"])
        XCTAssertEqual(d.journal.lines.filter { $0.type == "started" }.count, 1)
    }

    // 9
    func test09_OneStateForWhyItIsSilent() async {
        let (d, e) = makeDeck()
        XCTAssertEqual(d.why, .empty)
        _ = await d.play(speech("a")); XCTAssertEqual(d.why, .playing)
        await d.act("pause"); XCTAssertEqual(d.why, .pausedListener); XCTAssertTrue(e.log.contains("pauseSpoken"))
        await d.systemMayResume(); XCTAssertEqual(d.why, .pausedListener, "the system's word never undoes the listener's pause")
        await d.act("resume"); XCTAssertEqual(d.why, .playing)
        d.systemPaused(); XCTAssertEqual(d.why, .pausedSystem)
        await d.systemMayResume(); XCTAssertEqual(d.why, .playing)
        await d.act("stop"); XCTAssertEqual(d.why, .stopped); XCTAssertEqual(ends(d).last, "a:stopped:false")
    }

    // 10



    // 11
    func test11_TheJournalIsWipedAtSignOut() async {
        let f = tmp(); defer { try? FileManager.default.removeItem(at: f) }
        let d = Deck(journal: DeckJournal(storage: f)); d.began(id: "a")
        let w = AccountWipe()
        w.registerStandard(legacyTakeFiles: [], tempDirectory: f.deletingLastPathComponent().appendingPathComponent("wipe-tmp-\(UUID().uuidString)"), deck: d)
        await w.run()
        XCTAssertEqual(d.journal.seq, 0); XCTAssertTrue(d.journal.lines.isEmpty); XCTAssertFalse(FileManager.default.fileExists(atPath: f.path))
    }

    // Review 2026-11-19 (deck, seat 2), 7 and 8:
    //  J6 sign-out wipes the DECK, not only its journal: the item on air, the held items and the reason go, the engine stops, and a late end of the old
    //     account's item writes nothing into the new account's journal
    //  J7 the interface carries no `level` op and no `rate` (a no-op and a constant): acts that remain move something
    func test17_SignOutWipesTheDeckAndALateEndWritesNothing() async {
        let f = tmp(); defer { try? FileManager.default.removeItem(at: f); try? FileManager.default.removeItem(at: DeckJournal.seqFile(for: f)) }
        let (d, e) = makeDeck(DeckJournal(storage: f))
        _ = await d.play(speech("a")); d.soundBegan(); d.enqueue(speech("b"))
        XCTAssertNotNil(d.current); XCTAssertEqual(d.held.count, 1)
        let w = AccountWipe(); w.registerStandard(legacyTakeFiles: [], tempDirectory: f.deletingLastPathComponent().appendingPathComponent("wipe-tmp-\(UUID().uuidString)"), deck: d); await w.run()
        XCTAssertNil(d.current); XCTAssertTrue(d.held.isEmpty); XCTAssertEqual(d.why, .empty)
        XCTAssertTrue(e.log.contains("stopSpoken") || e.log.contains("stopRemote"))
        XCTAssertTrue(d.journal.lines.isEmpty); XCTAssertEqual(d.journal.seq, 0)
        XCTAssertNil(d.ended(.finished, played: true, id: "a"))      // the late end of the old account's item
        d.documentEnded(id: "deck:a", anyPlayed: true)
        XCTAssertTrue(d.journal.lines.isEmpty)
        // and it plays for the next account as a fresh deck
        _ = await d.play(speech("c")); XCTAssertEqual(d.journal.lines.first?.item, "c"); XCTAssertEqual(d.journal.lines.first?.seq, 1)
    }
    func test18_TheInterfaceTellsNoLie() async {
        let (d, e) = makeDeck()
        _ = await d.play(speech("a"))
        let before = e.log
        await d.act("level", value: 0.2)       // unknown now: nothing moves, nothing is journalled
        XCTAssertEqual(e.log, before)
        let json = String(data: (try? JSONEncoder().encode(d.snapshot())) ?? Data(), encoding: .utf8) ?? ""
        XCTAssertFalse(json.contains("\"rate\""))
    }

    // Review 2026-11-19 (deck, seat 1), A: the journal is never overwritten by a read that failed.
    //  J1 a file that is there but cannot be read is not "empty": nothing is saved over it, and once it can be read the lines made meanwhile are merged after it
    //  J2 the numbers live in a file of their own: they survive a lost lines file and never repeat
    //  J3 a failed save is counted and tried again at the next event
    //  J4 the cap never drops silently: a `system` line says how many unacknowledged lines went
    //  J5 an `ended` line of an EARLIER airing of the same entry is not taken for this one's end
    func test12_AnUnreadableJournalIsNotOverwrittenAndNothingIsLost() throws {
        let f = tmp(); defer { try? FileManager.default.removeItem(at: f); try? FileManager.default.removeItem(at: DeckJournal.seqFile(for: f)) }
        let j = DeckJournal(storage: f)
        j.append("started", item: "a"); j.append("ended", item: "a", end: "skipped")
        let good = try Data(contentsOf: f)
        // the file is there and cannot be read (a background launch before first unlock: modelled by no read permission)
        try FileManager.default.setAttributes([.posixPermissions: 0], ofItemAtPath: f.path)
        let j2 = DeckJournal(storage: f)
        XCTAssertFalse(j2.isLoaded)
        j2.append("started", item: "b")
        try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: f.path)
        XCTAssertEqual(try Data(contentsOf: f), good, "nothing is saved over a file that could not be read")
        try good.write(to: f)                                   // the phone is unlocked: the file reads
        let l = j2.append("ended", item: "b", end: "skipped")
        XCTAssertTrue(j2.isLoaded)
        XCTAssertEqual(j2.lines.map { "\($0.type):\($0.item)" }, ["started:a", "ended:a", "started:b", "ended:b"])
        XCTAssertEqual(j2.lines.map(\.seq), [1, 2, 3, 4], "the unreadable time's lines are numbered after the file's")
        XCTAssertEqual(l.seq, 4); XCTAssertEqual(DeckJournal(storage: f).lines.count, 4)
    }
    func test13_TheNumbersSurviveALostLinesFile() throws {
        let f = tmp(); defer { try? FileManager.default.removeItem(at: f); try? FileManager.default.removeItem(at: DeckJournal.seqFile(for: f)) }
        let j = DeckJournal(storage: f)
        for n in 1...5 { j.append("started", item: "i\(n)") }
        try FileManager.default.removeItem(at: f)
        let j2 = DeckJournal(storage: f)
        XCTAssertEqual(j2.seq, 5); XCTAssertEqual(j2.append("started", item: "x").seq, 6, "a lost lines file does not restart the numbering")
    }
    func test14_AFailedSaveIsCountedAndTriedAgain() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("deck-dir-\(UUID().uuidString)")
        let f = dir.appendingPathComponent("j.json")                // the folder does not exist: the write fails
        let j = DeckJournal(storage: f); var told: [String] = []; j.log = { told.append($0) }
        j.append("started", item: "a")
        XCTAssertEqual(j.saveFailures, 1); XCTAssertEqual(told, ["deck journal: save failed (1 failures, 1 lines held)"])
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true); defer { try? FileManager.default.removeItem(at: dir) }
        j.append("ended", item: "a", end: "skipped")
        XCTAssertEqual(DeckJournal(storage: f).lines.count, 2, "the next event writes everything held")
    }
    func test15_TheCapSaysWhatItDropped() {
        let j = DeckJournal()
        for n in 0..<(DeckJournal.maxLines + 5) { j.append("sounding", item: "i\(n)") }
        XCTAssertLessThanOrEqual(j.lines.count, DeckJournal.maxLines)
        let marks = j.lines.filter { $0.type == "system" && $0.command == "dropped" }
        XCTAssertEqual(marks.count, 1); XCTAssertTrue(marks[0].reason.hasPrefix("dropped "), marks[0].reason)
        XCTAssertGreaterThan(j.dropped, 0)
        XCTAssertEqual(Set(j.lines.map(\.seq)).count, j.lines.count, "numbers still unique")
    }
    // Review 2026-11-19 (deck, seat 2, round 2): J8 a file that reads and cannot be decoded is moved aside and journalling goes on from the numbers file, with a `system` line
    //  J9 an unreadable launch still closes the item a kill left open, once the file reads  J10 lines at or below the acknowledged number are pruned at init
    //  J11 a start suspended across the wipe makes no sound for the next account
    func test19_ACorruptJournalIsMovedAsideAndJournallingGoesOn() throws {
        let f = tmp(); let bad = f.deletingPathExtension().appendingPathExtension("bad")
        defer { for u in [f, bad, DeckJournal.seqFile(for: f)] { try? FileManager.default.removeItem(at: u) } }
        let j = DeckJournal(storage: f); for n in 1...3 { j.append("started", item: "i\(n)") }
        try Data("not json".utf8).write(to: f)
        let j2 = DeckJournal(storage: f)
        XCTAssertTrue(j2.isLoaded); XCTAssertEqual(try Data(contentsOf: bad), Data("not json".utf8))
        let l = j2.append("started", item: "x")
        XCTAssertEqual(j2.lines.map(\.command), ["journal-corrupt", ""]); XCTAssertEqual(j2.lines.first?.seq, 4); XCTAssertEqual(l.seq, 5, "the numbers file carries on")
        XCTAssertEqual(DeckJournal(storage: f).lines.count, 2, "and it is saved again")
    }
    func test19b_ASetAsideJournalGoesAtSignOut() async throws {
        let f = tmp(); let bad = f.deletingPathExtension().appendingPathExtension("bad")
        defer { for u in [f, bad, DeckJournal.seqFile(for: f)] { try? FileManager.default.removeItem(at: u) } }
        try Data("previous account deck entries".utf8).write(to: f)
        let d = Deck(journal: DeckJournal(storage: f))      // the real corrupt-journal path: setAside moves the file to .bad
        XCTAssertEqual(try Data(contentsOf: bad), Data("previous account deck entries".utf8))
        let w = AccountWipe(); w.registerStandard(legacyTakeFiles: [], tempDirectory: f.deletingLastPathComponent().appendingPathComponent("wipe-tmp-\(UUID().uuidString)"), deck: d); await w.run()
        XCTAssertFalse(FileManager.default.fileExists(atPath: bad.path), "the set-aside journal holds the old account's entries and goes with the wipe")
    }
    func test20_AnUnreadableLaunchStillClosesTheItemAKillLeftOpen() throws {
        let f = tmp(); defer { try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: f.path); try? FileManager.default.removeItem(at: f); try? FileManager.default.removeItem(at: DeckJournal.seqFile(for: f)) }
        let j = DeckJournal(storage: f); j.append("started", item: "a")
        try FileManager.default.setAttributes([.posixPermissions: 0], ofItemAtPath: f.path)
        let j2 = DeckJournal(storage: f); XCTAssertNil(j2.closeOpenAtBoot()); XCTAssertFalse(j2.isLoaded)
        try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: f.path)
        j2.append("remote", item: "", command: "play")                    // the next event reads the file
        XCTAssertEqual(j2.lines.filter { $0.type == "ended" }.map { "\($0.item):\($0.end):\($0.reason)" }, ["a:failed:interrupted by a restart"])
    }
    func test21_LinesAtOrBelowTheAcknowledgedNumberArePrunedAtInit() throws {
        let f = tmp(); defer { try? FileManager.default.removeItem(at: f); try? FileManager.default.removeItem(at: DeckJournal.seqFile(for: f)) }
        let j = DeckJournal(storage: f); for n in 1...3 { j.append("started", item: "i\(n)") }
        var raw = try JSONSerialization.jsonObject(with: Data(contentsOf: f)) as! [String: Any]; raw["acked"] = 2
        try JSONSerialization.data(withJSONObject: raw).write(to: f)
        XCTAssertEqual(DeckJournal(storage: f).lines.map(\.seq), [3])
    }
    func test22_AStartSuspendedAcrossTheWipeMakesNoSound() async {
        let (d, e) = makeDeck(); var release: CheckedContinuation<Void, Never>?
        e.holdSpeak = { await withCheckedContinuation { release = $0 } }
        let t = Task { @MainActor in await d.play(self.speech("a")) }
        await settle(); XCTAssertNotNil(release)
        d.wipe(); e.log = []
        release?.resume(); _ = await t.value
        XCTAssertNil(d.current); XCTAssertTrue(e.log.contains("stopSpoken"), "the engine is stopped again when the start resolves after the wipe")
        XCTAssertTrue(d.journal.lines.isEmpty)
    }
    func test23_EngineLostOrSystemPausedNeverClobbersListenerPauseAndNeverAutoResumes() async {
        let (d, e) = makeDeck()
        _ = await d.play(speech("story-1"))
        d.listenerPaused()
        XCTAssertEqual(d.why, .pausedListener)
        e.log = []
        // Another app records voice -> interruption/engine loss fires while listener is already paused.
        d.engineLost()
        XCTAssertEqual(d.why, .pausedListener, "engineLost must never overwrite listener pause with heldEngine")
        d.systemPaused()
        XCTAssertEqual(d.why, .pausedListener, "systemPaused must never overwrite listener pause with pausedSystem")
        // Other app finishes recording -> iOS recommends resume: must stay silent and paused.
        await d.systemMayResume()
        XCTAssertEqual(d.why, .pausedListener)
        XCTAssertFalse(e.log.contains("resumeSpoken"), "systemMayResume must never resume after listener paused")
        XCTAssertFalse(e.log.contains("resumeRemote"))
    }

}
