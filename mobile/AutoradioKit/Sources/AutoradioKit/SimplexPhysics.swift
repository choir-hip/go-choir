// NATIVE CODE — platform-only reason beside this file (AGENTS.md): the continuous 120 Hz off-main-thread
// CAMetalLayer GPU renderer + CADisplayLink + atomic simplex.bin persistence that shared Exact code cannot
// drive. This file is the pure, testable simulation: continuous n-simplex geometry (d in [1,5]) ported from the
// owner's loved tetramark-simplex-lab prototype (two separate gently bowed arms per vertex, staged N-D
// perspective, dimension-gated rotation), bound peristaltic quanta, unbound Chardonnay mediating field,
// Section 15 darker-edge/luminous-core stroke profile, Section 16 triadic palette, mode drivers with a
// calibrated dimension envelope and the loading zoom-out / launch-to-dock trajectory solver.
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
    public static let cinnabarMid = SimplexColor(hex: 0x9D1E1C)
    public static let cinnabarEdge = SimplexColor(hex: 0xB8494C)
    // Rothko Chardonnay mediating field
    public static let chardonnayLight = SimplexColor(hex: 0xF5DB94)
    public static let chardonnayCore = SimplexColor(hex: 0xFCEBB8)
    public static let chardonnayMid = SimplexColor(hex: 0xE0BD63)
    public static let chardonnayDeep = SimplexColor(hex: 0xBD8F3B)
    // Verdigris structure
    public static let verdigrisBody = SimplexColor(hex: 0x0C9290)
    /// The painted stroke at rest (prototype `bodyRGB = [4, 118, 124]`, IMG_0075): deep, moody, saturated Verdigris.
    /// Only a bound quantum's pulse lifts it toward the luminous halo; a resting stroke never glows.
    public static let verdigrisRest = SimplexColor(hex: 0x046E74)
    public static let verdigrisRestDeep = SimplexColor(hex: 0x03585E)
    public static let verdigrisRestLight = SimplexColor(hex: 0x088084)
    public static let verdigrisHalo = SimplexColor(hex: 0x30D6CE)
    public static let verdigrisMint = SimplexColor(hex: 0x9AFAF0)
    public static let pineAbyss = SimplexColor(hex: 0x023438)
    public static let pineDeeper = SimplexColor(hex: 0x012226)
    public static let prussianShadow = SimplexColor(hex: 0x031426)
    public static let entanglement = SimplexColor(hex: 0xD7FFF8)
}

/// Section 15 owner invariant (2026-12-19): for every arc position s and every energy E >= 0, the Verdigris
/// stroke spine (r = 0) is strictly brighter than its darkened pine-teal outer edge (r ~= 0.72). Build 14
/// paints this as a continuous airbrush / dry-brush radial gradient (no flat step, no opaque black outline):
/// the luminous core (alpha ~0.94) darkens smoothly into Pine-Teal between r = 0.34 and r = 0.80 and the alpha
/// feathers broadly from r = 0.44 out to r = 1.25, so the darker outer edge mists into Cinnabar or Liquid Glass.
public enum SimplexStrokeProfile {
    public static let coreRadius: Float = 0.38
    public static let rimRadius: Float = 0.72
    public static let darkEnd: Float = 0.84
    public static let featherStart: Float = 0.45
    public static let featherEnd: Float = 1.30
    public static let coreAlpha: Float = 0.94

    /// Energy (a bound quantum's Gaussian pulse sample) at which the spine reaches its hottest crest.
    public static let energyScale: Float = 1.6

    /// Spine colour for a sample energy: deep resting Verdigris (#046E74) at E = 0, ramping only where a bound quantum
    /// pulse is present -> luminous halo -> mint -> hot entanglement crest. Mirrored by the Metal fragment shader.
    public static func coreColor(energy: Float, along s: Float) -> SimplexColor {
        let e = min(1, max(0, energy / energyScale))
        let rest = SimplexPalette.verdigrisRest
        let mid = SimplexPalette.verdigrisHalo
        let high = SimplexPalette.verdigrisMint
        let crest = SimplexPalette.entanglement
        var c: SimplexColor
        if e <= 0.40 {
            c = rest.mixed(with: mid, e / 0.40)
        } else if e <= 0.75 {
            c = mid.mixed(with: high, (e - 0.40) / 0.35)
        } else {
            c = high.mixed(with: crest, (e - 0.75) / 0.25)
        }
        // Differential chromatic temperature along the arc under illumination (slight warm/cool shift).
        let warm = 0.030 * sin(2 * Float.pi * s + 0.4) * e
        c.r = min(1, max(0, c.r + warm))
        c.b = min(1, max(0, c.b - warm * 0.6))
        c.a = 1
        return c
    }

    /// The painted Pine-Teal outer edge: deep teal, never an opaque black ink; only strong illumination
    /// pulls it toward Prussian indigo shadow.
    public static func rimColor(energy: Float, along s: Float) -> SimplexColor {
        let e = min(1, max(0, energy / energyScale))
        // Saturated deep pine-verdigris (a hint of the resting colour keeps it a rich teal, never a muddy grey);
        // the rim deepens toward Prussian shadow right around a traveling pulse.
        var c = SimplexPalette.pineAbyss.mixed(with: SimplexPalette.verdigrisRestDeep, 0.55)
            .mixed(with: SimplexPalette.prussianShadow, 0.55 * e)
        // Subtle painted pigment variation along the arc; always far below the luminous core.
        let pigment = 0.010 * sin(2 * Float.pi * s * 1.5 + 1.1) * (0.4 + 0.6 * e)
        c.r = min(1, max(0, c.r + pigment * 0.35))
        c.g = min(1, max(0, c.g + pigment * 0.65))
        c.b = min(1, max(0, c.b + pigment))
        c.a = 1
        return c
    }

    /// Soft atmospheric alpha: rich core, then a broad Gaussian-like dry-brush feather that reaches 0 at r = 1.30.
    public static func alpha(radius r: Float) -> Float {
        let q = max(0, r)
        let feather = exp(-pow(max(0, q - featherStart) / 0.46, 1.85))
        let cut = 1 - smoothstep(1.08, featherEnd, q)
        return coreAlpha * feather * cut
    }

    /// Radial colour profile across the normalized stroke cross-section (distance to the spine / brush radius).
    public static func color(radius r: Float, energy: Float, along s: Float) -> SimplexColor {
        let q = max(0, r)
        let core = coreColor(energy: energy, along: s)
        let rim = rimColor(energy: energy, along: s)
        let dark = smoothstep(coreRadius, darkEnd, q)
        let edge = rim.mixed(with: SimplexPalette.cinnabarDeep, 0.10 * smoothstep(darkEnd, featherEnd, q))
        return core.mixed(with: edge, dark).withAlpha(alpha(radius: q))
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
    /// Regular n-simplex with circumradius 1 in the first n coordinates, recursively from the 1-simplex
    /// (the same recursion and vertex order as the prototype `SIMPLEX_CACHE`):
    /// v'_i = (sqrt(1 - m^-2) v_i, -1/m), v'_m = (0, ..., 0, 1). The model-space triangle has its apex at +y;
    /// the screen mapping negates y (`SimplexGeometry.screenFlip`) so the apex points UP at angle 0 like the
    /// owner's painting IMG_0075.
    public static func regularVertices(dimension n: Int) -> [SimplexV5] {
        let clamped = min(5, max(1, n))
        var verts: [[Float]] = [[-1], [1]]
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

    /// Active vertex count for continuous dimension d in [1, 5] (d = 1 is the 2-vertex line segment).
    public static func activeVertexCount(dimension d: Float) -> Int {
        let clamped = min(5, max(1, d))
        let lo = Int(floor(clamped))
        let frac = clamped - Float(lo)
        return frac < 1e-4 ? lo + 1 : min(6, lo + 2)
    }

    /// Interpolate adjacent integer simplex embeddings with smoothstep and the fractional dimension. At an
    /// integer d the exact regular simplex is returned. For fractional d the extra vertex grows out of the
    /// lower simplex centroid so the transition is continuous and never degenerates.
    public static func vertices(dimension d: Float) -> [SimplexV5] {
        let clamped = min(5, max(1, d))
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

    /// Per-vertex weight for fractional d: the vertex that grows out of the lower simplex's centroid fades in
    /// with the same smoothstep as its position, so its arms never pop (prototype `continuousSimplex` weights).
    public static func vertexWeights(dimension d: Float, count: Int) -> [Float] {
        let clamped = min(5, max(1, d))
        let lo = Int(floor(clamped))
        let frac = clamped - Float(lo)
        let grown = frac * frac * (3 - 2 * frac)
        var out = [Float](repeating: 1, count: count)
        if lo < 5 && frac >= 1e-5 && count > lo + 1 {
            for i in (lo + 1)..<count { out[i] = grown }
        }
        return out
    }

    /// The projected fourth vertex receives all three rays. It does not add another
    /// corner to the perimeter. The fifth vertex opens the 5-cell's five-corner cycle.
    public static func baseVertexCount(dimension d: Float, total: Int) -> Int {
        if d < 3.5 { return min(3, total) }
        return d < 5 ? min(5, total) : total
    }

    public static func nextVertex(_ i: Int, base nb: Int) -> Int {
        // The painted cycle runs left -> top -> right -> left in screen coordinates.
        i < nb ? (i + nb - 1) % max(1, nb) : 0
    }

    /// In the painting the loaded corner is on the vertex, but the brush lifts off
    /// outside the face. The displacement is opposite the third vertex, so the three
    /// gaps turn with the face. Free quanta use these very same points as catchers.
    public static func tailPoint(vertices verts: [SimplexV5], index i: Int, base nb: Int) -> SimplexV5 {
        let a = verts[i]
        if verts.count == 6 {
            let poly5 = SimplexV5.lerp(a, verts[nextVertex(i, base: 5)], 0.79)
            let poly6 = SimplexV5.lerp(a, verts[nextVertex(i, base: 6)], 0.79)
            return SimplexV5.lerp(poly5, poly6, max(0, min(1, verts[5].v)))
        }
        let cycle = verts.count == 5 ? 5 : nb
        let polygon = SimplexV5.lerp(a, verts[nextVertex(i, base: cycle)], 0.79)
        guard i < 3, verts.count >= 3, verts.count <= 5 else { return polygon }
        let b = verts[nextVertex(i, base: 3)]
        let opposite = verts[(i + 1) % 3]
        let outward = ((a + b) * 0.5 - opposite) / 1.5
        let face = SimplexV5.lerp(a, b, 0.75) + outward * 0.145
        return SimplexV5.lerp(face, polygon, verts.count == 5 ? verts[4].w : 0)
    }

    /// Model space has the triangle apex at +y; screen space is y-down, so negate y before rotating.
    public static func screenFlip(_ p: SimplexV5) -> SimplexV5 {
        SimplexV5(x: p.x, y: -p.y, z: p.z, w: p.w, v: p.v)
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

    /// The chiral target follows the same outward sweep as the rendered arm.
    public static func chiralTarget(vertices verts: [SimplexV5], index i: Int) -> SimplexV5 {
        guard verts.count > 1 else { return verts.first ?? .zero }
        return tailPoint(vertices: verts, index: i % verts.count, base: verts.count)
    }

    /// A ray reaches the actual apex. Only the paint fades. Higher-dimensional diagonals
    /// stop short so they do not close up the much denser 5-cell.
    public static func nozzleReach(vertexCount: Int) -> Float {
        if vertexCount <= 4 { return 1 }
        return 0.68
    }

    public static func nozzle(vertices verts: [SimplexV5], index i: Int) -> SimplexV5 {
        guard verts.count >= 4 else { return centroid(verts) }
        if verts.count == 4 { return verts[3] }
        let corner = verts[i % verts.count]
        let diagonal = SimplexV5.lerp(corner, verts[(i + 2) % verts.count], nozzleReach(vertexCount: verts.count))
        // The newly growing fifth vertex has w = smoothstep(d - 3).
        if verts.count == 5 && i < 3 { return SimplexV5.lerp(verts[3], diagonal, verts[4].w) }
        // Preserve the five-corner cycle during a small spring overshoot above d=4.
        if verts.count == 6 && i < 5 {
            let prior = SimplexV5.lerp(corner, verts[(i + 2) % 5], nozzleReach(vertexCount: 5))
            return SimplexV5.lerp(prior, diagonal, verts[5].v)
        }
        return diagonal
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

    /// Dimension-gated rotation exactly like the prototype (`currentPose`): XY always (plus the menu hinge
    /// angle); XZ and YZ only as d passes 2, XW and ZW as d passes 3, XV as d passes 4. At d = 2 only XY
    /// rotates, so the equilateral open-vertex Tetramark is perfectly flat.
    public static func rotateGated(_ p: SimplexV5, angles: [Float], menu: Float, dimension d: Float,
                                   lift: (xz: Float, yz: Float) = (0, 0)) -> SimplexV5 {
        func a(_ i: Int) -> Float { i < angles.count ? angles[i] : 0 }
        let d3 = gate(d - 2.02), d4 = gate(d - 3.02), d5 = gate(d - 4.02)
        var x = p.x, y = p.y, z = p.z, w = p.w, v = p.v
        func pair(_ u: inout Float, _ t: inout Float, _ angle: Float) {
            guard abs(angle) > 1e-6 else { return }
            let c = cos(angle), s = sin(angle)
            let nu = u * c - t * s
            let nt = u * s + t * c
            u = nu; t = nt
        }
        // Orient the 5-cell before the live rotations. These four plane rotations
        // align its regular basis with (cos θ, sin θ, cos 2θ, sin 2θ) / √2,
        // θ = 126° − 72° i. The fifth corner separates from the receding fourth
        // even at button scale, while both depth coordinates remain in perspective.
        if d4 > 0 {
            pair(&z, &w, -0.7762795 * d4)
            pair(&y, &z, -0.6154797 * d4)
            pair(&y, &w, .pi / 4 * d4)
            pair(&x, &w, 1.017222 * d4)
        }
        pair(&x, &y, a(0) + menu)
        if d3 > 0.001 { pair(&x, &z, a(1) * d3); pair(&y, &z, a(2) * d3) }
        if d4 > 0.001 { pair(&x, &w, a(3) * d4); pair(&z, &w, a(4) * d4) }
        if d5 > 0.001 { pair(&x, &v, a(5) * d5) }
        // The intentional edge-hinge lift is NOT dimension-gated: it tips even the flat Tetramark about one edge.
        pair(&x, &z, lift.xz); pair(&y, &z, lift.yz)
        return SimplexV5(x: x, y: y, z: z, w: w, v: v)
    }

    /// Prototype smoothstep on an already-offset argument: clamp(x, 0, 1) then 3t^2 - 2t^3.
    public static func gate(_ x: Float) -> Float {
        let c = max(0, min(1, x))
        return c * c * (3 - 2 * c)
    }

    /// Staged N-D perspective projection (prototype `projectND`): the x4 perspective only once d > 3.95, x3
    /// only once d > 2.95, x2 only once d > 1.95, so a 2D triangle is never distorted and a 3D tetrahedron is
    /// never skewed by 4D/5D terms. Returns unit-circumradius screen offsets (y down) and accumulated depth.
    public static func projectStaged(_ p: SimplexV5, dimension d: Float) -> (x: Float, y: Float, depth: Float) {
        var x0 = p.x, x1 = p.y
        var x2 = p.z, x3 = p.w
        let x4 = p.v
        var depth: Float = 0
        if d > 3.95 {
            let c = x4 * gate(d - 3.95)
            depth += c * 0.42
            let f = 3.80 / max(1.3, 3.80 - c)
            x0 *= f; x1 *= f; x2 *= f; x3 *= f
        }
        if d > 2.95 {
            let c = x3 * gate(d - 2.95)
            depth += c * 0.48
            let f = 3.45 / max(1.25, 3.45 - c)
            x0 *= f; x1 *= f; x2 *= f
        }
        if d > 1.95 {
            let c = x2 * gate(d - 1.95)
            depth += c * 0.65
            let f = 3.10 / max(1.25, 3.10 - c)
            x0 *= f; x1 *= f
        }
        return (x0, x1, depth)
    }
}

// MARK: - Camera / launch zoom-out and launch-to-dock trajectory solver

public struct SimplexCameraPose: Equatable, Sendable {
    public var center: CGPoint
    public var radius: CGFloat
    public var dockT: Float
    public var washAlpha: Float
    /// Opacity of the Simplex figure (strokes, quanta, bridges). Starts at 0 at launch frame 0 so the
    /// painted Cinnabar + Chardonnay launch screen hands off with no simplex, then fades smoothly to 1
    /// over `launchRevealDuration` as the animation begins.
    public var figureAlpha: Float

    public init(center: CGPoint, radius: CGFloat, dockT: Float, washAlpha: Float, figureAlpha: Float = 1) {
        self.center = center; self.radius = radius; self.dockT = dockT; self.washAlpha = washAlpha; self.figureAlpha = figureAlpha
    }
}

/// The launch-loading phase passed by the Exact contract (`phase="loading"` while `launchLoading` is true,
/// `phase="docked"` once hydration finishes). While `.loading` the solver zooms the Simplex OUT from an
/// oversized start to the centered hero size (so the screen never sits frozen on a zoomed-in pose); on the
/// `.loading` -> `.docked` transition it captures the exact live pose and radial velocity and flies into the
/// dock rect (or starts straight from the hero pose on a direct `.docked` boot).
public enum SimplexViewPhase: String, Equatable, Sendable {
    case loading
    case docked
}

/// The explicit trajectory state: zooming out / holding the hero composition while loading, flying toward the
/// anchor rect, or docked exactly on it.
public enum SimplexTrajectoryPhase: String, Equatable, Sendable {
    case launchHold
    case flying
    case docked
}

/// One persistent camera for the whole launch: while `.loading` the pose is C0 = (0.5W, 0.50H) with
/// log-radius easing from R_start = 0.34 min(W,H) * 2.55 (larger than the frame) down to the centered hero
/// R_hero = 0.34 min(W,H) over `launchZoomDuration` = 1.8 s, `ease = 1 - (1 - k)^3.4` (`dockT = 0`,
/// `washAlpha = 1`). On `.loading` -> `.docked` the flight starts from the exact live (center, radius) and
/// log-radial velocity, with a cubic Bezier through P1/P2 into the anchor rect, the log radius a cubic Hermite
/// that keeps its initial velocity, and `dockT = washAlpha`-complement = smootherstep(elapsed / 1.35 s). A
/// mid-flight target change rebuilds the remaining segment as a cubic Hermite from the current position and
/// velocity, keeping position, velocity and scale C1 and carrying `dockT`/`washAlpha` forward monotonically.
/// Reduce Motion skips the oversized zoom (hero immediately) and the flight (docked immediately).
public struct SimplexTrajectorySolver: Sendable {
    public static let launchZoomDuration: Double = 1.8
    public static let launchRevealDuration: Double = 0.38
    public static let startZoomFactor: CGFloat = 2.55

    public var duration: Double
    public private(set) var surfaceSize: CGSize
    public private(set) var trajectoryPhase: SimplexTrajectoryPhase = .launchHold
    public private(set) var loadingStart: Double?
    private var flightStart: Double?
    private var flightEnd: Double = 0
    private var target: CGRect = .zero
    private var lastTarget: CGRect = .zero
    private var lastGeneration: UInt64 = 0
    private var heldPose: SimplexCameraPose?
    private enum Segment {
        case launchHold
        case none
        case bezier(start: Double, end: Double, from: CGPoint, logR0: Float, dlogR0: Float,
                    target: CGPoint, logTargetRadius: Float, dockStart: Float)
        case hermite(start: Double, end: Double, p0: CGPoint, m0: CGPoint, p1: CGPoint,
                     logR0: Float, dlogR0: Float, logR1: Float, dockStart: Float)
    }
    private var segment: Segment = .launchHold

    public init(surfaceSize: CGSize = .zero, duration: Double = 1.35) {
        self.surfaceSize = surfaceSize
        self.duration = duration
    }

    public mutating func resize(_ size: CGSize) {
        surfaceSize = size
    }

    public static func heroCenter(_ size: CGSize) -> CGPoint {
        CGPoint(x: size.width * 0.5, y: size.height * 0.50)
    }

    /// The centered hero size where the whole rotating/breathing Simplex sits comfortably inside the frame.
    public static func heroRadius(_ size: CGSize) -> CGFloat {
        max(1, 0.34 * min(size.width, size.height))
    }

    /// The oversized start of the launch zoom-out: cleanly larger than the rectangular frame at t = 0.
    public static func launchStartRadius(_ size: CGSize) -> CGFloat {
        max(1, 0.34 * min(size.width, size.height) * startZoomFactor)
    }

    public static func heroPose(_ size: CGSize) -> SimplexCameraPose {
        SimplexCameraPose(center: heroCenter(size), radius: heroRadius(size), dockT: 0, washAlpha: 1)
    }

    public static func dockRadius(for rect: CGRect) -> CGFloat {
        max(1, min(rect.width, rect.height) * 0.38)
    }

    public static func dockedPose(for rect: CGRect) -> SimplexCameraPose {
        SimplexCameraPose(center: CGPoint(x: rect.midX, y: rect.midY), radius: dockRadius(for: rect), dockT: 1, washAlpha: 0)
    }

    /// Loading pose and its log-radial velocity (per second) at `elapsed` seconds since loading began.
    public static func loadingPose(elapsed: Double, size: CGSize, reduceMotion: Bool) -> (pose: SimplexCameraPose, dlogRadius: Float) {
        let hero = heroPose(size)
        if reduceMotion {
            var still = hero
            still.figureAlpha = elapsed <= 0 ? 0 : 1
            return (still, 0)
        }
        let k = max(0, min(1, elapsed / launchZoomDuration))
        let ease = 1 - pow(1 - k, 3.4)
        let logStart = log(Double(launchStartRadius(size)))
        let logHero = log(Double(heroRadius(size)))
        let logR = logStart + (logHero - logStart) * ease
        let easeRate = k >= 1 ? 0 : 3.4 * pow(1 - k, 2.4) / launchZoomDuration
        let dlog = (logHero - logStart) * easeRate
        let reveal = Float(SimplexRestoreBlend.smootherstep(max(0, min(1, elapsed / launchRevealDuration))))
        let pose = SimplexCameraPose(center: heroCenter(size), radius: CGFloat(exp(logR)), dockT: 0, washAlpha: 1, figureAlpha: reveal)
        return (pose, Float(dlog))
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
            // `.launchHold`: while `launchLoading` is true, zoom the Simplex out from the oversized start to the
            // centered hero on the full-bleed Cinnabar + Chardonnay wash and never start the flight, even if the
            // bar mark's anchor rect is already known. A re-entry into loading restarts the zoom.
            if loadingStart == nil || trajectoryPhase != .launchHold { loadingStart = time }
            flightStart = nil
            flightEnd = 0
            target = .zero; lastTarget = .zero; lastGeneration = generation
            segment = .launchHold
            trajectoryPhase = .launchHold
            return SimplexTrajectorySolver.loadingPose(elapsed: time - (loadingStart ?? time), size: surfaceSize,
                                                       reduceMotion: reduceMotion).pose
        }
        guard let rect = targetRect, rect.width > 0, rect.height > 0, surfaceSize.width > 0, surfaceSize.height > 0 else {
            if case .launchHold = segment, let start = loadingStart {
                // Loading just ended but the dock rect is not known yet: keep following the loading curve.
                return SimplexTrajectorySolver.loadingPose(elapsed: time - start, size: surfaceSize,
                                                           reduceMotion: reduceMotion).pose
            }
            if case .launchHold = segment {
                return SimplexTrajectorySolver.heroPose(surfaceSize)
            }
            // No valid anchor yet: hold the current camera pose, never reset the simulation.
            return heldPose ?? SimplexTrajectorySolver.heroPose(surfaceSize)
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
            // First valid dock rect after loading (or a direct boot into `.docked`): start one smooth flight
            // from the EXACT live loading pose (position, radius and radial velocity), never snapping.
            var startPose = SimplexTrajectorySolver.heroPose(surfaceSize)
            var dlog: Float = 0
            if case .launchHold = segment, let start = loadingStart {
                let live = SimplexTrajectorySolver.loadingPose(elapsed: time - start, size: surfaceSize, reduceMotion: false)
                startPose = live.pose
                dlog = live.dlogRadius
            }
            flightStart = time
            flightEnd = time + duration
            target = rect; lastTarget = rect; lastGeneration = generation
            segment = .bezier(start: time, end: flightEnd, from: startPose.center,
                              logR0: Float(log(Double(startPose.radius))), dlogR0: dlog * Float(duration),
                              target: targetCenter, logTargetRadius: logDock, dockStart: 0)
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
            pose = SimplexTrajectorySolver.heroPose(surfaceSize)
        case .none:
            if time >= flightEnd && flightStart != nil {
                pose = SimplexTrajectorySolver.dockedPose(for: target)
            } else {
                pose = SimplexTrajectorySolver.heroPose(surfaceSize)
            }
        case .bezier(let start, let end, let c0, let logR0, let dlogR0, let p3, let logR1, let dockStart):
            let s = max(0, min(1, (time - start) / max(1e-6, end - start)))
            let dd = Float(SimplexRestoreBlend.smootherstep(s))
            let p1 = CGPoint(x: c0.x, y: c0.y - 0.035 * surfaceSize.height)
            let p2 = CGPoint(x: p3.x + 0.12 * surfaceSize.width, y: p3.y - 0.16 * surfaceSize.height)
            let inv = 1 - dd
            let w0 = inv * inv * inv
            let w1 = 3 * inv * inv * dd
            let w2 = 3 * inv * dd * dd
            let w3 = dd * dd * dd
            let x = c0.x * CGFloat(w0) + p1.x * CGFloat(w1) + p2.x * CGFloat(w2) + p3.x * CGFloat(w3)
            let y = c0.y * CGFloat(w0) + p1.y * CGFloat(w1) + p2.y * CGFloat(w2) + p3.y * CGFloat(w3)
            // Log radius: cubic Hermite in flight time that keeps the loading zoom's radial velocity at the
            // start and ends at rest on the dock radius (C1 at the loading -> docked hand-over).
            let tf = Float(s)
            let hf00 = 2 * tf * tf * tf - 3 * tf * tf + 1
            let hf10 = tf * tf * tf - 2 * tf * tf + tf
            let hf01 = -2 * tf * tf * tf + 3 * tf * tf
            let logR = logR0 * hf00 + dlogR0 * hf10 + logR1 * hf01
            let radius = CGFloat(exp(Double(logR)))
            let dockT = dockStart + (1 - dockStart) * dd
            let reveal: Float = loadingStart.map { Float(SimplexRestoreBlend.smootherstep(max(0, min(1, (time - $0) / SimplexTrajectorySolver.launchRevealDuration)))) } ?? 1
            pose = SimplexCameraPose(center: CGPoint(x: x, y: y), radius: radius, dockT: dockT, washAlpha: 1 - dockT, figureAlpha: reveal)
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
                let reveal: Float = loadingStart.map { Float(SimplexRestoreBlend.smootherstep(max(0, min(1, (time - $0) / SimplexTrajectorySolver.launchRevealDuration)))) } ?? 1
                pose = SimplexCameraPose(center: CGPoint(x: x, y: y), radius: radius, dockT: dockT, washAlpha: 1 - dockT, figureAlpha: reveal)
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
    /// Denominator of the traveling pulse Gaussian along an arm (u is the normalized arc position). Tight on purpose.
    public static let pulseSigma2: Float = 0.042

    /// The 8 energy samples painted along one arm. True 0.0 baseline: an arm with no bound quantum is lit nowhere;
    /// each bound quantum is a tight traveling Gaussian wave packet, so only ~20-25% of an arm glows while the rest
    /// rests in deep painted Verdigris.
    public static func armSamples(hits: [(u: Float, e: Float)]) -> [Float] {
        var samples = [Float](repeating: 0, count: 8)
        for k in 0..<8 {
            let u = Float(k) / 7
            for h in hits {
                let du = u - h.u
                samples[k] += 2.2 * h.e * exp(-(du * du) / pulseSigma2)
            }
            samples[k] = min(4.2, max(0, samples[k]))
        }
        return samples
    }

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
    // Intentional 120-degree edge-hinge flips (not persisted): lift around one triangle edge, settle flat
    // rotated by 120 degrees. `hingeProgress` is nil while idle.
    private var hingeProgress: Float?
    private var hingeClock: Double = 0
    private var hingeAxis: Float = 0
    public private(set) var hingeCount: Int = 0
    public static let hingeDuration: Float = 1.7
    public static let hingeTilt: Float = 0.75
    /// Soft viewing cone for the off-plane (XZ/YZ) tilt so the triangular faces are always readable.
    public static let tiltCone: Float = 0.52
    /// Mode -> simplex dimension (owner, 2026-12-19): listening is the 1-simplex line segment, paused the
    /// 2-simplex triangle, playing the 3-simplex tetrahedron, thinking the 4-simplex 5-cell. The dock button shows
    /// the same dimension (no optical clamp), so every mode is faithful at 44 pt.
    public static let listeningDimension: Float = 1.0
    public static let pausedDimension: Float = 2.0
    public static let playingDimension: Float = 3.0
    public static let thinkingDimension: Float = 4.0
    /// Readable face-on viewing cone for the sculpted XZ/YZ tilt of the 3D tetrahedron and 5-cell (rad).
    public static let sculptTiltXZ: ClosedRange<Float> = 0.28...0.48
    public static let sculptTiltYZ: ClosedRange<Float> = 0.28...0.48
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
        if mode == .loading { loadingElapsed = min(8, loadingElapsed + dtD) }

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
        let activeCount = SimplexGeometry.baseVertexCount(dimension: state.dimension, total: verts.count)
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

        // Angular drag, mode drive, clamp ±3.6 rad/s. XY carries the figure-skater spin; XZ and YZ are NOT
        // driven by constant torque (that tumbled the simplex edge-on into vertical sticks in Build 13): they
        // get a gentle restoring spring toward a readable sculpted tilt inside the viewing cone, and the higher
        // planes only turn as their dimension gate opens.
        let drag = exp(-1.05 * dt)
        for i in 0..<6 { state.omega[i] *= drag }
        let d = state.dimension
        let d4 = SimplexGeometry.gate(d - 3.02)
        let d5 = SimplexGeometry.gate(d - 4.02)
        let hold = lineHold
        if !reduceMotion {
            let torque: [Float] = [(0.60 * sync + 0.22 * fuel) * (1 - hold),
                                   0,
                                   0,
                                   0,
                                   0,
                                   (-0.06 * sync) * d5]
            for i in 0..<6 { state.omega[i] += torque[i] * dt }
        } else {
            let damp = exp(-2.4 * dt)
            for i in 0..<6 { state.omega[i] *= damp }
        }
        // Listening 1-simplex: keep the line segment cleanly poised horizontally with a gentle restoring spring on
        // the XY angle (nearest multiple of 2 pi, so it never unwinds more than half a turn).
        if hold > 0.001 {
            let wrapped = state.angles[0] - 2 * Float.pi * (state.angles[0] / (2 * Float.pi)).rounded()
            state.omega[0] += (-24.0 * wrapped - 8.0 * state.omega[0]) * hold * dt
        }
        // Land the launch spin on the next painted face, a few degrees past upright.
        // Apply torque, never snap the stored angle or reset the spin on docking.
        if mode == .loading && !reduceMotion && hingeProgress == nil {
            let turn = 2 * Float.pi / 3
            let delta = (0.025 - state.angles[0]).remainder(dividingBy: turn)
            let target = loadingElapsed < 0.8 && delta < 0.12 ? delta + turn : delta
            state.omega[0] += (9 * target - 4.4 * state.omega[0]) * dt
        }
        // Face-on restoring spring on XZ / YZ toward a readable sculpted tilt inside the viewing cone
        // (xz 0.28...0.48, yz 0.28...0.48 rad): never face-on flat, never edge-on. Calm static under Reduce Motion.
        let d3 = SimplexGeometry.gate(d - 2.02)
        let te = reduceMotion ? 0 : Float(elapsed)
        let tiltTargets: [Float] = [d3 * (0.38 + 0.10 * sin(0.52 * te + 0.4)),
                                    d3 * (0.34 + 0.10 * cos(0.41 * te + 1.3))]
        for (k, plane) in [1, 2].enumerated() {
            let angle = state.angles[plane]
            state.omega[plane] += (-2.2 * (angle - tiltTargets[k]) - 1.8 * state.omega[plane]) * dt
        }
        // 4D 5-cell: the XW / ZW planes settle into a slow, balanced swing (clean silhouette, all five vertices
        // legible) instead of free spin; they return to zero as the dimension gate closes below d = 3.
        let fourD: [Float] = [d4 * (0.40 + 0.22 * sin(0.43 * te + 0.7)),
                              d4 * (0.34 + 0.20 * cos(0.37 * te + 2.0))]
        for (k, plane) in [3, 4].enumerated() {
            let angle = state.angles[plane]
            state.omega[plane] += (-2.0 * (angle - fourD[k]) - 1.7 * state.omega[plane]) * dt
        }
        clampOmega()
        let angleScale: Float = reduceMotion ? 0.18 : 1.0
        for i in 0..<6 {
            state.angles[i] += state.omega[i] * dt * angleScale
            if !state.angles[i].isFinite { state.angles[i] = 0 }
        }
        for plane in [1, 2] {
            state.angles[plane] = min(SimplexPhysics.tiltCone, max(-SimplexPhysics.tiltCone, state.angles[plane]))
        }
        stepHinge(dt)

        // The same spring carries the loading cooldown and all four mode transitions.
        let dTarget = dimensionTarget()
        state.dimensionVelocity += (3.8 * (dTarget - state.dimension) - 2.6 * state.dimensionVelocity) * dt
        state.dimension += state.dimensionVelocity * dt
        if state.dimension < 1 { state.dimension = 1; state.dimensionVelocity = max(0, state.dimensionVelocity) }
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
                    state.omega[0] -= 0.055 * quanta[i].energy * (1 - lineHold)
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
                    state.omega[0] += 0.29 * e * (1 - lineHold)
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

    /// Mode-driven dimension target: each mode IS its simplex (listening 1, paused 2, playing 3, thinking 4).
    /// Loading keeps its lively launch tetrahedron cooling toward the iconic triangle. Reduce Motion keeps the
    /// same dimension (it only freezes time terms), so the mode is still faithful.
    func dimensionTarget() -> Float {
        let target: Float
        switch mode {
        case .loading:
            // Lively 3D tetrahedron at launch, cooling to ~2.1 with a graceful figure-skater spin.
            let cool = exp(-Float(loadingElapsed) / 1.2)
            target = 2.02 + 0.83 * cool
        case .paused:
            target = SimplexPhysics.pausedDimension
        case .playing:
            target = SimplexPhysics.playingDimension
        case .listening:
            target = SimplexPhysics.listeningDimension
        case .thinking:
            target = SimplexPhysics.thinkingDimension
        case .menu:
            target = SimplexPhysics.pausedDimension
        }
        return min(5, max(1, target))
    }

    /// 0 at d >= 1.6 and 1 at d = 1: how much the speech line segment still holds the figure (springs the XY
    /// angle level, drops the free spin).
    var lineHold: Float {
        1 - smoothstep(1.0, 1.6, state.dimension)
    }

    private func stepHinge(_ dt: Float) {
        let active = (mode == .playing || mode == .loading) && !reduceMotion
        if var h = hingeProgress {
            let step = dt / SimplexPhysics.hingeDuration
            let next = min(1, h + step)
            // 120-degree turn spread by the smootherstep derivative so it settles with zero rate.
            let before = Float(SimplexRestoreBlend.smootherstep(Double(h)))
            let after = Float(SimplexRestoreBlend.smootherstep(Double(next)))
            state.angles[0] += (after - before) * (2 * Float.pi / 3)
            h = next
            if h >= 1 { hingeProgress = nil; hingeClock = 0; hingeCount += 1 } else { hingeProgress = h }
            return
        }
        guard active else { hingeClock = 0; return }
        hingeClock += Double(dt)
        let period: Double = mode == .loading ? 3.0 : 7.5
        if hingeClock >= period {
            hingeProgress = 0
            hingeAxis = state.angles[0]
        }
    }

    /// Intentional edge-hinge lift added to the XZ / YZ tilt at render time (zero when idle).
    func hingeTilt() -> (xz: Float, yz: Float) {
        guard let h = hingeProgress else { return (0, 0) }
        let lift = SimplexPhysics.hingeTilt * sin(Float.pi * h)
        // Rotation about an in-plane edge direction (cos a, sin a): YZ carries cos, XZ carries -sin.
        return (-lift * sin(hingeAxis), lift * cos(hingeAxis))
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

    public func quantumPosition5D(_ q: SimplexQuantum, verts: [SimplexV5]? = nil, activeCount: Int? = nil, base: Int? = nil) -> SimplexV5 {
        let vertices = verts ?? SimplexGeometry.vertices(dimension: state.dimension)
        let count = activeCount ?? min(vertices.count, SimplexGeometry.activeVertexCount(dimension: state.dimension))
        let nb = base ?? SimplexGeometry.baseVertexCount(dimension: state.dimension, total: vertices.count)
        let n = max(1, min(nb, count))
        let edge = ((q.edge % n) + n) % n
        let tail = SimplexGeometry.tailPoint(vertices: vertices, index: edge, base: nb)
        let corner = vertices[edge]
        let nozzle = SimplexGeometry.nozzle(vertices: vertices, index: edge)
        switch q.phase {
        case 0:
            return SimplexV5.lerp(tail, corner, q.progress)
        case 1:
            return SimplexV5.lerp(corner, nozzle, q.progress)
        default:
            let u = max(0, min(1, q.progress))
            let targetIndex = ((q.freeTargetEdge % n) + n) % n
            // Unbound waves fly through the open void to the opposing organism's TAIL.
            let target = SimplexGeometry.tailPoint(vertices: vertices, index: targetIndex, base: nb)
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
        let count = SimplexGeometry.baseVertexCount(dimension: state.dimension,
                                                    total: SimplexGeometry.activeVertexCount(dimension: state.dimension))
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
            state.omega[0] -= 0.055 * e * (1 - lineHold)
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
            spawnQuantum(energy: e, phase: 0, progress: 0, edge: slot, applyEmissionKick: false)
            remaining -= e
            slot += 1
            if e < 0.001 { break }
        }
        state.omega[0] -= 0.055 * max(0, min(4.2, totalEnergy)) * (1 - lineHold)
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
        s.dimension = min(5, max(1, s.dimension))
        s.omega = s.omega.map { min(3.6, max(-3.6, $0)) }
        return s
    }

    /// One painted arm before it becomes a GPU stroke instance.
    private struct Arm {
        var a: CGPoint
        var b: CGPoint
        var depth: Float
        var weight: Float
        var kind: Int          // 0 outer (tail -> corner), 1 inner (corner -> nozzle), 2 higher-D chord
        var vertex: Int
        var hits: [(u: Float, e: Float)]
    }

    public func makeFrame(time: Double,
                          surfaceSize: CGSize,
                          surfaceScale: CGFloat = 2,
                          camera: SimplexCameraPose,
                          anchorRect: CGRect,
                          anchorVisible: Bool,
                          reduceMotion: Bool) -> SimplexFrame {
        // The dock button shows the TRUE simplex dimension of the mode (1-simplex line segment, 2-simplex triangle,
        // 3-simplex tetrahedron, 4-simplex 5-cell). `compact` below only
        // tunes stroke width and inner-chord contrast so all four stay crisp at 44 pt.
        let dimension = displayedDimension(at: time)
        var finalAngles = displayedAngles(at: time)
        // Look almost squarely into the triangular face. The original's fourth vertex is
        // slightly off-axis behind it. The 5-cell opens back into the wider viewing cone.
        let cell = smoothstep(3, 4, dimension)
        let relief = smoothstep(2, 2.45, dimension) * (1 - cell)
        finalAngles[1] *= 1 - 0.79 * relief - 0.70 * cell
        finalAngles[2] *= 1 - 0.60 * relief - 0.65 * cell
        finalAngles[3] *= 1 - 0.65 * cell
        let hinge = hingeTilt()
        let lift = (xz: hinge.xz - 0.10 * relief, yz: hinge.yz + 0.045 * relief)
        let strokePhase = displayedStrokePhase(at: time)
        let allVertices = SimplexGeometry.vertices(dimension: dimension)
        let activeCount = max(2, min(allVertices.count, SimplexGeometry.activeVertexCount(dimension: dimension)))
        let vs = Array(allVertices.prefix(activeCount))
        let weights = SimplexGeometry.vertexWeights(dimension: dimension, count: vs.count)
        let baseCount = SimplexGeometry.baseVertexCount(dimension: dimension, total: vs.count)
        let center = camera.center
        let radius = max(0.5, camera.radius)
        let sidePoints = Float(radius * 2)
        let detail = smoothstep(36, 160, sidePoints)
        let compact = 1 - detail
        let scaleFactor = Float(radius) * scale * (1 + 0.10 * cell)
        let menu = menuAngle

        // Lower the optical center of the upright face on the canvas. This offset
        // travels with the mark and vanishes continuously during the flight to the dock.
        let drop = 0.135 * relief * (1 - camera.dockT)
        func project(_ p: SimplexV5) -> (pt: CGPoint, depth: Float) {
            var view = SimplexGeometry.screenFlip(p)
            view.z = -view.z
            let rotated = SimplexGeometry.rotateGated(view, angles: finalAngles,
                                                      menu: menu, dimension: dimension, lift: lift)
            let pr = SimplexGeometry.projectStaged(rotated, dimension: dimension)
            return (CGPoint(x: center.x + CGFloat(pr.x * scaleFactor), y: center.y + CGFloat((pr.y * (1 + 0.11 * relief) + drop) * scaleFactor)), pr.depth)
        }
        func screen(_ p: SimplexV5) -> CGPoint { project(p).pt }
        func floatPoint(_ p: CGPoint) -> SIMD2<Float> { SIMD2(Float(p.x), Float(p.y)) }

        var frame = SimplexFrame()
        // Shader time starts on the exported wash even when the host clock is far past zero.
        frame.time = camera.figureAlpha == 0 ? 0 : Float(elapsed)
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
        let figAlpha = max(0, min(1, camera.figureAlpha))
        if figAlpha <= 0.001 {
            // Frame 0 launch handoff: pure painted Cinnabar + Chardonnay canvas with no simplex yet.
            return frame
        }

        // Bound quanta never draw as spheres: their energy lives strictly inside the Verdigris strokes.
        var positions5D: [SimplexV5] = []
        positions5D.reserveCapacity(quanta.count)
        for q in quanta { positions5D.append(quantumPosition5D(q, verts: vs, activeCount: activeCount, base: baseCount)) }

        // ---- Pass 2: TWO separate, gently bowed arms per vertex (prototype geometry), depth-sorted.
        let n = vs.count
        let sixth = n == 6 ? weights[5] : 0
        let chordCount = sixth > 0.02 ? 2 : 1
        var outerHits = [[(u: Float, e: Float)]](repeating: [], count: n)
        var chordHits = [[(u: Float, e: Float)]](repeating: [], count: n * chordCount)
        for q in quanta where q.active {
            let edge = ((q.edge % baseCount) + baseCount) % baseCount
            if q.phase == 0 {
                outerHits[edge].append((q.progress, q.energy))
            } else if q.phase == 1 {
                chordHits[edge * chordCount + Int(q.id) % chordCount].append((q.progress, q.energy))
            }
        }
        // Between d = 1 and d = 2 the speech line segment fades out while the triangle's arms fade in with the
        // growing apex (`triangleGate`); at d = 1 only the line segment exists and at d >= 2 only the figure.
        let lineWeight: Float = dimension < 2 ? (n >= 3 ? 1 - weights[2] : 1) : 0
        let triangleGate: Float = n >= 3 ? (dimension < 2 ? weights[2] : 1) : 0
        var arms: [Arm] = []
        arms.reserveCapacity(24)
        // The face keeps its winding as the fourth vertex recedes from its centroid.
        // Draw each of the six tetrahedron edges once. A four-edge perimeter would cut
        // through the face and make two pairs of opposing half-diagonals.
        for i in 0..<n where n >= 3 {
            let corner = project(vs[i])
            let wi = weights[i] * triangleGate
            let wOut = i < 3 ? triangleGate : wi * cell
            if wOut > 0.02 {
                let tail = project(SimplexGeometry.tailPoint(vertices: vs, index: i, base: baseCount))
                arms.append(Arm(a: tail.pt, b: corner.pt, depth: (tail.depth + corner.depth) * 0.5, weight: wOut,
                                kind: 0, vertex: i, hits: outerHits[i]))
            }
            for cIdx in 0..<chordCount {
                let wCh = cIdx > 0 ? wi * sixth : (i < 3 ? wi : wi * cell)
                if wCh < 0.02 { continue }
                let nozzle = cIdx == 0 ? SimplexGeometry.nozzle(vertices: vs, index: i)
                    : SimplexV5.lerp(vs[i], vs[(i + 2 + cIdx) % n], 0.48)
                let tip = project(nozzle)
                arms.append(Arm(a: corner.pt, b: tip.pt, depth: (corner.depth + tip.depth) * 0.5,
                                weight: wCh, kind: n >= 4 ? 2 : 1, vertex: i, hits: chordHits[i * chordCount + cIdx]))
            }
        }
        arms.sort { $0.depth < $1.depth }

        let radiusScaled = radius * CGFloat(scale)
        // Allow for the dry perimeter when sizing the painted core. Keep the brush fuller in the dock.
        let baseHalf = max(1.6, radiusScaled * (0.134 * CGFloat(detail) + 0.144 * CGFloat(compact)))
        // The docked 4D 5-cell button breathes: a 0.76x thinner stroke once d >= 3.5 and dockT > 0.5 (eased in, no pop).
        let airy = 1 - 0.24 * smoothstep(3.5, 3.9, dimension) * smoothstep(0.5, 0.7, camera.dockT)
        let dimThin = max(0.60, 1 - max(0, dimension - 2) * 0.085) * airy
        let seedBase = Float((state.rng & 0xFFFF)) / 65536
        var strokes: [SimplexStrokeInstance] = []
        strokes.reserveCapacity(arms.count)
        for arm in arms.prefix(24) {
            let depthScale = max(0.56, min(1.24, 0.98 + (0.16 - 0.08 * cell) * arm.depth))
            let chord = arm.kind == 2
            // Receding rays lose a little weight. The denser 5-cell gets finer diagonals,
            // with some width and opacity restored in the dock.
            let chordWidth: Float = 1 - 0.04 * relief + cell * (-0.28 + 0.16 * compact)
            let chordAlpha: Float = 1 - 0.02 * relief + cell * (-0.16 + 0.08 * compact)
            let half = Float(baseHalf) * depthScale * dimThin * (chord ? chordWidth : 1.0) * (0.40 + 0.60 * arm.weight)
            // Primary arms stay rich (core alpha >= 0.88) so translucent teal over Cinnabar never muddies to grey.
            let richness = max(0.88, min(1.0, 0.94 + 0.10 * arm.depth))
            let ab = CGPoint(x: arm.b.x - arm.a.x, y: arm.b.y - arm.a.y)
            let len = max(1, hypot(ab.x, ab.y))
            // A growing vertex's arms start as a near-zero-length stub (a faint dot) and a ghost hairline: a stub shorter
            // than its own brush width fades out entirely, and an arm too faint to read as paint is not drawn at all.
            let stubFade = smoothstep(1.0 * half, 3.0 * half, Float(len))
            let coverage = arm.kind == 0 ? arm.weight * arm.weight : pow(arm.weight, 1.4)
            let baseAlpha = max(0, min(1, richness * coverage * (chord ? chordAlpha : 1.0) * stubFade))
            if baseAlpha < 0.12 { continue }
            let alpha = baseAlpha * figAlpha
            var nrm = CGPoint(x: -ab.y / len, y: ab.x / len)
            if arm.kind == 0 {
                // Outer arms belly gently away from the center (a convex, hand-painted silhouette).
                let mid = CGPoint(x: (arm.a.x + arm.b.x) * 0.5 - center.x, y: (arm.a.y + arm.b.y) * 0.5 - center.y)
                if nrm.x * mid.x + nrm.y * mid.y < 0 { nrm = CGPoint(x: -nrm.x, y: -nrm.y) }
            }
            let sp = strokePhase[arm.vertex % 6]
            // One gentle organic brush arc, 2.5%...4.5% of the arm length (kept at 95% strength at button scale
            // too so docked strokes read as painted curves instead of straight geometric sticks).
            let bow = CGFloat((0.025 + 0.020 * (0.5 + 0.5 * sin(sp * 1.3 + Float(arm.vertex) * 1.7 + seedBase * 6.28))) * (0.95 + 0.05 * detail)) * len
            let p0 = arm.a
            let p3 = arm.b
            let p1 = CGPoint(x: arm.a.x + ab.x / 3 + nrm.x * bow, y: arm.a.y + ab.y / 3 + nrm.y * bow)
            let p2 = CGPoint(x: arm.a.x + ab.x * 2 / 3 + nrm.x * bow, y: arm.a.y + ab.y * 2 / 3 + nrm.y * bow)
            let samples = SimplexPhysics.armSamples(hits: arm.hits)
            // Brush orientation: +1 = outer arm (u=0 lifted tail -> u=1 loaded corner); -1 = inner arm / chord
            // (u=0 loaded corner -> u=1 central apex origin where opacity dissolves softly toward the center point).
            let brushOrient: Float = (arm.kind == 0) ? 1.0 : -1.0
            strokes.append(SimplexStrokeInstance(
                p0: floatPoint(p0), p1: floatPoint(p1), p2: floatPoint(p2), p3: floatPoint(p3),
                params: SIMD4<Float>(half, brushOrient, sp, seedBase + Float(arm.vertex) * 0.173 + Float(arm.kind) * 0.071),
                samplesA: SIMD4<Float>(samples[0], samples[1], samples[2], samples[3]),
                samplesB: SIMD4<Float>(samples[4], samples[5], samples[6], samples[7]),
                extra: SIMD4<Float>(alpha, detail, chord ? 1 : 0, 0)))
        }
        // ---- The 1-simplex: ONE continuous painted Verdigris line segment spanning -0.88...+0.88 of the radius,
        // horizontal at d = 1. Its resonance (multi-harmonic standing waves, width and luminance breathing) is driven
        // by the speech envelope and displaced in the vertex shader (`extra.w` > 0 marks a string); a gentle vocal
        // idle shimmer keeps it alive before the first syllable. It never collapses to zero length.
        if lineWeight > 0.02 && vs.count >= 2 {
            let motionOn = !reduceMotion
            let drive = max(0, min(1, 0.16 + 0.84 * speechEnvelope))
            let a = SimplexV5.lerp(vs[0], vs[1], 0.06)
            let b = SimplexV5.lerp(vs[0], vs[1], 0.94)
            let pa = project(a).pt, pb = project(b).pt
            let span = CGPoint(x: pb.x - pa.x, y: pb.y - pa.y)
            let q1 = CGPoint(x: pa.x + span.x / 3, y: pa.y + span.y / 3)
            let q2 = CGPoint(x: pa.x + span.x * 2 / 3, y: pa.y + span.y * 2 / 3)
            let amp = Float(radiusScaled) * (0.075 + 0.30 * drive) * lineWeight
            let half = Float(baseHalf) * 0.86 * (0.40 + 0.60 * lineWeight) * (1 + 0.10 * Float(compact))
            let sp = strokePhase[0]
            var samples = [Float](repeating: 0, count: 8)
            for k in 0..<8 {
                let u = Float(k) / 7
                // Speech resonance is localized along the traveling crests (swell^3 keeps ~a quarter of the line lit);
                // between crests the line rests in deep Verdigris.
                let swell = 0.5 + 0.5 * sin(3 * Float.pi * u - Float(time) * 6.0 * (motionOn ? 1 : 0) + sp)
                samples[k] = min(4.2, drive * 3.2 * swell * swell * swell * (0.55 + 0.45 * sin(Float.pi * u)))
            }
            let a0 = max(0.88, min(1, 0.94)) * lineWeight * figAlpha
            strokes.append(SimplexStrokeInstance(
                p0: floatPoint(pa), p1: floatPoint(q1), p2: floatPoint(q2), p3: floatPoint(pb),
                params: SIMD4<Float>(half, drive, sp, seedBase + 0.31),
                samplesA: SIMD4<Float>(samples[0], samples[1], samples[2], samples[3]),
                samplesB: SIMD4<Float>(samples[4], samples[5], samples[6], samples[7]),
                extra: SIMD4<Float>(a0, detail, 0, max(1e-3, amp))))
        }
        frame.strokes = strokes

        // ---- Pass 4: unbound Chardonnay mediating field (delicate open wave-front crescents, never closed circles)
        var freeQuanta: [SimplexQuantumInstance] = []
        for (qi, q) in quanta.enumerated() where q.active && q.phase == 2 && qi < positions5D.count {
            let screenPos = screen(positions5D[qi])
            let dt: Float = 0.015
            var aheadQ = q
            var behindQ = q
            aheadQ.progress = min(1, q.progress + dt)
            behindQ.progress = max(0, q.progress - dt)
            let pAhead = screen(quantumPosition5D(aheadQ, verts: vs, activeCount: activeCount, base: baseCount))
            let pBehind = screen(quantumPosition5D(behindQ, verts: vs, activeCount: activeCount, base: baseCount))
            var tx = Float(pAhead.x - pBehind.x), ty = Float(pAhead.y - pBehind.y)
            let tl = (tx * tx + ty * ty).squareRoot()
            if tl > 1e-5 { tx /= tl; ty /= tl } else { tx = 1; ty = 0 }
            let particleScale = Float(radius) * (0.060 * detail + 0.10 * compact)
            let energy = max(0.05, q.energy)
            let amp = max(0.08, quantumAmplitude(q))
            let size = max(2.2, particleScale * (0.80 + 0.30 * min(1.5, energy)))
            let alpha = min(0.85, 0.28 + 0.45 * energy) * amp * figAlpha
            freeQuanta.append(SimplexQuantumInstance(position: floatPoint(screenPos), tangent: SIMD2<Float>(tx, ty),
                                                     params: SIMD4<Float>(size, energy, q.pairPhase, 1),
                                                     extra: SIMD4<Float>(alpha, q.seed, Float(q.edge), detail)))
        }
        frame.freeQuanta = Array(freeQuanta.prefix(16))

        // ---- Bridges (Pass 4: standing-wave entanglement only where unbound waves cross in the open void)
        var bridges: [SimplexBridgeInstance] = []
        let bridgeWidth = max(1.0, Float(radius) * (0.020 + 0.022 * detail))
        for (i, q) in quanta.enumerated() where q.active && q.phase == 2 && i < positions5D.count {
            let screenA = screen(positions5D[i])
            // Entangle with neighboring field quanta crossing in the open void.
            for (j, other) in quanta.enumerated() where other.active && other.phase == 2 && j != i && j < positions5D.count && bridges.count < 10 {
                let coupling2 = pairCoupling(q, positions5D[i], other, positions5D[j])
                guard coupling2 > 0.12 else { continue } // weaker links render as faint grey hairlines (the old centre spider-line), not light
                let screenB = screen(positions5D[j])
                let dist = hypot(screenA.x - screenB.x, screenA.y - screenB.y)
                guard dist > radius * 0.12 else { continue }
                bridges.append(SimplexBridgeInstance(a: floatPoint(screenA), b: floatPoint(screenB),
                                                     params: SIMD4<Float>(min(0.9, coupling2 * 4), bridgeWidth, q.pairPhase + other.pairPhase, Float(j)),
                                                     extra: SIMD4<Float>(min(0.34, coupling2 * 0.28) * figAlpha, 0, other.seed, 0)))
            }
        }
        // Cross-quantum entanglement among unbound (free) pairs with strong coupling; bound quanta live inside the strokes and never draw hairlines across the figure.
        if quanta.count > 1 && bridges.count < 10 {
            for i in 0..<quanta.count where quanta[i].active && quanta[i].phase == 2 && i < positions5D.count {
                for j in (i + 1)..<quanta.count where quanta[j].active && quanta[j].phase == 2 && j < positions5D.count && bridges.count < 10 {
                    let c = pairCoupling(quanta[i], positions5D[i], quanta[j], positions5D[j])
                    guard c > 0.16 else { continue }
                    let a = screen(positions5D[i])
                    let b = screen(positions5D[j])
                    bridges.append(SimplexBridgeInstance(a: floatPoint(a), b: floatPoint(b),
                                                         params: SIMD4<Float>(min(1, c * 5), bridgeWidth, quanta[i].pairPhase + quanta[j].pairPhase, Float(i * 16 + j)),
                                                         extra: SIMD4<Float>(min(0.34, c * 0.28) * figAlpha, 0, quanta[i].seed, 0)))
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
    public var params: SIMD4<Float>   // x=size, y=energy, z=phase, w=kind (always 1: unbound free quantum)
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
