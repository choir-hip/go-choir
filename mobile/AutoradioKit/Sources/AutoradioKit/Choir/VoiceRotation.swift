import Foundation

// Natural multi-voice rotation for the native radio, mirroring the shared
// voice-choice.ts pickSegmentVoice/deck-web.ts semantics on iOS: explicit pin
// wins, otherwise rotate through the available cast, remember one voice per
// item id for stable replay, never repeat the last voice when another is
// available, and never change a segment's voice mid-segment.
public final class VoiceRotation: @unchecked Sendable {
    public static let shared = VoiceRotation()
    public static let compactCast = ["heart", "miles", "maeve", "hadley"]
    public static let fullCast = ["heart", "miles", "maeve", "hadley", "edwin", "wren", "trevor", "bryony", "everly", "hugh"]
    /// Voices whose files are on this phone. Updated when the app registers its voice stages.
    public var availableCast: [String] = VoiceRotation.compactCast
    private let lock = NSLock()
    private var castIndex = 0
    private var lastVoice = ""
    private var itemVoices: [String: String] = [:]
    private var itemOrder: [String] = []
    private let maxItems = 256

    public init() {}
    public func reset() {
        lock.lock(); defer { lock.unlock() }
        castIndex = 0; lastVoice = ""; itemVoices.removeAll(); itemOrder.removeAll()
    }
    public var lastSpoken: String { lock.lock(); defer { lock.unlock() }; return lastVoice }

    private func concrete(_ raw: String) -> String? {
        let v = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return VoiceRotation.fullCast.contains(v) ? v : nil
    }

    /// The stage setting for one speech segment. Non-Mesm settings (an opted-in CoreML voice) are left unchanged.
    public func setting(for itemID: String, segment: String, preference: StageSetting) -> StageSetting {
        let raw = (preference.params["voice"].flatMap { value -> String? in
            if case .string(let s) = value { return s }
            return nil
        }) ?? ""
        // An explicit pin always wins; the rotation map is not consulted.
        if preference.id == "mesm", let pin = concrete(raw) {
            return StageSetting(id: "mesm", params: ["voice": .string(pin)])
        }
        if preference.id != "mesm" && preference.id != "tiny-voca" && !preference.id.isEmpty {
            return preference
        }
        lock.lock(); defer { lock.unlock() }
        let available = availableCast.isEmpty ? VoiceRotation.compactCast : availableCast
        let cast = VoiceRotation.compactCast.filter { available.contains($0) }
        let use = cast.isEmpty ? [VoiceRotation.compactCast[0]] : cast
        // Stable replay: the same item id keeps the voice it first spoke in while it is on the phone.
        if !itemID.isEmpty, let mapped = itemVoices[itemID], use.contains(mapped) {
            lastVoice = mapped
            return StageSetting(id: "mesm", params: ["voice": .string(mapped)])
        }
        let n = use.count
        var index = ((castIndex % n) + n) % n
        var chosen: String?
        if !lastVoice.isEmpty && n > 1 {
            for _ in 0..<n {
                let id = use[index]
                if id != lastVoice { chosen = id; break }
                index = (index + 1) % n
            }
        }
        if chosen == nil {
            for _ in 0..<n {
                if use.contains(use[index]) { chosen = use[index]; break }
                index = (index + 1) % n
            }
        }
        let voice = chosen ?? use[0]
        castIndex = (index + 1) % n
        lastVoice = voice
        if !itemID.isEmpty {
            if itemVoices[itemID] == nil { itemOrder.append(itemID) }
            itemVoices[itemID] = voice
            while itemOrder.count > maxItems {
                let old = itemOrder.removeFirst()
                itemVoices.removeValue(forKey: old)
            }
        }
        return StageSetting(id: "mesm", params: ["voice": .string(voice)])
    }
}
