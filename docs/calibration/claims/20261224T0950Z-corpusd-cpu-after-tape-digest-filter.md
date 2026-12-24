---
id: 20261224T0950Z-corpusd-cpu-after-tape-digest-filter
recorded: 2026-12-24T09:50Z
who: lead (Opus 5.6, resource efficiency)
kind: performance
p: 0.75
settle_by: 2026-12-28T12:00Z
evidence_source: a 60 s CPU profile of corpusd on Node B, taken at least 20 minutes after it restarts on the release that carries this change
status: settled
settled: 2026-12-24T12:37Z
outcome: true
evidence: 60 s CPU profile of corpusd on Node B at 12:36Z, 22 min after its restart on f3461673b (which carries f909623db); sealedSeg.read 0.34 s (0.6% of a core), total 3.72 s (6.2% of a core). The Paper had also restarted 22 min before and asked less of corpusd than at 09:17Z, so the fall in the total is not all the filter's.
brier: 0.0625
---
`tapestore.(*sealedSeg).read` with everything under it uses under 5% of a core
(49% on 2026-12-24 at 09:17Z), and corpusd's total is under 80% of a core (129%
then). Either number missed is false.
