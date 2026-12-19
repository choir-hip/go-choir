---
id: 20261219T1201Z-k15-beat-fold-hysteresis-does-not-flap
recorded: 2026-12-19T12:01Z
who: K15 Track 3b implementer
kind: experiment
p: 0.70
settle_by: 2027-01-31T00:00Z
evidence_source: the d@e computer's world-machine tape read through GET /api/worldmachine/replay: lifecycle events (target_kind newsroom_beat_lifecycle) per beat ordered by created_at, plus the Go test TestBeatGraphDormantHysteresisDoesNotFlap on the lane CI run for this change
status: open
---
Initial fold and re-warm parameters, fixed before any replay and cited from internal/worldmachine/beatgraph.go: a window is W=7 days; a beat folds to dormant when for T=4 consecutive windows its subtree arrival density is below k_low=2 per window, no story under it was created or revised, and no value forecast of its own is open or met inside those T windows; a dormant (or seed) beat re-warms to active when the latest window carries density at least k_high=5 (k_high > k_low is the hysteresis gap); a beat cannot fold within T windows of its own last lifecycle event.

Claim: on the d@e tape, until the settle-by date, no beat shows a flap, defined as a dormant event followed by an active event followed by a dormant event inside 2T=8 windows (56 days), and the lane CI run for this change passes the synthetic flapping test. Test: group lifecycle events by beat, order by created_at, count dormant-active-dormant triples closer than 56 days. False if any beat has one. If no beat reaches dormant by the settle-by date the claim is settled partial with no Brier, since the tape then cannot show the behaviour.
