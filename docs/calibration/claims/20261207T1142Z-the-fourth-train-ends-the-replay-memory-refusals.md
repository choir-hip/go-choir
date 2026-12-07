---
id: 20261207T1142Z-the-fourth-train-ends-the-replay-memory-refusals
recorded: 2026-12-07T11:42Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-07T16:00Z
evidence_source: the lane run of lane/train-4; the lander's log; main's CI run and the staging deploy; home's relay journal for the twenty minutes after Node A's guests boot on the new release (the per-minute ingress lines and any "replay memory" refusal); a publication on the public front route after the deploy
status: settled
settled: 2026-12-07T16:45Z
outcome: false
evidence: the claim joined two things and the first failed: the lander set the lane aside five times before it landed (four times the local gates stalled on a nix evaluation check past the 1,800 s limit under disk load on the Mac; once the verification run 47853761026 failed because the lander had taken a stale local branch two commits behind the lane), so it did not land on the first attempt and landed after settle_by; the sixth attempt pushed 2880394d7 at 16:10 UTC, main's run 47863159523 and its deploy were green, staging and Node A's follow record read 2880394d7. The second part held: home's ingress restarted 16:19:36 UTC; in the 25 per-minute lines to 16:43 it accepted 1,053 calls from the site and refused 0, the replay memory peaked at 306 of 262,144, and no 'filled its replay memory' line appeared; two of Node A's guests restarted on the new release at 16:24 and each completed a snapshot afterwards; the public front route shows an update at 16:41:39 UTC
brier: 0.250
---

The fourth train (the relay's replay memory per guest with its per-minute
counts, and file sync and snapshots asking once for many chunks) lands on
the lander's first attempt and deploys; and in the twenty minutes after
Node A's guests boot on the new release home's relay journal shows the
per-minute ingress lines and not one refusal for a full replay memory,
where each of today's three earlier deploys showed a burst of them about
three minutes after boot.

False if the lander sets the lane aside, CI or the deploy is red, a
replay-memory refusal appears in that window, or the per-minute line is
absent. Known: both changes passed a whole lane run together; both seats
accept each. Not known: what the real traffic mix is (a cold file sync
accounted for about a third of the old cap by count); whether guests on
the new release reach the batch route through the relay on the first try
(a site's guests fall back to the old path until home carries the route,
and home deploys first); whether Node A's guests are refreshed at all by
this deploy (the third train did not refresh the paper's guest).
