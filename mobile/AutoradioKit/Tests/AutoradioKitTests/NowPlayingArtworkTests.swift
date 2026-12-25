import XCTest
import CoreGraphics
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
//  A11 non-square story/editorial artwork is framed aspect-fit (contain) on a square #141213 matte so the Lock Screen and Dynamic Island show the whole picture uncropped; square artwork stays full-bleed unchanged

final class PictureBox { let name: String; init(_ n: String) { name = n } }

private func makeFramingArtwork(width: Int, height: Int) -> CGImage? {
    var bytes = [UInt8](repeating: 0, count: width * height * 4)
    func set(_ x: Int, _ y: Int, _ r: UInt8, _ g: UInt8, _ b: UInt8) {
        let i = (y * width + x) * 4
        bytes[i] = b; bytes[i + 1] = g; bytes[i + 2] = r; bytes[i + 3] = 255
    }
    for y in 0..<height { for x in 0..<width { set(x, y, 0, 0, 0) } }
    let mw = max(1, width / 5), mh = max(1, height / 5)
    let colors: [(UInt8, UInt8, UInt8)] = [(255, 0, 0), (0, 255, 0), (0, 0, 255), (255, 255, 0)]
    let origins = [(0, 0), (width - mw, 0), (0, height - mh), (width - mw, height - mh)]
    for (c, o) in zip(colors, origins) {
        for y in o.1..<(o.1 + mh) { for x in o.0..<(o.0 + mw) { set(x, y, c.0, c.1, c.2) } }
    }
    let data = Data(bytes)
    guard let provider = CGDataProvider(data: data as CFData) else { return nil }
    return CGImage(width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: width * 4,
                   space: CGColorSpaceCreateDeviceRGB(),
                   bitmapInfo: CGBitmapInfo(rawValue: CGBitmapInfo.byteOrder32Little.rawValue | CGImageAlphaInfo.premultipliedFirst.rawValue),
                   provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
}

/// Reads one BGRA pixel (byteOrder32Little premultipliedFirst) at top-left origin coordinates.
private func bgraPixel(_ image: CGImage, x: Int, y: Int) -> (r: Int, g: Int, b: Int)? {
    guard x >= 0, y >= 0, x < image.width, y < image.height, let data = image.dataProvider?.data,
          let ptr = CFDataGetBytePtr(data) else { return nil }
    let offset = y * image.bytesPerRow + x * 4
    guard offset + 3 < CFDataGetLength(data) else { return nil }
    return (r: Int(ptr[offset + 2]), g: Int(ptr[offset + 1]), b: Int(ptr[offset]))
}

@MainActor
final class NowPlayingArtworkTests: XCTestCase {
    func loader(_ answers: @escaping @Sendable (URL) -> Data?, decode: @escaping @MainActor (Data) -> PictureBox? = { PictureBox(String(decoding: $0, as: UTF8.self)) }) -> ArtworkLoader<PictureBox> {
        ArtworkLoader<PictureBox>(fetch: { answers($0) }, decode: decode)
    }
    func settle() async { for _ in 0..<8 { await Task.yield() }; try? await Task.sleep(nanoseconds: 30_000_000) }

    // A11: square aspect-fit framing keeps story photos uncropped in Lock Screen / Dynamic Island; square art unchanged.
    func testA11_NonSquareArtworkIsFramedAspectFitContainedOnMatteAndSquareStaysFullBleed() {
        let matte = (r: 0x14, g: 0x12, b: 0x13)
        func expectMatte(_ image: CGImage, _ x: Int, _ y: Int, _ label: String, line: UInt = #line) {
            guard let p = bgraPixel(image, x: x, y: y) else { return XCTFail("no pixel at (\(x),\(y)) \(label)", line: line) }
            XCTAssertLessThanOrEqual(abs(p.r - matte.r), 3, "\(label): \(p) is matte #141213", line: line)
            XCTAssertLessThanOrEqual(abs(p.g - matte.g), 3, "\(label): \(p) is matte #141213", line: line)
            XCTAssertLessThanOrEqual(abs(p.b - matte.b), 3, "\(label): \(p) is matte #141213", line: line)
        }
        func expectMarker(_ image: CGImage, _ x: Int, _ y: Int, _ rgb: (Int, Int, Int), _ label: String, line: UInt = #line) {
            guard let p = bgraPixel(image, x: x, y: y) else { return XCTFail("no pixel at (\(x),\(y)) \(label)", line: line) }
            XCTAssertLessThanOrEqual(abs(p.r - rgb.0), 24, "\(label): \(p) expected \(rgb)", line: line)
            XCTAssertLessThanOrEqual(abs(p.g - rgb.1), 24, "\(label): \(p) expected \(rgb)", line: line)
            XCTAssertLessThanOrEqual(abs(p.b - rgb.2), 24, "\(label): \(p) expected \(rgb)", line: line)
        }
        let red = (255, 0, 0), green = (0, 255, 0), blue = (0, 0, 255), yellow = (255, 255, 0)

        // Portrait 100x300 -> square 300, whole image centered (x 100..<200), matte left/right.
        guard let portrait = makeFramingArtwork(width: 100, height: 300) else { return XCTFail("portrait nil") }
        let framedPortrait = NowPlayingArtworkFraming.framed(portrait)
        XCTAssertFalse(framedPortrait === portrait, "non-square portrait is framed")
        XCTAssertEqual(framedPortrait.width, 300); XCTAssertEqual(framedPortrait.height, 300)
        expectMarker(framedPortrait, 110, 30, red, "portrait top-left marker preserved")
        expectMarker(framedPortrait, 190, 30, green, "portrait top-right marker preserved")
        expectMarker(framedPortrait, 110, 270, blue, "portrait bottom-left marker preserved")
        expectMarker(framedPortrait, 190, 270, yellow, "portrait bottom-right marker preserved")
        expectMarker(framedPortrait, 100, 30, red, "portrait left edge pixel preserved")
        expectMarker(framedPortrait, 199, 30, green, "portrait right edge pixel preserved")
        expectMarker(framedPortrait, 110, 0, red, "portrait top edge pixel preserved")
        expectMarker(framedPortrait, 110, 299, blue, "portrait bottom edge pixel preserved")
        for (x, y) in [(0, 150), (50, 150), (99, 30), (200, 30), (250, 150), (299, 150)] {
            expectMatte(framedPortrait, x, y, "portrait matte (\(x),\(y))")
        }

        // Landscape 300x100 -> square 300, whole image centered (y 100..<200), matte top/bottom.
        guard let landscape = makeFramingArtwork(width: 300, height: 100) else { return XCTFail("landscape nil") }
        let framedLandscape = NowPlayingArtworkFraming.framed(landscape)
        XCTAssertFalse(framedLandscape === landscape, "non-square landscape is framed")
        XCTAssertEqual(framedLandscape.width, 300); XCTAssertEqual(framedLandscape.height, 300)
        expectMarker(framedLandscape, 30, 110, red, "landscape top-left marker preserved")
        expectMarker(framedLandscape, 270, 110, green, "landscape top-right marker preserved")
        expectMarker(framedLandscape, 30, 190, blue, "landscape bottom-left marker preserved")
        expectMarker(framedLandscape, 270, 190, yellow, "landscape bottom-right marker preserved")
        expectMarker(framedLandscape, 30, 100, red, "landscape top edge pixel preserved")
        expectMarker(framedLandscape, 30, 199, blue, "landscape bottom edge pixel preserved")
        expectMarker(framedLandscape, 0, 110, red, "landscape left edge pixel preserved")
        expectMarker(framedLandscape, 299, 110, green, "landscape right edge pixel preserved")
        for (x, y) in [(150, 0), (150, 50), (30, 99), (30, 200), (150, 250), (150, 299)] {
            expectMatte(framedLandscape, x, y, "landscape matte (\(x),\(y))")
        }

        // Square (200x200) and near-square (200x201) artwork stay full-bleed, returned unchanged.
        guard let square = makeFramingArtwork(width: 200, height: 200),
              let nearSquare = makeFramingArtwork(width: 200, height: 201) else { return XCTFail("square nil") }
        let framedSquare = NowPlayingArtworkFraming.framed(square)
        XCTAssertTrue(framedSquare === square, "square artwork is unchanged full-bleed")
        XCTAssertTrue(NowPlayingArtworkFraming.framed(nearSquare) === nearSquare, "within-1px artwork is unchanged full-bleed")
        expectMarker(framedSquare, 10, 10, red, "square corner stays at the edge with no padding")
        expectMarker(framedSquare, 190, 190, yellow, "square corner stays at the edge with no padding")

        // Degenerate dimensions clamp safely to nil rather than allocating a zero/negative canvas; extreme dimensions cap at maxCanvasSide.
        XCTAssertNil(NowPlayingArtworkFraming.canvasSide(width: 0, height: 100))
        XCTAssertNil(NowPlayingArtworkFraming.canvasSide(width: 100, height: 0))
        XCTAssertNil(NowPlayingArtworkFraming.canvasSide(width: -10, height: 100))
        XCTAssertEqual(NowPlayingArtworkFraming.canvasSide(width: 100, height: 300), 300)
        XCTAssertEqual(NowPlayingArtworkFraming.canvasSide(width: 4000, height: 500), NowPlayingArtworkFraming.maxCanvasSide)
    }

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
