// Native voice and background audio boundary for iOS/iPadOS.
// Only native Apple code can own AVAudioSession(.playback), AVPlayer,
// AVSpeechSynthesizer, MPNowPlayingInfoCenter and MPRemoteCommandCenter so
// Autoradio continues across story boundaries while backgrounded or locked
// and honors lock-screen/Control Center/headset transport controls.
// All editorial selection, queue order, Paper/Reader state and UI stay in Exact.
import AVFoundation
import ExactAppModules
import ExactModules
import Foundation
import MediaPlayer

final class AutoradioDeckModule: ExactModule {
  private let deck = DeckController()

  func deckPlay(
    context: CallContext, args: LocalAutoradioDeck_DeckPlayArgs
  ) async throws -> DeckSnapshot {
    deck.play(item: args.item, queue: args.queue, rate: args.rate, ticket: args.ticket)
  }

  func deckSyncQueue(
    context: CallContext, args: LocalAutoradioDeck_DeckSyncQueueArgs
  ) async throws -> DeckSnapshot {
    deck.syncQueue(args.queue)
  }

  func deckAct(
    context: CallContext, args: LocalAutoradioDeck_DeckActArgs
  ) async throws -> DeckSnapshot {
    deck.act(op: args.op, value: args.value)
  }

  func deckWipe(
    context: CallContext, args: LocalAutoradioDeck_DeckWipeArgs
  ) async throws -> DeckSnapshot {
    deck.wipe()
  }

  func deckObserve(context: CallContext) -> AsyncStream<DeckSnapshot> {
    deck.observe()
  }

  override func destroy() {
    deck.close()
  }
}

// Create non-MainActor notification/player observers outside @MainActor to avoid
// Swift 6 main-actor isolation traps when AVFoundation delivers callbacks off-main.
private func makePeriodicTimeObserver(
  player: AVPlayer,
  onTick: @escaping @Sendable () -> Void
) -> Any {
  let interval = CMTime(seconds: 0.5, preferredTimescale: 600)
  return player.addPeriodicTimeObserver(forInterval: interval, queue: .main) { _ in
    onTick()
  }
}

private func observeNotification(
  name: Notification.Name,
  object: AnyObject? = nil,
  handler: @escaping @Sendable (Notification) -> Void
) -> NSObjectProtocol {
  NotificationCenter.default.addObserver(forName: name, object: object, queue: .main) { note in
    handler(note)
  }
}

private struct ReadySpeech {
  let id: String
  let text: String
  let voice: String
  let url: URL
}

@MainActor
private final class DeckController {
  private var state = "idle"
  private var current: DeckItem?
  private var upcoming: [DeckItem] = []
  private var elapsed = 0.0
  private var duration = 0.0
  private var rate = 1.0
  private var seq = 0.0
  private var ticket = 0.0
  private var endedIds: [String] = []
  private var error = ""

  private var generation: UInt64 = 0
  private var userPaused = true
  private var interrupted = false
  private var sessionConfigured = false
  private var commandsInstalled = false
  private var commandTargets: [(MPRemoteCommand, Any)] = []
  private var sessionObservers: [NSObjectProtocol] = []

  private var player: AVPlayer?
  private var itemObservers: [NSObjectProtocol] = []
  private var timeObserver: Any?
  private var statusObserver: NSKeyValueObservation?
  private var currentFile: URL?

  private var activeWriter: SpeechWriter?
  private var activeSynthesizer: AVSpeechSynthesizer?
  private var prefetchWriter: SpeechWriter?
  private var prefetchSynthesizer: AVSpeechSynthesizer?
  private var prefetchTargetId: String?
  private var prefetched: ReadySpeech?

  private var subscribers: [UUID: AsyncStream<DeckSnapshot>.Continuation] = [:]

  func observe() -> AsyncStream<DeckSnapshot> {
    let id = UUID()
    return AsyncStream(bufferingPolicy: .bufferingNewest(1)) { continuation in
      self.subscribers[id] = continuation
      continuation.yield(self.snapshot())
      continuation.onTermination = { [weak self] _ in
        Task { @MainActor in
          self?.subscribers[id] = nil
        }
      }
    }
  }

  func play(item: DeckItem, queue: [DeckItem], rate: Double, ticket: Double) -> DeckSnapshot {
    self.rate = clampRate(rate)
    self.ticket = ticket
    self.upcoming = queue
    self.endedIds = []
    self.userPaused = false
    self.interrupted = false
    startItem(item, preserveEnded: false)
    return snapshot()
  }

  func syncQueue(_ queue: [DeckItem]) -> DeckSnapshot {
    upcoming = queue
    let firstId = upcoming.first?.id
    if let ready = prefetched, ready.id != firstId {
      discardPrefetch()
    } else if prefetchWriter != nil && prefetchTargetId != firstId {
      discardPrefetch()
    }
    if state == "playing" {
      maybePrefetchNext()
    }
    updateRemoteCommands()
    return snapshot()
  }

  func act(op: String, value: Double) -> DeckSnapshot {
    switch op {
    case "pause":
      pauseByUser()
    case "resume":
      resumeByUser()
    case "seek":
      seek(to: value)
    case "rate":
      setRate(value)
    case "next":
      advanceToNext(recordCurrentEnded: state == "playing" || elapsed > 0.25)
    case "finish":
      finishCurrent()
    case "stop":
      stopAll()
    default:
      break
    }
    return snapshot()
  }

  func wipe() -> DeckSnapshot {
    stopAll()
    return snapshot()
  }

  func close() {
    stopAll()
    removeRemoteCommands()
    for token in sessionObservers {
      NotificationCenter.default.removeObserver(token)
    }
    sessionObservers.removeAll()
    for continuation in subscribers.values {
      continuation.finish()
    }
    subscribers.removeAll()
    cleanupDirectory()
  }

  private func snapshot() -> DeckSnapshot {
    DeckSnapshot(
      state: state,
      itemId: current?.id ?? "",
      elapsed: elapsed,
      duration: duration,
      rate: rate,
      seq: seq,
      ticket: ticket,
      endedIds: endedIds,
      error: error
    )
  }

  private func emit() {
    seq += 1
    let snap = snapshot()
    for continuation in subscribers.values {
      continuation.yield(snap)
    }
    updateNowPlaying()
    updateRemoteCommands()
  }

  private func clampRate(_ v: Double) -> Double {
    guard v.isFinite, v > 0 else { return 1.0 }
    return min(3.0, max(0.5, v))
  }

  private func ensureSession() {
    #if os(iOS)
      let session = AVAudioSession.sharedInstance()
      do {
        if !sessionConfigured {
          try session.setCategory(.playback, mode: .spokenAudio, options: [])
          installSessionObservers()
          sessionConfigured = true
        }
        try session.setActive(true)
      } catch {
        // Keep going so foreground playback can still surface concrete errors if audio fails.
      }
    #endif
    installRemoteCommands()
  }

  private func installSessionObservers() {
    #if os(iOS)
      guard sessionObservers.isEmpty else { return }
      let interrupt = observeNotification(name: AVAudioSession.interruptionNotification) {
        [weak self] note in
        let rawType = note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt
        let rawOptions = note.userInfo?[AVAudioSessionInterruptionOptionKey] as? UInt ?? 0
        Task { @MainActor in
          self?.handleInterruption(rawType: rawType, rawOptions: rawOptions)
        }
      }
      let route = observeNotification(name: AVAudioSession.routeChangeNotification) {
        [weak self] note in
        let rawReason = note.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt
        Task { @MainActor in
          self?.handleRouteChange(rawReason: rawReason)
        }
      }
      sessionObservers = [interrupt, route]
    #endif
  }

  #if os(iOS)
    private func handleInterruption(rawType: UInt?, rawOptions: UInt) {
      guard let rawType, let type = AVAudioSession.InterruptionType(rawValue: rawType) else {
        return
      }
      switch type {
      case .began:
        if state == "playing" || state == "starting" {
          interrupted = true
          player?.pause()
          state = "paused"
          emit()
        }
      case .ended:
        let options = AVAudioSession.InterruptionOptions(rawValue: rawOptions)
        let shouldResume = interrupted && !userPaused && options.contains(.shouldResume)
        interrupted = false
        if shouldResume && player != nil {
          resumeByUser()
        }
      @unknown default:
        break
      }
    }

    private func handleRouteChange(rawReason: UInt?) {
      guard let rawReason,
        let reason = AVAudioSession.RouteChangeReason(rawValue: rawReason),
        reason == .oldDeviceUnavailable
      else { return }
      if state == "playing" || state == "starting" {
        pauseByUser()
      }
    }
  #endif

  private func installRemoteCommands() {
    guard !commandsInstalled else { return }
    commandsInstalled = true
    let center = MPRemoteCommandCenter.shared()

    let playTarget = center.playCommand.addTarget { [weak self] _ in
      Task { @MainActor in self?.resumeByUser() }
      return .success
    }
    let pauseTarget = center.pauseCommand.addTarget { [weak self] _ in
      Task { @MainActor in self?.pauseByUser() }
      return .success
    }
    let toggleTarget = center.togglePlayPauseCommand.addTarget { [weak self] _ in
      Task { @MainActor in
        guard let self else { return }
        if self.state == "playing" || self.state == "starting" {
          self.pauseByUser()
        } else {
          self.resumeByUser()
        }
      }
      return .success
    }
    let nextTarget = center.nextTrackCommand.addTarget { [weak self] _ in
      Task { @MainActor in
        self?.advanceToNext(recordCurrentEnded: true)
      }
      return .success
    }
    let stopTarget = center.stopCommand.addTarget { [weak self] _ in
      Task { @MainActor in self?.stopAll() }
      return .success
    }
    let seekTarget = center.changePlaybackPositionCommand.addTarget { [weak self] event in
      guard let posEvent = event as? MPChangePlaybackPositionCommandEvent else {
        return .commandFailed
      }
      let target = posEvent.positionTime
      Task { @MainActor in self?.seek(to: target) }
      return .success
    }
    commandTargets = [
      (center.playCommand, playTarget),
      (center.pauseCommand, pauseTarget),
      (center.togglePlayPauseCommand, toggleTarget),
      (center.nextTrackCommand, nextTarget),
      (center.stopCommand, stopTarget),
      (center.changePlaybackPositionCommand, seekTarget),
    ]
    center.previousTrackCommand.isEnabled = false
    updateRemoteCommands()
  }

  private func updateRemoteCommands() {
    guard commandsInstalled else { return }
    let center = MPRemoteCommandCenter.shared()
    let active = current != nil && state != "idle"
    center.playCommand.isEnabled = active
    center.pauseCommand.isEnabled = active
    center.togglePlayPauseCommand.isEnabled = active
    center.nextTrackCommand.isEnabled = active && !upcoming.isEmpty
    center.stopCommand.isEnabled = active
    center.changePlaybackPositionCommand.isEnabled = active && duration > 0
  }

  private func removeRemoteCommands() {
    guard commandsInstalled else { return }
    for (command, target) in commandTargets {
      command.removeTarget(target)
      command.isEnabled = false
    }
    commandTargets.removeAll()
    commandsInstalled = false
    MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
  }

  private func updateNowPlaying() {
    guard let item = current, state != "idle" else {
      MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
      return
    }
    var info: [String: Any] = [
      MPMediaItemPropertyTitle: item.title,
      MPMediaItemPropertyArtist: item.artist.isEmpty ? "Autoradio" : item.artist,
      MPMediaItemPropertyAlbumTitle: "Choir",
      MPNowPlayingInfoPropertyElapsedPlaybackTime: elapsed,
      MPNowPlayingInfoPropertyPlaybackRate: state == "playing" ? rate : 0.0,
    ]
    if duration > 0 {
      info[MPMediaItemPropertyPlaybackDuration] = duration
    }
    MPNowPlayingInfoCenter.default().nowPlayingInfo = info
  }

  private func startItem(_ item: DeckItem, preserveEnded: Bool) {
    generation &+= 1
    let gen = generation
    teardownPlayerOnly()
    cancelActiveSynthesis()
    if !preserveEnded {
      endedIds = []
    }
    current = item
    elapsed = max(0, item.start)
    duration = item.end > item.start ? (item.end - item.start) : 0
    error = ""
    state = "starting"
    ensureSession()
    emit()

    if item.kind == "audio" {
      guard let url = URL(string: item.url),
        let scheme = url.scheme?.lowercased(),
        scheme == "https"
      else {
        failCurrent(gen: gen, message: "Audio is unavailable for this story.")
        return
      }
      loadAndPlay(url: url, localFile: nil, start: max(0, item.start), gen: gen)
      return
    }

    let spoken = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !spoken.isEmpty else {
      failCurrent(gen: gen, message: "No spoken summary is available for this story.")
      return
    }

    if let ready = prefetched,
      ready.id == item.id,
      ready.text == spoken,
      ready.voice == item.voice,
      FileManager.default.fileExists(atPath: ready.url.path)
    {
      prefetched = nil
      loadAndPlay(url: ready.url, localFile: ready.url, start: max(0, item.start), gen: gen)
      return
    }

    synthesize(text: spoken, voice: item.voice, isPrefetch: false) { [weak self] url in
      guard let self, self.generation == gen else {
        if let url { try? FileManager.default.removeItem(at: url) }
        return
      }
      guard let url else {
        self.failCurrent(gen: gen, message: "Voice synthesis produced no audio.")
        return
      }
      self.loadAndPlay(url: url, localFile: url, start: max(0, item.start), gen: gen)
    }
  }

  private func loadAndPlay(url: URL, localFile: URL?, start: Double, gen: UInt64) {
    guard generation == gen else {
      if let localFile { try? FileManager.default.removeItem(at: localFile) }
      return
    }
    teardownPlayerOnly()
    currentFile = localFile
    let item = AVPlayerItem(url: url)
    let player = AVPlayer(playerItem: item)
    player.automaticallyWaitsToMinimizeStalling = true
    player.actionAtItemEnd = .pause
    self.player = player

    let endObs = observeNotification(name: .AVPlayerItemDidPlayToEndTime, object: item) {
      [weak self] _ in
      Task { @MainActor in self?.handleItemEnded(gen: gen) }
    }
    let failObs = observeNotification(name: .AVPlayerItemFailedToPlayToEndTime, object: item) {
      [weak self] _ in
      Task { @MainActor in
        self?.failCurrent(gen: gen, message: "Audio playback failed.")
      }
    }
    itemObservers = [endObs, failObs]

    statusObserver = item.observe(\.status, options: [.initial, .new]) { [weak self] observed, _ in
      let status = observed.status
      let seconds = observed.duration.seconds
      Task { @MainActor in
        guard let self, self.generation == gen else { return }
        if status == .failed {
          self.failCurrent(gen: gen, message: "Audio is unavailable for this story.")
        } else if status == .readyToPlay {
          if seconds.isFinite && seconds > 0 {
            self.duration = seconds
            self.emit()
          }
        }
      }
    }

    timeObserver = makePeriodicTimeObserver(player: player) { [weak self] in
      Task { @MainActor in
        guard let self, self.generation == gen, let p = self.player else { return }
        let sec = p.currentTime().seconds
        if sec.isFinite && sec >= 0 {
          self.elapsed = sec
        }
        if let dur = p.currentItem?.duration.seconds, dur.isFinite && dur > 0 {
          self.duration = dur
        }
        if self.state == "playing" {
          self.emit()
        }
      }
    }

    if start > 0 {
      let target = CMTime(seconds: start, preferredTimescale: 600)
      player.seek(to: target, toleranceBefore: .zero, toleranceAfter: .zero) { [weak self] _ in
        Task { @MainActor in self?.beginPlayback(gen: gen) }
      }
    } else {
      beginPlayback(gen: gen)
    }
  }

  private func beginPlayback(gen: UInt64) {
    guard generation == gen, let p = player else { return }
    if userPaused || interrupted {
      p.pause()
      state = "paused"
      emit()
    } else {
      ensureSession()
      p.rate = Float(rate)
      state = "playing"
      emit()
      maybePrefetchNext()
    }
  }

  private func handleItemEnded(gen: UInt64) {
    guard generation == gen, !userPaused else { return }
    if let finished = current {
      appendEnded(finished.id)
    }
    if !upcoming.isEmpty {
      let next = upcoming.removeFirst()
      startItem(next, preserveEnded: true)
    } else {
      teardownPlayerOnly()
      deactivateSession()
      state = "finished"
      if duration > 0 { elapsed = duration }
      emit()
    }
  }

  private func finishCurrent() {
    generation &+= 1
    userPaused = true
    interrupted = false
    teardownPlayerOnly()
    cancelActiveSynthesis()
    discardPrefetch()
    deactivateSession()
    state = "finished"
    if duration > 0 { elapsed = duration }
    emit()
  }

  private func advanceToNext(recordCurrentEnded: Bool) {
    guard !upcoming.isEmpty else {
      if let finished = current, recordCurrentEnded {
        appendEnded(finished.id)
      }
      teardownPlayerOnly()
      cancelActiveSynthesis()
      deactivateSession()
      userPaused = true
      state = "finished"
      if duration > 0 { elapsed = duration }
      emit()
      return
    }
    if let finished = current, recordCurrentEnded {
      appendEnded(finished.id)
    }
    userPaused = false
    interrupted = false
    let next = upcoming.removeFirst()
    startItem(next, preserveEnded: true)
  }

  private func appendEnded(_ id: String) {
    guard !id.isEmpty else { return }
    endedIds.removeAll { $0 == id }
    endedIds.insert(id, at: 0)
    if endedIds.count > 32 {
      endedIds.removeLast(endedIds.count - 32)
    }
  }

  private func pauseByUser() {
    userPaused = true
    interrupted = false
    player?.pause()
    if current != nil && state != "idle" && state != "finished" && state != "failed" {
      state = "paused"
      emit()
    }
  }

  private func resumeByUser() {
    guard let item = current else { return }
    userPaused = false
    interrupted = false
    if let player, state == "paused" {
      ensureSession()
      player.rate = Float(rate)
      state = "playing"
      emit()
      maybePrefetchNext()
    } else if state == "finished" || state == "failed" || player == nil {
      startItem(item, preserveEnded: true)
    }
  }

  private func seek(to seconds: Double) {
    guard let player, seconds.isFinite else { return }
    let maxTime = duration > 1 ? duration - 0.25 : max(0, seconds)
    let clamped = min(max(0, seconds), maxTime)
    let target = CMTime(seconds: clamped, preferredTimescale: 600)
    elapsed = clamped
    player.seek(to: target, toleranceBefore: .zero, toleranceAfter: .zero) { [weak self] _ in
      Task { @MainActor in self?.emit() }
    }
    emit()
  }

  private func setRate(_ nextRate: Double) {
    rate = clampRate(nextRate)
    if let player, state == "playing" {
      player.rate = Float(rate)
    }
    emit()
  }

  private func deactivateSession() {
    #if os(iOS)
      if sessionConfigured {
        try? AVAudioSession.sharedInstance().setActive(
          false, options: .notifyOthersOnDeactivation)
      }
    #endif
  }

  private func stopAll() {
    generation &+= 1
    userPaused = true
    interrupted = false
    teardownPlayerOnly()
    cancelActiveSynthesis()
    discardPrefetch()
    current = nil
    upcoming = []
    endedIds = []
    elapsed = 0
    duration = 0
    error = ""
    state = "idle"
    deactivateSession()
    emit()
  }

  private func failCurrent(gen: UInt64, message: String) {
    guard generation == gen else { return }
    teardownPlayerOnly()
    cancelActiveSynthesis()
    deactivateSession()
    state = "failed"
    error = message
    emit()
  }

  private func teardownPlayerOnly() {
    statusObserver?.invalidate()
    statusObserver = nil
    if let obs = timeObserver, let p = player {
      p.removeTimeObserver(obs)
    }
    timeObserver = nil
    for token in itemObservers {
      NotificationCenter.default.removeObserver(token)
    }
    itemObservers.removeAll()
    player?.pause()
    player?.replaceCurrentItem(with: nil)
    player = nil
    if let old = currentFile {
      try? FileManager.default.removeItem(at: old)
      currentFile = nil
    }
  }

  private func cancelActiveSynthesis() {
    activeSynthesizer?.delegate = nil
    activeSynthesizer?.stopSpeaking(at: .immediate)
    activeSynthesizer = nil
    activeWriter?.discard()
    activeWriter = nil
  }

  private func discardPrefetch() {
    prefetchSynthesizer?.delegate = nil
    prefetchSynthesizer?.stopSpeaking(at: .immediate)
    prefetchSynthesizer = nil
    prefetchWriter?.discard()
    prefetchWriter = nil
    prefetchTargetId = nil
    if let ready = prefetched {
      try? FileManager.default.removeItem(at: ready.url)
      prefetched = nil
    }
  }

  private func maybePrefetchNext() {
    guard let next = upcoming.first, next.kind != "audio" else { return }
    let spoken = next.text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !spoken.isEmpty else { return }
    if let ready = prefetched, ready.id == next.id, ready.text == spoken, ready.voice == next.voice {
      return
    }
    if prefetchWriter != nil && prefetchTargetId == next.id { return }
    discardPrefetch()
    let targetId = next.id
    let targetVoice = next.voice
    prefetchTargetId = targetId
    synthesize(text: spoken, voice: targetVoice, isPrefetch: true) { [weak self] url in
      guard let self else {
        if let url { try? FileManager.default.removeItem(at: url) }
        return
      }
      self.prefetchTargetId = nil
      guard let url else { return }
      guard self.upcoming.first?.id == targetId else {
        try? FileManager.default.removeItem(at: url)
        if self.state == "playing" {
          self.maybePrefetchNext()
        }
        return
      }
      self.prefetched = ReadySpeech(id: targetId, text: spoken, voice: targetVoice, url: url)
    }
  }

  private func synthesize(
    text: String,
    voice: String,
    isPrefetch: Bool,
    completion: @escaping @MainActor @Sendable (URL?) -> Void
  ) {
    do {
      let writer = try SpeechWriter { [weak self] finishedWriter, url in
        guard let self else {
          if let url { try? FileManager.default.removeItem(at: url) }
          return
        }
        if isPrefetch {
          guard self.prefetchWriter === finishedWriter else {
            if let url { try? FileManager.default.removeItem(at: url) }
            return
          }
          self.prefetchWriter = nil
          self.prefetchSynthesizer = nil
        } else {
          guard self.activeWriter === finishedWriter else {
            if let url { try? FileManager.default.removeItem(at: url) }
            return
          }
          self.activeWriter = nil
          self.activeSynthesizer = nil
        }
        completion(url)
      }
      if isPrefetch {
        prefetchWriter = writer
      } else {
        activeWriter = writer
      }
      DispatchQueue.global(qos: .userInitiated).async { [weak self] in
        let selected =
          AVSpeechSynthesisVoice(language: "en-US")
          ?? AVSpeechSynthesisVoice(language: Locale.current.identifier)
          ?? AVSpeechSynthesisVoice.speechVoices().first
        DispatchQueue.main.async { [weak self] in
          guard let self else { return }
          let stillActive = isPrefetch ? (self.prefetchWriter === writer) : (self.activeWriter === writer)
          guard stillActive else { return }
          guard let selected else {
            writer.discard()
            if isPrefetch {
              self.prefetchWriter = nil
            } else {
              self.activeWriter = nil
            }
            completion(nil)
            return
          }
          let utterance = AVSpeechUtterance(string: text)
          utterance.voice = selected
          let synth = AVSpeechSynthesizer()
          if isPrefetch {
            self.prefetchSynthesizer = synth
          } else {
            self.activeSynthesizer = synth
          }
          synth.delegate = writer
          synth.write(utterance) { buffer in
            writer.accept(buffer)
          }
        }
      }
    } catch {
      completion(nil)
    }
  }

  private func cleanupDirectory() {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("autoradio-deck")
    try? FileManager.default.removeItem(at: dir)
  }
}

private final class SpeechWriter: NSObject, AVSpeechSynthesizerDelegate, @unchecked Sendable {
  private let url: URL
  private let lock = NSLock()
  private var writer: AVAudioFile?
  private var closed = false
  private let complete: @MainActor @Sendable (SpeechWriter, URL?) -> Void

  init(complete: @escaping @MainActor @Sendable (SpeechWriter, URL?) -> Void) throws {
    self.complete = complete
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("autoradio-deck")
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    self.url = dir.appendingPathComponent(UUID().uuidString + ".caf")
  }

  func accept(_ buffer: AVAudioBuffer) {
    lock.lock()
    defer { lock.unlock() }
    guard !closed else { return }
    guard let pcm = buffer as? AVAudioPCMBuffer else {
      seal(success: false)
      return
    }
    guard pcm.frameLength > 0 else { return }
    do {
      if writer == nil {
        writer = try AVAudioFile(
          forWriting: url,
          settings: pcm.format.settings,
          commonFormat: pcm.format.commonFormat,
          interleaved: pcm.format.isInterleaved)
      }
      try writer?.write(from: pcm)
    } catch {
      seal(success: false)
    }
  }

  private func seal(success: Bool) {
    guard !closed else { return }
    closed = true
    let ok = success && (writer?.length ?? 0) > 0
    writer = nil
    if !ok {
      try? FileManager.default.removeItem(at: url)
    }
    let out: URL? = ok ? url : nil
    DispatchQueue.main.async {
      self.complete(self, out)
    }
  }

  func speechSynthesizer(_ sender: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
    lock.lock()
    defer { lock.unlock() }
    seal(success: true)
  }

  func speechSynthesizer(_ sender: AVSpeechSynthesizer, didCancel utterance: AVSpeechUtterance) {
    lock.lock()
    defer { lock.unlock() }
    seal(success: false)
  }

  func discard() {
    lock.lock()
    defer { lock.unlock() }
    closed = true
    writer = nil
    try? FileManager.default.removeItem(at: url)
  }
}
