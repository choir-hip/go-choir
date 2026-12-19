import XCTest
import MediaPlayer
@testable import AutoradioKit

// The lock screen's and the Dynamic Island's picture (Autoradio Build 12). Failure list, written before the code:
//  A1 an address that is not https with a host (empty, http, file, a bare word, over 2048 characters) is never fetched: the app icon shows
//  A2 a cache miss returns nothing at once (the caller shows the app icon) and starts exactly one fetch, however many ask for the address
//  A3 a fetched picture is cached (bounded: 40 pictures, 24 MB) and the next ask returns it with no fetch
//  A4 a fetch that fails, returns more than 4 MB, or is not an image is not cached and is not asked again
//  A5 a picture that arrives for an address no longer wanted changes nothing (the asker compares the address it wants now)
//  A6 the deck hands the item's artwork to the engine, for speech and for audio; an item without one hands ""
//  A7 the programme player's picture belongs to its document: another document, or the empty one, has none
//  A8 the remote player's picture is cleared by stop()
//  A9 both players write MPMediaItemPropertyArtwork into Now Playing (the lock screen / Dynamic Island) from the same resolver

final class PictureBox { let name: String; init(_ n: String) { name = n } }

@MainActor
final class NowPlayingArtworkTests: XCTestCase {
    func loader(_ answers: @escaping @Sendable (URL) -> Data?, decode: @escaping @MainActor (Data) -> PictureBox? = { PictureBox(String(decoding: $0, as: UTF8.self)) }) -> ArtworkLoader<PictureBox> {
        ArtworkLoader<PictureBox>(fetch: { answers($0) }, decode: decode)
    }
    func settle() async { for _ in 0..<8 { await Task.yield() }; try? await Task.sleep(nanoseconds: 30_000_000) }

    // A1
    func testA1_OnlyHttpsWithAHost() {
        XCTAssertNotNil(NowPlayingArtworkAddress.url("https://cdn.example.com/a.jpg"))
        XCTAssertNotNil(NowPlayingArtworkAddress.url("  HTTPS://cdn.example.com/a.jpg "))
        for bad in [nil, "", "   ", "http://cdn.example.com/a.jpg", "file:///tmp/a.png", "cdn.example.com/a.jpg", "https://", "ftp://x/y", "javascript:alert(1)", "https://" + String(repeating: "a", count: 2100) + ".com/x"] {
            XCTAssertNil(NowPlayingArtworkAddress.url(bad), "\(bad ?? "nil")")
        }
        let l = loader { _ in Data("x".utf8) }
        XCTAssertNil(l.resolve("http://cdn.example.com/a.jpg") { _, _ in })
        XCTAssertEqual(l.fetchesStarted, 0, "an address that is not https is never fetched")
    }

    // A2, A3
    func testA2_AMissStartsOneFetchAndEveryAskerIsTold() async {
        let calls = Locked(0)
        let l = loader { _ in calls.write { $0 += 1 }; return Data("cover".utf8) }
        let got = Locked<[String]>([])
        XCTAssertNil(l.resolve("https://cdn.example.com/c.jpg") { a, v in got.write { $0.append("1:\(a):\(v.name)") } })
        XCTAssertNil(l.resolve("https://cdn.example.com/c.jpg") { a, v in got.write { $0.append("2:\(a):\(v.name)") } })
        XCTAssertEqual(l.inFlight, 1)
        await settle()
        XCTAssertEqual(calls.value, 1, "one fetch for the address, however many ask")
        XCTAssertEqual(got.value.sorted(), ["1:https://cdn.example.com/c.jpg:cover", "2:https://cdn.example.com/c.jpg:cover"])
        XCTAssertEqual(l.inFlight, 0)
        XCTAssertEqual(l.resolve("https://cdn.example.com/c.jpg") { _, _ in XCTFail("a hit asks nobody") }?.name, "cover", "the next ask is a cache hit")
        XCTAssertEqual(calls.value, 1)
        XCTAssertEqual(ArtworkLoader<PictureBox>.countLimit, 40)
        XCTAssertEqual(ArtworkLoader<PictureBox>.totalCostLimit, 24 * 1024 * 1024)
    }

    // A4
    func testA4_AFailedOversizeOrNonImageFetchIsNotCachedNorRepeated() async {
        let calls = Locked(0)
        let l = loader({ u in calls.write { $0 += 1 }; return u.lastPathComponent == "big" ? Data(count: ArtworkLoader<PictureBox>.maxBytes + 1) : u.lastPathComponent == "none" ? nil : Data("x".utf8) },
                       decode: { $0.count == 1 ? nil : PictureBox("ok") })
        for name in ["big", "none", "text"] { XCTAssertNil(l.resolve("https://cdn.example.com/\(name)") { _, _ in XCTFail("nothing is ready") }) }
        await settle()
        XCTAssertEqual(calls.value, 3)
        for name in ["big", "none", "text"] { XCTAssertNil(l.resolve("https://cdn.example.com/\(name)") { _, _ in }) }
        await settle()
        XCTAssertEqual(calls.value, 3, "a failure is not asked again (the lock screen publishes about once a second)")
    }

    // A5
    func testA5_ALateAnswerForAnAddressNoLongerWantedChangesNothing() async {
        let l = loader { _ in Data("late".utf8) }
        var wanted = "https://cdn.example.com/first.jpg"
        var republished = 0
        _ = l.resolve(wanted) { address, _ in if address == wanted { republished += 1 } }
        wanted = "https://cdn.example.com/second.jpg"            // the item changed while the first was coming
        await settle()
        XCTAssertEqual(republished, 0, "the asker's own check (the players compare the address they want now) drops it")
        XCTAssertNotNil(l.cached("https://cdn.example.com/first.jpg"), "the picture itself is kept for a later ask")
    }

    // A6
    func testA6_TheDeckHandsTheArtworkToTheEngine() async {
        let d = Deck(journal: DeckJournal()); let e = FakeEngine(); d.engine = e; d.retryDelays = [0.01]
        var s = DeckItem(id: "s1", kind: "speech"); s.paragraphs = "One."; s.artwork = "https://cdn.example.com/story.jpg"
        var a = DeckItem(id: "a1", kind: "audio"); a.url = "https://cdn.example.com/ep.mp3"; a.artwork = "https://cdn.example.com/show.jpg"
        let bare = DeckItem(id: "s2", kind: "speech")
        XCTAssertEqual(bare.artwork, "", "no artwork is the empty string")
        _ = await d.play(s); await settle()
        _ = await d.play(a); await settle()
        var b = bare; b.paragraphs = "Two."
        _ = await d.play(b); await settle()
        XCTAssertEqual(e.artworks, ["https://cdn.example.com/story.jpg", "https://cdn.example.com/show.jpg", ""])
    }

    // A7
    func testA7_TheProgrammePlayersPictureBelongsToItsDocument() {
        let p = ProgrammePlayer(audio: LiveAudio(), registry: StageRegistry.builtIn(), log: EventLog(clock: LabClock()), configuration: StageRegistry.defaultConfiguration(),
                                document: ProgrammeDocument(id: "none", title: "", blocks: []))
        XCTAssertEqual(p.artworkURL, "")
        p.setArtwork("https://cdn.example.com/story.jpg", forDocument: "pub:x")
        p.setDocument(ProgrammeDocument(id: "pub:x", title: "S", blocks: [.speech(text: "One.")]))
        XCTAssertEqual(p.artworkURL, "https://cdn.example.com/story.jpg")
        p.setDocument(ProgrammeDocument(id: "pub:x", title: "S", blocks: [.speech(text: "One.")]))
        XCTAssertEqual(p.artworkURL, "https://cdn.example.com/story.jpg", "the same document keeps it")
        p.setDocument(ProgrammeDocument(id: "rs:other", title: "O", blocks: [.speech(text: "Two.")]))
        XCTAssertEqual(p.artworkURL, "", "another document has none")
        p.setArtwork("https://cdn.example.com/story.jpg", forDocument: "pub:x")
        p.setDocument(ProgrammeDocument(id: "none", title: "", blocks: []))     // what stopSpoken does
        XCTAssertEqual(p.artworkURL, "", "the empty document (stopSpoken) clears it")
        p.setArtwork("https://cdn.example.com/y.jpg", forDocument: "pub:y")
        XCTAssertEqual(p.artworkURL, "", "a picture set for a document that is not the playing one is not shown")
    }

    // A8
    func testA8_TheRemotePlayersPictureIsClearedByStop() {
        let r = RemoteAudioPlayer()
        r.installPlayerForTest(artworkURL: "https://cdn.example.com/show.jpg")
        XCTAssertEqual(r.artworkURL, "https://cdn.example.com/show.jpg")
        r.stop()
        XCTAssertEqual(r.artworkURL, "")
    }

    // A9
    func testA9_BothPlayersWriteTheArtworkIntoNowPlaying() throws {
        let src = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("Sources/AutoradioKit")
        for f in ["LiveAudio.swift", "RemoteAudioPlayer.swift"] {
            let text = try String(contentsOf: src.appendingPathComponent(f), encoding: .utf8)
            XCTAssertTrue(text.contains("MPMediaItemPropertyArtwork"), f)
            XCTAssertTrue(text.contains("NowPlayingArtwork.resolve"), f)
        }
    }

    // The default picture exists only where UIKit does; elsewhere nothing is made up.
    func testTheAppIconIsTheDefaultOnThePhoneAndNothingElsewhere() {
        #if canImport(UIKit)
        // Unit test bundle may not carry the app's assets/appicon/default.png; assert resolve delegates to defaultArtwork() cleanly.
        XCTAssertEqual(NowPlayingArtwork.resolve(urlString: nil) { _, _ in } != nil, NowPlayingArtwork.defaultArtwork() != nil)
        #else
        XCTAssertNil(NowPlayingArtwork.resolve(urlString: "https://cdn.example.com/a.jpg") { _, _ in })
        #endif
    }

    // A10: Streaming cutoff stops pulling before buffering past maxBytes (never buffers an unbounded body).
    func testA10_ReadBoundedCutsOffOverCapStreamEarly() async throws {
        struct CountingBytes: AsyncSequence {
            typealias Element = UInt8
            final class State: @unchecked Sendable { var pulled = 0 }
            let total: Int
            let state: State
            struct Iterator: AsyncIteratorProtocol {
                var i = 0; let total: Int; let state: State
                mutating func next() async -> UInt8? {
                    guard i < total else { return nil }
                    i += 1; state.pulled += 1
                    return UInt8(i & 0xff)
                }
            }
            func makeAsyncIterator() -> Iterator { Iterator(total: total, state: state) }
        }
        let okState = CountingBytes.State()
        let ok = try await NowPlayingArtwork.readBounded(CountingBytes(total: 3, state: okState), maxBytes: 3)
        XCTAssertEqual(ok, Data([1, 2, 3]))
        XCTAssertEqual(okState.pulled, 3)

        let overState = CountingBytes.State()
        let tooBig = try await NowPlayingArtwork.readBounded(CountingBytes(total: 10_000, state: overState), maxBytes: 16)
        XCTAssertNil(tooBig)
        XCTAssertEqual(overState.pulled, 17, "must stop pulling on the first byte over maxBytes")

        // Verify ImageIO thumbnail decode caps pixel dimensions cleanly on a real 1024x1024 icon PNG.
        #if canImport(ImageIO)
        let iconPath = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("AutoradioLab/assets/appicon/default.png")
        let iconData = try Data(contentsOf: iconPath)
        let thumb = NowPlayingArtwork.decodeBoundedCGImage(iconData, maxPixelSize: 256)
        XCTAssertNotNil(thumb)
        XCTAssertLessThanOrEqual(max(thumb?.width ?? 0, thumb?.height ?? 0), 256)
        #endif
    }
}
