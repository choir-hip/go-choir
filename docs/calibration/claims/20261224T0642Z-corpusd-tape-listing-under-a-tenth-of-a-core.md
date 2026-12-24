---
id: 20261224T0642Z-corpusd-tape-listing-under-a-tenth-of-a-core
recorded: 2026-12-24T06:42Z
who: Opus 5.6 efficiency orchestrator
kind: performance
p: 0.8
settle_by: 2026-12-26T00:00Z
evidence_source: a 60 s CPU profile of corpusd on Node B, taken at least 20 minutes after it restarts on the release that carries this change
status: settled
settled: 2026-12-24T09:20Z
outcome: false
evidence: 60 s CPU profile of corpusd on Node B from 09:17:03Z, 22 minutes after its restart on 70f48c9d3. listNames with everything under it took 8.37 s, 14.0% of a core, over the 10% line; readTieredSidecar does not appear. It was about 48% before. Segment reads (sealedSeg.read, 29.36 s, 49% of a core) are now the largest cost.
brier: 0.64
---
`tapestore.(*Reader).listNames` with everything under it uses less than 10% of
one core (it used about 48%), and `readTieredSidecar` under `listNames` does
not appear at all.
