---
id: 20261205T1620Z-the-drill-still-moves-after-the-per-call-bounds
recorded: 2026-12-05T16:20Z
who: lead
kind: landing
p: 0.85
settle_by: 2026-12-06T06:00Z
evidence_source: the move receipts on home for the drill account's computer, to home and back to the site, after the per-call bounds are deployed on both hosts - outcome moved, hashes equal - and a 200 through the public staging address on each side
status: settled
settled: 2026-12-05T17:02Z
outcome: true
evidence: main 10b36bbbc deployed to home and Node A re-pinned to it. Move a945fe732db4 (site to home, epochs 7 to 8, hashes equal over 34,359,738,368 bytes, start healthy in 29.2 s) and move c3ecac98fdff (home to site, epochs 8 to 9, hashes equal, start healthy in 12.6 s), each followed by a 200 with the drill key through the public staging address; no landing and no repair between them. Seen and not explained - the copy took 735 s and 673 s, against 345 s for the same size earlier in the day.
brier: 0.023
---
After the mover's per-call time bounds land and Node A is re-pinned, the drill account's computer moves to home and back to the site with no further landing and no operator repair.
