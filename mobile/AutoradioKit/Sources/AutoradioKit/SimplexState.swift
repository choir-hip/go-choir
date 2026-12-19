// NATIVE CODE — platform-only reason beside this file (AGENTS.md): the continuous 120 Hz off-main-thread
// CAMetalLayer GPU renderer + CADisplayLink + atomic simplex.bin persistence that shared Exact code cannot
// drive. This file holds the fixed 128-byte cross-launch snapshot codec, CRC32, atomic POSIX store,
// analytic offline cooling, canonical-to-restored convergence blend and the lock-protected mailbox.
import Foundation
import CoreGraphics
#if canImport(Darwin)
import Darwin
#endif

// MARK: - Snapshot (128 bytes, little-endian, explicit offsets)

public struct SimplexSnapshot: Equatable, Sendable {
    public static let byteCount = 128
    public static let version: UInt16 = 1
    public static let magic: [UInt8] = [0x53, 0x50, 0x4C, 0x58] // "SPLX"

    public var wallMillis: Int64
    public var rng: UInt64
    public var dimension: Float
    public var dimensionVelocity: Float
    public var energy: Float
    public var angles: [Float]          // 6 Givens planes: XY, XZ, YZ, XW, ZW, XV
    public var omega: [Float]           // 6 plane angular velocities
    public var strokePhase: [Float]     // 6 stroke phases
    public var emissionAccumulator: Float
    public var nextOrganism: UInt32
    public var quantumSeed: UInt32
    public var quantumSummary: UInt32

    public init(wallMillis: Int64 = 0,
                rng: UInt64 = 0x9E37_79B9_7F4A_7C15,
                dimension: Float = 3.0,
                dimensionVelocity: Float = 0,
                energy: Float = 0.12,
                angles: [Float] = [0, 0, 0, 0, 0, 0],
                omega: [Float] = [0, 0, 0, 0, 0, 0],
                strokePhase: [Float] = [0, 0, 0, 0, 0, 0],
                emissionAccumulator: Float = 0,
                nextOrganism: UInt32 = 1,
                quantumSeed: UInt32 = 1,
                quantumSummary: UInt32 = 0) {
        self.wallMillis = wallMillis
        self.rng = rng
        self.dimension = dimension
        self.dimensionVelocity = dimensionVelocity
        self.energy = energy
        self.angles = SimplexSnapshot.six(angles)
        self.omega = SimplexSnapshot.six(omega)
        self.strokePhase = SimplexSnapshot.six(strokePhase)
        self.emissionAccumulator = emissionAccumulator
        self.nextOrganism = nextOrganism
        self.quantumSeed = quantumSeed
        self.quantumSummary = quantumSummary
    }

    private static func six(_ values: [Float]) -> [Float] {
        var out = [Float](repeating: 0, count: 6)
        for i in 0..<min(6, values.count) { out[i] = values[i] }
        return out
    }

    /// The canonical launch pose for frame zero. A saved snapshot always converges from this pose rather than
    /// popping, so the first presented drawable matches the canonical launch artwork. Build 14: a lively 3D
    /// tetrahedron (d = 2.85, E = 1.65, apex-up, a four-quantum cohort already circulating) that cools during
    /// `loading` toward the flat Tetramark with a figure-skater spin. The 128-byte v1 layout is unchanged.
    public static func canonicalLaunch(wallMillis: Int64 = 0) -> SimplexSnapshot {
        SimplexSnapshot(wallMillis: wallMillis, rng: 0x9E37_79B9_7F4A_7C15, dimension: 2.85,
                        dimensionVelocity: 0, energy: 1.65,
                        angles: [0.0, 0.0, 0.0, 0.0, 0.0, 0.0],
                        omega: [0.90, 0.0, 0.0, 0.0, 0.0, 0.0],
                        strokePhase: [0.0, 0.0, 0.0, 0.0, 0.0, 0.0],
                        emissionAccumulator: 0, nextOrganism: 1, quantumSeed: 1, quantumSummary: 0x0000_0104)
    }

    public func validationError() -> String? {
        guard angles.count == 6, omega.count == 6, strokePhase.count == 6 else { return "array-length" }
        guard dimension.isFinite, dimensionVelocity.isFinite, energy.isFinite, emissionAccumulator.isFinite else { return "non-finite-scalar" }
        for i in 0..<6 {
            guard angles[i].isFinite, omega[i].isFinite, strokePhase[i].isFinite else { return "non-finite-array" }
        }
        guard dimension >= 1.0 - 0.001, dimension <= 5.0 + 0.001 else { return "dimension-range" }
        guard energy >= -0.0001, energy <= 4.2001 else { return "energy-range" }
        for w in omega where abs(w) > 3.61 { return "omega-range" }
        return nil
    }

    public var isValid: Bool { validationError() == nil }

    public func encode() -> Data {
        var bytes = [UInt8](repeating: 0, count: SimplexSnapshot.byteCount)
        bytes[0] = SimplexSnapshot.magic[0]
        bytes[1] = SimplexSnapshot.magic[1]
        bytes[2] = SimplexSnapshot.magic[2]
        bytes[3] = SimplexSnapshot.magic[3]
        Self.putU16(&bytes, 4, SimplexSnapshot.version)
        Self.putU16(&bytes, 6, UInt16(SimplexSnapshot.byteCount))
        Self.putU64(&bytes, 8, UInt64(bitPattern: wallMillis))
        Self.putU64(&bytes, 16, rng)
        Self.putF32(&bytes, 24, dimension)
        Self.putF32(&bytes, 28, dimensionVelocity)
        Self.putF32(&bytes, 32, energy)
        for i in 0..<6 {
            Self.putF32(&bytes, 36 + i * 4, angles[i])
            Self.putF32(&bytes, 60 + i * 4, omega[i])
            Self.putF32(&bytes, 84 + i * 4, strokePhase[i])
        }
        Self.putF32(&bytes, 108, emissionAccumulator)
        Self.putU32(&bytes, 112, nextOrganism)
        Self.putU32(&bytes, 116, quantumSeed)
        Self.putU32(&bytes, 120, quantumSummary)
        let crc = SimplexCRC32.checksum(bytes, count: 124)
        Self.putU32(&bytes, 124, crc)
        return Data(bytes)
    }

    public static func decode(_ data: Data) -> SimplexSnapshot? {
        guard data.count == byteCount else { return nil }
        let bytes = [UInt8](data)
        guard bytes[0] == magic[0], bytes[1] == magic[1], bytes[2] == magic[2], bytes[3] == magic[3] else { return nil }
        guard getU16(bytes, 4) == version else { return nil }
        guard Int(getU16(bytes, 6)) == byteCount else { return nil }
        let storedCRC = getU32(bytes, 124)
        guard storedCRC == SimplexCRC32.checksum(bytes, count: 124) else { return nil }
        let snapshot = SimplexSnapshot(wallMillis: Int64(bitPattern: getU64(bytes, 8)),
                                       rng: getU64(bytes, 16),
                                       dimension: getF32(bytes, 24),
                                       dimensionVelocity: getF32(bytes, 28),
                                       energy: getF32(bytes, 32),
                                       angles: (0..<6).map { getF32(bytes, 36 + $0 * 4) },
                                       omega: (0..<6).map { getF32(bytes, 60 + $0 * 4) },
                                       strokePhase: (0..<6).map { getF32(bytes, 84 + $0 * 4) },
                                       emissionAccumulator: getF32(bytes, 108),
                                       nextOrganism: getU32(bytes, 112),
                                       quantumSeed: getU32(bytes, 116),
                                       quantumSummary: getU32(bytes, 120))
        guard snapshot.isValid else { return nil }
        return snapshot
    }

    private static func putU16(_ b: inout [UInt8], _ off: Int, _ v: UInt16) {
        b[off] = UInt8(truncatingIfNeeded: v)
        b[off + 1] = UInt8(truncatingIfNeeded: v >> 8)
    }
    private static func putU32(_ b: inout [UInt8], _ off: Int, _ v: UInt32) {
        for i in 0..<4 { b[off + i] = UInt8(truncatingIfNeeded: v >> UInt32(i * 8)) }
    }
    private static func putU64(_ b: inout [UInt8], _ off: Int, _ v: UInt64) {
        for i in 0..<8 { b[off + i] = UInt8(truncatingIfNeeded: v >> UInt64(i * 8)) }
    }
    private static func putF32(_ b: inout [UInt8], _ off: Int, _ v: Float) {
        putU32(&b, off, v.bitPattern.littleEndian)
    }
    private static func getU16(_ b: [UInt8], _ off: Int) -> UInt16 {
        UInt16(b[off]) | (UInt16(b[off + 1]) << 8)
    }
    private static func getU32(_ b: [UInt8], _ off: Int) -> UInt32 {
        UInt32(b[off]) | (UInt32(b[off + 1]) << 8) | (UInt32(b[off + 2]) << 16) | (UInt32(b[off + 3]) << 24)
    }
    private static func getU64(_ b: [UInt8], _ off: Int) -> UInt64 {
        var v: UInt64 = 0
        for i in 0..<8 { v |= UInt64(b[off + i]) << UInt64(i * 8) }
        return v
    }
    private static func getF32(_ b: [UInt8], _ off: Int) -> Float {
        Float(bitPattern: UInt32(littleEndian: getU32(b, off)))
    }
}

public enum SimplexCRC32 {
    public static func checksum(_ bytes: [UInt8], count: Int? = nil) -> UInt32 {
        var crc: UInt32 = 0xFFFF_FFFF
        let n = count ?? bytes.count
        for i in 0..<min(n, bytes.count) {
            crc ^= UInt32(bytes[i])
            for _ in 0..<8 {
                let mask: UInt32 = (crc & 1) != 0 ? 0xEDB8_8320 : 0
                crc = (crc >> 1) ^ mask
            }
        }
        return crc ^ 0xFFFF_FFFF
    }
}

// MARK: - Atomic store (simplex.bin)

public final class SimplexStore: @unchecked Sendable {
    public let directory: URL
    public var fileURL: URL { directory.appendingPathComponent("simplex.bin") }
    public var temporaryURL: URL { directory.appendingPathComponent("simplex.bin.tmp") }

    public init(directory: URL) {
        self.directory = directory
    }

    public static func defaultStore() -> SimplexStore {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
        return SimplexStore(directory: base.appendingPathComponent("Simplex", isDirectory: true))
    }

    @discardableResult
    public func save(_ snapshot: SimplexSnapshot) -> Bool {
        guard snapshot.isValid else { return false }
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        } catch { return false }
        let data = snapshot.encode()
        guard data.count == SimplexSnapshot.byteCount else { return false }
        let tmpPath = temporaryURL.path
        let finalPath = fileURL.path
        let ok: Bool = data.withUnsafeBytes { raw -> Bool in
            guard let base = raw.bindMemory(to: UInt8.self).baseAddress else { return false }
            let fd = tmpPath.withCString { open($0, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0o600) }
            guard fd >= 0 else { return false }
            var written = 0
            while written < SimplexSnapshot.byteCount {
                let n = write(fd, base + written, SimplexSnapshot.byteCount - written)
                if n <= 0 {
                    if errno == EINTR { continue }
                    close(fd); unlink(tmpPath); return false
                }
                written += n
            }
            if fsync(fd) != 0 { close(fd); unlink(tmpPath); return false }
            if close(fd) != 0 { unlink(tmpPath); return false }
            return rename(tmpPath, finalPath) == 0
        }
        if !ok { unlink(tmpPath) }
        return ok
    }

    public func load() -> SimplexSnapshot? {
        let path = fileURL.path
        let fd = path.withCString { open($0, O_RDONLY | O_CLOEXEC) }
        guard fd >= 0 else { return nil }
        defer { close(fd) }
        let capacity = SimplexSnapshot.byteCount + 1
        var bytes = [UInt8](repeating: 0, count: capacity)
        var readCount = 0
        while readCount < capacity {
            let n = bytes.withUnsafeMutableBytes { raw -> Int in
                guard let base = raw.bindMemory(to: UInt8.self).baseAddress else { return -1 }
                return read(fd, base + readCount, capacity - readCount)
            }
            if n < 0 {
                if errno == EINTR { continue }
                return nil
            }
            if n == 0 { break }
            readCount += n
        }
        // A fixed 128-byte record: anything shorter or longer is a refused snapshot, never a partial read.
        guard readCount == SimplexSnapshot.byteCount else { return nil }
        return SimplexSnapshot.decode(Data(bytes.prefix(SimplexSnapshot.byteCount)))
    }

    public func remove() {
        _ = unlink(fileURL.path)
        _ = unlink(temporaryURL.path)
    }
}

/// Serial persistence worker: immutable snapshot bytes are written off the render thread with fd + fsync + rename.
public final class SimplexPersistence: @unchecked Sendable {
    public let store: SimplexStore
    private let queue: DispatchQueue
    private let lock = NSLock()
    private var generation: UInt64 = 0
    private var written: UInt64 = 0

    public init(store: SimplexStore = SimplexStore.defaultStore()) {
        self.store = store
        self.queue = DispatchQueue(label: "news.choir.autoradio.simplex.persistence", qos: .utility)
    }

    public func write(_ snapshot: SimplexSnapshot, completion: (@Sendable (Bool) -> Void)? = nil) {
        lock.lock()
        generation &+= 1
        let gen = generation
        lock.unlock()
        queue.async { [store] in
            // Serial generation order: an older snapshot never replaces a newer valid one.
            self.lock.lock()
            let stale = gen < self.written
            self.lock.unlock()
            if stale { completion?(false); return }
            let ok = store.save(snapshot)
            if ok {
                self.lock.lock()
                if gen > self.written { self.written = gen }
                self.lock.unlock()
            }
            completion?(ok)
        }
    }

    public func load() -> SimplexSnapshot? { store.load() }

    public func loadAsync() async -> SimplexSnapshot? {
        await withCheckedContinuation { continuation in
            queue.async { [store] in continuation.resume(returning: store.load()) }
        }
    }

    public func flush() { queue.sync {} }
}

// MARK: - Analytic offline cooling

public extension SimplexSnapshot {
    /// Closed-form cooling with no external fuel. Negative time (clock rollback) is treated as zero; very long
    /// absences cool monotonically toward rest with no NaN or Inf.
    func cooled(elapsedSeconds: TimeInterval) -> SimplexSnapshot {
        let raw: Double
        if elapsedSeconds.isFinite {
            raw = elapsedSeconds
        } else if elapsedSeconds.isNaN || elapsedSeconds < 0 {
            raw = 0
        } else {
            raw = 1.0e9
        }
        let t = max(0, min(raw, 1.0e9))
        var out = self
        let e0 = Double(energy)
        let e = max(0, e0) * exp(-0.72 * t)
        let decayW = exp(-1.05 * t)
        for i in 0..<6 {
            let w0 = Double(omega[i])
            let theta0 = Double(angles[i])
            out.omega[i] = Float(w0 * decayW)
            // theta(t) = theta0 + omega0 / 1.05 * (1 - exp(-1.05 t))
            out.angles[i] = Float(theta0 + (w0 / 1.05) * (1 - decayW))
        }
        let dim = SimplexSnapshot.coolDimension(d0: Double(dimension),
                                                v0: Double(dimensionVelocity),
                                                e0: e0, t: t)
        // A listening snapshot (d = 1, the speech line segment) relaxes toward the d = 2 triangle; every other
        // snapshot stays at or above 2 exactly as before.
        out.dimension = Float(min(5, max(dimension < 2 ? 1 : 2, dim.d)))
        out.dimensionVelocity = Float(dim.v)
        out.energy = Float(min(4.2, max(0, e)))
        out.emissionAccumulator = 0
        return out
    }

    private static func coolDimension(d0: Double, v0: Double, e0: Double, t: Double) -> (d: Double, v: Double) {
        let x0 = min(3, max(-1, d0 - 2))
        let v = min(3.6, max(-3.6, v0))
        if t <= 0 { return (2 + x0, v) }
        if e0 <= 0.38 {
            let h = homogeneous(x0: x0, v0: v, t: t)
            return (2 + h.x, h.v)
        }
        let tCross = log(e0 / 0.38) / 0.72
        let tInit = min(t, max(0, tCross))
        var x = x0
        var vel = v
        let h = 1.0 / 240.0
        var time = 0.0
        while time < tInit - 1e-12 {
            let step = min(h, tInit - time)
            let k1 = dimDeriv(x: x, v: vel, time: time, e0: e0)
            let k2 = dimDeriv(x: x + 0.5 * step * k1.dx, v: vel + 0.5 * step * k1.dv, time: time + 0.5 * step, e0: e0)
            let k3 = dimDeriv(x: x + 0.5 * step * k2.dx, v: vel + 0.5 * step * k2.dv, time: time + 0.5 * step, e0: e0)
            let k4 = dimDeriv(x: x + step * k3.dx, v: vel + step * k3.dv, time: time + step, e0: e0)
            x += (step / 6) * (k1.dx + 2 * k2.dx + 2 * k3.dx + k4.dx)
            vel += (step / 6) * (k1.dv + 2 * k2.dv + 2 * k3.dv + k4.dv)
            time += step
        }
        if t > tCross {
            let rem = homogeneous(x0: x, v0: vel, t: t - tCross)
            return (2 + rem.x, rem.v)
        }
        return (2 + x, vel)
    }

    private static func dimDeriv(x: Double, v: Double, time: Double, e0: Double) -> (dx: Double, dv: Double) {
        let e = e0 * exp(-0.72 * time)
        let target = min(3, max(0, 1.12 * max(0, e - 0.38)))
        return (v, 3.8 * (target - x) - 2.6 * v)
    }

    /// x(t) = e^{-1.3t}[ x0 cos(beta t) + (v0 + 1.3 x0)/beta sin(beta t) ], beta = sqrt(3.8 - 1.3^2).
    private static func homogeneous(x0: Double, v0: Double, t: Double) -> (x: Double, v: Double) {
        let a = 1.3
        let beta = (3.8 - a * a).squareRoot()
        let decay = exp(-a * t)
        let c = cos(beta * t)
        let s = sin(beta * t)
        let x = decay * (x0 * c + ((v0 + a * x0) / beta) * s)
        let v = decay * (v0 * c - ((a * v0 + 3.8 * x0) / beta) * s)
        return (x, v)
    }
}

// MARK: - Canonical launch to restored pose convergence (450-700 ms)

public struct SimplexRestoreBlend: Equatable, Sendable {
    public var startTime: Double
    public var duration: Double
    public var canonicalAngles: [Float]
    public var canonicalDimension: Float
    public var canonicalStrokePhase: [Float]
    public var restoredAngles: [Float]
    public var restoredDimension: Float
    public var restoredStrokePhase: [Float]

    public init(canonical: SimplexSnapshot, restored: SimplexSnapshot, startTime: Double, duration: Double = 0.6) {
        self.startTime = startTime
        self.duration = min(0.7, max(0.45, duration))
        self.canonicalAngles = canonical.angles
        self.canonicalDimension = canonical.dimension
        self.canonicalStrokePhase = canonical.strokePhase
        self.restoredAngles = restored.angles
        self.restoredDimension = restored.dimension
        self.restoredStrokePhase = restored.strokePhase
    }

    public static func smootherstep(_ x: Double) -> Double {
        let c = min(1, max(0, x))
        return c * c * c * (c * (c * 6 - 15) + 10)
    }

    public static func wrap(_ delta: Float) -> Float {
        var d = delta.truncatingRemainder(dividingBy: 2 * Float.pi)
        if d > Float.pi { d -= 2 * Float.pi }
        if d < -Float.pi { d += 2 * Float.pi }
        return d
    }

    public func fraction(at time: Double) -> Float {
        guard duration > 0 else { return 1 }
        return Float(SimplexRestoreBlend.smootherstep((time - startTime) / duration))
    }

    public func visibleAngles(live: [Float], at time: Double) -> [Float] {
        let s = fraction(at: time)
        let fade = 1 - s
        guard fade > 0 else { return live }
        return (0..<6).map { i in
            live[i] + fade * SimplexRestoreBlend.wrap(canonicalAngles[i] - restoredAngles[i])
        }
    }

    public func visibleDimension(live: Float, at time: Double) -> Float {
        let s = fraction(at: time)
        return min(5, max(1, live + (1 - s) * (canonicalDimension - restoredDimension)))
    }

    public func visibleStrokePhase(live: [Float], at time: Double) -> [Float] {
        let s = fraction(at: time)
        let fade = 1 - s
        guard fade > 0 else { return live }
        return (0..<6).map { i in
            live[i] + fade * SimplexRestoreBlend.wrap(canonicalStrokePhase[i] - restoredStrokePhase[i])
        }
    }
}

// MARK: - Thread-safe mailbox between Exact's main thread and the render thread

public struct SimplexViewProps: Equatable, Sendable {
    public var phase: String
    public var mode: String
    public var impulse: Int
    public var reduceMotion: Bool
    /// `hidden` is `"1"` while a full-screen sign-in or gate sheet covers the bar; the native overlay hides.
    public var hidden: Bool

    public init(phase: String = "loading", mode: String = "loading", impulse: Int = 0,
                reduceMotion: Bool = false, hidden: Bool = false) {
        self.phase = phase
        self.mode = mode
        self.impulse = impulse
        self.reduceMotion = reduceMotion
        self.hidden = hidden
    }
}

public struct SimplexAnchorGeometry: Equatable, Sendable {
    public var rect: CGRect
    public var scale: CGFloat
    public var visible: Bool
    public var generation: UInt64

    public init(rect: CGRect = .zero, scale: CGFloat = 2, visible: Bool = false, generation: UInt64 = 0) {
        self.rect = rect
        self.scale = scale
        self.visible = visible
        self.generation = generation
    }
}

public struct SimplexMailboxSnapshot: Equatable, Sendable {
    public var geometry: SimplexAnchorGeometry
    public var props: SimplexViewProps
    public var surfaceSize: CGSize
    public var surfaceScale: CGFloat
    public var saveRequests: UInt64
    public var pauseRequested: Bool
    public var resumeRequests: UInt64
}

public final class SimplexMailbox: @unchecked Sendable {
    private let lock = NSLock()
    private var geometry = SimplexAnchorGeometry()
    private var props = SimplexViewProps()
    private var surfaceSize = CGSize.zero
    private var surfaceScale: CGFloat = 2
    private var saveRequests: UInt64 = 0
    private var pauseRequested = false
    private var resumeRequests: UInt64 = 0

    public init() {}

    public func publishGeometry(rect: CGRect, scale: CGFloat, visible: Bool) {
        lock.lock()
        defer { lock.unlock() }
        // Exact subpixel tracking of bar-mark's screen rect: never round the anchor geometry.
        let next = rect
        let changed = next != geometry.rect || scale != geometry.scale || visible != geometry.visible
        if changed {
            geometry = SimplexAnchorGeometry(rect: next, scale: max(1, scale), visible: visible, generation: geometry.generation &+ 1)
        }
    }

    public func publishSurface(size: CGSize, scale: CGFloat) {
        lock.lock()
        defer { lock.unlock() }
        surfaceSize = size
        surfaceScale = max(1, scale)
    }

    public func publishProps(_ newProps: SimplexViewProps) {
        lock.lock()
        defer { lock.unlock() }
        props = newProps
    }

    public func publishPhase(_ phase: String) {
        lock.lock()
        defer { lock.unlock() }
        props.phase = phase
    }

    public func requestSave() {
        lock.lock(); defer { lock.unlock() }
        saveRequests &+= 1
    }

    public func requestPauseAfterSave() {
        lock.lock(); defer { lock.unlock() }
        saveRequests &+= 1
        pauseRequested = true
    }

    public func requestResume() {
        lock.lock(); defer { lock.unlock() }
        pauseRequested = false
        resumeRequests &+= 1
    }

    public func snapshot() -> SimplexMailboxSnapshot {
        lock.lock()
        defer { lock.unlock() }
        return SimplexMailboxSnapshot(geometry: geometry, props: props, surfaceSize: surfaceSize,
                                      surfaceScale: surfaceScale, saveRequests: saveRequests,
                                      pauseRequested: pauseRequested, resumeRequests: resumeRequests)
    }
}
