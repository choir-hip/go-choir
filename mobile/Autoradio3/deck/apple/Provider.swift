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

  func deckSample(
    context: CallContext, args: LocalAutoradioDeck_DeckSampleArgs
  ) async throws -> DeckAck {
    deck.playSample(text: args.text, voice: args.voice, rate: args.rate)
    return DeckAck(ok: true)
  }

  func deckStopSample(
    context: CallContext, args: LocalAutoradioDeck_DeckStopSampleArgs
  ) async throws -> DeckAck {
    deck.stopSample()
    return DeckAck(ok: true)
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

private final class DemandCancelBox: @unchecked Sendable {
  private let lock = NSLock()
  private var cancelled = false
  func cancel() { lock.lock(); cancelled = true; lock.unlock() }
  var isCancelled: Bool { lock.lock(); defer { lock.unlock() }; return cancelled }
}

private struct ReadyMedia {
  let id: String
  let kind: String
  let key: String
  let voice: String
  let url: URL
  let chunkCount: Int
  let duration: Double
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
  private var isStreamingSpeech = false
  private var streamEngine: AVAudioEngine?
  private var streamPlayerNode: AVAudioPlayerNode?
  private var streamTimePitch: AVAudioUnitTimePitch?
  private var streamConfigObserver: NSObjectProtocol?
  private var streamTicker: Timer?
  private var streamScheduleGen: UInt64 = 0
  private var streamPlaybackOriginSec: Double = 0.0
  private var streamNeedsRescheduleOnResume = false
  private var streamSynthesisSleeping = false
  private var streamDemandWaiter: (id: UUID, cont: CheckedContinuation<Bool, Never>)?
  private var streamFiles: [URL] = []
  private var chunkDurations: [Double] = []
  private var currentChunkIndex = 0
  private var totalChunksExpected = 0
  private var estimatedTotalDuration = 0.0
  private var synthesisComplete = false
  private var waitingForNextChunk = false
  private var streamFinishedWhilePaused = false
  private var pendingSeekTarget: Double? = nil
  private var lastRemoteCommandState: (Bool, Bool, Bool)?

  private var activeWriter: SpeechWriter?
  private var activeSynthesizer: AVSpeechSynthesizer?
  private var activeTask: Task<Void, Never>?
  private var prefetchWriter: SpeechWriter?
  private var prefetchSynthesizer: AVSpeechSynthesizer?
  private var prefetchTask: Task<Void, Never>?
  private var prefetchTargetId: String?
  private var prefetchGeneration: UInt64 = 0
  private var prefetched: ReadyMedia?
  private var sampleTask: Task<Void, Never>?
  private var samplePlayer: AVAudioPlayer?
  private var sampleFile: URL?
  private var sampleGeneration: UInt64 = 0
  private lazy var clipLocator: ClipLocator = {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("autoradio-clips", isDirectory: true)
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    return ClipLocator(directory: dir)
  }()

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
    stopSample()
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
    let first = upcoming.first
    let firstId = first?.id
    let firstKey = first?.kind == "clip"
      ? (first?.clipRecord ?? "")
      : (first?.text.trimmingCharacters(in: .whitespacesAndNewlines) ?? "")
    if let ready = prefetched, ready.id != firstId || (ready.kind == "speech" && ready.key != firstKey) {
      discardPrefetch()
    } else if (prefetchWriter != nil || prefetchTask != nil) && prefetchTargetId != firstId {
      discardPrefetch()
    }
    if state == "playing" && (!isStreamingSpeech || (synthesisComplete && (duration - elapsed) <= prefetchLeadSeconds())) {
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
    clipLocator.wipe()
    return snapshot()
  }

  func close() {
    stopAll()
    clipLocator.wipe()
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
      let reset = observeNotification(name: AVAudioSession.mediaServicesWereResetNotification) {
        [weak self] _ in
        Task { @MainActor in
          self?.handleMediaServicesReset()
        }
      }
      sessionObservers = [interrupt, route, reset]
    #endif
  }

  #if os(iOS)
    private func handleInterruption(rawType: UInt?, rawOptions: UInt) {
      guard let rawType, let type = AVAudioSession.InterruptionType(rawValue: rawType) else {
        return
      }
      switch type {
      case .began:
        stopSample()
        if state == "playing" || state == "starting" {
          interrupted = true
          if isStreamingSpeech {
            streamPlayerNode?.pause()
            streamEngine?.pause()
            stopStreamTicker()
          } else {
            player?.pause()
          }
          state = "paused"
          emit()
        }
      case .ended:
        let options = AVAudioSession.InterruptionOptions(rawValue: rawOptions)
        let shouldResume = interrupted && !userPaused && options.contains(.shouldResume)
        interrupted = false
        if shouldResume && current != nil && state == "paused" {
          resumeByUser()
        } else if !shouldResume && state == "paused" {
          userPaused = true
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
      stopSample()
      if state == "playing" || state == "starting" {
        pauseByUser()
      }
    }

    private func handleMediaServicesReset() {
      sessionConfigured = false
      removeRemoteCommands()
      teardownStreamEngine()
      guard current != nil && state != "idle" && state != "finished" && state != "failed" else {
        return
      }
      if userPaused || interrupted {
        if isStreamingSpeech && !streamFiles.isEmpty {
          streamNeedsRescheduleOnResume = true
        }
        installRemoteCommands()
        emit()
        return
      }
      ensureSession()
      if isStreamingSpeech && pendingSeekTarget != nil {
        _ = ensureStreamEngine(gen: generation)
        waitingForNextChunk = true
        emit()
      } else if isStreamingSpeech && !streamFiles.isEmpty {
        seekIntoSynthesizedStream(target: elapsed, gen: generation)
      } else if let player, state == "playing" {
        player.rate = Float(rate)
        emit()
      } else {
        emit()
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
    let active = current != nil && state != "idle"
    let hasNext = active && !upcoming.isEmpty
    let canSeek = active && duration > 0
    let nextState = (active, hasNext, canSeek)
    if let prev = lastRemoteCommandState, prev == nextState { return }
    lastRemoteCommandState = nextState
    let center = MPRemoteCommandCenter.shared()
    center.playCommand.isEnabled = active
    center.pauseCommand.isEnabled = active
    center.togglePlayPauseCommand.isEnabled = active
    center.nextTrackCommand.isEnabled = hasNext
    center.stopCommand.isEnabled = active
    center.changePlaybackPositionCommand.isEnabled = canSeek
  }

  private func removeRemoteCommands() {
    guard commandsInstalled else { return }
    for (command, target) in commandTargets {
      command.removeTarget(target)
      command.isEnabled = false
    }
    commandTargets.removeAll()
    commandsInstalled = false
    lastRemoteCommandState = nil
    MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
    #if os(iOS)
      MPNowPlayingInfoCenter.default().playbackState = .stopped
    #endif
  }

  private func updateNowPlaying() {
    guard let item = current, state != "idle" else {
      MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
      #if os(iOS)
        MPNowPlayingInfoCenter.default().playbackState = .stopped
      #endif
      return
    }
    let activelyPlaying = state == "playing" || (state == "starting" && !userPaused && !interrupted)
    var info: [String: Any] = [
      MPMediaItemPropertyTitle: item.title,
      MPMediaItemPropertyArtist: item.artist.isEmpty ? "Autoradio" : item.artist,
      MPMediaItemPropertyAlbumTitle: "Choir",
      MPNowPlayingInfoPropertyElapsedPlaybackTime: elapsed,
      MPNowPlayingInfoPropertyPlaybackRate: activelyPlaying ? rate : 0.0,
    ]
    if duration > 0 {
      info[MPMediaItemPropertyPlaybackDuration] = duration
    }
    MPNowPlayingInfoCenter.default().nowPlayingInfo = info
    #if os(iOS)
      if activelyPlaying {
        MPNowPlayingInfoCenter.default().playbackState = .playing
      } else if state == "paused" {
        MPNowPlayingInfoCenter.default().playbackState = .paused
      } else {
        MPNowPlayingInfoCenter.default().playbackState = .stopped
      }
    #endif
  }

  private func startItem(_ item: DeckItem, preserveEnded: Bool) {
    stopSample()
    cancelInflightPrefetch()
    generation &+= 1
    let gen = generation
    let keepEngine = item.kind == "speech" && MesmDeckSynthesizer.shared.isAvailable()
    teardownPlayerOnly(keepStreamEngine: keepEngine)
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

    if item.kind == "clip" {
      guard let clip = PodcastClip.parse(record: item.clipRecord), clip.isRelocatable else {
        failCurrent(gen: gen, message: "No verifiable excerpt.")
        return
      }
      if let ready = prefetched,
        ready.id == item.id,
        ready.kind == "clip",
        ready.key == item.clipRecord,
        FileManager.default.fileExists(atPath: ready.url.path)
      {
        prefetched = nil
        loadAndPlay(url: ready.url, localFile: ready.url, start: 0, gen: gen)
        return
      }
      let locator = clipLocator
      activeTask = Task { [weak self] in
        let result = await locator.locate(clip)
        guard !Task.isCancelled else { return }
        await MainActor.run {
          guard let self, self.generation == gen else { return }
          self.activeTask = nil
          switch result {
          case .located(let located):
            if let owned = self.copyToOwnedFile(from: located.file) {
              self.loadAndPlay(url: owned, localFile: owned, start: 0, gen: gen)
            } else {
              self.failCurrent(gen: gen, message: "Could not load this excerpt.")
            }
          case .refused:
            self.failCurrent(gen: gen, message: "Could not verify this excerpt.")
          }
        }
      }
      return
    }

    let spoken = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !spoken.isEmpty else {
      failCurrent(gen: gen, message: "No spoken summary is available for this story.")
      return
    }

    if let ready = prefetched,
      ready.id == item.id,
      ready.kind == "speech",
      ready.key == spoken,
      ready.voice == item.voice,
      FileManager.default.fileExists(atPath: ready.url.path)
    {
      prefetched = nil
      if ready.chunkCount <= 1 || !MesmDeckSynthesizer.shared.isAvailable() {
        loadAndPlay(url: ready.url, localFile: ready.url, start: max(0, item.start), gen: gen)
        return
      }
      startStreamingSpeech(
        itemId: item.id,
        spoken: spoken,
        voice: item.voice,
        gen: gen,
        prefetchedChunk0: (ready.url, ready.duration, ready.chunkCount)
      )
      return
    }

    if MesmDeckSynthesizer.shared.isAvailable() {
      startStreamingSpeech(
        itemId: item.id,
        spoken: spoken,
        voice: item.voice,
        gen: gen,
        prefetchedChunk0: nil
      )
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

  private func cumulativeStreamPrefix(_ chunkIdx: Int) -> Double {
    guard chunkIdx > 0 else { return 0.0 }
    let limit = min(chunkIdx, chunkDurations.count)
    var sum = 0.0
    for i in 0..<limit { sum += chunkDurations[i] }
    return sum
  }

  private func updateStreamingDuration() {
    let known = chunkDurations.reduce(0, +)
    if synthesisComplete {
      duration = known
      return
    }
    let remainingChunks = max(0, totalChunksExpected - chunkDurations.count)
    if remainingChunks == 0 {
      duration = max(known, estimatedTotalDuration)
      return
    }
    let avgChunk = chunkDurations.isEmpty ? 6.0 : (known / Double(chunkDurations.count))
    let estRemaining = max(Double(remainingChunks) * avgChunk, estimatedTotalDuration - known)
    duration = known + max(0, estRemaining)
  }

  private static let streamFormat = AVAudioFormat(standardFormatWithSampleRate: 24_000, channels: 1)!
  private static let minSegmentsAhead = 2

  private func bufferHighWater() -> Double { 30.0 * max(1.0, rate) }
  private func bufferLowWater() -> Double { 16.0 * max(1.0, rate) }
  private func prefetchLeadSeconds() -> Double { 22.0 * max(1.0, rate) }

  private func streamNeedsMoreAudio() -> Bool {
    guard isStreamingSpeech else { return false }
    let synthesized = chunkDurations.reduce(0, +)
    let anchor = pendingSeekTarget ?? elapsed
    let ahead = synthesized - anchor
    let segmentsAhead = streamFiles.count - currentChunkIndex
    let highWater = bufferHighWater()
    let lowWater = bufferLowWater()
    if userPaused || interrupted {
      if pendingSeekTarget != nil {
        return ahead < 6.0
      }
      return streamFiles.isEmpty || segmentsAhead < 1 || ahead < 2.0
    }
    if waitingForNextChunk || pendingSeekTarget != nil {
      streamSynthesisSleeping = false
      return ahead < highWater || segmentsAhead < Self.minSegmentsAhead
    }
    if streamSynthesisSleeping {
      if ahead < lowWater || segmentsAhead < Self.minSegmentsAhead {
        streamSynthesisSleeping = false
        return true
      }
      return false
    }
    if ahead >= highWater && segmentsAhead >= Self.minSegmentsAhead {
      streamSynthesisSleeping = true
      return false
    }
    return true
  }

  private func wakeStreamDemand(matching waiterId: UUID? = nil, continueWork: Bool = true) {
    guard let waiter = streamDemandWaiter else { return }
    if let waiterId, waiter.id != waiterId { return }
    if continueWork && !streamNeedsMoreAudio() { return }
    streamDemandWaiter = nil
    waiter.cont.resume(returning: continueWork)
  }

  private func waitForStreamDemand(gen: UInt64) async -> Bool {
    while !Task.isCancelled {
      let immediate: Bool? = await MainActor.run { [weak self] () -> Bool? in
        guard let self, self.generation == gen, self.isStreamingSpeech else { return false }
        if self.streamNeedsMoreAudio() { return true }
        return nil
      }
      if let immediate { return immediate }
      let waiterId = UUID()
      let cancelBox = DemandCancelBox()
      let proceed = await withTaskCancellationHandler(operation: {
        await withCheckedContinuation { (cont: CheckedContinuation<Bool, Never>) in
          Task { @MainActor [weak self] in
            guard let self, self.generation == gen, self.isStreamingSpeech, !cancelBox.isCancelled else {
              cont.resume(returning: false)
              return
            }
            if self.streamNeedsMoreAudio() {
              cont.resume(returning: true)
              return
            }
            self.streamDemandWaiter?.cont.resume(returning: false)
            self.streamDemandWaiter = (waiterId, cont)
          }
        }
      }, onCancel: {
        cancelBox.cancel()
        Task { @MainActor [weak self] in
          self?.wakeStreamDemand(matching: waiterId, continueWork: false)
        }
      })
      if !proceed { return false }
    }
    return false
  }

  private func ensureStreamEngine(gen: UInt64) -> Bool {
    ensureSession()
    if let engine = streamEngine, streamPlayerNode != nil, let pitch = streamTimePitch {
      pitch.rate = Float(rate)
      if !engine.isRunning {
        do {
          engine.prepare()
          try engine.start()
        } catch {
          teardownStreamEngine()
        }
      }
      if let runningEngine = streamEngine, runningEngine.isRunning {
        return true
      }
    }
    teardownStreamEngine()
    let engine = AVAudioEngine()
    let node = AVAudioPlayerNode()
    let pitch = AVAudioUnitTimePitch()
    pitch.rate = Float(rate)
    pitch.pitch = 0
    engine.attach(node)
    engine.attach(pitch)
    engine.connect(node, to: pitch, format: Self.streamFormat)
    engine.connect(pitch, to: engine.mainMixerNode, format: Self.streamFormat)
    streamConfigObserver = observeNotification(name: .AVAudioEngineConfigurationChange, object: engine) {
      [weak self] _ in
      Task { @MainActor in
        self?.handleStreamEngineConfigChange()
      }
    }
    do {
      engine.prepare()
      try engine.start()
      guard engine.isRunning else {
        teardownStreamEngine()
        return false
      }
      streamEngine = engine
      streamPlayerNode = node
      streamTimePitch = pitch
      return true
    } catch {
      if let obs = streamConfigObserver {
        NotificationCenter.default.removeObserver(obs)
        streamConfigObserver = nil
      }
      return false
    }
  }

  private func teardownStreamEngine() {
    stopStreamTicker()
    streamScheduleGen &+= 1
    if let obs = streamConfigObserver {
      NotificationCenter.default.removeObserver(obs)
      streamConfigObserver = nil
    }
    streamPlayerNode?.stop()
    if let engine = streamEngine {
      if engine.isRunning { engine.stop() }
    }
    streamPlayerNode = nil
    streamTimePitch = nil
    streamEngine = nil
    streamNeedsRescheduleOnResume = false
  }

  private func handleStreamEngineConfigChange() {
    guard isStreamingSpeech else { return }
    let gen = generation
    let resumeAt = elapsed
    teardownStreamEngine()
    guard !streamFiles.isEmpty else { return }
    if userPaused || interrupted {
      streamNeedsRescheduleOnResume = true
      return
    }
    if pendingSeekTarget != nil {
      _ = ensureStreamEngine(gen: gen)
      waitingForNextChunk = true
      return
    }
    seekIntoSynthesizedStream(target: resumeAt, gen: gen)
  }

  private func startStreamTicker(gen: UInt64) {
    stopStreamTicker()
    streamTicker = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: true) { [weak self] _ in
      Task { @MainActor in
        guard let self, self.generation == gen, self.isStreamingSpeech, self.state == "playing" else {
          return
        }
        guard self.pendingSeekTarget == nil && !self.waitingForNextChunk else { return }
        if let node = self.streamPlayerNode,
          let nodeTime = node.lastRenderTime,
          let playerTime = node.playerTime(forNodeTime: nodeTime),
          playerTime.sampleRate > 0
        {
          let playedSec = max(0.0, Double(playerTime.sampleTime) / playerTime.sampleRate)
          let synthesized = self.chunkDurations.reduce(0, +)
          let upper = max(self.duration, synthesized)
          self.elapsed = min(upper, max(0.0, self.streamPlaybackOriginSec + playedSec))
        }
        self.wakeStreamDemand()
        if self.synthesisComplete && (self.duration - self.elapsed) <= self.prefetchLeadSeconds() {
          self.maybePrefetchNext()
        }
        self.emit()
      }
    }
  }

  private func stopStreamTicker() {
    streamTicker?.invalidate()
    streamTicker = nil
  }

  @discardableResult
  private func scheduleStreamSegment(
    url: URL,
    localIdx: Int,
    startOffsetSec: Double,
    gen: UInt64,
    schedGen: UInt64
  ) -> Bool {
    guard let node = streamPlayerNode else { return false }
    guard let file = try? AVAudioFile(forReading: url), file.length > 0 else { return false }
    let completion: @Sendable (AVAudioPlayerNodeCompletionCallbackType) -> Void = { [weak self] _ in
      Task { @MainActor in
        self?.handleStreamChunkEnded(gen: gen, schedGen: schedGen, finishedIdx: localIdx)
      }
    }
    if startOffsetSec > 0.001 {
      let sr = file.processingFormat.sampleRate > 0 ? file.processingFormat.sampleRate : 24_000.0
      let startFrame = AVAudioFramePosition(min(Double(file.length - 1), max(0.0, (startOffsetSec * sr).rounded())))
      let remaining = AVAudioFrameCount(max(1, file.length - startFrame))
      node.scheduleSegment(
        file,
        startingFrame: startFrame,
        frameCount: remaining,
        at: nil,
        completionCallbackType: .dataPlayedBack,
        completionHandler: completion
      )
    } else {
      node.scheduleFile(
        file,
        at: nil,
        completionCallbackType: .dataPlayedBack,
        completionHandler: completion
      )
    }
    return true
  }

  private func startStreamingSpeech(
    itemId: String,
    spoken: String,
    voice: String,
    gen: UInt64,
    prefetchedChunk0: (url: URL, duration: Double, chunkCount: Int)?
  ) {
    let sentences = MesmDeckSynthesizer.splitSentences(spoken)
    let estTotal = MesmDeckSynthesizer.estimateSpeechSeconds(spoken)
    isStreamingSpeech = true
    streamFiles = []
    chunkDurations = []
    currentChunkIndex = 0
    totalChunksExpected = max(1, prefetchedChunk0?.chunkCount ?? sentences.count)
    estimatedTotalDuration = estTotal
    duration = estTotal
    synthesisComplete = false
    waitingForNextChunk = false
    streamFinishedWhilePaused = false
    pendingSeekTarget = nil
    streamNeedsRescheduleOnResume = false
    streamSynthesisSleeping = false
    streamPlaybackOriginSec = 0.0

    // Keep AVAudioEngine warm & running immediately when playback is wanted so iOS
    // never drops background audio control during sentence 0 synthesis or story handoff.
    if !userPaused && !interrupted {
      _ = ensureStreamEngine(gen: gen)
    }

    let startSentence: Int
    if let pre = prefetchedChunk0 {
      startSentence = 1
      handleStreamChunk(
        gen: gen,
        chunkIndex: 0,
        totalChunks: max(pre.chunkCount, sentences.count),
        url: pre.url,
        chunkDuration: pre.duration
      )
    } else {
      startSentence = 0
      emit()
    }

    activeTask = Task { [weak self] in
      let weakSelf = self
      do {
        try await MesmDeckSynthesizer.shared.synthesizeStreaming(
          itemId: itemId,
          text: spoken,
          voice: voice,
          rate: 1.0,
          startSentence: startSentence,
          waitForDemand: { [weak controller = weakSelf] in
            guard let controller else { return false }
            return await controller.waitForStreamDemand(gen: gen)
          }
        ) { [weak controller = weakSelf] chunkIdx, total, file, seconds in
          Task { @MainActor in
            guard let controller else {
              try? FileManager.default.removeItem(at: file)
              return
            }
            controller.handleStreamChunk(
              gen: gen,
              chunkIndex: chunkIdx,
              totalChunks: total,
              url: file,
              chunkDuration: seconds
            )
          }
        }
        guard !Task.isCancelled else { return }
        await MainActor.run { [weak controller = weakSelf] in
          controller?.handleStreamSynthesisFinished(gen: gen)
        }
      } catch is CancellationError {
        return
      } catch {
        await MainActor.run { [weak controller = weakSelf] in
          controller?.handleStreamSynthesisError(gen: gen)
        }
      }
    }
  }

  private func seekIntoSynthesizedStream(target clamped: Double, gen: UInt64) {
    guard generation == gen, isStreamingSpeech, !chunkDurations.isEmpty else { return }
    var acc = 0.0
    var targetIdx = 0
    for (i, d) in chunkDurations.enumerated() {
      if clamped < acc + d || i == chunkDurations.count - 1 {
        targetIdx = i
        break
      }
      acc += d
    }
    let offset = max(0.0, clamped - acc)
    elapsed = clamped
    currentChunkIndex = targetIdx
    waitingForNextChunk = false
    streamNeedsRescheduleOnResume = false
    streamPlaybackOriginSec = clamped

    if userPaused || interrupted {
      streamScheduleGen &+= 1
      streamPlayerNode?.stop()
      streamEngine?.pause()
      stopStreamTicker()
      streamNeedsRescheduleOnResume = true
      state = "paused"
      wakeStreamDemand()
      emit()
      return
    }

    guard ensureStreamEngine(gen: gen), let engine = streamEngine, engine.isRunning, let node = streamPlayerNode else {
      failCurrent(gen: gen, message: "Audio playback failed.")
      return
    }
    // Capture schedGen AFTER ensureStreamEngine so an engine rebuild inside
    // ensureStreamEngine cannot leave scheduled callbacks with a stale generation.
    streamScheduleGen &+= 1
    let schedGen = streamScheduleGen
    node.stop()
    var scheduledAny = false
    for k in targetIdx..<streamFiles.count {
      let startOff = k == targetIdx ? offset : 0.0
      if scheduleStreamSegment(url: streamFiles[k], localIdx: k, startOffsetSec: startOff, gen: gen, schedGen: schedGen) {
        scheduledAny = true
      }
    }
    guard scheduledAny else {
      failCurrent(gen: gen, message: "Audio playback failed.")
      return
    }
    node.play()
    state = "playing"
    startStreamTicker(gen: gen)
    wakeStreamDemand()
    emit()
  }

  private func handleStreamChunk(
    gen: UInt64,
    chunkIndex: Int,
    totalChunks: Int,
    url: URL,
    chunkDuration: Double
  ) {
    guard generation == gen, isStreamingSpeech else {
      try? FileManager.default.removeItem(at: url)
      return
    }
    let localIdx = streamFiles.count
    streamFiles.append(url)
    chunkDurations.append(max(0.05, chunkDuration))
    totalChunksExpected = max(totalChunksExpected, totalChunks)
    updateStreamingDuration()

    if let target = pendingSeekTarget {
      let synthesized = chunkDurations.reduce(0, +)
      if synthesized <= target {
        waitingForNextChunk = true
        elapsed = target
        wakeStreamDemand()
        emit()
        return
      }
      pendingSeekTarget = nil
      waitingForNextChunk = false
      seekIntoSynthesizedStream(target: target, gen: gen)
      return
    }

    if userPaused || interrupted {
      streamNeedsRescheduleOnResume = true
      state = "paused"
      emit()
      return
    }

    if waitingForNextChunk || !(streamPlayerNode?.isPlaying ?? false) || !(streamEngine?.isRunning ?? false) || streamNeedsRescheduleOnResume {
      waitingForNextChunk = false
      streamNeedsRescheduleOnResume = false
      streamPlaybackOriginSec = cumulativeStreamPrefix(currentChunkIndex)
      guard ensureStreamEngine(gen: gen), let engine = streamEngine, engine.isRunning, let node = streamPlayerNode else {
        failCurrent(gen: gen, message: "Audio playback failed.")
        return
      }
      streamScheduleGen &+= 1
      let schedGen = streamScheduleGen
      node.stop()
      var scheduledAny = false
      for k in currentChunkIndex..<streamFiles.count {
        if scheduleStreamSegment(url: streamFiles[k], localIdx: k, startOffsetSec: 0.0, gen: gen, schedGen: schedGen) {
          scheduledAny = true
        }
      }
      guard scheduledAny else {
        failCurrent(gen: gen, message: "Audio playback failed.")
        return
      }
      node.play()
      state = "playing"
      startStreamTicker(gen: gen)
      emit()
      return
    }

    // Engine and node are already playing seamlessly: append this sentence directly
    // onto AVAudioPlayerNode's sample-accurate hardware queue (0.0 ms gap).
    let schedGen = streamScheduleGen
    if !scheduleStreamSegment(url: url, localIdx: localIdx, startOffsetSec: 0.0, gen: gen, schedGen: schedGen) {
      streamFiles.removeLast()
      chunkDurations.removeLast()
      try? FileManager.default.removeItem(at: url)
      updateStreamingDuration()
    }
    emit()
  }

  private func handleStreamChunkEnded(gen: UInt64, schedGen: UInt64, finishedIdx: Int) {
    guard generation == gen, streamScheduleGen == schedGen, isStreamingSpeech else { return }
    guard finishedIdx >= currentChunkIndex else { return }
    let nextIdx = finishedIdx + 1
    if nextIdx < streamFiles.count {
      currentChunkIndex = nextIdx
      wakeStreamDemand()
      if synthesisComplete && (duration - elapsed) <= prefetchLeadSeconds() {
        maybePrefetchNext()
      }
      emit()
    } else if synthesisComplete {
      if userPaused || interrupted {
        streamFinishedWhilePaused = true
        elapsed = duration
        state = "paused"
        stopStreamTicker()
        emit()
      } else {
        handleItemEnded(gen: gen)
      }
    } else {
      // Keep streamEngine running (outputting digital silence) during a brief underrun
      // so iOS never suspends background audio or drops Now Playing controls.
      streamScheduleGen &+= 1
      streamPlayerNode?.stop()
      currentChunkIndex = nextIdx
      waitingForNextChunk = true
      streamPlaybackOriginSec = cumulativeStreamPrefix(currentChunkIndex)
      elapsed = streamPlaybackOriginSec
      stopStreamTicker()
      if !userPaused && !interrupted {
        state = "starting"
      }
      wakeStreamDemand()
      emit()
    }
  }

  private func handleStreamSynthesisFinished(gen: UInt64) {
    guard generation == gen, isStreamingSpeech else { return }
    activeTask = nil
    synthesisComplete = true
    updateStreamingDuration()
    if pendingSeekTarget != nil || waitingForNextChunk || currentChunkIndex >= streamFiles.count {
      pendingSeekTarget = nil
      waitingForNextChunk = false
      if userPaused || interrupted {
        streamFinishedWhilePaused = true
        elapsed = duration
        state = "paused"
        stopStreamTicker()
        emit()
      } else {
        handleItemEnded(gen: gen)
      }
      return
    }
    emit()
    if state == "playing" && (duration - elapsed) <= prefetchLeadSeconds() {
      maybePrefetchNext()
    }
  }

  private func handleStreamSynthesisError(gen: UInt64) {
    guard generation == gen, isStreamingSpeech else { return }
    activeTask = nil
    if streamFiles.isEmpty {
      failCurrent(gen: gen, message: "Could not read this summary.")
      return
    }
    synthesisComplete = true
    updateStreamingDuration()
    if pendingSeekTarget != nil || waitingForNextChunk || currentChunkIndex >= streamFiles.count {
      pendingSeekTarget = nil
      waitingForNextChunk = false
      if userPaused || interrupted {
        streamFinishedWhilePaused = true
        elapsed = duration
        state = "paused"
        stopStreamTicker()
        emit()
      } else {
        handleItemEnded(gen: gen)
      }
      return
    }
    emit()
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
    guard generation == gen, !userPaused, !interrupted else { return }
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
    if isStreamingSpeech {
      streamPlayerNode?.pause()
      streamEngine?.pause()
      stopStreamTicker()
    } else {
      player?.pause()
    }
    if current != nil && state != "idle" && state != "finished" && state != "failed" {
      state = "paused"
      emit()
    }
  }

  private func resumeByUser() {
    stopSample()
    guard let item = current else { return }
    userPaused = false
    interrupted = false
    if isStreamingSpeech && streamFinishedWhilePaused {
      streamFinishedWhilePaused = false
      handleItemEnded(gen: generation)
      return
    }
    if isStreamingSpeech {
      if waitingForNextChunk {
        _ = ensureStreamEngine(gen: generation)
        state = "starting"
        wakeStreamDemand()
        emit()
      } else if streamNeedsRescheduleOnResume && !streamFiles.isEmpty {
        seekIntoSynthesizedStream(target: elapsed, gen: generation)
      } else if let prevNode = streamPlayerNode, state == "paused" {
        if ensureStreamEngine(gen: generation),
          let engine = streamEngine,
          engine.isRunning,
          let node = streamPlayerNode,
          node === prevNode
        {
          node.play()
          state = "playing"
          startStreamTicker(gen: generation)
          wakeStreamDemand()
          emit()
          if synthesisComplete && (duration - elapsed) <= prefetchLeadSeconds() {
            maybePrefetchNext()
          }
        } else if !streamFiles.isEmpty {
          seekIntoSynthesizedStream(target: elapsed, gen: generation)
        } else {
          state = "starting"
          wakeStreamDemand()
          emit()
        }
      } else if !streamFiles.isEmpty && state == "paused" {
        seekIntoSynthesizedStream(target: elapsed, gen: generation)
      } else if state == "finished" || state == "failed" || (streamFiles.isEmpty && activeTask == nil && activeWriter == nil) {
        startItem(item, preserveEnded: true)
      } else {
        _ = ensureStreamEngine(gen: generation)
        state = "starting"
        wakeStreamDemand()
        emit()
      }
      return
    }
    if let player, state == "paused" {
      ensureSession()
      player.rate = Float(rate)
      state = "playing"
      emit()
      maybePrefetchNext()
    } else if state == "finished" || state == "failed" || (player == nil && activeTask == nil && activeWriter == nil) {
      startItem(item, preserveEnded: true)
    } else if player == nil {
      state = "starting"
      emit()
    }
  }

  private func seek(to seconds: Double) {
    guard seconds.isFinite else { return }
    if isStreamingSpeech {
      let synthesized = chunkDurations.reduce(0, +)
      let upper = max(duration, synthesized)
      let maxTime = upper > 0.5 ? upper - 0.25 : max(0, upper)
      let clamped = min(max(0, seconds), maxTime)
      streamFinishedWhilePaused = false
      if !synthesisComplete && clamped >= synthesized {
        pendingSeekTarget = clamped
        streamScheduleGen &+= 1
        streamPlayerNode?.stop()
        stopStreamTicker()
        waitingForNextChunk = true
        elapsed = clamped
        if userPaused || interrupted {
          streamEngine?.pause()
          state = "paused"
        } else {
          _ = ensureStreamEngine(gen: generation)
          state = "starting"
        }
        wakeStreamDemand()
        emit()
        return
      }
      pendingSeekTarget = nil
      guard !chunkDurations.isEmpty else { return }
      let availMax = synthesized > 0.5 ? synthesized - 0.25 : max(0, synthesized)
      seekIntoSynthesizedStream(target: min(clamped, availMax), gen: generation)
      return
    }
    guard let player else { return }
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
    if isStreamingSpeech {
      streamTimePitch?.rate = Float(rate)
      wakeStreamDemand()
    } else if let player, state == "playing" {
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

  private func copyToOwnedFile(from source: URL) -> URL? {
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("autoradio-deck", isDirectory: true)
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    let ext = source.pathExtension.isEmpty ? "mp3" : source.pathExtension
    let dst = dir.appendingPathComponent("clip-\(UUID().uuidString).\(ext)")
    do {
      try FileManager.default.copyItem(at: source, to: dst)
      return dst
    } catch {
      return nil
    }
  }

  func playSample(text: String, voice: String, rate: Double) {
    stopSample()
    let sGen = sampleGeneration
    if state == "playing" || state == "starting" {
      pauseByUser()
    }
    let spoken = text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !spoken.isEmpty else { return }
    let spd = Float(clampRate(rate))
    guard MesmDeckSynthesizer.shared.isAvailable() else { return }
    sampleTask = Task { [weak self] in
      do {
        let file = try await MesmDeckSynthesizer.shared.synthesizeToWav(
          itemId: "", text: spoken, voice: voice, rate: Double(spd), highPriority: true)
        guard !Task.isCancelled else {
          try? FileManager.default.removeItem(at: file)
          return
        }
        await MainActor.run {
          guard let self, self.sampleGeneration == sGen, !Task.isCancelled else {
            try? FileManager.default.removeItem(at: file)
            return
          }
          self.ensureSession()
          do {
            let p = try AVAudioPlayer(contentsOf: file)
            p.prepareToPlay()
            p.play()
            self.samplePlayer = p
            self.sampleFile = file
          } catch {
            try? FileManager.default.removeItem(at: file)
          }
        }
      } catch {
        // Sample errors stay silent on native settings screen.
      }
    }
  }

  func stopSample() {
    sampleGeneration &+= 1
    sampleTask?.cancel()
    sampleTask = nil
    samplePlayer?.stop()
    samplePlayer = nil
    if let old = sampleFile {
      try? FileManager.default.removeItem(at: old)
      sampleFile = nil
    }
  }

  private func stopAll() {
    generation &+= 1
    userPaused = true
    interrupted = false
    stopSample()
    teardownPlayerOnly()
    cancelActiveSynthesis()
    discardPrefetch()
    MesmDeckSynthesizer.shared.resetRotation()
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

  private func teardownPlayerOnly(keepStreamEngine: Bool = false) {
    wakeStreamDemand(continueWork: false)
    stopStreamTicker()
    streamScheduleGen &+= 1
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
    if keepStreamEngine {
      streamPlayerNode?.stop()
      streamNeedsRescheduleOnResume = false
    } else {
      teardownStreamEngine()
    }
    player?.pause()
    player?.replaceCurrentItem(with: nil)
    player = nil
    if let old = currentFile {
      try? FileManager.default.removeItem(at: old)
      currentFile = nil
    }
    for file in streamFiles {
      try? FileManager.default.removeItem(at: file)
    }
    streamFiles.removeAll()
    chunkDurations.removeAll()
    isStreamingSpeech = false
    currentChunkIndex = 0
    totalChunksExpected = 0
    estimatedTotalDuration = 0.0
    synthesisComplete = false
    waitingForNextChunk = false
    streamFinishedWhilePaused = false
    pendingSeekTarget = nil
    streamPlaybackOriginSec = 0.0
    streamSynthesisSleeping = false
  }

  private func cancelActiveSynthesis() {
    wakeStreamDemand(continueWork: false)
    activeTask?.cancel()
    activeTask = nil
    activeSynthesizer?.delegate = nil
    activeSynthesizer?.stopSpeaking(at: .immediate)
    activeSynthesizer = nil
    activeWriter?.discard()
    activeWriter = nil
  }

  private func cancelInflightPrefetch() {
    prefetchGeneration &+= 1
    prefetchTask?.cancel()
    prefetchTask = nil
    prefetchSynthesizer?.delegate = nil
    prefetchSynthesizer?.stopSpeaking(at: .immediate)
    prefetchSynthesizer = nil
    prefetchWriter?.discard()
    prefetchWriter = nil
    prefetchTargetId = nil
  }

  private func discardPrefetch() {
    cancelInflightPrefetch()
    if let ready = prefetched {
      try? FileManager.default.removeItem(at: ready.url)
      prefetched = nil
    }
  }

  private func maybePrefetchNext() {
    guard let next = upcoming.first, next.kind != "audio" else { return }
    if next.kind == "clip" {
      guard let clip = PodcastClip.parse(record: next.clipRecord), clip.isRelocatable else { return }
      if let ready = prefetched, ready.id == next.id, ready.kind == "clip", ready.key == next.clipRecord {
        return
      }
      if prefetchTask != nil && prefetchTargetId == next.id { return }
      discardPrefetch()
      let targetId = next.id
      let record = next.clipRecord
      prefetchTargetId = targetId
      prefetchGeneration &+= 1
      let pgen = prefetchGeneration
      let locator = clipLocator
      prefetchTask = Task { [weak self] in
        let result = await locator.locate(clip)
        guard !Task.isCancelled else { return }
        await MainActor.run {
          guard let self, self.prefetchGeneration == pgen, self.prefetchTargetId == targetId else { return }
          self.prefetchTask = nil
          self.prefetchTargetId = nil
          guard self.upcoming.first?.id == targetId else {
            if self.state == "playing" { self.maybePrefetchNext() }
            return
          }
          if case .located(let located) = result, let owned = self.copyToOwnedFile(from: located.file) {
            self.prefetched = ReadyMedia(id: targetId, kind: "clip", key: record, voice: "", url: owned, chunkCount: 1, duration: 0)
          }
        }
      }
      return
    }
    if isStreamingSpeech && (!synthesisComplete || (duration - elapsed) > prefetchLeadSeconds()) { return }
    let spoken = next.text.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !spoken.isEmpty else { return }
    if let ready = prefetched, ready.id == next.id, ready.kind == "speech", ready.key == spoken, ready.voice == next.voice {
      return
    }
    if (prefetchWriter != nil || prefetchTask != nil) && prefetchTargetId == next.id { return }
    discardPrefetch()
    let targetId = next.id
    let targetVoice = next.voice
    prefetchTargetId = targetId
    prefetchGeneration &+= 1
    let pgen = prefetchGeneration
    if MesmDeckSynthesizer.shared.isAvailable() {
      let sentences = MesmDeckSynthesizer.splitSentences(spoken)
      guard let firstSentence = sentences.first else { return }
      let sentenceCount = sentences.count
      prefetchTask = Task { [weak self] in
        do {
          let file = try await MesmDeckSynthesizer.shared.synthesizeToWav(
            itemId: targetId,
            text: firstSentence,
            voice: targetVoice,
            rate: 1.0,
            sentenceIndex: 0,
            totalSentences: sentenceCount
          )
          guard !Task.isCancelled else {
            try? FileManager.default.removeItem(at: file)
            return
          }
          let fileBytes = (try? FileManager.default.attributesOfItem(atPath: file.path)[.size] as? Int) ?? 44
          let chunk0Dur = max(0.05, Double(max(0, fileBytes - 44)) / 48000.0)
          await MainActor.run {
            guard let self, self.prefetchGeneration == pgen, self.prefetchTargetId == targetId else {
              try? FileManager.default.removeItem(at: file)
              return
            }
            self.prefetchTask = nil
            self.prefetchTargetId = nil
            guard self.upcoming.first?.id == targetId else {
              try? FileManager.default.removeItem(at: file)
              if self.state == "playing" && (!self.isStreamingSpeech || (self.synthesisComplete && (self.duration - self.elapsed) <= self.prefetchLeadSeconds())) {
                self.maybePrefetchNext()
              }
              return
            }
            self.prefetched = ReadyMedia(
              id: targetId,
              kind: "speech",
              key: spoken,
              voice: targetVoice,
              url: file,
              chunkCount: sentenceCount,
              duration: chunk0Dur
            )
          }
        } catch {
          await MainActor.run {
            guard let self, self.prefetchGeneration == pgen, self.prefetchTargetId == targetId else { return }
            self.prefetchTask = nil
            self.prefetchTargetId = nil
          }
        }
      }
      return
    }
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
      self.prefetched = ReadyMedia(id: targetId, kind: "speech", key: spoken, voice: targetVoice, url: url, chunkCount: 1, duration: 0)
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
