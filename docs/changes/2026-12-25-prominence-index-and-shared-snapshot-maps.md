---
date: 2026-12-25
title: a story frame reads each source once, and a world-model write copies only the maps it changes
class: orange
---
What: `StoryRelatedAndPredictions` indexes countable sources by entity and time
once per call, and reads none for a settled forecast. After a shared read, a
write copies only the snapshot maps it changes. Read-only world-model callers
take `SharedSnapshot` instead of a copy.

Why: on the live Paper the prominence check was 21.63% of CPU and snapshot
copies 31.73% of allocations and 684 MB of the live heap. Record:
[the problem](../problems/paper-frames-scan-every-source-per-forecast-2026-12-25.md).

Proof: not proved live. Local, Apple M1, 8,000 sources and 300 forecasts:
`StoryRelatedAndPredictions` 87-98 ms and 20.3 MB per call before, 5.4-6.2 ms
and 9.1 MB after, with the same output hash; one source write after a shared
read 4.0 MB before, 1.6 MB after. Claim
20261225T0704Z-prominence-and-clone-leave-the-paper-profile.

Replaced: a scan of every backing per forecast, and a full snapshot copy per
read-only call.

Undo: revert the commit.
