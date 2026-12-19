import XCTest
@testable import AutoradioKit
#if canImport(Metal)
import Metal
#endif

// Track 1c (K13) failure list, written first:
//  S1  a snapshot is not exactly 128 bytes / wrong field offsets / a round-trip loses values / bad magic, version,
//      byte count, truncation, CRC or non-finite or out-of-range values are accepted.
//  S2  simplex.bin is written non-atomically or a corrupted/partial file is accepted as a snapshot.
//  S3  offline cooling is not monotonic or finite for 1 s, 60 s, 1 h, 24 h, or a negative clock change is not clamped.
//  S4  simplex geometry for d in [2,5] is not regular, loses vertex gaps, is discontinuous in fractional d, or is non-finite.
//  S5  Section 15 fails: the Verdigris spine (r=0) is not strictly brighter than the darkened rim (r=0.72) for any
//      arc position s and energy E in [0,3]; the feather does not fall to alpha 0 at r=1.
//  S6  the launch-to-dock trajectory is not C1, misses the target rect at t=1, jumps when retargeted mid-flight,
//      resets on a missing anchor, or flies under Reduce Motion.
//  S7  the restored pose jumps instead of converging from the canonical launch pose over 450-700 ms.
//  S8  the physics step produces NaN/Inf or leaves physical ranges; tap/mode/snapshot summary/quantum phases fail.
//  S9  the embedded MSL source does not compile on Metal, misses a pass function, or GPU struct layouts mismatch Swift.
//  S10 the mailbox loses the latest value or races between threads.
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

    func testRegularSimplexGeometryForDimensions2To5() {
        for d in 2...5 {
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
        for step in 0...60 {
            let d = 2.0 + Float(step) * 0.05
            let verts = SimplexGeometry.vertices(dimension: d)
            XCTAssertTrue(verts.allSatisfy { $0.isFinite })
            XCTAssertGreaterThanOrEqual(verts.count, 3)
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
        let expected = tri[0] + (tri[1] - tri[0]) * 0.79
        XCTAssertEqual((target - expected).length, 0, accuracy: 1e-5)
        XCTAssertEqual(SimplexGeometry.nozzleReach(vertexCount: 3), 0.64, accuracy: 1e-6)
        XCTAssertEqual(SimplexGeometry.nozzleReach(vertexCount: 4), 0.64 * 0.68, accuracy: 1e-6)
        XCTAssertEqual(SimplexGeometry.nozzleReach(vertexCount: 5), 0.64 * 0.84, accuracy: 1e-6)
        XCTAssertEqual(SimplexGeometry.catcherAdvance(count: 3), 1)
        XCTAssertEqual(SimplexGeometry.catcherAdvance(count: 4), 1)
        XCTAssertEqual(SimplexGeometry.catcherAdvance(count: 5), 2)
        XCTAssertEqual(SimplexGeometry.catcherAdvance(count: 6), 1)
        // Givens rotations preserve length.
        let p = SimplexV5(x: 0.3, y: -0.4, z: 0.5, w: -0.2, v: 0.1)
        let rotated = SimplexGeometry.rotate(p, angles: [0.4, -0.3, 0.8, 0.2, -0.6, 0.9])
        XCTAssertEqual(rotated.length, p.length, accuracy: 1e-4)
    }

    // MARK: S5 Section 15 luminance invariant

    func testSection15LuminanceInvariantAcrossEnergyAndArc() {
        for eStep in 0...12 {
            let energy = Float(eStep) * 0.25 // E in [0, 3]
            for sStep in 0...20 {
                let s = Float(sStep) / 20
                let spine = SimplexStrokeProfile.color(radius: 0, energy: energy, along: s)
                let rim = SimplexStrokeProfile.color(radius: 0.72, energy: energy, along: s)
                XCTAssertEqual(spine.a, 1, accuracy: 1e-6)
                XCTAssertEqual(rim.a, 1, accuracy: 1e-6)
                XCTAssertGreaterThan(spine.luminance, rim.luminance + 0.02,
                                     "section 15: spine r=0 must be strictly brighter than darkened rim r=0.72 (E=\(energy), s=\(s))")
            }
        }
        // Higher energy lifts the luminous core; the rim stays dark.
        let rest = SimplexStrokeProfile.color(radius: 0, energy: 0, along: 0.3)
        let lit = SimplexStrokeProfile.color(radius: 0, energy: 3, along: 0.3)
        XCTAssertGreaterThan(lit.luminance, rest.luminance)
        let rimRest = SimplexStrokeProfile.color(radius: 0.72, energy: 0, along: 0.3)
        let rimLit = SimplexStrokeProfile.color(radius: 0.72, energy: 3, along: 0.3)
        XCTAssertLessThan(rimLit.luminance, 0.05)
        XCTAssertLessThan(rimLit.luminance, rimRest.luminance + 0.02)
        // Outer feather falls to zero alpha at the brush edge.
        XCTAssertEqual(SimplexStrokeProfile.color(radius: 1.0, energy: 1, along: 0.5).a, 0, accuracy: 1e-5)
        XCTAssertGreaterThan(SimplexStrokeProfile.color(radius: 0.88, energy: 1, along: 0.5).a, 0.99)
        XCTAssertLessThan(SimplexStrokeProfile.color(radius: 0.95, energy: 1, along: 0.5).a, SimplexStrokeProfile.color(radius: 0.88, energy: 1, along: 0.5).a)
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
        XCTAssertEqual(first.center.y, 844 * 0.52, accuracy: 1)
        XCTAssertEqual(first.radius, CGFloat(0.34 * 390 * 3.5), accuracy: 1)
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

    // MARK: S6b launch hold and dock transition (B1)

    func testLaunchHoldHoldsCanonicalPoseUntilDockedPhaseStartsFlight() {
        let size = CGSize(width: 390, height: 844)
        let target = CGRect(x: 20, y: 800, width: 36, height: 36)
        let canonical = SimplexTrajectorySolver.canonicalPose(size)
        var solver = SimplexTrajectorySolver(surfaceSize: size)
        // While phase == .loading, dockT == 0 and washAlpha == 1 even after > 3 s with a valid anchor rect.
        for step in 0...400 {
            let t = Double(step) * 0.01
            let p = solver.pose(at: t, targetRect: target, generation: 1, reduceMotion: false, phase: .loading)
            XCTAssertEqual(p.center.x, canonical.center.x, accuracy: 0.01)
            XCTAssertEqual(p.center.y, canonical.center.y, accuracy: 0.01)
            XCTAssertEqual(p.radius, canonical.radius, accuracy: 0.01)
            XCTAssertEqual(p.dockT, 0, accuracy: 1e-5, "launch hold keeps dockT at 0 (t=\(t))")
            XCTAssertEqual(p.washAlpha, 1, accuracy: 1e-5, "launch hold keeps washAlpha at 1 (t=\(t))")
            XCTAssertEqual(solver.trajectoryPhase, .launchHold)
        }
        // Transitioning .loading -> .docked begins a smooth 1.9 s flight and lands on dockT == 1, washAlpha == 0.
        let start = 4.0
        let transition = solver.pose(at: start, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        XCTAssertEqual(transition.dockT, 0, accuracy: 1e-5)
        XCTAssertEqual(transition.washAlpha, 1, accuracy: 1e-5)
        XCTAssertEqual(transition.center.x, canonical.center.x, accuracy: 1)
        XCTAssertEqual(solver.trajectoryPhase, .flying)
        var previous = transition
        var midPose: SimplexCameraPose?
        for step in 1...190 {
            let t = start + Double(step) * 0.01
            let p = solver.pose(at: t, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
            XCTAssertGreaterThanOrEqual(p.dockT, previous.dockT - 1e-5)
            XCTAssertLessThanOrEqual(p.washAlpha, previous.washAlpha + 1e-5)
            if step == 1 {
                let jump = hypot(p.center.x - canonical.center.x, p.center.y - canonical.center.y)
                XCTAssertLessThan(jump, 10, "flight begins smoothly from the canonical launch pose, never snapping")
                XCTAssertLessThan(abs(p.radius - canonical.radius), 10)
            }
            if step == 95 { midPose = p }
            previous = p
        }
        XCTAssertNotNil(midPose)
        let mid = midPose ?? canonical
        XCTAssertGreaterThan(mid.dockT, 0.1)
        XCTAssertLessThan(mid.dockT, 0.9)
        let end = solver.pose(at: start + 1.9, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        XCTAssertEqual(end.center.x, target.midX, accuracy: 1e-3)
        XCTAssertEqual(end.center.y, target.midY, accuracy: 1e-3)
        XCTAssertEqual(end.radius, SimplexTrajectorySolver.dockRadius(for: target), accuracy: 1e-3)
        XCTAssertEqual(end.dockT, 1, accuracy: 1e-5)
        XCTAssertEqual(end.washAlpha, 0, accuracy: 1e-5)
        XCTAssertEqual(solver.trajectoryPhase, .docked)
        // A direct boot into .docked (no loading observed) runs one smooth flight from canonical too.
        var direct = SimplexTrajectorySolver(surfaceSize: size)
        let d0 = direct.pose(at: 0, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        XCTAssertEqual(d0.center.x, canonical.center.x, accuracy: 1)
        XCTAssertEqual(d0.center.y, canonical.center.y, accuracy: 1)
        XCTAssertEqual(d0.dockT, 0, accuracy: 1e-5)
        XCTAssertEqual(d0.washAlpha, 1, accuracy: 1e-5)
        let dMid = direct.pose(at: 0.95, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        XCTAssertGreaterThan(dMid.dockT, 0.1)
        XCTAssertLessThan(dMid.dockT, 0.9)
        let dEnd = direct.pose(at: 1.9, targetRect: target, generation: 1, reduceMotion: false, phase: .docked)
        XCTAssertEqual(dEnd.dockT, 1, accuracy: 1e-5)
        XCTAssertEqual(dEnd.washAlpha, 0, accuracy: 1e-5)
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
        XCTAssertTrue(s.dimension >= 2 && s.dimension <= 5)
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
                                      camera: SimplexTrajectorySolver.canonicalPose(CGSize(width: 390, height: 844)),
                                      anchorRect: CGRect(x: 20, y: 800, width: 36, height: 36), anchorVisible: true, reduceMotion: false)
        XCTAssertFalse(frame.strokes.isEmpty)
        XCTAssertLessThanOrEqual(frame.strokes.count, 24)
        for stroke in frame.strokes {
            for v in [stroke.p0, stroke.p1, stroke.p2, stroke.p3] { XCTAssertTrue(v.x.isFinite && v.y.isFinite) }
            XCTAssertTrue(stroke.params.x.isFinite && stroke.params.x > 0)
        }
        XCTAssertFalse(frame.boundQuanta.isEmpty)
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
}
