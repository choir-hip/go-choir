# What the infrastructure mission starts from

Standing: governing | kind: happened | settled-by: a read-only survey of this repository at origin/main ee507f492 and of the Mike repository on the lead's Mac, by a Sonnet investigator, 2026-11-28 | note: the file reading looked at no host; the section "Looked at on the hosts" is the first pass of station I0 and was read-only

Read for
[infrastructure after Exact](../definitions/choir-infrastructure-after-exact-2026-11-28.md).
Each fact says what it rests on: a config file that is deployed or run, code,
or a document's claim.

## Node A

- Declared in the Mike repository, `infra/node-a/` (config). Its
  `configuration.nix` imports the builder key, Mike's workstation VMs, Mike's
  vault, staging and gate, the backup target and the agents VM.
- This repository keeps a stale copy of the backup module
  (`nix/node-a-choir-backup-target.nix`). `docs/archive/node-a-shared-host.md` says
  this repository stopped deploying Node A on 2026-10-09 (document).
- **Nix builder** (config): `nix/node-b.nix:3394-3418` names Node A as a build
  machine with three jobs. With Node A away, Node B builds locally under a
  6 to 7 GiB cap on its nix daemon (`nix/node-b.nix:3422-3425`).
  `internal/builder/builder.go:104-110` turns the remote builder off for
  guest-authored builds.
- **Agents VM** (config): 8 cores, 10 GiB, a 128 GiB home. It holds the
  owner's Claude login and a GitHub token. It is the default `LAND_VM` of
  `scripts/land` and the "build VM" of `docs/current-architecture.md`.
- **Runner VM**: a landing-test runner with no login or token, fed by a git
  push into a bare mirror. It exists only on the unpushed Mike branch
  `infra/node-a-in-line-2026-11-14`. A handoff note says that branch "equals
  what node-a runs" (document). Not confirmed.
- **Backup target** (config): a restic rest-server, append-only, with a weekly
  prune window.
- **Other tenants** (config): Mike's workstations `ws-owner`, `ws-03` and
  `ws-04`, its vault, gate and staging stack.
- **Memory**: about 40 GiB of guests configured on a 31.9 GiB host (the
  out-of-memory problem record).

## If Node A is down for a day

- CI is unaffected: every workflow runs on GitHub-hosted runners
  (`.github/workflows/ci.yml`), and the deploy reaches only Node B.
- Deploys work, with builds on Node B.
- Landing stops: `scripts/land` runs the suites over ssh on the VM; only
  `--local` avoids it. The push to main is made from the lead's checkout.
- The nightly backup fails and its six-hourly freshness unit goes red.

## Backups

- Node B runs restic over a restricted ssh forward to Node A
  (`nix/node-b.nix:352-410`): dumps of the control and graph databases, the
  tape, the sqlite stores and snapshots, and the disk images of the paper
  computer and the owner computer only. The repository password is on Node B
  and in the owner's offline copy.
- Nightly at 02:30 UTC; `restic check` on a rotating subset on Sundays; a
  prune on Sundays keeping two snapshot sets; freshness every six hours.
- The only recorded restore drill is
  `docs/reports/off-host-restore-drill-2026-10-20.md`, before the move to
  PostgreSQL.
- `docs/problems/offhost-backup-prune-has-failed-for-twelve-days-2026-11-20.md`:
  the prune failed from 2026-11-15 and the repository reached 211 GiB of a
  450 GiB quota. No record of a repair was found.
- Provider keys were found in the backup; a test script excludes them; the
  exclusion was not confirmed in a snapshot.
- Mike's own backups are separate; where they go was not read.

## VM kinds

- `VMKind` has one value, interactive (`internal/vmctl/ownership.go:85-89`).
  A VM's record requires a computer id, a user id, a desktop id and a
  credential (`:92-195`). Ownership is one file, `ownerships.json`
  (`cmd/vmctl/main.go:44`).
- No code for a service VM exists, wired or unwired. "Leased leaf VM" is in
  `docs/big-picture.md` only. Capsules are namespaces inside a guest, not VMs.
- What pins a VM to a computer today: the ownership record and boot checks,
  admission and warmness (`warmness_policy.go`), the route authority
  (`route_authority.go`), deploy refresh (`deploy_refresh.go`), and proxy
  checks of the kind (`api_key_computer_authority.go:80,133,443`,
  `compute_status.go:351`, `tape_follow.go:110`).

## Landing and building

- `scripts/land` rebases lanes into a train, picks tests by the import graph
  and runs them over ssh on `LAND_VM` in shards; `scripts/land-queue` handles
  bad lanes. The suites need no secret when the mirror is used; the push
  credential stays on the Mac.
- CI's Nix prebuild and the deploy run on Node B through its gate.

## Mike

- A fork of an open legal-chat product: a Node backend with PostgreSQL 17, an
  auth service, object storage, Redis, a worker and a frontend
  (`docker-compose.yml`), each chat in a per-account workstation VM, and a
  vault of about 1,960 lines of TypeScript.
- Paused. 494 commits ahead of and 362 behind its upstream at 2026-10-30.
- `ws-03` and `ws-04` were assigned to accounts on 2026-10-13 (handoff note).

## A host, in code

There is no host record, host key or writer lease
(`internal/objectgraph/writer.go:75` is a record issuer). Single-host
assumptions found: `nix/node-b.nix:658` (host name), `:243-244` (PostgreSQL on
localhost), `:360` (one backup host); `cmd/vmctl/main.go:44`;
`internal/vmctl/ownership.go` (no host field);
`internal/proxy/execution_identity.go:78-125`; CI's one deploy host and key;
`.github/scripts/node-b-ci-deploy`.

## Looked at on the hosts (station I0, first pass, 2026-11-28T16:21Z)

Read-only, over ssh from the lead's Mac. Nothing was changed.

- **Node A runs five guests**: `agents`, `runner`, `ws-owner`, `ws-03` and
  `ws-04`, plus `mike-staging` and the backup rest-server. So the runner VM
  of the unpushed branch is deployed and up (8 cores, 9 GiB seen inside it).
- **Node A's size**: 12 cores, 31 GiB of memory with 10 GiB available and
  none free; its disk is 953 GiB, 84% used. The guests' resident memory was
  about 6.2, 6.1, 3.4, 0.5 and 0.5 GiB.
- **Last night's backup succeeded** on Node B (2026-11-28 02:52 UTC, twelve
  minutes, a snapshot added). The freshness check passed at 10:34 UTC.
- **The prune and the verify last ran on 2026-11-22, and both succeeded** on
  Node B. The repository on Node A is 160 GiB, down from the 211 GiB of the
  problem record of 2026-11-20. So the prune works again; that record needs
  its ending written.
- Node A's own prune-window unit shows as failed with `timeout`. Its limit is
  two hours and it ended exactly at the limit, after the prune had finished
  at 05:17: that looks like the window closing, reported as a failure. Not
  confirmed against the unit's design.
- **Node B**: 12 cores, 31 GiB with 20 GiB available; its disk is 476 GiB,
  80% used.

Still not looked at: Node A's deployed generation against the two branches;
which VM a landing's suites actually run on; where Mike's backups go; what
`ws-03` and `ws-04` hold; and whether last night's snapshot restores, which
is station I1.

## Looked at on the hosts (station I0, second pass, 2026-11-28T18:40Z)

Read-only, over ssh. Nothing was changed.

- **Landings run in the `agents` guest on Node A.** `scripts/land` defaults
  to it (`scripts/land:108`). It has 8 cores, 3 GiB of memory by its own
  count, and a 125 GiB home disk at 78%; up 13 days. So the first tenant of
  the service kind is today a guest that only Node A's configuration knows.
- **The `runner` guest is up and looks unused.** 8 cores, 9 GiB, booted
  2026-11-14, no login since, its one home folder last written 2026-11-24, no
  runner or landing service in it. Not proved unused: nothing was traced.
- **Node A's configuration** is generation 78 of a system built from
  `/etc/nixos` on the host; no revision is recorded in it, so which Mike
  branch it was built from cannot be read from the host.
- **Mike's backup is on Node A's own disk.** `mike-staging-backup` writes a
  dated folder under the service's own state folder on the same host, checks
  that a restore has the same tables, and deletes folders older than 14 days.
  Last night's run succeeded. Nothing copies it off the host: if Node A's disk
  is lost, Mike's data and its backups go together.
- **Mike's public health check is failing** (`mike-staging-health`, last at
  18:37Z, exit 1). Not investigated: the Mike repository is read-only to this
  mission. Reported to the owner.
- **The prune unit shows failed, by its time limit.** `choir-backup-rest-prune`
  last ran 2026-11-22 05:00Z to 07:00Z and was stopped at its two-hour runtime
  limit; its last lines are the server deleting a lock, listing data and
  shutting down cleanly. Read as the delete window closing on schedule, which
  systemd reports as a timeout. Whether the prune inside that window finished
  is Node B's log to say, not this unit's.
- **`ws-03` and `ws-04`** hold about 270 MB each on the host; `ws-owner` holds
  9.3 GiB. `ws-01` and `ws-02` have folders and no running unit.

## The restore drill (station I1, 2026-11-28T20:20Z)

The existing drill (`scripts/off-host-restore-drill.sh`), run on Node B under
its documented memory cap, into scratch, against last night's snapshot
(`e5181607`, run 20261128T023947Z). The last drill before this was
2026-10-21.

| Piece | Result |
| --- | --- |
| pg | passed: the dumps restored in 90 s (23 GiB); `control` lists 145 entries and `graph` 73, as the run recorded |
| tape | passed: 200 sampled files identical, 0 different, 0 missing; 10 sealed tape segments (20 files, 334 MB) identical; `auth.db` and `mail.db` pass their integrity checks (19 and 22 tables) |
| deletions | reported failure, read as a false alarm: no deletion ledger is in the snapshot because none exists on the live host (the backup logs "no account deletion has begun"). The drill cannot tell "never needed" from "lost" |

What this proves: last night's snapshot can be read, its files are the live
files, and its database dumps are whole. What it does not: that the dumps load
into a running PostgreSQL and answer queries (the drill reads their table of
contents only), that a person's computer boots from restored state, or how
long a full restore takes. The dolt, snap and image pieces were not run (they
apply to snapshots from before the database cutover, or need a stopped test
computer).

The prune is answered by Node B's own status file: the run of 2026-11-22
succeeded (7 runs forgotten, 247 GB to 113 GB, 12 minutes). The weekly verify
of the same day passed its 8/10 subset. The failed unit on Node A is only the
delete window closing.

During the pg piece Node B's disk went from 79% to 84% and returned to 81%
within minutes: a 23 GiB restore is a tenth of what is free.

The deletions false alarm has a fix: [the backup records that no account
deletion has begun](../changes/2026-11-28-the-backup-records-that-no-account-deletion-has-begun.md).
Proved on 2026-11-29: the nightly run of 02:44Z logged that it recorded no
deletion has begun, and the drill's deletions piece on that snapshot
(`71fafad2`) exited 0 and printed the marker's line. The drill ran in a
capped unit on Node B, in a scratch folder that was removed afterwards.
While checking it, the lead ran a read-only `sqlite3` query on the staged
`auth.db` on Node B at 23:10Z, which left an `auth.db-shm` and an empty
`auth.db-wal` beside it in the backup's staging folder. Both were removed
within a minute and the backup had not run in between. A read-only open of a
WAL database writes those files; the fix opens the copy immutable for that
reason.

Also seen: `scripts/off-host-backup-shards-test.sh` fails three checks on the
Mac, on main as well as in the lane. Not examined.

## The graph database loads and answers (2026-11-29T03:17Z to 03:26Z)

The graph dump of snapshot `71fafad2` (run 20261129T024435Z), restored from
Node A and loaded into a throwaway PostgreSQL 17 on Node B (a capped unit at
idle priority, a socket and no network address, removed afterwards):

| Step | Result |
| --- | --- |
| restore of `graph.dump` | 8.5 GiB in 34 s |
| `pg_restore`, two jobs | exit 0 in 393 s, no error line |
| loaded size | 14 GiB (live: 16 GiB) |
| tables | 14, as live |
| indexes | 43, none invalid |
| rows | each table within 0.1% below live, counted about 40 minutes after the snapshot: objects 3,258,503 against 3,260,159; edges 2,483,212 against 2,484,627; capture terms 3,690,788 against 3,691,501; the six empty tables empty |

Disk on Node B went from 94 GiB free to 74 at the peak and back to 93. The
same load ran three times: the first two stopped after `pg_restore` on a
fault in the lead's scratch script (a search for error lines that found none
ended it), not in the dump.

## The control database loads and answers (2026-11-29T03:29Z to 03:37Z)

The same snapshot's control dump, streamed from the repository into the
throwaway PostgreSQL and never written to Node B's disk (so the peak is the
loaded database alone), with a watchdog that would have stopped the scratch
server under 58 GiB free:

| Step | Result |
| --- | --- |
| `pg_restore` from the stream, one job | exit 0 in 396 s, no error line |
| loaded size | 20 GiB (live: 30 GiB) |
| tables | 38, as live |
| indexes | 59, none invalid |
| rows | event receipts 16,157,321 against 16,160,850 live fifty minutes on; lifecycle receipts 33,339, checkpoints 1,527, owner acts 79 and key escrows 57, each equal to live |

Disk went from 94 GiB free to 77 at the peak and back to 93. Streaming is the
way to run this drill from now on: it needs no room for the dump.

So both databases of last night's backup load into a running PostgreSQL with
no repair and answer queries, and the drill's pg, tape and deletions pieces
pass. Not shown: that the platform starts and serves against a restored
database, that a person's computer boots from restored state, and how long a
whole restore of the host takes.

The load is now a piece of the drill, `pgload`
(`scripts/off-host-restore-drill.sh <snapshot> pgload`). Its first run, on
the same snapshot at 2026-11-29T03:50Z, exited 0: control loaded in 317 s (38
tables, 20 GB), graph in 599 s (14 tables, 14 GB), no error line, no invalid
index, 52 tables counted, 77 GiB free at the lowest.

## Where the documents disagree

- `docs/archive/node-a-shared-host.md` says Node A carries only the builder; the
  config also runs the agents VM, the backup target and Mike's stack.
- `docs/system-map.md` calls the backup's state open; `nix/node-b.nix` has it
  enabled.
- The report of 2026-11-28 first called Node A the CI runner; corrected.

## Not known

(Second pass answers several of these above; what is left: what is inside `ws-03` and `ws-04`, which Mike branch built Node A, and whether a restore works, which is station I1.) Whether the runner VM is deployed or used. Node A's live memory and disk.
Whether a backup has run since 2026-11-23, whether the prune works, and
whether anything would restore. Where Mike's backups go. Whether `ws-03` and
`ws-04` hold real data. Mike's real memory use, and any limit a Choir VM
puts on memory.

## The backup repository on the drive (2026-12-01)

The owner, 2026-12-01: backups go on the external drive on the Mac for now.
The older plain copy of 2026-11-24 was deleted on the owner's word after a
check that Node B still held all of it. The repository on Node A
(`/srv/choir-backup`, two sets: daily and archive) was then copied to the
drive by rsync, read-only on Node A: 2,276 files, 150,559,442,083 bytes on
both sides. Every one of the 2,274 files named by its content hash was
re-read on the drive and hashed to its name; the other two are the sets'
config files and match by size. Not shown: a restore run from the drive,
which needs restic and the repository password on the Mac. Not built: the
repeat sync and the check of the copy's age.

The same day the hosts gained an alert path
([change entry](../changes/2026-12-01-host-alerts-mail-the-owner.md)).

## Mike stopped on Node A and copied to the drive (2026-12-01)

On the owner's word ("We can temporarily turn Mike off"; "we may stop
anything on node a") the lead stopped, at about 19:58Z: Mike's containers
(compose stop), its gate and vault with their sockets, its backup and health
timers, the three workstations (ws-owner, ws-03, ws-04) and the unused runner
guest. Nothing was deleted or disabled; each starts again with
`systemctl start`. The agents guest stays up as the landing fallback.
Available memory on Node A went from about 10 GiB to 24 GiB.

Before the stop, Mike's own backup unit ran once more: 142 MB, 75 public
tables live and 75 after its restore check.

Copied to the drive, folder `mike-node-a-2026-12-01`, each stream compressed
with zstd and its sha256 on Node A equal to its sha256 on arrival: the three
workstation home disks (4 MB, 5 MB and 5.3 GB compressed; the two account
workstations were last written on 2026-10-23 and are close to empty) and one
archive of Mike's state folders, vault and container volumes (2.6 GB). The
files are encrypted with age to the Mac's ssh key, because the drive is not
encrypted and the archive holds the vault with its master key.

Not shown: that the files decrypt. The key has a passphrase only the owner
holds; the check is the owner's to run. Until it passes, Node A's copy is
the one relied on and nothing of Mike's there is deleted. Not copied: the
364 GiB of per-turn workstation snapshots, which are undo history.

One failed unit was seen on Node A and not caused by this work:
`choir-backup-rest-prune.service`. It is not yet investigated.

### The Mike copy made readable (2026-12-02)

The copy of 2026-12-01 was encrypted to the Mac's main ssh key, whose
passphrase lives only in the macOS keychain and which the owner does not
remember, so it could not be opened. The lead copied the same four items
from Node A again into `mike-node-a-2026-12-02`, encrypted to the Mac's
host-access key (`id_ed25519_ovh`, no passphrase; it already opens root on
both hosts, so it guards nothing that it did not already reach). Each
stream's hash matched Node A again and matched the first copy's; all four
files were then decrypted on the Mac and hashed to the same value, and the
state archive lists 18,263 entries. The first folder cannot be opened and
is left for the owner to delete. Still not shown: a workstation booted
from its restored disk.
