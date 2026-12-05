---
id: 20261205T1730Z-the-drills-copy-is-under-400-seconds-at-32-mib-chunks
recorded: 2026-12-05T17:30Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-06T06:00Z
evidence_source: the copy step's seconds in the move receipt on home for the drill account's computer (image 32 GiB holding about 24 GiB) after 32 MiB chunks are deployed on both hosts; it was 673 s and 735 s at 4 MiB
status: settled
settled: 2026-12-05T18:15Z
outcome: false
evidence: with 1f603fc85 on both hosts, move 915204e50854 (site to home) copied in 613.7 s and move 404e035097a7 (home to site) in 659.0 s, both with equal hashes and a 200 through the public staging address after. At 4 MiB the same image took 673 s and 735 s. The image's disk use on the target rose from 24,097 MiB to 28,960 MiB. The model behind the claim was wrong - the fixed cost per chunk was real for empty chunks, but this image's data is scattered, so at 32 MiB almost no chunk is empty and all 32 GiB crosses the link at about 50 MiB/s.
brier: 0.49
---
With 32 MiB chunks on both hosts, the copy step of the drill account's computer's next completed move takes under 400 seconds, and the move completes with equal hashes.
