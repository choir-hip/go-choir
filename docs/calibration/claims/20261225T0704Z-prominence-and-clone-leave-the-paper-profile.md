---
id: 20261225T0704Z-prominence-and-clone-leave-the-paper-profile
recorded: 2026-12-25T07:04Z
who: wm-shared-snapshot-prominence builder
kind: performance
p: 0.5
settle_by: 2026-12-27T00:00Z
evidence_source: a 30 s CPU profile and a heap profile (alloc_space) of the live Paper VM taken after this change is deployed, read with go tool pprof -top -cum
status: open
---
In a 30 s CPU profile of the live Paper from a boot at least 10 minutes old that
runs this change, with writers working, worldmachine.StoryRelatedAndPredictions
is below 12% cumulative (29.32% at 2026-12-25 06:50Z), and in the alloc_space
profile (*Snapshot).clone and (*Snapshot).copyMaps together are below 20% of all
allocations (31.73% then). Both must hold.
