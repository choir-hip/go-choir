---
id: 20261205T0845Z-the-stopped-entry-fix-lets-the-drill-move-complete
recorded: 2026-12-05T08:45Z
who: lead
kind: landing
p: 0.3
settle_by: 2026-12-05T14:00Z
evidence_source: the landing queue's result and deploy job for the fix, then the receipt of the resumed drill move on home (outcome, image hashes, epochs) and home's stuck count
status: settled
settled: 2026-12-05T09:30Z
outcome: false
evidence: the fix landed on its second attempt (main run 47502948748 green, deploy job success, staging serves f49a72b2f; the first attempt failed the gates on the lead's own squash, which carried a stale copy of a settled claim). The move did not complete - the deploy changed home's guest release, so the lead abandoned the stuck move to start a fresh one, and the abandon was refused with "relation site_guests does not exist", a second defect that needs its own landing (lane/site-guests-table).
brier: 0.09
---

The fix for the stopped entry lands and deploys within two attempts, and the resumed drill move then gets past the hold and reaches `moved` with equal image hashes and no further code change. False if the landing needs a third attempt, or if the move stops at any later step for a reason that needs another landing or a host change (a second defect is likely on a first real run, hence the low number).
