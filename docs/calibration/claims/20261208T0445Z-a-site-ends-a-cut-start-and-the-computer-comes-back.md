---
id: 20261208T0445Z-a-site-ends-a-cut-start-and-the-computer-comes-back
recorded: 2026-12-08T04:45Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-09T04:45Z
evidence_source: the lander's log; main's CI run and the staging deploy; then a drill on the drill computer placed on the site: the site controller is restarted while the computer's start is in flight, and the vmctl journals on both hosts plus the computer's state are read two minutes later
status: settled
settled: 2026-12-08T05:49Z
outcome: false
evidence: the lander log (land7.sh site-cut-ac, interface run): attempts 1 and 2 were set aside at the local gates, scripts/test-home-state-move.sh T10 "go-choir-site-computer-unsure.{timer,service} in both lists" (the lane had added the unit to HOME_UNITS, which the not-stopped pattern already matched); the fix 082464494 went into attempt 3, so the landing needed a third attempt, which this claim names false on its own terms. The drill is precommitted separately as claim 20261208T0549Z-the-drill-computer-comes-back-after-its-cut-start.
brier: 0.25
---

The self-healing change (lane `site-cut-ac`) lands within two attempts and
deploys, and in the drill the drill computer, whose start on the site is cut
by a restart of the site's controller, is running again within two minutes
with no operator act, the cut start's process having been ended by the site.

False if the landing needs a third attempt, the three Linux host tests that
failed in lane run 47976387174 fail again on main, the drill computer is not
running two minutes after the cut, or any act by the lead was needed to
bring it back. Lapsed if the drill cannot produce a cut start.
