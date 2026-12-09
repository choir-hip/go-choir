---
date: 2026-12-09
title: a maintenance hold stops home's site watch from refreshing or restarting a computer on a site
class: red
---
What: `SiteWatcher` has a `Held` hook, wired in `cmd/vmctl/cold_move.go` to `RegistryHeld` (home's registry hold, an operator's or the crash-loop bound's). A held computer on a site is not refreshed and not restarted by the watch; the act is "held", logged once per hold. Nothing is counted toward MaxRestarts or SITE-COMPUTER-DOWN, the release is not marked tried, and the sighting is dropped, so the first looks after unhold act as before. The bind of a running unbound computer still happens (it starts nothing). The operator's `move/refresh` and restart do not read the hold and still work. The crash-loop comment now says where the hold is read.
Why: the watch refreshed and restarted held computers on a site, so a hold did nothing there (found 2026-12-09, drilling a guest-changing deploy on Node A). `crash_loop.go` claimed every automatic path refuses a held computer.
Proof: not proved on staging. `site_watch_hold_test.go` (refresh, restart, unhold, bind, operator acts, registry read).
Replaced: a watch that never read the hold.
Undo: revert the commit.
