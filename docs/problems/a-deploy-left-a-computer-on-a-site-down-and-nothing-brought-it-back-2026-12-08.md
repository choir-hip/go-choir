# A deploy left a computer on a site down for two and a half hours, and nothing brought it back (2026-12-08)

Standing: governing | kind: happened | settled-by: a deployed drill on the drill computer in which the site's controller is restarted while a start is in flight and the computer answers again within two minutes with no operator act; and a signed-in browser shown the page, not a JSON body, while its computer is down

## Problem

The owner's primary computer, placed on the site, stopped answering at the
deploy of 2026-12-07 22:36 UTC and stayed down until an operator's act at
2026-12-08 01:04 UTC. The owner found it: a signed-in visit to the front
page showed the raw body `{"error":"computer unavailable","kind":
"computer_unavailable","retry_after_seconds":5}`. No alert fired and no
watcher acted in those two and a half hours.

## Evidence (read on both hosts, 01:02 to 01:06 UTC)

- Home's controller, 22:36:45: `refresh in place of <the computer> on
  node-a at placement epoch 4`. The site stopped the guest and launched a
  new VM process at 22:36:46.
- The site's controller was restarted by the site's own follow of the same
  deploy: its unit became active at 22:36:56, ten seconds into that start.
- The site's controller at boot, 22:36:57: `ERROR reconcile: VM ... runs as
  pids [...] and its record (starting) names no VMM address: it cannot be
  re-adopted`. The VM process stayed alive, unowned, for 8,856 seconds.
- Home's controller, 22:36:56: `site watch: the refresh in place ... failed:
  the computer was stopped on node-a for a refresh and its start failed (a
  restart in place starts it and binds its address)`. The other three
  computers on the site were refreshed at 22:38, after the restart.
- Home's watcher restarts a computer the site PROVES down. The site could
  not say: the process ran. The operator's restart answered `409 the site
  does not say the computer is down ... cannot say whether it runs the
  computer`.
- Home's warm-keeping tried to resume the computer on home every two
  minutes, 74 times, each refused: it is not placed on home.
- The repair: the one orphaned VM process on the site was stopped (its
  identity checked by name, command and control group), and the operator's
  restart then answered `restarted` in 14 seconds (boot epoch 2095).

## Cause

Three things together.

1. Home's refresh of the site's computers and the site's own follow of the
   release (which restarts the site's controller) are not ordered. Home
   began a refresh while the site was about to restart the controller that
   was carrying it out.
2. A start cut by a controller restart leaves a record in `starting` with
   no address and a live process. Reconcile leaves that alone, forever. The
   site then can neither say the computer runs nor that it is down, so the
   watcher and the operator's restart both refuse. There is no exit but a
   hand on the host.
3. Nothing alerts. The site logs one ERROR line at boot; home logs a failed
   refresh once and a refused resume every two minutes; no unit fails.

And one more, the owner's point: the proxy passes the site's refusal to a
signed-in browser as a JSON body. A person should get the page with a
notice that their computer is starting or down, never the raw answer.

## Belief

This will recur on any deploy that reaches both hosts while a refresh is in
flight, for whichever computer is first in the watcher's order. It is the
same class as the paper's twenty silent hours: the system knew (three log
lines said so) and no one was told.

## Remaining error

Not checked: whether the guest that ran unowned for two and a half hours
did any work or wrote its tape in that time; whether the same cut can
happen to a restart in place or to a move's start on the site; how many
earlier deploys left a computer in this state and for how long (the site's
log would show the reconcile line).

Built 2026-12-08 (A, in this lane; not deployed): the site's reconcile ends a
VM whose record is `starting` with no address and marks it stopped with no
floor. Reading the code for the other two cases asked above: a restart in
place (`Restart` true) boots from the `stopped` record and is unharmed; a
move's start on the target is ended the same way and a `resume` of that start
at the same epoch is refused as before (a repeat is not a restart), so the
move is abandoned or run again, which is named in COLD-MOVE.md. Still not
checked: what the unowned guest wrote in its two and a half hours, and earlier
deploys.

Built 2026-12-08 (B, in this lane; not deployed): a refresh in place waits
until the site's status reports a controller build equal to home's
(`controller_commit`). Only the refresh waits. Not covered: a second release
followed by the site during a refresh that began on the first; a move's start
on a target site is not gated (a move is the operator's act, and the target's
reconcile now ends a cut start).

Built 2026-12-08 (C, in this lane; not deployed): five looks in a row at
which the site neither says a computer runs nor proves it down put it in
`/health` as `site_computers_unsure` and fail
`go-choir-site-computer-unsure.service`. Not covered: a computer proven down
that the watcher cannot restart (`SITE-COMPUTER-DOWN`, a log line only); a
guest that runs but does not serve (the site says up).

Fixes owed: A, B and C above are built in one lane and not deployed; still
owed are the proxy serving the page with a notice when a signed-in person's
computer is unavailable (another lane), and the deployed drill named in the
standing line.
