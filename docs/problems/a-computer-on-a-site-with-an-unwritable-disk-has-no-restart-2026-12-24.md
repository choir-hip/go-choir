# A full host disk left three computers unwritable, and a site computer in that state has no restart (2026-12-24)

Status: open. A fix is built and not proved on a host
([the change entry](../changes/2026-12-24-a-computer-with-an-unwritable-disk-is-restarted.md)):
the site watch stops a guest that confirms its disk is read-only, and restarts
it. A guest on an earlier release needs its VM ended by hand. The three guests
below were restarted that way on 2026-12-24, 07:20Z to 07:28Z, and are
recovered.

## Structural assessment (2026-12-24, after three blocked reviews)

The outage was on a site, where nothing can restart a running computer that
cannot write its marker. Home already can: the operator's restart in place
proceeds without one when the guest gives no usable answer. The first fix put a
site repair into the shared marker request and home's refresh, and every
blocking finding was there: home's stop is not bound to the boot it asked
([separate record](a-markerless-stop-at-home-is-not-bound-to-the-boot-asked-2026-12-24.md)),
and a disk probe ahead of the marker request's busy gate could turn a refusal
during an apply into no answer. The fix is now site only, asked with a request
that writes no marker.

## Problem

After a host's disk fills, a guest's data disk can stay unwritable. A guest in
that state cannot write its planned-restart marker, and on a site every product
act that stops a running computer asks for the marker first and refuses without
it.

## Evidence

From a read-only investigation on 2026-12-24, not re-read from the host by the
author of this record: Node A's disk filled at 2026-12-23T18:49:34Z. d@e
(`vm-70070…`) has been unwritable since (SQLite 778, 1034, then 8), and
`candidate-fleet-e15…` and `candidate-fleet-bf04…` since 18:51. All three were
still unwritable on 2026-12-24.

In the code (read on 38b609883):

- `QuiesceAndHold` and `StopForRestart` (`internal/vmctl/host_ops.go`, near
  lines 763 and 876) answer 502 when the marker cannot be written. The cold
  move and `RefreshInPlace` go through them.
- `RestartInPlace` (`internal/vmctl/cold_move.go`) starts a computer only if
  the site reports it down. A running one is left alone ("already running"),
  and the site watcher acts only on a computer proven down.

A computer at home is different: the operator's restart in place proceeds
without a marker when the guest does not answer (`deployRefreshWith`,
`internal/vmctl/deploy_refresh.go`), and `POST /internal/vmctl/refresh` asks
for none.

## Belief

A site needs an operator act that stops a running computer whose marker cannot
be written and starts it as a crash boot, closing open work as interrupted.
That is what home's operator restart already does.

## Remaining error

- Not checked: that the three guests in fact answer the marker request with an
  error, or that a restart makes their disks writable again.
- Why the host disk filled, and what would have refused writes before it did,
  is not covered here.
- The dispatcher's spin in this state is a separate record:
  [actor-dispatcher-spins-on-a-failed-store-write-2026-12-24.md](actor-dispatcher-spins-on-a-failed-store-write-2026-12-24.md).
