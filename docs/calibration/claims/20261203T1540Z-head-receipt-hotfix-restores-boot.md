---
id: 20261203T1540Z-head-receipt-hotfix-restores-boot
recorded: 2026-12-03T15:40Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-12-03T19:00Z
evidence_source: the main CI run and deploy job for the head receipt hotfix; on Node B, the three computers that hold a fourteen-field receipt append again (a receipt row after their fenced one) and vmctl logs no further kind field count mismatch
status: open
---

The head receipt hotfix lands and deploys on the first attempt, and after it
the paper's computer appends to its tape again without any act on the tape.
False if the deploy fails, or if any of the three computers still cannot
append or boot an hour after the deploy.
