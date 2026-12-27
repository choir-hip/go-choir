import UIKit
import CryptoKit

private struct CarrierSnapshot: Codable {
  let key: String
  let data: Data
  let days: Int
  let label: String
}

private final class CarrierFixture {
  let id: Int
  let bridge: ExactSduiSessionBridge
  let tree: ExactSduiTreeView
  var accepted: Data
  var label: String

  init(id: Int, bridge: ExactSduiSessionBridge, tree: ExactSduiTreeView, data: Data, label: String) {
    self.id = id
    self.bridge = bridge
    self.tree = tree
    self.accepted = data
    self.label = label
  }

  func views(_ v: UIView) -> [UIView] { [v] + v.subviews.flatMap(views) }
  var slider: UISlider? { views(tree).compactMap { $0 as? UISlider }.first }
  var labels: [UILabel] { views(tree).compactMap { $0 as? UILabel } }
  var texts: [String] { labels.compactMap { $0.text } }
  var total: String? {
    texts.first { text in !text.isEmpty && text.allSatisfy { $0.isNumber } }
  }
  var sliderDays: Int { Int((slider?.value ?? 3).rounded()) }

  static func build(id: Int, data: Data, days: Int, label: String) -> (CarrierFixture?, Int32) {
    guard data.count > 0 && data.count <= 65536 else { return (nil, -100) }
    let bridge = ExactSduiSessionBridge(sessionId: UInt64(id), envelopeDigest: 0, viewportHeight: 260)
    let tree = ExactSduiTreeView(profile: .sandboxed, bridge: bridge, arenaId: 2)
    let hash = SHA256.hash(data: data).prefix(8).reduce(UInt64(0)) { ($0 << 8) | UInt64($1) }
    let rc = bridge.mountSandboxedWidget(
      arenaId: 2, messageId: UInt64(id), widgetHash: hash, frame: data, fallback: "Unavailable"
    )
    guard rc == 0 else { return (nil, rc) }
    let cell = bridge.setWidgetNumberCell(arenaId: 2, cellIndex: 0, value: Double(days))
    guard cell == 0 else { return (nil, cell) }
    guard tree.refreshFromBridge() else { return (nil, -101) }
    let fixture = CarrierFixture(id: id, bridge: bridge, tree: tree, data: data, label: label)
    guard let s = fixture.slider, abs(s.value - Float(days)) < 0.001 else { return (nil, -102) }
    return (fixture, 0)
  }
}

private final class CarrierBox: UIView {
  var onMoveToWindow: (() -> Void)?
  var onFirstSized: (() -> Void)?
  private var sized = false
  override func didMoveToWindow() {
    super.didMoveToWindow()
    onMoveToWindow?()
  }
  override func layoutSubviews() {
    super.layoutSubviews()
    if !sized, bounds.width > 0, bounds.height > 0 {
      sized = true
      onFirstSized?()
    }
  }
}

@objc(K26Renderer) public final class K26Renderer: NSObject {
  @objc public let content: UIView
  private let box: CarrierBox
  @objc public var onTotal: ((String) -> Void)?
  @objc public var onStatus: ((String) -> Void)?

  private var key = ""
  private var id = 0
  private var started = false
  private var booted = false
  private var active: CarrierFixture?
  private var lastTick: String?
  private var controlTimer: Timer?
  private var lastStatus = ""
  private var log = [String]()
  private let dir = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]
  private let support = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]

  override init() {
    box = CarrierBox()
    content = box
    super.init()
    box.onMoveToWindow = { [weak self] in self?.applyWindowHooks() }
    box.onFirstSized = { [weak self] in self?.bootIfNeeded() }
  }

  private var logURL: URL { dir.appendingPathComponent("carrier-\(key).txt") }
  private var snapshotURL: URL { support.appendingPathComponent("carrier-v1-\(key).json") }
  private var baseURL: String {
    ProcessInfo.processInfo.environment["CARRIER_URL"] ?? "http://127.0.0.1:18950"
  }

  private func appendLog(_ line: String) {
    let ms = Int(Date().timeIntervalSince1970 * 1000) % 1000000
    log.append("ms=\(ms) pid=\(ProcessInfo.processInfo.processIdentifier) \(line)")
    try? log.joined(separator: "\n").write(to: logURL, atomically: true, encoding: .utf8)
  }

  private func applyWindowHooks() {
    // no trait override here; the carrier measures default and local override runs separately
  }

  private func bootIfNeeded() {
    guard !booted, !key.isEmpty else { return }
    booted = true
    if ProcessInfo.processInfo.environment["CARRIER_RESET"] == "1" {
      try? FileManager.default.removeItem(at: snapshotURL)
    }
    appendLog("boot key=\(key) id=\(id) box=\(box.bounds) baseSet=\(!baseURL.isEmpty) cache=\(FileManager.default.fileExists(atPath: snapshotURL.path))")
    restoreSnapshot()
    fetch(reason: "auto")
    if key == "article" {
      startControlPollIfRequested()
    }
  }

  private func restoreSnapshot() {
    guard let data = try? Data(contentsOf: snapshotURL),
      let snap = try? JSONDecoder().decode(CarrierSnapshot.self, from: data)
    else {
      appendLog("restore none")
      return
    }
    guard snap.key == key, (1...30).contains(snap.days), snap.data.count > 0 else {
      appendLog("restore invalid key=\(snap.key) days=\(snap.days) bytes=\(snap.data.count)")
      return
    }
    let (fixture, rc) = CarrierFixture.build(id: id, data: snap.data, days: snap.days, label: snap.label)
    guard let fixture else {
      appendLog("restore mount failed rc=\(rc) bytes=\(snap.data.count) days=\(snap.days)")
      return
    }
    install(fixture)
    appendLog("restored label=\(snap.label) bytes=\(snap.data.count) days=\(snap.days) total=\(fixture.total ?? "nil")")
    emitTotal("restore")
    setStatus("Restored \(snap.label) · \(snap.days) days", reason: "restore")
    scheduleRecord("restored")
  }

  private func install(_ fixture: CarrierFixture) {
    active?.tree.removeFromSuperview()
    active = fixture
    fixture.tree.frame = box.bounds
    fixture.tree.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    box.addSubview(fixture.tree)
    fixture.slider?.addAction(
      UIAction { [weak self] _ in self?.sliderChanged() }, for: .valueChanged)
  }

  private func sliderChanged() {
    guard let fixture = active else { return }
    let days = fixture.sliderDays
    persist(data: fixture.accepted, days: days, label: fixture.label)
    appendLog("slider days=\(days) total=\(fixture.total ?? "nil")")
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.08) { [weak self] in
      self?.emitTotal("slider")
    }
    setStatus("Edited \(days) days · saved", reason: "edit")
    scheduleRecord("edited-\(days)")
  }

  private func persist(data: Data, days: Int, label: String) {
    do {
      try FileManager.default.createDirectory(at: support, withIntermediateDirectories: true)
      let snap = CarrierSnapshot(key: key, data: data, days: days, label: label)
      try JSONEncoder().encode(snap).write(to: snapshotURL, options: [.atomic, .completeFileProtection])
      appendLog("saved days=\(days) bytes=\(data.count) label=\(label)")
    } catch {
      appendLog("save failed \(error.localizedDescription)")
    }
  }

  private func emitTotal(_ reason: String) {
    guard let total = active?.total else { return }
    appendLog("emit total reason=\(reason) total=\(total)")
    onTotal?(total)
  }

  private func setStatus(_ status: String, reason: String) {
    lastStatus = status
    appendLog("status reason=\(reason) text=\(status)")
    onStatus?(status)
  }

  private func fetch(reason: String) {
    guard let url = URL(string: baseURL + "/" + key) else {
      appendLog("fetch bad url base=\(baseURL) key=\(key)")
      return
    }
    let req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 5)
    appendLog("fetch start reason=\(reason) path=/\(key)")
    URLSession.shared.dataTask(with: req) { [weak self] data, response, error in
      DispatchQueue.main.async {
        self?.handleFetch(reason: reason, data: data, response: response, error: error)
      }
    }.resume()
  }

  private func handleFetch(reason: String, data: Data?, response: URLResponse?, error: Error?) {
    if let error {
      let code = (error as NSError).code
      appendLog("fetch error reason=\(reason) code=\(code)")
      setStatus("Offline · no new revision", reason: "offline")
      scheduleRecord("offline")
      return
    }
    let statusCode = (response as? HTTPURLResponse)?.statusCode ?? -1
    guard statusCode == 200, let data else {
      appendLog("fetch http reason=\(reason) status=\(statusCode)")
      setStatus("HTTP \(statusCode) · kept revision", reason: "http")
      scheduleRecord("http-\(statusCode)")
      return
    }
    let digest = SHA256.hash(data: data).prefix(4).map { String(format: "%02x", $0) }.joined()
    let days = active?.sliderDays ?? 3
    let label = "rev \(data.count)B \(digest)"
    appendLog("fetch response reason=\(reason) bytes=\(data.count) sha4=\(digest) days=\(days)")
    let (candidate, rc) = CarrierFixture.build(id: id, data: data, days: days, label: label)
    guard let candidate else {
      appendLog("rejected reason=\(reason) rc=\(rc) bytes=\(data.count) kept=\(active?.label ?? "none") total=\(active?.total ?? "nil")")
      setStatus("Rejected rc \(rc) · kept revision", reason: "reject")
      scheduleRecord("rejected")
      return
    }
    install(candidate)
    persist(data: data, days: days, label: label)
    appendLog("accepted reason=\(reason) bytes=\(data.count) days=\(days) total=\(candidate.total ?? "nil")")
    emitTotal("accept-\(reason)")
    setStatus("Live \(data.count)B · \(days) days", reason: "live")
    scheduleRecord("accepted-\(reason)")
  }

  private func startControlPollIfRequested() {
    guard ProcessInfo.processInfo.environment["CARRIER_CONTROL"] == "1" else { return }
    let controlURL = dir.appendingPathComponent("carrier-control.txt")
    controlTimer = Timer.scheduledTimer(withTimeInterval: 0.25, repeats: true) { [weak self] _ in
      guard let self, let raw = try? String(contentsOf: controlURL, encoding: .utf8) else { return }
      try? FileManager.default.removeItem(at: controlURL)
      let command = raw.trimmingCharacters(in: .whitespacesAndNewlines)
      self.appendLog("control command=\(command)")
      self.handleControl(command)
    }
  }

  private func handleControl(_ command: String) {
    if command == "refresh" {
      if let button = findRefreshButton() {
        appendLog("control refresh found=\(describeButton(button))")
        button.sendActions(for: .touchUpInside)
      } else {
        appendLog("control refresh button not found")
        scheduleRecord("refresh-missing")
      }
      return
    }
    if command.hasPrefix("move:") {
      let value = String(command.dropFirst(5))
      if let days = Int(value), let fixture = active, let slider = fixture.slider {
        slider.value = Float(days)
        slider.sendActions(for: .valueChanged)
        appendLog("control move days=\(days)")
      } else {
        appendLog("control move invalid=\(command)")
      }
      return
    }
    if command == "reset" {
      try? FileManager.default.removeItem(at: snapshotURL)
      appendLog("control reset cache=\(FileManager.default.fileExists(atPath: snapshotURL.path))")
      return
    }
    if command.hasPrefix("snap:") {
      let phase = String(command.dropFirst(5))
      scheduleRecord(phase)
      return
    }
    appendLog("control unknown=\(command)")
  }

  private func allViews() -> [UIView] {
    guard let window = box.window else { return [box] }
    var out = [UIView]()
    func walk(_ v: UIView) {
      out.append(v)
      for s in v.subviews { walk(s) }
    }
    walk(window)
    return out
  }

  private func describeButton(_ b: UIButton) -> String {
    let title = b.configuration?.title ?? b.title(for: .normal) ?? ""
    return "title=\(title) ax=\(b.accessibilityLabel ?? "") frame=\(b.convert(b.bounds, to: box.window))"
  }

  private func findRefreshButton() -> UIButton? {
    for v in allViews() {
      guard let b = v as? UIButton else { continue }
      let title = (b.configuration?.title ?? b.title(for: .normal) ?? "")
      let ax = b.accessibilityLabel ?? ""
      if title.contains("Refresh") || ax.contains("Refresh") { return b }
    }
    return nil
  }

  private func describeWindow(_ phase: String) {
    guard let window = box.window else {
      appendLog("window phase=\(phase) none")
      return
    }
    let all = allViews()
    let win = box.convert(box.bounds, to: window)
    appendLog(
      "window phase=\(phase) window=\(window.bounds) boxInWindow=\(win) traitBox=\(box.traitCollection.preferredContentSizeCategory.rawValue) traitRoot=\(window.rootViewController?.view.traitCollection.preferredContentSizeCategory.rawValue ?? "none") status=\(lastStatus)"
    )
    var scrolls = 0
    for v in all {
      if let s = v as? UIScrollView, s.contentSize.height > 0 {
        scrolls += 1
        appendLog("scroll phase=\(phase) #\(scrolls) frame=\(s.convert(s.bounds, to: window)) contentSize=\(s.contentSize) offset=\(s.contentOffset)")
      }
    }
    var idx = 0
    for v in all {
      if let l = v as? UILabel, let text = l.text, !text.isEmpty {
        idx += 1
        appendLog("label phase=\(phase) #\(idx) text=\(text.replacingOccurrences(of: "\n", with: "\\n")) font=\(l.font.pointSize) frame=\(l.convert(l.bounds, to: window)) hidden=\(l.isHidden)")
      }
    }
    for v in all {
      if let a = v.accessibilityLabel, !a.isEmpty, !(v is UILabel) {
        let fr = v.convert(v.bounds, to: window)
        appendLog("ax phase=\(phase) class=\(type(of: v)) ax=\(a) frame=\(fr) traits=\(v.accessibilityTraits.rawValue)")
      }
    }
    if let sliders = active?.slider {
      appendLog("slider phase=\(phase) value=\(sliders.value) frame=\(sliders.convert(sliders.bounds, to: window)) ax=\(sliders.accessibilityLabel ?? "")")
    }
    if let active {
      let map = active.texts.joined(separator: ",")
      appendLog("active phase=\(phase) label=\(active.label) days=\(active.sliderDays) tree=\(active.tree.frame) labels=\(map)")
    }
    if let button = findRefreshButton() {
      appendLog("button phase=\(phase) refresh=\(describeButton(button))")
    }
  }

  private func captureWindow(_ phase: String) {
    guard let window = box.window, !window.bounds.isEmpty else { return }
    let fmt = UIGraphicsImageRendererFormat()
    fmt.scale = 2
    let img = UIGraphicsImageRenderer(bounds: window.bounds, format: fmt).image { _ in
      window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
    }
    try? img.pngData()?.write(to: dir.appendingPathComponent("carrier-event.png"))
  }

  private func scheduleRecord(_ phase: String) {
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.35) { [weak self] in
      guard let self else { return }
      self.describeWindow(phase)
      self.captureWindow(phase)
    }
  }

  @objc public func bind(_ key: String, tick: String) {
    guard !started else { return }
    guard let id = ["article": 1, "comparison": 2][key] else { return }
    started = true
    self.key = key
    self.id = id
    self.lastTick = tick
    appendLog("bind key=\(key) id=\(id) tick=\(tick) window=\(box.window != nil)")
    bootIfNeeded()
  }

  @objc public func tickChanged(_ tick: String) {
    guard started else { return }
    guard let previous = lastTick else {
      lastTick = tick
      return
    }
    guard tick != previous else { return }
    lastTick = tick
    appendLog("tick changed \(previous)->\(tick)")
    fetch(reason: "tick \(tick)")
  }
}
