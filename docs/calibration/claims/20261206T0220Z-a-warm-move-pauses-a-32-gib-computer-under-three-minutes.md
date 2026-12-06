---
id: 20261206T0220Z-a-warm-move-pauses-a-32-gib-computer-under-three-minutes
recorded: 2026-12-06T02:20Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-07T12:00Z
evidence_source: on staging with both hosts on the landing of the warm copy - one move of the second test account's computer (32 GiB) from Node A to home and one back, each ending "placed" with equal checksums and a 200 through the public staging address after it; the pause is read from each receipt as the time from the start of its hold step to the end of its start step, and is under 180 seconds in both (it was 344 and 406 seconds in moves caaa6396a3d5 and c71ff2fce3f5)
status: settled
settled: 2026-12-06T04:05Z
outcome: true
evidence: with home and Node A both on d4effca48: move 219579c6d9ab (Node A to home, 03:48 to 03:54 UTC) and move 967bf28e48bd (home to Node A, 03:55 to 04:02), each ending placed with equal checksums and a 200 with the account's key through the public staging address. From hold to the end of start (down_millis in each receipt): 85.9 and 87.8 seconds. The warm step copied the 32 GiB in 281 and 331 seconds while the computer ran; the pass after the hold rewrote 0.7 and 0.9 MiB. What remains of the pause: the source checksum (25 to 27 s), a ten-second wait for routes, the pass after the hold and the target's check (39 s together), the boot (11 to 12 s)
brier: 0.203
---
With the image copied while the computer runs and only the changed blocks copied after the hold, a 32 GiB computer is down for under three minutes in a move, in both directions.
