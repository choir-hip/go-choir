---
date: 2026-12-21
title: world-machine snapshot cache: detached load and write-through
class: orange
---
What: `worldmachine.SnapshotCache` runs a shared load on its own goroutine with
the caller's context values but not its cancellation, bounded at 90 s; each
caller stops waiting at its own deadline. A successful commit, and a committed
`choir.wm_*` projection batch, are applied to the cached snapshot (writes that
land during a load are replayed before it publishes) instead of dropping it.
`loadSnapshot` and the write-through share one decoder. A failed commit, a
tombstone, an undecodable object, more than 4096 writes during one load, or a
store reopen still drops the scope, and
callers waiting on a load dropped that way load again. Commits of one scope are serialized across
store handles so they are applied in commit order. Capture ingest now asks
whether an active parent ground forecast exists, from memory when the scope is
cached, before it routes surprises.

Why: Paper VM traces (audit of 2026-12-22): a full-scope load took about 27 s
while capture ingest gives up after 15 s, and that cancelled the load for
everyone; every `choir.wm_*` write dropped the cache, so it was rarely warm.
About 80 ingest batches and 34 story-lineage registrations timed out. Surprise
routing has no production ground forecast to act on and a cast wakes no desk.

Proof: failure-first tests in `internal/worldmachine/snapshot_cache_test.go`
(four failed on the previous code) and `internal/store/worldmachine_test.go`,
under `-race`. Not proved on staging or the live Paper VM.

Replaced: the load on the first caller's context and invalidate-on-every-write
(2026-12-21 rescue lane).

Undo: revert the commit.
