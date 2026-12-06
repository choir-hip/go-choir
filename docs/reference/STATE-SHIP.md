# State shipping: the standby's machinery and how an operator sets it up

The specification is the last section of
[the multi-host design](../design/multi-host-2026-12-02.md) ("The standby: one
state subvolume, shipped as snapshots"). This page says what is built and how
to turn it on. **Nothing runs it yet**: no host sets a role. The unit tests use fakes; the
real tier (below) runs the real binary against real btrfs and PostgreSQL but
has not been run by its author (change entry
[2026-12-06-state-shipping](../changes/2026-12-06-state-shipping.md)).

Program: `cmd/stateship` (package `internal/stateship`). Module:
`nix/choir-state-ship.nix`. One configuration file, in the store, whose path
every unit and key carries; no command takes a path.

| Where | Subcommand | Run by |
| --- | --- | --- |
| source | `send`, `confirm`, `manifest` | the replica's three ssh keys, forced commands |
| source | `reap` | timer, every 15 minutes |
| replica | `pull` | timer, 15 minutes after the last pass ended; no start timeout |
| replica | `rehearse` | timer, daily 04:30; or `systemctl start stateship-rehearse` |
| replica | `check` | timer, every minute; **fails** while a reading is bad |

## Set-up, in order

1. **State is a subvolume** (the one-time move; its own change). Both hosts
   need `btrfs-progs` 5.18 or newer (`send --compressed-data`). Pin the numeric
   owner of every file in `state` to the same values on both hosts.
2. **Keys, on the replica.** Three ed25519 keys, one per command, made on the
   replica and never copied: `ssh-keygen -t ed25519 -N '' -f <dir>/send`, and
   the same for `confirm` and `manifest` (default directory
   `/var/lib/go-choir/secrets/stateship`, mode 0700). Put the source's ssh host
   key line in `known_hosts` there (checked strictly).
3. **The source's options** (a host in its private repository, with the module
   imported): `choirStateShip.role = "source"`, `statePath`,
   `source.snapshotsPath` (same filesystem, outside the subvolume), `keyDirs`
   (label to directory; the same labels on both hosts), and the three public
   halves as `source.authorizedKeys.{send,confirm,manifest}` (no defaults, three
   different keys). It makes the account `stateship`, three
   `restrict,from="<peer tunnel address>",command="sudo -n <program> -config
   <file> <subcommand>"` keys, a sudo rule for exactly those three command
   lines, the reaper timer, and opens the ssh port to the peer on the tunnel.
4. **The replica's options**: `role = "replica"`, `replica.root` (a directory on
   btrfs with room for a full send in staging, the kept snapshots and one
   rehearsal), `keyDirs`, `replica.pg.{uid,gid}` (the data directory's numeric
   owner), `replica.sqliteDirs`, `replica.pg.package` (same major version and
   the same extensions as the source), the three key files.
5. **First pass is a full send** and takes hours; the status file
   (`<root>/status.json`) shows bytes so far. `check` does not alert on its age,
   only on no progress for `noProgressMinutes`. The next passes are incremental.
6. Run `systemctl start stateship-rehearse` once the first snapshot is
   complete; read `status.json`, `rehearsal.checks`.

## The real tier

`scripts/test-state-ship-real.sh <scratch dir>` (root, Linux, btrfs; otherwise it
prints `SKIPPED: needs root and btrfs` and exits 0). It makes two loop-mounted
btrfs images and a network namespace of its own inside the scratch directory,
runs the real `stateship` binary as the source's forced command (ssh replaced by
a local process with `SSH_ORIGINAL_COMMAND`), injects faults on the stream
(truncate, kill the sender, kill the receiver, delete the parent, fill the
replica, step the clock) and asserts after each: nothing incomplete in
`complete/`, every complete snapshot byte-identical to a state the source was
in, at most two snapshots on the source, the next pass recovers alone, a full
resend only after the reaper dropped the parent. The rehearsal case uses a
real cluster with a hostile `postgresql.auto.conf` (a positive control proves
the hostile `archive_command` does fire when unprotected), a `pg_wal` link
refused at the source, a connect from inside the namespace that must fail, and
a `SIGKILL` of the rehearsal followed by the next run's sweep. See the script's
header for what it touches (only the scratch directory) and how it cleans up.

## What it refuses (each is a test)

An argument that is not `none` or an identifier the source issued (a path,
shell metacharacters, traversal, an empty or long string, extra words); a
confirm for an id the source never issued; a send when a standing condition
fails (copy-on-write off anywhere under state, a nested subvolume or mount, the
`autodefrag` or `nodatacow` mount options, quota groups, a scheduled defragment
or balance timer) or when free space is below the floor; a symlink under state that leaves the subvolume (`pg_wal`, a tablespace); a
manifest of a directory with a symlink or an unreadable name; a second send
while one runs, and a send whose peer stopped reading for `sendIdleMinutes`; on the replica a receive that
did not exit zero, a sender that did not, a subvolume that is not read-only, or
a received identifier that is not the one announced.

## What `rehearse` proves, and what it does not

On a writable snapshot of the newest complete one, in a network namespace with
no route out, with a leftover `postmaster.pid` removed and the rehearsal's own
configuration: PostgreSQL recovers; `pg_amcheck` (time-boxed; a timeout is
recorded as `timed_out`, and the rehearsal is then `inconclusive`: only a rehearsal
where every required check passed is `pass`, and `check` alerts on anything else); `PRAGMA integrity_check`
of every `*.db` under `sqliteDirs`; and the reference check below. It starts no
service and reads no key.

The rows do not name tape segments. What they name, and what is checked
(`RefResult` in `internal/stateship/refs.go`):

- Objects: `graph.og_objects.body_ref` and `body_size`. Every named file is
  present, regular, and exactly that size. Files under `sha256/og` that no row
  names are counted, not failed (the artifact collector removes unnamed bodies
  after a grace period).
- Capture bodies: `sha256:<hex>` strings in the metadata of `choir.web_capture`
  rows. Presence only; no row records a size and the bytes are not hashed.
- Tape: `control.computer_event_index` names events by digest and computer. For
  every computer, the newest row's event reads back through `tapestore.Reader`
  (hash verified); every `tape-seg/<computer>` directory is a computer some row
  names (an unnamed one fails); a deterministic sample of `tapeSample` computers
  is read whole with `Reader.Scan` (every record, sealed size and index).

Not checked: every older event, payload and receipt digest, and the whole tape
of computers outside the sample. "Zero missing" is a pass of what is listed.

## Order, space and alerts

The newest snapshot is the last received (a sequence recorded on receipt in
`complete.json`), never the latest by name or clock; the parent of a pass, the
prune and the rehearsal use it. The source's reaper drops the confirmed snapshot
near the floor and, when no send is running and space is still short, the
in-flight one of a pass that died; if space is still short it fails (an alert,
not a silence). Three passes in a row failing on one parent make the next a full
send. `check` also fails when no rehearsal finished in `rehearsalMaxAgeHours`,
when a pass is marked in progress but its lock is not held, and when no
complete snapshot exists for `maxSendHours` however the passes ended.

## Alerts

`check`, `pull`, `rehearse` and the source's `reap` are oneshot units that fail
when something needs a person; `scripts/node-b-host-alerts` mails a failed unit.
That sweep is in Node B's configuration, not in `nix/choir-site.nix`: the module
therefore requires `replica.alertService` to name a service that exists on the
host (the units start it on failure), and refuses to evaluate without it.
