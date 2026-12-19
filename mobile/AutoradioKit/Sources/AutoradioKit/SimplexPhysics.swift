// NATIVE CODE — platform-only reason beside this file (AGENTS.md): the continuous 120 Hz off-main-thread
// CAMetalLayer GPU renderer + CADisplayLink + atomic simplex.bin persistence that shared Exact code cannot
// drive. This file is the pure, testable simulation: continuous n-simplex geometry (d in [2,5]), bound
// peristaltic quanta, unbound Chardonnay mediating field, Section 15 darker-edge/luminous-core stroke
// profile, Section 16 triadic palette, mode drivers and the logarithmic launch-to-dock trajectory solver.
import Foundation
import CoreGraphics

// MARK: - Colour and palette (Section 15 / Section 16)

public struct SimplexColor: Equatable, Sendable {
    public var r: Float
    public var g: Float
    public var b: Float
    public var a: Float

    public init(r: Float, g: Float, b: Float, a: Float = 1) {
        self.r = r; self.g = g; self.b = b; self.a = a
    }

    public init(hex: UInt32, alpha: Float = 1) {
        self.r = Float((hex >> 16) & 0xFF) / 255
        self.g = Float((hex >> 8) & 0xFF) / 255
        self.b = Float(hex & 0xFF) / 255
        self.a = alpha
    }

    public func withAlpha(_ alpha: Float) -> SimplexColor {
        SimplexColor(r: r, g: g, b: b, a: max(0, min(1, alpha)))
    }

    public func mixed(with other: SimplexColor, _ t: Float) -> SimplexColor {
        let k = max(0, min(1, t))
        return SimplexColor(r: r + (other.r - r) * k,
                             g: g + (other.g - g) * k,
                             b: b + (other.b - b) * k,
                             a: a + (other.a - a) * k)
    }

    public func scaled(_ k: Float) -> SimplexColor {
        SimplexColor(r: min(1, max(0, r * k)), g: min(1, max(0, g * k)), b: min(1, max(0, b * k)), a: a)
    }

    /// Relative luminance of the sRGB colour (Rec. 709 linear working space).
    public var luminance: Float {
        func lin(_ c: Float) -> Float { c <= 0.04045 ? c / 12.92 : pow((c + 0.055) / 1.055, 2.4) }
        return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b)
    }
}

public enum SimplexPalette {
    // Cinnabar field
    public static let cinnabarDeep = SimplexColor(hex: 0x8F1D18)
    public static let cinnabarMid = SimplexColor(hex: 0xA3241D)
    public static let cinnabarEdge = SimplexColor(hex: 0xB8494C)
    // Rothko Chardonnay mediating field
    public static let chardonnayLight = SimplexColor(hex: 0xF5DB94)
    public static let chardonnayCore = SimplexColor(hex: 0xFCEBB8)
    public static let chardonnayMid = SimplexColor(hex: 0xE0BD63)
    public static let chardonnayDeep = SimplexColor(hex: 0xBD8F3B)
    // Verdigris structure
    public static let verdigrisBody = SimplexColor(hex: 0x0C9290)
    public static let verdigrisHalo = SimplexColor(hex: 0x30D6CE)
    public static let verdigrisMint = SimplexColor(hex: 0x9AFAF0)
    public static let pineAbyss = SimplexColor(hex: 0x023438)
    public static let pineDeeper = SimplexColor(hex: 0x012226)
    public static let prussianShadow = SimplexColor(hex: 0x031426)
    public static let entanglement = SimplexColor(hex: 0xD7FFF8)
}

/// Section 15 owner invariant (2026-12-19): for every arc position s and every energy E >= 0, the Verdigris
/// stroke spine (r = 0) is strictly brighter than its darkened pine-abyss rim (r ~= 0.72) before the soft
/// feather into Cinnabar or premultiplied transparent Liquid Glass.
public enum SimplexStrokeProfile {
    public static let coreRadius: Float = 0.55
    public static let rimRadius: Float = 0.72
    public static let featherStart: Float = 0.88
    public static let featherEnd: Float = 1.0

    public static func coreColor(energy: Float, along s: Float) -> SimplexColor {
        let e = min(1, max(0, energy / 3.0))
        let rest = SimplexPalette.verdigrisBody
        let mid = SimplexPalette.verdigrisHalo
        let high = SimplexPalette.verdigrisMint
        var c: SimplexColor
        if e <= 0.55 {
            c = rest.mixed(with: mid, e / 0.55)
        } else {
            c = mid.mixed(with: high, (e - 0.55) / 0.45)
        }
        // Differential chromatic temperature along the arc under illumination (slight warm/cool shift).
        let warm = 0.030 * sin(2 * Float.pi * s + 0.4) * e
        c.r = min(1, max(0, c.r + warm))
        c.b = min(1, max(0, c.b - warm * 0.6))
        c.a = 1
        return c
    }

    public static func rimColor(energy: Float, along s: Float) -> SimplexColor {
        let e = min(1, max(0, energy / 3.0))
        let rest = SimplexPalette.pineAbyss.mixed(with: SimplexPalette.pineDeeper, e)
        // Under high core illumination the vessel deepens into rich Prussian-indigo shadow: contrast sharpens.
        var c = rest.mixed(with: SimplexPalette.prussianShadow, 0.62 * e)
        // Subtle painted pigment variation along the arc; always far below the luminous core.
        let pigment = 0.010 * sin(2 * Float.pi * s * 1.5 + 1.1) * (0.4 + 0.6 * e)
        c.r = min(1, max(0, c.r + pigment * 0.35))
        c.g = min(1, max(0, c.g + pigment * 0.65))
        c.b = min(1, max(0, c.b + pigment))
        c.a = 1
        return c
    }

    /// Radial colour profile across the normalized stroke cross-section r in [0, 1].
    public static func color(radius r: Float, energy: Float, along s: Float) -> SimplexColor {
        let q = max(0, min(1, r))
        let core = coreColor(energy: energy, along: s)
        let rim = rimColor(energy: energy, along: s)
        if q <= coreRadius {
            return core
        }
        if q < featherStart {
            // Soft brush blend from the luminous core into the darker pigment rim, then held as the vessel rim.
            let edgeMix = smoothstep(0.55, 0.68, q)
            let c = core.mixed(with: rim, edgeMix)
            return c
        }
        let t = (q - featherStart) / (featherEnd - featherStart)
        let edge = rim.mixed(with: SimplexPalette.cinnabarDeep, 0.55 * t)
        let alpha = 1 - smootherstep01(t)
        return edge.withAlpha(alpha)
    }
}

private func smoothstep(_ a: Float, _ b: Float, _ x: Float) -> Float {
    guard b > a else { return x >= b ? 1 : 0 }
    let t = max(0, min(1, (x - a) / (b - a)))
    return t * t * (3 - 2 * t)
}
private func smootherstep01(_ x: Float) -> Float {
    let c = max(0, min(1, x))
    return c * c * c * (c * (c * 6 - 15) + 10)
}

// MARK: - Continuous n-simplex geometry (5D basis)

public struct SimplexV5: Equatable, Sendable {
    public var x: Float
    public var y: Float
    public var z: Float
    public var w: Float
    public var v: Float

    public init(x: Float = 0, y: Float = 0, z: Float = 0, w: Float = 0, v: Float = 0) {
        self.x = x; self.y = y; self.z = z; self.w = w; self.v = v
    }

    public static let zero = SimplexV5()
    public static func + (a: SimplexV5, b: SimplexV5) -> SimplexV5 { SimplexV5(x: a.x + b.x, y: a.y + b.y, z: a.z + b.z, w: a.w + b.w, v: a.v + b.v) }
    public static func - (a: SimplexV5, b: SimplexV5) -> SimplexV5 { SimplexV5(x: a.x - b.x, y: a.y - b.y, z: a.z - b.z, w: a.w - b.w, v: a.v - b.v) }
    public static func * (a: SimplexV5, k: Float) -> SimplexV5 { SimplexV5(x: a.x * k, y: a.y * k, z: a.z * k, w: a.w * k, v: a.v * k) }
    public static func / (a: SimplexV5, k: Float) -> SimplexV5 { k == 0 ? .zero : a * (1 / k) }
    public func dot(_ b: SimplexV5) -> Float { x * b.x + y * b.y + z * b.z + w * b.w + v * b.v }
    public var length: Float { dot(self).squareRoot() }
    public var normalized: SimplexV5 { let l = length; return l > 1e-6 ? self / l : .zero }
    public static func lerp(_ a: SimplexV5, _ b: SimplexV5, _ t: Float) -> SimplexV5 { a + (b - a) * max(0, min(1, t)) }
    public var components: [Float] { [x, y, z, w, v] }
    public var isFinite: Bool { x.isFinite && y.isFinite && z.isFinite && w.isFinite && v.isFinite }
}

public enum SimplexGeometry {
    /// Regular n-simplex with circumradius 1 in the first n coordinates, recursively from the 1-simplex:
    /// v'_i = (sqrt(1 - m^-2) v_i, -1/m), v'_m = (0, ..., 0, 1).
    public static func regularVertices(dimension n: Int) -> [SimplexV5] {
        let clamped = min(5, max(1, n))
        var verts: [[Float]] = [[1], [-1]]
        if clamped >= 2 {
            for m in 2...clamped {
                let scale = (1 - 1 / (Float(m) * Float(m))).squareRoot()
                var next: [[Float]] = []
                for old in verts {
                    var row = old.map { $0 * scale }
                    row.append(-1 / Float(m))
                    next.append(row)
                }
                var newest = [Float](repeating: 0, count: m)
                newest[m - 1] = 1
                next.append(newest)
                verts = next
            }
        }
        return verts.map { row in
            SimplexV5(x: row.count > 0 ? row[0] : 0,
                      y: row.count > 1 ? row[1] : 0,
                      z: row.count > 2 ? row[2] : 0,
                      w: row.count > 3 ? row[3] : 0,
                      v: row.count > 4 ? row[4] : 0)
        }
    }

    /// Active vertex count for continuous dimension d in [2, 5].
    public static func activeVertexCount(dimension d: Float) -> Int {
        let clamped = min(5, max(2, d))
        let lo = Int(floor(clamped))
        let frac = clamped - Float(lo)
        return frac < 1e-4 ? lo + 1 : min(6, lo + 2)
    }

    /// Interpolate adjacent integer simplex embeddings with smoothstep and the fractional dimension. At an
    /// integer d the exact regular simplex is returned. For fractional d the extra vertex grows out of the
    /// lower simplex centroid so the transition is continuous and never degenerates.
    public static func vertices(dimension d: Float) -> [SimplexV5] {
        let clamped = min(5, max(2, d))
        let lo = Int(floor(clamped))
        let frac = clamped - Float(lo)
        let a = regularVertices(dimension: lo)
        if lo >= 5 || frac < 1e-5 { return a }
        let b = regularVertices(dimension: lo + 1)
        let s = frac * frac * (3 - 2 * frac)
        var centroid = SimplexV5.zero
        for v in a { centroid = centroid + v }
        centroid = centroid / Float(a.count)
        var out: [SimplexV5] = []
        out.reserveCapacity(b.count)
        for i in 0..<a.count where i < b.count {
            out.append(SimplexV5.lerp(a[i], b[i], s))
        }
        for i in a.count..<b.count {
            out.append(SimplexV5.lerp(centroid, b[i], s))
        }
        return out
    }

    public static func vertexGaps(_ verts: [SimplexV5]) -> [Float] {
        var gaps: [Float] = []
        for i in 0..<verts.count {
            for j in (i + 1)..<verts.count {
                gaps.append((verts[i] - verts[j]).length)
            }
        }
        return gaps
    }

    public static func centroid(_ verts: [SimplexV5]) -> SimplexV5 {
        guard !verts.isEmpty else { return .zero }
        var sum = SimplexV5.zero
        for v in verts { sum = sum + v }
        return sum / Float(verts.count)
    }

    /// Chiral stroke target: T_i = V_i + 0.79 (V_{i+1} - V_i).
    public static func chiralTarget(vertices verts: [SimplexV5], index i: Int) -> SimplexV5 {
        guard verts.count > 1 else { return verts.first ?? .zero }
        let a = verts[i % verts.count]
        let b = verts[(i + 1) % verts.count]
        return a + (b - a) * 0.79
    }

    /// Inner nozzle reach: triangle 0.64; higher-dimensional chords 0.64 * 0.68 or 0.64 * 0.84.
    public static func nozzleReach(vertexCount: Int) -> Float {
        if vertexCount <= 3 { return 0.64 }
        if vertexCount == 4 { return 0.64 * 0.68 }
        return 0.64 * 0.84
    }

    public static func nozzle(vertices verts: [SimplexV5], index i: Int) -> SimplexV5 {
        let corner = chiralTarget(vertices: verts, index: i)
        let c = centroid(verts)
        return SimplexV5.lerp(corner, c, nozzleReach(vertexCount: verts.count))
    }

    /// The catcher advances by the largest integer at most N/2 coprime to N.
    public static func catcherAdvance(count n: Int) -> Int {
        guard n > 1 else { return 1 }
        for candidate in stride(from: n / 2, through: 1, by: -1) {
            var a = candidate
            var b = n
            while b != 0 { let t = a % b; a = b; b = t }
            if a == 1 { return candidate }
        }
        return 1
    }

    /// Six driven Givens rotation planes embedded in five dimensions: XY, XZ, YZ, XW, ZW, XV.
    public static func rotate(_ p: SimplexV5, angles: [Float]) -> SimplexV5 {
        func a(_ i: Int) -> Float { i < angles.count ? angles[i] : 0 }
        var x = p.x, y = p.y, z = p.z, w = p.w, v = p.v
        func pair(_ u: inout Float, _ t: inout Float, _ angle: Float) {
            let c = cos(angle), s = sin(angle)
            let nu = u * c - t * s
            let nt = u * s + t * c
            u = nu; t = nt
        }
        pair(&x, &y, a(0)) // XY
        pair(&x, &z, a(1)) // XZ
        pair(&y, &z, a(2)) // YZ
        pair(&x, &w, a(3)) // XW
        pair(&z, &w, a(4)) // ZW
        pair(&x, &v, a(5)) // XV
        return SimplexV5(x: x, y: y, z: z, w: w, v: v)
    }

    /// Staged perspective distance for dimension d (3.80 at d=2, 3.10 at d=5, 3.45 mid).
    public static func perspectiveDistance(dimension d: Float) -> Float {
        let t = max(0, min(1, (d - 2) / 3))
        return 3.80 + (3.10 - 3.80) * t
    }

    public static func project(_ p: SimplexV5, distance: Float) -> (x: Float, y: Float, depth: Float) {
        let f = distance / max(0.5, distance - p.z)
        return (p.x * f, p.y * f, p.z)
    }
}

// MARK: - Camera / launch-to-dock trajectory solver

public struct SimplexCameraPose: Equatable, Sendable {
    public var center: CGPoint
    public var radius: CGFloat
    public var dockT: Float
    public var washAlpha: Float

    public init(center: CGPoint, radius: CGFloat, dockT: Float, washAlpha: Float) {
        self.center = center; self.radius = radius; self.dockT = dockT; self.washAlpha = washAlpha
    }
}

/// The launch-loading phase passed by the Exact contract (`phase="loading"` while `launchLoading` is true,
/// `phase="docked"` once hydration finishes). The solver holds the canonical full-screen composition during
/// `.loading` and starts its one 1.9 s flight only on the `.loading` -> `.docked` transition (or on boot
/// straight into `.docked`).
public enum SimplexViewPhase: String, Equatable, Sendable {
    case loading
    case docked
}

/// The explicit trajectory state: holding the canonical launch composition, flying toward the anchor rect,
/// or docked exactly on it.
public enum SimplexTrajectoryPhase: String, Equatable, Sendable {
    case launchHold
    case flying
    case docked
}

/// One persistent camera for the whole launch-to-dock flight: C0 = (0.5W, 0.52H),
/// R0 = 0.34 min(W,H) * 3.5, cubic Bezier through P1/P2 into the anchor rect, logarithmic scale
/// exp((1-D) log R0 + D log Rdock), D = smootherstep(elapsed / 1.9 s). While the contract phase is
/// `.loading`, the segment is `.launchHold` (canonical pose, dockT = 0, washAlpha = 1) regardless of any
/// anchor rect; flight starts only when the phase becomes `.docked` with a valid dock rect (or immediately
/// from the canonical pose on a direct non-loading boot). A mid-flight target change rebuilds the
/// remaining segment as a cubic Hermite from the current position and velocity, keeping position, velocity
/// and scale C1 and carrying `dockT`/`washAlpha` forward monotonically.
public struct SimplexTrajectorySolver: Sendable {
    public var duration: Double
    public private(set) var surfaceSize: CGSize
    public private(set) var trajectoryPhase: SimplexTrajectoryPhase = .launchHold
    private var flightStart: Double?
    private var flightEnd: Double = 0
    private var target: CGRect = .zero
    private var lastTarget: CGRect = .zero
    private var lastGeneration: UInt64 = 0
    private var heldPose: SimplexCameraPose?
    private enum Segment {
        case launchHold
        case none
        case bezier(start: Double, end: Double, target: CGPoint, logTargetRadius: Float, dockStart: Float)
        case hermite(start: Double, end: Double, p0: CGPoint, m0: CGPoint, p1: CGPoint,
                     logR0: Float, dlogR0: Float, logR1: Float, dockStart: Float)
    }
    private var segment: Segment = .launchHold

    public init(surfaceSize: CGSize = .zero, duration: Double = 1.9) {
        self.surfaceSize = surfaceSize
        self.duration = duration
    }

    public mutating func resize(_ size: CGSize) {
        surfaceSize = size
    }

    public static func canonicalCenter(_ size: CGSize) -> CGPoint {
        CGPoint(x: size.width * 0.5, y: size.height * 0.52)
    }

    public static func canonicalRadius(_ size: CGSize) -> CGFloat {
        max(1, 0.34 * min(size.width, size.height) * 3.5)
    }

    public static func canonicalPose(_ size: CGSize) -> SimplexCameraPose {
        SimplexCameraPose(center: canonicalCenter(size), radius: canonicalRadius(size), dockT: 0, washAlpha: 1)
    }

    public static func dockRadius(for rect: CGRect) -> CGFloat {
        max(1, min(rect.width, rect.height) * 0.38)
    }

    public static func dockedPose(for rect: CGRect) -> SimplexCameraPose {
        SimplexCameraPose(center: CGPoint(x: rect.midX, y: rect.midY), radius: dockRadius(for: rect), dockT: 1, washAlpha: 0)
    }

    public mutating func pose(at time: Double, targetRect: CGRect?, generation: UInt64, reduceMotion: Bool,
                              phase: SimplexViewPhase = .docked) -> SimplexCameraPose {
        let result = computePose(at: time, targetRect: targetRect, generation: generation,
                                 reduceMotion: reduceMotion, phase: phase)
        heldPose = result
        return result
    }

    private mutating func computePose(at time: Double, targetRect: CGRect?, generation: UInt64,
                                      reduceMotion: Bool, phase: SimplexViewPhase) -> SimplexCameraPose {
        if phase == .loading {
            // `.launchHold`: while `launchLoading` is true, keep the canonical oversized Simplex centered
            // on the full-bleed Cinnabar + Chardonnay wash and never start the flight, even if the bar
            // mark's anchor rect is already known.
            flightStart = nil
            flightEnd = 0
            target = .zero; lastTarget = .zero; lastGeneration = generation
            segment = .launchHold
            trajectoryPhase = .launchHold
            return SimplexTrajectorySolver.canonicalPose(surfaceSize)
        }
        guard let rect = targetRect, rect.width > 0, rect.height > 0, surfaceSize.width > 0, surfaceSize.height > 0 else {
            if case .launchHold = segment {
                return SimplexTrajectorySolver.canonicalPose(surfaceSize)
            }
            // No valid anchor yet: hold the current camera pose, never reset the simulation.
            return heldPose ?? SimplexTrajectorySolver.canonicalPose(surfaceSize)
        }
        let targetCenter = CGPoint(x: rect.midX, y: rect.midY)
        let logDock = Float(log(Double(SimplexTrajectorySolver.dockRadius(for: rect))))
        if reduceMotion {
            target = rect; lastTarget = rect; lastGeneration = generation
            // Keep a finished flight finished if Reduce Motion is toggled off later: never re-launch.
            if flightStart == nil { flightStart = time; flightEnd = time }
            segment = .none
            trajectoryPhase = .docked
            return SimplexTrajectorySolver.dockedPose(for: rect)
        }
        if flightStart == nil {
            // First valid dock rect after `.launchHold` (or a direct boot into `.docked`): start one
            // smooth 1.9 s flight from the canonical launch pose into the anchor rect.
            flightStart = time
            flightEnd = time + duration
            target = rect; lastTarget = rect; lastGeneration = generation
            segment = .bezier(start: time, end: flightEnd, target: targetCenter, logTargetRadius: logDock, dockStart: 0)
            trajectoryPhase = .flying
        } else if time >= flightEnd {
            // Docked: follow committed anchor geometry exactly.
            target = rect; lastTarget = rect; lastGeneration = generation
            segment = .none
            trajectoryPhase = .docked
            return SimplexTrajectorySolver.dockedPose(for: rect)
        } else if rect != lastTarget || generation != lastGeneration {
            // Retarget mid-flight: capture current position, velocity and dock progress, rebuild the
            // remainder as Hermite so position/velocity/scale stay C1 and dockT/washAlpha never regress.
            let now = poseFromSegment(at: time)
            let vel = velocityFromSegment(at: time)
            let logNow = Float(log(max(1e-4, Double(now.radius))))
            let dlogNow = Float(Double(vel.radius) / max(1e-4, Double(now.radius)))
            let remaining = max(0.0001, flightEnd - time)
            let dockStart = min(1, max(0, now.dockT))
            segment = .hermite(start: time, end: flightEnd,
                               p0: now.center, m0: CGPoint(x: vel.center.x * CGFloat(remaining), y: vel.center.y * CGFloat(remaining)),
                               p1: targetCenter,
                               logR0: logNow, dlogR0: dlogNow * Float(remaining), logR1: logDock,
                               dockStart: dockStart)
            target = rect; lastTarget = rect; lastGeneration = generation
        }
        trajectoryPhase = .flying
        return poseFromSegment(at: time)
    }

    private func poseFromSegment(at time: Double) -> SimplexCameraPose {
        let pose: SimplexCameraPose
        switch segment {
        case .launchHold:
            pose = SimplexTrajectorySolver.canonicalPose(surfaceSize)
        case .none:
            if time >= flightEnd && flightStart != nil {
                pose = SimplexTrajectorySolver.dockedPose(for: target)
            } else {
                let c0 = SimplexTrajectorySolver.canonicalCenter(surfaceSize)
                pose = SimplexCameraPose(center: c0, radius: SimplexTrajectorySolver.canonicalRadius(surfaceSize), dockT: 0, washAlpha: 1)
            }
        case .bezier(let start, let end, let p3, let logR1, let dockStart):
            let s = max(0, min(1, (time - start) / max(1e-6, end - start)))
            let dd = Float(SimplexRestoreBlend.smootherstep(s))
            let c0 = SimplexTrajectorySolver.canonicalCenter(surfaceSize)
            let p1 = CGPoint(x: c0.x, y: c0.y - 0.035 * surfaceSize.height)
            let p2 = CGPoint(x: p3.x + 0.12 * surfaceSize.width, y: p3.y - 0.16 * surfaceSize.height)
            let inv = 1 - dd
            let w0 = inv * inv * inv
            let w1 = 3 * inv * inv * dd
            let w2 = 3 * inv * dd * dd
            let w3 = dd * dd * dd
            let x = c0.x * CGFloat(w0) + p1.x * CGFloat(w1) + p2.x * CGFloat(w2) + p3.x * CGFloat(w3)
            let y = c0.y * CGFloat(w0) + p1.y * CGFloat(w1) + p2.y * CGFloat(w2) + p3.y * CGFloat(w3)
            let logR0 = Float(log(Double(SimplexTrajectorySolver.canonicalRadius(surfaceSize))))
            let logR = logR0 + (logR1 - logR0) * dd
            let radius = CGFloat(exp(Double(logR)))
            let dockT = dockStart + (1 - dockStart) * dd
            pose = SimplexCameraPose(center: CGPoint(x: x, y: y), radius: radius, dockT: dockT, washAlpha: 1 - dockT)
        case .hermite(let start, let end, let p0, let m0, let p1, let logR0, let dlogR0, let logR1, let dockStart):
            let s = max(0, min(1, (time - start) / max(1e-6, end - start)))
            let ss = SimplexRestoreBlend.smootherstep(s)
            if ss >= 1 {
                pose = SimplexTrajectorySolver.dockedPose(for: target)
            } else {
                let t = CGFloat(s)
                let t2 = t * t, t3 = t2 * t
                let h00 = 2 * t3 - 3 * t2 + 1
                let h10 = t3 - 2 * t2 + t
                let h01 = -2 * t3 + 3 * t2
                let x = p0.x * h00 + m0.x * h10 + p1.x * h01
                let y = p0.y * h00 + m0.y * h10 + p1.y * h01
                let tf = Float(s)
                let hf00 = 2 * tf * tf * tf - 3 * tf * tf + 1
                let hf10 = tf * tf * tf - 2 * tf * tf + tf
                let hf01 = -2 * tf * tf * tf + 3 * tf * tf
                let logR = logR0 * hf00 + dlogR0 * hf10 + logR1 * hf01
                let radius = CGFloat(exp(Double(logR)))
                // Monotonic dock progress: retargeting resumes from the current dockT instead of
                // restarting at 0 (which would flash the opaque Cinnabar wash back over the screen).
                let dockT = dockStart + (1 - dockStart) * Float(ss)
                pose = SimplexCameraPose(center: CGPoint(x: x, y: y), radius: radius, dockT: dockT, washAlpha: 1 - dockT)
            }
        }
        return pose
    }

    private func velocityFromSegment(at time: Double) -> (center: CGPoint, radius: CGFloat) {
        let h = 0.0005
        let a = poseFromSegment(at: max(flightStart ?? 0, time - h))
        let b = poseFromSegment(at: min(flightEnd, time + h))
        let dt = max(1e-6, Double(min(flightEnd, time + h) - max(flightStart ?? 0, time - h)))
        let vx = (b.center.x - a.center.x) / CGFloat(dt)
        let vy = (b.center.y - a.center.y) / CGFloat(dt)
        let vr = (b.radius - a.radius) / CGFloat(dt)
        return (CGPoint(x: vx, y: vy), vr)
    }
}

// MARK: - Physics simulation

public enum SimplexMode: String, Sendable {
    case loading, paused, playing, listening, thinking, menu

    public static func from(_ raw: String) -> SimplexMode {
        switch raw.lowercased() {
        case "loading": return .loading
        case "playing": return .playing
        case "listening": return .listening
        case "thinking": return .thinking
        case "menu": return .menu
        default: return .paused
        }
    }
}

public struct SimplexQuantum: Equatable, Sendable {
    public var id: UInt32
    public var energy: Float
    public var phase: Int          // 0 tail->corner, 1 corner->nozzle, 2 free flight->opposite tail
    public var progress: Float     // progress in current phase (or free flight)
    public var organism: Int
    public var edge: Int
    public var seed: Float
    public var pairPhase: Float
    public var freeFrom: SimplexV5
    public var freeTargetEdge: Int
    public var freeNormal: SimplexV5
    public var active: Bool
}

public final class SimplexPhysics {
    public var state: SimplexSnapshot
    public var mode: SimplexMode
    public var reduceMotion: Bool = false
    public private(set) var quanta: [SimplexQuantum] = []
    public private(set) var restoreBlend: SimplexRestoreBlend?
    private var fuel: Float = 1.8
    private var sync: Float = 0.75
    private var speechEnvelope: Float = 0
    private var scale: Float = 1
    private var scaleVelocity: Float = 0
    private var menuAngle: Float = 0
    private var menuVelocity: Float = 0
    private var accumulator: Double = 0
    private var rng: UInt64
    private var loadingElapsed: Double = 0
    private var elapsed: Double = 0
    private var nextQuantumID: UInt32 = 1
    public let fixedStep = 1.0 / 240.0

    public init(state: SimplexSnapshot = .canonicalLaunch(), mode: SimplexMode = .loading) {
        self.state = state
        self.mode = mode
        self.rng = state.rng == 0 ? 0x9E37_79B9_7F4A_7C15 : state.rng
        self.quanta = []
        seedInitialQuanta()
    }

    private func seedInitialQuanta() {
        // A deterministic small cohort from the snapshot summary / seed, statistically equivalent across launches.
        let boundCount = Int((state.quantumSummary & 0xFF))
        let freeCount = Int((state.quantumSummary >> 8) & 0xFF)
        let startBound = min(6, max(0, boundCount))
        for i in 0..<startBound {
            spawnQuantum(energy: max(0.12, state.energy * 0.18), phase: 0, progress: Float(i) / Float(max(1, startBound)) * 0.6, edge: i, applyEmissionKick: false)
        }
        if freeCount > 0 && quanta.count < 8 {
            spawnQuantum(energy: max(0.12, state.energy * 0.14), phase: 2, progress: 0.2, edge: 0, applyEmissionKick: false)
        }
    }

    public func setMode(_ mode: SimplexMode) {
        self.mode = mode
    }

    public func setReduceMotion(_ flag: Bool) {
        reduceMotion = flag
        if flag {
            // Calm static / gentle breathing: no stored spin energy.
            scaleVelocity = 0
            menuVelocity = 0
        }
    }

    public func setAudioRms(_ rms: Float) {
        let value = max(0, min(1, rms.isFinite ? rms : 0))
        // Smoothed in stepSub with 25 ms attack / 160 ms release.
        listeningInput = value
    }
    private var listeningInput: Float = 0

    public func applyTap() {
        scaleVelocity -= 2.8
        state.omega[0] += 1.45
        clampOmega()
        emitSynchronized(totalEnergy: 1.15)
    }

    public func resetRestoreBlend() { restoreBlend = nil }

    /// Restore a saved snapshot: cool analytically across the elapsed wall time, reconstruct a deterministic
    /// quantum cohort, then converge visibly from the canonical launch pose over 450-700 ms.
    public func restore(from saved: SimplexSnapshot, nowWallMillis: Int64, nowSeconds: Double, duration: Double = 0.6) {
        let elapsedSeconds = max(0, Double(nowWallMillis - saved.wallMillis) / 1000)
        let cooled = saved.cooled(elapsedSeconds: elapsedSeconds)
        state = cooled
        rng = cooled.rng == 0 ? 0x9E37_79B9_7F4A_7C15 : cooled.rng
        nextQuantumID = 1
        quanta.removeAll()
        seedInitialQuanta()
        let canonical = SimplexSnapshot.canonicalLaunch(wallMillis: nowWallMillis)
        restoreBlend = SimplexRestoreBlend(canonical: canonical, restored: cooled, startTime: nowSeconds, duration: duration)
        scale = 1; scaleVelocity = 0; menuAngle = 0; menuVelocity = 0
    }

    public func displayedAngles(at time: Double) -> [Float] {
        guard let blend = restoreBlend, blend.fraction(at: time) < 1 else { return state.angles }
        return blend.visibleAngles(live: state.angles, at: time)
    }

    public func displayedDimension(at time: Double) -> Float {
        guard let blend = restoreBlend, blend.fraction(at: time) < 1 else { return state.dimension }
        return blend.visibleDimension(live: state.dimension, at: time)
    }

    public func displayedStrokePhase(at time: Double) -> [Float] {
        guard let blend = restoreBlend, blend.fraction(at: time) < 1 else { return state.strokePhase }
        return blend.visibleStrokePhase(live: state.strokePhase, at: time)
    }

    public func advance(by dt: Double) {
        guard dt.isFinite, dt > 0 else { return }
        let clamped = min(dt, 0.25)
        accumulator += clamped
        var steps = 0
        while accumulator >= fixedStep && steps < 60 {
            stepSub(Float(fixedStep))
            accumulator -= fixedStep
            steps += 1
        }
        if accumulator > fixedStep * 8 { accumulator = 0 }
    }

    private func clampOmega() {
        for i in 0..<6 {
            state.omega[i] = min(3.6, max(-3.6, state.omega[i].isFinite ? state.omega[i] : 0))
        }
    }

    private func modeTargets() -> (fuel: Float, sync: Float) {
        switch mode {
        case .loading:
            let s = Float(min(1, max(0, loadingElapsed / 1.9)))
            return (1.80 + (0.75 - 1.80) * s, 0.75 + (0.12 - 0.75) * s)
        case .paused:
            return (0.12, 0.0)
        case .playing:
            return (1.00, 0.15)
        case .listening:
            return (1.45 * speechEnvelope, 0.62)
        case .thinking:
            return (2.05, 0.88)
        case .menu:
            return (1.20, 0.42)
        }
    }

    private func stepSub(_ dt: Float) {
        let dtD = Double(dt)
        elapsed += dtD
        if mode == .loading { loadingElapsed = min(1.9, loadingElapsed + dtD) }

        // Listening envelope: ~25 ms attack / ~160 ms release.
        let envTau: Float = listeningInput > speechEnvelope ? 0.025 : 0.160
        speechEnvelope += (listeningInput - speechEnvelope) * (1 - exp(-dt / max(0.001, envTau)))

        // Mode changes smooth over roughly 120 ms.
        let targets = modeTargets()
        let modeK = 1 - exp(-dt / 0.12)
        fuel += (targets.fuel - fuel) * modeK
        sync += (targets.sync - sync) * modeK

        // Core pressure / pair coupling in normalized simulation geometry (independent of rendering).
        let verts = SimplexGeometry.vertices(dimension: state.dimension)
        let activeCount = min(verts.count, SimplexGeometry.activeVertexCount(dimension: state.dimension))
        var positions: [SimplexV5] = []
        positions.reserveCapacity(quanta.count)
        var sumAE: Float = 0
        for q in quanta where q.active {
            let p = quantumPosition5D(q, verts: verts, activeCount: activeCount)
            positions.append(p)
            let a = quantumAmplitude(q)
            sumAE += a * q.energy
        }
        var pairs: Float = 0
        let count = quanta.count
        if count > 1 {
            for i in 0..<count where quanta[i].active {
                for j in (i + 1)..<count where quanta[j].active {
                    let c = pairCoupling(quanta[i], positions[i], quanta[j], positions[j])
                    if c > 0.04 { pairs += 1 }
                }
            }
        }
        var dE = 0.34 * sumAE + 0.36 * pairs - 0.72 * state.energy
        if !reduceMotion {
            dE += 0.20 * fuel + 0.10 * sync
        } else {
            dE += 0.05 * fuel
        }
        state.energy = min(4.2, max(0, state.energy + dE * dt))

        // Angular drag, mode drive, clamp ±3.6 rad/s.
        let drag = exp(-1.05 * dt)
        for i in 0..<6 { state.omega[i] *= drag }
        if !reduceMotion {
            let torque: [Float] = [0.60 * sync + 0.22 * fuel,
                                   0.24 * sync + 0.07 * fuel,
                                   -0.17 * sync - 0.05 * fuel,
                                   0.12 * sync,
                                   0.08 * sync,
                                   -0.06 * sync]
            for i in 0..<6 { state.omega[i] += torque[i] * dt }
        } else {
            let damp = exp(-2.4 * dt)
            for i in 0..<6 { state.omega[i] *= damp }
        }
        clampOmega()
        let angleScale: Float = reduceMotion ? 0.18 : 1.0
        for i in 0..<6 {
            state.angles[i] += state.omega[i] * dt * angleScale
            if !state.angles[i].isFinite { state.angles[i] = 0 }
        }

        // Dimension spring: d* = clamp(2 + 1.12 max(0, E - 0.38), 2, 5); d'' = 3.8(d* - d) - 2.6 d'.
        let dTarget = min(5, max(2, 2 + 1.12 * max(0, state.energy - 0.38)))
        state.dimensionVelocity += (3.8 * (dTarget - state.dimension) - 2.6 * state.dimensionVelocity) * dt
        state.dimension += state.dimensionVelocity * dt
        if state.dimension < 2 { state.dimension = 2; state.dimensionVelocity = max(0, state.dimensionVelocity) }
        if state.dimension > 5 { state.dimension = 5; state.dimensionVelocity = min(0, state.dimensionVelocity) }

        // Scale spring (120, 14) and menu spring (130, 16).
        scaleVelocity += (-120 * (scale - 1) - 14 * scaleVelocity) * dt
        scale += scaleVelocity * dt
        let menuTarget: Float = mode == .menu ? Float.pi / 3 : 0
        menuVelocity += (-130 * (menuAngle - menuTarget) - 16 * menuVelocity) * dt
        menuAngle += menuVelocity * dt

        // Stroke phase evolution (persisted).
        for i in 0..<6 {
            let speed: Float = (0.35 + 0.14 * Float(i)) * (reduceMotion ? 0.22 : 1.0)
            state.strokePhase[i] += speed * dt * (0.5 + 0.25 * min(1.5, state.energy))
        }

        // Periodic synchronized emission from the mode's sync budget.
        if !reduceMotion {
            state.emissionAccumulator += (sync * 0.9 + 0.05 * fuel) * dt
            if state.emissionAccumulator >= 1.0 {
                state.emissionAccumulator -= 1.0
                emitSynchronized(totalEnergy: min(1.2, 0.35 + 0.22 * state.energy))
            }
        }

        // Move quanta through the three one-way peristaltic phases: tail->corner 1.85, corner->nozzle 2.15, free->opposite tail 1.15.
        var i = 0
        while i < quanta.count {
            guard quanta[i].active else { i += 1; continue }
            if quanta[i].phase == 0 {
                quanta[i].progress += 1.85 * dt
                if quanta[i].progress >= 1 {
                    quanta[i].progress -= 1
                    quanta[i].phase = 1
                }
            } else if quanta[i].phase == 1 {
                quanta[i].progress += 2.15 * dt
                if quanta[i].progress >= 1 {
                    quanta[i].progress -= 1
                    quanta[i].phase = 2
                    // Emission into the mediating medium: -0.055e on XY angular velocity.
                    state.omega[0] -= 0.055 * quanta[i].energy
                    quanta[i].freeFrom = SimplexGeometry.nozzle(vertices: verts, index: quanta[i].edge % max(1, activeCount))
                    quanta[i].freeTargetEdge = (quanta[i].edge + SimplexGeometry.catcherAdvance(count: activeCount)) % max(1, activeCount)
                    quanta[i].freeNormal = (quanta[i].freeFrom - SimplexGeometry.centroid(verts)).normalized
                    clampOmega()
                }
            } else {
                quanta[i].progress += 1.15 * dt
                if quanta[i].progress >= 1 {
                    // Catch at the opposing tail: +0.29e on XY plus dimension-gated off-plane impulses.
                    let e = quanta[i].energy
                    state.omega[0] += 0.29 * e
                    let dGate = max(0, min(1, (state.dimension - 2) / 3))
                    if dGate > 0 {
                        state.omega[3] += 0.10 * e * dGate
                        state.omega[4] -= 0.07 * e * dGate
                        state.omega[5] += 0.06 * e * dGate
                    }
                    clampOmega()
                    quanta[i].energy *= 0.78
                    if quanta[i].energy > 0.035 {
                        quanta[i].phase = 0
                        quanta[i].progress = 0
                        let adv = SimplexGeometry.catcherAdvance(count: activeCount)
                        quanta[i].edge = (quanta[i].freeTargetEdge + adv) % max(1, activeCount)
                        quanta[i].organism = (quanta[i].organism + 1) & 0xFFFF
                    } else {
                        quanta[i].active = false
                    }
                }
            }
            i += 1
        }
        // Drop inactive and excess quanta, preserving aggregate energy on saturation.
        if quanta.contains(where: { !$0.active }) || quanta.count > 32 {
            var kept: [SimplexQuantum] = []
            kept.reserveCapacity(min(32, quanta.count))
            var overflowEnergy: Float = 0
            for q in quanta where q.active {
                if kept.count < 32 { kept.append(q) } else { overflowEnergy += q.energy }
            }
            if overflowEnergy > 0, !kept.isEmpty {
                let share = overflowEnergy / Float(kept.count)
                for k in 0..<kept.count { kept[k].energy = min(4.2, kept[k].energy + share) }
            }
            quanta = kept
        }
        // Keep deterministic RNG advancing.
        rng = rng &* 6364136223846793005 &+ 1442695040888963407
    }

    private func quantumAmplitude(_ q: SimplexQuantum) -> Float {
        if q.phase == 2 {
            let u = max(0, min(1, q.progress))
            return sin(Float.pi * pow(u, 0.92))
        }
        return 1
    }

    private func pairCoupling(_ a: SimplexQuantum, _ pa: SimplexV5, _ b: SimplexQuantum, _ pb: SimplexV5) -> Float {
        let dist = (pa - pb).length
        let r: Float = 1.0
        let overlap = max(0, 1 - dist / (1.48 * r))
        guard overlap > 0 else { return 0 }
        return pow(overlap, 1.3) * min(quantumAmplitude(a), quantumAmplitude(b)) * min(a.energy, b.energy)
    }

    public func quantumPosition5D(_ q: SimplexQuantum, verts: [SimplexV5]? = nil, activeCount: Int? = nil) -> SimplexV5 {
        let vertices = verts ?? SimplexGeometry.vertices(dimension: state.dimension)
        let count = activeCount ?? min(vertices.count, SimplexGeometry.activeVertexCount(dimension: state.dimension))
        let n = max(1, count)
        let edge = ((q.edge % n) + n) % n
        let tail = vertices[edge]
        let corner = SimplexGeometry.chiralTarget(vertices: vertices, index: edge)
        let nozzle = SimplexGeometry.nozzle(vertices: vertices, index: edge)
        switch q.phase {
        case 0:
            return SimplexV5.lerp(tail, corner, q.progress)
        case 1:
            return SimplexV5.lerp(corner, nozzle, q.progress)
        default:
            let u = max(0, min(1, q.progress))
            let targetIndex = ((q.freeTargetEdge % n) + n) % n
            let target = vertices[targetIndex]
            let arc = sin(Float.pi * pow(u, 0.92))
            let from = q.freeFrom == .zero ? nozzle : q.freeFrom
            let normal = q.freeNormal == .zero ? (from - SimplexGeometry.centroid(vertices)).normalized : q.freeNormal
            return SimplexV5.lerp(from, target, u) + normal * (0.18 * arc)
        }
    }

    private func spawnQuantum(energy: Float, phase: Int, progress: Float, edge: Int, applyEmissionKick: Bool) {
        guard energy.isFinite, energy > 0, quanta.count < 32 else { return }
        let e = min(4.2, energy)
        let id = nextQuantumID
        nextQuantumID &+= 1
        let seed = Float((rng & 0xFFFFFF) % 10000) / 10000
        let pairPhase = Float((rng >> 24) & 0xFFFF) / 65536 * 2 * Float.pi
        let count = SimplexGeometry.activeVertexCount(dimension: state.dimension)
        var q = SimplexQuantum(id: id, energy: e, phase: phase, progress: max(0, min(1, progress)),
                               organism: 0, edge: ((edge % max(1, count)) + max(1, count)) % max(1, count),
                               seed: seed, pairPhase: pairPhase, freeFrom: .zero, freeTargetEdge: 0,
                               freeNormal: .zero, active: true)
        if phase == 2 {
            let verts = SimplexGeometry.vertices(dimension: state.dimension)
            let n = max(1, count)
            q.freeFrom = SimplexGeometry.nozzle(vertices: verts, index: q.edge)
            q.freeTargetEdge = (q.edge + SimplexGeometry.catcherAdvance(count: n)) % n
            q.freeNormal = (q.freeFrom - SimplexGeometry.centroid(verts)).normalized
        }
        if applyEmissionKick {
            state.omega[0] -= 0.055 * e
            clampOmega()
        }
        quanta.append(q)
    }

    public func emitSynchronized(totalEnergy: Float) {
        var remaining = max(0, min(4.2, totalEnergy))
        guard remaining > 0.001 else { return }
        var slot = 0
        while remaining > 0.001 && quanta.count < 32 {
            let e = min(remaining, 0.75)
            let count = SimplexGeometry.activeVertexCount(dimension: state.dimension)
            spawnQuantum(energy: e, phase: 0, progress: 0, edge: slot % max(1, count), applyEmissionKick: false)
            remaining -= e
            slot += 1
            if e < 0.001 { break }
        }
        state.omega[0] -= 0.055 * max(0, min(4.2, totalEnergy))
        clampOmega()
    }

    public func quantumSummary() -> UInt32 {
        var bound = 0
        var free = 0
        var aggregate: Float = 0
        for q in quanta where q.active {
            if q.phase == 2 { free += 1 } else { bound += 1 }
            aggregate += q.energy
        }
        let b = UInt32(min(255, bound))
        let f = UInt32(min(255, free))
        let phaseCohort = UInt32(min(255, Int(state.strokePhase[0] * 10) & 0xFF))
        let energy = UInt32(min(255, max(0, Int(aggregate / 4.2 * 255))))
        return b | (f << 8) | (phaseCohort << 16) | (energy << 24)
    }

    public func makeSnapshot(at wallMillis: Int64) -> SimplexSnapshot {
        var s = state
        s.wallMillis = wallMillis
        s.rng = rng
        s.quantumSummary = quantumSummary()
        s.energy = min(4.2, max(0, s.energy))
        s.dimension = min(5, max(2, s.dimension))
        s.omega = s.omega.map { min(3.6, max(-3.6, $0)) }
        return s
    }

    public func makeFrame(time: Double,
                          surfaceSize: CGSize,
                          surfaceScale: CGFloat = 2,
                          camera: SimplexCameraPose,
                          anchorRect: CGRect,
                          anchorVisible: Bool,
                          reduceMotion: Bool) -> SimplexFrame {
        let angles = displayedAngles(at: time)
        let dimension = displayedDimension(at: time)
        let strokePhase = displayedStrokePhase(at: time)
        let vertices = SimplexGeometry.vertices(dimension: dimension)
        let activeCount = min(vertices.count, SimplexGeometry.activeVertexCount(dimension: dimension))
        let distance = SimplexGeometry.perspectiveDistance(dimension: dimension)
        let center = camera.center
        let radius = max(0.5, camera.radius)
        let sidePoints = Float(radius * 2)
        let detail = smoothstep(36, 160, sidePoints)
        let compact = 1 - detail

        func projectToScreen(_ p: SimplexV5) -> CGPoint {
            let rotated = SimplexGeometry.rotate(p, angles: angles)
            let proj = SimplexGeometry.project(rotated, distance: distance)
            // Apply the menu angle as a gentle xy rotation of the projected point.
            let mc = cos(menuAngle), ms = sin(menuAngle)
            let rx = proj.x * mc - proj.y * ms
            let ry = proj.x * ms + proj.y * mc
            let scaleFactor = Float(radius) * scale
            return CGPoint(x: center.x + CGFloat(rx * scaleFactor), y: center.y + CGFloat(ry * scaleFactor))
        }

        func floatPoint(_ p: CGPoint) -> SIMD2<Float> { SIMD2(Float(p.x), Float(p.y)) }

        var frame = SimplexFrame()
        frame.time = Float(time)
        frame.surfaceSize = SIMD2(Float(surfaceSize.width), Float(surfaceSize.height))
        frame.surfaceScale = Float(max(1, surfaceScale))
        frame.cameraCenter = floatPoint(center)
        frame.cameraRadius = Float(radius)
        frame.dockT = camera.dockT
        frame.washAlpha = camera.washAlpha
        frame.detail = detail
        frame.reduceMotion = reduceMotion
        frame.anchorRect = SIMD4(Float(anchorRect.origin.x), Float(anchorRect.origin.y), Float(anchorRect.width), Float(anchorRect.height))
        frame.anchorVisible = anchorVisible

        // Bound quantum positions along their edges.
        var positions5D: [SimplexV5] = []
        positions5D.reserveCapacity(quanta.count)
        for q in quanta { positions5D.append(quantumPosition5D(q, verts: vertices, activeCount: activeCount)) }

        // ---- Strokes (Pass 2: darker-edge / luminous-core Verdigris painted arms + energetic chords)
        let armWidth = max(1.35, radius * (0.055 * CGFloat(detail) + 0.085 * CGFloat(compact)))
        let chordWidth = max(1.1, armWidth * 0.68)
        var strokes: [SimplexStrokeInstance] = []
        let seedBase = Float((state.rng & 0xFFFF)) / 65536
        let strokeCount = max(1, activeCount)
        for i in 0..<strokeCount {
            let edge = i % strokeCount
            let tail = vertices[edge]
            let corner = SimplexGeometry.chiralTarget(vertices: vertices, index: edge)
            let nozzle = SimplexGeometry.nozzle(vertices: vertices, index: edge)
            let a = projectToScreen(tail)
            let b = projectToScreen(corner)
            let c = projectToScreen(nozzle)
            let seed = seedBase + Float(edge) * 0.173
            // Organic brush irregularity: control points bend off the chord line, stronger when expanded.
            let ab = CGPoint(x: b.x - a.x, y: b.y - a.y)
            let abLen = max(1, hypot(ab.x, ab.y))
            let n1 = CGPoint(x: -ab.y / abLen, y: ab.x / abLen)
            let sway = CGFloat((0.035 + 0.045 * detail) * (0.6 + 0.4 * sin(Float(edge) * 1.7 + Float(strokePhase[edge % 6])))) * max(4, radius)
            let p0 = a
            let p1 = CGPoint(x: a.x + ab.x * 0.42 + n1.x * sway, y: a.y + ab.y * 0.42 + n1.y * sway)
            let p2 = CGPoint(x: b.x * 0.55 + c.x * 0.45 - n1.x * sway * 0.5, y: b.y * 0.55 + c.y * 0.45 - n1.y * sway * 0.5)
            let p3 = CGPoint(x: c.x * 0.72 + b.x * 0.28, y: c.y * 0.72 + b.y * 0.28)
            var samples = [Float](repeating: 0, count: 8)
            for k in 0..<8 {
                let u = Float(k) / 7
                var energyAtU: Float = 0
                for (qi, q) in quanta.enumerated() where q.active {
                    guard qi < positions5D.count else { continue }
                    let sameEdge = q.edge % strokeCount == edge
                    if q.phase == 0 && sameEdge {
                        let qU = q.progress * 0.68
                        let du = u - qU
                        energyAtU += q.energy * exp(-(du * du) / 0.068)
                    } else if q.phase == 1 && sameEdge {
                        let qU = 0.68 + q.progress * 0.32
                        let du = u - qU
                        energyAtU += q.energy * exp(-(du * du) / 0.068)
                    } else if q.phase == 2 {
                        let du = u - 0.5
                        energyAtU += q.energy * 0.08 * exp(-(du * du) / 0.2)
                    }
                }
                samples[k] = min(4.2, max(0, energyAtU))
            }
            let samplesA = SIMD4<Float>(samples[0], samples[1], samples[2], samples[3])
            let samplesB = SIMD4<Float>(samples[4], samples[5], samples[6], samples[7])
            strokes.append(SimplexStrokeInstance(p0: floatPoint(p0), p1: floatPoint(p1), p2: floatPoint(p2), p3: floatPoint(p3),
                                                 params: SIMD4<Float>(Float(armWidth), 1, strokePhase[edge % 6], seed),
                                                 samplesA: samplesA, samplesB: samplesB,
                                                 extra: SIMD4<Float>(1, detail, 0, 0)))
        }
        // Higher-dimensional secondary chords: reduced contrast at dock (Owner Section 11 optical scaling).
        if activeCount >= 4 {
            let chords = min(4, activeCount)
            for k in 0..<chords {
                let i = k % activeCount
                let j = (k + 1) % activeCount
                let a = projectToScreen(vertices[i])
                let b = projectToScreen(vertices[j])
                let ab = CGPoint(x: b.x - a.x, y: b.y - a.y)
                let len = max(1, hypot(ab.x, ab.y))
                let n = CGPoint(x: -ab.y / len, y: ab.x / len)
                let bow = CGFloat(0.10 * (0.4 + 0.6 * detail)) * len * (k % 2 == 0 ? 1 : -1)
                let mid = CGPoint(x: (a.x + b.x) * 0.5, y: (a.y + b.y) * 0.5)
                let c1 = CGPoint(x: a.x + ab.x * 0.33 + n.x * bow, y: a.y + ab.y * 0.33 + n.y * bow)
                let c2 = CGPoint(x: a.x + ab.x * 0.66 + n.x * bow, y: a.y + ab.y * 0.66 + n.y * bow)
                var energy: Float = 0
                for (qi, q) in quanta.enumerated() where q.active && qi < positions5D.count {
                    energy += q.energy * 0.10
                }
                let e = min(4.2, max(0, energy))
                let alpha = 0.58 + 0.22 * compact
                strokes.append(SimplexStrokeInstance(p0: floatPoint(a), p1: floatPoint(c1), p2: floatPoint(c2), p3: floatPoint(b),
                                                     params: SIMD4<Float>(Float(chordWidth), 1, strokePhase[(i + 2) % 6], seedBase + Float(i) * 0.21),
                                                     samplesA: SIMD4<Float>(e, e, e, e), samplesB: SIMD4<Float>(e, e, e, e),
                                                     extra: SIMD4<Float>(alpha, detail, 1, 0)))
                _ = mid
            }
        }
        frame.strokes = Array(strokes.prefix(24))

        // ---- Quanta (Pass 3 bound luminous core; Pass 4 unbound Chardonnay mediating field)
        var boundQuanta: [SimplexQuantumInstance] = []
        var freeQuanta: [SimplexQuantumInstance] = []
        for (qi, q) in quanta.enumerated() where q.active && qi < positions5D.count {
            let p5 = positions5D[qi]
            let screen = projectToScreen(p5)
            // Tangent from the path direction near the packet.
            let dt: Float = 0.015
            var aheadQ = q
            var behindQ = q
            if q.phase == 2 {
                aheadQ.progress = min(1, q.progress + dt)
                behindQ.progress = max(0, q.progress - dt)
            } else {
                let nextPhase = q.phase == 0
                aheadQ.progress = q.progress + dt
                if q.phase == 1 && aheadQ.progress > 1 { aheadQ.progress = 1 }
                if q.phase == 0 && aheadQ.progress > 1 { aheadQ.progress = 1 }
                if nextPhase && q.progress < dt {
                    // Near a phase boundary use the corner difference.
                    behindQ.progress = max(0, q.progress - dt)
                } else {
                    behindQ.progress = max(0, q.progress - dt)
                }
            }
            let pAhead = projectToScreen(quantumPosition5D(aheadQ, verts: vertices, activeCount: activeCount))
            let pBehind = projectToScreen(quantumPosition5D(behindQ, verts: vertices, activeCount: activeCount))
            var tx = Float(pAhead.x - pBehind.x), ty = Float(pAhead.y - pBehind.y)
            let tl = (tx * tx + ty * ty).squareRoot()
            if tl > 1e-5 { tx /= tl; ty /= tl } else { tx = 1; ty = 0 }
            let particleScale = Float(radius) * (0.085 * detail + 0.14 * compact)
            let energy = max(0.05, q.energy)
            let size: Float
            let alpha: Float
            if q.phase == 2 {
                let amp = max(0.08, quantumAmplitude(q))
                size = max(2.4, particleScale * (0.95 + 0.35 * min(1.5, energy)))
                alpha = min(1, 0.35 + 0.55 * energy) * amp
            } else {
                size = max(1.9, particleScale * (0.75 + 0.28 * min(1.5, energy)))
                alpha = min(1, 0.45 + 0.35 * energy)
            }
            let instance = SimplexQuantumInstance(position: floatPoint(screen), tangent: SIMD2<Float>(tx, ty),
                                                  params: SIMD4<Float>(size, energy, q.pairPhase, q.phase == 2 ? 1 : 0),
                                                  extra: SIMD4<Float>(alpha, q.seed, Float(q.edge), detail))
            if q.phase == 2 { freeQuanta.append(instance) } else { boundQuanta.append(instance) }
        }
        frame.boundQuanta = Array(boundQuanta.prefix(20))
        frame.freeQuanta = Array(freeQuanta.prefix(16))

        // ---- Bridges (Pass 4: unbound energy curving toward opposite tails and entangling neighboring quanta)
        var bridges: [SimplexBridgeInstance] = []
        let bridgeWidth = max(1.0, Float(radius) * (0.028 + 0.030 * detail))
        for (i, q) in quanta.enumerated() where q.active && q.phase == 2 && i < positions5D.count {
            guard i < quanta.count else { continue }
            let index = quanta.firstIndex(where: { $0.id == q.id }) ?? i
            let screenA = projectToScreen(positions5D[min(index, positions5D.count - 1)])
            let count = max(1, activeCount)
            let targetEdge = ((q.freeTargetEdge % count) + count) % count
            let targetPoint = projectToScreen(vertices[targetEdge])
            let coupling = min(0.62, 0.18 + q.energy * 0.25)
            bridges.append(SimplexBridgeInstance(a: floatPoint(screenA), b: floatPoint(targetPoint),
                                                 params: SIMD4<Float>(coupling, bridgeWidth, q.pairPhase, Float(index)),
                                                 extra: SIMD4<Float>(min(0.66, coupling * 0.44 + 0.12), 1, q.seed, 0)))
            // Entangle with neighboring field quanta.
            for (j, other) in quanta.enumerated() where other.active && j != index && j < positions5D.count && bridges.count < 10 {
                let coupling2 = pairCoupling(q, positions5D[index], other, positions5D[j])
                guard coupling2 > 0.04 else { continue }
                let screenB = projectToScreen(positions5D[j])
                let dist = hypot(screenA.x - screenB.x, screenA.y - screenB.y)
                guard dist > radius * 0.12 else { continue }
                bridges.append(SimplexBridgeInstance(a: floatPoint(screenA), b: floatPoint(screenB),
                                                     params: SIMD4<Float>(min(0.9, coupling2 * 4), bridgeWidth, q.pairPhase + other.pairPhase, Float(j)),
                                                     extra: SIMD4<Float>(min(0.66, coupling2 * 0.44), 0, other.seed, 0)))
            }
        }
        // Cross-quantum entanglement among bound pairs with strong coupling.
        if quanta.count > 1 && bridges.count < 10 {
            for i in 0..<quanta.count where quanta[i].active && i < positions5D.count {
                for j in (i + 1)..<quanta.count where quanta[j].active && j < positions5D.count && bridges.count < 10 {
                    let c = pairCoupling(quanta[i], positions5D[i], quanta[j], positions5D[j])
                    guard c > 0.16 else { continue }
                    let a = projectToScreen(positions5D[i])
                    let b = projectToScreen(positions5D[j])
                    bridges.append(SimplexBridgeInstance(a: floatPoint(a), b: floatPoint(b),
                                                         params: SIMD4<Float>(min(1, c * 5), bridgeWidth, quanta[i].pairPhase + quanta[j].pairPhase, Float(i * 16 + j)),
                                                         extra: SIMD4<Float>(min(0.66, c * 0.5), 0, quanta[i].seed, 0)))
                }
            }
        }
        frame.bridges = Array(bridges.prefix(12))
        return frame
    }
}

// MARK: - GPU frame instances (layouts match SimplexMetalShaders.swift MSL structs byte for byte)

public struct SimplexUniforms: Equatable, Sendable {
    public var sizeAndScale: SIMD4<Float>   // x=surfaceW, y=surfaceH, z=scale, w=time
    public var camera: SIMD4<Float>         // x=cx, y=cy, z=radius, w=dockT
    public var wash: SIMD4<Float>           // x=washAlpha, y=detail, z=reduceMotion, w=phase
    public var anchor: SIMD4<Float>         // x,y,w,h in points
    public init() { sizeAndScale = .zero; camera = .zero; wash = .zero; anchor = .zero }
}

public struct SimplexStrokeInstance: Equatable, Sendable {
    public var p0: SIMD2<Float>
    public var p1: SIMD2<Float>
    public var p2: SIMD2<Float>
    public var p3: SIMD2<Float>
    public var params: SIMD4<Float>   // x=halfWidthPoints, y=energyScale, z=strokePhase, w=seed
    public var samplesA: SIMD4<Float>
    public var samplesB: SIMD4<Float>
    public var extra: SIMD4<Float>    // x=alpha, y=detail, z=isChord, w=reserved
    public init(p0: SIMD2<Float>, p1: SIMD2<Float>, p2: SIMD2<Float>, p3: SIMD2<Float>,
                params: SIMD4<Float>, samplesA: SIMD4<Float>, samplesB: SIMD4<Float>, extra: SIMD4<Float>) {
        self.p0 = p0; self.p1 = p1; self.p2 = p2; self.p3 = p3
        self.params = params; self.samplesA = samplesA; self.samplesB = samplesB; self.extra = extra
    }
}

public struct SimplexQuantumInstance: Equatable, Sendable {
    public var position: SIMD2<Float>
    public var tangent: SIMD2<Float>
    public var params: SIMD4<Float>   // x=size, y=energy, z=phase, w=kind (1 free)
    public var extra: SIMD4<Float>    // x=alpha, y=seed, z=edge, w=detail
    public init(position: SIMD2<Float>, tangent: SIMD2<Float>, params: SIMD4<Float>, extra: SIMD4<Float>) {
        self.position = position; self.tangent = tangent; self.params = params; self.extra = extra
    }
}

public struct SimplexBridgeInstance: Equatable, Sendable {
    public var a: SIMD2<Float>
    public var b: SIMD2<Float>
    public var params: SIMD4<Float>   // x=coupling, y=baseWidth, z=phase, w=seed
    public var extra: SIMD4<Float>    // x=alpha, y=kind, z=seed, w=reserved
    public init(a: SIMD2<Float>, b: SIMD2<Float>, params: SIMD4<Float>, extra: SIMD4<Float>) {
        self.a = a; self.b = b; self.params = params; self.extra = extra
    }
}

public struct SimplexFrame: Equatable, Sendable {
    public var time: Float = 0
    public var surfaceSize: SIMD2<Float> = .zero
    public var surfaceScale: Float = 1
    public var cameraCenter: SIMD2<Float> = .zero
    public var cameraRadius: Float = 1
    public var dockT: Float = 0
    public var washAlpha: Float = 1
    public var detail: Float = 1
    public var reduceMotion: Bool = false
    public var anchorRect: SIMD4<Float> = .zero
    public var anchorVisible: Bool = false
    public var strokes: [SimplexStrokeInstance] = []
    public var boundQuanta: [SimplexQuantumInstance] = []
    public var freeQuanta: [SimplexQuantumInstance] = []
    public var bridges: [SimplexBridgeInstance] = []

    public init() {}

    public var uniforms: SimplexUniforms {
        var u = SimplexUniforms()
        u.sizeAndScale = SIMD4<Float>(surfaceSize.x, surfaceSize.y, surfaceScale, time)
        u.camera = SIMD4<Float>(cameraCenter.x, cameraCenter.y, cameraRadius, dockT)
        u.wash = SIMD4<Float>(washAlpha, detail, reduceMotion ? 1 : 0, dockT)
        u.anchor = anchorRect
        return u
    }
}
