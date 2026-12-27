import UIKit
import AVFoundation

private final class InboxBox: UIView {
  var onReady: (() -> Void)?
  private var fired = false
  override func didMoveToWindow() {
    super.didMoveToWindow()
    if window != nil && bounds.width > 0 && bounds.height > 0 && !fired {
      fired = true
      onReady?()
    }
  }
  override func layoutSubviews() {
    super.layoutSubviews()
    if window != nil && bounds.width > 0 && bounds.height > 0 && !fired {
      fired = true
      onReady?()
    }
  }
}

@objc(K26InboxRenderer) public final class K26InboxRenderer: NSObject {
  @objc public let content: UIView
  @objc public var onEvent: ((String, String) -> Void)?

  private let box: InboxBox
  private let dir = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
  private let client = ProcessInfo.processInfo.environment["INBOX_CLIENT"] ?? "iphone"
  private let baseURL = ProcessInfo.processInfo.environment["INBOX_URL"] ?? "http://127.0.0.1:18960"
  private var logLines: [String] = []
  private var booted = false
  private var lastSeq = "0"
  private var lastSeenLayout = "1"
  private var latestLayout = "1"
  private var latestDraft = ""
  private var latestPlaying = "false"
  private var player: AVAudioPlayer?
  private var tickTimer: Timer?
  private var controlTimer: Timer?
  private var pollTimer: Timer?
  private var pollInFlight = false
  private var pollFailing = false
  private var pollFirstLogged = false
  private var lastTickLog = 0

  private var logURL: URL { dir.appendingPathComponent("inbox-\(client).txt") }

  override init() {
    box = InboxBox()
    content = box
    super.init()
    box.onReady = { [weak self] in self?.start() }
  }

  deinit {
    tickTimer?.invalidate()
    controlTimer?.invalidate()
    pollTimer?.invalidate()
    player?.stop()
    log("deinit")
  }

  private func nowMs() -> Int { Int((Date().timeIntervalSince1970 * 1000).rounded()) }

  private func log(_ line: String) {
    let entry = "ms=\(nowMs()) pid=\(ProcessInfo.processInfo.processIdentifier) client=\(client) \(line)"
    logLines.append(entry)
    if logLines.count > 2500 { logLines = Array(logLines.suffix(1800)) }
    try? logLines.joined(separator: "\n").write(to: logURL, atomically: true, encoding: .utf8)
  }

  private func send(_ name: String, _ value: String) {
    onEvent?(name, value)
  }

  private func allViews() -> [UIView] {
    guard let window = box.window else { return [box] }
    var out: [UIView] = []
    func walk(_ v: UIView) {
      out.append(v)
      for s in v.subviews { walk(s) }
    }
    walk(window)
    return out
  }

  private func focusDesc() -> String {
    for v in allViews() where v.isFirstResponder {
      if let f = v as? UITextField {
        let caret = f.selectedTextRange.map { f.offset(from: f.beginningOfDocument, to: $0.start) } ?? -1
        return "UITextField[aria=\(f.accessibilityLabel ?? "")] text=\(f.text ?? "") caret=\(caret)"
      }
      return String(describing: type(of: v))
    }
    return "none"
  }

  private func findField(_ label: String) -> UITextField? {
    for v in allViews() {
      guard let f = v as? UITextField else { continue }
      if f.accessibilityLabel == label || f.placeholder == label { return f }
    }
    return nil
  }

  private func findButton(_ title: String) -> UIButton? {
    for v in allViews() {
      guard let b = v as? UIButton else { continue }
      let t = b.configuration?.title ?? b.title(for: .normal) ?? ""
      let a = b.accessibilityLabel ?? ""
      if t == title || a == title || t.contains(title) || a.contains(title) { return b }
    }
    return nil
  }

  @objc(updateProps:draft:command:seq:playing:) public func updateProps(_ layout: String, draft: String, command: String, seq: String, playing: String) {
    if layout != latestLayout {
      latestLayout = layout
      lastSeenLayout = layout
      log("layoutProp layout=\(layout) draft=\(draft) playing=\(playing) focus=\(focusDesc())")
      let captured = layout
      DispatchQueue.main.asyncAfter(deadline: .now() + 0.45) { [weak self] in
        guard let self else { return }
        self.log("focusCheck layout=\(captured) propLayout=\(self.latestLayout) draftProp=\(self.latestDraft) focus=\(self.focusDesc())")
      }
    }
    latestDraft = draft
    latestPlaying = playing
    if seq != lastSeq {
      lastSeq = seq
      log("command \(command) seq=\(seq) focus=\(focusDesc())")
      if command == "play" { startPlayback() }
      else if command == "stop" { stopPlayback() }
    }
  }

  private func start() {
    guard !booted else { return }
    booted = true
    log("boot url=\(baseURL) control=\(ProcessInfo.processInfo.environment["INBOX_CONTROL"] ?? "0")")
    startControlPollIfNeeded()
    pollTimer = Timer.scheduledTimer(withTimeInterval: 0.3, repeats: true) { [weak self] _ in self?.pollOnce() }
    pollOnce()
  }

  private func pollOnce() {
    guard !pollInFlight, let url = URL(string: baseURL + "/probe/layout") else { return }
    pollInFlight = true
    var req = URLRequest(url: url)
    req.timeoutInterval = 2.0
    req.cachePolicy = .reloadIgnoringLocalCacheData
    URLSession.shared.dataTask(with: req) { [weak self] data, _, err in
      DispatchQueue.main.async {
        guard let self else { return }
        self.pollInFlight = false
        if let err {
          if !self.pollFailing {
            self.pollFailing = true
            self.log("poll error \(err.localizedDescription)")
          }
          return
        }
        guard let data,
          let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let layout = obj["layout"] as? String
        else {
          self.log("poll bad response")
          return
        }
        if self.pollFailing { self.log("poll recovered") }
        self.pollFailing = false
        if !self.pollFirstLogged {
          self.pollFirstLogged = true
          self.log("poll first layout=\(layout)")
        }
        if layout != self.lastSeenLayout {
          self.lastSeenLayout = layout
          self.log("poll layout=\(layout) focus=\(self.focusDesc())")
          self.send("layoutVersion", layout)
        }
      }
    }.resume()
  }

  private func ensureToneFile() -> URL? {
    let url = dir.appendingPathComponent("inbox-tone.wav")
    if FileManager.default.fileExists(atPath: url.path) { return url }
    let sampleRate = 44100
    let seconds = 0.5
    let count = Int(Double(sampleRate) * seconds)
    let dataSize = count * 2
    var data = Data()
    func append(_ s: String) { data.append(s.data(using: .ascii)!) }
    func le16(_ v: UInt16) { var x = v.littleEndian; data.append(Data(bytes: &x, count: 2)) }
    func le32(_ v: UInt32) { var x = v.littleEndian; data.append(Data(bytes: &x, count: 4)) }
    append("RIFF")
    le32(UInt32(36 + dataSize))
    append("WAVE")
    append("fmt ")
    le32(16)
    le16(1)
    le16(1)
    le32(UInt32(sampleRate))
    le32(UInt32(sampleRate * 2))
    le16(2)
    le16(16)
    append("data")
    le32(UInt32(dataSize))
    for i in 0..<count {
      let t = Double(i) / Double(sampleRate)
      let sample = Int16(sin(2.0 * Double.pi * 440.0 * t) * 0.2 * 32767.0)
      var x = sample.littleEndian
      data.append(Data(bytes: &x, count: 2))
    }
    do {
      try data.write(to: url, options: .atomic)
      return url
    } catch {
      log("tone wav write error \(error.localizedDescription)")
      return nil
    }
  }

  private func startPlayback() {
    do {
      try AVAudioSession.sharedInstance().setCategory(.playback, mode: .default, options: [.mixWithOthers])
      try AVAudioSession.sharedInstance().setActive(true)
      if player == nil {
        guard let url = ensureToneFile() else {
          send("playingState", "false")
          return
        }
        let p = try AVAudioPlayer(contentsOf: url)
        p.numberOfLoops = -1
        p.prepareToPlay()
        player = p
      }
      guard let p = player else {
        send("playingState", "false")
        return
      }
      let ok = p.play()
      log("playback start ok=\(ok) isPlaying=\(p.isPlaying) duration=\(p.duration) focus=\(focusDesc())")
      if ok {
        send("playingState", "true")
        startTick()
      } else {
        send("playingState", "false")
      }
    } catch {
      log("playback error \(error.localizedDescription)")
      send("playingState", "false")
    }
  }

  private func stopPlayback() {
    guard let p = player else {
      log("playback stop ignored")
      return
    }
    let pos = Int((p.currentTime * 1000).rounded())
    p.stop()
    tickTimer?.invalidate()
    tickTimer = nil
    log("playback stop pos=\(pos) focus=\(focusDesc())")
    send("position", String(pos))
    send("playingState", "false")
  }

  private func startTick() {
    tickTimer?.invalidate()
    lastTickLog = 0
    tickTimer = Timer.scheduledTimer(withTimeInterval: 0.15, repeats: true) { [weak self] _ in
      guard let self, let p = self.player else { return }
      let pos = Int((p.currentTime * 1000).rounded())
      self.send("position", String(pos))
      let now = self.nowMs()
      if now - self.lastTickLog >= 500 {
        self.lastTickLog = now
        self.log("playback tick pos=\(pos) isPlaying=\(p.isPlaying) focus=\(self.focusDesc())")
      }
    }
  }

  private func startControlPollIfNeeded() {
    guard ProcessInfo.processInfo.environment["INBOX_CONTROL"] == "1" else { return }
    let url = dir.appendingPathComponent("inbox-probe.txt")
    controlTimer = Timer.scheduledTimer(withTimeInterval: 0.2, repeats: true) { [weak self] _ in
      guard let self, let raw = try? String(contentsOf: url, encoding: .utf8) else { return }
      try? FileManager.default.removeItem(at: url)
      let cmd = raw.trimmingCharacters(in: .whitespacesAndNewlines)
      self.log("control \(cmd)")
      if cmd.hasPrefix("tap:") {
        let title = String(cmd.dropFirst(4))
        if let b = self.findButton(title) {
          self.log("control tap start=\(self.nowMs()) button=\(title) focus=\(self.focusDesc())")
          b.sendActions(for: .touchUpInside)
        } else {
          self.log("control tap missing=\(title)")
        }
      } else if cmd.hasPrefix("focus:") {
        let label = String(cmd.dropFirst(6))
        if let f = self.findField(label) {
          f.becomeFirstResponder()
          let end = f.endOfDocument; f.selectedTextRange = f.textRange(from: end, to: end)
          self.log("control focus label=\(label) focus=\(self.focusDesc())")
        } else {
          self.log("control focus missing=\(label)")
        }
      } else if cmd.hasPrefix("type:") {
        let rest = String(cmd.dropFirst(5))
        if let split = rest.firstIndex(of: ":") {
          let label = String(rest[..<split])
          let value = String(rest[rest.index(after: split)...])
          if let f = self.findField(label) {
            f.becomeFirstResponder()
            f.text = value
            f.sendActions(for: .editingChanged)
            let end = f.endOfDocument; f.selectedTextRange = f.textRange(from: end, to: end)
            self.log("control type label=\(label) value=\(value) focus=\(self.focusDesc())")
          } else {
            self.log("control type missing=\(label)")
          }
        }
      } else if cmd.hasPrefix("snap:") {
        let phase = String(cmd.dropFirst(5))
        self.log("snap phase=\(phase) layout=\(self.latestLayout) draftProp=\(self.latestDraft) playing=\(self.latestPlaying) focus=\(self.focusDesc())")
        self.describeWindow(phase)
        self.captureLatest()
      }
    }
  }

  private func describeWindow(_ phase: String) {
    guard let window = box.window else { return }
    var idx = 0
    for v in allViews() {
      if let l = v as? UILabel, let text = l.text, !text.isEmpty {
        idx += 1
        log("label phase=\(phase) #\(idx) text=\(text.replacingOccurrences(of: "\n", with: "\\n"))")
      }
    }
    for v in allViews() {
      if let f = v as? UITextField {
        log("field phase=\(phase) label=\(f.accessibilityLabel ?? "") text=\(f.text ?? "") focused=\(f.isFirstResponder) window=\(String(describing: window.bounds))")
      }
    }
    log("focus phase=\(phase) \(focusDesc())")
  }

  private func captureLatest() {
    guard let window = box.window, !window.bounds.isEmpty else { return }
    let fmt = UIGraphicsImageRendererFormat()
    fmt.scale = 2
    let img = UIGraphicsImageRenderer(bounds: window.bounds, format: fmt).image { _ in
      window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
    }
    try? img.pngData()?.write(to: dir.appendingPathComponent("inbox-event.png"))
  }
}
