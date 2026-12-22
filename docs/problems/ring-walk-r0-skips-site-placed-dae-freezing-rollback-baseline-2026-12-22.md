# The ring walk skipped site-placed d@e, so the rollback baseline froze (2026-12-22)

Status: fixed by `54937272d` and proved on staging 2026-12-22 (walk
`walk-9m9xf2g1dfm0-1797945770` completed; baseline `e1d4d29e8f6b`). The
remaining errors below are open. Class: red (deploy routing, ring-walk rollback).

## Problem

No walk could finish while d@e, the only member of R0, ran on node-a. The
walk's rollback baseline is the last release that finished a walk, so every
rollback went back to that old release.

## Evidence

Read on Node B, 2026-12-22 11:20Z, as reported to this change:

- d@e is placed on node-a (placement epoch 15). Home's row is `hibernated`.
- The site watch refreshes it there (release `ldl7v4zy...`).
- `ringObservations` left out every non-active row placed elsewhere, so R0 had
  `members: {}` and never closed.
- `ring-walk.json`'s baseline was `8bc99ebd7491` (Dec 7). The paper's rollback
  at 07:58Z went back to it.

## Belief

The skip was written to stop wakes of the stale home row (station A4). It also
removed the observation, which only the wake needed removed.

## The fix

Home asks the computer's site with the signed `status` instruction, and the
site reads its own guest's `/health` (`internal/vmctl/ring_walk_site.go`). The
walk never wakes, enrolls or refreshes such a computer. What cannot be seen is
not healthy: a held or divergent site computer keeps R0 or R5 open, and a
rollback is not complete while an opened ring's site computer is unseen or names
no release.

## Remaining error

- A rollback cannot return a site computer to the earlier release. The history
  line says so, and the rollback is not reported complete while the site still
  runs the release or cannot be seen.
- The site watch does not read the walk: it refreshes site computers to the
  site's current release whatever ring is open, including after a rollback.
- Site computers have no crash records at home, so a crash loop on a site is
  not the crash guard. A watched ring holds while the guest is down; it does
  not roll back.
- A site that has not followed the deploy (older vmctl) reports no guest
  health, so R0 holds until it does.
