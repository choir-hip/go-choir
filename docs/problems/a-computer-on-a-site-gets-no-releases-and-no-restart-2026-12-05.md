# A computer on a site gets no new release and no restart (2026-12-05)

Standing: governing | kind: exists | settled-by: a path by which home instructs a site to restart a placed computer at a named release, proven on the drill account's computer

## Problem

A computer placed on Node A runs the guest release it was started with at
the move, until it is moved again. A deploy to home does not reach it. And
if its process dies, or Node A reboots, nothing starts it again.

## Evidence

- **Releases, measured.** On 2026-12-05 at about 18:30 UTC home's current
  guest image was the same on both hosts, yet of the five computers on
  Node A three ran the release they were moved with that morning, one the
  release of its move at 15:30, and one (moved at 18:10) the current one.
  Each host's `guest-release.json` per VM says so. The paper, on Node B,
  was refreshed by every deploy that day.
- **Restart, from the code, not from a drill.** A site controller acts only
  on home's signed instructions (`internal/vmctl/site_mode.go`: status,
  preflight, quiesce, stop, checksum, the image calls, supersede, restore,
  start). Its start refuses a computer already started at the placement
  epoch and now down ("a new epoch is needed") unless the instruction says
  restart, and the only caller that says restart is the abandon of a move
  (`cold_move.go`). Home's deploy refresh and crash recovery work on
  computers home runs; no code sends either to a site. A restart of the
  site's controller re-adopts guests that are running; it starts none.
- **Not drilled.** Killing the drill computer on Node A would prove it, and
  the only way back today is a move to Node B, which would take Node B
  under its free-space floor. So this half rests on reading.

## Belief

The cold move was built and proven; the life of a computer after it lands on
a site was not built. The design names a site's death (the owner declares it
lost) but not the death of one guest or a release.

## What it means now

- The owner's primary computer and four others live on Node A with no
  automatic restart and no releases. To give one a release today, move it
  to Node B and back (about 25 minutes down, and Node B has no room to
  spare). To bring one back after a crash, move it to Node B.
- The paper should not move to Node A until this is built: it is the one
  computer that must restart itself and must take every release.

## Remaining error

Whether Node A's host unit ordering would restart guests at boot was not
checked beyond the controller's own code. The fix is not designed: the
smallest form is one home instruction, "restart at release R", used by the
deploy for every computer placed on a site and by a watcher when a site
reports a placed computer down.

## What is built (same day)

One half of one half: an operator's act, `move/restart`, starts a computer
again in place on its site when the site says it is down
(`Mover.RestartInPlace`), and a guest that crashed under a living controller
is now reported down when the process table shows no process (the manager's
"failed" state used to count as running). Still not built: anything that
calls it without an operator, and any way to give a running computer on a
site a new release short of a move.

## The drill (2026-12-05, 19:30 UTC)

The drill account's computer was killed on Node A. Two restart calls
answered `already running`: the site reported the dead guest as running.
After a restart of the site's controller the third call restarted it in 41
seconds at the same placement epoch, and it answered through the public
address. So the act works, with one operator step before it.

Cause, read from the code: the controller had re-adopted that guest after
its own restart earlier in the day. The VM manager holds no handle on a
re-adopted process, never marks it failed, and its boot returns the entry it
has when that entry says running, without booting. A fix was started and
set aside the same evening: marking the entry failed from the site's view
alone would make the restart fail a different way (the boot would return
the stale entry), and a first version of the check would have called a
computer that is still booting at home "down". The fix belongs in the
manager: learn, under the VM's operation lock and from the process table
(not from a PID, which can be reused), that a running entry has no process,
and let the boot replace it.

Built the same night: the manager's boot replaces an entry it calls running
when a readable process table shows no process for the VM and the entry's
own PID is dead, and a site reports such an entry as failed, so its status
says down. Home's view is not changed. The drill was repeated at 20:31 UTC with
`a53430f2f` on both hosts: a re-adopted guest, killed, was running again 19
seconds later from the first call, with no restart of the controller.

Home now calls the restart by itself (the site watcher, once a minute, on
the second look that finds a computer down; three restarts an hour at most
for one computer). Drilled at 21:30 UTC with `90894ba82` on both hosts:
killed with no call made, the drill computer answered again 90 seconds
later.

Release delivery was then built as a refresh in place: a planned stop on
the site with no stop floor, and a start in place on the release the site
boots, called by the operator or by the watcher for an idle computer. What
its first use showed: the drill computer was refreshed twice. It is in the
layered ring, so it boots a release whose id is not the site's current one,
and "behind" was judged by comparing its release with home's. The watcher's
one try for each release stopped it there. The site now says which release
a boot of each computer would use, and "behind" is judged against that
(seen at 23:07 UTC: four computers, one restart each, none again). Every
computer on Node A boots the layered release, not only the drill one. What
this does not do: give the site itself the release (a re-pin by hand), or
refresh a computer that is always busy. Before that, what was not built: any way to give a running
computer on a site a new release short of a move.

## What is still by hand, and one thing seen and not explained

Node A takes a release by one command run on it after each deploy to home
(`node-a/follow-home.sh` in its private configuration: it reads home's
deployed commit, builds this host on it, switches only when the build
differs, and restarts the controller). Run once at 23:24 UTC it found the
running system already was that build. Nothing runs it by itself: a timer
that switches a host unattended is the owner's to allow.

Seen at 23:25 UTC and not explained: the drill account's computer has had
an engineering run in state running since 22:38:59 with no update since
(a rebase of its applied self-development change onto the new platform
base), and reports one self-development operation and one live capsule.
The refresh is deferred for it, which is the rule. It started ten
minutes after the 22:28 refresh, so the refresh did not interrupt it. Its
event list (78 events, read at 23:26 UTC) shows steady work to 22:44:43,
then a park on a capsule job that ended as a timeout at 23:04:42 after
twenty minutes, one model call at 23:04:47, and nothing in the twenty-one
minutes after. So nothing in the move touched it; whether the silence after
the timed-out job is a long model call or a stall is not known, and it is a
question for the self-development path, not for this record. While it
lasts, that computer stays on the previous release.

## Related

- [The mover's defects on its first real moves](the-mover-defects-of-the-first-real-moves-cluster-2026-12-05.md)
