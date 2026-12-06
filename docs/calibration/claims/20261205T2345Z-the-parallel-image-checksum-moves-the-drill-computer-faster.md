---
id: 20261205T2345Z-the-parallel-image-checksum-moves-the-drill-computer-faster
recorded: 2026-12-05T23:45Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-06T12:00Z
evidence_source: on staging with both hosts on the landing - one cold move of the second test account's computer (32 GiB image) from Node A to home and one back, each ending "placed" with a 200 through the public staging address after it, and the receipt's verify step taking under 40 seconds in each (it took 90 seconds or more in the moves of 2026-12-05)
status: settled
settled: 2026-12-06T01:16Z
outcome: true
evidence: both hosts on 6b8320444 (Node A by its follow service, started with the restricted key). Move caaa6396a3d5 took the second test account's computer (32 GiB) from Node A to home, move c71ff2fce3f5 took it back; both receipts end "moved" with equal source and target checksums in the t1 form, and a request with that account's key through the public staging address answered 200 after each. The claim named the wrong step - the receipt's "verify" step is 0.0 s in every move, before and after - and the step that holds the checksum is "checksum" - 24.3 s and 28.6 s, against 158 to 209 s in the twelve completed moves of 2026-12-05.
brier: 0.090
---
With the image checksum computed on several cores, a cold move of a 32 GiB computer between Node A and home still completes in both directions, and its verify step takes under 40 seconds.
