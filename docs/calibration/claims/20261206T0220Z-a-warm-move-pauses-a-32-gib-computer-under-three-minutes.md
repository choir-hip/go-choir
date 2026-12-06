---
id: 20261206T0220Z-a-warm-move-pauses-a-32-gib-computer-under-three-minutes
recorded: 2026-12-06T02:20Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-07T12:00Z
evidence_source: on staging with both hosts on the landing of the warm copy - one move of the second test account's computer (32 GiB) from Node A to home and one back, each ending "placed" with equal checksums and a 200 through the public staging address after it; the pause is read from each receipt as the time from the start of its hold step to the end of its start step, and is under 180 seconds in both (it was 344 and 406 seconds in moves caaa6396a3d5 and c71ff2fce3f5)
status: open
---
With the image copied while the computer runs and only the changed blocks copied after the hold, a 32 GiB computer is down for under three minutes in a move, in both directions.
