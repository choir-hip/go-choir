import PortRenderer
import ExactAppModules
import UIKit

final class ItemEntryModule: ExactModule {
  override class var views: [String: ExactNativeFactory] {
    [ItemEntry.tag: ItemEntry.factory { _, events in ItemEntry(events: events) }]
  }
}

private final class ItemEntry: LocalItemEntry_ItemEntry {
  private let renderer = K26Renderer()
  private var bound = false
  override var view: UIView { renderer.content }
  override func update(_ props: Props) {
    let key = props.keyName
    let tick = props.refreshTick
    if !bound {
      bound = true
      renderer.onTotal = { [weak self] total in
        guard let self else { return }
        DispatchQueue.main.async { try? self.emitEntered(total) }
      }
      renderer.onStatus = { [weak self] status in
        guard let self else { return }
        DispatchQueue.main.async { try? self.emitStatus(status) }
      }
      renderer.bind(key, tick: tick)
    } else {
      renderer.tickChanged(tick)
    }
  }
}
