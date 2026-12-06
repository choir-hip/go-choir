# The planned switch of home: a cold procedure on shipped snapshots (revision 4)

Standing: undecided | kind: wanted | settled-by: review of this revision, then
the rehearsals of section 9 and the first real switch | note: one agent's
reading of origin/main 2dc3a1ec0 (it contains the home-role change 31b0b16ee)
and of the lane tree `state-ship`, on 2026-12-06. Nothing was run on a host.
Node A's private configuration was not read.

Nothing here is built unless a line says so and names the file.

## Changes in revision 4

1. **A structural assessment opens the document.** Four invariants follow
   from it (I1-I4, section 2). Section 6 checks every step and every exit
   against them in one table.
2. **Write order (I1).**
   - A copy leaves service by its fence written first.
   - A copy enters service by its claim written last.
   - W9 is reordered: `adopt-home`, then the service pointer sync, then a
     check that each binary comes from the new system, then the restarts,
     then claim `home`, then vmctl (seat 2 MUST 2).
   - W6 writes the left marker before setting read-only.
   - The abort writes Node A's left marker before deleting Node A's copy.
3. **Resume from facts (I2).** The program's next action is a function of
   the hosts' facts, written as a table that includes the half-done
   boundaries (section 5). Unreachable combinations: refuse and print.
   - Correction: right after W7 the new `@state` is not missing its claim. It
     carries Node B's claim, `{node-b, e, quiesced}`, because the claim lives
     inside the snapshot (seat 2 MUST 7).
4. **One exit per region (I3).**
   - **The point of no return is now one write**: Node A's boot profile
     pointing at the new home system (W8).
   - **Before it: one abort to Node B.** `unfence-old` is folded into this
     abort.
   - **After it: fix forward only.**
   - **`discard-new` is deleted** (seat 2 MUST 1 and 3).
   - **Node A unreachable after the point of no return**: the platform stays
     down until Node A is reachable. This is the owner's default under D8
     (MUST 6).
5. **The freeze is a lock (I4)**: a freeze file on each host. Every program
   that could change a host's system or ship state refuses while it exists:
   the deploy gate, the follow command and the shipping timers. Re-enabling a
   workflow cannot undo it.
   - After both activations, old main's CI has no channel left on either
     host: the deploy user exists only on a home, the follow user only on a
     site (MUST 4).
   - A refused push, because main moved, has its own written branch (MUST 5).
6. **The fence lands tested as the exact unit**: run as a transient unit
   with PostgreSQL's user and sandboxing. It also gains
   `RequiresMountsFor`, and file modes the PostgreSQL user can read
   (SHOULD 1).
7. **Shipping refuses during the freeze, and `S_final` is pinned on both
   hosts.** The pins are taken when `S_final` is created on Node B and when
   it is received on Node A. This replaces revision 3's runtime mask, which
   a reboot cleared (SHOULD 2).
8. **A required real-closure rehearsal (R6).** Node A's real home system, in
   its VM form, is given a copy-on-write copy of a real snapshot. The VM
   boots the site generation, switches to the home system, and runs W8 and
   W9, including a power cut and the dirty `adopt-home` (SHOULD 3 and 5). It
   runs on Node A, not the Mac.
9. **The no-op deploy is proved before CI is re-enabled**: both hosts build
   S from main after the push and get the activated paths (SHOULD 4).
10. **Cut**:
    - B7: crash boots are accepted.
    - The optional staging certificate test.
    - The GitHub Actions option for the two-VM test, which now runs on
      Node B only.
    - B5a and B5b, merged into one B5.
    - B9, folded into B6 as the program's own test.
11. **The build list**: 7 open stations plus the switch commit (section 10).
12. Review of revision 3: section 13.

## Structural assessment

| Round | What the defects were about | Example |
| --- | --- | --- |
| 1 | **Scope**: things the design left out | no abort that could run; a reverse full send that cannot fit; a forwarder nobody needed; Node A's configuration out of view |
| 2 | **The mechanism for the role**: rules for reading state that every boot and every landing had to get right | the probe's mis-resolution; shadow-then-flip on the live home; the site-id file; unfenced activation |
| 3 | **Order of writes, and the exits**: what is on disk between two writes, and which way out is still open | a fence written after the units stop; the claim `home` before the binaries are in place; resume keyed on step numbers; an exit that skipped a reservation; a freeze that could be undone |

Round 2's class was removed by changing the frame. Round 3's class is not
about any one mechanism. It is about not stating, for each write, what a
crash immediately before or after it leaves, and not deriving the next
action from that state. **The rule that would have prevented it**: every
step is a durable write placed by a stated invariant, and the program's next
action is computed from durable facts alone. Then each half-done state is
one row of a table, not a scenario a reviewer has to find. Revision 4 states
the invariants (section 2) and the facts (section 3), and gives the
function's table (section 5) and the check of every step against every
invariant (section 6).

## 1. The frame (unchanged from revision 3)

**The role is a commit.**
- `nix/home.nix` names the home site, and both hosts set `choirSite.isHome`
  from it.
- A host carries only its role's units, as today (`nix/choir-home.nix:674`).
- The switch commit S flips that one line and swaps the hosts in the two
  `ci.yml` steps. It is reviewed on a branch, and its two systems (`S_A`
  home, `S_B` site) are built on their hosts and GC-rooted ahead of time.
- In the window each host runs `switch-to-configuration switch` to its built
  system. S is pushed fast-forward afterwards, so the next deploy builds
  those same systems.
- One small fence guards PostgreSQL and home's vmctl. Seat 2 agreed with the
  frame and with its deletions.

The reasons and the costs are as revision 3 gave them:
- **The reasons**: it deletes the role machinery; it matches the code as it
  is (`nix/choir-site-seam.nix:378-383`); the next deploy is S itself; the
  review is of a diff.
- **The costs**: the switch is not a command for any day; a return switch is
  another commit and another window; Node A's first activation of its home
  system happens in the window, which R6 now rehearses; main is frozen from
  the final build to the push.

## 2. Invariants

- **I1 Fence before act; claim last.**
  - A step that takes a copy out of service first writes the fact that
    fences it. Fsync, rename and read back come before anything else is
    stopped or changed.
  - A step that puts a copy into service writes its claim last: everything
    the claim's phase permits must already be in place.
- **I2 Resume from facts.** The next action is a pure function of the
  durable facts in section 3, never of a step number or a receipt.
  - A rename is atomic, so a half-done write shows its old value.
  - Read-only checks are always re-run on resume; only writes are skipped,
    and only when their fact shows them done.
  - An unreachable combination: refuse and print.
- **I3 One exit per region.**
  - Before the point of no return: abort to Node B. Node B's copy is
    unchanged from `S_final` apart from its claim and fence.
  - After the point of no return: fix forward only.
  - The point of no return is one atomic write.
- **I4 Nothing outside the procedure changes a host's system or ships state
  during the freeze.** The lock is on the hosts, not on GitHub.

## 3. Facts, the fence and the freeze

### 3.1 The facts the program reads

| Fact | Where | Values in a switch from epoch e |
| --- | --- | --- |
| `cB` | Node B's claim `<STATE>/.choir-home.json` `{site_id, epoch, phase}` | `node-b e home` → `node-b e quiesced`; after an abort `node-b e+2 home` |
| `lB`, `roB` | Node B's left marker `/var/lib/choir-role/left.json` `{epoch, snapshot}`; whether Node B's `@state` is read-only | none / `e`; rw / ro |
| `heads` | `/var/lib/choir-role/heads.json` on Node B: each computer's head and Node B's boot id when they were read | written at W2 |
| `S_final` | the newest snapshot received on Node A, with its pin on both hosts | valid only if taken after `heads` and after Node B's last boot |
| `@stateA`, `cA` | Node A's `@state` (exists or not; its parent uuid), and the claim inside it | absent; present with Node B's claim (copied by the snapshot); `node-a e+1 promoting`; `node-a e+1 home` |
| `lA` | Node A's left marker | none / `e+1` (abort only) |
| `bootA`, `curA`; `bootB`, `curB` | each host's boot profile (`/nix/var/nix/profiles/system`) and its running system (`/run/current-system`) | `G_A0`/`S_A`; `G_B0`/`S_B` |
| `sites` | who holds home in the database that is running | `node-b` / `node-a` (with `node-b` the former home) |
| `bins` | whether each home unit's binary on Node A resolves into `S_A` | derived |
| `freeze` | `/var/lib/choir-role/freeze` on each host; main's head; the workflow's state | present from T-3 h until after the push |

Every write: write a temporary file, fsync it, rename, fsync the directory,
read it back. **Modes**: the claim `0644 root:root`; `<STATE>` traversable
by the PostgreSQL user (at least `0711`, set by B2); `/var/lib/choir-role`
`0755`, its files `0644`. Nothing in them is secret. **Epochs**: a new epoch
is one above the highest epoch in any claim or marker on either host.

### 3.2 The fence (B2b)

`choir-state-fence` runs as `ExecCondition=` on `postgresql.service`, and on
vmctl when `VMCTL_ROLE=home`. Both units gain `RequiresMountsFor=<STATE>`.
It admits only if all of these hold:
- `<STATE>` is a read-write mountpoint.
- The claim parses and names this host.
- The phase is `home` or `promoting` for PostgreSQL, and `home` for vmctl.
- No left marker is at the claim's epoch or above.

Anything else exits 1, and systemd records "condition failed": the unit
does not run, and the run is not counted as a failure.

- **Ordering**: `ExecCondition` runs before `ExecStartPre` and the NixOS
  module's pre-start script, so the module's first-time `initdb` is behind
  the fence too. `postgresql-setup` and `go-choir-postgresql-roles` run
  after PostgreSQL (`nix/postgresql.nix:48`) and issue SQL only; with
  PostgreSQL skipped they fail to connect and write nothing.
- **The site id when Node B's `siteId` is null**: the fence takes vmctl's
  default, `node-b` (`internal/vmctl/placement_gate.go:33,149-153`), so B2b
  does not wait for B3.
- **What the fence does not cover**: other home units also write under the
  state, such as the gateway's token files and the file store. The fence
  guards only the two writers whose start on an abandoned copy makes it
  diverge: the database, and the placement authority. The other writers are
  handled by order, not by the fence: they are stopped at W2; a reboot of
  Node B before W6 forces a new final pass (row 5 of section 5); and Node B
  is read-only from W6.
- **First landing, tested as the exact unit.**
  1. On Node B, run the fence as a transient unit carrying PostgreSQL's own
     properties: `systemd-run --wait --pipe -p User=postgres` plus each
     sandboxing property read from `systemctl show postgresql`
     (`ProtectSystem`, `ProtectHome`, `ReadWritePaths`, `PrivateTmp` and
     the rest), with `-p RequiresMountsFor=<STATE>`. It must exit 0.
  2. Run it the same way against a claim copied with a wrong phase. It must
     exit 1.
  3. Land it as one commit after B2's move.
  4. If it still refuses on the live home, PostgreSQL stays stopped after
     that deploy and the deploy's health guards fail. Rollback: revert.

### 3.3 The freeze (I4)

- **The lock**: the freeze file on each host, written by the lead at T-3 h.
  Three programs refuse while it exists:
  - Node B's deploy gate (`scripts/node-b-ci-gate`).
  - The follow command. It is in Node A's private configuration today; B3
    moves it into `nix/choir-host.nix`, and it must be in `G_A0` before the
    window (P7).
  - Both shipping timers (B1). The switch's own pull passes an explicit
    override.
- **Second layer**: `gh workflow disable ci.yml`. `ci.yml` is the only
  workflow that holds the deploy keys.
- **After both activations, old main's CI has no channel at all.**
  - The deploy user and gate exist only when `isHome`, so `S_B` has none.
  - The follow user and command exist only when not `isHome`, so `S_A` has
    none.
  - How NixOS removes them: activation's user update deletes a user that an
    earlier generation declared and the new one does not, even with
    `users.mutableUsers` true. Keys declared through
    `users.users.<name>.openssh.authorizedKeys` live under
    `/etc/ssh/authorized_keys.d/`, which activation regenerates from the
    store.
  - Not verified on these hosts. R6 checks it in the VM, and W6b and W8
    check it on the hosts: `getent passwd` is empty for the removed user and
    no key file remains. A key in a home directory is not store-managed. If
    one exists, the forced command still fails, because the program it names
    is no longer in the new system.
- **Checks**: the switch program reads main's head, the freeze files and the
  workflow state before W6 and before W8. A difference before W8 aborts.

## 4. The procedure

### 4.1 Before the window

| When | Act | Check |
| --- | --- | --- |
| days | B1, B2, B2b, B3, B5, B6 landed; R0-R6 passed; keys and certificates copied; S on branch `switch/node-a-home`, reviewed by two seats; `S_A` and `S_B` built and GC-rooted; `dry-activate` of each read | P1-P15 |
| T-24 h | the owner lowers the two names' TTL to 60 s | two public resolvers |
| T-3 h | no CI run in progress or queued; freeze files on both hosts; workflow disabled; main's head recorded; S rebased onto it and rebuilt on both hosts; the toplevels recorded | read back |
| T-2 h | on Node A, S's frontend bundle installed at `/var/www/go-choir/frontend-current` (as `.github/scripts/node-b-ci-deploy:362-391` does) | `index.html` present |
| T-60 min | `home-switch preflight` | P1-P15 |
| T-5 min | warm-up pass (with the override) | complete |

### 4.2 Preconditions

| # | Precondition |
| --- | --- |
| P1 | `@state` is one btrfs subvolume at `<STATE>` with no nested subvolume |
| P2 | every file in `<STATE>` owned by uid/gid 0 or 71; `postgres` is 71 on both; the modes of 3.1 |
| P3 | each host's GC root is its recorded toplevel; the PostgreSQL package path is identical in both closures; the selecting facts of both systems at S, read with `nix eval`, print the expected table; the diff of `ci.yml`'s two steps was read |
| P4 | shipping current; 95th percentile of a day's passes under 2 min |
| P5 | the replica's rehearsal passed on a snapshot under 6 h old |
| P6 | key manifest equal; every path `S_A`'s activation would generate (R6's list) present on Node A |
| P7 | freeze files present on both; workflow disabled; main's head as recorded; `G_A0` carries B3's follow command |
| P8 | no placement moving, recovering or stuck (`internal/placement/store.go:656-670`) |
| P9 | Node B holds no placement |
| P10 | Node A's memory: `MemAvailable` minus the day's peak of home's units ≥ 6 GiB |
| P11 | the byte model (8.2) |
| P12 | both names' certificates in Node A's Caddy storage, ≥ 35 days left |
| P13 | R0 passed (reverse incremental) |
| P14 | outside 02:25-03:05, 04:30 and 12:00-13:00 UTC |
| P15 | no `@state` on Node A; no left marker on Node B at the current epoch |

### 4.3 The window

The point of no return is W8's first write.

| Step | Time (min:s) | Writes, in order | Check |
| --- | --- | --- | --- |
| W1 stop computers | 0:00-2:00 | home's vmctl stops every computer for a planned restart and leaves it down (B5; the planned stop at `internal/vmctl/host_ops.go:668-740`); D3's busy policy | each reports stopped |
| W2 take Node B out of service | 2:00-3:00 | **claim → `quiesced` e first**; stop every home unit except PostgreSQL; check Node A has no Firecracker process and no tap for any VM id; `CHECKPOINT`, then read the heads in one read-only transaction; write `heads` with Node B's boot id; stop PostgreSQL | no home unit active; `fuser -m <STATE>` empty |
| W3 final pass | 3:00-6:00 | `stateship pull` with the override; `S_final` pinned at the source on creation and at the replica on receipt | received read-only with the announced identifier |
| W4 verify | 6:00-6:30 | none: the claim in `S_final` is `node-b e quiesced`; `pg_controldata` says "shut down"; system identifier equal | all |
| W5 scratch `adopt-home` | 6:30-8:00 | only on a scratch snapshot, in a mount namespace with `/` read-only (tmpfs on `/run/postgresql` and `/tmp`) and a loopback-only network namespace: PostgreSQL started, `vmctl adopt-home node-b node-a`, heads compared, stopped, scratch deleted | "done"; heads equal (`cmd/vmctl/adopt_home.go:35-63` touches only its DSN) |
| W6 fence Node B | 8:00-8:30 | **left marker e, `S_final` first**; `ro true`; unmount; read back | the fence run as in 3.2 says "refuse" |
| W6b Node B to site | 8:30-10:00, in parallel | profile → `S_B`; `switch-to-configuration switch` | no home unit; no listener on 443; `getent passwd choir-deploy` empty |
| W7 make Node A's copy | 8:30-9:00 | `btrfs subvolume snapshot <replica>/complete/S_final <top>/@state` (it carries Node B's claim); check the parent uuid; **claim → `node-a e+1 promoting` last** | claim read back |
| W8 point of no return | 9:00-11:00 | re-check P7; **profile → `S_A`** (the point of no return, one symlink rename); `switch-to-configuration switch`. `@state` is mounted; the fence admits PostgreSQL and skips vmctl | PostgreSQL up; system identifier; `getent passwd choir-follow` empty |
| W9 put Node A into service | 11:00-12:00 | `vmctl adopt-home node-b node-a`; `scripts/node-b-sync-service-pointers auth gateway maild corpusd proxy vmctl checkpointd`; check each unit's binary resolves into `S_A`; restart the home units except vmctl; heads compared; **claim → `home` e+1 last**; start vmctl, whose first start on a former site reserves boot numbers above the site's state file and clears stale relayed rows before it serves (B5) | `sites` names `node-a` home; vmctl `placements ready: site=node-a (home)` (`internal/vmctl/placement_gate.go:488`); `/health` |
| W10 DNS | 12:00-14:00 | the owner changes the A (and AAAA) records | TLS to Node A with each name: 200; two resolvers return Node A |
| W11 computers | 12:00-15:00 | drill computer first, then the other five | each ready; an append; a model call |
| W12 settle | 15:00-16:00 | none beyond the seeds: `stateship seed-source S_final` on Node A and `seed-replica S_final` on Node B (pins kept) | session valid; heads advance |

**Budget**: 16:00 against the owner's 20 minutes; margin 4:00.
- **Public names down**: about 11 minutes, plus each client's DNS cache. A
  client with a stale record gets connection refused from Node B; its own
  retries do not help, and a request in flight at W2 is lost.
- **Computers down**: 10 to 15 minutes. A boot whose marker is past 15
  minutes is a crash boot: open work is closed "interrupted by a restart",
  and nothing durable is lost (`internal/agentcore/planned_restart.go:28`).
  B7 is cut.
- **Activation**: W8 is budgeted at 2 minutes; R6 measures it.

### 4.4 After the window

1. Push S fast-forward.
2. On each host, build S from main. The result must be that host's activated
   path: the no-op deploy, proved before CI runs.
3. Delete the freeze files; enable the workflow; dispatch it on main.
4. Confirm `readlink /run/current-system` did not change on either host.

**If the push is refused, because main moved.**
- CI stays disabled and the freeze files stay.
- Main moving during a freeze means someone landed anyway. Read their
  commits.
- Rebase S onto the new main as S'. Build `S'_A` and `S'_B` on their hosts
  and activate each, as a deploy would: on Node A, the pointer sync and the
  restarts.
- Push S' fast-forward, then take steps 2 to 4.
- **CI is never enabled while main lacks S.** Even if it were, old main's
  jobs would find no deploy channel on Node B and no follow channel on Node A
  (3.3).

## 5. The resume function (I2)

`home-switch resume` reads the facts of 3.1 from both hosts and acts on the
first matching row. "Done" in a row means its write's fact is present.

| # | Facts | Region | Next action |
| --- | --- | --- | --- |
| 1 | `cB = e home`, `lB` none, no `@stateA`, `bootA = G_A0` | before W2 | W1 (idempotent: stopping a stopped computer is a no-op), then W2 |
| 2 | `cB = e quiesced`, `heads` absent | W2 cut before the heads | abort, B side (rows 13-14) |
| 3 | `cB = e quiesced`, `heads` present, a home unit active on Node B (Node B rebooted) | W2 to W5 | stop home's units again, then row 4 |
| 4 | `cB = e quiesced`, `lB` none, no valid `S_final` (none, or taken before the boot id in `heads` or before Node B's last boot) | W3 | W3 |
| 5 | `cB = e quiesced`, `lB` none, `S_final` valid | W4 to W6 | W4, W5 (re-run), then W6 |
| 6 | `lB = e`, `roB` rw, or still mounted | W6 cut | finish W6: `ro true`, unmount |
| 7 | `lB = e`, `roB` ro, `curB = G_B0` | W6b | W6b (in parallel with what follows) |
| 8 | `lB = e`, no `@stateA` | W7 | W7 |
| 9 | `@stateA` with Node B's claim (`node-b e quiesced`) | W7 cut before its claim | parent uuid is `S_final`'s? then write `cA = node-a e+1 promoting`; otherwise delete `@stateA` and go to row 8 |
| 10 | `cA = node-a e+1 promoting`, `bootA = G_A0` | before the point of no return | re-check P7; W8 |
| 11 | `bootA = S_A`, `curA ≠ S_A` | W8 cut between profile and switch | `switch-to-configuration switch` of `S_A` |
| 12a | `cA = promoting`, `curA = S_A`, PostgreSQL not running | W8 after a power cut | start PostgreSQL (the fence admits); wait out its crash recovery |
| 12b | `cA = promoting`, `sites = node-b` | W9 | `adopt-home` (idempotent for the same pair, `internal/placement/store.go:631-641`) |
| 12c | `cA = promoting`, `sites = node-a` | W9 after `adopt-home` | pointer sync, binaries check, restart except vmctl, heads compared, then `cA = home` |
| 12d | `cA = home`, vmctl not active | W9 cut before vmctl | start vmctl (B5's first-start rule) |
| 12e | `cA = home`, vmctl active | W10 to W12 | W10 is the owner's; W11 starts the computers not yet started, read from the placements; W12's seeds are idempotent |
| 13 | **abort, Node A side**: `bootA = G_A0` and the abort chosen, or `lA = e+1` | before the point of no return | **`lA = e+1` first**, then delete `@stateA` if present |
| 14 | **abort, Node B side**: `lA = e+1` or no `@stateA`, `cB = e quiesced` | before the point of no return | if `curB = S_B`: profile → `G_B0` and switch; `ro false`; **`cB = node-b e+2 home` last**; start home. Home restarts the computers in place on Node A |
| 15 | `cB = e+2 home` | abort done | start home (idempotent); then fix the cause before another attempt |
| ✗ | `cA = home` and `sites = node-b`; `@stateA` with a `node-a` claim and `lB` none; `cB = home` and `lB` at its epoch; `bootA = S_A` with `cA` absent or naming `node-b`; `lA = e+1` with `bootA = S_A`; any epoch outside e..e+2 | unreachable | **refuse and print the facts** |

**When Node A cannot be reached.**
- **Before W7** (Node A holds no `@state`, and the program has written
  nothing on Node A beyond its replica directory): rows 13 and 14 run on
  Node B alone. The operator's own log of the run is the record that W7 was
  not issued. That log is the one input that is not a host fact, and the
  program prints that it is relying on it.
- **From W7 on**: the program waits for Node A. It cannot read `bootA`
  without Node A, and `bootA` is what says whether the point of no return
  was passed.

## 6. Invariant check, every step and every exit

| Step or exit | I1: fence before act, claim last | I2: the fact that shows it done | I3: region and exit | I4: freeze holds |
| --- | --- | --- | --- | --- |
| Freeze (T-3 h) | n/a | freeze files; workflow state | before | sets it |
| W1 stop computers | n/a: B stays home; a stopped computer is restarted by home in an abort | each placement's VM down (kernel view) | abort: home restarts them | yes |
| W2 | **`cB quiesced` before any unit stops** | `cB`, `heads` with boot id | abort (rows 2, 13-14) | yes |
| W3 | n/a (reads Node B, writes only Node A's replica); pins | valid `S_final` | abort | timers refuse; the override is explicit |
| W4, W5 | read-only for every real path (W5 in namespaces) | always re-run | abort | yes |
| W6 | **`lB` before `ro` and unmount** | `lB`, `roB` | abort | yes |
| W6b | after `lB` and `ro` | `curB` | abort (row 14 rolls back) | the deploy user is gone with `S_B` |
| W7 | **the claim last**, after the snapshot and parent check | `@stateA`, `cA` | abort | yes |
| W8 | the profile write after the claim `promoting` is in place | `bootA`, `curA` | **point of no return** | P7 re-checked first; the follow user is gone with `S_A` |
| W9 | **`cA home` after `adopt-home`, the pointers, the binaries check and the restarts**; vmctl after the claim | `sites`, `bins`, `cA` | fix forward | yes |
| W10, W11 | n/a | DNS by resolvers; placement epochs | fix forward | yes |
| W12 | n/a | seed records | fix forward | timers stay off until the freeze is lifted |
| Push, unfreeze | the freeze lifted only after the no-op build is proved | main's head; toplevels | after | lifted last |
| Refused push | n/a | main's head | after | stays until S' is pushed |
| Abort, Node A side | **`lA` before deleting `@stateA`** | `lA`, `@stateA` | before only (`bootA = G_A0`) | yes |
| Abort, Node B side | rollback, `ro false`, then **`cB e+2 home` last** | `curB`, `roB`, `cB` | before only | yes; unfreeze after the cause is fixed |
| Node A unreachable after W8 | n/a | `bootA` unknown | fix forward: **the platform stays down until Node A is reachable** (D8) | yes |

## 7. Exits (I3)

- **Before the point of no return: abort to Node B** (rows 13-15). Node B's
  copy is `S_final` unchanged apart from its claim and its fence, so nothing
  is lost. The computers restart in place under Node B's home.
  - The cost: the time spent, plus a rollback of Node B's system if W6b ran.
  - The two-VM test (B6) forces every cell.
- **After it: fix forward only.**
  - A fault in `S_A` is fixed by a new commit on the branch, built on Node A
    and activated there. CI stays frozen.
  - **Re-promote**: before W10, if a crash damaged Node A's `@state`, delete
    it, snapshot `S_final` again and write the claim last. `S_final` is
    pinned and read-only, and no client was directed to Node A before DNS
    moved.
- **Node A unreachable after the point of no return: the platform stays
  down until Node A is reachable or repaired.**
  - This is the owner's default under D8. The computers live on Node A, so
    bringing Node B back would restore only the front door, and would lose
    Node A's writes since W8.
  - Promoting Node B without Node A is the unplanned case. It needs the
    manual fence of D9 and is not an exit of this procedure.
- **Deleted**: `discard-new`, and the separate `unfence-old`.

## 8. Parts, space, module, certificates

### 8.1 What happens to the parts

As revision 3, with these changes:
- **Computers**: nothing can start one between W2 and W9. A site starts
  nothing without home's signed instruction (`internal/vmctl/site_mode.go:26-31`),
  and its startup step starts nothing and kills nothing
  (`internal/vmctl/host_ops.go:1037-1044`). No home runs anywhere in that
  span.
  - Planned-restart markers live in each guest's own disk image
    (`internal/agentcore/planned_restart.go:127-133`), so they survive a host
    reboot.
  - The computers' images stay in place: both forms of vmctl use the same
    state directory (`nix/choir-site.nix:524`).
- **Binaries**: home's units run the copied binary if one is present and the
  store's otherwise (`nix/choir-home.nix:353-363`). W9 syncs the copies and
  checks every binary before the claim becomes `home`.
- **The edge**: Node A's home form uses `choirHome.edge = "external"`
  (`nix/choir-home.nix:542-551`). Node A's own Caddy serves the names through
  blocks in `nix/choir-host.nix` under `isHome`. Node B's site form has no
  Caddy.
- **Shipping**: refuses during the freeze (B1). Its role follows `isHome` at
  evaluation. `S_final` is pinned on both hosts until the first reverse pass
  is confirmed.
- **Tunnel addresses** follow the role and swap once both hosts have
  activated. Nothing uses the tunnel in between.

### 8.2 Byte model

Unchanged from revision 3, and it closes as printed. Node A at its fullest:
Sd + H + K + floor ≤ 258 + 51 + 5 + 60 = 374 GiB, against about 505 free.
That free figure is 587 GiB after the agents and runner VMs were removed
(`docs/changes/2026-12-06-the-agents-and-runner-vms-on-node-a-are-removed.md:6`),
less about 82 for the paper's image. Node B after the switch: reverse
incremental needs 111 of 218; a full reverse send does not fit unless
Sd ≤ 158 (D7).

- **R6's copy** is a writable snapshot of a received copy. It shares every
  extent, and its writes are bounded like K. The budget is 10 GiB, deleted
  after the run.
- **Every value is measured again before the window.**

### 8.3 Node A's side in this repository (B3)

As revision 3 (4.3): `nix/home.nix`; `nix/choir-host.nix` with each host's
facts, Node A's edge blocks, the deploy channel when `isHome`, the follow
channel when not, and the host's own system reference for the deploy
program. Added in revision 4:
- **Both channels' forced commands refuse while the freeze file exists.**
- **Node A's private configuration uses B3's follow command** before the
  window (P7).
- **The keys**: copied once, host to host, and compared by the manifest.
  R6 lists every path `S_A`'s activation would generate; P6 requires each
  to exist on Node A.

### 8.4 Certificates

- Node A's Caddy, which already renews the other project's names with its
  own account, renews Choir's.
- P12 requires at least 35 days left on each certificate at the switch.
- At the switch the lead writes each `notAfter` into `docs/ACTIVE.md`, with
  a check 25 days before it. On that date the lead confirms the served
  certificate has a new `notAfter`; if not, the lead reads Caddy's log and
  renews by hand, with the owner if an account is needed.
- The optional staging test is cut.

## 9. Rehearsals

| # | What | Where | Proves | Leaves unproved |
| --- | --- | --- | --- | --- |
| R0 | Scratch subvolumes sent full Node B → Node A, changed, sent back incrementally through the real seed commands; bytes recorded | both | reverse incremental | Sd at scale |
| R1 | the replica's rehearsal on a fresh snapshot | Node A | the copy recovers | |
| R1b | PostgreSQL started and stopped on a writable copy; sent with `-p`; bytes counted | Node A | W3's size (no window if over 2 min) | |
| R2 | `home-switch --dry-run`, timed | both | the program's reads | |
| R3 | PostgreSQL, corpusd and auth from `S_A`'s units, on a writable copy, in W5's namespaces; Node A's Caddy configuration of `S_A` as a test instance with the copied certificates | Node A | services on Node A's files; certificates load; P10 | subsumed by R6 where R6 runs |
| R4 | B5's first-start rule in integration tests with a copy of Node A's real site state file | anywhere | the boot-number rule | real VMs |
| R5 | `dry-activate` of `S_A` and `S_B` on their hosts; a no-op switch, timed | both | what W6b and W8 would start and stop | |
| **R6** | **The real-closure rehearsal, required.** Build the VM form of Node A's real configuration at main (`G_A0`) and at S (`S_A`), through `virtualisation.vmVariant` with a `<STATE>` share. Give it a writable btrfs snapshot of the newest received copy (instant, copy-on-write), and the copied keys read-only. qemu user networking with `restrict=on`, so no route out: the gateway cannot reach a provider and nothing reaches the public. Boot `G_A0`; run W7, W8 (`switch-to-configuration switch` to `S_A`'s VM form) and W9 for real. Then: cut power after the claim `promoting` and again after `adopt-home`, and resume with `home-switch resume` (rows 11-12e). Run the dirty `adopt-home`: home units writing during W8, power cut, PostgreSQL's recovery, `adopt-home`. List every path activation generated. Check the follow user and its key are gone | **Node A** (it holds the received copies, the keys and the disk; 505 GiB free). Not the Mac: the closure is x86_64, and the state copy and keys must not leave the hosts. Node B could run it on a snapshot of the live state at the cost of the live home's memory; Node A is the default. It touches no production path: a copy-on-write copy, read-only keys, no route out. It does share Node A's CPU, memory and disk with the six computers, so it runs at a quiet hour after P10's memory check | unit ordering, mounts, users and their removal, tmpfiles, the fence in its real unit, PostgreSQL on real data, `adopt-home` on a dirty database, the pointer sync, the binaries check, home's vmctl first start against a copy of the site state file, Caddy loading its configuration, activation time | the real hardware's file systems and bootloader; real network interfaces and firewall; Firecracker computers (no nested KVM assumed); DNS; the public edge |
| B6's test | The program's own two-VM NixOS test: btrfs, PostgreSQL, shipping, the fence, `adopt-home`, a seeded database; every row of section 5 forced, every rename boundary cut, both abort sides, the refused-push branch, the "refuse and print" rows | **Node B** only (where the state-ship lane's real test tier runs) | the function, the order of writes, the exits | the real closures (R6), computers |

**Unproved until the real switch**: the real hardware's activation of
`S_A`, the same-host takeover of six real computers, DNS and resolver
caches, and timing at full size. The drill computer is started first. A
start failure is a computer down, not data lost.

Claims for the ledger (the lead enters them):

- R0 receives incrementally on the first attempt, under 1 GiB: p = 0.75.
- R6 completes W8 and W9 on `S_A`'s VM form on its first run: p = 0.35.
- The switch: no fix forward needed after W8; public names down at most 15
  minutes by an off-host probe; every computer back within 20 minutes: p =
  0.5.

## 10. Build list

| # | Station | Scope | Class | Needs | Status / can start |
| --- | --- | --- | --- | --- | --- |
| B0 | Home module only on a home | | red | | **landed** 31b0b16ee |
| B1 | Shipping, finished | free-space rule only for full sends; manifest exclusions; seeds with pins; `S_final` pinned on creation and receipt; refuse while the freeze file exists, except the explicit override; no automatic full send without confirmed history | red | | **in lane `state-ship`**: three additions to give it |
| B2 | State into `@state` on Node B | as before; the claim gains `epoch`; the modes of 3.1 | red | B1's paths | **builder on it** |
| B2b | The fence | 3.2, tested as the exact unit | red, two seats | B2's move | script now; landing after B2 |
| B3 | Host module and the home fact | 8.3; both forced commands refuse on the freeze; the follow command in this repository and in Node A's configuration | red | | **can start now** (the lead supplies Node A's facts) |
| B5 | vmctl for the switch | stop every computer for a planned restart and leave it down; home's first start on a former site (boot numbers above the site's state file, stale relayed rows) | red, two seats | | **can start now** |
| B6 | The switch program and its two-VM test | `scripts/home-switch`: the resume function of section 5 as its only control flow, preflight, W5's namespaces, the abort; the two-VM test on Node B, written first as the failure list | red | B1, B2b's format, B5 | **can start now**: the failure list and the test first |
| B8 | The real-closure rehearsal | R6's harness: the VM forms, the copy-on-write share, the no-route network, the power-cut driver | yellow | B3 for `S_A`; the harness can start on `G_A0` | **can start now** on `G_A0` |
| S | The switch commit | `nix/home.nix` → `node-a`; `ci.yml`'s two steps swapped | red, two seats | all | last |

- **Deleted since revision 3**:
  - B7: crash boots are accepted.
  - B9: it is now B6's own test.
  - `discard-new` and `unfence-old`.
  - The runtime shipping mask: replaced by the freeze file.
  - The staging certificate test.
  - B5a and B5b: merged into B5.
- **Count**: 7 open stations plus S. Revision 3 had 8 plus S, and
  revision 2 had 11.
- **Can start today, beside B1 and B2**: B2b's script, B3, B5, B6 (failure
  list and test first), B8 on `G_A0`.

## 11. What could make this unsound, hardest first

1. **Node A's real activation of `S_A` fails on something R6's VM form
   differs in**: file systems, network, firewall. Fix forward only.
2. **The same-host takeover of computers**: B5, R4, and the drill computer
   started first.
3. **The reverse increment fails** with no room for a full send (D7).
4. **Node A is lost after the point of no return**: the platform is down
   until it is back (D8).
5. **The fence's first landing refuses on the live home**: tested as the
   exact unit first; a revert repairs it.
6. **A user or key survives activation**: checked in R6, at W6b and at W8.
   The forced command's program is gone either way, and the freeze file is
   the other layer.
7. **Main moves during the freeze**: the S' branch (4.4).

## 12. Decisions for the owner

- **D1 Edge on Node A**: **default: Node A's own Caddy.**
- **D2 DNS**: **default: the owner changes it by hand at W10**, with the TTL
  lowered a day before.
- **D3 Busy computers and crash boots**: **default: stopped busy, as a
  deploy does; a boot past 15 minutes is a crash boot, accepted** (B7 cut).
- **D4 Window time**: **default: the lead picks it after R0-R6 pass.**
- **D5 Off-host backup**: **default: stops with the role; its repository is
  kept.**
- **D6 Frozen copies**: **default: kept until the first reverse pass, a
  rehearsal on Node B, and seven days.**
- **D7 Reverse increment fails**: **default: retry for 24 hours, then the
  owner chooses.**
- **D8 After the point of no return**: **default: fix forward only. If
  Node A cannot be reached, the platform stays down until Node A is repaired.
  The owner may instead order the unplanned procedure of D9.**
- **D9 Unplanned promotion**: **default: not done unless the lost host is
  fenced by hand first.**
- **D10 Return switch**: **default: a later commit and window.**
- **D11 Freeze**: **default: freeze files and the workflow disabled from
  T-3 h until the no-op build is proved after the push.**

## 13. Review, 2026-12-06

### 13.1 Seat 2 on revision 3

| # | Finding | Verdict |
| --- | --- | --- |
| M1 | The fence's first landing was tested only by hand | **Adopted**: tested as a transient unit with PostgreSQL's user and sandboxing; `RequiresMountsFor`; modes (3.2) |
| MUST 1 | `discard-new` wrote its fence too late; Node B could be claimed with Node A unfenced | **Adopted by deletion**; the abort before the point of no return writes `lA` first (I1) |
| MUST 2 | W9 claimed `home` before the pointers were synced | **Adopted**: reordered; claim last; vmctl after it (W9) |
| MUST 3 | Discard after W9 drops B5's boot-number reservation | **Adopted by deletion**: no exit after the point of no return |
| MUST 4 | The follow channel may survive on Node A | **Adopted**: the follow user exists only on a site, and NixOS's removal of an undeclared user is stated and checked (R6, W8). The forced command's program is gone with `S_A`, and the freeze file is the lock |
| MUST 5 | The freeze is not a lock; a refused push has no branch | **Adopted**: freeze files on the hosts; the S' branch; CI never enabled while main lacks S (4.4). Branch protection was not chosen: an administrator can undo it as easily as a workflow |
| MUST 6 | Node A unreachable after W8 | **Adopted**: the platform stays down until Node A is repaired, the owner's default (D8). Bringing Node B back would restore only the front door: the computers live on Node A |
| MUST 7 | The W7 resume was wrong; rename boundaries missing | **Adopted, with a correction**: after W7 the claim is not absent, because the snapshot carries Node B's claim. Resume is the function of section 5 with every boundary |
| SHOULD 1 | Fence modes, ordering, `postgresql-setup`, tmpfiles | **Adopted** (3.2). The fence does not need B3's `siteId`: it takes vmctl's default `node-b` (`placement_gate.go:33,149-153`). tmpfiles creates only missing paths; on Node B any write before W6 forces a new pass (row 3-4), and after W6 it is read-only |
| SHOULD 2 | Unfenced writers; the runtime mask lost on reboot; pins | **Adopted**: the freeze file stops shipping persistently; `S_final` pinned at creation and receipt; unfenced writers handled by order |
| SHOULD 3 | Rehearse the real closure | **Adopted** as R6, required, on Node A |
| SHOULD 4 | Prove the no-op before enabling CI | **Adopted** (4.4) |
| SHOULD 5 | A dirty `adopt-home` test | **Adopted** in R6 |
| SHOULD 6 | Heads read while PostgreSQL accepts connections | **Adopted**: `CHECKPOINT` and one read-only transaction, with every other unit stopped |
| SHOULD 7 | Cuts | **Adopted**: B7, the staging test, and the GitHub Actions option cut; re-promote is a paragraph (section 7) |
| M3 (rev 2) | `adopt-home` idempotence | The code fact stands (`store.go:631-641`); the dirty case is in R6 |

### 13.2 Earlier rounds

- **Round 1**: its findings stand answered:
  - the byte model and the pinned parent;
  - the forwarder cut;
  - the rotating gateway files moved into `state`;
  - the certificates for the two names only;
  - no peer check.
- **Round 2**: its findings were removed with the role machinery.
- **Code corrections that stand**:
  - The site's `LiveVMs` reads the process table
    (`internal/vmctl/host_home.go:49-59`).
  - The checkpoint is bounded by `shared_buffers`
    (`nix/postgresql.nix:55`).
  - Snapshot identifiers are a time plus random bits
    (`internal/stateship/ids.go:13-37`).
  - T2 needs a new image-adoption trust path
    (`internal/vmctl/site_mode.go:32-33`).

## Not verified

- **Node A's private configuration**: how its follow builds, whether its
  Caddy is NixOS's, whether its users are declared through
  `users.users.*.openssh.authorizedKeys`.
- **NixOS behaviour on these hosts**: the removal of an undeclared user
  (R6 checks it).
- **`virtualisation.vmVariant` on Node A's configuration**: whether it
  builds, given its other project's services, and the share for `<STATE>`.
- **Measurements**: the time of `S_A`'s activation; Sd, FA and FB now;
  Node A's memory; resolver TTL floors; AAAA records.
- **Home's vmctl and stopped computers**: whether it boots a stopped
  always-on computer without a request.
