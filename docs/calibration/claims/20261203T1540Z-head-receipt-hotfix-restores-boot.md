---
id: 20261203T1540Z-head-receipt-hotfix-restores-boot
recorded: 2026-12-03T15:40Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-12-03T19:00Z
evidence_source: the main CI run and deploy job for the head receipt hotfix; on Node B, the three computers that hold a fourteen-field receipt append again (a receipt row after their fenced one) and vmctl logs no further kind field count mismatch
status: settled
settled: 2026-12-03T16:10Z
outcome: true
evidence: landed first attempt (b54ab6121, 7b7b37792), main run 47144308275 green with the deploy job success, staging serves 7b7b37792. After vmctl's restart at 16:04:46 UTC all three computers appended (the paper to sequence 15813045 at 16:07:50, the others to 757181 and 197432), the paper answers its health check, and vmctl logs no kind field count mismatch or recovery refusal. No tape row was altered.
brier: 0.0625
---

The head receipt hotfix lands and deploys on the first attempt, and after it
the paper's computer appends to its tape again without any act on the tape.
False if the deploy fails, or if any of the three computers still cannot
append or boot an hour after the deploy.
