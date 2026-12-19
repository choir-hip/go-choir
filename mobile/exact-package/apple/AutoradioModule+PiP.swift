// NATIVE CODE — platform-only reason: the Exact package bridge for the disposable Radio Picture-in-Picture visual track.
// It answers `pipState`, `pipStart`, `pipUpdate` and `pipStop` (mobile/exact-package/interface/pip.json) and only forwards
// plain plan/state values to RadioPiPController.swift (AVSampleBufferDisplayLayer / AVPictureInPictureController /
// CoreGraphics CVPixelBuffer), which shared Exact code cannot drive. Planning, privacy, theme palette, captions and UI
// live in mobile/AutoradioLab/pip-plan.ts, pip-bridge.ts and radio.contract; this adapter decides nothing and never
// touches audio.
import Foundation

extension AutoradioModule {
    private func pipStateReply(_ state: RadioPiPState) -> [String: Any] { json(state) }

    func registerPiP() {
        // Surface callbacks (AVKit start/stop/fail) and start/stop mutate state asynchronously: push pipState to Exact
        // immediately instead of waiting for the next pulse (works while the app is backgrounded in PiP).
        onMainThread {
            RadioPiPController.shared.onStateChange = { [weak self] in
                DispatchQueue.main.async { self?.touch(["pipState"], now: true) }
            }
        }
        handle("pipState") { [unowned self] _, reply in
            let state = onMainThread { RadioPiPController.shared.snapshot() }
            reply(self.pipStateReply(state))
        }
        handle("pipStart") { [unowned self] args, reply in
            let plan = RadioPiPPlan(args: args["plan"] as? [String: Any])
            let state = onMainThread { () -> RadioPiPState in
                guard let plan else { return RadioPiPController.shared.snapshot() }
                return RadioPiPController.shared.start(plan: plan)
            }
            self.touch(["pipState"], now: true)
            reply(self.pipStateReply(state))
        }
        handle("pipUpdate") { [unowned self] args, reply in
            let plan = RadioPiPPlan(args: args["plan"] as? [String: Any])
            let state = onMainThread { () -> RadioPiPState in
                guard let plan else { return RadioPiPController.shared.snapshot() }
                return RadioPiPController.shared.update(plan: plan)
            }
            self.touch(["pipState"], now: true)
            reply(self.pipStateReply(state))
        }
        handle("pipStop") { [unowned self] args, reply in
            let entry = args["entry"] as? String ?? ""
            let state = onMainThread { () -> RadioPiPState in
                let c = RadioPiPController.shared
                if entry.isEmpty || c.state.entry == entry { return c.stop() }
                return c.snapshot()
            }
            self.touch(["pipState"], now: true)
            reply(self.pipStateReply(state))
        }
    }
}
