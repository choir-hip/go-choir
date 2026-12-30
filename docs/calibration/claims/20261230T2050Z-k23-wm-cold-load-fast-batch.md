---
id: 20261230T2050Z-k23-wm-cold-load-fast-batch
recorded: 2026-12-30T20:50Z
who: train-4-lane-2
kind: landing
p: 0.65
settle_by: 2027-01-02T20:50Z
evidence_source: deployed Paper cold-start logs and subsequent same-scope WorldMachine reads
status: open
---
On the first Paper boot with this change, the six-kind WorldMachine load
will finish within five minutes and a subsequent acquisition in that boot
will reuse it without another full scan. Check the deployed revision, cold
load timing and following acquisition in the logs. A shared timeout or
immediate repeat scan without invalidation falsifies the claim.
