# The handoff file: format, copies, reader, repairs, exit codes

Station H1 of
[the home switch program](../design/home-switch-program-structural-assessment-2026-12-07.md)
(4.3, 8.2, A.1, A.2, A.8, appendix B). Built in `internal/handoff/` and
`cmd/choir-handoff/`. **Nothing calls either yet** (G0a wires them): no
running system changed. Written 2026-12-07 from the design as it stood on origin/main
(9a72a7661 and b65de40ad). The model that is the oracle for every table row is lane `switch-h0`
(`internal/homeswitch/`, commit e95b65ea1, the amendment `+w1h` revision 4: authority goes to a subvolume born
read-only); this package uses its state, operation, record and step names, so a model trace can be replayed.

## What the file is

One file per host: which host is home, at which token, which state layout is
authoritative, and the names and objects an operation in progress journalled
before it made them (4.2). Every decision of the switch reads it and nothing
else; the gate's unit conditions (A.5) read it as the database's user, so it
is `0644 root:root` in a `0755 root:root` directory whatever the umask.

Body fields (`File`): `host`, `state`, `token`, `layout` (`dirs`, `subvol`, or
none for a host with no state), the objects (`s`, `final_id`, `f`, `r`, `w`,
`b`, `wb_path`, `wt_id`, `w_path`, `c3_pending`, `pg_run`, `home_closure`, `site_closure`, `cur0`, `prof0`,
`switched`, `activated`), window 1's (`aside_id`, `names`, `snapshots` as a
sequence, `keys` digests, `acknowledged_digest`) and `records` by kind.
Unknown fields are not read: a copy this build does not understand is not whole.

## One copy's bytes

```
{"format":1,"sequence":N,"body":{...},"sha256":"<hex>"}\n
```

The sequence number comes first and the checksum last, so a cut anywhere (head,
body, tail) leaves a copy that does not verify. The checksum is SHA-256 over
`format`, `sequence` and the body bytes exactly as written. Whole means: it
parses, the checksum matches, the format is 2, the body has no unknown field
and its invariants hold (below). Every prefix, every zero-filled tail, every
zero-filled head and every single flipped bit of a copy is not whole (tested);
the one exception is a flip that changes only the case of a key name, which
the reader treats as the same file.

Invariants of a body (`Validate`): the host is named; the state is one of the
twenty names of the model; layout `dirs` only in `home`, `moving`, `unmoving`;
`moving` and `unmoving` are layout `dirs`; `relaid` is `subvol`; `home` has a
layout; `c3_pending` only in `moving`, `unmoving` and `relaid`. Every field, the new ones
included (`b` the building subvolume's uuid, `wb_path` its path, `wt_id` the writable snapshot's id, `w`, `w_path`,
`c3_pending`), is in the body and so in the checksum; the dead `wgen` is gone (a generation is held by the run).

## The three copies, and the order of a write

- Two on the root file system, in the role directory: `handoff-1.json` and
  `handoff-2.json`.
- A third inside the state subvolume, `<state>/.choir-handoff.json`, once the
  move has made it (m9), and rewritten on every write after that while the
  state is mounted. It is never a decision input; only `restore-handoff` reads it, as repair material. Until W
  is recorded the state directory is B, the building subvolume: m9's claim and third copy are made in B and W,
  its read-only snapshot, inherits them (the copy then reads `moving`, which `restore-handoff` refuses).

A write (`Store.Write(lock, ...)`, which refuses unless the caller passes a host lock this process holds) takes the next sequence number
(the higher whole root copy's plus one; 1 when none is whole), then for root
copy 1, root copy 2, and the copy inside the state if it exists or the caller
makes it: write a temporary file, fsync it, rename it over the copy, fsync the
directory, read the copy back and compare the bytes. The copy inside the state
is last, so it is never ahead of the roots (the roots are the authority). The root with the lower sequence
number (a torn or absent one counts as none) is written first, so the two roots never stand more than one write
apart, whatever is cut. A read-back that differs, or any failure after the first rename, is exit 4. A
failure before it is exit 3. A leftover temporary file is ignored by the
reader and truncated by the next write.

### Deferred writes and `c3_pending` (the pending window)

A write with `WriteOpts.DeferState` writes the two root copies only, needs no state directory, binds nothing and
never reads or rewrites the third copy, and sets `c3_pending` in the same bytes. Used by every write from the freeze
to the commit inclusive (`set W`, m9w; `commit`, m12) and by `unmove-begin` (x0). While `c3_pending` is set no
other write is accepted (reason `c3-pending`, exit 63) but another deferred one, `settle` and `unmove-end` (x5, whose
write clears it); `claim-check` and `finish` refuse too, and the gate is false. `settle` (m12b) is the only write
that clears it after the commit: it writes the third copy into the state directory FIRST (the final bytes: next
sequence, `relaid`, pending clear, `S1` recorded; fsync), THEN the two roots (the lower first). It is idempotent and
resumable from `relaid` with pending whatever was done: a copy that already holds the final bytes is not written
again, so a rerun after the third copy, after the first root, or after both ends in the same three equal copies.
`Healthy` tolerates a third copy that is behind (or one ahead, after settle's first write) exactly while pending.

## The reader's rule (`Store.Read`)

Only the two root copies decide; the copy inside the state is never a decision input. Every caller (the gate,
`move-state`, `unmove`, `status`, the deploy's wrapper) reads through this one function.

| Root copies | Reading | Exit of `status` |
| --- | --- | --- |
| both whole, one sequence higher by exactly one | the higher (a write cut between its two renames; the commit point of m12 is the first rename) | 0 (10 with `--require-healthy`) |
| both whole, two or more apart | `split`: not readable, the owner's repair | 16 |
| one whole, the other torn or absent, the whole one reads a finished state (anything but `moving`, `unmoving`, `relaid`, and not pending) | the whole one, with the alert (F84) | 10 with `--require-healthy` |
| one whole, the other torn or absent, the whole one reads `moving`, `unmoving` or `relaid`, or is pending | `owner-repair`: not readable, every operation and both repairs refuse (63/64) | 17 |
| both whole, equal sequence, same content | either | 0 |
| neither whole, at least one present | `torn`: not readable | 12 |
| neither present | `absent`: not readable | 11 |
| both whole, equal sequence, different content | `conflict`: not readable. No writer here makes it | 13 |
| a whole copy names another host | `foreign`: not readable (F5, F7) | 14 |
| a copy of another format version | `unsupported`: not readable, it may be the newer file | 15 |

A copy inside the state is reported (whole, torn, absent, stale when its
sequence differs from the root's) and never taken. "Not readable" refuses every
operation but `status`, the two repairs (where their conditions say), and the
owner. `owner-repair` and `split` refuse the repairs as well (reason `owner-repair`, exit 64), except that
`restore-handoff` may finish its own interrupted write: a lone root that is the copy inside the state byte for byte
at one sequence number up.

`Reading.Gate()` is the predicate the host's gate calls (`choir-handoff gate`, or `status --gate`): true only when
the decision reading (above) says the layout is `subvol` and the state `relaid` or `home`, `c3_pending` is clear, and,
when both root copies are readable, neither carries `c3_pending`. So the gate stays false through a half-done `settle`
(one root settled, one pending) until its last rename. A lone root in a finished state (`home`) is still true: one
torn root and a reboot must not take home down (8.2); a lone `relaid` root is `owner-repair`, false. Everything else is false with a one-line reason; the gate script
parses nothing. `gate` takes no flag (`--gate`, `--json`, `--require-healthy` are usage errors, exit 2, as is
`status --gate` with `--json` or `--require-healthy`).
`unmove-begin` additionally needs both root copies whole in every case and a pre-commit state, so a root lost
after a cut commit can never lead to the delete of W.

### What each crash point reads as

| Crash | Reads as | Next |
| --- | --- | --- |
| before the freeze (m0 to m9) | `moving`, B recorded from m5, no pending | `unmove` |
| after `set W` | `moving`, pending | `unmove` |
| m12, before the first rename | `moving`, pending | `unmove` |
| m12, between the renames | the higher root: `relaid`, pending (roots one apart); gate false | `move-state` runs m12b |
| the same, then either root lost | `owner-repair`: every verb and repair refuses, `unmove` too; W is not deleted | the owner |
| m12b, after the third copy | `relaid`, pending; the third copy is one ahead | `settle` again |
| m12b, after the first root | the higher root: `relaid`, settled, roots one apart; gate still false (the other root is pending) | `settle` again (writes the second root); the gate turns true with its last rename |
| both roots lost while pending | before settle's first write the third copy reads `moving`: `restore-handoff` refuses it (owner's repair); after it, it reads `relaid` with W's identity and is accepted | |

A third copy that reads `moving` or `unmoving`, or carries `c3_pending`, is refused by `restore-handoff`.

`owner-repair` (63 and 64) is terminal for a caller: it is not retried, and nothing is deleted. The format number is 2
(fields were added and `wgen` removed): a build of the other version reads a copy as `unsupported` (15), never as torn,
and never rewrites it. **Never run mixed builds of this tool across a move.**

## What a copy on disk must be

`OSFS` never follows a symbolic link (`O_NOFOLLOW`), reads only a regular file
owned by root (or by the user running, for a scratch run) that neither group
nor others can write, and makes its temporary file new (a leftover or a link in
its place is removed, never written through). Anything else reads as a torn
copy. A torn copy that is renamed aside never overwrites an earlier aside file
(a numbered name is used), each rename is followed by a directory sync, and a
failure after the first reports a durable write. A copy inside the state of
another format is never rewritten. `Healthy` requires the copy inside the state
to have the root copy's sequence, content and host.

## The tables, as code

`AcceptRows` is appendix A.2 followed by A.8, one row per accepted
(state, operation, input record kind, layout); every other triple is refused.
`Accept` applies it (token rules `eq`, `ge`, `gt`; the stored final; the layout:
`seal`, `step-down` and `receive` are refused on `home(e)` of layout `dirs`).
`Edges` is the write table, one row per durable write by the model's step name
(`s0`, `s8`, `r0`, `r6`, `l0`, `l2`, `d0`, `d4`, `v0`, `v6`, `n0`, `n5`, `u0`,
`u2`, `k2w`, `k5`, `k10a`, `k10c`, `k14`, `i0`, `r0h`, `m0`, `m12`, `m17`, `x0`,
`x5`, and the same-state writes `s6b`, `v1b`, `v3b`, `d1a`, `d1c`, `k7a`, `k7c`,
`m4`, `m5` (H.B), `m8`, `m9w` (H.W, deferred), `m12d` (settle: pending cleared, H.S1), `m15`, `m18`; there is no `m11`: no handoff write lies between the old-tree comparison and the commit); `Advance` is the function that performs
one and refuses anything else: another state, another end, a token that falls or
jumps (`seal` s0 and `restore` r6 are +1; `receive` v0 takes the record's T, at
least t from `site`, above it from `declined`), a layout the row does not take,
an edit beyond the edge. `internal/handoff/testdata/model-rows.txt` is the
model's table dumped at e95b65ea1 (`relaid` has two `move-state` rows: `m12b` when `c3_pending` is set, `m13` when not); a test requires every model row to be a row
here and no row to be here that the model lacks (the one noop of A.2, `step-down`
in `site(T)`, aside), that every (state, operation, input) the model has no
row for is refused, that in every (state, layout) the set of accepted operations
is the model's, that every start step is a step of the model's own script, that
every write the model's scripts make to the file is an edge (but for the writes
to the left marker, the claim and the profile), and that 400 traces generated
from the model's rows, with a crash after every write, are accepted and end as
the model's rows say. The model refuses `move-state` in `moving(e)` (only `unmove`
is accepted before the commit, F69) and accepts `take` on `home(e)` of layout
`dirs` as a reprint; this table equals it.

## The host lock

`AcquireLock(path, wait)`: the file `/var/lib/go-choir/ci-gate-floor.lock`,
which is `${floor_file}.lock` of `scripts/node-b-ci-gate` (a test reads the
script and fails if they differ), opened for append, `flock` exclusive, with a
bounded wait (a poll of the non-blocking call). Go opens it close-on-exec, and a
test asserts the flag, that a killed (`SIGKILL`) holder's lock is free at once,
that a child of the killed holder (a process, or a shell's background job) does
not keep it, and that a descriptor deliberately handed to a child does (so the
test is not vacuous). `status` takes no lock: it asks `LockHeld` (a non-blocking
try that lets go) and prints `lock=held|free|unknown`.

## The two repairs

Both are accepted only with **no readable copy on the root file system for this
host**; a copy naming another host, two copies that conflict, and a copy of
another format are refused (never repaired over). A torn copy is renamed aside
first (`<name>.torn-<8 hex of its own hash>`, no clock). Each makes one durable
write (the root pair, and the copy inside the state if it exists) and no other
effect. The host facts they read come from `Facts`; **a reading that cannot be
made refuses** (4.5 item 12). `SystemFacts` reads them on Linux (the immutable
flag by `FS_IOC_GETFLAGS`, a btrfs subvolume by inode 256 on a btrfs file
system, the mount table from `/proc/self/mountinfo`); off Linux every such
reading is an error.

`init-home --epoch e` (A.8 i0) writes `home(e)`, layout `dirs`, when: `inplace`
(every tree a non-empty plain directory, not immutable, not a subvolume; every
single-file record a regular file without the immutable flag; each record name a
link to the directory its files live in; no set-aside directory), no subvolume at
`w_path`, nothing mounted at the state's place.

`restore-handoff` (A.8 r0h) rewrites the root pair from the copy inside the
state. It takes no free path: the copy is read from where W itself is mounted,
and it is refused unless the host says (`Facts.StateMount`: the file system's
own subvolume identity and the mount table, never a name) that the subvolume
mounted at the state's place is the subvolume at `w_path`, mounted read-write,
with its read-only flag off and not received (an older snapshot, a copy of W
and a received replica are refused). The copy must be whole, name this host,
be `relaid` or `home` of layout `subvol`, record W's uuid (`w` in `relaid`, `s`
in `home`), show no sequence lower than a torn root copy still shows in its
first bytes, and its claim (`<state>/.choir-home.json`) must read (this host,
the copy's token, `home`); the mount points exist (`points`) and no left marker
(`<role dir>/left.json`) exists. The roots are written at the copy's sequence
plus one. A copy left by a later `seal` (claim `quiesced`) is refused; a copy
reading `moving` or `unmoving`, or carrying `c3_pending`, is refused as the owner's repair (F84; the copy W inherits from B reads `moving` until m12b). The
Linux reading of the identity (`BTRFS_IOC_GET_SUBVOL_INFO`) has not been run
on a real btrfs; the lead runs it on a host.

| Refusal (reason code) | Exit | Repair |
| --- | --- | --- |
| `readable-copy-exists` | 30 | both |
| `foreign-host` | 31 | both |
| `copies-conflict` | 32 | both |
| `unsupported-version` | 33 | both |
| `not-inplace` | 34 | init-home |
| `state-subvolume-exists` | 35 | init-home |
| `state-place-mounted` | 36 | init-home |
| `fact-unknown` | 37 | both |
| `token` (epoch below 1) | 38 | init-home |
| `no-copy-in-state` | 40 | restore-handoff |
| `state-copy-refused` | 41 | restore-handoff |
| `in-progress-lost` | 42 | restore-handoff |
| `no-mount-points` | 43 | restore-handoff |
| `no-state-subvolume` | 44 | restore-handoff |
| `claim` | 45 | restore-handoff |
| `left-marker` | 46 | restore-handoff |
| `state-not-mounted` | 47 | restore-handoff |
| `state-mount-is-not-w` | 48 | restore-handoff |
| `state-read-only` (mount or flag read-only, or received) | 49 | restore-handoff |
| `state-identity` | 50 | restore-handoff |
| `stale-sequence` | 51 | restore-handoff |
| `no-lock` | 52 | both and every write verb |
| `stale-read` | 53 | every write |
| `no-readable-copy` | 54 | the verbs |
| `no-such-transition` | 55 | the verbs |
| `layout` | 56 | the verbs |
| `bad-value` | 57 | the verbs |
| `incomplete` | 58 | the verbs |
| `lock-descriptor` | 59 | every write verb |
| `not-accepted` | 60 | the verbs |
| `unreadable-copy` (a torn root copy whose bytes could not be read: a link, a loose mode, a directory, a foreign owner; it is not replaced, and nothing is changed) | 61 | both repairs |
| `no-state-dir` (a write that must rewrite the copy inside W and was not told where W is) | 62 | `set extra_snaps/pending/ack`, `finish`, `prune`, `settle` |
| `c3-pending` (a write that is not deferred while pending, or a reader that needs it clear) | 63 | the verbs |
| `owner-repair` (no decision reading: one root lost in `moving`/`unmoving`/`relaid`/pending, or roots two apart; `unmove` without both roots) | 64 | the verbs and both repairs |

## `choir-handoff`

```
choir-handoff status          --host H [--role-dir D] [--state-dir D] [--lock-file F] [--json] [--gate]
choir-handoff gate            --host H [--role-dir D]
choir-handoff init-home       --host H --epoch N --w-path P [--state-place P] [--role-dir D] [--lock-file F] [--lock-wait T]
choir-handoff restore-handoff --host H --w-path P [--state-place P] [--role-dir D] [--lock-file F] [--lock-wait T]
```

`--host` is the name the host module bakes into the command, never read from
the file. The repairs take the host lock for their whole run (default wait 30 s).
Exit codes: 0 done (status: healthy); 2 usage; 3 refused or failed before any
write, nothing changed; 4 failed after the first durable write; 6 the lock was not
taken in time; status 10 to 15 (16 roots two writes apart, 17 one root lost in an in-progress or pending state; `status --json` prints
`c3_pending`, `both_roots`, `gate` and `gate_reason`, and `B`, `wb_path`, `wt_id`); `gate` (also `status --gate`) prints one line `gate: true|false: <reason>`
and exits 0 only when the roots say the subvolume layout is authoritative and not pending, 20 when they read but say no, and
status's 11 to 17 when they cannot be read; and the repairs' refusals 30 to 52 as above. The
design says every refusal is "exit 3, nothing changed"; the repairs' refusals are
given their own numbers 30 to 52 so a caller can tell them apart, and any other
refusal stays 3.

## The places the tool reads (flags and variables)

The system facts (`init-home`'s `inplace`, `points`, the mount table; `restore-handoff`'s state mount) read these
places, each settable, each defaulting to exactly the production path, so a test points every one at a scratch tree
and reads nothing of the host's. A flag before the verb or after it, else the variable, else the default:

| Flag | Variable | Default |
| --- | --- | --- |
| `--host` | `CHOIR_HANDOFF_HOST` | none (required) |
| `--role-dir` (the copies, the left marker) | `CHOIR_HANDOFF_ROLE_DIR` | `/var/lib/choir-role` |
| `--lock-file` | `CHOIR_HANDOFF_LOCK_FILE` | `/var/lib/go-choir/ci-gate-floor.lock` |
| `--state-dir` (where W is mounted, for the third copy) | `CHOIR_HANDOFF_STATE_DIR` | none |
| `--go-choir` (the trees, single-file records and record names live under it) | `CHOIR_HANDOFF_GO_CHOIR` | `/var/lib/go-choir` |
| `--pgdata` (a tree) | `CHOIR_HANDOFF_PGDATA` | `/var/lib/postgresql/17` |
| `--state-place` (init-home, restore-handoff) | `CHOIR_HANDOFF_STATE_PLACE` | `/var/lib/choir-state` |
| `--w-path` (init-home, restore-handoff) | `CHOIR_HANDOFF_W_PATH` | none |
| `--mountinfo` | `CHOIR_HANDOFF_MOUNTINFO` | `/proc/self/mountinfo` |

Not settable, on purpose: `/proc/locks`, which the lock proof reads (the kernel's own table is the right one for a
lock on any file).

The lock proof (`--lock-held FD`) leaves the caller's descriptor alone: the library's `Lock` holds its own close-on-exec duplicate of the open file description, so closing it (or a refusal) never closes the caller's number, and the host lock is released when the caller's descriptor is closed too (at process exit).

## Uuids

One spelling inside the library: lowercase dashed 8-4-4-4-12, what `btrfs subvolume show` prints. The ioctl reader
produces it; `set S0`, `set B`, `set W` and `settle S1` accept 32 hex digits with or without the dashes in any case
and store it, and refuse anything else (`bad-value`, 57; nothing is stored); every comparison is on that form, so a
file on disk holding the 32-digit spelling reads as the same identity. A refusal names which identity was compared
(`B` in `moving` with W unrecorded, `S` in `home`, else `W`). `status --json` prints `roots`
(`go_choir`, `pgdata`, `state_place`, `mountinfo`): the places this run reads, so a caller can assert that tool and
program are on one tree.

The host's repair alert is driven by `status --require-healthy`, never by the gate: a lone root in a finished state
gates true, and must still alert. `status --json` `roots` also carries `w_path` and `role_dir`; a mutating verb or
repair prints one line on stderr naming every place that differs from its default (it refuses nothing). The
all-zero uuid is refused like any non-uuid, and one trailing newline is trimmed before a uuid is read. A settle from
a cut commit writes the root that is behind first, so no cut leaves a settled root beside one still `moving`, and the
gate (neither readable root pending) is false until settle's last rename (tested: `TestGateDuringSettleFromTheCutCommit`).

## When a repair refuses `unreadable-copy`

A root copy is torn and its bytes could not even be read, so the repair keeps nothing aside and replaces nothing.
The owner looks at the path the message names (`ls -ld`, `lstat`), removes or fixes it by hand, and runs the repair
again. What the three cases usually mean: **a symlink** is not something this program makes (a plant, or a tool that
moved the file): read where it points, then remove the link; **a loose mode** (group or other writable) is a copy
someone edited or restored with the wrong permissions: if its content is the file, `chmod 0644` it, else move it
aside; **a directory** is a name taken by something else (a stale mount point or a restore): move it away. Nothing is
changed until it is fixed: a refusal makes no write.

## `status` and the alert

`status` exits 0 for any readable file, including one with a copy torn, absent or stale: design F84 says one torn
copy changes nothing, and the state-move program reads `status --json` and refuses on any nonzero exit. The host's
alert unit (hourly, 8.2) runs `choir-handoff status --require-healthy`: exit 10 when the file is readable and a copy is torn,
absent or behind the other, so the alert fires while every operation goes on. 11 to 15 say why it is not readable.

## The state-move program's verbs

`scripts/home-state-move` (lane `state-move`, A.8) calls these. Each is a thin command over `Accept`, `Advance` and
`Write`; a verb refuses what the tables refuse and adds no edge. **Every write names the descriptor of the host lock
the caller holds: `--lock-held FD`** (a bare flag is a usage error). The command proves it: the descriptor is the lock
file (device and inode), a fresh open of the file cannot take the lock, and taking it again on the descriptor
succeeds (so the holder is that open file description). A write is derived from the reading made under the lock and
`Write` refuses it (exit 53) unless it equals what `Write` itself reads (sequence, state, token), so a caller cannot
build a write from one read and submit it against another. Host, role directory, lock file and state directory come
from `--host`, `--role-dir`, `--lock-file`, `--state-dir` before the verb or from `CHOIR_HANDOFF_HOST`, `_ROLE_DIR`,
`_LOCK_FILE`, `_STATE_DIR`. With a state directory named, every write rewrites the copy inside it, and refuses
unless that directory is the root of the subvolume the file records (`w`, or `s` once home).

| Verb | Row of A.8 and the write | Accepted in | Refuses (reason, exit) |
| --- | --- | --- | --- |
| `status --json` | none (reads, no lock, never waits) | any | exit 0 when readable (one torn copy changes nothing, F84); 10 with `--require-healthy` and a copy torn, absent or stale; 11 to 15 not readable |
| `move-begin FILE` | m0, `home(e)` dirs becomes `moving(e)` with `aside_id`, `names`, `s0_id` `s1_id` `s2_id` (S1's name is fixed here), `w_path`, `wb_path`, `wt_id`, `pg_run` (`wb_path` differs from `w_path`, `wt_id` from the snapshot ids) | home(e) of layout dirs | not accepted (60), layout (56), a name, id or path missing, repeated or with a newline (57), no file (54) |
| `set S0 JSON`, `B`, `keys`, `W` | m4, m5 (B), m8, m9w (W, after the freeze, deferred: roots only, sets `c3_pending`): same-state writes in `moving(e)`; each recorded once (the same value again is done). `S1` is not a field: `settle` records it | moving | no such write (55: `m1` too), a value of the wrong type or a second, different value (57) |
| `set extra_snaps`, `pending`, `ack` | m15's writes in `relaid(e)`: new snapshot ids (append only) before the snapshot, the digest (never over a different unacknowledged one), its acknowledgement | relaid | `ack` that is not the pending digest, `pending` cleared before it is acknowledged (57) |
| `commit` | m12, `moving(e)` becomes `relaid(e)`, layout subvol; deferred: roots only, `c3_pending` set; the first root's rename is the commit | moving, with S0, B, W and keys recorded | incomplete (58), no such write (55) |
| `settle S1` | m12b's write (m12c and m12d of the model): with W mounted read-write at `--state-dir`, the third copy first, then the roots with pending cleared and `S1` recorded; idempotent | relaid (pending, or settled with the same S1) | no `--state-dir` (62), dir not W (50), another S1 (57), not relaid (60) |
| `finish` | m17, `relaid(e)` becomes `home(e)` subvol, `S := W`, keeps `aside_id` and every snapshot id, drops the rest | relaid with m15 begun (`extra_snaps` not empty) and no digest pending | incomplete (58: pending), 55 |
| `prune` | m18, `home(e)` subvol keeps only the last snapshot id; with one left it is done and writes nothing | home of layout subvol | 55 |
| `unmove-begin` | x0, `moving(e)` becomes `unmoving(e)`, deferred (roots only, sets `c3_pending`); in `unmoving(e)` it is x1's rerun and writes nothing. Needs both root copies whole in every case | moving, unmoving | home dirs (x6 writes nothing: 56), after the commit (60), a root lost (64) |
| `unmove-end` | x5, `unmoving(e)` becomes `home(e)` dirs, every name dropped, `c3_pending` cleared | unmoving | 55 |
| `claim DIR` | m9's claim (DIR is B while W is unrecorded, W after) (an unreadable claim file already there is refused, never replaced) `(me, e, home)` in DIR, written by temporary file, fsync, rename, read back | moving, DIR the root of W | DIR not W (50), another claim already there (45) |
| `third-copy DIR` | m9's third copy: the file as it stands, at its sequence, in DIR | moving, relaid, home subvol, DIR the root of W holding the claim | DIR not W (50), unsupported format there (33) |
| `claim-check DIR` | m14's read (no lock) | relaid, home subvol, DIR the root of W | claim differs (45), left marker (46), DIR not W (50) |

Where the program and the design differ, the design and the model win. The program `scripts/home-state-move` at
06264786d (lane `state-move`) disagrees in these places and has to change (or the owner decide):

1. It calls `"$HANDOFF" --lock-held "$@" 9>&- 8>&-`: a bare flag, with descriptors 9 and 8 closed. The library
   cannot prove a held lock from that. It must pass `--lock-held 9` and leave 9 open for the call.
2. It passes no `--host`, `--role-dir` or `--lock-file`: set `CHOIR_HANDOFF_HOST` and the others in the wrapper
   that the host module bakes (4.3: the host knows its own name from the command, not the file).
3. `set m1 JSON`: A.8 m1 has no durable write, the model's m1 is not a write, and the design deletes "every
   remembered proof". The verb is refused (exit 55). The program's m14 "identifier as m1's" must keep m1's facts
   elsewhere, or the owner adds a write to the tables and the model.
4. `status` is read with `|| refuse3`: it treats every nonzero exit as unreadable. The library exits 0 for any
   readable file (design F84: one torn copy changes nothing) and 10 only with `--require-healthy`.
5. The copy inside the state is rewritten by the writes of m15, m17 and m18 (and `settle` writes it first) and those
   verbs refuse (62, or 40 when the copy was never made) unless a state directory is named (`--state-dir` or
   `CHOIR_HANDOFF_STATE_DIR`, the private mount of W). The writes from the freeze to the commit and `unmove-begin`
   are deferred and need none; `unmove-end` does not either (after a reboot nothing is mounted).
6. `commit` is refused until the file names S0, B, W and the key digests; `finish` is refused while a digest is
   pending and while `c3_pending` is set (run `settle` first).
7. The program's `claim DIR` and `third-copy DIR` run after `set B` (m5, before m9): DIR must be the root of B (W
   once `set W` has recorded it), by the file system's own uuid, or they are refused (the library never trusts a path).
8. The design's row "`relaid(e)`, `move-state`, input `acknowledged`" has no record kind; it is `set pending` and
   `set ack`, as the program has it.

## What the design does not fix (the readings taken)

- **Paths.** The role directory is `/var/lib/choir-role` (the fence's
  `HSG_ROLE_DIR` default, `scripts/choir-state-gate`); the copies are
  `handoff-1.json`, `handoff-2.json` and `.choir-handoff.json`. `w_path`, the
  state's place and the record names' places are flags or fields, not guessed;
  the default tree table is `scripts/home-state-move`'s, and the default
  record-name places (`gateway-files`, `vm-state/vmctl-records`) and the
  set-aside pattern are assumptions to be set by G0a.
- **Copy order.** The design says "one after the other" and gives no order.
  Root 1, root 2, then the copy inside the state.
- **Equal sequence, different content.** Not covered by the design's reader rule
  ("takes the higher number"). Read as not readable (`conflict`).
- **Layout of a host with no state.** A.8 says `seal` and `receive` "gain
  `H.layout = subvol` on a host that has a state". A fresh site has no layout; `k14`
  (take's last write) sets `subvol`.
- **`init-home` and a claim.** The design says nothing of a claim at `init-home`;
  it is not read.
