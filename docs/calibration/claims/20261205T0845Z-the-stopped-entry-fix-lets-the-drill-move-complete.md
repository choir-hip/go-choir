---
id: 20261205T0845Z-the-stopped-entry-fix-lets-the-drill-move-complete
recorded: 2026-12-05T08:45Z
who: lead
kind: landing
p: 0.3
settle_by: 2026-12-05T14:00Z
evidence_source: the landing queue's result and deploy job for the fix, then the receipt of the resumed drill move on home (outcome, image hashes, epochs) and home's stuck count
status: open
---

The fix for the stopped entry lands and deploys within two attempts, and the resumed drill move then gets past the hold and reaches `moved` with equal image hashes and no further code change. False if the landing needs a third attempt, or if the move stops at any later step for a reason that needs another landing or a host change (a second defect is likely on a first real run, hence the low number).
