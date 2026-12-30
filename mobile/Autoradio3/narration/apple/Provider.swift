// AVSpeechSynthesizer is the iOS voice boundary. Exact owns the player,
// audio session, transport controls and all decisions about the next story.
import AVFoundation
import ExactAppModules
import ExactModules
import Foundation

final class SpeechSynthesisModule: ExactModule {
  private var voice: AVSpeechSynthesizer?
  private var retained: SpeechOutput?
  private var file: SpeechOutput?
  private var reply: CheckedContinuation<SpeechFile, Error>?

  func renderSpeech(
    context: CallContext, args: LocalSpeechSynthesis_RenderSpeechArgs
  ) async throws -> SpeechFile {
    try Task.checkCancellation()
    retained?.discard()
    retained = nil
    if reply == nil, let current = file, args.keep == "app:/tmp/autoradio/" + current.name {
      retained = current
      file = nil
    }
    discardWriter()
    let output = try SpeechOutput(keeping: retained?.name) { [weak self] output, success in
      guard let self, self.file === output, let reply = self.reply else { return }
      self.reply = nil
      if success {
        self.voice = nil
        reply.resume(returning: SpeechFile(url: "app:/tmp/autoradio/" + output.name))
      } else {
        self.discardWriter()
        reply.resume(throwing: ModuleCallError.declaredRefusal(reason: "Voice produced no audio."))
      }
    }
    file = output
    return try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { reply in
        self.reply = reply
        let lang = args.lang
        let text = args.text
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
          let selected = AVSpeechSynthesisVoice(language: lang)
          DispatchQueue.main.async { [weak self] in
            guard let self, self.file === output else { return }
            guard let selected, !text.isEmpty else {
              self.discardWriter()
              return
            }
            let utterance = AVSpeechUtterance(string: text)
            utterance.voice = selected
            let voice = AVSpeechSynthesizer()
            self.voice = voice
            voice.delegate = output
            voice.write(utterance) { buffer in output.accept(buffer) }
          }
        }
      }
    } onCancel: {
      Task { @MainActor [weak self] in
        if self?.file === output { self?.discardWriter() }
      }
    }
  }

  func cancelSpeech(context: CallContext, args: LocalSpeechSynthesis_CancelSpeechArgs) async throws {
    stop()
  }

  override func destroy() { stop() }

  private func stop() {
    discardWriter()
    retained?.discard()
    retained = nil
  }

  private func discardWriter() {
    let old = file
    file = nil
    voice?.delegate = nil
    voice?.stopSpeaking(at: .immediate)
    voice = nil
    old?.discard()
    reply?.resume(throwing: CancellationError())
    reply = nil
  }
}

// Voice callbacks can race a control tap. Serialize the writer and cleanup,
// and close the file before publishing its URL to the media element.
private final class SpeechOutput: NSObject, AVSpeechSynthesizerDelegate, @unchecked Sendable {
  let name: String
  private let url: URL
  private let lock = NSLock()
  private var writer: AVAudioFile?
  private var closed = false

  private let complete: @MainActor @Sendable (SpeechOutput, Bool) -> Void

  init(keeping: String?, complete: @escaping @MainActor @Sendable (SpeechOutput, Bool) -> Void) throws {
    self.complete = complete
    // Link only to the private file retained by this writer.
    let previous = keeping?.prefix(36)
    name = UUID().uuidString + (previous.map { "_" + String($0) } ?? "") + ".caf"
    let directory = FileManager.default.temporaryDirectory.appendingPathComponent("autoradio")
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    for old in try FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil)
      where old.pathExtension == "caf" && old.lastPathComponent != keeping {
      try? FileManager.default.removeItem(at: old)
    }
    url = directory.appendingPathComponent(name)
  }

  func accept(_ buffer: AVAudioBuffer) {
    lock.lock()
    defer { lock.unlock() }
    guard !closed else { return }
    guard let pcm = buffer as? AVAudioPCMBuffer else { return seal(false) }
    guard pcm.frameLength > 0 else { return }
    do {
      if writer == nil {
        writer = try AVAudioFile(forWriting: url, settings: pcm.format.settings,
          commonFormat: pcm.format.commonFormat, interleaved: pcm.format.isInterleaved)
      }
      try writer?.write(from: pcm)
    } catch {
      seal(false)
    }
  }

  // Called under lock. The last buffer can have one frame on iOS.
  private func seal(_ finished: Bool) {
    guard !closed else { return }
    closed = true
    let success = finished && (writer?.length ?? 0) > 0
    writer = nil
    DispatchQueue.main.async { self.complete(self, success) }
  }

  func speechSynthesizer(_ sender: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) {
    lock.lock()
    defer { lock.unlock() }
    seal(true)
  }

  func speechSynthesizer(_ sender: AVSpeechSynthesizer, didCancel utterance: AVSpeechUtterance) {
    lock.lock()
    defer { lock.unlock() }
    seal(false)
  }

  func discard() {
    lock.lock()
    defer { lock.unlock() }
    closed = true
    writer = nil
    try? FileManager.default.removeItem(at: url)
  }
}
