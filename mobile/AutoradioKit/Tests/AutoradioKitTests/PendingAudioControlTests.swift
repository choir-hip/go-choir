import XCTest
import AVFoundation
@testable import AutoradioKit

// Pending remote audio controls (review 2026-12-27). Failure list, written before the fix:
//  P1  pause while play waits for ready is not undone by ready or the unconditional play
//  P2  pause while the initial seek runs is not undone when that seek completes
//  P3  seek during ready supersedes the initial start; playback starts at the latest seek
//  P4  seek during the initial seek is applied after it, and the latest seek wins
//  P5  seekBy during ready is relative to the initial start and survives ready
//  P6  clearEnd during ready or the initial seek prevents the boundary being installed afterwards
//  P7  level pause during ready keeps it paused; resume then plays
//  P8  stop or replacement during ready cancels the stale start, and pending pause/seek do not leak to the replacement
//  P9  seekBy during a pending seek is relative to that pending target, and the final applied seek is the latest
@MainActor
final class PendingAudioControlTests: XCTestCase {
    func url() -> URL { URL(fileURLWithPath: "/tmp/pending-audio-\(UUID().uuidString).mp3") }
    func awaitUntil(_ what: String, _ ready: @escaping @MainActor () -> Bool) async {
        for _ in 0..<100 {
            if ready() { return }
            await Task.yield(); try? await Task.sleep(nanoseconds: 5_000_000)
        }
        XCTFail("timed out waiting for \(what)")
    }

    func testInitialPauseNeverStartsSoundBeforeResume() async {
        let r = RemoteAudioPlayer()
        r.awaitReadyForTest = { _ in true }
        r.seekForTest = { _, _ in }
        var plays = 0
        r.playForTest = { _ in plays += 1 }
        let ok = await r.play(url: url(), title: "T", show: "S", start: 12, end: nil, rate: 1, generation: 1, initiallyPaused: true)
        XCTAssertTrue(ok)
        XCTAssertEqual(plays, 0)
        r.resume()
        XCTAssertEqual(plays, 1)
        r.stop()
    }

    func testP1_PauseWhileWaitingForReadyIsNotUndoneByReadyOrPlay() async {
        let r = RemoteAudioPlayer()
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        r.awaitReadyForTest = { _ in entered = true; await withCheckedContinuation { release = $0 }; return true }
        var seeks: [Double] = []
        r.seekForTest = { _, t in seeks.append(t) }
        var plays = 0
        r.playForTest = { _ in plays += 1 }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("ready") { entered }
        r.pause()
        XCTAssertFalse(r.isPlaying)
        release?.resume(); release = nil
        let ok = await playing.value
        XCTAssertTrue(ok)
        XCTAssertFalse(r.isPlaying, "pause during ready is not overwritten by the start")
        XCTAssertEqual(plays, 0, "the paused player is never started by play's tail")
        XCTAssertEqual(seeks, [12.0])
        r.stop()
    }

    func testP2_PauseDuringTheInitialSeekIsNotUndoneWhenTheSeekCompletes() async {
        let r = RemoteAudioPlayer()
        r.awaitReadyForTest = { _ in true }
        var seeks: [Double] = []
        var release: CheckedContinuation<Void, Never>?
        r.seekForTest = { _, t in
            seeks.append(t)
            if seeks.count == 1 { await withCheckedContinuation { release = $0 } }
        }
        var plays = 0
        r.playForTest = { _ in plays += 1 }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("initial seek") { seeks.count == 1 }
        r.pause()
        release?.resume(); release = nil
        let ok = await playing.value
        XCTAssertTrue(ok)
        XCTAssertFalse(r.isPlaying, "pause during the initial seek is not overwritten by the start")
        XCTAssertEqual(plays, 0)
        r.stop()
    }

    func testP3_SeekDuringReadySupersedesTheInitialStart() async {
        let r = RemoteAudioPlayer()
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        r.awaitReadyForTest = { _ in entered = true; await withCheckedContinuation { release = $0 }; return true }
        var seeks: [Double] = []
        r.seekForTest = { _, t in seeks.append(t) }
        var plays = 0
        r.playForTest = { _ in plays += 1 }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("ready") { entered }
        r.seek(to: 25)
        release?.resume(); release = nil
        let ok = await playing.value
        XCTAssertTrue(ok)
        XCTAssertEqual(seeks, [25.0], "the latest seek replaces the initial start instead of being overwritten by it")
        XCTAssertEqual(plays, 1)
        r.stop()
    }

    func testP4_SeekDuringTheInitialSeekIsAppliedAfterIt() async {
        let r = RemoteAudioPlayer()
        r.awaitReadyForTest = { _ in true }
        var seeks: [Double] = []
        var release: CheckedContinuation<Void, Never>?
        r.seekForTest = { _, t in
            seeks.append(t)
            if seeks.count == 1 { await withCheckedContinuation { release = $0 } }
        }
        var plays = 0
        r.playForTest = { _ in plays += 1 }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("initial seek") { seeks.count == 1 }
        r.seek(to: 25)
        release?.resume(); release = nil
        let ok = await playing.value
        XCTAssertTrue(ok)
        XCTAssertEqual(seeks, [12.0, 25.0], "the seek issued during the initial seek is applied after it")
        XCTAssertEqual(plays, 1)
        r.stop()
    }

    func testP5_SeekByDuringReadyIsRelativeToTheInitialStartAndSurvives() async {
        let r = RemoteAudioPlayer()
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        r.awaitReadyForTest = { _ in entered = true; await withCheckedContinuation { release = $0 }; return true }
        var seeks: [Double] = []
        r.seekForTest = { _, t in seeks.append(t) }
        var plays = 0
        r.playForTest = { _ in plays += 1 }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("ready") { entered }
        r.seek(by: 5)
        release?.resume(); release = nil
        let ok = await playing.value
        XCTAssertTrue(ok)
        XCTAssertEqual(seeks, [17.0], "seekBy during ready is relative to the initial start 12, not 0")
        XCTAssertEqual(plays, 1)
        r.stop()
    }

    func testP6_ClearEndDuringReadyOrInitialSeekPreventsTheBoundaryAfterwards() async {
        let r = RemoteAudioPlayer()
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        r.awaitReadyForTest = { _ in entered = true; await withCheckedContinuation { release = $0 }; return true }
        r.seekForTest = { _, _ in }
        r.playForTest = { _ in }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("ready") { entered }
        r.clearEnd()
        release?.resume(); release = nil
        let ok = await playing.value
        XCTAssertTrue(ok)
        XCTAssertNil(r.boundaryEndForTest, "Keep listening during ready prevents the clip boundary being installed after")
        r.stop()

        let r2 = RemoteAudioPlayer()
        r2.awaitReadyForTest = { _ in true }
        var seeks: [Double] = []
        var release2: CheckedContinuation<Void, Never>?
        r2.seekForTest = { _, t in
            seeks.append(t)
            if seeks.count == 1 { await withCheckedContinuation { release2 = $0 } }
        }
        r2.playForTest = { _ in }
        let playing2 = Task { @MainActor in await r2.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("initial seek") { seeks.count == 1 }
        r2.clearEnd()
        release2?.resume(); release2 = nil
        let ok2 = await playing2.value
        XCTAssertTrue(ok2)
        XCTAssertNil(r2.boundaryEndForTest, "Keep listening during the initial seek prevents the clip boundary being installed after")
        r2.stop()
    }

    func testP7_LevelPauseDuringReadyKeepsItPausedAndResumePlays() async {
        let r = RemoteAudioPlayer()
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        r.awaitReadyForTest = { _ in entered = true; await withCheckedContinuation { release = $0 }; return true }
        r.seekForTest = { _, _ in }
        var plays = 0
        r.playForTest = { _ in plays += 1 }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("ready") { entered }
        r.setLevel(.pause)
        release?.resume(); release = nil
        let ok = await playing.value
        XCTAssertTrue(ok)
        XCTAssertFalse(r.isPlaying)
        XCTAssertEqual(plays, 0, "a level pause during ready keeps the start paused")
        r.setLevel(.play)
        r.resume()
        XCTAssertTrue(r.isPlaying)
        XCTAssertEqual(plays, 1)
        r.stop()
    }

    func testP8_StopAndReplacementDuringReadyCancelTheStartAndDoNotLeakPendingIntent() async {
        let r = RemoteAudioPlayer()
        var entered = false
        var release: CheckedContinuation<Void, Never>?
        r.awaitReadyForTest = { _ in entered = true; await withCheckedContinuation { release = $0 }; return true }
        r.seekForTest = { _, _ in }
        var plays = 0
        r.playForTest = { _ in plays += 1 }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("ready") { entered }
        r.stop()
        release?.resume(); release = nil
        let ok = await playing.value
        XCTAssertFalse(ok)
        XCTAssertEqual(plays, 0)
        XCTAssertFalse(r.isLoaded)

        let r2 = RemoteAudioPlayer()
        var readyCalls = 0
        var enteredFirst = false
        var releaseFirst: CheckedContinuation<Void, Never>?
        r2.awaitReadyForTest = { _ in
            readyCalls += 1
            if readyCalls == 1 { enteredFirst = true; await withCheckedContinuation { releaseFirst = $0 } }
            return true
        }
        var seeks: [Double] = []
        r2.seekForTest = { _, t in seeks.append(t) }
        var plays2 = 0
        r2.playForTest = { _ in plays2 += 1 }
        let first = Task { @MainActor in await r2.play(url: self.url(), title: "A", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("first ready") { enteredFirst }
        r2.pause()
        r2.seek(to: 40)
        let second = Task { @MainActor in await r2.play(url: self.url(), title: "B", show: "S", start: 5, end: nil, rate: 1, generation: 2) }
        let okSecond = await second.value
        XCTAssertTrue(okSecond)
        XCTAssertTrue(r2.isPlaying, "a replacement start does not inherit the old pause")
        XCTAssertEqual(seeks, [5.0], "a replacement start does not inherit the old seek")
        XCTAssertEqual(plays2, 1)
        releaseFirst?.resume(); releaseFirst = nil
        let okFirst = await first.value
        XCTAssertFalse(okFirst, "the superseded start returns false")
        XCTAssertTrue(r2.isPlaying, "the superseded start never stops or alters its replacement")
        XCTAssertEqual(seeks, [5.0])
        XCTAssertEqual(plays2, 1)
        r2.stop()
    }

    func testP9_SeekByDuringAPendingSeekIsRelativeToThatPendingTarget() async {
        let r = RemoteAudioPlayer()
        r.awaitReadyForTest = { _ in true }
        var seeks: [Double] = []
        var releaseFirst: CheckedContinuation<Void, Never>?
        var releaseSecond: CheckedContinuation<Void, Never>?
        r.seekForTest = { _, t in
            seeks.append(t)
            if seeks.count == 1 { await withCheckedContinuation { releaseFirst = $0 } }
            if seeks.count == 2 { await withCheckedContinuation { releaseSecond = $0 } }
        }
        r.playForTest = { _ in }
        let playing = Task { @MainActor in await r.play(url: self.url(), title: "T", show: "S", start: 12, end: 30, rate: 1, generation: 1) }
        await awaitUntil("first seek") { seeks.count == 1 }
        r.seek(to: 25)
        releaseFirst?.resume(); releaseFirst = nil
        await awaitUntil("pending seek") { seeks.count == 2 }
        r.seek(by: 5)
        releaseSecond?.resume(); releaseSecond = nil
        let ok = await playing.value
        XCTAssertTrue(ok)
        XCTAssertEqual(seeks, [12.0, 25.0, 30.0], "seekBy during the pending 25 s seek targets 30 s")
        r.stop()
    }
}
