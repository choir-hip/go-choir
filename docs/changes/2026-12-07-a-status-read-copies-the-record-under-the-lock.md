---
date: 2026-12-07
title: a status read copies the VM record under the lock
class: red
---
What: `HostController.statusOf` copies the VM record while it holds `h.mu` and reads only the copy. It used to keep the record's pointer past the unlock and read `Phase` and `GuestRelease` through it while `markStopped` and the end of `Start` wrote them in place. Two race tests (`host_status_race_test.go`) run `statusOf` against `markStopped`, and against a real Stop and Start cycle of the same VM.
Why: the race detector failed `TestAStopWaitsForAStartInFlightAndThenStopsIt` in CI run 47906744330 (record: docs/problems/a-data-race-in-the-site-controllers-host-ops-2026-12-07.md). A status reply could carry a torn release string for a VM that had just stopped or started. Every other read of a record's fields after the unlock was checked: `Stop` and `Start` read through the pointer under the per-VM gate, which every writer of the record also holds, and the rest already copy under the lock.
Proof: before the change both new tests fail under `-race` in 4 of 4 runs with 6 or 7 reports each; after it, 300 runs of them and of the CI test are clean, and the whole package passes under `-race`. Not proved on staging; the change is not visible there.
Replaced: a pointer to a locked record read after the lock was released.
Undo: revert the commit.
