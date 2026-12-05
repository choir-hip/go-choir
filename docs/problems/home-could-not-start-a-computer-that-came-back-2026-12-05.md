# Home could not start a computer that came back from a site (2026-12-05)

Standing: governing | kind: happened | settled-by: a move of the drill computer from the site to home reaching `moved` after the fix deploys

## Problem

The first move back (the drill account's computer, site to home, move
07c58df5b71c) passed every step up to the last and stopped at
`failed@start`: "realization credential unavailable". The image had been
copied home with equal hashes; home refused to boot it. The computer was down
on both hosts for about twenty minutes, marked stuck, until the operator's
abandon restarted it on the site (14 seconds, placement epoch 5).

## Evidence

- Home's controller log at the start step: the gate admitted the start, then
  `gateway token issue returned 403` and `computer credential request refused
  for <vm>-epoch-13874`.
- The row at that moment: `site_id` the site, state `moving`, target home,
  epoch 4.
- `admissionFor` (internal/vmctl/placement_gate.go) built the admission it
  sends to the gateway and to corpusd from the row's `site_id`. For a moving
  row that is the host the computer is leaving. Both issuers check an
  admission with `placement.CheckAdmission`, which for a moving row accepts
  only the target's name, so both refused. A new test reproduces it: the
  admission said the site, and the predicate refused it.
- 13874 is the boot epoch the guest ran under on the site. Home's start took
  its own registry's next number, which happened to be the one the site had
  used. The mover computes a boot epoch above both hosts' and passes it in the
  start; home's start ignored it. A second new test reproduces that: the mover
  named 8 and home booted at 3.

## Belief

Two defects on one path, both in home's side of a start as the target of a
move, a path no test or drill had run:

1. the admission of a start of a moving row named the source, not the target;
2. home's start for a move did not honour the boot epoch the mover names, so
   its realization id and credential idempotency key could repeat ones the
   site already used.

The first caused the stop. The second did not get the chance: with the first
fixed alone, home would have asked corpusd for a credential under an
idempotency key the site's start had already used with a different admission.

This is the fourth defect the real hosts have shown in the mover in one day
(a stopped VM read as up; a table never created; these two). The clustering
assessment in
[the site guests record](the-site-guests-table-was-never-created-on-node-b-2026-12-05.md)
holds and gains a line: the unit tests exercised home as a source and the site
as a target, with fakes that agreed with the code; the reverse direction had
no test that carried a real admission to the real predicate. The tests added
here do that for the two steps that failed. The steps after the start on home
(verify, complete, supersede on the site) have still never run on real hosts.

## The fix, and what review changed

The admission of a start names the site the start happens on (the target for
a moving row). The boot epoch the mover names rides in the mover's start
window and is applied only where the epoch is reserved; the ownership's own
epoch is written only when a boot answers. Review took three readings: the
first version wrote the ownership's epoch before any boot; the second
reserved an epoch before the placement gate was asked. Now the gate is asked
first, a start inside a mover's window never resumes a memory snapshot kept
from before the computer left, and a boot epoch outside 1 to 2^40 is refused.

Findings the reviewers did not block on, left open: no test drives the
snapshot fence with a manager that keeps snapshots; the fence is keyed on the
floor being set and not on the window being open; the bound is checked where
the window is opened and not where the floor is used.

## Remaining error

- Settled: the move back completed on the first run after the fix deployed
  (move 4f225d48c75e, 14 minutes, equal hashes, home booted at an epoch above
  the site's; claim `20261205T1105Z-the-move-back-completes-after-the-admission-fix`,
  true). With the morning's move out, a computer has now gone from Node B to
  Node A and back, and a browser reached it on Node A in between.
- The move back was not precommitted as its own claim before it ran. It should
  have been.
- The copy of the image that reached home for epoch 4 stays on Node B until
  the next move back replaces it or the owner rules on old images.
