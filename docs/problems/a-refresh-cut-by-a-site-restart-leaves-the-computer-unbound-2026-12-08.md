# A refresh cut by a site controller restart leaves the computer running and unreachable (2026-12-08)

Standing: governing | kind: happened | settled-by: a deploy in which the site controller restarts during a refresh in place, with every refreshed computer bound afterwards and no act

## Problem

A deploy refreshes the computers on the site in place: home stops each
one, releases its address, has the site start it on the new release, and
binds its address again. When the site's controller restarts between the
start and the bind, the start finishes and the new controller re-adopts the
running computer, but home's bind fails ("the site's status cannot be
read") and nothing retries it. The computer runs on the new release with
no address bound: nobody can reach it until an operator runs the restart in
place, which binds an already running computer and starts nothing.

## Evidence

Drill of 2026-12-08, 06:43Z, staging, after 082464494 deployed on both
hosts (script and output in the lead's notes; claim
20261208T0549Z-the-drill-computer-comes-back-after-its-cut-start):

- 06:43:25 home: refresh in place of computer-44332a88 on the site begins;
  the site kills its old process and starts a new one (06:43:26).
- 06:43:27 the drill restarts the site's controller (meant for the drill
  computer's start; it caught this computer's instead).
- 06:43:36 the site: the computer booted and is started under its
  placement; 06:43:37 the new controller re-adopts it.
- 06:43:36 home: "the refresh in place of computer-44332a88 ... failed: the
  computer runs on node-a on the new release but its address is not bound
  (run the restart in place to bind it): the site's status cannot be read".
- No later line for that computer from home's site watch until 06:46:32,
  when the lead ran the restart in place: outcome "already running", http
  200 (the bind).

The code: internal/vmctl/cold_move.go, the refresh's upNote path, returns
the error; the restart in place binds a running computer
(cold_move.go, the "already running" branch). Nothing calls it on its own.

## Belief

The self-healing change (site-cut-ac) ends a cut start and starts the
computer again, so a cut start no longer leaves a computer down. It does
not cover the bind home owes after a refresh: a running, unbound computer
is down to its person but not to the site, so no rule fires. The site
watch's next look sees the computer running on the current release and
does nothing more.

## Remaining error

Whether the site watch would have bound it at a later tick (the lead acted
after about three minutes); which person's computer it was; whether a cold
move's bind has the same gap. The drill computer itself was not cut: its
restart act answered "already running" because the deploy had already
started it, so its own claim lapsed.
