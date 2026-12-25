---
id: 20261225T0704Z-prominence-and-clone-leave-the-paper-profile
recorded: 2026-12-25T07:04Z
who: wm-shared-snapshot-prominence builder
kind: performance
p: 0.5
settle_by: 2026-12-27T00:00Z
evidence_source: a 30 s CPU profile and a heap profile (alloc_space) of the live Paper VM taken after this change is deployed, read with go tool pprof -top -cum
status: settled
settled: 2026-12-25T11:22Z
outcome: false
evidence: live Paper 32fe2e29a803 (deploy run 51771405638, booted 11:10:09Z), boot minute-11 30s CPU (11:21:06Z-11:21:37Z, 61.16s samples, writers active) and heap alloc_space (57180.23 MB): StoryRelatedAndPredictions CPU cum 9.63% (5.89s/61.16s, met <12%), but Snapshot.clone + Snapshot.copyMaps alloc_space 11869.26 MB (4805.13 MB clone + 7064.12 MB ApplyObjects) = 20.76% (missed <20% by 0.76 pp despite falling 3.84x from 45.59 GB as total alloc_space dropped 140.30 GB to 55.84 GB in pprof units)
brier: 0.25
---
In a 30 s CPU profile of the live Paper from a boot at least 10 minutes old that
runs this change, with writers working, worldmachine.StoryRelatedAndPredictions
is below 12% cumulative (29.32% at 2026-12-25 06:50Z), and in the alloc_space
profile (*Snapshot).clone and (*Snapshot).copyMaps together are below 20% of all
allocations (31.73% then). Both must hold.
