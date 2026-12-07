---
id: 20261207T1142Z-the-fourth-train-ends-the-replay-memory-refusals
recorded: 2026-12-07T11:42Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-07T16:00Z
evidence_source: the lane run of lane/train-4; the lander's log; main's CI run and the staging deploy; home's relay journal for the twenty minutes after Node A's guests boot on the new release (the per-minute ingress lines and any "replay memory" refusal); a publication on the public front route after the deploy
status: open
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
