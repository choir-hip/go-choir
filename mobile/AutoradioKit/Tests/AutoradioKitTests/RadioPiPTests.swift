import XCTest
import Foundation
import CoreGraphics
import CoreMedia
import CoreVideo
@testable import AutoradioKit

@MainActor
private final class FakePiPSurface: RadioPiPSurface {
    weak var owner: RadioPiPController?
    var signalsStart = true
    var isActive = false
    var failed = false
    var enqueued: [CMSampleBuffer] = []
    var clocks: [(Double, Double, Bool)] = []
    var flushes = 0
    var invalidations = 0
    var started = 0
    var stopped = 0
    var events: [String] = []
    func enqueue(_ sampleBuffer: CMSampleBuffer) { enqueued.append(sampleBuffer); events.append("enqueue") }
    func flush() { flushes += 1; enqueued.removeAll() }
    func setClock(mediaSeconds: Double, rate: Double, playing: Bool) { clocks.append((mediaSeconds, rate, playing)) }
    func invalidatePlaybackState() { invalidations += 1 }
    func start() { started += 1; isActive = true; events.append("start"); if signalsStart { owner?.surfaceDidStart(self) } }
    func stop() { stopped += 1; isActive = false }
}

private func makePlan(_ mutate: (inout RadioPiPPlan) -> Void = { _ in }) -> RadioPiPPlan {
    var p = RadioPiPPlan()
    p.entryId = "e-1"
    p.generation = 1
    p.revision = 2
    p.title = "The harbour barrier"
    p.subtitle = "Harbour Ledger"
    p.kind = "story"
    p.caption = "The barrier passes at dawn.\nSecond line."
    p.privacy = "public"
    p.paper = "#3A070B"; p.paper2 = "#560D13"; p.ink = "#F4ECE2"; p.accent = "#27B2AA"; p.glow = "#DFAC54"
    p.playing = true
    p.seconds = 12
    p.duration = 120
    mutate(&p)
    return p
}

private func makeArtwork(red: CGFloat, green: CGFloat, blue: CGFloat) -> CGImage? {
    let w = 16, h = 16
    var bytes = [UInt8](repeating: 0, count: w * h * 4)
    for i in stride(from: 0, to: bytes.count, by: 4) {
        bytes[i] = UInt8(blue * 255); bytes[i + 1] = UInt8(green * 255); bytes[i + 2] = UInt8(red * 255); bytes[i + 3] = 255
    }
    let data = Data(bytes)
    guard let provider = CGDataProvider(data: data as CFData) else { return nil }
    return CGImage(width: w, height: h, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: w * 4,
                   space: CGColorSpaceCreateDeviceRGB(),
                   bitmapInfo: CGBitmapInfo(rawValue: CGBitmapInfo.byteOrder32Little.rawValue | CGImageAlphaInfo.premultipliedFirst.rawValue),
                   provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
}

private func makeCornerMarkerArtwork(width: Int, height: Int, markers: Bool) -> CGImage? {
    var bytes = [UInt8](repeating: 0, count: width * height * 4)
    func set(_ x: Int, _ y: Int, _ r: UInt8, _ g: UInt8, _ b: UInt8) {
        let i = (y * width + x) * 4
        bytes[i] = b; bytes[i + 1] = g; bytes[i + 2] = r; bytes[i + 3] = 255
    }
    for y in 0..<height { for x in 0..<width { set(x, y, 0, 0, 0) } }
    if markers {
        let mw = max(1, width / 5), mh = max(1, height / 5)
        let colors: [(UInt8, UInt8, UInt8)] = [(255, 0, 0), (0, 255, 0), (0, 0, 255), (255, 255, 0)]
        let origins = [(0, 0), (width - mw, 0), (0, height - mh), (width - mw, height - mh)]
        for (c, o) in zip(colors, origins) {
            for y in o.1..<(o.1 + mh) { for x in o.0..<(o.0 + mw) { set(x, y, c.0, c.1, c.2) } }
        }
    }
    let data = Data(bytes)
    guard let provider = CGDataProvider(data: data as CFData) else { return nil }
    return CGImage(width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: width * 4,
                   space: CGColorSpaceCreateDeviceRGB(),
                   bitmapInfo: CGBitmapInfo(rawValue: CGBitmapInfo.byteOrder32Little.rawValue | CGImageAlphaInfo.premultipliedFirst.rawValue),
                   provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
}

/// Pixel coordinates where the two renders differ (artwork marker regions against the black baseline).
private func differingPixels(_ a: CVPixelBuffer, _ b: CVPixelBuffer) -> [(x: Int, y: Int)] {
    CVPixelBufferLockBaseAddress(a, .readOnly)
    CVPixelBufferLockBaseAddress(b, .readOnly)
    defer { CVPixelBufferUnlockBaseAddress(a, .readOnly); CVPixelBufferUnlockBaseAddress(b, .readOnly) }
    guard let ab = CVPixelBufferGetBaseAddress(a), let bb = CVPixelBufferGetBaseAddress(b) else { return [] }
    let w = Int(CVPixelBufferGetWidth(a)), h = Int(CVPixelBufferGetHeight(a))
    let abpr = Int(CVPixelBufferGetBytesPerRow(a)), bbpr = Int(CVPixelBufferGetBytesPerRow(b))
    var out: [(x: Int, y: Int)] = []
    for y in 0..<h {
        let ar = ab.advanced(by: y * abpr).assumingMemoryBound(to: UInt8.self)
        let br = bb.advanced(by: y * bbpr).assumingMemoryBound(to: UInt8.self)
        for x in 0..<w {
            let o = x * 4
            let d = abs(Int(ar[o]) - Int(br[o])) + abs(Int(ar[o + 1]) - Int(br[o + 1])) + abs(Int(ar[o + 2]) - Int(br[o + 2]))
            if d > 25 { out.append((x, y)) }
        }
    }
    return out
}

private func bytes(of buffer: CVPixelBuffer) -> [UInt8] {
    CVPixelBufferLockBaseAddress(buffer, .readOnly)
    defer { CVPixelBufferUnlockBaseAddress(buffer, .readOnly) }
    guard let base = CVPixelBufferGetBaseAddress(buffer) else { return [] }
    let h = CVPixelBufferGetHeight(buffer), bpr = CVPixelBufferGetBytesPerRow(buffer)
    return Array(UnsafeBufferPointer(start: base.assumingMemoryBound(to: UInt8.self), count: bpr * h))
}

@MainActor
final class RadioPiPTests: XCTestCase {
    // P1 plan decoding and privacy
    func testPlanDecodesFromBridgeArgsAndHidesPrivateContent() {
        let args: [String: Any] = [
            "entryId": "m-1", "generation": 4, "revision": 2, "title": "Secret subject", "subtitle": "Inner",
            "kind": "mail", "artworkUrl": "https://img.example.com/a.jpg", "artworkAlt": "private", "caption": "private words",
            "privacy": "private", "paper": "#3A070B", "paper2": "#560D13", "ink": "#F4ECE2", "accent": "#27B2AA", "glow": "#DFAC54",
            "playing": true, "seconds": 3, "duration": 30,
        ]
        let plan = RadioPiPPlan(args: args)
        XCTAssertNotNil(plan)
        XCTAssertTrue(plan!.isPrivate)
        XCTAssertEqual(plan!.displayTitle, "Autoradio")
        XCTAssertEqual(plan!.displaySubtitle, "")
        XCTAssertEqual(plan!.displayArtworkURL, "")
        XCTAssertEqual(plan!.displayCredit, "")
        XCTAssertEqual(plan!.captionLines, [])
        let publicPlan = RadioPiPPlan(args: ["kind": "story", "title": "T", "caption": "One.\nTwo.\nThree.", "privacy": "public"])
        XCTAssertEqual(publicPlan?.captionLines, ["One.", "Two."])
    }

    // P3 palette validation / fallback
    func testPaletteFallsBackOnInvalidHexAndLowContrast() {
        var p = makePlan(); p.paper = "not-hex"; p.paper2 = "#560D13"; p.ink = "#F4ECE2"
        let pal = RadioPiPPalette(plan: p)
        XCTAssertEqual(pal.paper, RadioPiPPalette.rothkoTriad.paper)
        var low = makePlan(); low.paper = "#101010"; low.paper2 = "#202020"; low.ink = "#151515"
        let fallback = RadioPiPPalette(plan: low)
        XCTAssertEqual(fallback.paper, RadioPiPPalette.rothkoTriad.paper)
        XCTAssertEqual(fallback.ink, RadioPiPPalette.rothkoTriad.ink)
        XCTAssertGreaterThanOrEqual(RadioPiPPalette.contrast(fallback.ink, fallback.paper), 4.5)
        XCTAssertGreaterThanOrEqual(RadioPiPPalette.contrast(pal.ink, pal.paper), 4.5)
    }

    // R1 standard and degraded buffers are IOSurface-backed BGRA
    func testRendererEmitsIOSurfaceBackedBGRAAtStandardAndDegradedSizes() {
        let renderer = RadioPiPRenderer()
        let plan = makePlan()
        guard let standard = renderer.render(plan: plan) else { return XCTFail("render nil") }
        XCTAssertEqual(CVPixelBufferGetWidth(standard), 640)
        XCTAssertEqual(CVPixelBufferGetHeight(standard), 360)
        XCTAssertEqual(CVPixelBufferGetPixelFormatType(standard), kCVPixelFormatType_32BGRA)
        XCTAssertNotNil(CVPixelBufferGetIOSurface(standard))
        let px = bytes(of: standard)
        XCTAssertTrue(px.contains { $0 != 0 })
        let distinct = Set(px.prefix(6000))
        XCTAssertGreaterThan(distinct.count, 1, "Color Field ground paints non-uniform pigment")
        guard let degraded = renderer.render(plan: plan, degraded: true) else { return XCTFail("degraded render nil") }
        XCTAssertEqual(CVPixelBufferGetWidth(degraded), 320)
        XCTAssertEqual(CVPixelBufferGetHeight(degraded), 180)
        XCTAssertEqual(CVPixelBufferGetPixelFormatType(degraded), kCVPixelFormatType_32BGRA)
    }

    // R2 private plans never draw artwork; artwork still changes a public frame
    func testRendererPrivatePlanNeverUsesArtwork() {
        let renderer = RadioPiPRenderer()
        let art = makeArtwork(red: 0.95, green: 0.1, blue: 0.1)
        XCTAssertNotNil(art)
        let publicPlan = makePlan()
        let privatePlan = makePlan { $0.privacy = "private"; $0.title = "Secret" }
        guard let withArt = renderer.render(plan: publicPlan, artwork: art),
              let noArt = renderer.render(plan: publicPlan, artwork: nil),
              let privateWithArt = renderer.render(plan: privatePlan, artwork: art),
              let privateNoArt = renderer.render(plan: privatePlan, artwork: nil) else { return XCTFail("render nil") }
        XCTAssertNotEqual(bytes(of: withArt), bytes(of: noArt), "public artwork is drawn")
        XCTAssertEqual(bytes(of: privateWithArt), bytes(of: privateNoArt), "private plan ignores the supplied artwork")
    }

    // R7 artwork is aspect-fit (contain), never cropped: portrait and panoramic corner markers all stay inside the frame
    func testRendererDrawsArtworkAspectFitUncroppedForPortraitAndPanoramic() {
        let renderer = RadioPiPRenderer()
        let plan = makePlan()
        let shapes: [(name: String, width: Int, height: Int)] = [("portrait", 100, 300), ("panoramic", 300, 100)]
        let frames: [(degraded: Bool, width: Int, height: Int)] = [(false, 640, 360), (true, 320, 180)]
        for shape in shapes {
            guard let markers = makeCornerMarkerArtwork(width: shape.width, height: shape.height, markers: true),
                  let black = makeCornerMarkerArtwork(width: shape.width, height: shape.height, markers: false) else {
                XCTFail("could not build \(shape.name) artwork"); continue
            }
            let markerSourceW = CGFloat(max(1, shape.width / 5)), markerSourceH = CGFloat(max(1, shape.height / 5))
            for frame in frames {
                guard let withMarkers = renderer.render(plan: plan, artwork: markers, degraded: frame.degraded),
                      let baseline = renderer.render(plan: plan, artwork: black, degraded: frame.degraded) else {
                    XCTFail("render nil for \(shape.name) \(frame.width)x\(frame.height)"); continue
                }
                let diff = differingPixels(withMarkers, baseline)
                XCTAssertFalse(diff.isEmpty, "\(shape.name) \(frame.width)x\(frame.height): markers are drawn")
                let fitScale = min(CGFloat(frame.width) / CGFloat(shape.width), CGFloat(frame.height) / CGFloat(shape.height))
                let dw = CGFloat(shape.width) * fitScale, dh = CGFloat(shape.height) * fitScale
                let x0 = (CGFloat(frame.width) - dw) / 2, y0 = (CGFloat(frame.height) - dh) / 2
                let mw = markerSourceW * fitScale, mh = markerSourceH * fitScale
                let corners: [(String, CGRect)] = [
                    ("top-left", CGRect(x: x0, y: y0, width: mw, height: mh)),
                    ("top-right", CGRect(x: x0 + dw - mw, y: y0, width: mw, height: mh)),
                    ("bottom-left", CGRect(x: x0, y: y0 + dh - mh, width: mw, height: mh)),
                    ("bottom-right", CGRect(x: x0 + dw - mw, y: y0 + dh - mh, width: mw, height: mh)),
                ]
                for (corner, rect) in corners {
                    let count = diff.filter {
                        rect.contains(CGPoint(x: CGFloat($0.x) + 0.5, y: CGFloat($0.y) + 0.5))
                    }.count
                    XCTAssertGreaterThan(count, 8, "\(shape.name) \(frame.width)x\(frame.height): \(corner) marker is cropped out")
                }
                let fitted = CGRect(x: x0 - 1, y: y0 - 1, width: dw + 2, height: dh + 2)
                let outside = diff.filter {
                    !fitted.contains(CGPoint(x: CGFloat($0.x) + 0.5, y: CGFloat($0.y) + 0.5))
                }.count
                XCTAssertEqual(outside, 0, "\(shape.name) \(frame.width)x\(frame.height): artwork stays inside its centered aspect-fit rect")
            }
        }
    }

    // R4 timestamped CMSampleBuffer
    func testSampleBufferCarriesTimestampAndImageBuffer() {
        let renderer = RadioPiPRenderer()
        guard let pb = renderer.render(plan: makePlan()) else { return XCTFail("render nil") }
        let pts = CMTime(seconds: 42.5, preferredTimescale: 600)
        guard let sb = renderer.sampleBuffer(from: pb, presentationTime: pts) else { return XCTFail("sample buffer nil") }
        XCTAssertEqual(CMSampleBufferGetPresentationTimeStamp(sb).seconds, 42.5, accuracy: 0.001)
        let img = CMSampleBufferGetImageBuffer(sb)
        XCTAssertNotNil(img)
        XCTAssertEqual(CVPixelBufferGetWidth(img!), 640)
    }

    // R6 frame clock
    func testFrameClockAnchorsFreezesSeeksClampsAndCorrectsDrift() {
        var c = RadioPiPFrameClock()
        c.anchor(entryId: "e", generation: 1, mediaSeconds: 10, hostSeconds: 100, rate: 1, playing: true, duration: 30)
        XCTAssertEqual(c.mediaTime(atHost: 102), 12, accuracy: 0.001)
        c.anchor(entryId: "e", generation: 1, mediaSeconds: 10, hostSeconds: 100, rate: 1.5, playing: true, duration: 30)
        XCTAssertEqual(c.mediaTime(atHost: 102), 13, accuracy: 0.001)
        c.freeze(atHost: 104)
        XCTAssertEqual(c.mediaTime(atHost: 110), 16, accuracy: 0.001, "paused/stalled clock never advances with wall time")
        XCTAssertFalse(c.observe(mediaSeconds: 20, atHost: 111), "paused clock ignores drift")
        c.resume(mediaSeconds: 16, atHost: 200, rate: 1, playing: true)
        XCTAssertEqual(c.mediaTime(atHost: 202), 18, accuracy: 0.001)
        XCTAssertFalse(c.observe(mediaSeconds: 18.1, atHost: 202), "small drift is not re-anchored")
        XCTAssertTrue(c.observe(mediaSeconds: 19, atHost: 202))
        XCTAssertEqual(c.mediaTime(atHost: 202), 19, accuracy: 0.001)
        c.seek(to: 2, atHost: 300, playing: true)
        XCTAssertEqual(c.mediaTime(atHost: 301), 3, accuracy: 0.001)
        XCTAssertEqual(c.mediaTime(atHost: 500), 30, accuracy: 0.001, "clamps to duration")
        var live = RadioPiPFrameClock()
        live.anchor(entryId: "live", generation: 1, mediaSeconds: 50, hostSeconds: 0, rate: 1, playing: true, duration: 0, indefinite: true)
        XCTAssertEqual(live.mediaTime(atHost: 1000), 1050, accuracy: 0.001)
    }

    // R6 frame pacing
    func testFramePacerSixFpsAndStillOnChangeOnly() {
        var p = RadioPiPFramePacer(motionEnabled: true)
        XCTAssertTrue(p.due(atHost: 100, changed: true))
        XCTAssertFalse(p.due(atHost: 100.1, changed: false))
        XCTAssertTrue(p.due(atHost: 100.167, changed: false))
        XCTAssertFalse(p.due(atHost: 100.2, changed: false))
        var still = RadioPiPFramePacer(motionEnabled: false)
        XCTAssertFalse(still.due(atHost: 100, changed: false))
        XCTAssertTrue(still.due(atHost: 100, changed: true))
        XCTAssertFalse(still.due(atHost: 200, changed: false))
    }

    // R5 artwork URL safety: IPv4/IPv6 literals parsed into raw bytes, legacy numeric IPv4 rejected
    func testArtworkStoreSafeURL() {
        XCTAssertNotNil(RadioPiPArtworkStore.safeURL("https://img.example.com/a.jpg"))
        XCTAssertNotNil(RadioPiPArtworkStore.safeURL("https://93.184.216.34/a.jpg"))
        XCTAssertNotNil(RadioPiPArtworkStore.safeURL("https://[2606:4700:4700::1111]/a.jpg"))
        for bad in ["", "javascript:alert(1)", "file:///etc/passwd", "http://img.example.com/a.jpg", "data:image/png;base64,AA",
                    "https://localhost/a.jpg", "https://printer.local/a.jpg", "https://x.internal/a.jpg",
                    "https://127.0.0.1/a.jpg", "https://10.0.0.1/a.jpg", "https://192.168.0.1/a.jpg", "https://172.20.0.1/a.jpg",
                    "https://169.254.1.1/a.jpg", "https://[::1]/a.jpg", "https://[fe80::1]/a.jpg", "https://[fd00::1]/a.jpg",
                    "https://[::ffff:127.0.0.1]/a", "https://[::ffff:7f00:1]/a", "https://[::ffff:a9fe:a9fe]/a", "https://[::ffff:c0a8:1]/a",
                    "https://[::7f00:1]/a", "https://[64:ff9b::7f00:1]/a", "https://[64:ff9b:1::1]/a", "https://[fec0::1]/a",
                    "https://[2002:7f00:1::]/a", "https://[2001:0:4136:e378:8000:63bf:3fff:fdd2]/a", "https://[2001:db8::1]/a",
                    "https://[100::1]/a", "https://[::]/a", "https://[ff02::1]/a",
                    "https://2130706433/a", "https://0x7f000001/a", "https://0177.0.0.1/a", "https://127.1/a", "https://100.64.0.1/a",
                    "https://198.51.100.1/a", "https://203.0.113.1/a", "https://240.0.0.1/a",
                    "https://user:pass@img.example.com/a.jpg", "https://img.example.com/a b.jpg"] {
            XCTAssertNil(RadioPiPArtworkStore.safeURL(bad), bad)
        }
    }

    // Pressure policy table
    func testPressurePolicy() {
        XCTAssertEqual(RadioPiPPressure.mode(thermal: .nominal, lowPowerMode: false, memoryWarning: false, rendererFailures: 0), .standard)
        XCTAssertEqual(RadioPiPPressure.mode(thermal: .serious, lowPowerMode: false, memoryWarning: false, rendererFailures: 0), .degraded)
        XCTAssertEqual(RadioPiPPressure.mode(thermal: .nominal, lowPowerMode: false, memoryWarning: true, rendererFailures: 0), .degraded)
        XCTAssertEqual(RadioPiPPressure.mode(thermal: .critical, lowPowerMode: false, memoryWarning: false, rendererFailures: 0), .stopped)
        XCTAssertEqual(RadioPiPPressure.mode(thermal: .nominal, lowPowerMode: false, memoryWarning: false, rendererFailures: 3), .stopped)
        XCTAssertFalse(RadioPiPPressure.motionAllowed(thermal: .fair, lowPowerMode: false, mode: .standard))
        XCTAssertFalse(RadioPiPPressure.motionAllowed(thermal: .nominal, lowPowerMode: true, mode: .standard))
        XCTAssertFalse(RadioPiPPressure.motionAllowed(thermal: .nominal, lowPowerMode: false, mode: .degraded))
        XCTAssertTrue(RadioPiPPressure.motionAllowed(thermal: .nominal, lowPowerMode: false, mode: .standard))
    }

    // C1/C2 controller lifecycle and audio invariant
    func testUnsupportedHostRefusesStartWithoutTouch() {
        var surfaceCreated = 0
        let c = RadioPiPController(supported: { false }, surfaceFactory: { _ in surfaceCreated += 1; return FakePiPSurface() }, automaticTicking: false)
        var transportCalls = 0
        c.transport = RadioPiPTransport(isPaused: { false }, setPlaying: { _ in transportCalls += 1 }, skip: { _ in transportCalls += 1 })
        let st = c.start(plan: makePlan())
        XCTAssertFalse(st.active); XCTAssertFalse(st.supported)
        XCTAssertEqual(surfaceCreated, 0)
        XCTAssertEqual(c.framesEmitted, 0)
        XCTAssertEqual(transportCalls, 0)
    }

    func testStartRendersBeforeStartAndStopNeverCallsAudioTransport() {
        let fake = FakePiPSurface()
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { var o = RadioPiPAudioObservation(); o.item = "e-1"; o.why = "playing"; o.playing = true; o.seconds = 12; o.duration = 120; return o }, automaticTicking: false)
        var transportCalls: [String] = []
        c.transport = RadioPiPTransport(isPaused: { false }, setPlaying: { transportCalls.append("play:\($0)") }, skip: { transportCalls.append("skip:\($0)") })
        c.hostTime = { 100 }
        let st = c.start(plan: makePlan())
        XCTAssertTrue(st.active); XCTAssertTrue(st.supported)
        XCTAssertEqual(st.entry, "e-1"); XCTAssertEqual(st.privacy, "public")
        XCTAssertEqual(fake.events.first, "enqueue", "first frame ready before AVKit start")
        XCTAssertTrue(fake.events.contains("start"))
        XCTAssertEqual(fake.enqueued.count, 1)
        XCTAssertGreaterThanOrEqual(c.framesEmitted, 1)
        _ = c.stop()
        XCTAssertFalse(c.state.active); XCTAssertNil(c.plan)
        XCTAssertGreaterThanOrEqual(fake.flushes, 1)
        XCTAssertEqual(fake.stopped, 1)
        XCTAssertEqual(transportCalls, [], "closing PiP never stops, restarts or advances audio")
        // anything AVKit asks after close is ignored, including a late completion
        c.userRequestedPlaying(false)
        var completed = false
        c.userRequestedSkip(by: 15) { completed = true }
        XCTAssertTrue(completed); XCTAssertEqual(transportCalls, [])
    }

    // C1 active only from surfaceDidStart; failure stops the 6 Hz timer
    func testActiveOnlyFromSurfaceDidStartAndFailureStopsMotionTimer() {
        let fake = FakePiPSurface()
        fake.signalsStart = false
        var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.duration = 120
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: true)
        c.hostTime = { 100 }
        let st = c.start(plan: makePlan())
        XCTAssertTrue(st.supported)
        XCTAssertFalse(st.active, "start never optimistically activates before AVKit confirms")
        XCTAssertFalse(c.state.active)
        XCTAssertEqual(fake.started, 1)
        XCTAssertFalse(c.isMotionTimerRunning, "no motion timer before the surface starts")
        c.surfaceDidStart(fake)
        XCTAssertTrue(c.state.active)
        XCTAssertTrue(c.isMotionTimerRunning, "active track runs the 6 Hz timer")
        c.surfaceDidFail(fake, reason: "the visual track failed.")
        XCTAssertFalse(c.state.active)
        XCTAssertFalse(c.isMotionTimerRunning, "failure deactivates before updating the timer so it stops")
        _ = c.stop()
    }

    // AVKit reads the time range before it reports PiP possible: a pending track must answer a real range, not `.invalid` ("no content").
    func testPendingTrackAnswersAValidTimeRangeToAVKit() {
        let fake = FakePiPSurface()
        fake.signalsStart = false
        var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.seconds = 12; obs.duration = 120
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: false)
        c.hostTime = { 100 }
        XCTAssertFalse(c.playbackTimeRange().isValid, "no track, no content")
        XCTAssertTrue(c.start(plan: makePlan()).pending)
        XCTAssertTrue(c.playbackTimeRange().isValid)
        XCTAssertEqual(c.playbackTimeRange().duration.seconds, 120, accuracy: 0.5)
        _ = c.stop()
        XCTAssertFalse(c.playbackTimeRange().isValid)
    }

    // C1 closing PiP via X delivers setPlaying(false) just before willStop: audio must not pause.
    func testClosingPiPDoesNotPauseAudioWhileStandalonePauseAfterDelayDoes() async throws {
        func makeController(_ transport: @escaping @MainActor (Bool) -> Void) -> (RadioPiPController, FakePiPSurface) {
            let fake = FakePiPSurface()
            var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.seconds = 12; obs.duration = 120
            let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: false)
            c.hostTime = { 100 }
            c.transport = RadioPiPTransport(isPaused: { false }, setPlaying: { transport($0) }, skip: { _ in })
            _ = c.start(plan: makePlan())
            return (c, fake)
        }
        var closeCalls: [String] = []
        let (closing, closingFake) = makeController { closeCalls.append("setPlaying:\($0)") }
        closing.userRequestedPlaying(false)
        closing.surfaceWillStop(closingFake)
        try await Task.sleep(nanoseconds: 250_000_000)
        XCTAssertEqual(closeCalls, [], "closing PiP via X never pauses audio")
        _ = closing.stop()

        var pauseCalls: [String] = []
        let (standalone, _) = makeController { pauseCalls.append("setPlaying:\($0)") }
        standalone.userRequestedPlaying(false)
        XCTAssertEqual(pauseCalls, [], "a pause request is deferred past the PiP close gesture")
        try await Task.sleep(nanoseconds: 250_000_000)
        XCTAssertEqual(pauseCalls, ["setPlaying:false"], "standalone user pause after the grace delay pauses audio")
        _ = standalone.stop()
    }

    // R5 redirect target guard uses the same public-https rule as direct artwork URLs
    func testArtworkRedirectGuardRefusesPrivateOrNonHttpsRedirects() {
        let guardDelegate = RadioPiPRedirectGuard()
        let origin = URL(string: "https://img.example.com/a.jpg")!
        let response = HTTPURLResponse(url: origin, statusCode: 302, httpVersion: nil, headerFields: nil)!
        let task = URLSession.shared.dataTask(with: origin)
        for bad in ["http://img.example.com/b.jpg", "https://127.0.0.1/b.jpg", "https://printer.local/b.jpg", "https://10.0.0.2/b.jpg", "file:///etc/passwd",
                    "https://[::ffff:127.0.0.1]/b", "https://[::7f00:1]/b", "https://[64:ff9b::7f00:1]/b", "https://[fec0::1]/b",
                    "https://2130706433/b", "https://0x7f000001/b", "https://127.1/b", "https://100.64.0.1/b"] {
            var allowed: URLRequest?
            let req = URLRequest(url: URL(string: bad)!)
            guardDelegate.urlSession(URLSession.shared, task: task, willPerformHTTPRedirection: response, newRequest: req) { allowed = $0 }
            XCTAssertNil(allowed, bad)
        }
        var allowed: URLRequest?
        let good = URLRequest(url: URL(string: "https://cdn.example.com/b.jpg")!)
        guardDelegate.urlSession(URLSession.shared, task: task, willPerformHTTPRedirection: response, newRequest: good) { allowed = $0 }
        XCTAssertEqual(allowed?.url, good.url)
    }

    // Important 1: transient empty deck (between segments) keeps PiP on a neutral slide; sustained empty stops.
    func testTransientEmptyDeckKeepsPiPAliveThenSustainedEmptyStops() {
        let fake = FakePiPSurface()
        var obs = RadioPiPAudioObservation()
        obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.seconds = 12; obs.duration = 120
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: false)
        c.hostTime = { 100 }
        c.emptyGraceSeconds = 5
        _ = c.start(plan: makePlan())
        XCTAssertTrue(c.state.active)
        // Deck briefly becomes empty between tracks (Deck.ended sets current nil / why empty).
        obs = RadioPiPAudioObservation()
        obs.why = "empty"
        let framesBefore = c.framesEmitted
        c.tick(atHost: 100)
        XCTAssertTrue(c.state.active, "transient empty deck does not close PiP")
        XCTAssertEqual(fake.stopped, 0)
        XCTAssertEqual(c.state.entry, "", "neutral continuity slide while waiting for the next segment")
        XCTAssertGreaterThan(c.framesEmitted, framesBefore)
        c.tick(atHost: 103)
        XCTAssertTrue(c.state.active, "still within the grace window")
        XCTAssertEqual(fake.stopped, 0)
        // The next segment arrives before the grace window: PiP stays alive and the empty timer resets.
        obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.seconds = 12; obs.duration = 120
        c.tick(atHost: 104)
        XCTAssertTrue(c.state.active)
        XCTAssertEqual(fake.stopped, 0)
        // Sustained empty past the grace window stops cleanly.
        obs = RadioPiPAudioObservation(); obs.why = "empty"
        c.tick(atHost: 200)
        XCTAssertTrue(c.state.active)
        c.tick(atHost: 204.9)
        XCTAssertTrue(c.state.active)
        c.tick(atHost: 205.1)
        XCTAssertFalse(c.state.active, "sustained empty deck stops PiP")
        XCTAssertEqual(fake.stopped, 1)
        XCTAssertNil(c.plan)
    }

    // Important 2/3: surface callbacks and start/stop push state changes; pending is explicit.
    func testStateChangesPushedFromSurfaceCallbacksAndPendingIsExplicit() {
        let fake = FakePiPSurface()
        fake.signalsStart = false
        var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.duration = 120
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: false)
        c.hostTime = { 100 }
        var changes = 0
        c.onStateChange = { changes += 1 }
        let started = c.start(plan: makePlan())
        XCTAssertTrue(started.supported)
        XCTAssertTrue(started.pending, "start waits for AVKit confirmation")
        XCTAssertFalse(started.active)
        XCTAssertTrue(c.snapshot().pending, "snapshot carries pending")
        XCTAssertGreaterThanOrEqual(changes, 1, "start pushes a state change")
        let afterStart = changes
        c.surfaceDidStart(fake)
        XCTAssertTrue(c.state.active)
        XCTAssertFalse(c.state.pending)
        XCTAssertGreaterThan(changes, afterStart, "surfaceDidStart pushes a state change")
        let afterDidStart = changes
        c.surfaceDidFail(fake, reason: "boom")
        XCTAssertFalse(c.state.active)
        XCTAssertFalse(c.state.pending)
        XCTAssertEqual(c.state.error, "boom")
        XCTAssertGreaterThan(changes, afterDidStart, "surfaceDidFail pushes a state change")
        XCTAssertEqual(fake.stopped, 1, "failed surface is torn down even below the failure ceiling")
        let afterFail = changes
        _ = c.stop()
        XCTAssertGreaterThan(changes, afterFail, "stop pushes a state change")
        XCTAssertFalse(c.state.pending)
    }

    // Rev4 N1: updates arriving while pending are applied immediately (not dropped before surfaceDidStart).
    func testUpdateWhilePendingIsAppliedAndRetainedOnStart() {
        let fake = FakePiPSurface()
        fake.signalsStart = false
        var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.duration = 120
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: false)
        c.hostTime = { 100 }
        let started = c.start(plan: makePlan { $0.generation = 1; $0.title = "First" })
        XCTAssertTrue(started.pending)
        XCTAssertFalse(started.active)
        let updated = c.update(plan: makePlan { $0.generation = 2; $0.title = "Updated caption"; $0.caption = "Live line" })
        XCTAssertTrue(updated.pending)
        XCTAssertEqual(updated.generation, 2)
        XCTAssertEqual(c.plan?.title, "Updated caption")
        XCTAssertEqual(c.plan?.caption, "Live line")
        c.surfaceDidStart(fake)
        XCTAssertTrue(c.state.active)
        XCTAssertFalse(c.state.pending)
        XCTAssertEqual(c.plan?.title, "Updated caption")
    }

    // Rev4 N2: stop() and surfaceDidStop (finishClosedTrack) must invalidate the 6 Hz motion timer.
    func testMotionTimerInvalidatedOnStopAndFinishClosedTrack() {
        let fake = FakePiPSurface()
        var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.duration = 120
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: true)
        c.hostTime = { 100 }
        _ = c.start(plan: makePlan())
        XCTAssertTrue(c.state.active)
        XCTAssertTrue(c.isMotionTimerRunning, "active nominal track runs the motion timer")
        _ = c.stop()
        XCTAssertFalse(c.state.active)
        XCTAssertFalse(c.isMotionTimerRunning, "stop() invalidates the motion timer")
        _ = c.start(plan: makePlan())
        XCTAssertTrue(c.isMotionTimerRunning)
        c.surfaceDidStop(fake)
        XCTAssertFalse(c.state.active)
        XCTAssertFalse(c.isMotionTimerRunning, "finishClosedTrack invalidates the motion timer")
    }

    // C3/C4 item change flush and private clearing
    func testUpdateFlushesOnGenerationChangeAndPrivatePlan() {
        let fake = FakePiPSurface()
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { var o = RadioPiPAudioObservation(); o.item = "e-1"; o.why = "playing"; o.playing = true; o.duration = 120; return o }, automaticTicking: false)
        c.hostTime = { 100 }
        _ = c.start(plan: makePlan())
        let before = c.flushes
        let changed = makePlan { $0.generation = 2; $0.title = "Next segment" }
        _ = c.update(plan: changed)
        XCTAssertGreaterThan(c.flushes, before, "new generation flushes old frames")
        XCTAssertEqual(c.state.generation, 2)
        let beforePrivate = c.flushes
        let secret = makePlan { $0.generation = 3; $0.privacy = "private"; $0.kind = "mail"; $0.title = "Secret" }
        _ = c.update(plan: secret)
        XCTAssertGreaterThan(c.flushes, beforePrivate, "private frames clear immediately")
        XCTAssertEqual(c.state.privacy, "private")
        XCTAssertGreaterThan(fake.invalidations, 0)
        XCTAssertNotNil(fake.enqueued.last, "a generic private frame is emitted after the flush")
    }

    // C5 user transport, bounded skip and completion
    func testUserTransportRoutesExplicitRequestsAndSkipIsBounded() async throws {
        let fake = FakePiPSurface()
        var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.seconds = 10; obs.duration = 100
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: false)
        var transportCalls: [String] = []
        c.transport = RadioPiPTransport(isPaused: { !obs.playing },
                                        setPlaying: { p in transportCalls.append("play:\(p)"); obs.playing = p },
                                        skip: { s in transportCalls.append("skip:\(String(format: "%.2f", s))"); obs.seconds += s })
        c.hostTime = { 100 }
        _ = c.start(plan: makePlan())
        XCTAssertFalse(c.isPlaybackPaused())
        c.userRequestedPlaying(false)
        try await Task.sleep(nanoseconds: 250_000_000)
        XCTAssertEqual(transportCalls, ["play:false"])
        XCTAssertTrue(c.isPlaybackPaused())
        c.userRequestedPlaying(false)
        XCTAssertEqual(transportCalls, ["play:false"], "idempotent when the desired state already holds")
        var done = 0
        c.userRequestedSkip(by: 999) { done += 1 }
        XCTAssertEqual(done, 1)
        XCTAssertEqual(transportCalls.last, "skip:60.00", "skip bounded to 60 s")
        done = 0
        c.userRequestedSkip(by: .nan) { done += 1 }
        XCTAssertEqual(done, 1)
        // live/indefinite content suppresses seeking but still completes
        var livePlan = makePlan(); livePlan.duration = 0
        obs.duration = 0
        _ = c.update(plan: livePlan)
        let range = c.playbackTimeRange()
        XCTAssertTrue(range.duration.seconds.isInfinite, "indefinite/live range")
        let count = transportCalls.count
        done = 0
        c.userRequestedSkip(by: 15) { done += 1 }
        XCTAssertEqual(done, 1); XCTAssertEqual(transportCalls.count, count)
        // finite duration range contains the clock position
        var finite = makePlan(); finite.duration = 200; obs.duration = 200; obs.seconds = 50
        _ = c.update(plan: finite)
        let r2 = c.playbackTimeRange()
        XCTAssertTrue(r2.duration.seconds.isFinite)
        XCTAssertGreaterThan(r2.duration.seconds, 50)
    }

    // C5 pause freeze / resume
    func testPauseFreezesClockAndResumeReanchors() {
        let fake = FakePiPSurface()
        var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.seconds = 12; obs.duration = 120
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: false)
        var host = 100.0
        c.hostTime = { host }
        _ = c.start(plan: makePlan())
        XCTAssertEqual(c.clock.mediaTime(atHost: host), 12, accuracy: 0.001)
        let paused = makePlan { $0.playing = false }
        obs.playing = false
        _ = c.update(plan: paused)
        XCTAssertTrue(c.state.playing == false)
        host = 150
        XCTAssertEqual(c.clock.mediaTime(atHost: host), 12, accuracy: 0.001, "paused clock does not advance")
        obs.playing = true; obs.seconds = 12
        let resumed = makePlan { $0.playing = true }
        _ = c.update(plan: resumed)
        host = 151
        XCTAssertEqual(c.clock.mediaTime(atHost: host), 13, accuracy: 0.001)
    }

    // C6 pressure degradation and renderer failure end cleanly
    func testPressureDegradesTo320ThenCriticalHeatStopsWithoutAudio() {
        let fake = FakePiPSurface()
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { var o = RadioPiPAudioObservation(); o.item = "e-1"; o.why = "playing"; o.playing = true; o.duration = 120; return o }, automaticTicking: false)
        var transportCalls = 0
        c.transport = RadioPiPTransport(isPaused: { false }, setPlaying: { _ in transportCalls += 1 }, skip: { _ in transportCalls += 1 })
        c.hostTime = { 100 }
        _ = c.start(plan: makePlan())
        c.handlePressure(thermal: .serious, lowPowerMode: false, memoryWarning: false)
        XCTAssertTrue(c.state.degraded)
        XCTAssertEqual(c.lastRenderSize.width, 320); XCTAssertEqual(c.lastRenderSize.height, 180)
        XCTAssertFalse(c.pacer.motionEnabled)
        c.handlePressure(thermal: .critical, lowPowerMode: false, memoryWarning: false)
        XCTAssertFalse(c.state.active); XCTAssertEqual(transportCalls, 0)
        XCTAssertEqual(fake.stopped, 1)
    }

    func testRendererFailuresStopPiPCleanlyAndOnlyFreshStartRebuilds() {
        let fake = FakePiPSurface()
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { var o = RadioPiPAudioObservation(); o.item = "e-1"; o.why = "playing"; o.playing = true; o.duration = 120; return o }, automaticTicking: false)
        var transportCalls = 0
        c.transport = RadioPiPTransport(isPaused: { false }, setPlaying: { _ in transportCalls += 1 }, skip: { _ in transportCalls += 1 })
        c.hostTime = { 100 }
        _ = c.start(plan: makePlan())
        fake.failed = true
        c.tick(atHost: 100)
        c.tick(atHost: 100)
        c.tick(atHost: 100)
        XCTAssertFalse(c.state.active)
        XCTAssertGreaterThanOrEqual(c.rendererFailures, 3)
        XCTAssertEqual(transportCalls, 0, "renderer failure never touches audio")
        // no auto rebuild: a tick later does nothing until a fresh start
        let frames = c.framesEmitted
        c.tick(atHost: 200)
        XCTAssertEqual(c.framesEmitted, frames)
        fake.failed = false
        let again = c.start(plan: makePlan())
        XCTAssertTrue(again.active)
        XCTAssertEqual(c.rendererFailures, 0)
    }

    // Tick reconciles the visual clock with Deck's actual pause/interruption/resume even before Exact updates the plan.
    func testTickFreezesOnNativeInterruptionAndReanchorsOnResume() {
        let fake = FakePiPSurface()
        var obs = RadioPiPAudioObservation(); obs.item = "e-1"; obs.why = "playing"; obs.playing = true; obs.seconds = 10; obs.duration = 120
        let c = RadioPiPController(supported: { true }, surfaceFactory: { owner in fake.owner = owner; return fake }, observation: { obs }, automaticTicking: false)
        c.hostTime = { 100 }
        _ = c.start(plan: makePlan())
        XCTAssertTrue(c.state.playing)
        let emitted = c.framesEmitted
        obs.why = "paused_system"; obs.playing = false
        c.tick(atHost: 150)
        XCTAssertFalse(c.state.playing)
        XCTAssertEqual(c.clock.mediaTime(atHost: 200), 10, accuracy: 0.001, "interruption freezes the visual clock")
        XCTAssertGreaterThanOrEqual(c.framesEmitted, emitted)
        obs.why = "playing"; obs.playing = true; obs.seconds = 10
        c.tick(atHost: 200)
        XCTAssertTrue(c.state.playing)
        XCTAssertEqual(c.clock.mediaTime(atHost: 202), 12, accuracy: 0.001)
        XCTAssertGreaterThan(c.framesEmitted, emitted)
    }

    // C7 crash-restart safety: zero boot-time auto-resumer
    func testFreshControllerHasNoBootAutoResumerOrPersistence() {
        var created = 0
        let c = RadioPiPController(supported: { true }, surfaceFactory: { _ in created += 1; return FakePiPSurface() }, automaticTicking: false)
        XCTAssertFalse(c.state.active); XCTAssertFalse(c.snapshot().active); XCTAssertNil(c.plan)
        XCTAssertEqual(created, 0, "no surface or PiP is created until a fresh user request")
        let src = try? String(contentsOfFile: URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().appendingPathComponent("Sources/AutoradioKit/RadioPiPController.swift").path)
        XCTAssertNotNil(src)
        XCTAssertFalse((src ?? "").contains("UserDefaults"))
        XCTAssertFalse((src ?? "").contains("write(to:"))
    }

    // Deck.swift read-only clock observation
    func testDeckClockReadsWithoutJournaling() async {
        let deck = Deck(journal: DeckJournal())
        let engine = FakeEngine()
        engine.rendersSound = true
        engine.report = (block: 2, final: 4, seconds: 17.5)
        deck.engine = engine
        var item = DeckItem(id: "e-1", kind: "speech")
        item.paragraphs = "One.\n\nTwo."
        let ok = await deck.play(item)
        XCTAssertTrue(ok)
        let before = deck.journal.lines.count
        let clock = deck.clock()
        let again = deck.clock()
        XCTAssertEqual(clock, again)
        XCTAssertEqual(clock.item, "e-1")
        XCTAssertEqual(clock.kind, "speech")
        XCTAssertEqual(clock.why, .playing)
        XCTAssertTrue(clock.playing)
        XCTAssertEqual(clock.block, 2)
        XCTAssertEqual(clock.seconds, 17.5, accuracy: 0.001)
        XCTAssertEqual(deck.journal.lines.count, before, "clock observation writes no journal line")
    }
}
