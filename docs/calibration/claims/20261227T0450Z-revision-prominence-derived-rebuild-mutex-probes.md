---
id: 20261227T0450Z-revision-prominence-derived-rebuild-mutex-probes
recorded: 2026-12-27T04:50Z
who: implementation sub-agent
kind: diagnosis
p: 0.9
settle_by: 2026-12-30T00:00Z
evidence_source: the first lane CI run of internal/worldmachine on the commit carrying prominence_cache_mutex_test.go, read from the GitHub Actions job log
status: open
---
On that lane CI run, the ready snapshot cache-boundary probe
`TestProminenceReadyReadDoesNotWaitOnDerivedRebuildCacheMutex/blocked-cache-wide-mutex`
fails by not returning within its liveness ceiling while the real
`SnapshotCache.mu` is held during a derived rebuild; the `ready-control` subtest
passes with score 0.8 and no new load, and
`TestProminenceColdReadWaitsForLoadNotOmission` passes by waiting for its load
and returning score 0.8 rather than omitting the cold score. No assertion fails
by compile error, unsafe reflection, or barrier cleanup leak.
