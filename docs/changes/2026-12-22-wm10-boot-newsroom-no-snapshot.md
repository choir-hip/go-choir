---
date: 2026-12-22
title: boot newsroom registration no longer loads the whole World Machine scope
class: orange
---
What: `worldmachine.BootstrapNewsroomTree` now point-reads the entities it may need to create instead of taking a scope snapshot, and `bootstrapNewsroomTreesAtBoot` calls it directly, so `rt.Start` no longer records newsroom ground forecasts. The post-boot horizon sweep records them (first pass one 5-minute interval after boot). Explicit `Runtime.BootstrapNewsroomTree` and beat registration still record them at once.
Why: On the live Paper VM at `bcca62ac9b85`, `rt.Start` entered `wm_newsroom_bootstrap` at 16:21:01Z and stayed there for more than 7 minutes, delaying `platform_polls_after_restart`, the source-schedule sweep, the horizon sweep and the capture-router recovery sweep. Code reading puts the cost in the full-scope `LoadScope` on a cold disk: `BootstrapNewsroomTree` took one itself (since before `bcca62ac9`), and `bcca62ac9` added `ensureNewsroomGroundForecasts`, which reads the snapshot again and writes forecasts inside Start. The split of the 7 minutes between the two was not measured.
Proof: Failure-first tests `TestBootstrapNewsroomTreesAtBootSkipsFullSnapshot` (an undecodable source makes any full-scope load fail; boot must still register front and offbeats) and `TestBootstrapNewsroomTreeSkipsScopeLoad` (zero scope loads) failed before the fix and pass after. Not proved: deploy and the Paper VM's `boot phase end wm_newsroom_bootstrap dur=` line.
Replaced: A full scope snapshot, and ground-forecast recording, inside `rt.Start`.
Undo: `git revert` the landing commit.
