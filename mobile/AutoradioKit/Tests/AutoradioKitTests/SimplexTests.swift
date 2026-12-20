import XCTest
@testable import AutoradioKit
#if canImport(Metal)
import Metal
import CoreGraphics
import ImageIO
#endif

// Track 1c (K13) failure list, written first:
//  S1  a snapshot is not exactly 128 bytes / wrong field offsets / a round-trip loses values / bad magic, version,
//      byte count, truncation, CRC or non-finite or out-of-range values are accepted.
//  S2  simplex.bin is written non-atomically or a corrupted/partial file is accepted as a snapshot.
//  S3  offline cooling is not monotonic or finite for 1 s, 60 s, 1 h, 24 h, or a negative clock change is not clamped.
//  S4  simplex geometry for d in [1,5] is not regular, loses vertex gaps, is discontinuous in fractional d, or is non-finite.
//  S5  Section 15 fails: the Verdigris spine (r=0) is not strictly brighter than the darkened rim (r=0.72) for any
//      arc position s and energy E in [0,3]; the feather does not fall to alpha 0 at r=1.
//  S6  the launch-to-dock trajectory is not C1, misses the target rect at t=1, jumps when retargeted mid-flight,
//      resets on a missing anchor, or flies under Reduce Motion.
//  S7  the restored pose jumps instead of converging from the canonical launch pose over 450-700 ms.
//  S8  the physics step produces NaN/Inf or leaves physical ranges; tap/mode/snapshot summary/quantum phases fail.
//  S9  the embedded MSL source does not compile on Metal, misses a pass function, or GPU struct layouts mismatch Swift.
//  S10 the mailbox loses the latest value or races between threads.
//  S11 Build 14 geometry: the d = 2 Tetramark is not two separate gently bowed arms per vertex (apex up, 25% open
//      gap at each vertex, a hairpin Bezier, a reversing tangent, a perpendicular stub), or higher-D chords are not
//      thinner and more translucent than the primary silhouette.
//  S12 a mode does not settle to its simplex dimension (listening 1 line segment, paused 2 triangle, playing 3
//      tetrahedron, thinking 4 5-cell; loading 2.85 cooling to ~2.1), the 1-simplex is not a horizontal speech-
//      resonant line, XZ/YZ tilt leaves the +-0.52 rad viewing cone, hinge flips are not intentional 120-degree
//      0.75 rad lifts, or the dock button does not show the true dimension of every mode.
//  S13 the loading phase freezes zoomed in instead of zooming out smoothly from 2.55x to the hero in 1.8 s, or the
//      loading -> docked hand-over jumps in position, radius or radial velocity for any loading duration.
//  S14 the stroke shader draws square ribbon cuts, an opaque black outline, spherical bound orbs, or ignores Reduce
//      Motion in the wash / quantum / bridge time terms (real offscreen Metal renders when a device exists).
//  S15 launch paint changes with uptime or dock location, the edge is broadly blurred or dented,
//      or the two pigments have no texture.
//  S16 the outer cycle is mirrored, the three painted rays miss their shared fourth vertex, or
//      paint disappears too far from the center to suggest depth.
final class SimplexTests: XCTestCase {

    private func fixCRC(_ bytes: inout [UInt8]) {
        let crc = SimplexCRC32.checksum(bytes, count: 124)
        bytes[124] = UInt8(truncatingIfNeeded: crc)
        bytes[125] = UInt8(truncatingIfNeeded: crc >> 8)
        bytes[126] = UInt8(truncatingIfNeeded: crc >> 16)
        bytes[127] = UInt8(truncatingIfNeeded: crc >> 24)
    }

    // MARK: S1 snapshot codec

    func testSnapshotIsExactly128BytesWithDocumentedOffsetsAndGoldenBytes() {
        let s = SimplexSnapshot(wallMillis: 0x0102030405060708,
                                rng: 0x1122334455667788,
                                dimension: 3.5,
                                dimensionVelocity: -0.25,
                                energy: 1.75,
                                angles: [0.1, 0.2, 0.3, 0.4, 0.5, 0.6],
                                omega: [-1.5, -0.5, 0.25, 0.75, 1.0, 1.25],
                                strokePhase: [0.11, 0.22, 0.33, 0.44, 0.55, 0.66],
                                emissionAccumulator: 0.5,
                                nextOrganism: 7,
                                quantumSeed: 9,
                                quantumSummary: 0x04030201)
        let data = s.encode()
        XCTAssertEqual(data.count, 128)
        XCTAssertEqual(SimplexSnapshot.byteCount, 128)
        let b = [UInt8](data)
        XCTAssertEqual(Array(b[0..<4]), [0x53, 0x50, 0x4C, 0x58])
        XCTAssertEqual(b[4], 1); XCTAssertEqual(b[5], 0)
        XCTAssertEqual(b[6], 128); XCTAssertEqual(b[7], 0)
        XCTAssertEqual(b[8], 0x08); XCTAssertEqual(b[15], 0x01)
        XCTAssertEqual(b[16], 0x88); XCTAssertEqual(b[23], 0x11)
        XCTAssertEqual(b[112], 7); XCTAssertEqual(b[120], 1); XCTAssertEqual(b[123], 4)
        let crc = SimplexCRC32.checksum(b, count: 124)
        XCTAssertEqual(b[124], UInt8(truncatingIfNeeded: crc))
        XCTAssertEqual(b[125], UInt8(truncatingIfNeeded: crc >> 8))
        XCTAssertEqual(b[126], UInt8(truncatingIfNeeded: crc >> 16))
        XCTAssertEqual(b[127], UInt8(truncatingIfNeeded: crc >> 24))
        let decoded = SimplexSnapshot.decode(data)
        XCTAssertEqual(decoded, s)
        XCTAssertTrue(s.isValid)
    }

    func testSnapshotRejectsCorruptionBadHeaderAndOutOfRange() {
        let s = SimplexSnapshot(wallMillis: 1000, rng: 42, dimension: 3, dimensionVelocity: 0.1, energy: 0.5,
                                angles: [0.1, 0.2, 0.3, 0.4, 0.5, 0.6], omega: [0.1, 0, -0.1, 0, 0, 0],
                                strokePhase: [0, 1, 2, 3, 4, 5], emissionAccumulator: 0, nextOrganism: 3, quantumSeed: 4, quantumSummary: 5)
        let good = [UInt8](s.encode())
        XCTAssertNotNil(SimplexSnapshot.decode(Data(good)))
        var flipped = good; flipped[40] ^= 0xFF
        XCTAssertNil(SimplexSnapshot.decode(Data(flipped)), "CRC mismatch")
        var magic = good; magic[0] = 0x58; fixCRC(&magic)
        XCTAssertNil(SimplexSnapshot.decode(Data(magic)), "bad magic")
        var version = good; version[4] = 2; fixCRC(&version)
        XCTAssertNil(SimplexSnapshot.decode(Data(version)), "bad version")
        var count = good; count[6] = 127; fixCRC(&count)
        XCTAssertNil(SimplexSnapshot.decode(Data(count)), "bad byte count")
        XCTAssertNil(SimplexSnapshot.decode(Data(good.dropLast())), "truncated")
        XCTAssertNil(SimplexSnapshot.decode(Data(good + [0])), "trailing byte")
        var nan = good
        let nanBits = Float.nan.bitPattern
        nan[32] = UInt8(truncatingIfNeeded: nanBits); nan[33] = UInt8(truncatingIfNeeded: nanBits >> 8)
        nan[34] = UInt8(truncatingIfNeeded: nanBits >> 16); nan[35] = UInt8(truncatingIfNeeded: nanBits >> 24)
        fixCRC(&nan)
        XCTAssertNil(SimplexSnapshot.decode(Data(nan)), "NaN energy")
        var hugeEnergy = good
        let e = Float(99).bitPattern
        hugeEnergy[32] = UInt8(truncatingIfNeeded: e); hugeEnergy[33] = UInt8(truncatingIfNeeded: e >> 8)
        hugeEnergy[34] = UInt8(truncatingIfNeeded: e >> 16); hugeEnergy[35] = UInt8(truncatingIfNeeded: e >> 24)
        fixCRC(&hugeEnergy)
        XCTAssertNil(SimplexSnapshot.decode(Data(hugeEnergy)), "energy out of range")
        var dim = good
        let d = Float(9).bitPattern
        dim[24] = UInt8(truncatingIfNeeded: d); dim[25] = UInt8(truncatingIfNeeded: d >> 8)
        dim[26] = UInt8(truncatingIfNeeded: d >> 16); dim[27] = UInt8(truncatingIfNeeded: d >> 24)
        fixCRC(&dim)
        XCTAssertNil(SimplexSnapshot.decode(Data(dim)), "dimension out of range")
    }

    // MARK: S2 atomic store

    func testStoreAtomicRoundTripRejectsCorruptAndPersistsOffThread() {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("simplex-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let store = SimplexStore(directory: dir)
        XCTAssertNil(store.load())
        let a = SimplexSnapshot(wallMillis: 123, rng: 99, dimension: 2.5, dimensionVelocity: 0.2, energy: 1.1,
                                angles: [0.5, 0, 0, 0, 0, 0], omega: [0.3, 0, 0, 0, 0, 0], strokePhase: [0, 0, 0, 0, 0, 0],
                                emissionAccumulator: 0.2, nextOrganism: 8, quantumSeed: 12, quantumSummary: 0x00000102)
        XCTAssertTrue(store.save(a))
        let attrs = try? FileManager.default.attributesOfItem(atPath: store.fileURL.path)
        XCTAssertEqual((attrs?[.size] as? NSNumber)?.intValue, 128)
        XCTAssertFalse(FileManager.default.fileExists(atPath: store.temporaryURL.path), "tmp is renamed, never left")
        XCTAssertEqual(store.load(), a)
        // An invalid snapshot never replaces a valid file.
        var bad = a; bad.energy = 99
        XCTAssertFalse(store.save(bad))
        XCTAssertEqual(store.load(), a)
        // Truncated or corrupt final file is refused; a later valid save repairs it.
        try? Data([1, 2, 3]).write(to: store.fileURL)
        XCTAssertNil(store.load())
        let b = SimplexSnapshot(wallMillis: 456, rng: 7, dimension: 4.0, dimensionVelocity: -0.1, energy: 2.2,
                                angles: [0, 1, 2, 3, 4, 5], omega: [0, 0, 0, 0, 0, 0], strokePhase: [0, 0, 0, 0, 0, 0],
                                nextOrganism: 1, quantumSeed: 2, quantumSummary: 0)
        let persistence = SimplexPersistence(store: store)
        let done = expectation(description: "background save")
        persistence.write(b) { ok in
            XCTAssertTrue(ok)
            done.fulfill()
        }
        wait(for: [done], timeout: 3)
        persistence.flush()
        XCTAssertEqual(persistence.load(), b)
    }

    // MARK: S3 offline cooling

    func testOfflineCoolingIsAnalyticMonotonicAndFinite() {
        let start = SimplexSnapshot(wallMillis: 1000, rng: 5, dimension: 4.6, dimensionVelocity: 0.8, energy: 3.0,
                                    angles: [0.1, -0.2, 0.3, -0.4, 0.5, -0.6],
                                    omega: [2.0, -1.5, 0.8, -0.4, 0.2, -0.1],
                                    strokePhase: [0.1, 0.2, 0.3, 0.4, 0.5, 0.6],
                                    emissionAccumulator: 0.7, nextOrganism: 4, quantumSeed: 6, quantumSummary: 7)
        let times: [Double] = [0, 1, 60, 3600, 86400, 1_000_000]
        let cooled = times.map { start.cooled(elapsedSeconds: $0) }
        for c in cooled {
            XCTAssertTrue(c.isValid)
            for v in [c.dimension, c.dimensionVelocity, c.energy] { XCTAssertTrue(v.isFinite) }
            for i in 0..<6 {
                XCTAssertTrue(c.angles[i].isFinite); XCTAssertTrue(c.omega[i].isFinite); XCTAssertTrue(c.strokePhase[i].isFinite)
            }
        }
        for i in 1..<cooled.count {
            XCTAssertLessThanOrEqual(cooled[i].energy, cooled[i - 1].energy)
            if i < 3 { XCTAssertLessThan(cooled[i].energy, cooled[i - 1].energy) }
            XCTAssertLessThanOrEqual(abs(cooled[i].omega[0]), abs(cooled[i - 1].omega[0]))
            XCTAssertGreaterThanOrEqual(cooled[i].dimension, 2.0)
            XCTAssertLessThanOrEqual(cooled[i].dimension, 5.0)
            XCTAssertLessThanOrEqual(cooled[i].dimension, cooled[i - 1].dimension + 1e-4)
        }
        XCTAssertEqual(cooled.last!.dimension, 2, accuracy: 1e-3)
        XCTAssertEqual(cooled.last!.energy, 0, accuracy: 1e-6)
        XCTAssertEqual(cooled.last!.omega[0], 0, accuracy: 1e-4)
        // Closed forms for energy, angular momentum and angle.
        for (t, c) in zip(times, cooled) {
            let e = 3.0 * exp(-0.72 * t)
            XCTAssertEqual(Double(c.energy), e, accuracy: max(1e-4, e * 1e-4))
            let w = 2.0 * exp(-1.05 * t)
            XCTAssertEqual(Double(c.omega[0]), w, accuracy: max(1e-4, w * 1e-4))
            let theta = 0.1 + (2.0 / 1.05) * (1 - exp(-1.05 * t))
            let wrapped = atan2(sin(Double(c.angles[0]) - theta), cos(Double(c.angles[0]) - theta))
            XCTAssertEqual(wrapped, 0, accuracy: 1e-3)
        }
        // Clock rollback clamps elapsed to zero.
        let back = start.cooled(elapsedSeconds: -120)
        XCTAssertEqual(back.energy, start.energy, accuracy: 1e-6)
        XCTAssertEqual(back.angles, start.angles)
        XCTAssertEqual(back.dimension, start.dimension, accuracy: 1e-6)
        // Homogeneous oscillator once E <= 0.38.
        let restful = SimplexSnapshot(wallMillis: 0, dimension: 3.0, dimensionVelocity: 0.5, energy: 0.2)
        for t in [0.5, 2.0, 10.0] {
            let c = restful.cooled(elapsedSeconds: t)
            let x0 = 1.0, v0 = 0.5, a = 1.3, beta = (3.8 - a * a).squareRoot()
            let x = exp(-a * t) * (x0 * cos(beta * t) + ((v0 + a * x0) / beta) * sin(beta * t))
            XCTAssertEqual(Double(c.dimension), max(2.0, 2 + x), accuracy: 1e-4)
        }
    }

    // MARK: S4 geometry

    func testRegularSimplexGeometryForDimensions1To5() {
        // The 1-simplex is the horizontal line segment (-1,0,0,0,0)...(+1,0,0,0,0).
        let line = SimplexGeometry.regularVertices(dimension: 1)
        XCTAssertEqual(line.count, 2)
        XCTAssertEqual(line[0].x, -1, accuracy: 1e-6); XCTAssertEqual(line[1].x, 1, accuracy: 1e-6)
        XCTAssertTrue(line.allSatisfy { $0.y == 0 && $0.z == 0 && $0.w == 0 && $0.v == 0 })
        for d in 1...5 {
            let verts = SimplexGeometry.vertices(dimension: Float(d))
            XCTAssertEqual(verts.count, d + 1)
            XCTAssertTrue(verts.allSatisfy { $0.isFinite })
            let gaps = SimplexGeometry.vertexGaps(verts)
            XCTAssertFalse(gaps.isEmpty)
            let expected = (2.0 * Double(d + 1) / Double(d)).squareRoot()
            for g in gaps {
                XCTAssertGreaterThan(g, 1.0, "vertex gaps never collapse")
                XCTAssertEqual(Double(g), expected, accuracy: 1e-3)
            }
            for v in verts { XCTAssertEqual(Double(v.length), 1.0, accuracy: 1e-3) }
        }
        // Fractional dimension is continuous and finite; extra vertex grows from the lower centroid.
        var prev: [SimplexV5]?
        for step in 0...80 {
            let d = 1.0 + Float(step) * 0.05
            let verts = SimplexGeometry.vertices(dimension: d)
            XCTAssertTrue(verts.allSatisfy { $0.isFinite })
            XCTAssertGreaterThanOrEqual(verts.count, 2)
            let active = min(verts.count, SimplexGeometry.activeVertexCount(dimension: d))
            for g in SimplexGeometry.vertexGaps(Array(verts.prefix(active))) { XCTAssertGreaterThan(g, 0.3) }
            if let prev, prev.count == verts.count {
                for i in 0..<verts.count {
                    let delta = (verts[i] - prev[i]).length
                    XCTAssertLessThan(delta, 0.25)
                }
            }
            prev = verts
        }
        // Chiral target and nozzle reaches.
        let tri = SimplexGeometry.vertices(dimension: 2)
        let target = SimplexGeometry.chiralTarget(vertices: tri, index: 0)
        let expected = tri[0] + (tri[2] - tri[0]) * 0.75 - tri[1] * 0.145
        XCTAssertEqual((target - expected).length, 0, accuracy: 1e-5)
        XCTAssertEqual(SimplexGeometry.nozzleReach(vertexCount: 3), 1.0, accuracy: 1e-6)
        XCTAssertEqual(SimplexGeometry.nozzleReach(vertexCount: 4), 1.0, accuracy: 1e-6)
        XCTAssertEqual(SimplexGeometry.nozzleReach(vertexCount: 5), 0.68, accuracy: 1e-6)
        XCTAssertEqual(SimplexGeometry.catcherAdvance(count: 3), 1)
        XCTAssertEqual(SimplexGeometry.catcherAdvance(count: 4), 1)
        XCTAssertEqual(SimplexGeometry.catcherAdvance(count: 5), 2)
        XCTAssertEqual(SimplexGeometry.catcherAdvance(count: 6), 1)
        // Givens rotations preserve length.
        let p = SimplexV5(x: 0.3, y: -0.4, z: 0.5, w: -0.2, v: 0.1)
        let rotated = SimplexGeometry.rotate(p, angles: [0.4, -0.3, 0.8, 0.2, -0.6, 0.9])
        XCTAssertEqual(rotated.length, p.length, accuracy: 1e-4)
    }

    func testTailPointIsContinuousAcrossDimension4And5() {
        // Crossing d = 4 -> 4+ and d = 5- -> 5 must not jump any outer-arm tail.
        let v4 = SimplexGeometry.vertices(dimension: 4.0)
        let b4 = SimplexGeometry.baseVertexCount(dimension: 4.0, total: v4.count)
        let v4p = SimplexGeometry.vertices(dimension: 4.001)
        let b4p = SimplexGeometry.baseVertexCount(dimension: 4.001, total: v4p.count)
        for i in 0..<5 {
            let tA = SimplexGeometry.tailPoint(vertices: v4, index: i, base: b4)
            let tB = SimplexGeometry.tailPoint(vertices: v4p, index: i, base: b4p)
            XCTAssertLessThan((tB - tA).length, 1e-3, "no tail jump crossing d = 4 for vertex \(i)")
        }
        let v5m = SimplexGeometry.vertices(dimension: 4.999)
        let b5m = SimplexGeometry.baseVertexCount(dimension: 4.999, total: v5m.count)
        let v5 = SimplexGeometry.vertices(dimension: 5.0)
        let b5 = SimplexGeometry.baseVertexCount(dimension: 5.0, total: v5.count)
        for i in 0..<6 {
            let tA = SimplexGeometry.tailPoint(vertices: v5m, index: i, base: b5m)
            let tB = SimplexGeometry.tailPoint(vertices: v5, index: i, base: b5)
            XCTAssertLessThan((tB - tA).length, 1e-3, "no tail jump crossing d = 5 for vertex \(i)")
        }
    }

    // MARK: Differential longitudinal illumination (owner 2026-12-19: "The whole stroke looks evenly lit. That's not right.")

    func testStrokeIsLitOnlyWhereABoundQuantumPulses() {
        // An arm with no bound quantum is lit nowhere: a true 0.0 baseline across all 8 samples.
        XCTAssertEqual(SimplexPhysics.armSamples(hits: []), [Float](repeating: 0, count: 8))
        // A quantum at u = 0.5 lights its own section far above both ends of the arm.
        let lit = SimplexPhysics.armSamples(hits: [(u: 0.5, e: 0.75)])
        let mid = (lit[3] + lit[4]) * 0.5
        XCTAssertGreaterThan(mid, lit[0] + 0.6)
        XCTAssertGreaterThan(mid, lit[7] + 0.6)
        XCTAssertLessThan(lit[0], 0.1, "the lifted tail stays at rest")
        XCTAssertLessThan(lit[7], 0.1, "the loaded end stays at rest")
        // Most of the arm stays dark: at most half of the 8 samples glow (a localized wave packet, not an evenly lit
        // tube) and the outer samples stay below 0.1.
        XCTAssertLessThanOrEqual(lit.filter { $0 > 0.4 }.count, 4)
        XCTAssertGreaterThanOrEqual(lit.filter { $0 < 0.1 }.count, 4)
        // Deep resting Verdigris (#046E74) vs hot crest: the lit spine is at least 2.2x brighter than the resting one.
        let rest = SimplexStrokeProfile.coreColor(energy: 0, along: 0.3)
        XCTAssertEqual(rest.r, 4.0 / 255, accuracy: 4.0 / 255)
        XCTAssertEqual(rest.g, 0x6E / 255.0, accuracy: 1e-3)
        XCTAssertEqual(rest.b, 0x74 / 255.0, accuracy: 1e-3)
        let crest = SimplexStrokeProfile.coreColor(energy: 2.2, along: 0.3)
        XCTAssertGreaterThanOrEqual(crest.luminance, 2.2 * rest.luminance)
        // Section 15 holds at rest and at the crest.
        for e: Float in [0, 0.5, 1, 2.2] {
            XCTAssertGreaterThan(SimplexStrokeProfile.color(radius: 0, energy: e, along: 0.3).luminance,
                                 SimplexStrokeProfile.color(radius: 0.72, energy: e, along: 0.3).luminance + 0.02)
        }
    }

    func testBoundQuantumOnOneArmLeavesOtherArmsAtRestInRenderedFrame() throws {
        let physics = SimplexPhysics(mode: .playing)
        for _ in 0..<(120 * 4) { physics.advance(by: 1 / 120) }
        let frame = physics.makeFrame(time: 4, surfaceSize: CGSize(width: 393, height: 852), surfaceScale: 2,
                                      camera: SimplexCameraPose(center: CGPoint(x: 196, y: 400), radius: 96, dockT: 0, washAlpha: 1),
                                      anchorRect: CGRect(x: 18, y: 774, width: 44, height: 44), anchorVisible: true, reduceMotion: false)
        func peak(_ s: SimplexStrokeInstance) -> Float { max(s.samplesA.max(), s.samplesB.max()) }
        func floorE(_ s: SimplexStrokeInstance) -> Float { min(s.samplesA.min(), s.samplesB.min()) }
        XCTAssertGreaterThan(frame.strokes.count, 4)
        XCTAssertTrue(frame.strokes.contains { floorE($0) == 0 }, "some strokes rest at a true 0.0")
        XCTAssertFalse(frame.strokes.allSatisfy { floorE($0) > 0.05 }, "no stroke baseline is lit uniformly")
        // Differential: within every stroke the lit section is a minority of the arm.
        for s in frame.strokes where peak(s) > 0.5 {
            let all = [s.samplesA.x, s.samplesA.y, s.samplesA.z, s.samplesA.w, s.samplesB.x, s.samplesB.y, s.samplesB.z, s.samplesB.w]
            XCTAssertLessThan(all.filter { $0 > 0.3 * peak(s) }.count, 8, "the pulse never lights the whole arm")
        }
    }

    // MARK: S5 Section 15 luminance invariant

    func testSection15LuminanceInvariantAcrossEnergyAndArc() {
        for eStep in 0...12 {
            let energy = Float(eStep) * 0.25 // E in [0, 3]
            for sStep in 0...20 {
                let s = Float(sStep) / 20
                let spine = SimplexStrokeProfile.color(radius: 0, energy: energy, along: s)
                let rim = SimplexStrokeProfile.color(radius: 0.72, energy: energy, along: s)
                XCTAssertEqual(spine.a, SimplexStrokeProfile.coreAlpha, accuracy: 1e-5)
                XCTAssertGreaterThan(spine.luminance, rim.luminance + 0.02,
                                     "section 15: spine r=0 must be strictly brighter than darkened rim r=0.72 (E=\(energy), s=\(s))")
                // The painted edge is a translucent Pine-Teal, never an opaque black ink stroke.
                XCTAssertLessThan(rim.a, 0.75)
                XCTAssertGreaterThan(rim.a, 0.30)
                XCTAssertGreaterThan(rim.luminance, 0.005)
            }
        }
        // Higher energy lifts the luminous core; the rim stays dark.
        let rest = SimplexStrokeProfile.color(radius: 0, energy: 0, along: 0.3)
        let lit = SimplexStrokeProfile.color(radius: 0, energy: 3, along: 0.3)
        XCTAssertGreaterThan(lit.luminance, rest.luminance)
        let rimRest = SimplexStrokeProfile.color(radius: 0.72, energy: 0, along: 0.3)
        let rimLit = SimplexStrokeProfile.color(radius: 0.72, energy: 3, along: 0.3)
        XCTAssertLessThan(rimLit.luminance, 0.12)
        XCTAssertLessThan(rimLit.luminance, rimRest.luminance + 0.08)
        // Soft atmospheric alpha: broad Gaussian-like feather, monotone, continuous, zero at r = 1.30 (no cel step).
        XCTAssertEqual(SimplexStrokeProfile.alpha(radius: 1.30), 0, accuracy: 1e-6)
        XCTAssertEqual(SimplexStrokeProfile.alpha(radius: 0.40), 0.94, accuracy: 1e-5)
        var previous = SimplexStrokeProfile.alpha(radius: 0)
        var previousColor = SimplexStrokeProfile.color(radius: 0, energy: 1, along: 0.5)
        for step in 1...150 {
            let r = Float(step) * 0.01
            let a = SimplexStrokeProfile.alpha(radius: r)
            XCTAssertLessThanOrEqual(a, previous + 1e-6, "alpha never rises with radius (r=\(r))")
            XCTAssertLessThan(previous - a, 0.06, "alpha feathers continuously, no hard cutoff (r=\(r))")
            let c = SimplexStrokeProfile.color(radius: r, energy: 1, along: 0.5)
            XCTAssertLessThan(abs(c.g - previousColor.g), 0.035, "colour gradient is continuous (r=\(r))")
            previous = a; previousColor = c
        }
        XCTAssertGreaterThan(SimplexStrokeProfile.alpha(radius: 0.72), 0.45)
        XCTAssertLessThan(SimplexStrokeProfile.alpha(radius: 1.0), 0.26)
        // Triadic palette anchors (Section 16).
        XCTAssertEqual(SimplexPalette.chardonnayLight.r, 245.0 / 255, accuracy: 1e-3)
        XCTAssertEqual(SimplexPalette.chardonnayLight.g, 219.0 / 255, accuracy: 1e-3)
        XCTAssertEqual(SimplexPalette.cinnabarDeep.r, 143.0 / 255, accuracy: 1e-3)
    }

    // MARK: S6 launch-to-dock trajectory

    func testLaunchToDockContinuityTargetAndRetarget() {
        let size = CGSize(width: 390, height: 844)
        let target = CGRect(x: 20, y: 800, width: 36, height: 36)
        var solver = SimplexTrajectorySolver(surfaceSize: size)
        let first = solver.pose(at: 0, targetRect: target, generation: 1, reduceMotion: false)
        XCTAssertEqual(first.center.x, 195, accuracy: 1)
        XCTAssertEqual(first.center.y, 844 * 0.50, accuracy: 1)
        XCTAssertEqual(first.radius, CGFloat(0.34 * 390), accuracy: 1)
        XCTAssertEqual(first.dockT, 0, accuracy: 1e-4)
        XCTAssertEqual(first.washAlpha, 1, accuracy: 1e-4)

        // Dense sampling: scale/position/alpha smooth and timeout hits exact target rect.
        var previous = first
        var previousVel = CGPoint.zero
        for step in 1...190 {
            let t = Double(step) * 0.01
            let p = solver.pose(at: t, targetRect: target, generation: 1, reduceMotion: false)
            let dt = 0.01
            let vel = CGPoint(x: (p.center.x - previous.center.x) / CGFloat(dt), y: (p.center.y - previous.center.y) / CGFloat(dt))
            if step > 1 {
                let accel = hypot(vel.x - previousVel.x, vel.y - previousVel.y)
                XCTAssertLessThan(accel, 6000, "position stays C1 across the flight (t=\(t))")
            }
            XCTAssertTrue(p.radius > 1 && p.radius < 1000)
            XCTAssertGreaterThanOrEqual(p.dockT, previous.dockT - 1e-5)
            XCTAssertLessThanOrEqual(p.washAlpha, previous.washAlpha + 1e-5)
            previous = p; previousVel = vel
        }
        let docked = solver.pose(at: 1.9, targetRect: target, generation: 1, reduceMotion: false)
        XCTAssertEqual(docked.center.x, target.midX, accuracy: 1e-3)
        XCTAssertEqual(docked.center.y, target.midY, accuracy: 1e-3)
        XCTAssertEqual(docked.radius, SimplexTrajectorySolver.dockRadius(for: target), accuracy: 1e-3)
        XCTAssertEqual(docked.dockT, 1, accuracy: 1e-5)
        XCTAssertEqual(docked.washAlpha, 0, accuracy: 1e-5)
        // After dock the camera follows the anchor rect exactly.
        let moved = CGRect(x: 120, y: 780, width: 36, height: 36)
        let followed = solver.pose(at: 3.0, targetRect: moved, generation: 2, reduceMotion: false)
        XCTAssertEqual(followed.center.x, moved.midX, accuracy: 1e-3)
        XCTAssertEqual(followed.center.y, moved.midY, accuracy: 1e-3)

        // Mid-flight retarget keeps position and velocity continuous and still reaches the new rect at the end.
        var retarget = SimplexTrajectorySolver(surfaceSize: size)
        _ = retarget.pose(at: 0, targetRect: target, generation: 1, reduceMotion: false)
        let beforeA = retarget.pose(at: 0.8 - 1e-4, targetRect: target, generation: 1, reduceMotion: false)
        let atChange = retarget.pose(at: 0.8, targetRect: target, generation: 1, reduceMotion: false)
        let vxBefore = (atChange.center.x - beforeA.center.x) / 1e-4
        let vyBefore = (atChange.center.y - beforeA.center.y) / 1e-4
        let newTarget = CGRect(x: 200, y: 700, width: 40, height: 40)
        let a1 = retarget.pose(at: 0.8 + 1e-4, targetRect: newTarget, generation: 2, reduceMotion: false)
        let a2 = retarget.pose(at: 0.8 + 2e-4, targetRect: newTarget, generation: 2, reduceMotion: false)
        let jump = hypot(a1.center.x - atChange.center.x, a1.center.y - atChange.center.y)
        XCTAssertLessThan(jump, 2.0, "no position jump at retarget")
        let vxAfter = (a2.center.x - a1.center.x) / 1e-4
        let vyAfter = (a2.center.y - a1.center.y) / 1e-4
        XCTAssertEqual(Double(vxAfter), Double(vxBefore), accuracy: max(5, abs(Double(vxBefore)) * 0.05))
        XCTAssertEqual(Double(vyAfter), Double(vyBefore), accuracy: max(5, abs(Double(vyBefore)) * 0.05))
        let retargetedEnd = retarget.pose(at: 1.9, targetRect: newTarget, generation: 2, reduceMotion: false)
        XCTAssertEqual(retargetedEnd.center.x, newTarget.midX, accuracy: 1e-3)
        XCTAssertEqual(retargetedEnd.center.y, newTarget.midY, accuracy: 1e-3)
        XCTAssertEqual(retargetedEnd.dockT, 1, accuracy: 1e-5)

        // B2: a mid-flight retarget at t = 0.9 s and a second at t = 1.3 s never reset dockT or
        // washAlpha: dockT is monotonically non-decreasing [0,1] and washAlpha monotonically
        // non-increasing [1,0] before, at and after each retarget.
        var monotonic = SimplexTrajectorySolver(surfaceSize: size)
        let secondTarget = CGRect(x: 200, y: 700, width: 40, height: 40)
        let thirdTarget = CGRect(x: 60, y: 760, width: 32, height: 32)
        var prevDockT: Float = -1
        var prevWash: Float = 2
        for step in 0...380 {
            let t = Double(step) * 0.005
            let rect: CGRect = t >= 1.3 ? thirdTarget : (t >= 0.9 ? secondTarget : target)
            let gen: UInt64 = t >= 1.3 ? 3 : (t >= 0.9 ? 2 : 1)
            let p = monotonic.pose(at: t, targetRect: rect, generation: gen, reduceMotion: false)
            XCTAssertGreaterThanOrEqual(p.dockT, prevDockT - 1e-5, "dockT never decreases (t=\(t))")
            XCTAssertLessThanOrEqual(p.washAlpha, prevWash + 1e-5, "washAlpha never increases (t=\(t))")
            XCTAssertEqual(p.dockT, Float(1 - p.washAlpha), accuracy: 1e-4, "washAlpha tracks 1 - dockT (t=\(t))")
            if t > 0.9 && t < 1.3 {
                XCTAssertGreaterThan(p.dockT, 0.0, "dockT continues from retarget progress instead of resetting (t=\(t))")
            }
            if t > 1.3 {
                XCTAssertGreaterThan(p.dockT, 0.0, "dockT continues after the second retarget (t=\(t))")
            }
            prevDockT = p.dockT
            prevWash = p.washAlpha
        }
        XCTAssertEqual(prevDockT, 1, accuracy: 1e-5)
        XCTAssertEqual(prevWash, 0, accuracy: 1e-5)

        // A missing anchor holds the current camera instead of resetting the simulation.
        var missing = SimplexTrajectorySolver(surfaceSize: size)
        _ = missing.pose(at: 0, targetRect: target, generation: 1, reduceMotion: false)
        let mid = missing.pose(at: 0.7, targetRect: target, generation: 1, reduceMotion: false)
        let held = missing.pose(at: 0.71, targetRect: nil, generation: 2, reduceMotion: false)
        XCTAssertEqual(held.center.x, mid.center.x, accuracy: 0.5)
        XCTAssertEqual(held.center.y, mid.center.y, accuracy: 0.5)
        XCTAssertEqual(held.radius, mid.radius, accuracy: 0.5)

        // Reduce Motion: no flight, docked still pose.
        var calm = SimplexTrajectorySolver(surfaceSize: size)
        let calmPose = calm.pose(at: 0, targetRect: target, generation: 1, reduceMotion: true)
        XCTAssertEqual(calmPose.center.x, target.midX, accuracy: 1e-3)
        XCTAssertEqual(calmPose.center.y, target.midY, accuracy: 1e-3)
        XCTAssertEqual(calmPose.dockT, 1, accuracy: 1e-5)
        XCTAssertEqual(calmPose.washAlpha, 0, accuracy: 1e-5)
    }

    // MARK: S6b / S13 loading zoom-out and the loading -> docked hand-over

    func testLoadingZoomsOutSmoothlyFromOversizedStartToHeroThenHolds() {
        let size = CGSize(width: 390, height: 844)
        let target = CGRect(x: 20, y: 800, width: 36, height: 36)
        let hero = SimplexTrajectorySolver.heroPose(size)
        let startRadius = SimplexTrajectorySolver.launchStartRadius(size)
        XCTAssertEqual(hero.radius, CGFloat(0.34 * 390), accuracy: 1e-3)
        XCTAssertEqual(startRadius, CGFloat(0.34 * 390 * 2.55), accuracy: 1e-3)
        XCTAssertEqual(hero.center.x, 195, accuracy: 1e-6)
        XCTAssertEqual(hero.center.y, 422, accuracy: 1e-6)
        var solver = SimplexTrajectorySolver(surfaceSize: size)
        var previousRadius = CGFloat.infinity
        var previousLog = 0.0
        var previousSlope = -Double.infinity
        for step in 0...400 {
            let t = Double(step) * 0.01
            // A valid anchor rect is known the whole time, yet the flight never starts while loading.
            let p = solver.pose(at: t, targetRect: target, generation: 1, reduceMotion: false, phase: .loading)
            XCTAssertEqual(p.dockT, 0, accuracy: 1e-5, "loading keeps dockT at 0 (t=\(t))")
            XCTAssertEqual(p.washAlpha, 1, accuracy: 1e-5, "loading keeps washAlpha at 1 (t=\(t))")
            XCTAssertEqual(p.center.x, hero.center.x, accuracy: 1e-6)
            XCTAssertEqual(p.center.y, hero.center.y, accuracy: 1e-6)
            XCTAssertEqual(solver.trajectoryPhase, .launchHold)
            if step == 0 {
                XCTAssertEqual(p.radius, startRadius, accuracy: 1e-3, "t = 0 starts oversized, larger than the frame")
            }
            XCTAssertLessThanOrEqual(p.radius, previousRadius + 1e-9, "zoom only goes OUT (t=\(t))")
            if t < SimplexTrajectorySolver.launchZoomDuration - 0.02 {
                XCTAssertLessThan(p.radius, previousRadius, "actively zooming out, never frozen (t=\(t))")
            }
            let lg = log(Double(p.radius))
            if step > 0 {
                let slope = (lg - previousLog) / 0.01
                XCTAssertGreaterThanOrEqual(slope, previousSlope - 1e-6, "ease-out: the zoom only decelerates (t=\(t))")
                previousSlope = slope
            }
            previousLog = lg
            previousRadius = p.radius
        }
        let mid = SimplexTrajectorySolver.loadingPose(elapsed: 0.7, size: size, reduceMotion: false).pose
        XCTAssertGreaterThan(mid.radius, hero.radius * 1.05)
        XCTAssertLessThan(mid.radius, startRadius * 0.9)
        let end = solver.pose(at: 4.0, targetRect: target, generation: 1, reduceMotion: false, phase: .loading)
        XCTAssertEqual(end.radius, hero.radius, accuracy: 1e-3, "holds the centered hero once the zoom-out finishes")
        // Reduce Motion skips the oversized zoom.
        var calm = SimplexTrajectorySolver(surfaceSize: size)
        let calmPose = calm.pose(at: 0, targetRect: target, generation: 1, reduceMotion: true, phase: .loading)
        XCTAssertEqual(calmPose.radius, hero.radius, accuracy: 1e-3)
        XCTAssertEqual(calmPose.dockT, 0, accuracy: 1e-6)
    }

    func testLoadingToDockedHandOverIsC1ForAnyLoadingDuration() {
        let size = CGSize(width: 393, height: 852)
        let target = CGRect(x: 18, y: 774, width: 44, height: 44)
        for handOver in [0.5, 1.2, 1.8, 5.0] {
            var solver = SimplexTrajectorySolver(surfaceSize: size)
            let dt = 1.0 / 120.0
            var t = 0.0
            var last = solver.pose(at: 0, targetRect: target, generation: 1, reduceMotion: false, phase: .loading)
            while t < handOver - 1e-9 {
                t += dt
                last = solver.pose(at: t, targetRect: target, generation: 1, reduceMotion: false, phase: .loading)
            }
            let live = SimplexTrajectorySolver.loadingPose(elapsed: t, size: size, reduceMotion: false)
            XCTAssertEqual(last.radius, live.pose.radius, accuracy: 1e-6)
            // Phase flips to .docked: the first flight frame is the exact live loading pose.
            let first = solver.pose(at: t, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
            XCTAssertEqual(solver.trajectoryPhase, .flying)
            XCTAssertEqual(first.center.x, live.pose.center.x, accuracy: 1e-3, "no jump at \(handOver) s")
            XCTAssertEqual(first.center.y, live.pose.center.y, accuracy: 1e-3)
            XCTAssertEqual(first.radius, live.pose.radius, accuracy: 1e-3)
            XCTAssertEqual(first.dockT, 0, accuracy: 1e-6)
            XCTAssertEqual(first.washAlpha, 1, accuracy: 1e-6)
            // Radial velocity (d log R / dt) is continuous across the hand-over.
            let h = 0.002
            let before = SimplexTrajectorySolver.loadingPose(elapsed: t - h, size: size, reduceMotion: false).pose
            let after = solver.pose(at: t + h, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
            let slopeBefore = (log(Double(live.pose.radius)) - log(Double(before.radius))) / h
            let slopeAfter = (log(Double(after.radius)) - log(Double(first.radius))) / h
            XCTAssertEqual(slopeAfter, slopeBefore, accuracy: max(0.12, abs(slopeBefore) * 0.12),
                           "radial velocity stays continuous (hand-over at \(handOver) s)")
            // The flight dissolves the wash monotonically and lands exactly on the dock rect after 1.35 s.
            XCTAssertEqual(solver.duration, 1.35, accuracy: 1e-9)
            var previous = first
            for step in 1...Int(1.35 / dt) {
                let p = solver.pose(at: t + Double(step) * dt, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
                XCTAssertGreaterThanOrEqual(p.dockT, previous.dockT - 1e-6)
                XCTAssertLessThanOrEqual(p.washAlpha, previous.washAlpha + 1e-6)
                XCTAssertTrue(p.radius.isFinite && p.radius > 1)
                previous = p
            }
            let end = solver.pose(at: t + 1.36, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
            XCTAssertEqual(end.center.x, target.midX, accuracy: 1e-3)
            XCTAssertEqual(end.center.y, target.midY, accuracy: 1e-3)
            XCTAssertEqual(end.radius, SimplexTrajectorySolver.dockRadius(for: target), accuracy: 1e-3)
            XCTAssertEqual(end.dockT, 1, accuracy: 1e-5)
            XCTAssertEqual(end.washAlpha, 0, accuracy: 1e-5)
            XCTAssertEqual(solver.trajectoryPhase, .docked)
        }
        // A direct boot into .docked starts one smooth flight from the hero pose, never snapping.
        var direct = SimplexTrajectorySolver(surfaceSize: size)
        let hero = SimplexTrajectorySolver.heroPose(size)
        let d0 = direct.pose(at: 0, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        XCTAssertEqual(d0.center.x, hero.center.x, accuracy: 1e-3)
        XCTAssertEqual(d0.radius, hero.radius, accuracy: 1e-3)
        XCTAssertEqual(d0.washAlpha, 1, accuracy: 1e-5)
        let dMid = direct.pose(at: 0.68, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        XCTAssertGreaterThan(dMid.dockT, 0.1)
        XCTAssertLessThan(dMid.dockT, 0.9)
        // A mid-flight retarget after a loading hand-over stays C1 and monotone.
        var retarget = SimplexTrajectorySolver(surfaceSize: size)
        _ = retarget.pose(at: 0, targetRect: target, generation: 1, reduceMotion: false, phase: .loading)
        _ = retarget.pose(at: 0.9, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        let a = retarget.pose(at: 1.3, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        let moved = CGRect(x: 40, y: 760, width: 44, height: 44)
        let b = retarget.pose(at: 1.3 + 1e-4, targetRect: moved, generation: 2, reduceMotion: false, phase: .docked)
        XCTAssertLessThan(hypot(a.center.x - b.center.x, a.center.y - b.center.y), 1.0)
        XCTAssertGreaterThanOrEqual(b.dockT, a.dockT - 1e-5)
        XCTAssertLessThanOrEqual(b.washAlpha, a.washAlpha + 1e-5)
    }

    func testLaunchRevealStartsWithoutSimplexAndFadesIn() {
        let size = CGSize(width: 440, height: 956)
        let p0 = SimplexTrajectorySolver.loadingPose(elapsed: 0, size: size, reduceMotion: false).pose
        XCTAssertEqual(p0.washAlpha, 1, accuracy: 1e-5)
        XCTAssertEqual(p0.figureAlpha, 0, accuracy: 1e-5)
        let pMid = SimplexTrajectorySolver.loadingPose(elapsed: SimplexTrajectorySolver.launchRevealDuration * 0.5, size: size, reduceMotion: false).pose
        XCTAssertGreaterThan(pMid.figureAlpha, 0.2)
        XCTAssertLessThan(pMid.figureAlpha, 0.8)
        let pEnd = SimplexTrajectorySolver.loadingPose(elapsed: SimplexTrajectorySolver.launchRevealDuration, size: size, reduceMotion: false).pose
        XCTAssertEqual(pEnd.figureAlpha, 1, accuracy: 1e-5)

        let physics = SimplexPhysics()
        let f0 = physics.makeFrame(time: 0, surfaceSize: size, surfaceScale: 3, camera: p0, anchorRect: .zero, anchorVisible: false, reduceMotion: false)
        XCTAssertEqual(f0.washAlpha, 1, accuracy: 1e-5)
        XCTAssertTrue(f0.strokes.isEmpty, "frame 0 shows pure painted red background with no simplex")
        XCTAssertTrue(f0.freeQuanta.isEmpty)
        XCTAssertTrue(f0.bridges.isEmpty)
        let fEnd = physics.makeFrame(time: 0.4, surfaceSize: size, surfaceScale: 3, camera: pEnd, anchorRect: .zero, anchorVisible: false, reduceMotion: false)
        XCTAssertFalse(fEnd.strokes.isEmpty, "simplex appears cleanly once the animation starts")
    }

    // MARK: S7 canonical-to-restored convergence

    func testRestoreConvergenceRunsInWindowAndStartsAtCanonical() {
        let canonical = SimplexSnapshot.canonicalLaunch(wallMillis: 1000)
        let saved = SimplexSnapshot(wallMillis: 600, rng: 11, dimension: 4.2, dimensionVelocity: 0.3, energy: 2.0,
                                    angles: [0.6, -0.8, 1.1, -0.4, 0.2, 0.5],
                                    omega: [0.7, -0.2, 0.1, 0, 0, 0],
                                    strokePhase: [0.2, 0.4, 0.6, 0.8, 1.0, 1.2],
                                    emissionAccumulator: 0.1, nextOrganism: 2, quantumSeed: 3, quantumSummary: 0)
        let blend = SimplexRestoreBlend(canonical: canonical, restored: saved, startTime: 10, duration: 0.6)
        XCTAssertEqual(blend.duration, 0.6, accuracy: 1e-9)
        XCTAssertGreaterThanOrEqual(blend.duration, 0.45)
        XCTAssertLessThanOrEqual(blend.duration, 0.7)
        XCTAssertEqual(SimplexRestoreBlend(canonical: canonical, restored: saved, startTime: 0, duration: 5).duration, 0.7)
        XCTAssertEqual(SimplexRestoreBlend(canonical: canonical, restored: saved, startTime: 0, duration: 0.1).duration, 0.45)
        let liveAngles = saved.angles
        let atStart = blend.visibleAngles(live: liveAngles, at: 10)
        for i in 0..<6 {
            let diff = SimplexRestoreBlend.wrap(atStart[i] - canonical.angles[i])
            XCTAssertEqual(diff, 0, accuracy: 1e-4, "visible pose starts at canonical")
        }
        XCTAssertEqual(blend.visibleDimension(live: saved.dimension, at: 10), canonical.dimension, accuracy: 1e-3)
        let atEnd = blend.visibleAngles(live: liveAngles, at: 10.6)
        XCTAssertEqual(atEnd, liveAngles)
        XCTAssertEqual(blend.visibleDimension(live: saved.dimension, at: 10.6), saved.dimension, accuracy: 1e-4)
        let mid = blend.fraction(at: 10.3)
        XCTAssertEqual(mid, 0.5, accuracy: 1e-3)
        XCTAssertEqual(SimplexRestoreBlend.smootherstep(0), 0)
        XCTAssertEqual(SimplexRestoreBlend.smootherstep(1), 1)
        XCTAssertEqual(SimplexRestoreBlend.smootherstep(0.5), 0.5, accuracy: 1e-6)

        // Through the physics restore path: cooling is applied, then a 600 ms canonical convergence.
        let physics = SimplexPhysics()
        physics.restore(from: saved, nowWallMillis: saved.wallMillis + 1000, nowSeconds: 20, duration: 0.6)
        let visibleStart = physics.displayedAngles(at: 20)
        for i in 0..<6 {
            let diff = SimplexRestoreBlend.wrap(visibleStart[i] - canonical.angles[i])
            XCTAssertEqual(diff, 0, accuracy: 1e-4)
        }
        let cooledLive = physics.state.angles
        let visibleEnd = physics.displayedAngles(at: 20.6)
        XCTAssertEqual(visibleEnd, cooledLive)
        XCTAssertEqual(Double(physics.state.energy), 2.0 * exp(-0.72), accuracy: 0.02)
    }

    // MARK: S8 physics

    func testPhysicsStaysFiniteAndRespondsToModeTapAndSnapshot() {
        let physics = SimplexPhysics(mode: .playing)
        let beforeTap = physics.state.omega[0]
        physics.applyTap()
        XCTAssertGreaterThan(physics.state.omega[0], beforeTap)
        XCTAssertFalse(physics.quanta.isEmpty)
        for _ in 0..<120 { physics.advance(by: 1.0 / 120.0) }
        let s = physics.state
        XCTAssertTrue(s.isValid)
        for i in 0..<6 {
            XCTAssertTrue(s.angles[i].isFinite); XCTAssertTrue(s.omega[i].isFinite); XCTAssertTrue(s.strokePhase[i].isFinite)
            XCTAssertLessThanOrEqual(abs(s.omega[i]), 3.6 + 1e-4)
        }
        XCTAssertTrue(s.energy >= 0 && s.energy <= 4.2)
        XCTAssertTrue(s.dimension >= 1 && s.dimension <= 5)
        let snap = physics.makeSnapshot(at: 123456)
        XCTAssertTrue(snap.isValid)
        let decoded = SimplexSnapshot.decode(snap.encode())
        XCTAssertEqual(decoded?.angles, snap.angles)
        XCTAssertEqual(decoded?.dimension, snap.dimension)
        // quantum summary packs bound/free counts and aggregate energy.
        let summary = physics.quantumSummary()
        let active = physics.quanta.filter { $0.active }
        XCTAssertEqual(Int(summary & 0xFF), active.filter { $0.phase != 2 }.count)
        XCTAssertEqual(Int((summary >> 8) & 0xFF), active.filter { $0.phase == 2 }.count)

        physics.setMode(.listening)
        physics.setAudioRms(0.7)
        for _ in 0..<60 { physics.advance(by: 1.0 / 60.0) }
        physics.setMode(.thinking)
        for _ in 0..<60 { physics.advance(by: 1.0 / 60.0) }
        physics.setMode(.paused)
        physics.setReduceMotion(true)
        for _ in 0..<60 { physics.advance(by: 1.0 / 60.0) }
        XCTAssertTrue(physics.state.isValid)

        // Frames are finite, carry all four passes' instance data and convert to uniforms.
        let frame = physics.makeFrame(time: 1.0, surfaceSize: CGSize(width: 390, height: 844), surfaceScale: 3,
                                      camera: SimplexTrajectorySolver.heroPose(CGSize(width: 390, height: 844)),
                                      anchorRect: CGRect(x: 20, y: 800, width: 36, height: 36), anchorVisible: true, reduceMotion: false)
        XCTAssertFalse(frame.strokes.isEmpty)
        XCTAssertLessThanOrEqual(frame.strokes.count, 24)
        for stroke in frame.strokes {
            for v in [stroke.p0, stroke.p1, stroke.p2, stroke.p3] { XCTAssertTrue(v.x.isFinite && v.y.isFinite) }
            XCTAssertTrue(stroke.params.x.isFinite && stroke.params.x > 0)
        }
        XCTAssertLessThanOrEqual(frame.bridges.count, 12)
        let u = frame.uniforms
        XCTAssertEqual(u.sizeAndScale.x, 390)
        XCTAssertEqual(u.sizeAndScale.z, 3)
        XCTAssertEqual(u.anchor.z, 36)
        XCTAssertTrue(frame.freeQuanta.allSatisfy { $0.position.x.isFinite && $0.position.y.isFinite })
        XCTAssertTrue(frame.bridges.allSatisfy { $0.a.x.isFinite && $0.b.x.isFinite })
    }

    // MARK: S9 MSL + layouts

    func testGPUStructLayoutsMatchMSLStrides() {
        XCTAssertEqual(MemoryLayout<SimplexUniforms>.stride, 64)
        XCTAssertEqual(MemoryLayout<SimplexStrokeInstance>.stride, 96)
        XCTAssertEqual(MemoryLayout<SimplexQuantumInstance>.stride, 48)
        XCTAssertEqual(MemoryLayout<SimplexBridgeInstance>.stride, 48)
        XCTAssertEqual(MemoryLayout<SimplexStrokeInstance>.alignment, 16)
    }

    func testEmbeddedMSLCompilesAndExposesAllPasses() throws {
        #if canImport(Metal)
        guard let device = MTLCreateSystemDefaultDevice() else {
            throw XCTSkip("no Metal device in this test environment")
        }
        let library: MTLLibrary
        do {
            library = try device.makeLibrary(source: SimplexMetalShaders.source, options: nil)
        } catch {
            XCTFail("MSL source failed to compile: \(error)")
            return
        }
        for name in [SimplexMetalShaders.washVertex, SimplexMetalShaders.washFragment,
                     SimplexMetalShaders.strokeVertex, SimplexMetalShaders.strokeFragment,
                     SimplexMetalShaders.quantumVertex, SimplexMetalShaders.quantumFragment,
                     SimplexMetalShaders.bridgeVertex, SimplexMetalShaders.bridgeFragment] {
            XCTAssertNotNil(library.makeFunction(name: name), "missing MSL function \(name)")
        }
        #else
        throw XCTSkip("Metal is unavailable on this platform")
        #endif
    }

    // MARK: S10b menu decoupled from Simplex (K18 G1, design 2026-12-20 4.1)

    func testSameModePropsChangeWithZeroImpulseLeavesPhysicsModeAndDimensionUnchanged() {
        // The app no longer emits mode "menu" or an impulse for the menu layer: publishing a props change from playing to
        // playing with impulse 0 must not call applyTap() and must keep mode and dimension. The .menu enum case stays for
        // backward compatibility with saved/test props.
        XCTAssertEqual(SimplexMode.from("menu"), .menu)
        let mailbox = SimplexMailbox()
        let before = SimplexViewProps(phase: "docked", mode: "playing", impulse: 0, reduceMotion: false)
        let after = SimplexViewProps(phase: "docked", mode: "playing", impulse: 0, reduceMotion: false)
        mailbox.publishProps(before)
        mailbox.publishProps(after)
        let held = mailbox.snapshot().props
        XCTAssertEqual(held, after)
        XCTAssertEqual(held.impulse, 0)
        XCTAssertEqual(SimplexMode.from(held.mode), .playing)
        let physics = SimplexPhysics(mode: .playing)
        physics.setAudioRms(0)
        for _ in 0..<120 { physics.advance(by: 1.0 / 60.0) }
        let dimBefore = physics.state.dimension, omegaBefore = physics.state.omega[0]
        if held.impulse != before.impulse { physics.applyTap() }
        physics.setReduceMotion(held.reduceMotion)
        physics.setMode(SimplexMode.from(held.mode))
        XCTAssertEqual(physics.mode, .playing)
        XCTAssertEqual(physics.state.dimension, dimBefore, accuracy: 1e-6)
        XCTAssertEqual(physics.state.omega[0], omegaBefore, accuracy: 1e-6)
    }

    // MARK: S10 mailbox

    func testMailboxKeepsLatestValuesThreadSafely() {
        let mailbox = SimplexMailbox()
        mailbox.publishProps(SimplexViewProps(phase: "loading", mode: "loading", impulse: 0, reduceMotion: false))
        XCTAssertEqual(mailbox.snapshot().props.phase, "loading")
        DispatchQueue.concurrentPerform(iterations: 200) { i in
            mailbox.publishGeometry(rect: CGRect(x: i, y: i, width: 36, height: 36), scale: 3, visible: true)
            mailbox.publishProps(SimplexViewProps(phase: i % 2 == 0 ? "loading" : "docked", mode: "playing", impulse: i, reduceMotion: i % 3 == 0))
            _ = mailbox.snapshot()
        }
        let snap = mailbox.snapshot()
        XCTAssertEqual(snap.geometry.rect.width, 36)
        XCTAssertEqual(snap.geometry.scale, 3)
        XCTAssertTrue(snap.geometry.visible)
        XCTAssertEqual(snap.props.mode, "playing")
        mailbox.requestSave()
        mailbox.requestPauseAfterSave()
        XCTAssertTrue(mailbox.snapshot().pauseRequested)
        XCTAssertEqual(mailbox.snapshot().saveRequests, 2)
        mailbox.requestResume()
        XCTAssertFalse(mailbox.snapshot().pauseRequested)
        XCTAssertEqual(mailbox.snapshot().resumeRequests, 1)
    }

    // MARK: S11 Build 14 two-arm Tetramark geometry (prototype tetramark-simplex-lab)

    private func flatPhysics(dimension: Float = 2.0, mode: SimplexMode = .paused) -> SimplexPhysics {
        let snapshot = SimplexSnapshot(wallMillis: 0, rng: 0x9E37_79B9_7F4A_7C15, dimension: dimension,
                                       dimensionVelocity: 0, energy: 0.12)
        return SimplexPhysics(state: snapshot, mode: mode)
    }

    func testFlatTetramarkIsTwoSeparateGentlyBowedArmsPerVertexWithApexUpAndOpenGap() {
        let size = CGSize(width: 390, height: 844)
        let hero = SimplexTrajectorySolver.heroPose(size)
        let physics = flatPhysics()
        let frame = physics.makeFrame(time: 0, surfaceSize: size, surfaceScale: 3, camera: hero,
                                      anchorRect: CGRect(x: 20, y: 800, width: 36, height: 36), anchorVisible: true,
                                      reduceMotion: false)
        // d = 2: exactly 3 outer + 3 inner arms; no chords, no off-plane distortion.
        XCTAssertEqual(frame.strokes.count, 6)
        XCTAssertTrue(frame.strokes.allSatisfy { $0.extra.z == 0 })
        let r = Double(hero.radius)
        let edge = r * 3.0.squareRoot()
        func pt(_ v: SIMD2<Float>) -> (Double, Double) { (Double(v.x), Double(v.y)) }
        var outer: [SimplexStrokeInstance] = []
        var inner: [SimplexStrokeInstance] = []
        for stroke in frame.strokes {
            let (x0, y0) = pt(stroke.p0), (x1, y1) = pt(stroke.p1), (x2, y2) = pt(stroke.p2), (x3, y3) = pt(stroke.p3)
            let chord = hypot(x3 - x0, y3 - y0)
            // Never a hairpin: both control legs advance along the arm (the tangent never reverses).
            let c = ((x3 - x0) / chord, (y3 - y0) / chord)
            for (ax, ay) in [(x1 - x0, y1 - y0), (x2 - x1, y2 - y1), (x3 - x2, y3 - y2)] {
                XCTAssertGreaterThan(ax * c.0 + ay * c.1, 0.05 * chord, "tangent never reverses")
            }
            // Gentle single arc: control points sit at 1/3 and 2/3 with a 2.5%...4.5% (+-slack) perpendicular bow.
            let nx = -c.1, ny = c.0
            let sway1 = (x1 - (x0 + (x3 - x0) / 3)) * nx + (y1 - (y0 + (y3 - y0) / 3)) * ny
            let sway2 = (x2 - (x0 + (x3 - x0) * 2 / 3)) * nx + (y2 - (y0 + (y3 - y0) * 2 / 3)) * ny
            XCTAssertEqual(sway1, sway2, accuracy: 1e-3, "one single-arc bow, never an S or a stub")
            XCTAssertLessThan(abs(sway1), 0.046 * chord)
            XCTAssertGreaterThan(abs(sway1), 0.020 * chord)
            if abs(chord - hypot(0.75 * edge, 0.145 * r)) < 3 { outer.append(stroke) } else if abs(chord - r) < 3 { inner.append(stroke) }
        }
        XCTAssertEqual(outer.count, 3, "outer arms sweep three quarters of an edge and lift outward")
        XCTAssertEqual(inner.count, 3, "inner arms meet at the center point with soft opacity fade")
        XCTAssertTrue(outer.allSatisfy { $0.params.y > 0 }, "outer arms orient lifted tail at u=0, loaded corner at u=1")
        XCTAssertTrue(inner.allSatisfy { $0.params.y < 0 }, "inner arms orient loaded corner at u=0, fading center origin at u=1")
        // Apex points UP (smallest y) straight above the center, bottom vertices below it.
        let corners = outer.map { pt($0.p3) }
        let apex = corners.min { $0.1 < $1.1 }!
        XCTAssertEqual(apex.0, Double(hero.center.x), accuracy: 1.5)
        XCTAssertEqual(apex.1, Double(hero.center.y) - r, accuracy: 1.5)
        XCTAssertEqual(corners.filter { $0.1 > Double(hero.center.y) }.count, 2)
        // The brush lifts a quarter-edge early and 0.145 radii outside the face.
        for arm in outer {
            let tail = pt(arm.p0)
            let nearest = corners.map { hypot($0.0 - tail.0, $0.1 - tail.1) }.min()!
            XCTAssertEqual(nearest, hypot(0.25 * edge, 0.145 * r), accuracy: 1.5, "open gap at each vertex")
        }
        // Each inner arm starts at the corner where an outer arm ends and opens beyond the 30-degree bisector.
        for arm in inner {
            let start = pt(arm.p0)
            let owner = outer.first { hypot(Double($0.p3.x) - start.0, Double($0.p3.y) - start.1) < 0.5 }
            XCTAssertNotNil(owner, "inner arm shares its corner with an outer arm")
            guard let owner else { continue }
            let ex = Double(owner.p0.x - owner.p3.x), ey = Double(owner.p0.y - owner.p3.y)
            let ix = Double(arm.p3.x - arm.p0.x), iy = Double(arm.p3.y - arm.p0.y)
            let cosA = (ex * ix + ey * iy) / (hypot(ex, ey) * hypot(ix, iy))
            XCTAssertEqual(acos(cosA) * 180 / .pi, 36.37, accuracy: 1.0)
        }
    }

    func testTetrahedronHasThreeOpenEdgesAndThreeRaysToOneProjectedFourthCorner() throws {
        let size = CGSize(width: 393, height: 852)
        for camera in [SimplexTrajectorySolver.heroPose(size), .init(center: CGPoint(x: 22, y: 22), radius: 16.72, dockT: 1, washAlpha: 0)] {
            let physics = flatPhysics(dimension: 3, mode: .playing)
            physics.state.angles = [0.08, 0.38, 0.34, 0, 0, 0]
            let frame = physics.makeFrame(time: 0, surfaceSize: size, surfaceScale: 3, camera: camera,
                                          anchorRect: .zero, anchorVisible: false, reduceMotion: false)
            let outside = frame.strokes.filter { $0.params.y > 0 }
            let rays = frame.strokes.filter { $0.params.y < 0 }
            XCTAssertEqual(outside.count, 3)
            XCTAssertEqual(rays.count, 3)
            let apex = try XCTUnwrap(rays.first).p3
            let center = frame.cameraCenter
            let offset = hypot(apex.x - center.x, apex.y - center.y) / frame.cameraRadius
            XCTAssertGreaterThan(offset, 0.05, "fourth vertex is off the face center in perspective")
            XCTAssertLessThan(offset, 0.30)
            for ray in rays {
                XCTAssertEqual(ray.p3, apex)
                XCTAssertEqual(outside.filter { $0.p3 == ray.p0 }.count, 1)
                XCTAssertGreaterThan(ray.params.x, 0.085 * frame.cameraRadius)
            }
            let lengths = rays.map { hypot($0.p0.x - apex.x, $0.p0.y - apex.y) }
            XCTAssertGreaterThan(try XCTUnwrap(lengths.max()) / XCTUnwrap(lengths.min()), 1.12)
        }
    }

    func testTriangleKeepsAllThreeSidesWhileTheFourthVertexGrowsIn() {
        let size = CGSize(width: 390, height: 844)
        let hero = SimplexTrajectorySolver.heroPose(size)
        for dimension in [2.02 as Float, 2.1, 2.3, 2.55] {
            let physics = flatPhysics(dimension: dimension, mode: .playing)
            let frame = physics.makeFrame(time: 0, surfaceSize: size, surfaceScale: 3, camera: hero,
                                          anchorRect: .zero, anchorVisible: false, reduceMotion: false)
            let solid = frame.strokes.filter { $0.extra.z == 0 && $0.extra.x > 0.6 }
            XCTAssertGreaterThanOrEqual(solid.count, 3, "d=\(dimension): the base triangle never loses a side")
            let ghosts = frame.strokes.filter { $0.extra.z == 0 && $0.extra.x <= 0.6 }
            XCTAssertTrue(ghosts.allSatisfy { $0.extra.x < 0.4 }, "the growing vertex fades in, never pops")
        }
    }

    func testSpringOvershootKeepsTheFiveCellIntact() {
        let size = CGSize(width: 393, height: 852)
        for d: Float in [3.99, 4, 4.01, 4.05] {
            let physics = flatPhysics(dimension: d, mode: .thinking)
            let frame = physics.makeFrame(time: 0, surfaceSize: size, surfaceScale: 3,
                                          camera: SimplexTrajectorySolver.heroPose(size),
                                          anchorRect: .zero, anchorVisible: false, reduceMotion: false)
            XCTAssertEqual(frame.strokes.count, 10, "no extra diagonals during spring overshoot at d=\(d)")
        }
    }

    func testHigherDimensionalChordsAreThinnerAndMoreTranslucentAndStrokesStayBounded() {
        let size = CGSize(width: 390, height: 844)
        let hero = SimplexTrajectorySolver.heroPose(size)
        for dimension in [3.0 as Float, 3.8, 5.0] {
            let physics = flatPhysics(dimension: dimension, mode: .thinking)
            let frame = physics.makeFrame(time: 0, surfaceSize: size, surfaceScale: 3, camera: hero,
                                          anchorRect: .zero, anchorVisible: false, reduceMotion: false)
            XCTAssertLessThanOrEqual(frame.strokes.count, 24)
            let primary = frame.strokes.filter { $0.extra.z == 0 }
            let chords = frame.strokes.filter { $0.extra.z == 1 }
            XCTAssertFalse(primary.isEmpty)
            for stroke in frame.strokes {
                for v in [stroke.p0, stroke.p1, stroke.p2, stroke.p3] { XCTAssertTrue(v.x.isFinite && v.y.isFinite) }
            }
            if dimension >= 3.8 {
                XCTAssertFalse(chords.isEmpty, "d=\(dimension) shows translucent inner chords")
                let primaryWidth = primary.map { $0.params.x }.max()!
                let chordWidth = chords.map { $0.params.x }.max()!
                XCTAssertLessThan(chordWidth, primaryWidth, "chords are thinner")
                XCTAssertLessThan(chords.map { $0.extra.x }.max()!, primary.map { $0.extra.x }.max()!, "chords are more translucent")
            }
        }
    }

    func testGatedRotationAndStagedProjectionKeepTwoAndThreeDimensionsUndistorted() {
        // At d = 2 only XY rotates, whatever the stored higher-plane angles are.
        let p = SimplexV5(x: 0.3, y: -0.8, z: 0, w: 0, v: 0)
        let wild: [Float] = [0.4, 1.3, -1.1, 0.9, -0.7, 0.5]
        let flat = SimplexGeometry.rotateGated(p, angles: wild, menu: 0, dimension: 2.0)
        let xyOnly = SimplexGeometry.rotate(p, angles: [0.4, 0, 0, 0, 0, 0])
        XCTAssertEqual((flat - xyOnly).length, 0, accuracy: 1e-6)
        XCTAssertEqual(flat.z, 0, accuracy: 1e-7)
        // The x4 perspective only exists above d = 3.95, x3 above 2.95, x2 above 1.95.
        let q = SimplexV5(x: 0.5, y: 0.5, z: 0.4, w: 0.4, v: 0.4)
        let flatPoint = SimplexV5(x: 0.5, y: 0.5, z: 0, w: 0, v: 0)
        let at2 = SimplexGeometry.projectStaged(flatPoint, dimension: 2.0)
        XCTAssertEqual(at2.x, 0.5, accuracy: 1e-6); XCTAssertEqual(at2.depth, 0, accuracy: 1e-7)
        let at3 = SimplexGeometry.projectStaged(q, dimension: 3.0)
        let g3 = SimplexGeometry.gate(3.0 - 2.95)
        let f3 = 3.45 / max(1.25, 3.45 - 0.4 * g3)
        let f2 = 3.10 / max(1.25, 3.10 - 0.4 * f3 * SimplexGeometry.gate(3.0 - 1.95))
        XCTAssertEqual(at3.x, 0.5 * f3 * f2, accuracy: 1e-5)
        XCTAssertGreaterThan(at3.depth, 0)
        // Above d = 3.95 the fourth-dimension perspective also acts; below it, x4 has no effect at all.
        XCTAssertEqual(SimplexGeometry.projectStaged(SimplexV5(x: 0.5, y: 0.5, z: 0, w: 0, v: 0.9), dimension: 3.5).x,
                       SimplexGeometry.projectStaged(SimplexV5(x: 0.5, y: 0.5, z: 0, w: 0, v: 0), dimension: 3.5).x, accuracy: 1e-7)
        XCTAssertNotEqual(SimplexGeometry.projectStaged(SimplexV5(x: 0.5, y: 0.5, z: 0, w: 0, v: 0.9), dimension: 5.0).x,
                          SimplexGeometry.projectStaged(SimplexV5(x: 0.5, y: 0.5, z: 0, w: 0, v: 0), dimension: 5.0).x)
    }

    // MARK: S12 dimension envelope, tilt cone, hinge flips and dock clarity

    private func run(_ physics: SimplexPhysics, seconds: Double, hz: Double = 60, observe: ((SimplexPhysics) -> Void)? = nil) {
        let steps = Int(seconds * hz)
        for _ in 0..<steps {
            physics.advance(by: 1 / hz)
            observe?(physics)
        }
    }

    func testEachModeSettlesToItsOwnSimplexDimension() {
        // The canonical launch is a lively 3D tetrahedron, not a chaotic 5-simplex.
        let launch = SimplexSnapshot.canonicalLaunch()
        XCTAssertEqual(launch.dimension, 2.85, accuracy: 1e-6)
        XCTAssertEqual(launch.energy, 1.65, accuracy: 1e-6)

        // loading: cools smoothly from 2.85 toward ~2.1 with a graceful spin.
        let loading = SimplexPhysics()
        var last = loading.state.dimension
        var wobble: Float = 0
        run(loading, seconds: 6) { p in
            wobble = max(wobble, p.state.dimension - last)
            last = p.state.dimension
        }
        XCTAssertLessThanOrEqual(wobble, 0.002, "loading dimension only cools")
        XCTAssertLessThan(loading.state.dimension, 2.25)
        XCTAssertGreaterThanOrEqual(loading.state.dimension, 2.0)

        // Mode -> dimension (owner, 2026-12-19): 1-simplex, 2-simplex, 3-simplex, 4-simplex.
        let expected: [(SimplexMode, Float)] = [(.listening, 1.0), (.paused, 2.0), (.playing, 3.0), (.thinking, 4.0)]
        for (mode, d) in expected {
            let physics = SimplexPhysics(mode: mode)
            physics.setAudioRms(mode == .listening ? 0.7 : 0)
            run(physics, seconds: 9)
            var lo: Float = 9, hi: Float = 0
            run(physics, seconds: 20) { p in lo = min(lo, p.state.dimension); hi = max(hi, p.state.dimension) }
            XCTAssertEqual(physics.state.dimension, d, accuracy: 0.02, "\(mode) settles to d = \(d)")
            XCTAssertGreaterThanOrEqual(lo, d - 0.02)
            XCTAssertLessThanOrEqual(hi, d + 0.02)
        }
        // Reduce Motion keeps the same faithful dimension (it only freezes time terms).
        for (mode, d) in expected {
            let physics = SimplexPhysics(mode: mode)
            physics.setReduceMotion(true)
            run(physics, seconds: 12)
            XCTAssertEqual(physics.state.dimension, d, accuracy: 0.02, "\(mode) under Reduce Motion")
        }
        // Mode changes glide continuously (never a jump) across the 1 -> 2 -> 3 -> 4 ladder.
        let ladder = SimplexPhysics(mode: .listening)
        run(ladder, seconds: 8)
        var prev = ladder.state.dimension
        var maxJump: Float = 0
        for mode in [SimplexMode.paused, .playing, .thinking, .listening] {
            ladder.setMode(mode)
            run(ladder, seconds: 6) { p in
                maxJump = max(maxJump, abs(p.state.dimension - prev)); prev = p.state.dimension
            }
        }
        XCTAssertLessThan(maxJump, 0.05, "the dimension glides between modes")
    }

    func testListeningLineStaysHorizontalAndTheOtherModesKeepTheirSculptedTilt() {
        let listening = SimplexPhysics(mode: .listening)
        listening.state.angles[0] = 2.9
        listening.state.omega[0] = 1.4
        run(listening, seconds: 10)
        let wrapped = listening.state.angles[0] - 2 * Float.pi * (listening.state.angles[0] / (2 * Float.pi)).rounded()
        XCTAssertEqual(wrapped, 0, accuracy: 0.03, "the 1-simplex is poised horizontally")
        XCTAssertEqual(listening.state.angles[1], 0, accuracy: 0.01)
        // Playing tetrahedron and thinking 5-cell sit inside the readable face-on viewing cone, never flat or edge-on.
        for mode in [SimplexMode.playing, .thinking] {
            let physics = SimplexPhysics(mode: mode)
            run(physics, seconds: 10)
            var lowest: Float = 9
            var highest: Float = 0
            run(physics, seconds: 30) { p in
                for k in [1, 2] {
                    lowest = min(lowest, abs(p.state.angles[k])); highest = max(highest, abs(p.state.angles[k]))
                }
            }
            XCTAssertGreaterThan(lowest, 0.18, "\(mode) is never face-on flat")
            XCTAssertLessThanOrEqual(highest, 0.52 + 1e-4, "\(mode) never goes edge-on")
        }
    }

    func testOffPlaneTiltStaysInsideTheViewingConeAndHingeFlipsAreIntentional() {
        let physics = SimplexPhysics(mode: .playing)
        var maxTilt: Float = 0
        var maxHinge: Float = 0
        var hingeSeen = false
        run(physics, seconds: 120, hz: 120) { p in
            maxTilt = max(maxTilt, abs(p.state.angles[1]), abs(p.state.angles[2]))
            let h = p.hingeTilt()
            let m = (h.xz * h.xz + h.yz * h.yz).squareRoot()
            maxHinge = max(maxHinge, m)
            if m > 0.05 { hingeSeen = true }
            XCTAssertTrue(p.state.angles.allSatisfy { $0.isFinite })
        }
        XCTAssertLessThanOrEqual(maxTilt, SimplexPhysics.tiltCone + 1e-4, "free XZ/YZ tilt stays inside the +-0.52 rad cone")
        XCTAssertTrue(hingeSeen)
        XCTAssertGreaterThan(physics.hingeCount, 5, "periodic clean edge-hinge flips")
        XCTAssertGreaterThan(maxHinge, 0.70)
        XCTAssertLessThanOrEqual(maxHinge, 0.76)
        // Idle between flips: the lift is exactly zero (the mark settles flat).
        var idleZero = false
        run(physics, seconds: 3, hz: 120) { p in
            let h = p.hingeTilt()
            if h.xz == 0 && h.yz == 0 { idleZero = true }
        }
        XCTAssertTrue(idleZero)
        // Each flip also turns the triangle by exactly 120 degrees (about the XY plane).
        let probe = SimplexPhysics(mode: .playing)
        var base = probe.state.angles[0]
        var turned: Float = 0
        var inHinge = false
        var measured = 0
        run(probe, seconds: 60, hz: 240) { p in
            let h = p.hingeTilt()
            let active = h.xz != 0 || h.yz != 0
            if active && !inHinge { inHinge = true; base = p.state.angles[0] }
            if inHinge { turned = p.state.angles[0] - base }
            if !active && inHinge {
                inHinge = false
                // spin during the 1.7 s flip is small; the flip itself contributes 2 pi / 3.
                XCTAssertEqual(turned, 2 * Float.pi / 3, accuracy: 0.9)
                measured += 1
            }
        }
        XCTAssertGreaterThan(measured, 2)
        // Reduce Motion: no flips, no off-plane sculpting.
        let calm = SimplexPhysics(mode: .playing)
        calm.setReduceMotion(true)
        run(calm, seconds: 60)
        XCTAssertEqual(calm.hingeCount, 0)
        // No time-varying sculpting: the tilt is a calm static readable face-on cone angle.
        XCTAssertEqual(calm.state.angles[1], 0.38 + 0.10 * sin(0.4), accuracy: 0.02)
    }

    /// Frame of `mode` settled for 10 s at its mode dimension, docked in the 44 pt button (dockT = 1, 3x retina).
    private func dockedFrame(_ mode: SimplexMode, rms: Float = 0.72, time t: Double = 10) -> (SimplexFrame, CGRect) {
        let size = CGSize(width: 393, height: 852)
        let dock = CGRect(x: 18, y: 774, width: 44, height: 44)
        let physics = SimplexPhysics(mode: mode)
        physics.setAudioRms(mode == .listening ? rms : 0)
        run(physics, seconds: 10)
        let pose = SimplexTrajectorySolver.dockedPose(for: dock)
        return (physics.makeFrame(time: t, surfaceSize: size, surfaceScale: 3, camera: pose, anchorRect: dock,
                                  anchorVisible: true, reduceMotion: false), dock)
    }

    func testDockButtonShowsTheTrueDimensionOfEveryMode() {
        // 1D line segment: exactly one continuous string stroke, no triangle arms.
        let (line, dock) = dockedFrame(.listening)
        XCTAssertEqual(line.strokes.count, 1, "listening: a single continuous 1-simplex stroke")
        XCTAssertGreaterThan(line.strokes[0].extra.w, 0, "the line is a speech-resonant string")
        XCTAssertGreaterThanOrEqual(line.strokes[0].extra.x, 0.88)
        let r = Double(SimplexTrajectorySolver.dockRadius(for: dock))
        let span = hypot(Double(line.strokes[0].p3.x - line.strokes[0].p0.x), Double(line.strokes[0].p3.y - line.strokes[0].p0.y))
        XCTAssertEqual(span, 2 * 0.88 * r, accuracy: 0.04 * r, "spans -0.88...+0.88 of the radius, never collapsed")
        XCTAssertEqual(Double(line.strokes[0].p0.y), Double(line.strokes[0].p3.y), accuracy: 0.6, "horizontal")
        // 2D triangle: 3 outer + 3 inner arms.
        let (tri, _) = dockedFrame(.paused)
        XCTAssertEqual(tri.strokes.filter { $0.extra.z == 0 && $0.extra.w == 0 }.count, 6)
        XCTAssertEqual(tri.strokes.filter { $0.extra.z == 1 }.count, 0)
        // 3D tetrahedron: six distinct edges of four vertices. Three rays converge behind the face.
        let (tet, _) = dockedFrame(.playing)
        XCTAssertEqual(tet.strokes.filter { $0.extra.z == 0 }.count, 3)
        XCTAssertEqual(tet.strokes.filter { $0.extra.z == 1 }.count, 3)
        // 4D 5-cell: 5 outer + 5 chords.
        let (cell, _) = dockedFrame(.thinking)
        XCTAssertEqual(cell.strokes.filter { $0.extra.z == 0 }.count, 5)
        XCTAssertEqual(cell.strokes.filter { $0.extra.z == 1 }.count, 5)
        let corners = cell.strokes.filter { $0.extra.z == 0 }.map { $0.p3 }
        for (index, a) in corners.enumerated() {
            for b in corners.dropFirst(index + 1) {
                XCTAssertGreaterThan(hypot(a.x - b.x, a.y - b.y), cell.cameraRadius * 0.40,
                                     "the five projected corners stay distinct at button size")
            }
        }
        // Inner chords stay legible at button size (widened and brightened at compact scale).
        for frame in [tet, cell] {
            let chordAlpha = frame.strokes.filter { $0.extra.z == 1 }.map { $0.extra.x }.min() ?? 0
            XCTAssertGreaterThan(chordAlpha, 0.30, "chords read at 44 pt")
            let primaryWidth = frame.strokes.filter { $0.extra.z == 0 }.map { $0.params.x }.min() ?? 0
            let chordWidth = frame.strokes.filter { $0.extra.z == 1 }.map { $0.params.x }.max() ?? 99
            XCTAssertLessThan(chordWidth, primaryWidth * 1.01, "chords stay finer than the primary frame")
        }
        // Primary arms are rich (alpha >= 0.88) so translucent teal never muddies to grey over Cinnabar.
        for frame in [tri, tet, cell] {
            XCTAssertGreaterThanOrEqual(frame.strokes.filter { $0.extra.z == 0 }.map { $0.extra.x }.min() ?? 0, 0.88)
        }
        // Everything stays inside the 44 pt button.
        for frame in [line, tri, tet, cell] {
            for stroke in frame.strokes {
                for v in [stroke.p0, stroke.p3] {
                    XCTAssertLessThan(abs(Double(v.x) - dock.midX), dock.width * 0.6)
                    XCTAssertLessThan(abs(Double(v.y) - dock.midY), dock.height * 0.6)
                }
            }
        }
    }

    func testListeningStringIsDrivenBySpeechAndAlwaysShimmers() {
        let size = CGSize(width: 393, height: 852)
        let hero = SimplexTrajectorySolver.heroPose(size)
        func string(rms: Float, reduce: Bool = false) -> SimplexStrokeInstance {
            let p = SimplexPhysics(mode: .listening)
            p.setReduceMotion(reduce)
            p.setAudioRms(rms)
            run(p, seconds: 9)
            let f = p.makeFrame(time: 9, surfaceSize: size, surfaceScale: 3, camera: hero, anchorRect: .zero,
                                anchorVisible: false, reduceMotion: reduce)
            XCTAssertEqual(f.strokes.count, 1)
            return f.strokes[0]
        }
        let silent = string(rms: 0), speaking = string(rms: 0.72)
        XCTAssertGreaterThan(silent.extra.w, 1, "alive vocal idle shimmer before the first syllable")
        XCTAssertGreaterThan(speaking.extra.w, silent.extra.w * 2, "speaking ripples the line much harder")
        XCTAssertGreaterThan(speaking.params.y, silent.params.y)
        XCTAssertGreaterThan(speaking.samplesA.x + speaking.samplesB.z, silent.samplesA.x + silent.samplesB.z, "luminance breathes with speech")
        let r = Double(hero.radius)
        let span = hypot(Double(speaking.p3.x - speaking.p0.x), Double(speaking.p3.y - speaking.p0.y))
        XCTAssertEqual(span, 2 * 0.88 * r, accuracy: 0.03 * r)
        XCTAssertEqual(Double(speaking.p0.y), Double(speaking.p3.y), accuracy: 1.0)
        XCTAssertEqual(Double(speaking.p0.x + speaking.p3.x) / 2, Double(hero.center.x), accuracy: 1.0)
    }

    func testLineMorphsContinuouslyIntoTheTriangle() {
        let size = CGSize(width: 393, height: 852)
        let hero = SimplexTrajectorySolver.heroPose(size)
        var previousAlphaSum: Float = 0
        for step in 0...20 {
            let d = 1.0 + Float(step) * 0.05
            let p = flatPhysics(dimension: d, mode: .paused)
            let f = p.makeFrame(time: 0, surfaceSize: size, surfaceScale: 3, camera: hero, anchorRect: .zero,
                                anchorVisible: false, reduceMotion: false)
            XCTAssertFalse(f.strokes.isEmpty, "d=\(d) always draws something")
            for s in f.strokes { for v in [s.p0, s.p1, s.p2, s.p3] { XCTAssertTrue(v.x.isFinite && v.y.isFinite) } }
            let lineW = f.strokes.filter { $0.extra.w > 0 }.map { $0.extra.x }.reduce(0, +)
            if step == 0 { XCTAssertEqual(f.strokes.count, 1); XCTAssertGreaterThan(lineW, 0.88) }
            if step == 20 { XCTAssertEqual(lineW, 0); XCTAssertEqual(f.strokes.count, 6) }
            let total = f.strokes.map { $0.extra.x }.reduce(0, +)
            XCTAssertGreaterThan(total, 0.3, "no empty frame in the crossfade (d=\(d))")
            _ = previousAlphaSum; previousAlphaSum = total
        }
    }

    // MARK: S14 shader source contract + real offscreen Metal renders

    func testShaderSourceHasNoBoundOrbsAndGatesTimeOnReduceMotion() {
        let src = SimplexMetalShaders.source
        XCTAssertTrue(src.contains("sin(time * 0.85 * motion)"), "wash breathing is gated on Reduce Motion")
        XCTAssertTrue(src.contains("cos(time * 5.4 * motion"), "bridge standing wave is gated on Reduce Motion")
        XCTAssertTrue(src.contains("length(float2(in.cap * capStretch, crossC))"), "2D distance along the meandering spine: a round loaded end, a drawn-out lifted end")
        XCTAssertTrue(src.contains("mix(0.24 + 0.10 * isInner, 1.0, sqrt(load))"), "the brush tapers from the loaded corner to the lifted end")
        XCTAssertFalse(src.contains("float core = exp(-d * d * 5.5)"), "no spherical bound bokeh orbs")
        XCTAssertFalse(src.contains("smoothstep(0.0, 0.025, uArc)"), "no square ribbon cut at the arm ends")
        XCTAssertEqual(SimplexMetalShaders.strokeSegments, 30)
        // Mark Rothko rectangular color-field frame: separable feathered brush mask (insideX * insideY),
        // zero 45-degree miter crease and never an oval/radial superellipse reverse vignette.
        XCTAssertTrue(src.contains("bare *= 1.0 - opacity * ck.x * ck.y;"), "three translucent coats, each separable in x and y")
        XCTAssertTrue(src.contains("float borderMix = 1.0 - insideRect;"))
        XCTAssertFalse(src.contains("float superR = pow(pow(max(q.x, 1e-4), 4.0)"), "no oval superellipse reverse vignette")
        XCTAssertFalse(src.contains("float edgeDist = 1.0 - max(q.x, q.y);"), "no diagonal X creases")
        // 1-simplex speech string: multi-harmonic standing waves displaced in the vertex shader, gated on Reduce Motion.
        XCTAssertTrue(src.contains("sin(2.0 * PI * s + a1 * t)") && src.contains("sin(3.0 * PI * s - a2 * t)"))
        XCTAssertTrue(src.contains("float t = u.sizeAndScale.w * motion;"))
    }

    #if canImport(Metal)
    private func renderer() throws -> SimplexOfflineRenderer {
        guard let r = SimplexOfflineRenderer() else { throw XCTSkip("no Metal device in this test environment") }
        return r
    }

    func testReduceMotionFreezesWashAndBridgeTimeTerms() throws {
        let r = try renderer()
        func frame(time: Float, reduce: Bool) -> SimplexFrame {
            var f = SimplexFrame()
            f.time = time
            f.surfaceSize = SIMD2(160, 320)
            f.surfaceScale = 1
            f.washAlpha = 1
            f.detail = 1
            f.reduceMotion = reduce
            f.anchorRect = SIMD4(10, 280, 36, 36)
            f.bridges = [SimplexBridgeInstance(a: SIMD2(30, 60), b: SIMD2(130, 250),
                                               params: SIMD4(0.6, 5, 1.3, 2), extra: SIMD4(0.5, 1, 0.4, 0))]
            return f
        }
        let still0 = r.render(frame(time: 0.3, reduce: true), width: 160, height: 320, clear: MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0))
        let still1 = r.render(frame(time: 7.9, reduce: true), width: 160, height: 320, clear: MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0))
        XCTAssertEqual(still0, still1, "Reduce Motion: wash breathing and the bridge standing wave do not move")
        let live0 = r.render(frame(time: 0.3, reduce: false), width: 160, height: 320, clear: MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0))
        let live1 = r.render(frame(time: 7.9, reduce: false), width: 160, height: 320, clear: MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0))
        XCTAssertNotEqual(live0, live1, "without Reduce Motion the wash breathes")
    }

    func testRothkoWashHasRectangularChardonnayBorderAndInnerCinnabarField() throws {
        let r = try renderer()
        let w = 402, h = 874
        var f = SimplexFrame()
        f.time = 0
        f.surfaceSize = SIMD2(Float(w), Float(h))
        f.surfaceScale = 1
        f.washAlpha = 1
        f.detail = 1
        f.reduceMotion = false
        f.dockT = 0
        f.anchorRect = SIMD4(12, Float(h) - 64, 36, 36)
        let bytes = r.render(f, width: w, height: h, clear: MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0))
        func px(_ x: Int, _ y: Int) -> (r: Double, g: Double, b: Double) {
            let idx = (y * w + x) * 4
            return (Double(bytes[idx + 2]) / 255.0, Double(bytes[idx + 1]) / 255.0, Double(bytes[idx]) / 255.0)
        }
        // Center of the rectangle is rich deep Cinnabar red (high R, low G/B).
        let center = px(w / 2, h / 2)
        XCTAssertGreaterThan(center.r, 0.50)
        XCTAssertLessThan(center.g, 0.20, "interior must stay deep Cinnabar red")
        // Midpoints of all four straight edges are warm Rothko Chardonnay ochre (elevated R and G).
        let edges = [px(w / 2, 4), px(w / 2, h - 5), px(4, h / 2), px(w - 5, h / 2)]
        for e in edges {
            XCTAssertGreaterThan(e.r, 0.72, "outer Rothko border must be bright warm ochre")
            XCTAssertGreaterThan(e.g, 0.54, "outer Rothko border must carry golden Chardonnay green channel")
        }
        // Rectangular corners stay sharp/architectural (not an oval reverse vignette pulling far inward):
        // 18% inset from top-left corner must already be deep inside the Cinnabar rectangle, not washed yellow.
        let innerCorner = px(Int(Double(w) * 0.18), Int(Double(h) * 0.12))
        XCTAssertLessThan(innerCorner.g, 0.24, "inner corner of the Rothko rectangle stays red, not oval vignette yellow")

        let pose = SimplexTrajectorySolver.loadingPose(elapsed: 0, size: CGSize(width: w, height: h), reduceMotion: false).pose
        let advancing = SimplexPhysics()
        advancing.advance(by: 0.10)
        let launch = advancing.makeFrame(time: 89452, surfaceSize: CGSize(width: w, height: h), surfaceScale: 1,
                                                camera: pose, anchorRect: .zero, anchorVisible: false, reduceMotion: false)
        XCTAssertTrue(bytes == r.render(launch, width: w, height: h, clear: MTLClearColor()), "frame zero is independent of uptime and anchor")

        let still = SimplexTrajectorySolver.loadingPose(elapsed: 0, size: CGSize(width: w, height: h), reduceMotion: true).pose
        XCTAssertEqual(still.figureAlpha, 0)
        let stillHero = SimplexTrajectorySolver.loadingPose(elapsed: 0.01, size: CGSize(width: w, height: h), reduceMotion: true).pose
        XCTAssertEqual(stillHero.figureAlpha, 1)
        // Trace scanline crossings on all four sides. The short transition is distinct from
        // the slower drift of a hand-painted edge. Measure variation in BOTH pigments.
        for side in 0..<4 {
            let length = side < 2 ? h : w
            var crossings = [Int](), gold = [Double](), red = [Double]()
            for i in stride(from: 50, to: length - 50, by: 3) {
                func sample(_ d: Int) -> (r: Double, g: Double, b: Double) {
                    switch side {
                    case 0: return px(d, i)
                    case 1: return px(w - 1 - d, i)
                    case 2: return px(i, d)
                    default: return px(i, h - 1 - d)
                    }
                }
                gold.append(sample(9).g)
                red.append(sample(70).r)
                // Measure the connected transition around the half-tone crossing. A dark
                // linen thread out in the ochre is not the beginning of the red edge.
                let mid = try XCTUnwrap((10...45).first { sample($0).g < 0.39 })
                let outer = try XCTUnwrap((10...mid).last { sample($0).g >= 0.61 }) + 1
                let inner = try XCTUnwrap((mid...45).first { sample($0).g < 0.20 })
                XCTAssertLessThanOrEqual(inner - outer, 9)
                crossings.append(mid)
            }
            let drift = crossings.max()! - crossings.min()!
            XCTAssertTrue((2...8).contains(drift), "edge drift in points \(drift)")
            XCTAssertGreaterThan(gold.max()! - gold.min()!, 0.07)
            XCTAssertGreaterThan(red.max()! - red.min()!, 0.035)
        }
        if let outPath = ProcessInfo.processInfo.environment["SIMPLEX_EXPORT_LAUNCH_BG"], !outPath.isEmpty {
            let ew = 1320, eh = 2868
            var ef = f
            ef.surfaceSize = SIMD2(Float(ew) / 3.0, Float(eh) / 3.0)
            ef.surfaceScale = 3
            ef.anchorRect = SIMD4(12, Float(eh) / 3.0 - 64, 36, 36)
            let hi = r.render(ef, width: ew, height: eh, clear: MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0))
            var first = launch
            first.surfaceSize = SIMD2(Float(ew) / 3.0, Float(eh) / 3.0)
            first.surfaceScale = 3
            XCTAssertTrue(hi == r.render(first, width: ew, height: eh, clear: MTLClearColor()), "3x first frame matches export")
            var sums = [Int](repeating: 0, count: 3)
            var count = 0
            for y in 0..<eh {
                for x in 0..<ew where x < 48 || x >= ew - 48 || y < 48 || y >= eh - 48 {
                    let offset = (y * ew + x) * 4
                    for c in 0..<3 { sums[c] += Int(hi[offset + 2 - c]) }
                    count += 1
                }
            }
            XCTAssertEqual(sums.map { ($0 + count / 2) / count }, [219, 184, 107], "outer 16 pt mean matches launch curtain")
            let url = URL(fileURLWithPath: outPath)
            try writePNG(hi, width: ew, height: eh, to: url, opaque: true)
            let png = try Data(contentsOf: url)
            XCTAssertEqual(Array(png[24...25]), [8, 2], "8-bit RGB without alpha")
        }
    }

    /// Build 19: the launch wash is centered on the fixed 440x956 pt reference canvas, so the
    /// static UILaunchScreen image, launchCurtain and live Metal frame 0 align to 0 pt on every
    /// modern iPhone size instead of jumping with the viewport.
    func testLaunchWashIsCenteredAcrossModernIphonesAndMatchesExportedLaunchImage() throws {
        let r = try renderer()
        let scale = 3
        func makeFrame(_ w: Int, _ h: Int) -> SimplexFrame {
            var f = SimplexFrame()
            f.time = 0
            f.surfaceSize = SIMD2(Float(w), Float(h))
            f.surfaceScale = Float(scale)
            f.washAlpha = 1
            f.detail = 1
            f.reduceMotion = false
            f.dockT = 0
            return f
        }
        let devices: [(w: Int, h: Int)] = [(440, 956), (402, 874), (393, 852), (390, 844)]
        var renders: [Int: [UInt8]] = [:]
        var edgeOffsets: [Int: (left: Double, right: Double, top: Double, bottom: Double)] = [:]
        for (w, h) in devices {
            let pw = w * scale, ph = h * scale
            let bytes = r.render(makeFrame(w, h), width: pw, height: ph,
                                 clear: MTLClearColor(red: 0, green: 0, blue: 0, alpha: 0))
            renders[w] = bytes
            func px(_ x: Int, _ y: Int) -> (r: Double, g: Double, b: Double) {
                let i = (y * pw + x) * 4
                return (Double(bytes[i + 2]) / 255.0, Double(bytes[i + 1]) / 255.0, Double(bytes[i]) / 255.0)
            }
            // Every outer edge is warm golden Chardonnay ochre across its span, never red.
            let inset = 3 * scale
            for x in stride(from: (w / 10) * scale, to: (w * 9 / 10) * scale, by: scale) {
                for (name, y) in [("top", inset), ("bottom", ph - 1 - inset)] {
                    let c = px(x, y)
                    XCTAssertGreaterThan(c.g, 0.45, "\(w)x\(h) \(name) edge is golden ochre at x=\(x / scale)")
                    XCTAssertGreaterThan(c.r, 0.65, "\(w)x\(h) \(name) edge is warm ochre at x=\(x / scale)")
                    XCTAssertLessThan(c.r - c.g, 0.30, "\(w)x\(h) \(name) edge is never clipped into red at x=\(x / scale)")
                }
            }
            for y in stride(from: (h / 10) * scale, to: (h * 9 / 10) * scale, by: scale) {
                for (name, x) in [("left", inset), ("right", pw - 1 - inset)] {
                    let c = px(x, y)
                    XCTAssertGreaterThan(c.g, 0.45, "\(w)x\(h) \(name) edge is golden ochre at y=\(y / scale)")
                    XCTAssertGreaterThan(c.r, 0.65, "\(w)x\(h) \(name) edge is warm ochre at y=\(y / scale)")
                    XCTAssertLessThan(c.r - c.g, 0.30, "\(w)x\(h) \(name) edge is never clipped into red at y=\(y / scale)")
                }
            }
            // Half-tone red-edge crossing measured from each screen edge, in points from center.
            let cx = pw / 2, cy = ph / 2
            let left = try XCTUnwrap((0..<cx).first { px($0, cy).g < 0.39 })
            let right = try XCTUnwrap((0..<cx).first { px(pw - 1 - $0, cy).g < 0.39 })
            let top = try XCTUnwrap((0..<cy).first { px(cx, $0).g < 0.39 })
            let bottom = try XCTUnwrap((0..<cy).first { px(cx, ph - 1 - $0).g < 0.39 })
            func offset(_ edgeDistance: Int, centerPixels: Int) -> Double {
                (Double(centerPixels) - Double(edgeDistance) - 0.5) / Double(scale)
            }
            let o = (left: offset(left, centerPixels: cx), right: offset(right, centerPixels: cx),
                     top: offset(top, centerPixels: cy), bottom: offset(bottom, centerPixels: cy))
            edgeOffsets[w] = o
            // The fixed 360 x 808 pt red rectangle sits at 180 pt L/R and 404 pt T/B from center.
            for (name, value) in [("left", o.left), ("right", o.right)] {
                XCTAssertEqual(value, 180, accuracy: 20, "\(w)x\(h) \(name) red edge sits at the fixed half-box")
            }
            for (name, value) in [("top", o.top), ("bottom", o.bottom)] {
                XCTAssertEqual(value, 404, accuracy: 20, "\(w)x\(h) \(name) red edge sits at the fixed half-box")
            }
        }
        func assertOffsetsMatch(_ other: Int, _ reference: Int, accuracy: Double) {
            let a = edgeOffsets[other]!, b = edgeOffsets[reference]!
            for (name, x, y) in [("left", a.left, b.left), ("right", a.right, b.right),
                                 ("top", a.top, b.top), ("bottom", a.bottom, b.bottom)] {
                XCTAssertEqual(x, y, accuracy: accuracy, "\(other)x \(name) edge matches \(reference)x offset")
            }
        }
        // Even-pixel sizes (440, 402, 390 @ 3x) are exact centered crops: identical red offsets.
        assertOffsetsMatch(402, 440, accuracy: 1e-6)
        assertOffsetsMatch(390, 440, accuracy: 1e-6)
        // 393x852 @ 3x has an odd 1179 px width: its center falls on a pixel column, so allow
        // sub-pixel quantization while keeping exact edge continuity.
        assertOffsetsMatch(393, 440, accuracy: 0.75)

        // Byte-exact centered crop: 402x874 live frame 0 equals the centered crop of 440x956.
        let big = renders[440]!, small402 = renders[402]!
        let ox = (1320 - 1206) / 2, oy = (2868 - 2622) / 2
        var cropDiff = 0
        for y in 0..<2622 {
            let bRow = (y + oy) * 1320 * 4 + ox * 4
            let sRow = y * 1206 * 4
            for x in 0..<1206 {
                let bi = bRow + x * 4, si = sRow + x * 4
                if big[bi] != small402[si] || big[bi + 1] != small402[si + 1] || big[bi + 2] != small402[si + 2] {
                    cropDiff += 1
                }
            }
        }
        XCTAssertEqual(cropDiff, 0, "402x874 live frame 0 is the byte-exact centered crop of 440x956")
        // 390x844 is also an even-pixel exact centered crop.
        let small390 = renders[390]!
        let ox390 = (1320 - 1170) / 2, oy390 = (2868 - 2532) / 2
        var cropDiff390 = 0
        for y in 0..<2532 {
            let bRow = (y + oy390) * 1320 * 4 + ox390 * 4
            let sRow = y * 1170 * 4
            for x in 0..<1170 {
                let bi = bRow + x * 4, si = sRow + x * 4
                if big[bi] != small390[si] || big[bi + 1] != small390[si + 1] || big[bi + 2] != small390[si + 2] {
                    cropDiff390 += 1
                }
            }
        }
        XCTAssertEqual(cropDiff390, 0, "390x844 live frame 0 is the byte-exact centered crop of 440x956")

        // The committed 1320x2868 opaque 8-bit RGB launch-bg.png, cropped to 402x874 @ 3x,
        // matches the live 402x874 Metal frame 0 in every color byte.
        let pngURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("AutoradioLab/launch-bg.png")
        let pngData = try Data(contentsOf: pngURL)
        XCTAssertEqual(Array(pngData[24...25]), [8, 2], "launch-bg.png is 8-bit RGB without alpha")
        let decoded = try XCTUnwrap(decodePNG(pngData, width: 1320, height: 2868))
        var pngDiff = 0
        for y in 0..<2622 {
            let bRow = (y + oy) * 1320 * 4 + ox * 4
            let sRow = y * 1206 * 4
            for x in 0..<1206 {
                let bi = bRow + x * 4, si = sRow + x * 4
                if decoded[bi] != small402[si] || decoded[bi + 1] != small402[si + 1] || decoded[bi + 2] != small402[si + 2] {
                    pngDiff += 1
                }
            }
        }
        XCTAssertEqual(pngDiff, 0, "centered crop of exported launch-bg.png matches live 402x874 frame 0")
    }

    private func decodePNG(_ data: Data, width: Int, height: Int) -> [UInt8]? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let image = CGImageSourceCreateImageAtIndex(source, 0, nil) else { return nil }
        var out = [UInt8](repeating: 0, count: width * height * 4)
        let info = CGImageAlphaInfo.noneSkipFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue
        let ok = out.withUnsafeMutableBytes { raw -> Bool in
            guard let ctx = CGContext(data: raw.baseAddress, width: width, height: height, bitsPerComponent: 8,
                                      bytesPerRow: width * 4, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                                      bitmapInfo: info) else { return false }
            ctx.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
            return true
        }
        return ok ? out : nil
    }

    func testApexIsOpenBecausePaintFadesAlongEveryRay() throws {
        let renderer = try renderer()
        let size = CGSize(width: 402, height: 874)
        for d: Float in [2, 2.5, 3] {
            let physics = flatPhysics(dimension: d)
            var frame = physics.makeFrame(time: 0, surfaceSize: size, surfaceScale: 1,
                                          camera: SimplexTrajectorySolver.heroPose(size),
                                          anchorRect: .zero, anchorVisible: false, reduceMotion: false)
            frame.washAlpha = 0
            let pixels = renderer.render(frame, width: 402, height: 874, clear: MTLClearColor())
            let rays = frame.strokes.filter { $0.params.y < 0 }
            XCTAssertEqual(rays.count, 3)
            for ray in rays {
                func opacity(_ t: Float) -> UInt8 {
                    let a = ray.p3 + (ray.p0 - ray.p3) * t
                    return pixels[(Int(a.y) * 402 + Int(a.x)) * 4 + 3]
                }
                XCTAssertLessThan(opacity(0), 5, "open central apex")
                XCTAssertGreaterThan(opacity(0.22), 60, "paint is visible a fifth of the way out")
                XCTAssertLessThan(opacity(0.22), opacity(0.60), "the ray gains opacity toward the corner")
                XCTAssertGreaterThan(opacity(0.60), 170)
            }
        }
    }

    /// A painted pull is loaded at the corner and lifts off at the open end: the brush is
    /// narrower and the paint thinner near the tail, never a constant-width capsule.
    func testOuterArmsTaperAndFadeFromTheLoadedCornerToTheLiftedTail() throws {
        let renderer = try renderer()
        let w = 402, h = 874
        let physics = flatPhysics()
        var frame = physics.makeFrame(time: 0, surfaceSize: CGSize(width: w, height: h), surfaceScale: 1,
                                      camera: SimplexTrajectorySolver.heroPose(CGSize(width: w, height: h)),
                                      anchorRect: .zero, anchorVisible: false, reduceMotion: false)
        frame.washAlpha = 0
        let pixels = renderer.render(frame, width: w, height: h, clear: MTLClearColor())
        let arms = frame.strokes.filter { $0.params.y > 0 && $0.extra.w == 0 }
        XCTAssertEqual(arms.count, 3)
        for arm in arms {
            let axis = arm.p3 - arm.p0
            let length = (axis.x * axis.x + axis.y * axis.y).squareRoot()
            let normal = SIMD2<Float>(-axis.y, axis.x) / length
            func bezier(_ s: Float) -> SIMD2<Float> {
                let m = 1 - s
                return m * m * m * arm.p0 + 3 * m * m * s * arm.p1 + 3 * m * s * s * arm.p2 + s * s * s * arm.p3
            }
            // Width = transverse run with more than a quarter coverage; paint = the densest pixel across.
            func profile(_ s: Float) -> (width: Int, peak: UInt8) {
                var width = 0
                var peak: UInt8 = 0
                let c = bezier(s)
                for k in -Int(arm.params.x * 3)...Int(arm.params.x * 3) {
                    let p = c + normal * Float(k)
                    let x = Int(p.x.rounded()), y = Int(p.y.rounded())
                    guard x >= 0, x < w, y >= 0, y < h else { continue }
                    let a = pixels[(y * w + x) * 4 + 3]
                    if a > 64 { width += 1 }
                    peak = max(peak, a)
                }
                return (width, peak)
            }
            let tail = profile(0.08), corner = profile(0.85)
            XCTAssertLessThan(Double(tail.width), Double(corner.width) * 0.65, "the lifted tail is narrower than the loaded corner")
            XCTAssertLessThan(tail.peak, corner.peak, "the paint thins toward the tail")
            XCTAssertGreaterThan(corner.peak, 200, "the corner is fully loaded")
        }
    }

    func testPaintedArmsAreRoundTippedSoftEdgedAndNeverBlackInked() throws {
        let r = try renderer()
        let size = CGSize(width: 393, height: 852)
        let physics = flatPhysics()
        let hero = SimplexTrajectorySolver.heroPose(size)
        // One isolated arm on a flat Cinnabar backdrop for exact pixel statistics.
        var frame = physics.makeFrame(time: 0, surfaceSize: size, surfaceScale: 1, camera: hero, anchorRect: .zero,
                                      anchorVisible: false, reduceMotion: false)
        frame.washAlpha = 0
        let pixels = r.render(frame, width: 393, height: 852, clear: MTLClearColor(red: 0.64, green: 0.14, blue: 0.11, alpha: 1))
        var opaqueNearBlack = 0, teal = 0, covered = 0
        for i in stride(from: 0, to: pixels.count, by: 4) {
            let b = Float(pixels[i]) / 255, g = Float(pixels[i + 1]) / 255, rr = Float(pixels[i + 2]) / 255
            let lum = SimplexColor(r: rr, g: g, b: b).luminance
            if g > rr + 0.05 && b > rr + 0.05 { teal += 1 }
            if abs(rr - 0.64) + abs(g - 0.14) + abs(b - 0.11) > 0.02 { covered += 1 }
            if lum < 0.030 { opaqueNearBlack += 1 }
        }
        XCTAssertGreaterThan(teal, 2000, "luminous Verdigris arms are painted")
        XCTAssertGreaterThan(covered, teal)
        XCTAssertLessThan(Double(opaqueNearBlack) / Double(max(1, covered)), 0.002, "no opaque black cartoon outline")
        // A round brush tip: a pixel just past the arm end, along its tangent, is only softly covered (a square
        // chop would leave a hard edge at the end). Probe the apex corner arm end.
        let arm = frame.strokes.first { $0.extra.z == 0 }!
        let tx = arm.p3.x - arm.p2.x, ty = arm.p3.y - arm.p2.y
        let tl = (tx * tx + ty * ty).squareRoot()
        let half = arm.params.x
        func coverage(at k: Float) -> Float {
            let x = Int((arm.p3.x + tx / tl * half * k).rounded()), y = Int((arm.p3.y + ty / tl * half * k).rounded())
            let i = (y * 393 + x) * 4
            return abs(Float(pixels[i + 2]) / 255 - 0.64) + abs(Float(pixels[i + 1]) / 255 - 0.14) + abs(Float(pixels[i]) / 255 - 0.11)
        }
        XCTAssertGreaterThan(coverage(at: 0.0), 0.2)
        XCTAssertLessThan(coverage(at: 1.0), coverage(at: 0.0), "the tip feathers past the end point")
        XCTAssertLessThan(coverage(at: 1.8), 0.08, "no square ribbon extends past the round cap")
    }

    /// With `SIMPLEX_RENDER_SNAPSHOT_DIR` set, render launch frames plus each mode at both hero
    /// and dock scale through the real Metal pipelines for visual inspection.
    func testRenderMetalPreviewFramesWhenRequested() throws {
        guard let dir = ProcessInfo.processInfo.environment["SIMPLEX_RENDER_SNAPSHOT_DIR"], !dir.isEmpty else { return }
        let r = try renderer()
        let out = URL(fileURLWithPath: dir, isDirectory: true)
        try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        let size = CGSize(width: 393, height: 852)
        let anchor = CGRect(x: 18, y: 774, width: 44, height: 44)
        let hz = 120.0
        let glass = MTLClearColor(red: 0.055, green: 0.063, blue: 0.082, alpha: 1)
        let physics = SimplexPhysics()
        var solver = SimplexTrajectorySolver(surfaceSize: size)
        let captures: [Int: String] = [0: "01-launch-t0.0.png", Int(0.7 * hz): "02-launch-zoomout-t0.7.png",
                                       Int(1.8 * hz): "03-launch-hero-t1.8.png", Int(2.4 * hz): "04-flight-mid-t2.4.png"]
        let handOver = Int(1.8 * hz)
        var written: [String] = []
        for step in 0...Int(2.4 * hz) {
            let t = Double(step) / hz
            let phase: SimplexViewPhase = step < handOver ? .loading : .docked
            physics.setMode(phase == .loading ? .loading : .playing)
            let pose = solver.pose(at: t, targetRect: anchor, generation: 1, reduceMotion: false, phase: phase)
            if let name = captures[step] {
                let frame = physics.makeFrame(time: t, surfaceSize: size, surfaceScale: 2, camera: pose, anchorRect: anchor,
                                              anchorVisible: true, reduceMotion: false)
                let px = r.render(frame, width: 786, height: 1704, clear: glass)
                try writePNG(px, width: 786, height: 1704, to: out.appendingPathComponent(name))
                written.append(name)
            }
            physics.advance(by: 1 / hz)
        }
        // 05a-05d: the docked bottom-left button at 3x (256x256 crop around the 44 pt anchor) for each mode on a dark
        // glass backdrop: 1-simplex line segment (speech-resonant, audioRms 0.72), 2-simplex triangle, 3-simplex
        // tetrahedron, 4-simplex 5-cell.
        var tt = 2.4
        while tt < 4.4 {
            tt += 1 / hz
            _ = solver.pose(at: tt, targetRect: anchor, generation: 1, reduceMotion: false, phase: .docked)
        }
        let dockedPose = solver.pose(at: tt, targetRect: anchor, generation: 1, reduceMotion: false, phase: .docked)
        XCTAssertEqual(dockedPose.dockT, 1, accuracy: 1e-5)
        let buttons: [(SimplexMode, String, Float)] = [(.listening, "05a-btn-listening-1d.png", 0.72),
                                                       (.paused, "05b-btn-paused-2d.png", 0),
                                                       (.playing, "05c-btn-playing-3d.png", 0),
                                                       (.thinking, "05d-btn-thinking-4d.png", 0)]
        var buttonStrokes: [SimplexMode: Int] = [:]
        for (mode, name, rms) in buttons {
            let p = SimplexPhysics(mode: mode)
            p.setAudioRms(rms)
            for _ in 0..<Int(9 * hz) { p.advance(by: 1 / hz) }
            let f = p.makeFrame(time: 9.35, surfaceSize: size, surfaceScale: 3, camera: dockedPose, anchorRect: anchor,
                                anchorVisible: true, reduceMotion: false)
            let hero = p.makeFrame(time: 9.35, surfaceSize: size, surfaceScale: 2,
                                   camera: SimplexTrajectorySolver.heroPose(size), anchorRect: anchor,
                                   anchorVisible: true, reduceMotion: false)
            let heroName = name.replacingOccurrences(of: "05", with: "06").replacingOccurrences(of: "btn", with: "hero")
            let heroPixels = r.render(hero, width: 786, height: 1704, clear: glass)
            try writePNG(heroPixels, width: 786, height: 1704, to: out.appendingPathComponent(heroName))
            written.append(heroName)
            XCTAssertEqual(hero.strokes.count, f.strokes.count, "same simplex at both scales")
            buttonStrokes[mode] = f.strokes.count
            let big = r.render(f, width: 1179, height: 2556, clear: glass)
            let cx = Int(anchor.midX * 3), cy = Int(anchor.midY * 3)
            let ox = max(0, min(1179 - 256, cx - 128)), oy = max(0, min(2556 - 256, cy - 128))
            var crop = [UInt8](repeating: 0, count: 256 * 256 * 4)
            for row in 0..<256 {
                let src = ((oy + row) * 1179 + ox) * 4
                crop.replaceSubrange((row * 256 * 4)..<((row + 1) * 256 * 4), with: big[src..<(src + 256 * 4)])
            }
            try writePNG(crop, width: 256, height: 256, to: out.appendingPathComponent(name))
            written.append(name)
        }
        XCTAssertEqual(buttonStrokes[.listening], 1)
        XCTAssertEqual(buttonStrokes[.paused], 6)
        XCTAssertEqual(buttonStrokes[.playing], 6)
        XCTAssertEqual(buttonStrokes[.thinking], 10)
        XCTAssertEqual(written.count, 12)
        for name in written {
            let attrs = try FileManager.default.attributesOfItem(atPath: out.appendingPathComponent(name).path)
            XCTAssertGreaterThan((attrs[.size] as? NSNumber)?.intValue ?? 0, 1000, "\(name) is a non-empty PNG")
        }
    }

    private func writePNG(_ bgra: [UInt8], width: Int, height: Int, to url: URL, opaque: Bool = false) throws {
        var data = bgra
        let cs = CGColorSpace(name: CGColorSpace.sRGB)!
        let alpha: CGImageAlphaInfo = opaque ? .noneSkipFirst : .premultipliedFirst
        let info = alpha.rawValue | CGBitmapInfo.byteOrder32Little.rawValue
        guard let image: CGImage = data.withUnsafeMutableBytes({ raw -> CGImage? in
            guard let ctx = CGContext(data: raw.baseAddress, width: width, height: height, bitsPerComponent: 8,
                                      bytesPerRow: width * 4, space: cs, bitmapInfo: info) else { return nil }
            return ctx.makeImage()
        }), let dest = CGImageDestinationCreateWithURL(url as CFURL, "public.png" as CFString, 1, nil) else {
            throw NSError(domain: "SimplexTests", code: 1, userInfo: [NSLocalizedDescriptionKey: "png encode failed"])
        }
        CGImageDestinationAddImage(dest, image, nil)
        guard CGImageDestinationFinalize(dest) else {
            throw NSError(domain: "SimplexTests", code: 2, userInfo: [NSLocalizedDescriptionKey: "png write failed"])
        }
    }
    #endif
}

#if canImport(Metal)
/// Offline mirror of `SimplexMetalHost.RenderEngine.render` (the host is iOS-only): the same four premultiplied
/// source-over pipelines and draw order, rendered into a CPU-readable BGRA8 texture so the real shaders can be
/// inspected and pixel-tested on macOS.
final class SimplexOfflineRenderer {
    private let device: MTLDevice
    private let queue: MTLCommandQueue
    private var pipelines: [String: MTLRenderPipelineState] = [:]

    init?() {
        guard let device = MTLCreateSystemDefaultDevice(), let queue = device.makeCommandQueue(),
              let library = try? device.makeLibrary(source: SimplexMetalShaders.source, options: nil) else { return nil }
        self.device = device
        self.queue = queue
        let pairs: [(String, String, String)] = [
            ("wash", SimplexMetalShaders.washVertex, SimplexMetalShaders.washFragment),
            ("stroke", SimplexMetalShaders.strokeVertex, SimplexMetalShaders.strokeFragment),
            ("quantum", SimplexMetalShaders.quantumVertex, SimplexMetalShaders.quantumFragment),
            ("bridge", SimplexMetalShaders.bridgeVertex, SimplexMetalShaders.bridgeFragment),
        ]
        for (name, v, f) in pairs {
            guard let vf = library.makeFunction(name: v), let ff = library.makeFunction(name: f) else { return nil }
            let desc = MTLRenderPipelineDescriptor()
            desc.vertexFunction = vf
            desc.fragmentFunction = ff
            let a = desc.colorAttachments[0]!
            a.pixelFormat = .bgra8Unorm
            a.isBlendingEnabled = true
            a.rgbBlendOperation = .add
            a.alphaBlendOperation = .add
            a.sourceRGBBlendFactor = .one
            a.destinationRGBBlendFactor = .oneMinusSourceAlpha
            a.sourceAlphaBlendFactor = .one
            a.destinationAlphaBlendFactor = .oneMinusSourceAlpha
            guard let state = try? device.makeRenderPipelineState(descriptor: desc) else { return nil }
            pipelines[name] = state
        }
    }

    func render(_ frame: SimplexFrame, width: Int, height: Int, clear: MTLClearColor) -> [UInt8] {
        let td = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .bgra8Unorm, width: width, height: height, mipmapped: false)
        td.usage = [.renderTarget, .shaderRead]
        td.storageMode = .shared
        let texture = device.makeTexture(descriptor: td)!
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = texture
        pass.colorAttachments[0].loadAction = .clear
        pass.colorAttachments[0].storeAction = .store
        pass.colorAttachments[0].clearColor = clear
        let cb = queue.makeCommandBuffer()!
        let enc = cb.makeRenderCommandEncoder(descriptor: pass)!
        var uniforms = frame.uniforms
        let ub = device.makeBuffer(bytes: &uniforms, length: MemoryLayout<SimplexUniforms>.stride, options: .storageModeShared)!
        func buffer<T>(_ items: [T]) -> MTLBuffer {
            items.withUnsafeBufferPointer { device.makeBuffer(bytes: $0.baseAddress!, length: items.count * MemoryLayout<T>.stride, options: .storageModeShared)! }
        }
        if frame.washAlpha > 0.0001 {
            enc.setRenderPipelineState(pipelines["wash"]!)
            enc.setFragmentBuffer(ub, offset: 0, index: 0)
            enc.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 3)
        }
        if !frame.strokes.isEmpty {
            enc.setRenderPipelineState(pipelines["stroke"]!)
            enc.setVertexBuffer(ub, offset: 0, index: 0)
            enc.setVertexBuffer(buffer(frame.strokes), offset: 0, index: 1)
            enc.setFragmentBuffer(ub, offset: 0, index: 0)
            enc.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: SimplexMetalShaders.strokeSegments * 6, instanceCount: frame.strokes.count)
        }
        if !frame.freeQuanta.isEmpty {
            enc.setRenderPipelineState(pipelines["quantum"]!)
            enc.setVertexBuffer(ub, offset: 0, index: 0)
            enc.setVertexBuffer(buffer(frame.freeQuanta), offset: 0, index: 1)
            enc.setFragmentBuffer(ub, offset: 0, index: 0)
            enc.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 6, instanceCount: frame.freeQuanta.count)
        }
        if !frame.bridges.isEmpty {
            enc.setRenderPipelineState(pipelines["bridge"]!)
            enc.setVertexBuffer(ub, offset: 0, index: 0)
            enc.setVertexBuffer(buffer(frame.bridges), offset: 0, index: 1)
            enc.setFragmentBuffer(ub, offset: 0, index: 0)
            enc.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: SimplexMetalShaders.bridgeSegments * 6, instanceCount: frame.bridges.count)
        }
        enc.endEncoding()
        cb.commit()
        cb.waitUntilCompleted()
        var pixels = [UInt8](repeating: 0, count: width * height * 4)
        texture.getBytes(&pixels, bytesPerRow: width * 4, from: MTLRegionMake2D(0, 0, width, height), mipmapLevel: 0)
        return pixels
    }
}
#endif
