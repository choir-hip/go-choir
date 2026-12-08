# The paper has had no snapshot for eleven days: its store is too big to copy on its own disk, and a lost disk would be refused (2026-12-08)

Standing: governing | kind: happened | settled-by: a snapshot of the paper that lands as a new row in `computer_snapshot_roots` with a head within 540,000 events of its tape; then a lost-disk rebuild of a computer with a store of the paper's size (a copy of it, on d@e's account) that finishes inside its deadline

## Problem

`docs/system-map.md` says a snapshot producer "ticks every 10 minutes" and
that a snapshot "bounds a rebuild's replay to at most 720,000 tail events".
The first half is a tick that only asks whether a snapshot is due. The second
half is false for the paper today: its newest snapshot is 2.1 million events
behind its tape, and the code refuses a rebuild from a base further back than
720,000. The paper cannot take a new one: its store has outgrown the disk
the capture copies it onto. Nothing alerts; the producer logs one refusal
every ten minutes in a guest console log that rotates in a few hours.

## What the two things are

- A snapshot (`internal/snapshot`, `internal/agentcore/snapshot_producer.go`)
  is the computer's whole `state.db` as sealed 4 MiB chunks, made by the
  computer's own guest. The producer copies the store to a scratch file on
  the guest's data volume, witnesses the copy, seals and uploads the chunks
  to the host, declares the chunk digests in plaintext to the host
  (`computer_snapshot_roots`: root, head sequence, chunk list), and appends
  a sealed `snapshot_recorded` event to the tape that names the root. Bytes:
  chunks on the host's disk (corpusd's chunk store), the root named on the
  tape. Read by: a lost-disk rebuild and an in-place rematerialize
  (`internal/agentcore/restore_snapshot.go`: scan the tape for snapshot
  events, take the newest within the bound, install it, replay the tail).
- A checkpoint (`internal/platform/checkpoints.go`, `cmd/checkpointd`,
  `internal/selfdevprotocol`) is a signed record binding an accepted event
  head to a state commitment and a manifest, published by the guest's
  checkpoint cadence or by the owner, judged by checkpointd (verdict rows in
  `computer_checkpoint_verdicts`). It carries no store. It is the restore
  point for self-development apply and rollback without replay. A rebuild
  does not read it: the restore comment says "a snapshot plus the tape tail
  is the only start point other than genesis".

## Evidence (read 2026-12-08 01:45 to 01:50 UTC)

Head and snapshot, from `computer_event_heads` and `computer_snapshot_roots`
on home, against the 720,000 bound:

| computer | tape head | newest root head (made) | tail | root chunks |
| --- | --- | --- | --- | --- |
| paper | 16,590,893 | 14,492,539 (2026-11-26 16:41) | 2,098,354 | about 14,170 (about 55 GiB) |
| owner's primary | 773,135 | 757,583 (2026-12-03 18:48) | 15,552 | about 130 (about 0.5 GiB) |
| drill (d@e) | 216,924 | 216,250 (2026-12-07 08:09) | 674 | about 220 (about 0.9 GiB) |

(Chunk counts are the declared lists' lengths, estimated from their text
size; the byte sizes assume full 4 MiB chunks, so they are ceilings.)

The tape agrees: the newest `snapshot_recorded` receipt of the paper is at
sequence 14,507,048, 2026-11-26 16:41; of the owner's, 757,584, 2026-12-03
18:48. `created_at` is the host's stamp when the root was declared (the
upsert rewrites it); the table keeps the newest four roots by head, two for
a store over 2,048 chunks, plus a chain of older roots reaching the bound
(`internal/platform/snapshot_roots.go`), so five rows for the paper are
retention, not a gap.

Why the paper has none (its guest's console, `vm-state/<paper vm>/console.log*`
on home, 00:11 to 01:41 UTC): every ten minutes,
`runtime: snapshot refused (retry in 10m0s): free space 36185427968 bytes on
the data volume is under the 89839919104 bytes this capture needs: the
store's 87692435456 bytes for the scratch copy plus the 2147483648-byte
floor`. The store is 81.7 GiB (51.3 GiB on 2026-11-23, system-map); the
data volume is 128 GiB (`data.img`, 137,438,953,472 bytes). A capture
copies the whole store, so it needs the store free beside the store: a store
over about half the volume can never be captured, whatever is deleted. The
store passed that line, by the numbers above, near 2026-11-27, a day after
the last snapshot. The refusal is the designed free-space guard
(`snapshotFreeFloor`, scratch copy in `snapshot_producer.go`), correct and
silent. The files that record it are the guest console only: the host's
journal holds no producer line, corpusd has no refusal to log, and the host
has no check that compares a computer's newest root to its tape head.

The owner's computer is not stale; it is not due. A snapshot is due by
ceiling (540,000 tail events), by interval (seven days since the last began)
or by replay estimate (tail over 113 events/s past four minutes, 27,120
events, and past a floor from the last capture's cost). Its tail of 15,552
estimates 138 s, so the interval fires next about 2026-12-10 18:48. The
"every 10 minutes" is how often that question is asked. Its last snapshot was
made while it ran on home; it moved to the site on 2026-12-05 and has made no
snapshot since (the console logs show only the boot-time scratch sweep). The
path the site's guest takes to deliver a root and its chunks to home (the
relay's `PUT files/snapshot-root`, carried since about 2026-12-06 22:00 UTC)
has therefore not carried a root yet: unproved. That computer has also
rebooted six times on 2026-12-07 (06:02 to 01:04), which does not touch the
trigger but each boot re-runs the producer's attempt guard.

Checkpoints: `computer_checkpoints` holds 711 rows for the drill computer
(newest 2026-12-07 22:52), 6 for the owner's (all 2026-08), and none for the
paper. The guest compiles the cadence off
(`internal/agentcore/checkpoint_cadence.go`); the host turns it on for the
computers `VM_CHECKPOINT_CADENCE_ONLY` names, and `nix/choir-home.nix` names
the drill computer and `class:test` only. The paper is not selected, so zero
rows is the configuration, not a failure, and checkpointd's timer (a verdict
settler, every minute) has nothing to settle for it. This closes open
question 5 of the map. A checkpoint is not a rebuild input, so it does not
cover for the missing snapshot.

## What a lost disk costs today

The paper: refused. `snapshot.PlanCandidates` drops every snapshot more than
720,000 events behind the target, and `restore_snapshot.go` then returns
"no snapshot at or below recovery target ... exceeds the 720000-event replay
bound"; the recovery plan refuses the same tail ("publish a fresher base").
There is no path to genesis for a 16.6 million event chain. With the bound
lifted, it would be the 55 GiB of chunks plus 2.1 million tail events: 1.9
to 5.2 hours of replay at 298 and 113 events/s, against a 90-minute boot
budget and a ten-minute restore request. Tape bytes for the tail are not
measured here (about 89 GiB of tape host-wide, mostly the paper's 16.6
million events, suggests the order of ten GiB). The scan that finds the
snapshot events reads the tape from sequence zero (`ScanAll`, `after := 0`),
16.6 million events for the paper: measured on d@e's 0.2 million only.

The owner's primary: a rebuild would install the 2026-12-03 snapshot
(about 0.5 GiB) and replay 15,552 events, about two to three minutes at the
assumed rates, plus a scan of 0.77 million events. Not rehearsed on this
computer; unproved from the site, since the tape and chunks sit on home.

Proved so far: only the drill account. The lost-disk rebuild of 2026-10-30
(1,007 of 1,007 files) and the in-place rematerialize of 2026-11-15 (283 s)
are on a store of about 1.1 GB. Nothing has been done on a store within two
orders of magnitude of the paper's.

## Cause

1. The capture's design copies the store whole onto the same volume. That
   fits a store up to about half the volume. The paper's store grows about
   2 GiB a day on a fixed 128 GiB volume; nothing resized either.
2. The refusal has no consumer. It is logged in a console file that
   rotates in hours; the host does not compare a computer's newest root to
   its head; no alert fired in eleven days.
3. The map's sentence read the tick as the cadence and the bound as a
   guarantee. The bound holds only while the producer succeeds.

## Belief

The paper's data is intact on its disk and its tape (the tape head moves:
about 186,000 events a day). The rebuild guarantee is not: it fails the
day the disk fails. Growth is steady, so the paper's tail grows about 0.19
million a day with no repair. The owner's computer is healthy by design, with
one untried hop (site to home).

## Remaining error

- The date the paper's refusals began is inferred from the store's growth,
  not read: the console logs available cover about five hours; no earlier
  line exists on either host.
- The paper's current free space (36 GB of the 128 GiB volume) was read from
  the refusal lines; what fills the other 10 GB beside the 87.7 GB store
  (WAL, scratch left over, other files) was not looked at.
- Tape bytes of the paper's tail and the whole-tape scan time are estimates.
- A capture that streams pages out without the scratch copy is built
  (2026-12-08, `changes/2026-12-08-the-snapshot-streams-the-store-and-copies-nothing.md`):
  it needs 4 GiB free instead of 87.7 GB plus 2 GiB, and so the paper's
  36 GB would be enough. Not deployed, and not run on a store of the paper's
  size: how long the read transaction is held at 82 GiB, how fast the log
  grows meanwhile (it may take half the free space above 2 GiB, 17 GiB at
  36 GB free, and the capture ends without a record past that), and the
  host's room for the new chunks are open. The log's growth in bytes per
  event was not measured here. The capture's time budget is fixed at 90 minutes
  and its time at 82 GiB is unmeasured; chunks already uploaded persist on the
  host, so a retried capture makes progress.
- The site-to-home delivery of a snapshot root and chunks has not run.
- The restore of an 82 GiB store has never been run, anywhere. Estimated:
  write and digest about 36 MB/s plus `quick_check` about 76 MB/s, measured
  on the Mac on a 1.3 GB store with the chunks in memory (36 s in all), which
  is about 40 minutes at 82 GiB before the tail replay; the network between the
  host and a guest is not in that number. The boot's deadline for it is now
  the snapshot's size over 20 MiB/s above 30 minutes (100 minutes at 82 GiB,
  `snapshot.RestoreDeadline`), longer than the host's 90 minute boot window
  (`nix/choir-home.nix:1410`; the code's default is 20 s,
  `internal/vmmanager/manager.go:534`) because the host extends the window
  while the guest reports progress: `waitForGuestReady` compares
  `ReplaySequence` and `ReplayProgress` of the 503 "replaying" answer, resets
  its stall clock on a change and fails only a replay unchanged for
  `ReplayStallTimeout` (25 minutes, `nix/choir-home.nix:1422`). Before this
  change the server did not listen during the restore, so the host saw
  connection refused and only the boot window applied; the guest now answers
  with a gate whose `progress` advances with real work (tape events scanned,
  chunks written, a heartbeat while the integrity check runs under its own
  deadline). The in-place rematerialize (ten minutes) refuses a snapshot over
  about 2.8 GiB. A graceful stop (SIGTERM) during a boot restore cancels the restore's context and is reported as a base refusal (`base_unavailable`), not as a stop; the next boot starts the restore again from the beginning (nothing partial is installed). Not proved: that a real host's probe sees the gate through
  the VM's network path, and any restore of this size. The drill: restore a copy of the paper's snapshot on d@e's
  account at boot, timed, with the host's readiness probe watching.
- The alarm for the first fix owed is built (2026-12-08, `changes/2026-12-08-snapshot-currency-alarm.md`) and not deployed: until it has run on home and mailed, it is unproved. It names the computer and its tail, not the reason; the guest's refusal reason has no channel to the host (the guest reports no producer status on any route the relay carries), so the console is still where the reason is read. It does not make the paper's capture possible; the other two fixes owed stand.

Fixes owed, in order: the host alerts when a computer's newest root is
further from its tape head than the bound (or half of it), from tables it
already holds; the paper's capture is made possible (a volume with room, or a
capture without the full scratch copy); a lost-disk rebuild of a copy of the
paper's store on d@e's account, timed; the map's sentence is corrected to say
due-by-ceiling-interval-or-estimate and that the bound holds only while
captures succeed (same change as the alert).
