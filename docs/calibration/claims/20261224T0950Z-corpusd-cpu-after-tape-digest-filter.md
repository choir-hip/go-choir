---
id: 20261224T0950Z-corpusd-cpu-after-tape-digest-filter
recorded: 2026-12-24T09:50Z
who: lead (Opus 5.6, resource efficiency)
kind: performance
p: 0.75
settle_by: 2026-12-28T12:00Z
evidence_source: a 60 s CPU profile of corpusd on Node B, taken at least 20 minutes after it restarts on the release that carries this change
status: open
---
`tapestore.(*sealedSeg).read` with everything under it uses under 5% of a core
(49% on 2026-12-24 at 09:17Z), and corpusd's total is under 80% of a core (129%
then). Either number missed is false.
