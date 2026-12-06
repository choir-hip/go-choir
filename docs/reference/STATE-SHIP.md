# State shipping: the standby's machinery and how an operator sets it up

The specification is the last section of
[the multi-host design](../design/multi-host-2026-12-02.md) ("The standby: one
state subvolume, shipped as snapshots"). This page says what is built and how
to turn it on. **No host runs it**: no host sets a role. The unit tests use fakes.
The real tier (below) runs the real binary against real btrfs and PostgreSQL: it
passed on Node B on 2026-12-06 (fifth run), see "What has run" at the end. Change
entry [2026-12-06-state-shipping](../changes/2026-12-06-state-shipping.md).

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
   btrfs with room for a full send, the kept snapshots and one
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

## Facts about btrfs this design rests on

- **A received subvolume is read-only, and a read-only subvolume cannot be
  renamed into a different directory.** `vfs_rename` (`fs/namei.c`), when the
  parent changes and the source is a directory, asks `inode_permission(source,
  MAY_WRITE)` ("we'll need to flip '..'"); `btrfs_permission` (`fs/btrfs/inode.c`)
  returns `-EROFS` for `MAY_WRITE` when `btrfs_root_readonly(root)`. Setting
  the subvolume writable to move it clears its received identifier, which is
  what an incremental parent is found by. So there is no staging directory: a
  snapshot is received straight into `complete/` under its own name, and it is
  complete only when `complete.json` names it (written, and fsynced with its
  directory, after the accept rule). Anything else in the directory is an
  incomplete receive: swept at the start of the next pass, never a parent, never
  rehearsed, never counted. A rename inside one directory is not used (no
  documentation was found that allows or forbids it, and the record is
  sufficient).
- Creating a snapshot of a read-only snapshot is allowed (the rehearsal's
  writable copy). Deleting a read-only snapshot is allowed, and deleting the
  parent of a received child is allowed (nothing in btrfs links them; the child
  is found by its received identifier). **Observed on Node B (kernel 6.18,
  2026-12-06): deleting the parent of a live `btrfs send` is not refused**; the
  send then fails and the replica sees an empty stream. The design therefore does
  not rely on any refusal by the kernel: the source holds a send lock for the
  whole stream, and confirm, the reaper and every drop wait for or skip it.
- **NixOS's `postgresql.conf` link.** The NixOS postgresql module
  (`nixos/modules/services/databases/postgresql.nix`, `preStart`) runs `ln -sfn
  "<store>/postgresql.conf" "<dataDir>/postgresql.conf"` at every start;
  `pg_hba.conf` and `pg_ident.conf` are not linked there (`hba_file` and
  `ident_file` in the generated configuration name store paths). So the source
  allows exactly the names in `source.hostConfigLinks` (for Node B,
  `<data directory relative to state>/postgresql.conf`) and only with a target
  under `/nix/store/`; `pg_wal`, `pg_tblspc` and every other link that leaves the
  subvolume still refuses the send. The rehearsal sets aside any `postgresql.conf`,
  `pg_hba.conf` or `pg_ident.conf` that is a link in its writable copy (the store
  path is of the other host) and supplies its own. A restore on the other host
  needs no action: that host's `preStart` rewrites the link to its own store path
  at the next start (`ln -sfn` replaces the old one).

## What a planned switch asks of shipping

(docs/design/planned-home-switch-2026-12-06.md, station B1.)

- **Freeze.** While `freezeFile` (default `/var/lib/go-choir/stateship.freeze`)
  exists, every command refuses: `send`, `confirm`, `manifest`, `reap`, `pull`,
  `rehearse`, `pin`, `unpin`. `check` only reads: it says the host is frozen and
  exits 0, so a planned freeze does not page. The final pass names itself:
  `stateship -config <file> -override-freeze pull` on the replica, which puts the
  word `final` before the arguments of the source's three forced commands (the
  source's grammar is `[final ][full ]<none|id>`; `final` also makes the new
  snapshot pinned). The flag is a local command and is refused when
  `SSH_ORIGINAL_COMMAND` is set; the word `final` is the ssh form and is what a
  holder of the send key could also say.
- **What the freeze binds.** It binds the timers and every local command. Against
  the peer's send, confirm and manifest keys it is **advisory**: `final` and `full`
  are part of the source's grammar. While the host is frozen those keys can make one
  in-flight send at a time (the next send replaces it), confirm what they were
  sent (at most one pin; a new one replaces the old), and start a full send where
  there is no confirmed history. They cannot accumulate pins or snapshots, drop a
  newer or in-flight snapshot, run a local command (pin, unpin, `-override-freeze`,
  `reap`) or name a path. To bind the peer too, revoke its authorized keys.
- **Pin.** A snapshot made by a `final` send is pinned on the source **when it is
  confirmed**, not when it is made, and at most one pin exists: a new confirmed
  final replaces the previous pin (which, being older, is then dropped). An
  unconfirmed final in flight is replaced like any other in-flight snapshot. On the
  replica the header's `pin=1` pins it on receipt and replaces the previous pin
  there. A pinned snapshot is never dropped by confirm, the reaper or any
  housekeeping, and retention neither prunes nor counts it, until `stateship -config
  <file> unpin <id>` (a local command on each host; `pin <id>` likewise). The
  reaper's message names a pin that holds space when nothing else is left to drop.
- **No automatic full send.** A source with no confirmed history (its record
  has never confirmed a pass: a new source, or a lost record) refuses a full send
  unless the caller says `full` (the replica's `pull -full`, the operator's act).
  With history a full send is automatic, as before, when the parent is gone (the
  reaper's way out).

## The end of a stream, and what the replica trusts

`btrfs receive` is not trusted to notice a truncated stream.

**Observed on Node B (real tier, 2026-12-06; btrfs-progs from the pinned
nixpkgs, kernel 6.18; the version string was not logged in these runs, the script
now prints it):**

| Stream given to `btrfs receive` | Exit | Message | Subvolume left |
| --- | --- | --- | --- |
| whole, 16784895 bytes | 0 | `At subvol …` | read-only, with a received UUID |
| the END command removed (a clean cut on a command boundary), 16784885 bytes | 1 | `ERROR: unexpected EOF in stream` | **writable, no received UUID** |
| cut 5 bytes into END | 1 | `ERROR: short read from stream: expected 10 read 5` | writable, no received UUID |
| cut mid-command anywhere (full and incremental streams, a killed sender) | 1 | `ERROR: short read from stream: expected N read M` | writable, no received UUID |

So this `btrfs receive` refuses a stream without its END command, and the trailer
is defence in depth, not the only guard. A failed receive leaves that subvolume
in `complete/` with no entry in the record: the next pass's sweep deletes exactly
it (real tier: exactly one unrecorded, writable, identifier-less leftover after a
cut or a kill, none after the recovery pass; fake tier: the sweep calls the
subvolume delete once, on it). The design does not rest on any of this: After `btrfs send` exits zero the sender appends a 64-byte trailer
(`stateship-end 1 bytes=<16 hex>`, padded) with the number of bytes btrfs wrote.
The replica withholds the last 64 bytes from `btrfs receive`, and accepts the
snapshot only if they are a valid trailer whose count is what receive was given
and receive read to the end. A stream cut anywhere, or a killed sender, has no
valid trailer, whatever receive's exit status was (`TestTruncatedStream…` in the
fake tier, whose receive exits zero on a cut; the real tier cuts real streams).

## Modes of the replica's directories

`complete/` (the received snapshots) is 0700 root. The rehearsal runs PostgreSQL
as an unprivileged user on a writable copy under `rehearsal/`, so the path to it
must be traversable: the replica root and `rehearsal/` are 0711 (others may pass
through a name they know, never list); the copy's own modes are the state's own.
`status.json` is 0600.

## A refusal reaches the replica in-band

A source that refuses writes one line, in place of a stream's header (and as the
whole stdout of `confirm` and `manifest`): `stateship-refused 1 <code> <text>`.
The replica reads it, prints the code and the text, records it as the pass's
error, does not count it against a parent, and exits with status 4. Codes:
`no-history` (run `pull -full`), `frozen`, `busy` (a send or a lock is held),
`standing` (a standing condition of state fails), `space` (below the floor),
`grammar`, `unknown-id`. The reason does not travel by stderr: an ssh forced
command's stderr is not something the design relies on, and the fake transport
runs the source through the same entry point as the forced command and drops its
stderr, so a refusal that only reached stderr would fail the fake tier too. (The
real tier's first transport kept the source's stderr in a variable nothing read,
and the fake returned the source's error as a Go value; both hid that the replica
could not say why.)

## What has run (and what has not)

The real tier ran six times on Node B on 2026-12-06 (PostgreSQL 17, from
nixpkgs, as an unprivileged user; kernel 6.18). The fifth, at `7c13898e6`, passed
(23 cases, one skipped: the helper child of the kill case); the sixth, at
`a217fab34` (after the second review), passed: 24 cases, one skipped, nothing left
behind. The ssh tier (below) was added after the sixth run and has not run. The earlier runs found, and the program
and fixture now answer: btrfs cannot rename a received subvolume across
directories; a `pg_ctl restart` without `-l` hangs the fixture; deleting the
parent of a live send is not refused; the replica root must be traversable by the
database's user; a cut that lands after the stream's end proves nothing (every
fault now asserts it fired); the source's reason for a refusal did not reach the
replica (now an in-band record); the fixture's images filled up (cleanup per
scenario).

**Proved on real btrfs and PostgreSQL**: full and incremental passes
byte-identical to the source's state; truncation, a killed sender, a killed
receiver, a parent deleted mid-stream, a full replica, a clock stepped back
three days; the reaper and the full resend after it; each standing condition
(a no-COW file, a nested subvolume, a `pg_wal` link leaving the subvolume,
`autodefrag`, quota groups); the manifest; no automatic full send, freeze, final
pass and pins through the real binary as a subprocess; the rehearsal on a real
cluster (crash recovery of WAL after the last checkpoint, `pg_amcheck` with the
contrib extension installed in the copy: the structure check ran and passed,
SQLite integrity, the object reference check), a hostile `postgresql.auto.conf`
(a positive control fires the `archive_command`; the rehearsed server never does),
no network inside the namespace, and a SIGKILL of the rehearsal followed by the
next run's sweep.

**Measured (run 6): the standing file walks.** 30,216 entries (the no-COW ioctl and the symlink scan, on a read-only snapshot) took 214.7 ms: 7.1 microseconds per entry, about 7 seconds per million entries. That is a warm page cache on a loop image on an idle host; a cold cache on a busy 300 GiB tree will be slower, and the cost scales with the number of entries, not the bytes. No figure for the production tree is claimed.

**The ssh tier** (`internal/stateship/real_ssh_test.go`; needs `sshd`, `ssh` and `ssh-keygen` on PATH: `nix-shell -p openssh`; **passed on Node B, run 8, 2026-12-06, openssh 10.5p1, commit `25c056149`: 28 cases passed, one skipped, nothing left behind**): the production `sshRemote` and `sshStream` against a real sshd the fixture starts inside the scratch directory (its own host key, its own `sshd_config` on a high loopback port, pid file and log in the scratch directory, no password, its own `known_hosts`; nothing of the host's sshd, keys, `~/.ssh` or agent is read; the client passes `IdentityAgent=none`). Its `authorized_keys` use `AuthorizedKeyLine`, the form the module writes, and a unit test and the eval script pin the same literal. What it proved, through that sshd: a full pass and an incremental pass accepted, each in well under the 15-second drain grace (receive returns at END before the trailer arrives; the trailer is read before the stream is closed); confirm and manifest through their own keys (an unknown id is a typed refusal); a frozen source refused with its code and the next pass accepted once it is lifted; the forced command refusing an extra argument, shell metacharacters, a different command and a key used for another command, each in-band, with a marker file proving no injected command ran and no snapshot made; and the ssh client killed mid-stream (refused, then recovered with an incremental pass, not a full resend). The first attempt (run 7) failed every case with `Permission denied (publickey)`; the sshd's log said `User root not allowed because account is locked`: with `UsePAM no`, sshd refuses a locked account (root on NixOS has no password) even for a public key. The fixture now prefers `UsePAM yes` and falls back to `no`, after `sshd -t` and a preflight probe, printing the sshd's log and the client's `-v` output when anything fails. **The consequence for the product:** the source's `stateship` account is a system user with no password, which NixOS locks the same way, so the host's sshd must run with PAM on; `services.openssh.settings.UsePAM` is true by default in the pinned nixpkgs, and the module now refuses a source whose host sets it false. Whether the pass fails against the order `a217fab34` replaced was **not built against ssh**; it was shown only in the fake tier.

**Not proved** (the residual of the ssh tier): the sudo hop (here sshd runs as root and the forced command runs the binary directly: the module's `sudo -n <program>`, its sudo rule, `env_keep` of `SSH_ORIGINAL_COMMAND` through sudo), the real unprivileged `stateship` account (with a locked password, under the host's PAM stack), `from=` with the real tunnel address (here 127.0.0.1), the host's own sshd configuration, and ssh over a real network (keepalives, a dead tunnel). Also: the Go package inside `nix/choir-state-ship.nix` was evaluated, never built; the tape reference check ran on an empty tape (0 computers, 0 scanned whole) and the capture-body check on none, so `Reader.Scan` and the newest-event read were exercised only by the fake tier; a full send of hours; iptables on the source (the evaluation test uses nftables); and the alert service on Node A, which does not exist yet.

## What the 0711 mode exposes

The replica root and `rehearsal/` are 0711 so the rehearsal's database user can
reach its writable copy: any local user who knows or guesses the path
`<root>/rehearsal/w-<snapshot id>/…` can traverse into the copy and read what the
copy's own modes allow them to read (the top directory of the copy is the
state's top directory, usually 0755, so its names can be listed; each tree inside
keeps the state's own owner and mode, so the database files are 0700 to the
database's user and the rest is as private as it is on home). They cannot list
the replica root or `rehearsal/`, and `complete/` (the received snapshots),
`run/` and `status.json` are not reachable. The window exists only while a
rehearsal runs: the copy is deleted when it ends. A replica host with untrusted
local users should not be given this role until the rehearsal runs in a mount
namespace of its own (not built).

## Changes after the second review

- **The trailer is read before the stream is closed.** `btrfs receive` stops at
  its END command, before ssh has delivered the end of the pipe, and closing the
  stream first discards the trailer. The replica now verifies the trailer (bounded
  by a 15-second drain; a stream that does not end is aborted and refused) and only
  then closes. Proved in the fake tier with a transport that delivers END, lets
  receive return, and delivers the trailer 200 ms later, and whose `Close` drains and
  discards as `sshStream.Close` does; the old order fails that test with
  `read/write on closed pipe`. **Over a real sshd this has not run**: the real
  tier's transport is a local process. A throwaway sshd in the scratch directory,
  with the module's `restrict,command=` form, is owed.
- **Confirm drops only what is older** than the confirmed snapshot, never a newer or
  an in-flight one. A confirm for a snapshot a newer confirmed one has superseded
  changes nothing and answers `superseded`.
- **The standing file walks run on the snapshot just taken** (read-only, so no file
  vanishes under them and live state is not scanned under a lock); a failing
  snapshot is dropped and the send refused with `standing`. The structural checks
  (mount options, nested subvolumes, mounts under state, quota groups, the exact names
  of the maintenance timers) stay on the live filesystem. The cost of the walks is
  per entry (an open and an ioctl, a directory entry), not per byte; the real tier
  times it on 30,000 files (`TestRealStandingWalkCost`) and logs the rate and the
  extrapolation to a million entries: see the first run's log; no number for a
  300 GiB tree is claimed here.
- **An incremental pass needs only the floor.** Only a full send needs the state's
  size plus the floor. Retention runs (never the newest, never a pin) before the
  space check; the refusal names what would free space.
- **A parent failure is counted only when a valid header for that parent arrived**
  and the receive or verification then failed; a tunnel outage before any header
  never forces a full resend.
- **The rehearsal's stop** signals the server's whole process group, waits until no
  process is left in the namespace (killing what remains), and only then deletes the
  namespace; the sweep does the same. The real tier asserts that no PostgreSQL on a
  rehearsal copy survives a stop, or a kill followed by the next run's sweep.
- Smaller: only an entry's ENOENT means "gone" (any other stat error fails the pass,
  so a sweep cannot delete a recorded snapshot); stall and idle detection use the
  monotonic clock; a link that resolves through an allowed store link is refused;
  the reference check fails when it finds nothing to check or the artifacts directory
  is absent; timers are matched by exact name; the replica units require their mount;
  a source requires an alert service like a replica does; the dialled port
  (`replica.peerSshPort`) and a source's own (`sshPort`) are two options.
- **Only a refusal before the header is typed.** A source that fails after it has
  started the stream (btrfs send failing midway) is seen by the replica as a failed
  receive or a missing trailer, not as a coded refusal.
- **Retention windows** are bucketed by the wall-clock time recorded at receipt;
  after a clock step backwards two windows can collapse and retention keep fewer than
  six plus three. The newest, and every pin, are always kept (they are ordered by the
  receipt sequence, not the clock).
- **Named residual: the 0711 modes.** Both reviewers say a private mount namespace for
  the rehearsal's PostgreSQL is materially safer (no traversable name, the copy bound
  at a path only the database's user can reach). It is not built: it needs a second
  mount operation inside the namespace wrapper, which the passing real tier has not
  exercised. The 0711 exposure above stands, and a replica with untrusted local users
  should wait for it.

## The pin rule has one place

A snapshot becomes confirmed in one function (`confirmLocked`), called by `confirm` and
by the source's parent path (a replica that names a snapshot as its parent has it
complete, so its confirm was only lost). A final snapshot, once confirmed there, unpins
every other and is pinned itself, and what is older is dropped; the record's invariants
are `Final && confirmed => Pinned` and at most one pin, repaired when a record is loaded
and refused when one is saved. The local `pin <id>` moves the one pin (an unpinned
final stops being the switch's final). **An in-flight final that has not been confirmed
is never replaced or reaped while the host is frozen** (the freeze file exists exactly
during a switch): only another final pass replaces it, and after the freeze is lifted it
is an ordinary in-flight snapshot. A final that never confirms is resolved by the
operator with the local `pin <id>` (keep it) or a second final pass (replace it); while
frozen, a short-of-space source reports it by name rather than dropping it. At most one
unconfirmed final is ever in flight: a peer that repeats `final` replaces it, it does not
add one.

## Only "not found" means gone

Every place the package reads an error from stat, readdir or open as an answer, and the
verdict: the replica's `loadComplete` and the source's `reconcile` treat only ENOENT as
"gone" and fail the pass on anything else (before anything is saved or swept); the
freeze file is read fail-closed (an unreadable freeze is a freeze); the replica's
check that a received snapshot's place is free fails closed, as does reading its
directory after a receive; `loadRecord`, `loadComplete` and the status read treat only
"not found" as "none yet"; the manifest, the reference check and the rehearsal's
configured-directory checks report an error as a failure, never as nothing; `sweepOrphans`
and the sweeps return without deleting when their directory cannot be read (safe:
nothing is destroyed on an error); the rehearsal's sweep may remove a rehearsal copy
(never a received snapshot) when `Info` fails, which is bounded to the writable copies.

## Closing details of the third review

- **A record that breaks the pin rule is repaired on load, and says so**: with several
  confirmed finals the newest keeps the pin, the others stop being final (so the record
  can be saved), and the log names the old and the new ids.
- **An unreadable freeze file** is reported as such ("cannot be read: ...; treated as
  frozen") by the refusals. `check` on it does not exit 0: it exits with status 5 and
  says why, so the unit fails and the host's alerting (a failed unit is mailed) tells
  someone; on a readable freeze file (a planned freeze) it exits 0 and says the host is
  frozen.
- **The exception to "at most two snapshots" while frozen.** An unconfirmed in-flight final
  is kept while the host is frozen, so during a freeze the source can hold three
  unpinned snapshots (the parent, that final, and the current one under an override). I
  chose to state it rather than protect "only the newest", because there is at most one
  such final (a second final pass replaces it; an ordinary pass cannot add another), the
  reaper's message names it and says it is a deliberate third snapshot, and it ends when
  the freeze is lifted.
- **Authority of the send key.** A send that names an in-flight snapshot as its parent
  confirms it (and pins it, if it is a final) before the space check: the send key can
  therefore do what the confirm key does, over the same record and the same trust
  boundary (the peer's tunnel address, sudo, the unprivileged account).
