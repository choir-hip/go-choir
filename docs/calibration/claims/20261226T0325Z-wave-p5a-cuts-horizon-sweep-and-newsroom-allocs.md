---
id: 20261226T0325Z-wave-p5a-cuts-horizon-sweep-and-newsroom-allocs
recorded: 2026-12-26T03:25Z
who: Claude Sonnet 5.6 implementation sub-agent (Wave P5a)
kind: performance
p: 0.7
settle_by: 2026-12-29T18:00Z
evidence_source: live Paper boot+40m pprof alloc_space profile after deploying Wave P5a, compared against the boot+46m profile of 78e4cb7440e7
status: settled
settled: 2026-12-26T06:30Z
outcome: true
evidence: live Paper bc49102755fe boot+49m heap profile (2026-12-26T06:30:44Z, boot48-bc4910275-heap.pb.gz) after 6 completed horizon sweep passes (05:58Z..06:29Z, took_ms=220..2,908ms): cumulative alloc_space of runWMHorizonSweepPass was 4,320.46 MB (4.32 GB, 3.71% of 116,435.21 MB total), a 20.8x cut from 89.92 GB (43.84% of 205,098.42 MB on 78e4cb7440e7 at boot+46m) and well under the 18.0 GB / 5x threshold; sweepAllNewsroomGroundForecasts fell 304x (84,183.75 MB -> 276.95 MB), BeatLifecycles fell 1,576x (74,171.67 MB -> 47.05 MB), computeLatestValidatedScores fell 5.3x (20,110 MB -> 3,795.23 MB), and total VM alloc_space fell 43.2% (205.10 GB -> 116.44 GB); scripts/check-live-paper-health exited 0 (LIVE PAPER HEALTH: OK, RSS 2.47 GiB, MemAvailable 4.74 GiB, 0 kernel OOM kills, newest story 0.3 min, 0 open alerts)
brier: 0.09
---
After deploying Wave P5a to the live Paper and capturing a `boot+40m` heap
profile that includes at least one horizon sweep pass, cumulative `alloc_space`
of `runWMHorizonSweepPass` is at most `18.0 GB`, a cut of at least `5x` from
`89.92 GB` (`43.84%` of `205.10 GB` on `78e4cb7440e7` at `boot+46m`).
