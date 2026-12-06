---
id: 20261205T2345Z-the-parallel-image-checksum-moves-the-drill-computer-faster
recorded: 2026-12-05T23:45Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-06T12:00Z
evidence_source: on staging with both hosts on the landing - one cold move of the second test account's computer (32 GiB image) from Node A to home and one back, each ending "placed" with a 200 through the public staging address after it, and the receipt's verify step taking under 40 seconds in each (it took 90 seconds or more in the moves of 2026-12-05)
status: open
---
With the image checksum computed on several cores, a cold move of a 32 GiB computer between Node A and home still completes in both directions, and its verify step takes under 40 seconds.
