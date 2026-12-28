---
date: 2026-12-28
title: Run the beat and front replay independently of guest storage changes
class: orange
---

What: Bring the offline packages and command from 9207ae59ae into a standalone
fixture run. Sports and Geography nominate stories to a separate front
editor. The editorial projection uses fixed heads and clocks, score overlays
and the existing front ranker. The migration tests use disposable copies.

Why: Measure replay without altering a live guest.
Replaced: Running the experiment from a branch with unrelated guest
changes. No new runtime wiring, provider calls or live migrations.

Proof: Uncached tests passed for internal/frontoverlay, internal/isolatedmigration,
internal/editorial and internal/newsroom. Build cmd/choir-newsroom-replay
and run it twice from the repository root with no arguments. The outputs
compared byte for byte with SHA-256
`ea0dd9b4dd2bb4786ecaf1649f36f3d68b1e31bb2a1c9bd67911bdfffc9e8bbc`.
Each reported two beat trajectories, two research runs, four publications,
sixteen predictions and four editions. These are scripted examples.
No live quality, cost, interruption recovery or rollout claim.

Undo: Revert the addition to remove the command and supporting packages.
