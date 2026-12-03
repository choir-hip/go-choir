---
id: 20261203T1608Z-host-controller-lands-clean
recorded: 2026-12-03T16:08Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-03T19:30Z
evidence_source: the main CI run and deploy job for the host controller (lane A); on Node B afterwards every computer that was running still appends, a stopped computer started by a wake boots, and vmctl logs no start refusal for an unmoved computer
status: settled
settled: 2026-12-03T16:45Z
outcome: true
evidence: landed first attempt (f43ffa0ec), main run 47151067275 green with the deploy job success, staging serves it. After vmctl's restart at 16:38:10 UTC two computers were booted onto the deploy, three computers appended within three minutes (the paper to sequence 15821657), no failed unit, and vmctl logs no recovery refusal or start refusal. Settled seven minutes after the deploy, not thirty; a later failure from this change would make it false.
brier: 0.09
---

The host controller lands and deploys on the first attempt and no unmoved
computer is refused a start or stops appending because of it. False if the
deploy fails or rolls back, or any computer cannot start or append within
thirty minutes of the deploy for a reason in this change.
