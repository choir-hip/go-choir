---
date: 2026-12-01
title: host alerts mail the owner (failed units, payment refused)
class: orange
---
What: maild gains `POST /internal/maild/host-alert` (loopback, `X-Internal-Caller`, host credential, refused for forwarded user requests; body is only a subject and a body, both sanitized and bounded; recipient only from `MAILD_ALERT_TO`, unset answers 503; provider failure answers 502). `scripts/node-b-host-alerts` runs every 5 minutes as `go-choir-host-alerts` (timer, sandboxed, journal and systemctl read, the host-internal credential). The state file is the incident: it is written (mailed=0, with the journal lines captured) the moment evidence is first seen, and mail is driven from it, so a send that fails, however long, loses nothing; an incident that clears unmailed gets one combined mail. It mails once when a host unit ends failed (which is how a failed or stale off-host backup arrives) or when the gateway journal shows a provider refusing payment, reminds every 24 h, mails once when it clears, and writes its state file only after maild answered 202. `go-choir-host-alerts-test.service` sends one [TEST] mail. `nix/deploy-mail-creds.sh` writes `MAILD_ALERT_TO` without echoing it. No gateway code changed.

Why: nothing on Node B told the owner when credits ran out, a backup failed or a unit failed (docs/problems/model-credits-ran-out-and-the-callers-do-not-back-off-2026-11-28.md). Owner, 2026-12-01: "Emailing me for notifications is something we can do now."

Proof: not proved on the host. Local: the whole maild suite and the suites of the packages importing it pass; `bash scripts/test-node-b-host-alerts.sh` passes 132 checks against fake systemctl, journalctl and curl; nix eval of the go-choir-b and go-choir-autoputer-vm systems succeeds. Still owed after deploy: set the recipient, the test mail arrives, a failed-unit drill mails once and recovers.

Replaced: nothing (there was no alert path). Gaps kept: the host disk alarm still only writes journal lines; a unit that is down but not failed does not mail.

Undo: revert the commits, or remove the `go-choir-host-alerts` services and timer from `nix/node-b.nix`; the route is inert while `MAILD_ALERT_TO` is unset.
