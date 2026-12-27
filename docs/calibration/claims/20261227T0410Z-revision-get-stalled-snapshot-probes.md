---
id: 20261227T0410Z-revision-get-stalled-snapshot-probes
recorded: 2026-12-27T04:10Z
who: implementation sub-agent
kind: diagnosis
p: 0.9
settle_by: 2026-12-30T00:00Z
evidence_source: the first lane CI run of internal/textureowner on the commit carrying texture_revision_prominence_availability_test.go, read from the GitHub Actions job log
status: settled
settled: 2026-12-27T04:43Z
outcome: true
evidence: First CI 52055187250 on 3bf37252a8. Jobs 160955429710, 160955429871 and 160955429817 timed out on both handlers as predicted. Job 160955429848 passed both ready values on both routes. No compile or cleanup failure. Separate static hang guard failed on an unbounded cleanup receive.
brier: 0.01
---
On that lane CI run, `TestRevisionGETProvidesNoProminenceWhileSnapshotStalled`
fails both public and internal route subtests by not returning within the
liveness ceiling while the full-scope snapshot slot is held (the handler waits
in `SnapshotCache.get`/`AcquireSharedSnapshot`), the stale-invalidation and
other-scope stalled probes fail the same way, and the ready-score controls
(`explicit-zero` and `0.8`, both routes) pass with exact `prominence` present
and no extra snapshot load. No assertion fails by compile error or barrier
cleanup leak.
