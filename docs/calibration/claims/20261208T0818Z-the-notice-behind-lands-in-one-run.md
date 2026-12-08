---
id: 20261208T0818Z-the-notice-behind-lands-in-one-run
recorded: 2026-12-08T08:18Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-09T08:30Z
evidence_source: the lander's log for lane notice-behind (one run of land7.sh); main's CI run and its staging deploy; then on staging, the public front page fetched with no session answers 200 with the build commit of the landing
status: settled
settled: 2026-12-08T09:22Z
outcome: false
evidence: the lander set lane notice-behind aside on attempt 1 at the gates step: test-state-paths-eval S5 refused because the lane changes frontend/ (guest content), which S5 did not apply to its base copy; the gate fix is commit 6e75f0d89 in the lane
brier: 0.3025
---

The public page behind the computer-down notice (lane `notice-behind`)
lands on its first lander attempt, without the lane being set aside, and
deploys green; after the deploy the public front page, fetched with no
session, answers 200 and names the landed commit. The notice as a
signed-in person whose computer is down sees it is not part of this claim:
it needs a browser session only the owner can make.

False if the lander sets the lane aside, the deploy is not green, or the
public page does not answer 200 on the landed commit.
