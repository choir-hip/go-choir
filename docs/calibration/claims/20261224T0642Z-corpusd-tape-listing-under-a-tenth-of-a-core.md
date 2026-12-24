---
id: 20261224T0642Z-corpusd-tape-listing-under-a-tenth-of-a-core
recorded: 2026-12-24T06:42Z
who: Opus 5.6 efficiency orchestrator
kind: performance
p: 0.8
settle_by: 2026-12-26T00:00Z
evidence_source: a 60 s CPU profile of corpusd on Node B, taken at least 20 minutes after it restarts on the release that carries this change
status: open
---
`tapestore.(*Reader).listNames` with everything under it uses less than 10% of
one core (it used about 48%), and `readTieredSidecar` under `listNames` does
not appear at all.
