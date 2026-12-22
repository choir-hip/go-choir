---
date: 2026-12-22
title: event membership reads by primary key and recovery ticks are bounded
class: orange
---
What: `store.EventMembershipOf` reads one capture's `choir.event_membership` by its identity-key primary key (`worldEventKey(computer, capture)`) instead of scanning every membership's `$.capture_id` metadata, keeping the owner/computer body check, tombstone handling, empty-argument guard, and custodian reader gate. The Capture Router recovery sweep bounds each tick with `captureRouterRecoveryTickTimeout` (3 minutes; per owner when called without a deadline), releases the router guard on timeout, reuses one `EventMembershipOf` result per capture via `captureRouteCaptureStatus` instead of looking it up twice, and logs `capture router recovery: owner=... records=... handled=... batch=... progressed=... elapsed=... err=...` whenever records were read or an error occurred.

Why: On the live Paper VM, `sweepCaptureRouterPendingOwner` held the owner's router guard while `EventMembershipOf` ran an O(N) unindexed SQLite JSON metadata scan across the 99.5 GiB `state.db` (7+ minutes for one capture), starving live `drainEventQueue` -> `resolveEvents` at `event_layer.go:460`. Every membership has been created with `worldEventKey(computer, capture)` since the event layer's first commit (`84344ffa8`).

Proof: Failure-first tests `TestEventMembershipOfReadsByKeyWithoutMetadataScan` (SQL query spy seeing the old `json_extract` metadata scan and no `canonical_id = ?` read), `TestEventMembershipOfScopingEdges` (tombstoned membership returned before the fix), and `TestCaptureRouterRecoveryTickTimeoutReleasesGuardForLiveFlush` (recovery tick held the guard past the bound before the fix) failed before the change and pass after with `-race`; `Test.*EventMembership|Test.*WorldEvent|TestCaptureLabel` in `internal/store` and `TestCaptureRouter|TestEventLayer|TestTE1_` in `internal/agentcore` pass. Not proved: staging deploy, the live Paper VM's console logging the new recovery line, or the actual latency of the new primary-key read on the 99.5 GiB `state.db`.

Replaced: `EventMembershipOf`'s `ogListAllByMetadata` scan; unbounded recovery ticks holding the router guard; duplicate `EventMembershipOf` calls in the first recovery loop; silent recovery ticks.

Undo: `git revert` the landing commit.
