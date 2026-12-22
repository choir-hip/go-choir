// NATIVE CODE — platform-only reason: a web view's media policy is a `WKWebViewConfiguration` flag, set before the web view is made, and only native code is ever handed that object
// (ExactModule.elementConfiguration, called for a frame marked `hatch="youtube"`: podcasts.contract YouTubeVideoPage). Exact 2's `iframe` has no attribute for either flag, so without
// them iOS plays YouTube's own embed full screen only and never in a small window (inline) or picture in picture. A third flag: WebKit holds
// media until a tap inside the frame, so without `mediaTypesRequiringUserActionForPlayback = []` opening a video takes a second tap. The page, the address, the player URL and everything else about
// YouTube is shared Exact code (shows-youtube.ts); this decides nothing, reads nothing and touches no audio.
import Foundation
#if canImport(WebKit)
import WebKit
#endif

/// The app module's base: `ModelsModule` (ModelsEntry.swift) builds on it.
class YouTubeEmbedModule: ExactModule {
    override func elementConfiguration(_ element: ExactElement, _ configuration: AnyObject) {
        #if os(iOS) && canImport(WebKit)
        guard element.hatch?.name == "youtube", let cfg = configuration as? WKWebViewConfiguration else { return }
        cfg.allowsInlineMediaPlayback = true
        cfg.allowsPictureInPictureMediaPlayback = true
        cfg.mediaTypesRequiringUserActionForPlayback = []
        #endif
    }
}
