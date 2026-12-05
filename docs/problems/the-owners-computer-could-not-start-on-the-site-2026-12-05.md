# The owner's computer could not start on the site: a boot epoch the mover did not know was used (2026-12-05)

Standing: governing | kind: happened | settled-by: a move of an always-on computer to the site reaching `moved` after the fix deploys

## Problem

After five clean moves, the move of the owner's primary account's computer
(always on, in use) from Node B to Node A stopped at `failed@start` (move
0660a922f36d). The image was copied and verified; the guest booted on the
site and its runtime gave up after five tries: "guest credential: exchange
refused". The computer was down on both hosts from 13:01 to 13:18 UTC. The
abandon then stuck too (`abandoning@stop`): the site did not answer the stop
within the mover's two minutes. After a restart of the site's controller the
abandon completed and the computer came back on Node B, answering at 13:18:46.

## Evidence

- Home's credential records for the computer show envelopes issued at
  13:01:29, 13:01:32, 13:02:29, 13:03:29 and 13:03:32 for boot epochs 2058 to
  2062, none consumed, and **no** issuance at 13:09:53 when the mover started
  the computer on the site. The other moved computers each show one issuance
  and one consumption at their start.
- Home's controller log shows its warmness policy trying to resume the
  always-on computer every minute or two while it was held for the move. Each
  try reserved a boot epoch and requested a credential before the hold refused
  the boot.
- The mover takes the boot epoch for the start from each host's status, which
  for home is the ownership's last booted epoch (2057), and adds one: 2058.
  The credential request is idempotent on the realization id and boot epoch,
  so home's issuer replayed the envelope it had issued at 13:01:29, bound to
  the placement epoch before the move. The exchange checks that binding
  against the row and refused it, as it should.
- The stop: the site's start call was still waiting for the guest to become
  ready (its ready timeout there is 90 minutes) and the stop waits behind it.

## Belief

Three defects, the first the cause:

1. The mover's boot epoch does not account for epochs home reserved without
   booting. Home's status must report the highest epoch ever reserved for the
   VM, and a credential the mover mints must not be a replay of one issued
   under another placement epoch.
2. A computer held for a move is still tried by the always-on policy, and
   each try reserves an epoch and has a credential issued before it is
   refused. Wasteful, and the source of the used-up numbers.
3. A start on a site that never becomes ready blocks a stop of the same
   computer for as long as the ready timeout, so an abandon cannot finish
   without restarting the site's controller. The mover also gives a start
   only two minutes.

The idle test computers moved clean because nothing tried to start them
during their holds. This is the fifth defect real hosts have shown in the
mover today; like the fourth it is about boot epochs and credentials at a
start, and it needed a computer in real use to show.

## Remaining error

- The fix for 1: home's status reports the highest boot epoch ever reserved
  (read without the boot lock; the epoch file is now replaced by a synced
  rename), the mover reserves its boot epoch in home's manager before it
  mints, and the mover's credential key carries the placement epoch. Three
  review readings. Left open by the reviewers, not blocking: a minter that is
  not home's own would skip the reservation (the production one is pinned at
  compile time); home's own start key does not carry the placement epoch; the
  reservation does not honour cancellation.
- 2 and 3 are recorded and not yet fixed.
- The fix for 1 stopped every move when it deployed: home's controller reaches
  its VM manager through an adapter, the adapter did not forward the new read
  of reserved boot epochs, and the status, which now refuses to guess, was an
  error ("cannot say which boot epochs it reserved"). The retry of the owner's
  computer was refused at the first step and nothing changed. One reviewer
  had named this risk as not blocking, and the tests used a manager that had
  the method. The read is now a method of the manager interface, so an
  adapter that lacks it does not compile. Until
  3 is fixed the operator's exit from a start that hangs on a site is to
  restart the site's controller (it re-adopts healthy guests), then abandon.
- No always-on computer moves again until the fix for 1 is deployed.
