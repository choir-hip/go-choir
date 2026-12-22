---
id: 20261222T0810Z-p0-running-mu-split-and-bounded-statfs-keeps-paper-healthy
recorded: 2026-12-22T08:10Z
who: lead
kind: runtime
p: 0.85
settle_by: 2026-12-22T10:00Z
evidence_source: scripts/check-live-paper-health and the live Paper VM console log on Node B past minute 15 of the boot that runs the new commit
status: settled
settled: 2026-12-22T11:35Z
outcome: true
evidence: live Paper VM on e5b97601c past minute 15 with scripts/check-live-paper-health exit 0 and 0 /health timeouts; the later boots on 0253e6a3d, ae6e46e72, bd0c32193 and e1d4d29e8 held the same (check re-run about 14:22Z on e1d4d29e8, exit 0, disk warning only)
brier: 0.0225
---
After the commit that splits `runningMu` into `runTransitionMu` plus a leaf
`runningMu` and bounds `/health`'s statfs deploys, the Paper VM runs that commit
past minute 15, `scripts/check-live-paper-health` exits `0`, and the console log
records `0` `/health` `context deadline exceeded` breaches.
