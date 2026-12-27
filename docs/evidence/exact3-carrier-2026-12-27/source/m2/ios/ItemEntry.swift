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
    if !bound {
      bound = true
      renderer.onEvent = { [weak self] name, value in
        guard let self else { return }
        DispatchQueue.main.async {
          switch name {
          case "loadedTitle": try? self.emitLoadedTitle(value)
          case "loadedLede": try? self.emitLoadedLede(value)
          case "loadedCaption": try? self.emitLoadedCaption(value)
          case "loadedChartFirst": try? self.emitLoadedChartFirst(value)
          case "loadedCompact": try? self.emitLoadedCompact(value)
          case "loadedBase": try? self.emitLoadedBase(value)
          case "upstreamTitle": try? self.emitUpstreamTitle(value)
          case "upstreamLede": try? self.emitUpstreamLede(value)
          case "upstreamCaption": try? self.emitUpstreamCaption(value)
          case "upstreamChartFirst": try? self.emitUpstreamChartFirst(value)
          case "upstreamCompact": try? self.emitUpstreamCompact(value)
          case "upstreamVersion": try? self.emitUpstreamVersion(value)
          case "proposalState": try? self.emitProposalState(value)
          case "status": try? self.emitStatus(value)
          default: break
          }
        }
      }
      renderer.bindKey(props.keyName)
    }
    renderer.updateCommand(
      props.seq, command: props.command, title: props.title, lede: props.lede,
      caption: props.caption, chartFirst: props.chartFirst, compact: props.compact,
      baseVersion: props.baseVersion)
  }
}
