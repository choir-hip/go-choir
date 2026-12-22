---
id: 20261222T0810Z-p0-running-mu-split-and-bounded-statfs-keeps-paper-healthy
recorded: 2026-12-22T08:10Z
who: lead
kind: runtime
p: 0.85
settle_by: 2026-12-22T10:00Z
evidence_source: scripts/check-live-paper-health and the live Paper VM console log on Node B past minute 15 of the boot that runs the new commit
status: open
---
After the commit that splits `runningMu` into `runTransitionMu` plus a leaf
`runningMu` and bounds `/health`'s statfs deploys, the Paper VM runs that commit
past minute 15, `scripts/check-live-paper-health` exits `0`, and the console log
records `0` `/health` `context deadline exceeded` breaches.
