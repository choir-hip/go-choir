import UIKit
import CryptoKit

struct StudioDoc: Codable, Equatable {
  var title: String
  var lede: String
  var caption: String
  var chartFirst: Bool
  var compact: Bool
}

struct StudioUpstream: Codable {
  var version: Int
  var doc: StudioDoc
}

struct StudioBranch: Codable {
  var owner: String
  var version: Int
  var baseVersion: Int
  var doc: StudioDoc
}

struct StudioProposal: Codable {
  var id: Int
  var owner: String
  var status: String
  var baseVersion: Int
  var doc: StudioDoc
  var message: String?
}

struct StudioState: Codable {
  var client: String
  var upstream: StudioUpstream
  var branch: StudioBranch?
  var proposal: StudioProposal?
}

struct StudioErrorResponse: Codable {
  var error: String
  var message: String?
  var branchBase: Int?
  var upstreamVersion: Int?
  var state: StudioState?
}

struct StudioSnapshot: Codable {
  var state: StudioState?
  var frame: Data?
  var offlinePending: Bool
}

private final class StudioPlotFixture {
  let bridge: ExactSduiSessionBridge
  let tree: ExactSduiTreeView
  init?(data: Data, days: Int) {
    guard data.count > 0 && data.count <= 65536 else { return nil }
    bridge = ExactSduiSessionBridge(sessionId: 1, envelopeDigest: 0, viewportHeight: 260)
    tree = ExactSduiTreeView(profile: .sandboxed, bridge: bridge, arenaId: 2)
    let hash = SHA256.hash(data: data).prefix(8).reduce(UInt64(0)) { ($0 << 8) | UInt64($1) }
    guard bridge.mountSandboxedWidget(arenaId: 2, messageId: 1, widgetHash: hash, frame: data, fallback: "Unavailable") == 0 else { return nil }
    guard bridge.setWidgetNumberCell(arenaId: 2, cellIndex: 0, value: Double(days)) == 0 else { return nil }
    guard tree.refreshFromBridge() else { return nil }
  }
}

private final class StudioBox: UIView {
  var onMove: (() -> Void)?
  var onSized: (() -> Void)?
  private var sized = false
  override func didMoveToWindow() { super.didMoveToWindow(); onMove?() }
  override func layoutSubviews() {
    super.layoutSubviews()
    if !sized, bounds.width > 0, bounds.height > 0 { sized = true; onSized?() }
  }
}

@objc(K26Renderer) public final class K26Renderer: NSObject {
  @objc public let content: UIView
  private let box: StudioBox
  @objc public var onEvent: ((String, String) -> Void)?

  private let keyExpected = "plot"
  private let dir = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
  private let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
  private var key = ""
  private var bound = false
  private var booted = false
  private var client: String { ProcessInfo.processInfo.environment["CARRIER_CLIENT"] ?? "iphone" }
  private var baseURL: String { ProcessInfo.processInfo.environment["CARRIER_URL"] ?? "http://127.0.0.1:18950" }
  private var log = [String]()
  private var lastSeq = "0"
  private var lastTitleProp = ""
  private var lastLedeProp = ""
  private var lastCaptionProp = ""
  private var lastChartFirstProp = ""
  private var lastCompactProp = ""
  private var latestTitle = ""
  private var latestLede = ""
  private var latestCaption = ""
  private var latestChartFirst = "false"
  private var latestCompact = "false"
  private var latestBaseVersion = "0"
  private var activeState: StudioState?
  private var frameData: Data?
  private var chartTree: UIView?
  private var offlinePending = false
  private var controlTimer: Timer?
  private var commandStartMs = 0

  override init() {
    box = StudioBox()
    content = box
    super.init()
    box.onMove = { [weak self] in self?.moved() }
    box.onSized = { [weak self] in self?.boot() }
  }

  private var logURL: URL { dir.appendingPathComponent("studio-\(client).txt") }
  private var snapshotURL: URL { support.appendingPathComponent("studio-v1-\(client).json") }

  private func nowMs() -> Int { Int((Date().timeIntervalSince1970 * 1000).rounded()) }
  private func appendLog(_ line: String) {
    let ms = nowMs()
    log.append("ms=\(ms) pid=\(ProcessInfo.processInfo.processIdentifier) client=\(client) \(line)")
    try? log.joined(separator: "\n").write(to: logURL, atomically: true, encoding: .utf8)
  }

  private func send(_ name: String, _ value: String) {
    onEvent?(name, value)
  }

  private func moved() {
    box.onMove = nil
    if booted { return }
  }

  private func boot() {
    guard !booted, !key.isEmpty else { return }
    booted = true
    if ProcessInfo.processInfo.environment["STUDIO_RESET"] == "1" {
      try? FileManager.default.removeItem(at: snapshotURL)
    }
    appendLog("boot key=\(key) baseSet=\(!baseURL.isEmpty)")
    loadLocal()
    if activeState != nil {
      emitAll()
      send("status", "Restored local data")
    }
    startControlPollIfNeeded()
    if offlinePending, let b = activeState?.branch {
      appendLog("boot syncing offline fork base=\(b.baseVersion)")
      postBranch(doc: b.doc, rebase: false, baseHint: String(b.baseVersion), reason: "sync", creatingFromOffline: true)
    } else {
      loadRemote(reason: "boot")
    }
  }

  private func loadLocal() {
    guard let data = try? Data(contentsOf: snapshotURL),
      let snap = try? JSONDecoder().decode(StudioSnapshot.self, from: data)
    else {
      appendLog("restore none")
      return
    }
    activeState = snap.state
    frameData = snap.frame
    offlinePending = snap.offlinePending
    if let frame = snap.frame { installChart(frame) }
    appendLog("restore local state=\(snap.state != nil) frame=\(snap.frame?.count ?? 0) offlinePending=\(snap.offlinePending)")
  }

  private func saveLocal() {
    do {
      try FileManager.default.createDirectory(at: support, withIntermediateDirectories: true)
      let snap = StudioSnapshot(state: activeState, frame: frameData, offlinePending: offlinePending)
      try JSONEncoder().encode(snap).write(to: snapshotURL, options: [.atomic, .completeFileProtection])
    } catch {
      appendLog("save local failed \(error.localizedDescription)")
    }
  }

  private func installChart(_ data: Data) {
    guard let fixture = StudioPlotFixture(data: data, days: 3) else {
      appendLog("plot mount failed bytes=\(data.count)")
      return
    }
    chartTree?.removeFromSuperview()
    chartTree = fixture.tree
    fixture.tree.frame = box.bounds
    fixture.tree.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    box.addSubview(fixture.tree)
  }

  private func emitAll() {
    guard let st = activeState else { return }
    let doc = st.branch?.doc ?? st.upstream.doc
    send("loadedTitle", doc.title)
    send("loadedLede", doc.lede)
    send("loadedCaption", doc.caption)
    send("loadedChartFirst", doc.chartFirst ? "true" : "false")
    send("loadedCompact", doc.compact ? "true" : "false")
    send("loadedBase", st.branch.map { String($0.baseVersion) } ?? "0")
    send("upstreamTitle", st.upstream.doc.title)
    send("upstreamLede", st.upstream.doc.lede)
    send("upstreamCaption", st.upstream.doc.caption)
    send("upstreamChartFirst", st.upstream.doc.chartFirst ? "true" : "false")
    send("upstreamCompact", st.upstream.doc.compact ? "true" : "false")
    send("upstreamVersion", String(st.upstream.version))
    let ps = st.proposal.map { p in
      p.status + ((p.message ?? "").isEmpty ? "" : " · \(p.message!)")
    } ?? "none"
    send("proposalState", ps)
    appendLog("emitState title=\(doc.title) base=\(st.branch.map { String($0.baseVersion) } ?? "0") upstream=\(st.upstream.version) proposal=\(ps)")
  }

  private func setStatus(_ status: String) {
    appendLog("status \(status)")
    send("status", status)
  }

  private func applyState(_ st: StudioState, status: String, offline: Bool = false) {
    activeState = st
    offlinePending = offline
    saveLocal()
    emitAll()
    appendLog("stateApplied docTitle=\(st.branch?.doc.title ?? st.upstream.doc.title) base=\(st.branch.map { String($0.baseVersion) } ?? "0") upstream=\(st.upstream.version)")
    setStatus(status)
    if commandStartMs > 0 {
      appendLog("commandDone msDelta=\(nowMs() - commandStartMs)")
      commandStartMs = 0
    }
    scheduleRecord("state")
  }

  private func request(_ method: String, _ path: String, json: [String: Any]? = nil, completion: @escaping (Int, Data?, Error?) -> Void) {
    guard let url = URL(string: baseURL + path) else {
      completion(-1, nil, NSError(domain: "studio", code: -1))
      return
    }
    var req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 4)
    req.httpMethod = method
    if let json, let data = try? JSONSerialization.data(withJSONObject: json) {
      req.httpBody = data
      req.setValue("application/json", forHTTPHeaderField: "Content-Type")
    }
    URLSession.shared.dataTask(with: req) { data, response, error in
      let status = (response as? HTTPURLResponse)?.statusCode ?? -1
      DispatchQueue.main.async { completion(status, data, error) }
    }.resume()
  }

  private func fetchFrame(_ completion: @escaping (Data?) -> Void) {
    request("GET", "/frame") { [weak self] status, data, error in
      if error == nil, status == 200, let data, !data.isEmpty {
        completion(data)
      } else {
        self?.appendLog("frame fetch failed status=\(status) error=\((error as NSError?)?.code ?? 0)")
        completion(nil)
      }
    }
  }

  private func loadRemote(reason: String) {
    appendLog("fetchState start reason=\(reason)")
    request("GET", "/studio/state?client=\(client)") { [weak self] status, data, error in
      guard let self else { return }
      if let error {
        self.appendLog("fetchState error reason=\(reason) code=\((error as NSError).code)")
        self.setStatus(self.activeState == nil ? "Offline · no data" : "Offline · showing local fork")
        self.scheduleRecord("offline")
        return
      }
      guard status == 200, let data, let st = try? JSONDecoder().decode(StudioState.self, from: data) else {
        self.appendLog("fetchState bad status=\(status)")
        self.setStatus("Server error \(status)")
        return
      }
      let finish = {
        let msg: String
        if let b = st.branch {
          msg = "Fork saved · base v\(b.baseVersion) · upstream v\(st.upstream.version)"
        } else {
          msg = "Upstream v\(st.upstream.version) loaded"
        }
        self.applyState(st, status: msg)
      }
      if self.frameData != nil {
        finish()
      } else {
        self.fetchFrame { frame in
          if let frame {
            self.frameData = frame
            self.installChart(frame)
          }
          finish()
        }
      }
    }
  }

  private func docFromProps() -> StudioDoc {
    StudioDoc(
      title: latestTitle,
      lede: latestLede,
      caption: latestCaption,
      chartFirst: latestChartFirst == "true",
      compact: latestCompact == "true"
    )
  }

  private func docDict(_ d: StudioDoc) -> [String: Any] {
    ["title": d.title, "lede": d.lede, "caption": d.caption, "chartFirst": d.chartFirst, "compact": d.compact]
  }

  private func postBranch(doc: StudioDoc, rebase: Bool, baseHint: String, reason: String, creatingFromOffline: Bool = false) {
    appendLog("postBranch start reason=\(reason) rebase=\(rebase) baseHint=\(baseHint)")
    var body: [String: Any] = ["client": client, "doc": docDict(doc)]
    if rebase { body["rebase"] = true }
    if baseHint != "0" && !baseHint.isEmpty { body["baseHint"] = baseHint }
    request("POST", "/studio/branch", json: body) { [weak self] status, data, error in
      guard let self else { return }
      if let error {
        self.appendLog("postBranch network reason=\(reason) code=\((error as NSError).code)")
        if let current = self.activeState {
          var st = current
          if var b = st.branch {
            b.version += 1
            b.doc = doc
            if rebase, Int(baseHint) == st.upstream.version { b.baseVersion = st.upstream.version }
            st.branch = b
          } else {
            let base = Int(baseHint) ?? st.upstream.version
            st.branch = StudioBranch(owner: self.client, version: 1, baseVersion: base, doc: doc)
          }
          self.applyState(st, status: "Offline · fork saved locally", offline: true)
        } else {
          self.setStatus("Offline · no data")
        }
        return
      }
      if status == 200, let data, let st = try? JSONDecoder().decode(StudioState.self, from: data) {
        let base = st.branch?.baseVersion ?? 0
        let msg = reason == "merge" ? "Merged upstream v\(st.upstream.version) into fork · base v\(base)" : "Fork saved on this computer · base v\(base)"
        self.applyState(st, status: msg)
        return
      }
      if status == 409, let data, let err = try? JSONDecoder().decode(StudioErrorResponse.self, from: data) {
        self.appendLog("postBranch stale_base reason=\(reason)")
        if let st = err.state {
          self.applyState(st, status: "Stale base · upstream v\(st.upstream.version)")
        } else {
          self.setStatus("Stale base · upstream v\(err.upstreamVersion ?? 0)")
        }
        return
      }
      if status == 403, let data, let err = try? JSONDecoder().decode(StudioErrorResponse.self, from: data) {
        self.setStatus("Refused · \(err.error)")
        self.appendLog("postBranch refused reason=\(reason) err=\(err.error)")
        return
      }
      self.appendLog("postBranch unexpected status=\(status)")
      self.setStatus("Save failed · HTTP \(status)")
    }
  }

  private func postProposal() {
    appendLog("postProposal start")
    request("POST", "/studio/proposal", json: ["client": client]) { [weak self] status, data, error in
      guard let self else { return }
      if let error {
        self.appendLog("postProposal network code=\((error as NSError).code)")
        self.setStatus("Offline · fork kept; not submitted")
        return
      }
      if status == 200, let data, let st = try? JSONDecoder().decode(StudioState.self, from: data) {
        let msg = "Submitted for approval"
        self.applyState(st, status: msg)
        return
      }
      if status == 409, let data, let err = try? JSONDecoder().decode(StudioErrorResponse.self, from: data) {
        self.appendLog("postProposal stale_base")
        if let st = err.state {
          self.applyState(st, status: "Stale base · upstream v\(st.upstream.version)")
        } else {
          self.setStatus("Stale base · upstream v\(err.upstreamVersion ?? 0)")
        }
        return
      }
      self.appendLog("postProposal unexpected status=\(status)")
      self.setStatus("Submit failed · HTTP \(status)")
    }
  }

  @objc public func bindKey(_ key: String) {
    guard !bound else { return }
    bound = true
    self.key = key
    appendLog("bind key=\(key) window=\(box.window != nil)")
    if box.bounds.width > 0 && box.bounds.height > 0 { boot() }
  }

  @objc public func updateCommand(
    _ seq: String, command: String, title: String, lede: String, caption: String,
    chartFirst: String, compact: String, baseVersion: String
  ) {
    latestTitle = title
    latestLede = lede
    latestCaption = caption
    latestChartFirst = chartFirst
    latestCompact = compact
    latestBaseVersion = baseVersion
    if title != lastTitleProp {
      lastTitleProp = title
      appendLog("titleProp title=\(title)")
    }
    if lede != lastLedeProp {
      lastLedeProp = lede
      appendLog("ledeProp lede=\(lede)")
    }
    if caption != lastCaptionProp {
      lastCaptionProp = caption
      appendLog("captionProp caption=\(caption)")
    }
    if chartFirst != lastChartFirstProp {
      lastChartFirstProp = chartFirst
      appendLog("chartFirstProp \(chartFirst)")
    }
    if compact != lastCompactProp {
      lastCompactProp = compact
      appendLog("compactProp \(compact)")
    }
    guard bound else { return }
    if seq != lastSeq {
      lastSeq = seq
      commandStartMs = nowMs()
      appendLog("command \(command) seq=\(seq) msStart=\(commandStartMs)")
      switch command {
      case "refresh":
        if offlinePending, let b = activeState?.branch {
          postBranch(doc: b.doc, rebase: false, baseHint: String(b.baseVersion), reason: "sync")
        } else {
          loadRemote(reason: "refresh")
        }
      case "save": postBranch(doc: docFromProps(), rebase: false, baseHint: baseVersion, reason: "save")
      case "merge": postBranch(doc: docFromProps(), rebase: true, baseHint: baseVersion, reason: "merge")
      case "submit": postProposal()
      default: appendLog("unknown command \(command)")
      }
    }
  }

  private func allViews() -> [UIView] {
    guard let window = box.window else { return [box] }
    var out = [UIView]()
    func walk(_ v: UIView) { out.append(v); for s in v.subviews { walk(s) } }
    walk(window)
    return out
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

  private func findField(_ label: String) -> UITextField? {
    for v in allViews() {
      guard let f = v as? UITextField else { continue }
      if f.accessibilityLabel == label || f.placeholder == label { return f }
    }
    return nil
  }

  private func startControlPollIfNeeded() {
    guard ProcessInfo.processInfo.environment["CARRIER_CONTROL"] == "1" else { return }
    let url = dir.appendingPathComponent("studio-control.txt")
    controlTimer = Timer.scheduledTimer(withTimeInterval: 0.2, repeats: true) { [weak self] _ in
      guard let self, let raw = try? String(contentsOf: url, encoding: .utf8) else { return }
      try? FileManager.default.removeItem(at: url)
      let cmd = raw.trimmingCharacters(in: .whitespacesAndNewlines)
      self.appendLog("control \(cmd)")
      if cmd.hasPrefix("tap:") {
        let title = String(cmd.dropFirst(4))
        if let b = self.findButton(title) {
          self.appendLog("control tap start=\(self.nowMs()) button=\(title)")
          b.sendActions(for: .touchUpInside)
        } else {
          self.appendLog("control tap missing=\(title)")
        }
      } else if cmd.hasPrefix("set:") {
        let rest = String(cmd.dropFirst(4))
        if let split = rest.firstIndex(of: ":") {
          let label = String(rest[..<split])
          let value = String(rest[rest.index(after: split)...])
          if let f = self.findField(label) {
            f.text = value
            f.sendActions(for: .editingChanged)
            self.appendLog("control set field=\(label)")
          } else {
            self.appendLog("control set missing=\(label)")
          }
        }
      } else if cmd.hasPrefix("snap:") {
        self.describeWindow("snap-\(cmd.dropFirst(5))")
        self.captureLatest()
      }
    }
  }

  private func describeWindow(_ phase: String) {
    guard let window = box.window else { return }
    let all = allViews()
    let win = box.convert(box.bounds, to: window)
    appendLog("window phase=\(phase) box=\(win) trait=\(box.traitCollection.preferredContentSizeCategory.rawValue)")
    var idx = 0
    for v in all {
      if let l = v as? UILabel, let text = l.text, !text.isEmpty {
        idx += 1
        appendLog("label phase=\(phase) #\(idx) text=\(text.replacingOccurrences(of: "\n", with: "\\n")) font=\(l.font.pointSize) frame=\(l.convert(l.bounds, to: window))")
      }
    }
    for v in all {
      if let a = v.accessibilityLabel, !a.isEmpty, !(v is UILabel) {
        appendLog("ax phase=\(phase) class=\(type(of: v)) ax=\(a) frame=\(v.convert(v.bounds, to: window))")
      }
      if let f = v as? UITextField {
        appendLog("field phase=\(phase) label=\(f.accessibilityLabel ?? "") text=\(f.text ?? "") frame=\(f.convert(f.bounds, to: window))")
      }
    }
  }

  private func captureLatest() {
    guard let window = box.window, !window.bounds.isEmpty else { return }
    let fmt = UIGraphicsImageRendererFormat()
    fmt.scale = 2
    let img = UIGraphicsImageRenderer(bounds: window.bounds, format: fmt).image { _ in
      window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
    }
    try? img.pngData()?.write(to: dir.appendingPathComponent("studio-event.png"))
    appendLog("capture ms=\(nowMs())")
  }

  private func scheduleRecord(_ phase: String) {
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.35) { [weak self] in
      guard let self else { return }
      self.describeWindow(phase)
      self.captureLatest()
    }
  }
}
