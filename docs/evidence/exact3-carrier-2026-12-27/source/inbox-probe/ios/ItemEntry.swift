import PortRenderer
import ExactAppModules
import UIKit

final class ItemEntryModule: ExactModule {
  override class var views: [String: ExactNativeFactory] {
    [ItemEntry.tag: ItemEntry.factory { _, events in ItemEntry(events: events) }]
  }
}

private final class ItemEntry: LocalItemEntry_ItemEntry {
  private let renderer = K26InboxRenderer()
  private var wired = false
  override var view: UIView { renderer.content }

  override func update(_ props: Props) {
    if !wired {
      wired = true
      renderer.onEvent = { [weak self] name, value in
        guard let self else { return }
        DispatchQueue.main.async {
          switch name {
          case "layoutVersion": try? self.emitLayoutVersion(value)
          case "playingState": try? self.emitPlayingState(value)
          case "position": try? self.emitPosition(value)
          case "status": try? self.emitStatus(value)
          default: break
          }
        }
      }
    }
    renderer.updateProps(
      props.layout, draft: props.draft, command: props.command,
      seq: props.seq, playing: props.playFlag)
  }
}
