// On-device Mesm voice synthesis for local/autoradio-deck on iOS/iPadOS.
// Primary path runs the bundled publisher JS front end and import-free WASM
// engines (Heart v3 + compact Phonon cast: Heart, Miles, Maeve, Hadley) inside
// one offline, non-persistent WKWebView served strictly via a custom
// WKURLSchemeHandler (`mesm://local/...`), unlocking Apple WebKit's WASM JIT
// (28-92 ms per sentence, 48x-175x real-time, ~60x lower CPU/heat than the
// non-JIT in-process interpreter). Automatically falls back to an in-process
// JavaScriptCore JSContext if iOS suspends or terminates WebContent while
// backgrounded. Zero network access and zero C++ libraries.
import Foundation
import JavaScriptCore
import WebKit
#if os(iOS)
import UIKit
#endif

enum MesmDeckError: Error, LocalizedError {
  case resourcesMissing(String)
  case voiceUnavailable(String)
  case script(String)
  case timedOut(String)
  case noAudio(String)

  var errorDescription: String? {
    switch self {
    case .resourcesMissing(let m): return "Mesm resources missing: \(m)"
    case .voiceUnavailable(let v): return "Mesm voice unavailable: \(v)"
    case .script(let m): return "Mesm script error: \(m)"
    case .timedOut(let m): return "Mesm timed out: \(m)"
    case .noAudio(let m): return "Mesm made no audio: \(m)"
    }
  }
}

enum MesmDeckCast {
  static let compact = ["heart", "miles", "maeve", "hadley"]

  static func normalized(_ raw: String) -> String {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if trimmed.isEmpty || trimmed == "auto" { return "auto" }
    return compact.contains(trimmed) ? trimmed : "heart"
  }
}

private struct MesmDeckProfile: Sendable {
  let gainDb: Double
  let leadingSilenceMs: Double
  let trailingGapScale: Double

  private static let profiles: [String: MesmDeckProfile] = [
    "heart": .init(gainDb: 2.4, leadingSilenceMs: 20, trailingGapScale: 1.0),
    "miles": .init(gainDb: 2.8, leadingSilenceMs: 20, trailingGapScale: 0.597),
    "maeve": .init(gainDb: 1.4, leadingSilenceMs: 20, trailingGapScale: 0.756),
    "hadley": .init(gainDb: 2.2, leadingSilenceMs: 20, trailingGapScale: 0.496),
  ]

  static func forVoice(_ voice: String) -> MesmDeckProfile {
    profiles[voice] ?? profiles["heart"]!
  }
}

private enum MesmDeckText {
  static let sampleRate = 24_000
  static let frame = 240
  static let silentPeak: Float = 0.005
  private static let abbrev = try! NSRegularExpression(
    pattern: #"(?:^|[\s"“(])(?:Mr|Mrs|Ms|Dr|St|Jr|Sr|Prof|Rev|Gen|Gov|Sen|Rep|Capt|Lt|Col|Sgt|Adm|Mt|Ft|No|Nos|vs|etc|Inc|Ltd|Co|Corp|Bros|Jan|Feb|Mar|Apr|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec|[A-Z]|(?:[A-Za-z]\.)+[A-Za-z])\.$"#
  )

  static func hasWords(_ s: String) -> Bool {
    s.unicodeScalars.contains { sc in
      switch sc.properties.generalCategory {
      case .uppercaseLetter, .lowercaseLetter, .titlecaseLetter, .modifierLetter, .otherLetter,
           .decimalNumber, .letterNumber, .otherNumber:
        return true
      default:
        return false
      }
    }
  }

  static func firstLoud(_ y: [Float]) -> Int? {
    for (i, s) in y.enumerated() {
      let a = abs(s)
      if a >= silentPeak && a.isFinite { return i }
    }
    return nil
  }

  private static let terminalPunct: Set<Character> = [".", "!", "?", "…"]
  private static let closingChars: Set<Character> = ["\"", "”", "’", "'", ")", "]"]

  private static func splitParagraphs(_ text: String) -> [String] {
    let normalized = text
      .replacingOccurrences(of: "\r\n", with: "\n")
      .replacingOccurrences(of: "\r", with: "\n")
    var paras: [String] = []
    var current: [String] = []
    for line in normalized.components(separatedBy: "\n") {
      let trimmed = line.trimmingCharacters(in: .whitespaces)
      if trimmed.isEmpty {
        if !current.isEmpty {
          paras.append(current.joined(separator: " "))
          current.removeAll()
        }
      } else {
        current.append(trimmed)
      }
    }
    if !current.isEmpty {
      paras.append(current.joined(separator: " "))
    }
    return paras
  }

  private static func splitParagraphSentences(_ paragraph: String) -> [String] {
    let normalized = paragraph.split(whereSeparator: { $0.isWhitespace }).joined(separator: " ")
    guard !normalized.isEmpty else { return [] }
    let chars = Array(normalized)
    func starter(_ c: Character) -> Bool {
      if c == "\"" || c == "“" || c == "(" { return true }
      guard c.unicodeScalars.count == 1 else { return false }
      let v = c.unicodeScalars.first!.value
      return (v >= 65 && v <= 90) || (v >= 48 && v <= 57)
    }
    var pieces: [String] = []
    var start = 0
    var i = 0
    while i < chars.count {
      if terminalPunct.contains(chars[i]) {
        var j = i + 1
        while j < chars.count && closingChars.contains(chars[j]) { j += 1 }
        var k = j
        while k < chars.count && chars[k].isWhitespace { k += 1 }
        if k > j && k < chars.count && starter(chars[k]) {
          let part = String(chars[start..<j]).trimmingCharacters(in: .whitespacesAndNewlines)
          if !part.isEmpty { pieces.append(part) }
          start = k
          i = k
          continue
        }
      }
      i += 1
    }
    if start < chars.count {
      let part = String(chars[start...]).trimmingCharacters(in: .whitespacesAndNewlines)
      if !part.isEmpty { pieces.append(part) }
    }
    var out: [String] = []
    for p in pieces {
      if let last = out.last,
         abbrev.firstMatch(in: last, options: [], range: NSRange(location: 0, length: (last as NSString).length)) != nil {
        out[out.count - 1] = last + " " + p
      } else {
        out.append(p)
      }
    }
    return out
  }

  static func splitSentences(_ text: String) -> [String] {
    var out: [String] = []
    for para in splitParagraphs(text) {
      out.append(contentsOf: splitParagraphSentences(para))
    }
    return out
  }

  private static func hasTerminalPunct(_ s: String) -> Bool {
    var idx = s.endIndex
    while idx > s.startIndex {
      idx = s.index(before: idx)
      let c = s[idx]
      if closingChars.contains(c) { continue }
      return terminalPunct.contains(c)
    }
    return false
  }

  private static func joinChunk(_ acc: String, _ next: String) -> String {
    if acc.isEmpty { return next }
    return hasTerminalPunct(acc) ? "\(acc) \(next)" : "\(acc). \(next)"
  }

  static func chunkSentences(_ text: String) -> [String] {
    let sentences = splitSentences(text)
    if sentences.count <= 1 { return sentences }
    var chunks: [String] = []
    var current = ""
    var count = 0
    for sentence in sentences {
      let isFirst = chunks.isEmpty
      let maxSentences = isFirst ? 2 : 3
      let maxChars = isFirst ? 180 : 320
      if count == 0 {
        current = sentence
        count = 1
        continue
      }
      let candidate = joinChunk(current, sentence)
      if count < maxSentences && candidate.count <= maxChars {
        current = candidate
        count += 1
      } else {
        chunks.append(current)
        current = sentence
        count = 1
      }
    }
    if !current.isEmpty { chunks.append(current) }
    return chunks
  }

  static func estimateSpeechSeconds(_ text: String) -> Double {
    let words = text.split(whereSeparator: { $0.isWhitespace }).count
    return words > 0 ? max(1.0, Double(words) / 2.5) : 0.0
  }

  private static func edges(_ y: [Float]) -> (Int, Int)? {
    guard y.count >= frame else { return nil }
    var db: [Double] = []
    db.reserveCapacity(y.count / frame)
    var o = 0
    while o + frame <= y.count {
      var sum = 0.0
      for i in o..<(o + frame) {
        let s = Double(y[i])
        sum += s * s
      }
      db.append(10 * log10(sum / Double(frame) + 1e-12))
      o += frame
    }
    guard let peak = db.max() else { return nil }
    let floor = peak - 35
    guard let first = db.firstIndex(where: { $0 > floor }),
          let last = db.lastIndex(where: { $0 > floor }) else { return nil }
    return (first * frame, (last + 1) * frame)
  }

  private static func fadeIn(_ i: Int) -> Float { Float(i) / Float(frame - 1) }

  static func joinSentence(_ raw: [Float], index: Int, last: Bool, profile: MesmDeckProfile) -> [Float] {
    var y = raw.map { $0.isFinite ? $0 : 0 }
    if profile.trailingGapScale != 1, let e = edges(y) {
      let lead = Int((profile.leadingSilenceMs / 1000.0 * Double(sampleRate)).rounded())
      if index > 0 && e.0 > lead {
        y = Array(y[(e.0 - lead)...])
        for k in 0..<min(frame, y.count) { y[k] *= fadeIn(k) }
      }
      let end = edges(y)?.1 ?? y.count
      let keep = Int(Double(y.count - end) * profile.trailingGapScale)
      if !last && keep < y.count - end {
        y = Array(y[0..<(end + keep)])
        for k in 0..<min(frame, y.count) { y[y.count - 1 - k] *= fadeIn(k) }
      }
    }
    let gain = pow(10.0, profile.gainDb / 20.0)
    for i in 0..<y.count {
      let s = Float(Double(y[i]) * gain)
      let a = abs(s)
      if a <= 0.9 {
        y[i] = s
      } else {
        let sign: Double = s < 0 ? -1 : (s > 0 ? 1 : 0)
        let lim = sign * (0.9 + 0.1 * tanh(Double(a - 0.9) / 0.1))
        y[i] = Float(max(-1.0, min(1.0, lim)))
      }
    }
    return y
  }

  static func encodeWav16(_ pcm: [Float]) -> Data {
    let dataSize = pcm.count * 2
    var data = Data(capacity: 44 + dataSize)
    func put(_ s: String) { data.append(contentsOf: s.utf8) }
    func putU32(_ v: UInt32) { var le = v.littleEndian; withUnsafeBytes(of: &le) { data.append(contentsOf: $0) } }
    func putU16(_ v: UInt16) { var le = v.littleEndian; withUnsafeBytes(of: &le) { data.append(contentsOf: $0) } }
    put("RIFF"); putU32(UInt32(36 + dataSize)); put("WAVE")
    put("fmt "); putU32(16); putU16(1); putU16(1)
    putU32(UInt32(sampleRate)); putU32(UInt32(sampleRate * 2)); putU16(2); putU16(16)
    put("data"); putU32(UInt32(dataSize))
    var sampleBytes = Data(count: dataSize)
    sampleBytes.withUnsafeMutableBytes { raw in
      let dst = raw.bindMemory(to: Int16.self)
      for i in 0..<pcm.count {
        let clamped = max(-1.0 as Float, min(1.0 as Float, pcm[i].isFinite ? pcm[i] : 0))
        dst[i] = Int16(max(-32768.0, min(32767.0, Double(clamped) * 32767.0))).littleEndian
      }
    }
    data.append(sampleBytes)
    return data
  }
}

private final class MesmCancelFlag: @unchecked Sendable {
  private let lock = NSLock()
  private var cancelled = false
  func cancel() { lock.lock(); cancelled = true; lock.unlock() }
  var isCancelled: Bool { lock.lock(); defer { lock.unlock() }; return cancelled }
}

private enum MesmWebViewFallbackError: Error {
  case unavailable
  case terminated
  case timedOut
  case failed(String)
}

private final class MesmSchemeHandler: NSObject, WKURLSchemeHandler {
  private let assets: URL
  private let glue: URL
  private let cacheLock = NSLock()
  private var b64Cache: [String: Data] = [:]

  init(assets: URL, glue: URL) {
    self.assets = assets
    self.glue = glue
  }

  private func cachedBase64(rel: String) -> Data? {
    cacheLock.lock()
    if let hit = b64Cache[rel] {
      cacheLock.unlock()
      return hit
    }
    cacheLock.unlock()
    let file = assets.appendingPathComponent(rel)
    guard let raw = try? Data(contentsOf: file) else { return nil }
    let encoded = raw.base64EncodedData()
    if raw.count <= 512 * 1024 {
      cacheLock.lock()
      b64Cache[rel] = encoded
      cacheLock.unlock()
    }
    return encoded
  }

  func webView(_ webView: WKWebView, start urlSchemeTask: WKURLSchemeTask) {
    guard let url = urlSchemeTask.request.url, url.scheme == "mesm", url.host == "local" else {
      let resp = HTTPURLResponse(
        url: urlSchemeTask.request.url ?? URL(string: "mesm://local/")!,
        statusCode: 403,
        httpVersion: nil,
        headerFields: nil
      )!
      urlSchemeTask.didReceive(resp)
      urlSchemeTask.didFinish()
      return
    }
    let path = url.path
    if path == "/index.html" {
      let html = """
      <!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline' 'wasm-unsafe-eval' mesm:; connect-src mesm:;"><script>
      window.__mesmReadBase64 = function(p) {
        var rel = String(p).replace(/^\\/+/, '');
        if (!rel || rel.indexOf('..') >= 0) return '';
        var xhr = new XMLHttpRequest();
        xhr.open('GET', 'mesm://local/b64/' + rel, false);
        xhr.send();
        return xhr.status === 200 ? xhr.responseText : '';
      };
      </script><script src="mesm://local/mesm.bundle.js"></script></head><body></body></html>
      """.data(using: .utf8)!
      let resp = HTTPURLResponse(
        url: url,
        statusCode: 200,
        httpVersion: nil,
        headerFields: ["Content-Type": "text/html; charset=utf-8"]
      )!
      urlSchemeTask.didReceive(resp)
      urlSchemeTask.didReceive(html)
      urlSchemeTask.didFinish()
      return
    }
    if path == "/mesm.bundle.js" {
      if let data = try? Data(contentsOf: glue) {
        let resp = HTTPURLResponse(
          url: url,
          statusCode: 200,
          httpVersion: nil,
          headerFields: ["Content-Type": "application/javascript; charset=utf-8"]
        )!
        urlSchemeTask.didReceive(resp)
        urlSchemeTask.didReceive(data)
        urlSchemeTask.didFinish()
        return
      }
    }
    if path.hasPrefix("/b64/") {
      var rel = String(path.dropFirst(5))
      while rel.hasPrefix("/") { rel.removeFirst() }
      if !rel.isEmpty && !rel.contains(".."), let b64 = cachedBase64(rel: rel) {
        let resp = HTTPURLResponse(
          url: url,
          statusCode: 200,
          httpVersion: nil,
          headerFields: ["Content-Type": "text/plain; charset=us-ascii"]
        )!
        urlSchemeTask.didReceive(resp)
        urlSchemeTask.didReceive(b64)
        urlSchemeTask.didFinish()
        return
      }
    }
    let resp = HTTPURLResponse(url: url, statusCode: 404, httpVersion: nil, headerFields: nil)!
    urlSchemeTask.didReceive(resp)
    urlSchemeTask.didFinish()
  }

  func webView(_ webView: WKWebView, stop urlSchemeTask: WKURLSchemeTask) {}
}

@MainActor
private final class MesmTimeoutGate {
  var settled = false
}

@MainActor
private final class MesmWebViewEngine: NSObject, WKNavigationDelegate {
  static let shared = MesmWebViewEngine()
  private struct Job {
    let id: UUID
    let sentence: String
    let voice: String
    let rate: Double
    let assets: URL
    let glue: URL
    let flag: MesmCancelFlag
    let cont: CheckedContinuation<[Float], Error>
  }

  private var webView: WKWebView?
  private var loadedAssets: URL?
  private var loadedGlue: URL?
  private var pageReady = false
  private var loadWaiters: [CheckedContinuation<Void, Error>] = []
  private var highQueue: [Job] = []
  private var normalQueue: [Job] = []
  private var activeJobId: UUID?
  private var activeVoice = ""
  private var processing = false
  private var backoffUntil: Date?
  private var fgObserver: NSObjectProtocol?

  override init() {
    super.init()
    #if os(iOS)
      fgObserver = NotificationCenter.default.addObserver(
        forName: UIApplication.willEnterForegroundNotification,
        object: nil,
        queue: .main
      ) { [weak self] _ in
        Task { @MainActor in
          self?.backoffUntil = nil
        }
      }
    #endif
  }

  func synthesize(
    sentence: String,
    voice: String,
    rate: Double,
    assets: URL,
    glue: URL,
    highPriority: Bool,
    flag: MesmCancelFlag
  ) async throws -> [Float] {
    if flag.isCancelled || Task.isCancelled { throw CancellationError() }
    if let until = backoffUntil, Date() < until {
      throw MesmWebViewFallbackError.unavailable
    }
    let jobId = UUID()
    return try await withTaskCancellationHandler(operation: {
      try await withCheckedThrowingContinuation { (cont: CheckedContinuation<[Float], Error>) in
        if flag.isCancelled {
          cont.resume(throwing: CancellationError())
          return
        }
        let job = Job(
          id: jobId,
          sentence: sentence,
          voice: voice,
          rate: rate,
          assets: assets,
          glue: glue,
          flag: flag,
          cont: cont
        )
        if highPriority {
          highQueue.append(job)
        } else {
          normalQueue.append(job)
        }
        drainIfNeeded()
      }
    }, onCancel: {
      flag.cancel()
      Task { @MainActor [weak self] in
        self?.cancelQueued(jobId)
      }
    })
  }

  private func cancelQueued(_ id: UUID) {
    if let idx = highQueue.firstIndex(where: { $0.id == id }) {
      let job = highQueue.remove(at: idx)
      job.cont.resume(throwing: CancellationError())
      return
    }
    if let idx = normalQueue.firstIndex(where: { $0.id == id }) {
      let job = normalQueue.remove(at: idx)
      job.cont.resume(throwing: CancellationError())
    }
  }

  private func drainIfNeeded() {
    guard !processing else { return }
    let next: Job?
    if !highQueue.isEmpty {
      next = highQueue.removeFirst()
    } else if !normalQueue.isEmpty {
      next = normalQueue.removeFirst()
    } else {
      next = nil
    }
    guard let job = next else { return }
    if job.flag.isCancelled {
      job.cont.resume(throwing: CancellationError())
      drainIfNeeded()
      return
    }
    processing = true
    activeJobId = job.id
    Task { @MainActor [weak self] in
      guard let self else {
        job.cont.resume(throwing: CancellationError())
        return
      }
      do {
        let samples = try await self.runJob(job)
        if job.flag.isCancelled {
          job.cont.resume(throwing: CancellationError())
        } else {
          job.cont.resume(returning: samples)
        }
      } catch {
        job.cont.resume(throwing: error)
      }
      self.activeJobId = nil
      self.processing = false
      self.drainIfNeeded()
    }
  }

  private func resetWebView(backoffSeconds: TimeInterval?, error: Error) {
    pageReady = false
    activeVoice = ""
    let waiters = loadWaiters
    loadWaiters.removeAll()
    for w in waiters { w.resume(throwing: error) }
    webView?.navigationDelegate = nil
    webView?.stopLoading()
    webView = nil
    loadedAssets = nil
    loadedGlue = nil
    if let backoffSeconds {
      backoffUntil = Date().addingTimeInterval(backoffSeconds)
    }
  }

  private func ensureLoaded(assets: URL, glue: URL) async throws -> WKWebView {
    if let wv = webView, pageReady, loadedAssets == assets, loadedGlue == glue {
      return wv
    }
    if webView == nil || loadedAssets != assets || loadedGlue != glue {
      resetWebView(backoffSeconds: nil, error: MesmWebViewFallbackError.unavailable)
      let cfg = WKWebViewConfiguration()
      cfg.websiteDataStore = .nonPersistent()
      #if os(iOS)
        cfg.allowsInlineMediaPlayback = true
        cfg.mediaTypesRequiringUserActionForPlayback = .all
      #endif
      cfg.setURLSchemeHandler(MesmSchemeHandler(assets: assets, glue: glue), forURLScheme: "mesm")
      let wv = WKWebView(frame: CGRect(x: 0, y: 0, width: 1, height: 1), configuration: cfg)
      wv.navigationDelegate = self
      webView = wv
      loadedAssets = assets
      loadedGlue = glue
      pageReady = false
      wv.load(URLRequest(url: URL(string: "mesm://local/index.html")!))
    }
    guard let wv = webView else { throw MesmWebViewFallbackError.unavailable }
    if pageReady { return wv }
    try await withTimeout(seconds: 6.0) { [weak self] in
      try await withCheckedThrowingContinuation { (cont: CheckedContinuation<Void, Error>) in
        guard let self else {
          cont.resume(throwing: MesmWebViewFallbackError.unavailable)
          return
        }
        if self.pageReady {
          cont.resume(returning: ())
          return
        }
        self.loadWaiters.append(cont)
      }
    }
    guard let readyWv = webView, pageReady else { throw MesmWebViewFallbackError.unavailable }
    return readyWv
  }

  private func runJob(_ job: Job) async throws -> [Float] {
    if job.flag.isCancelled { throw CancellationError() }
    if let until = backoffUntil, Date() < until {
      throw MesmWebViewFallbackError.unavailable
    }
    let wv: WKWebView
    do {
      wv = try await ensureLoaded(assets: job.assets, glue: job.glue)
    } catch {
      resetWebView(backoffSeconds: 15.0, error: MesmWebViewFallbackError.timedOut)
      throw MesmWebViewFallbackError.timedOut
    }
    if job.flag.isCancelled { throw CancellationError() }
    let speed = max(0.5, min(3.0, job.rate))
    let isColdVoice = activeVoice != job.voice
    let timeoutSec: Double = isColdVoice ? 6.0 : 3.5
    let b64: String
    do {
      b64 = try await withTimeout(seconds: timeoutSec) {
        let raw = try await wv.callAsyncJavaScript(
          "MesmNative.selectVoice(v); return await MesmNative.synthBase64(v, t, s);",
          arguments: ["v": job.voice, "t": job.sentence, "s": speed],
          in: nil,
          contentWorld: .page
        )
        return raw as? String ?? ""
      }
    } catch is CancellationError {
      throw CancellationError()
    } catch let err as MesmWebViewFallbackError {
      resetWebView(backoffSeconds: 15.0, error: err)
      throw err
    } catch {
      resetWebView(backoffSeconds: 15.0, error: MesmWebViewFallbackError.failed(error.localizedDescription))
      throw MesmWebViewFallbackError.failed(error.localizedDescription)
    }
    activeVoice = job.voice
    if job.flag.isCancelled { throw CancellationError() }
    if b64.isEmpty { return [] }
    guard let data = Data(base64Encoded: b64), data.count >= 4 else {
      throw MesmDeckError.noAudio(String(job.sentence.prefix(60)))
    }
    let count = data.count / MemoryLayout<Float>.size
    return data.withUnsafeBytes { raw in
      Array(raw.bindMemory(to: Float.self).prefix(count))
    }
  }

  private func withTimeout<T: Sendable>(
    seconds: Double,
    operation: @escaping @MainActor () async throws -> T
  ) async throws -> T {
    try await withCheckedThrowingContinuation { (cont: CheckedContinuation<T, Error>) in
      let gate = MesmTimeoutGate()
      let timeoutTask = Task { @MainActor in
        try? await Task.sleep(nanoseconds: UInt64(max(0.1, seconds) * 1_000_000_000))
        guard !Task.isCancelled, !gate.settled else { return }
        gate.settled = true
        cont.resume(throwing: MesmWebViewFallbackError.timedOut)
      }
      Task { @MainActor in
        do {
          let val = try await operation()
          timeoutTask.cancel()
          guard !gate.settled else { return }
          gate.settled = true
          cont.resume(returning: val)
        } catch {
          timeoutTask.cancel()
          guard !gate.settled else { return }
          gate.settled = true
          cont.resume(throwing: error)
        }
      }
    }
  }

  func webView(
    _ webView: WKWebView,
    decidePolicyFor navigationAction: WKNavigationAction,
    decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void
  ) {
    if let url = navigationAction.request.url, url.scheme == "mesm", url.host == "local" {
      decisionHandler(.allow)
    } else {
      decisionHandler(.cancel)
    }
  }

  func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
    guard webView === self.webView else { return }
    pageReady = true
    let waiters = loadWaiters
    loadWaiters.removeAll()
    for w in waiters { w.resume(returning: ()) }
  }

  func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
    guard webView === self.webView else { return }
    resetWebView(backoffSeconds: 15.0, error: MesmWebViewFallbackError.failed(error.localizedDescription))
  }

  func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
    guard webView === self.webView else { return }
    resetWebView(backoffSeconds: 15.0, error: MesmWebViewFallbackError.failed(error.localizedDescription))
  }

  func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
    guard webView === self.webView else { return }
    resetWebView(backoffSeconds: 15.0, error: MesmWebViewFallbackError.terminated)
  }
}

final class MesmDeckSynthesizer: @unchecked Sendable {
  static let shared = MesmDeckSynthesizer()

  private let lock = NSLock()
  private let cond = NSCondition()
  private var highPriorityPending: [@Sendable () -> Void] = []
  private var pending: [@Sendable () -> Void] = []
  private var threadStarted = false
  private var ctx: JSContext?
  private var lastError = ""
  private var rotationIndex = 0
  private var assignedVoice: [String: String] = [:]

  private func locateBundle() -> (assets: URL, glue: URL)? {
    let fm = FileManager.default
    let candidates: [(URL, URL)] = [
      (
        Bundle.main.bundleURL.appendingPathComponent("assets/mesm", isDirectory: true),
        Bundle.main.bundleURL.appendingPathComponent("assets/mesm-glue/mesm.bundle.js")
      ),
      (
        (Bundle.main.resourceURL ?? Bundle.main.bundleURL).appendingPathComponent("assets/mesm", isDirectory: true),
        (Bundle.main.resourceURL ?? Bundle.main.bundleURL).appendingPathComponent("assets/mesm-glue/mesm.bundle.js")
      ),
    ]
    for (assets, glue) in candidates {
      let model = assets.appendingPathComponent("v3/models/v3.pdn").path
      let wasm = assets.appendingPathComponent("v3/engine/pdn.wasm").path
      if fm.fileExists(atPath: model) && fm.fileExists(atPath: wasm) && fm.fileExists(atPath: glue.path) {
        return (assets, glue)
      }
    }
    return nil
  }

  func isAvailable() -> Bool {
    locateBundle() != nil
  }

  func availableVoices() -> [String] {
    guard let located = locateBundle() else { return [] }
    let fm = FileManager.default
    var out = ["heart"]
    let pvWasm = located.assets.appendingPathComponent("pv/engine/pdn.wasm").path
    if fm.fileExists(atPath: pvWasm) {
      for v in MesmDeckCast.compact where v != "heart" {
        if fm.fileExists(atPath: located.assets.appendingPathComponent("voices/\(v).pdn").path) {
          out.append(v)
        }
      }
    }
    return out
  }

  func resolveVoice(itemId: String, requested: String) -> String {
    let avail = availableVoices()
    guard !avail.isEmpty else { return "heart" }
    let norm = MesmDeckCast.normalized(requested)
    if norm != "auto" {
      return avail.contains(norm) ? norm : "heart"
    }
    lock.lock(); defer { lock.unlock() }
    if !itemId.isEmpty, let kept = assignedVoice[itemId], avail.contains(kept) {
      return kept
    }
    let chosen = avail[rotationIndex % avail.count]
    rotationIndex += 1
    if !itemId.isEmpty {
      if assignedVoice.count >= 64 { assignedVoice.removeAll(keepingCapacity: true) }
      assignedVoice[itemId] = chosen
    }
    return chosen
  }

  func resetRotation() {
    lock.lock(); assignedVoice.removeAll(); rotationIndex = 0; lock.unlock()
  }

  private func ensureThread() {
    lock.lock(); defer { lock.unlock() }
    if threadStarted { return }
    threadStarted = true
    let t = Thread { [weak self] in
      guard let self else { return }
      while true {
        self.cond.lock()
        while self.highPriorityPending.isEmpty && self.pending.isEmpty { self.cond.wait() }
        let job = !self.highPriorityPending.isEmpty
          ? self.highPriorityPending.removeFirst()
          : self.pending.removeFirst()
        self.cond.unlock()
        job()
      }
    }
    t.name = "choir.autoradio3.mesm"
    t.qualityOfService = .userInitiated
    t.start()
  }

  private func enqueue(highPriority: Bool = false, _ task: @escaping @Sendable () -> Void) {
    cond.lock()
    if highPriority {
      highPriorityPending.append(task)
    } else {
      pending.append(task)
    }
    cond.signal()
    cond.unlock()
  }

  private func synthSentenceAsync(
    _ sentence: String,
    voice: String,
    rate: Double,
    assets: URL,
    glue: URL,
    highPriority: Bool,
    flag: MesmCancelFlag
  ) async throws -> [Float] {
    if flag.isCancelled || Task.isCancelled { throw CancellationError() }
    // Primary path: offline WKWebView WebContent process with WebKit WASM JIT
    // (28-92 ms per sentence, ~60x faster and cooler than non-JIT JSContext).
    // Automatically falls back to in-process JSContext if WebContent suspends
    // or terminates while backgrounded.
    do {
      return try await MesmWebViewEngine.shared.synthesize(
        sentence: sentence,
        voice: voice,
        rate: rate,
        assets: assets,
        glue: glue,
        highPriority: highPriority,
        flag: flag
      )
    } catch is CancellationError {
      throw CancellationError()
    } catch let e as MesmDeckError {
      throw e
    } catch is MesmWebViewFallbackError {
      if flag.isCancelled || Task.isCancelled { throw CancellationError() }
    } catch {
      if flag.isCancelled || Task.isCancelled { throw CancellationError() }
    }

    ensureThread()
    return try await withCheckedThrowingContinuation { cont in
      enqueue(highPriority: highPriority) { [self] in
        if flag.isCancelled { cont.resume(throwing: CancellationError()); return }
        do {
          let raw = try synthSentenceOnThread(
            sentence,
            voice: voice,
            rate: rate,
            assets: assets,
            glue: glue,
            cancelled: { flag.isCancelled }
          )
          if flag.isCancelled { cont.resume(throwing: CancellationError()); return }
          cont.resume(returning: raw)
        } catch {
          cont.resume(throwing: error)
        }
      }
    }
  }

  private func scriptString(_ text: String) -> String {
    if let d = try? JSONSerialization.data(withJSONObject: [text], options: []),
       let s = String(data: d, encoding: .utf8), s.count >= 2 {
      return String(s.dropFirst().dropLast())
    }
    return "\"\""
  }

  private func createContext(assets: URL, glue: URL) throws {
    let ctx = JSContext()!
    ctx.exceptionHandler = { [weak self] _, e in self?.lastError = e?.toString() ?? "JS exception" }
    let read: @convention(block) (String) -> String = { path in
      var rel = path
      while rel.hasPrefix("/") { rel.removeFirst() }
      if rel.isEmpty || rel.contains("..") { return "" }
      let file = assets.appendingPathComponent(rel)
      guard let data = try? Data(contentsOf: file) else { return "" }
      return data.base64EncodedString()
    }
    ctx.setObject(unsafeBitCast(read, to: JSValue.self), forKeyedSubscript: "__mesmReadBase64" as NSString)
    let source = try String(contentsOf: glue, encoding: .utf8)
    lastError = ""
    ctx.evaluateScript(source)
    if !lastError.isEmpty {
      let e = lastError; lastError = ""
      throw MesmDeckError.script(e)
    }
    self.ctx = ctx
  }

  private func resetContext() { ctx = nil; lastError = "" }

  private func pump(_ ctx: JSContext, timeout: TimeInterval, cancelled: @escaping @Sendable () -> Bool) throws -> JSValue? {
    let deadline = Date().addingTimeInterval(timeout)
    while Date() < deadline {
      if cancelled() { throw CancellationError() }
      if let busy = ctx.evaluateScript("globalThis.__mesmBusy"), busy.isBoolean, busy.toBool() == false {
        if let e = ctx.evaluateScript("globalThis.__mesmErr"), !e.isNull, !e.isUndefined {
          throw MesmDeckError.script(e.toString() ?? "unknown error")
        }
        return ctx.evaluateScript("globalThis.__mesmOut")
      }
      if let e = ctx.evaluateScript("globalThis.__mesmErr"), !e.isNull, !e.isUndefined, let s = e.toString(), !s.isEmpty {
        throw MesmDeckError.script(s)
      }
      RunLoop.current.run(until: Date().addingTimeInterval(0.005))
    }
    throw MesmDeckError.timedOut("synthesize")
  }

  private func synthSentenceOnThread(
    _ sentence: String,
    voice: String,
    rate: Double,
    assets: URL,
    glue: URL,
    cancelled: @escaping @Sendable () -> Bool
  ) throws -> [Float] {
    if cancelled() { throw CancellationError() }
    if ctx == nil { try createContext(assets: assets, glue: glue) }
    guard let ctx else { throw MesmDeckError.script("missing JSContext") }
    let vJSON = scriptString(voice)
    let tJSON = scriptString(sentence)
    let speed = max(0.5, min(3.0, rate))
    let evicted = ctx.evaluateScript("MesmNative.selectVoice(\(vJSON))")
    if !lastError.isEmpty { let e = lastError; lastError = ""; resetContext(); throw MesmDeckError.script(e) }
    if evicted?.isBoolean == true, evicted?.toBool() == true {
      JSGarbageCollect(ctx.jsGlobalContextRef)
    }
    let script = """
    globalThis.__mesmErr = null; globalThis.__mesmOut = null; globalThis.__mesmBusy = true;
    MesmNative.synthBase64(\(vJSON), \(tJSON), \(speed)).then(
      b64 => { globalThis.__mesmOut = b64; globalThis.__mesmBusy = false; },
      e => { globalThis.__mesmErr = String(e && e.stack || e); globalThis.__mesmBusy = false; }
    );
    """
    ctx.evaluateScript(script)
    if !lastError.isEmpty { let e = lastError; lastError = ""; resetContext(); throw MesmDeckError.script(e) }
    let out: JSValue?
    do { out = try pump(ctx, timeout: 90, cancelled: cancelled) }
    catch is CancellationError {
      // Only wipe JSContext if the JS promise is genuinely still busy; if it
      // already finished synchronously, keep the loaded models warm.
      if ctx.evaluateScript("globalThis.__mesmBusy")?.toBool() == true {
        resetContext()
      }
      throw CancellationError()
    }
    catch { resetContext(); throw error }
    if cancelled() { throw CancellationError() }
    guard let b64 = out?.toString() else { throw MesmDeckError.noAudio(String(sentence.prefix(60))) }
    if b64.isEmpty { return [] }
    guard let data = Data(base64Encoded: b64), data.count >= 4 else {
      throw MesmDeckError.noAudio(String(sentence.prefix(60)))
    }
    let count = data.count / MemoryLayout<Float>.size
    return data.withUnsafeBytes { raw in
      Array(raw.bindMemory(to: Float.self).prefix(count))
    }
  }

  static func splitSentences(_ text: String) -> [String] {
    MesmDeckText.splitSentences(text)
  }

  static func chunkSentences(_ text: String) -> [String] {
    MesmDeckText.chunkSentences(text)
  }

  static func estimateSpeechSeconds(_ text: String) -> Double {
    MesmDeckText.estimateSpeechSeconds(text)
  }

  // Stream one sentence per 24 kHz WAV segment using global sentence indices for
  // silence trimming (eliminating inter-chunk double-silence seams and coarse-batch
  // underruns) and honoring waitForDemand backpressure so synthesis sleeps when
  // buffered ahead or paused instead of heating the phone.
  func synthesizeStreaming(
    itemId: String,
    text: String,
    voice: String,
    rate: Double = 1.0,
    startSentence: Int = 0,
    waitForDemand: @escaping @Sendable () async -> Bool = { true },
    onChunk: @escaping @Sendable (Int, Int, URL, Double) -> Void
  ) async throws {
    guard let located = locateBundle() else {
      throw MesmDeckError.resourcesMissing("assets/mesm or assets/mesm-glue/mesm.bundle.js")
    }
    let voiceID = resolveVoice(itemId: itemId, requested: voice)
    let profile = MesmDeckProfile.forVoice(voiceID)
    let sentences = MesmDeckText.splitSentences(text)
    guard !sentences.isEmpty else { throw MesmDeckError.noAudio("empty text") }
    let totalSentences = sentences.count
    guard startSentence < totalSentences else { return }
    let hasWords = sentences.contains { MesmDeckText.hasWords($0) }
    ensureThread()
    let flag = MesmCancelFlag()
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("autoradio-deck", isDirectory: true)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)

    // Dispatch one sentence at a time so high-priority voice previews can preempt
    // immediately after the current sentence (~300ms) instead of waiting for the full article.
    try await withTaskCancellationHandler(operation: {
      if Task.isCancelled || flag.isCancelled { throw CancellationError() }
      var anySounded = startSentence > 0
      var silentRun = 0
      for sentenceIndex in startSentence..<totalSentences {
        if Task.isCancelled || flag.isCancelled { throw CancellationError() }
        if sentenceIndex > 0 {
          let proceed = await waitForDemand()
          if !proceed || Task.isCancelled || flag.isCancelled { throw CancellationError() }
        }
        let sentence = sentences[sentenceIndex]
        if !MesmDeckText.hasWords(sentence) { continue }
        let raw = try await synthSentenceAsync(
          sentence,
          voice: voiceID,
          rate: rate,
          assets: located.assets,
          glue: located.glue,
          highPriority: false,
          flag: flag
        )
        if Task.isCancelled || flag.isCancelled { throw CancellationError() }
        if MesmDeckText.firstLoud(raw) == nil {
          silentRun += 1
          if silentRun >= 3 { throw MesmDeckError.noAudio("three silent sentences") }
          continue
        }
        silentRun = 0
        anySounded = true
        let shaped = MesmDeckText.joinSentence(
          raw,
          index: sentenceIndex,
          last: sentenceIndex == totalSentences - 1,
          profile: profile
        )
        if !shaped.isEmpty {
          let file = dir.appendingPathComponent("mesm-chunk-\(UUID().uuidString).wav")
          try MesmDeckText.encodeWav16(shaped).write(to: file, options: .atomic)
          if Task.isCancelled || flag.isCancelled {
            try? FileManager.default.removeItem(at: file)
            throw CancellationError()
          }
          let seconds = Double(shaped.count) / Double(MesmDeckText.sampleRate)
          onChunk(sentenceIndex, totalSentences, file, seconds)
        }
      }
      if hasWords && !anySounded { throw MesmDeckError.noAudio("silent output") }
    }, onCancel: { flag.cancel() })
  }

  func synthesizeToWav(
    itemId: String,
    text: String,
    voice: String,
    rate: Double = 1.0,
    highPriority: Bool = false,
    sentenceIndex: Int = 0,
    totalSentences: Int? = nil
  ) async throws -> URL {
    guard let located = locateBundle() else {
      throw MesmDeckError.resourcesMissing("assets/mesm or assets/mesm-glue/mesm.bundle.js")
    }
    let voiceID = resolveVoice(itemId: itemId, requested: voice)
    let profile = MesmDeckProfile.forVoice(voiceID)
    let sentences = MesmDeckText.splitSentences(text)
    guard !sentences.isEmpty else { throw MesmDeckError.noAudio("empty text") }
    let effectiveTotal = max(totalSentences ?? (sentenceIndex + sentences.count), sentenceIndex + sentences.count)
    let hasWords = sentences.contains { MesmDeckText.hasWords($0) }
    ensureThread()
    let flag = MesmCancelFlag()

    let pcm: [Float] = try await withTaskCancellationHandler(operation: {
      if Task.isCancelled || flag.isCancelled { throw CancellationError() }
      var joined: [Float] = []
      var sounded = false
      var silentRun = 0
      for (index, sentence) in sentences.enumerated() {
        if Task.isCancelled || flag.isCancelled { throw CancellationError() }
        if !MesmDeckText.hasWords(sentence) { continue }
        let raw = try await synthSentenceAsync(
          sentence,
          voice: voiceID,
          rate: rate,
          assets: located.assets,
          glue: located.glue,
          highPriority: highPriority,
          flag: flag
        )
        if Task.isCancelled || flag.isCancelled { throw CancellationError() }
        if MesmDeckText.firstLoud(raw) == nil {
          silentRun += 1
          if silentRun >= 3 { throw MesmDeckError.noAudio("three silent sentences") }
          continue
        }
        silentRun = 0
        sounded = true
        let globalIdx = sentenceIndex + index
        let shaped = MesmDeckText.joinSentence(
          raw,
          index: globalIdx,
          last: globalIdx == effectiveTotal - 1,
          profile: profile
        )
        joined.append(contentsOf: shaped)
      }
      if hasWords && !sounded { throw MesmDeckError.noAudio("silent output") }
      return joined
    }, onCancel: { flag.cancel() })

    guard !pcm.isEmpty else { throw MesmDeckError.noAudio("empty pcm") }
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("autoradio-deck", isDirectory: true)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    let file = dir.appendingPathComponent("mesm-\(UUID().uuidString).wav")
    try MesmDeckText.encodeWav16(pcm).write(to: file, options: .atomic)
    return file
  }
}
