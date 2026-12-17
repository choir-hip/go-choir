// NATIVE CODE — platform-only reason:
//   The Exact package bridge for DiagnosticsCollector: MetricKit crash/hang payloads and AVAudioSession notifications are
//   iOS-only system frameworks that shared Exact TypeScript cannot access. This adapter only reads/acks/wipes the
//   bounded native store; the ring buffer, loop detection, redaction allowlist, diagnostic bundle, UI and authenticated
//   Files upload are shared Exact code (AutoradioLab/telemetry.ts, telemetry-report.ts).
import Foundation

extension AutoradioModule {
    func registerDiagnostics() {
        handle("diagnostics") { [unowned self] args, reply in
            let action = args["action"] as? String ?? "read"
            switch action {
            case "read":
                reply(self.diagnostics.readForExact())
            case "ack":
                var ids: [String] = []
                if let text = args["ids"] as? String, let data = text.data(using: .utf8),
                   let list = try? JSONSerialization.jsonObject(with: data) as? [String] {
                    ids = list
                }
                let remaining = self.diagnostics.ack(ids: ids)
                reply(["native": "ok", "metrics": "[]", "audio": "[]", "remaining": remaining])
            case "wipe":
                self.diagnostics.wipe()
                reply(["native": "ok", "metrics": "[]", "audio": "[]", "remaining": 0])
            default:
                reply(["native": "unavailable", "metrics": "[]", "audio": "[]", "remaining": 0])
            }
        }
    }
}
