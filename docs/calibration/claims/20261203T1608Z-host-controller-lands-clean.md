---
id: 20261203T1608Z-host-controller-lands-clean
recorded: 2026-12-03T16:08Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-03T19:30Z
evidence_source: the main CI run and deploy job for the host controller (lane A); on Node B afterwards every computer that was running still appends, a stopped computer started by a wake boots, and vmctl logs no start refusal for an unmoved computer
status: open
---

The host controller lands and deploys on the first attempt and no unmoved
computer is refused a start or stops appending because of it. False if the
deploy fails or rolls back, or any computer cannot start or append within
thirty minutes of the deploy for a reason in this change.
