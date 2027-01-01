---
id: 20270101T0735Z-open-conv-index-trust-budget
recorded: 2027-01-01T07:35Z
who: codex
kind: deployed-proof
p: 0.82
settle_by: 2027-01-02T07:35Z
evidence_source: live Paper goroutine profiles, derived-key validation logs and scripts/check-live-paper-health
status: settled
settled: 2027-01-01T08:32Z
outcome: false
evidence: Paper d48e5ca5215c profiles and console at 08:25–08:32 UTC showed zero textureCaptureTrustBudget cold stalls but conversation_head.open.v1 re-derived 4661/4661 compressed heads at 14 rows/s and missed validation within 15 minutes.
brier: 0.6724
---
Within 15 minutes of deployment, Paper passes scripts/check-live-paper-health,
conversation_head.open.v1 is validated or trusted, and repeated live profiles
under cell traffic show zero goroutines parked in textureCaptureTrustBudget
→ AcquireSharedSnapshot and zero sustained openConversationHeads full scans.
