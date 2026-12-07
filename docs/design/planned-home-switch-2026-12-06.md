# The planned switch of home: a cold procedure on shipped snapshots (revision 5)

Standing: undecided | kind: wanted | settled-by: review of this revision, then
the rehearsals of section 9 and the first real switch | note: one agent's
reading of origin/main 2dc3a1ec0 (it contains the home-role change 31b0b16ee)
and of the lane tree `state-ship`, on 2026-12-06. Nothing was run on a host.
Node A's private configuration was not read.

Nothing here is built unless a line says so and names the file.

## Changes in revision 5

This is the last design revision. What remains to settle is code, and code
is reviewed as code.

1. **Section 5's resume table is no longer the normative text.** It becomes
   the specification of a pure function `Next(facts) -> action | refuse`,
   written in Go (B6a). An exhaustive model check proves it (5.1). The table
   stays as a non-normative illustration, corrected for seat 2's five
   findings on revision 4:
   - the abort is a durable intent that forward rows cannot preempt;
   - refusals are evaluated first;
   - every row reads the left markers;
   - W6's cut stops units first;
   - the abort's order follows I1.
2. **The abort's order follows I1**: profile, read-write, mount, claim, and
   only then switch and start. The new resume row this creates is in the
   table.
3. **I4 is stated honestly.** The freeze stops every **automatic** path, and
   each one is named from the nix files. A human with root is outside it. The
   defence against that is detection: both hosts' running system and boot
   profile are recorded at the freeze and compared at W2 and before W8, and
   any difference refuses.
4. **Cheap additions**:
   - every home unit is stopped by name before Node B's state goes read-only;
   - the follow user is re-checked after any power loss in W8;
   - one real Firecracker computer's first start under a home on Node A
     before the window (R7);
   - an off-host `curl --resolve` of both names against Node A before W10.
5. **The build list**: B6 splits into B6a (the decision function and its
   model check, pure Go, no host, can start today) and B6b (the program's
   effects and its two-VM test).
6. Review of revision 4: section 13.0.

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
- **I4 No automatic path changes a host's system or ships state during the
  freeze** (3.3 names each path). A human with root on a host is outside
  this invariant: the defence against that is detection, not prevention.
  Each host's running system and boot profile are recorded at the freeze and
  compared at W2 and before W8; any difference refuses.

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
  Node B before W6 forces a new final pass (rows 3-4 of 5.2); and Node B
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
- **The automatic paths, from the nix files, and what stops each.**

| Path | Where defined | What it could change | Stopped by |
| --- | --- | --- | --- |
| CI deploy to the home | `choir-deploy`, forced command `scripts/node-b-ci-gate` (`nix/node-b.nix:299-311`) | the home's system and service binaries | the freeze file in the gate; the workflow disabled |
| Node A's follow | `choir-follow` in Node A's private configuration (B3 moves it here) | Node A's system | the freeze file in the follow command; the workflow disabled |
| Shipping source and replica timers | the lane's shipping module | snapshots, pins, the replica | the freeze file (B1); the switch's own pull uses the override |
| Store collection | `go-choir-nix-gc` timer and its after-deploy start (`nix/node-b.nix:477-520`); Node A's own collector | deletes unrooted store paths | `S_A` and `S_B` are GC-rooted |
| Release retention, disk sweep | `nix/node-b.nix:448-470` | guest releases, old images | not a role or state change; left running until W2 |
| Stuck-move timer | `go-choir-cold-move-stuck` (`nix/choir-home.nix:1974`) | placements | P8 (nothing moving); stopped with home at W2 |
| Off-host backup | `nix/node-b.nix:626-720` | the backup repository on Node A | reads state only; stopped with home's role (D5) |
| Home's other timers | checkpoint, digest, meters, alerts, liveness (`nix/choir-home.nix:1282-2030`) | home's own data | home is live until W2, and they stop with it |
| Node A's private timers | Node A's configuration | not readable here | P15 lists them on the host before the window |

- **Root is outside this.** At T-3 h the program records `curA`, `bootA`,
  `curB`, `bootB` and both profiles' generation numbers. It compares them at
  W2 and before W8, and refuses on any difference.

## 4. The procedure

### 4.1 Before the window

| When | Act | Check |
| --- | --- | --- |
| days | B1, B2, B2b, B3, B5, B6a, B6b landed; R0-R7 passed; keys and certificates copied; S on branch `switch/node-a-home`, reviewed by two seats; `S_A` and `S_B` built and GC-rooted; `dry-activate` of each read | P1-P15 |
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
| W6 fence Node B | 8:00-8:30 | **left marker e, `S_final` first**; stop by name every home unit and timer the closure declares (not only PostgreSQL and vmctl); `fuser -m <STATE>` empty; `ro true`; unmount; read back | the fence run as in 3.2 says "refuse" |
| W6b Node B to site | 8:30-10:00, in parallel | profile → `S_B`; `switch-to-configuration switch` | no home unit; no listener on 443; `getent passwd choir-deploy` empty |
| W7 make Node A's copy | 8:30-9:00 | `btrfs subvolume snapshot <replica>/complete/S_final <top>/@state` (it carries Node B's claim); check the parent uuid; **claim → `node-a e+1 promoting` last** | claim read back |
| W8 point of no return | 9:00-11:00 | re-check P7; **profile → `S_A`** (the point of no return, one symlink rename); `switch-to-configuration switch`. `@state` is mounted; the fence admits PostgreSQL and skips vmctl | PostgreSQL up; system identifier; `getent passwd choir-follow` empty and no key file for it (re-checked after any power loss in W8 or W9) |
| W9 put Node A into service | 11:00-12:00 | `vmctl adopt-home node-b node-a`; `scripts/node-b-sync-service-pointers auth gateway maild corpusd proxy vmctl checkpointd`; check each unit's binary resolves into `S_A`; restart the home units except vmctl; heads compared; **claim → `home` e+1 last**; start vmctl, whose first start on a former site reserves boot numbers above the site's state file and clears stale relayed rows before it serves (B5) | `sites` names `node-a` home; vmctl `placements ready: site=node-a (home)` (`internal/vmctl/placement_gate.go:488`); `/health` |
| W10 DNS | 12:00-14:00 | before the change, an off-host `curl --resolve <name>:443:<Node A>` of both names must answer 200 with the expected certificate; then the owner changes the A (and AAAA) records | two resolvers return Node A |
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

### 5.1 Normative: `Next` and its model check (B6a)

`Next(facts) -> action | refuse(reason)` is a pure Go function. It does no
I/O; B6b supplies the facts and performs the action. It is normative, and
the table in 5.2 is not. It is proved by an exhaustive model check, in Go,
in the same package:

- **The model.**
  - State: the facts of 3.1 on both hosts, plus `abortIntent` (below), plus
    the units running on each host.
  - Transitions:
    - every individual durable write of every step, and of the abort;
    - a crash after any single write, on either host;
    - a reboot of either host at any point, which boots its boot profile,
      with the units the fence and the reboot cells of revision 3 imply;
    - the operator choosing the abort at any point before the point of no
      return;
    - Node A unreachable at any point.
  - From each state reached, the checker applies `Next`'s action and every
    interference, to a fixed point.
- **The properties, checked after every transition**:
  1. Never two copies that are writable and admitted by the fence at once.
  2. No copy in service before its claim; no copy out of service before its
     fence fact (I1).
  3. **The abort, once chosen, is durable.** `abortIntent` is the file
     `/var/lib/choir-role/abort.json` `{epoch}` on Node B, written first by
     the abort command. Every later `Next` reads it, and no forward action is
     returned while it exists. It is legal only while `bootA = G_A0`.
  4. Refusals are evaluated before any action: `Next` returns `refuse` for
     every unreachable combination, never an action.
  5. Every row reads every fact, including `lA`, `lB` and `abortIntent`.
     The checker mutates each fact a row does not name and asserts the
     action is unchanged or a refusal.
  6. **No dead ends.**
     - Before the point of no return, some sequence of `Next` actions with no
       further faults reaches **home on Node B as before**.
     - After it, some sequence reaches **home on Node A**.
     - The one exception is Node A unreachable after the point of no return:
       there `Next` returns `wait(Node A)` with a printed instruction (D8).
     - Every refusal prints the facts and the instruction.
- **The test fixtures** are the same states B6b's two-VM test creates on
  Node B. The model check proves the function; the VM test proves the
  effects.

### 5.2 Illustration (not normative), corrected

Evaluated top to bottom; the refusals first, then the abort, then forward.

| # | Facts | Next action |
| --- | --- | --- |
| ✗ | `cA = home` and `sites = node-b`; a `node-a` claim on Node A with `lB` none; `cB = home` with `lB` at its epoch; `bootA = S_A` with `cA` absent or naming `node-b`; `lA = e+1` with `bootA = S_A`; `abortIntent` with `bootA = S_A`; `curX` or `bootX` different from the freeze record at W2 or before W8; any epoch outside e..e+2 | **refuse and print** |
| A0 | `abortIntent`, `cB = e home` | abort done or never needed: home on Node B; nothing to write |
| A1 | `abortIntent`, `bootA = G_A0`, `@stateA` present, `lA` none | write `lA = e+1` first |
| A2 | `abortIntent`, `lA = e+1`, `bootA = G_A0`, `@stateA` present | delete `@stateA` |
| A3 | `abortIntent`, no `@stateA`, `bootB ≠ G_B0` | profile → `G_B0` (no switch yet) |
| A4 | `abortIntent`, `bootB = G_B0`, `roB = ro` | `ro false` |
| A5 | `abortIntent`, `bootB = G_B0`, `roB = rw`, not mounted | mount |
| A6 | `abortIntent`, `bootB = G_B0`, mounted rw, `cB = e quiesced` | **`cB = node-b e+2 home`** (above `lB`, if any) |
| A7 | `abortIntent`, `cB = e+2 home`, `curB ≠ G_B0` | `switch-to-configuration switch` of `G_B0` (it starts home, and the fence admits) |
| A8 | `abortIntent`, `cB = e+2 home`, `curB = G_B0` | start home (idempotent); home restarts the computers in place; then delete `abortIntent` |
| 1 | `cB = e home`, `lB` none, no `@stateA` | W1, then W2 |
| 2 | `cB = e quiesced`, `heads` absent | write `abortIntent` (the W2 cut lost the heads; PostgreSQL cannot start under `quiesced`) |
| 3 | `cB = e quiesced`, `lB` none, a home unit active on Node B | stop home's units; re-evaluate |
| 4 | `cB = e quiesced`, `lB` none, no valid `S_final` | W3 |
| 5 | `cB = e quiesced`, `lB` none, `S_final` valid | W4, W5, then W6's first write (`lB`) |
| 6 | `lB = e`, a home unit active on Node B, or `<STATE>` held open | stop every home unit and timer by name; re-evaluate |
| 6b | `lB = e`, nothing holds `<STATE>`, `roB = rw` or mounted | `ro true`, unmount; re-evaluate |
| 7 | `lB = e`, `roB = ro`, `curB = G_B0` | W6b |
| 8 | `lB = e`, `roB = ro`, no `@stateA` | W7 snapshot |
| 9 | `@stateA` carrying Node B's claim | parent uuid is `S_final`'s? then `cA = node-a e+1 promoting`; else delete `@stateA` |
| 10 | `cA = promoting`, `bootA = G_A0` | compare with the freeze record; W8's profile write |
| 11 | `bootA = S_A`, `curA ≠ S_A` | `switch-to-configuration switch`; re-check the follow user |
| 12a-e | as revision 4, after A0-A8 and the refusals | PostgreSQL; `adopt-home`; pointers, binaries, restarts, `cA = home`; vmctl; W10-W12 |

"Re-evaluate" means call `Next` again on fresh facts, never a jump to a row.

**When Node A cannot be reached.**
- **Before W7** (Node A holds no `@state`, and the program has written
  nothing on Node A beyond its replica directory): the abort runs on Node B
  alone (A3-A8). The operator's own log of the run is the record that W7 was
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
| W2 | **`cB quiesced` before any unit stops** | `cB`, `heads` with boot id | abort (row 2, A0-A8) | yes |
| W3 | n/a (reads Node B, writes only Node A's replica); pins | valid `S_final` | abort | timers refuse; the override is explicit |
| W4, W5 | read-only for every real path (W5 in namespaces) | always re-run | abort | yes |
| W6 | **`lB` before `ro` and unmount** | `lB`, `roB` | abort | yes |
| W6b | after `lB` and `ro` | `curB` | abort (A3 and A7 roll back) | the deploy user is gone with `S_B` |
| W7 | **the claim last**, after the snapshot and parent check | `@stateA`, `cA` | abort | yes |
| W8 | the profile write after the claim `promoting` is in place | `bootA`, `curA` | **point of no return** | P7 re-checked first; the follow user is gone with `S_A` |
| W9 | **`cA home` after `adopt-home`, the pointers, the binaries check and the restarts**; vmctl after the claim | `sites`, `bins`, `cA` | fix forward | yes |
| W10, W11 | n/a | DNS by resolvers; placement epochs | fix forward | yes |
| W12 | n/a | seed records | fix forward | timers stay off until the freeze is lifted |
| Push, unfreeze | the freeze lifted only after the no-op build is proved | main's head; toplevels | after | lifted last |
| Refused push | n/a | main's head | after | stays until S' is pushed |
| Abort intent | **`abortIntent` first**, before any abort write | `abortIntent` | before only (`bootA = G_A0`) | yes |
| Abort, Node A side | **`lA` before deleting `@stateA`** | `lA`, `@stateA` | before only | yes |
| Abort, Node B side | profile → `G_B0`, `ro false`, mount, **`cB e+2 home`**, then switch and start | `bootB`, `roB`, `cB`, `curB` | before only | yes; unfreeze after the cause is fixed |
| Node A unreachable after W8 | n/a | `bootA` unknown | fix forward: **the platform stays down until Node A is reachable** (D8) | yes |

## 7. Exits (I3)

- **Before the point of no return: abort to Node B** (A0-A8 of 5.2). Node B's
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
| **R6** | **The real-closure rehearsal, required.** Build the VM form of Node A's real configuration at main (`G_A0`) and at S (`S_A`), through `virtualisation.vmVariant` with a `<STATE>` share. Give it a writable btrfs snapshot of the newest received copy (instant, copy-on-write), and the copied keys read-only. qemu user networking with `restrict=on`, so no route out: the gateway cannot reach a provider and nothing reaches the public. Boot `G_A0`; run W7, W8 (`switch-to-configuration switch` to `S_A`'s VM form) and W9 for real. Then: cut power after the claim `promoting` and again after `adopt-home`, and resume with `home-switch resume` (`Next`, 5.1). Run the dirty `adopt-home`: home units writing during W8, power cut, PostgreSQL's recovery, `adopt-home`. List every path activation generated. Check the follow user and its key are gone | **Node A** (it holds the received copies, the keys and the disk; 505 GiB free). Not the Mac: the closure is x86_64, and the state copy and keys must not leave the hosts. Node B could run it on a snapshot of the live state at the cost of the live home's memory; Node A is the default. It touches no production path: a copy-on-write copy, read-only keys, no route out. It does share Node A's CPU, memory and disk with the six computers, so it runs at a quiet hour after P10's memory check | unit ordering, mounts, users and their removal, tmpfiles, the fence in its real unit, PostgreSQL on real data, `adopt-home` on a dirty database, the pointer sync, the binaries check, home's vmctl first start against a copy of the site state file, Caddy loading its configuration, activation time | the real hardware's file systems and bootloader; real network interfaces and firewall; Firecracker computers (no nested KVM assumed); DNS; the public edge |
| R7 | One real Firecracker computer started for the first time under a home on Node A: the drill computer's image copied, B5's first-start rule against a copy of Node A's site state file, in R6's no-route setting but on the host (not nested). It runs before the window | Node A | the same-host first start on real Firecracker, the boot-number rule | the other five |
| B6b's test | The program's own two-VM NixOS test: btrfs, PostgreSQL, shipping, the fence, `adopt-home`, a seeded database; every row of section 5 forced, every rename boundary cut, both abort sides, the refused-push branch, the "refuse and print" rows | **Node B** only (where the state-ship lane's real test tier runs) | the function, the order of writes, the exits | the real closures (R6), computers |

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
| B6a | The decision function and its model check | `Next(facts)` in Go, pure; the exhaustive model check of 5.1 | red, two seats | the facts of 3.1 | **can start today**: no host, no other station |
| B6b | The program's effects | `scripts/home-switch` (or a Go command) reading facts, calling `Next`, performing one action; preflight; the freeze record; W5's namespaces; its two-VM test on Node B | red | B6a, B1, B2b's format, B5 | after B6a's interface |
| B8 | The real-closure rehearsal | R6's harness: the VM forms, the copy-on-write share, the no-route network, the power-cut driver | yellow | B3 for `S_A`; the harness can start on `G_A0` | **can start now** on `G_A0` |
| S | The switch commit | `nix/home.nix` → `node-a`; `ci.yml`'s two steps swapped | red, two seats | all | last |

- **Deleted since revision 3**:
  - B7: crash boots are accepted.
  - B9: it is now B6's own test.
  - `discard-new` and `unfence-old`.
  - The runtime shipping mask: replaced by the freeze file.
  - The staging certificate test.
  - B5a and B5b: merged into B5.
- **Count**: 8 open stations plus S. B6 split into B6a and B6b; nothing
  else was added.
- **Can start today, beside B1 and B2**: B6a, B2b's script, B3, B5, B8 on
  `G_A0`. R7 waits for B5.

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

### 13.0 Seat 2 on revision 4

Seat 2 agreed with the frame and with the placement of the point of no
return.

| # | Finding | Verdict |
| --- | --- | --- |
| MUST 1 | The forward rows preempted the abort | **Adopted**: `abortIntent` is written first and read by every later decision (5.1, property 3) |
| MUST 2 | I4 is false against a human with root | **Adopted**: I4 narrowed to automatic paths, each named (3.3); root is detected by the freeze record, compared at W2 and before W8. Removing the deploy and follow keys at T-3 h is not done: the freeze files already make both forced commands refuse, and the deploy key is needed for the deploy after the push |
| MUST 3 | A reboot after W6's `lB` was routed to a new pass and to an unmount blocked by open files | **Adopted**: rows 3 and 4 require `lB` none; rows 6 and 6b stop every unit by name before `ro`; "re-evaluate" replaces jumps |
| MUST 4 | The abort switched systems before writing its claim | **Adopted**: profile, read-write, mount, claim, then switch (A3-A7), with the row for a cut between the claim and the switch (A7) |
| MUST 5 | Refusals were not evaluated first; row 13 lacked a guard | **Adopted**: refusals first; every abort row needs `bootA = G_A0` or comes after its deletion |
| SHOULD 1 | Re-check the follow user after a power loss in W8 | **Adopted** (W8, row 11) |
| SHOULD 2 | The validity of `S_final` after a Node B reboot past W6 | **Moot**: after `lB` and `ro`, Node B cannot write its copy; validity is judged only before `lB` |
| SHOULD 3 | Define "in place" for W9's claim | **Adopted**: installed, synced, binaries checked and units restarted; vmctl is the one unit the claim admits, so it starts after the claim |
| SHOULD 4 | Enumerate the timers | **Adopted** (3.3) |
| R6 residual | Real Firecracker; real edge | **Adopted**: R7; `curl --resolve` before W10 |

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

## As built: B6a, the decision function and what its check found

Built in `internal/homeswitch` (the model, `Apply`, `Boot`, and `Next` in
`model.go` and `next.go`; the exhaustive check, the revision-4 table as
`NextR4`, and the mutants in `model_test.go`). It is a model only: nothing
runs it on a host, and B6b has still to call it.

**What was checked.** Every reachable state, breadth first, under every
interleaving of `Next`'s actions with: a reboot of either host after any
action (`Boot`); a program crash between two actions of a script; the
operator's abort, refused unless "before the point of no return" can be
established; node A unreachable once per path and reachable again; client
writes acknowledged by a serving home; one corruption or loss of the final,
at any time including after W7; a second attempt after a completed abort,
with the epoch taken from the freeze record. Properties: S1 never two
admitted writable copies; S2 no unit on a fenced copy, nothing taken out of
service before its fence, nothing claimed home before what it permits is in
place; S3 no acknowledged write lost and no corrupt copy started; S4 no
forward action after the abort intent; S5 refusals only the listed ones, each
with an instruction, and evaluated first; S6 node A holds no state unless node
B carries the promote mark; S7 the point of no return only on a copy proved to
equal node B's last content; L1 from every non-refusal state, following `Next`
with no further fault reaches home on node B (after an abort) or home on
node A; L2 no cycle without progress; L3 the no-fault run from the start ends
with home on node A; L4 with node A unreachable and no mark, the abort brings
node B home without node A; F10 a terminal state survives a reboot of either
host; F12 the freeze record is refused on at W2 and before W8; F16 for each
fact the function does not read, mutating it changes the decision or leaves
the same action safe. Result for the corrected `Next`, no violation: 1,997,379
states at 3 reboots or crashes per path (9 s), 10,846,719 at 5 (54 s,
1.7 GiB), 39,586,284 at 7 (4 min 13 s, 5.4 GiB, run by hand). Twenty-five deliberate breaks of
`Next` each violate a property (they are run at 1 fault per path and stop at
the first violation).

### The seven violations of the revision-4 table (`NextR4`)

Run in the fault set the check had when it first met the table. Abbreviations:
**W2** = `stop-computers`, `write-claim(B quiesced)`, `stop(B vmctl)`,
`stop(B other units)`, `write-heads`, `stop(B postgres)`; **W3** =
`snapshot-final(B)`, `ship-final(A)`; **W6** = `write-left-marker(B e1)`,
`set-read-only(B)`, `unmount(B)`; **W6b** = `boot-profile(B->new)`,
`activate(B)`.

1. **S4 and L1, the abort is preempted** (seat 2 MUST 1): `OPERATOR abort`,
   then row 1 runs `stop-computers`; the intent is read only by row 13.
2. **NOEFFECT, a wedge after a reboot past W6** (MUST 3): W2, W3,
   `write-left-marker(B e1)`, `set-read-only(B)`, reboot B, `stop(B other
   units)`, `snapshot-final(B)`, reboot A, `unmount(B)`, W6b, then
   `snapshot-final-into-@state(A)` cannot run: row 3 has no `lB` guard and
   took a new final that was never shipped, and rows 4 and 5 need `lB` none.
3. **S3, PostgreSQL started on a corrupt copy**: W2, W3, W6, W6b, final
   corrupted, `snapshot-final-into-@state(A)`, `write-claim(A promoting)`,
   `boot-profile(A->new)`, `activate(A)`; no row re-checks `S_final` after `lB`.
4. **DONE, "done" on that corrupt copy**: the same, then `adopt-home`, pointer
   sync, restart, `write-claim(A home)`, `start(A vmctl)`, `start-computers`.
5. **L2, a program step with no progress**: W2, W3, `write-left-marker(B e1)`,
   reboot B, `stop(B other units)`, `snapshot-final(B)`, reboot A,
   `set-read-only(B)`, `unmount(B)`, W6b (the same wedge as 2).
6. **L1, the abort does not end with home on node B**: `OPERATOR abort` (as 1).
7. **S5-first, a forbidden combination is acted on** (MUST 5): with node A's
   boot profile set to the new system and no claim, row 11 returns
   `activate(A)`; the refusal row is last.

Behind them, with the abort evaluated first (the same check on `NextR4` plus
that fix): (a) an abort chosen while `cB = e home` has no row, since row 14
needs `cB = e quiesced`: `OPERATOR abort`, `write-left-marker(A e2)`, then the
forward rows resume; (b) after a completed abort `cB = e+2 home` and `lB = e`
remain, and rows 6 to 8 key on `lB = e` alone: abort, `write-claim(B e+2
home)`, reboot A, then `set-read-only(B)` on the live home; (c) by reading, not
by a trace: row 14 keys on `curB`, so a profile written but not switched is
never reverted; (d) by reading: the abort writes its claim to a state that
may be unmounted (no mount step); (e) the table never reads dozens of facts
(34 in the first fault set, F16).

### Where revision 5's illustrative table still differs from the checked `Next`

The function governs in each.

1. **A0 leaves the computers down.** W1 stopped them; with `cB = e home` the
   abort has nothing to write on node B but must still start the computers.
   `Next` does.
2. **A8's deletion of the abort intent needs a done row first.** Deleting it
   at the end is safe only if a row "`cB = e+2 home`, no intent: start home
   (idempotent), done" precedes rows 6 to 9, because `lB = e` stays; the check
   passes with that row (a variant in the tests). `Next` keeps the intent and
   the next freeze deletes it with the heads, the final and the mark. Deleting
   it at A8 when `cB` is still `e home` restarts the switch.
3. **Rows 7 to 9 do not re-check the final.** After `lB` and again after W7 the
   final may be corrupt or missing and node A's copy shares its extents.
   `Next` re-checks, before W7 and before W8, that node A's copy is whole, its
   data equals node B's and the final is whole; if not it writes the abort
   intent (before W8) or refuses with an instruction (after W8).
4. **Row 9's "else delete `@stateA`" writes no `lA`.** `Next` never deletes
   `@stateA` without `lA` first, even when its claim names node B.

Further additions the checked function has that 5.2 lacks: the **promote
mark** on node B, written before the first write that can give node A a state;
with node A unreachable and no mark the abort returns node B home alone (node
A provably holds no state), with the mark it waits (`wait(Node A)`), and
the operator's abort command is refused unless it can establish "before the
point of no return" (node A readable with `bootA` old, or unreachable with no
mark); every forward decision waits while node A is unreachable; the
**freeze record** compared before W2 (all four systems) and before W8; the
**mount** as its own abort step (A5) with the claim refused on an unmounted
state; the epoch `e` read from the freeze record, markers older than `e`
counting as none; W2's check that no computer runs.

### What the model does not cover

- Node B unreachable; more than one outage per path; the program's own
  location; two programs at once (the operator's abort is a separate action
  that kills the running script, and a check-then-act race inside one action
  is not explored).
- The freeze record is a pair of systems per host; node A's boot profile
  flipped to the new system is indistinguishable at W8 from W8's own write
  without the design's generation numbers, and a flip between the two
  checkpoints is not detected.
- Data is a ghost counter: no fact the program reads says a copy lost writes
  it was not told about, so `Next` compares copies only with each other
  (`Final.Data`, node A's against node B's).
- One boolean for all computers; no DNS, W10 to W12, timers, caches, heads
  comparison or system identifier as separate facts; the parent-uuid check of
  row 9 is not modelled (a snapshot is atomic here).
- Other home units are not fenced, as in 3.2: a unit running under a quiesced
  claim is allowed, and "serving" means PostgreSQL up.
- Bounds: reboots and crashes per path (3, 5, 7), one outage, one corruption or
  loss, one second attempt; states are found by a 64-bit hash.
- The table of 5.2 itself is not checked, only `Next`; B6b's two-VM test must
  force every row of `Next` against the real units.

## As built: B6b, the switch program, on fakes

Built in `internal/homeswitch/switchprog` (the program, its guards, the journal, the owner steps) and `cmd/home-switch` (flags, the lock, the real journal; `join` returns `ErrNotJoined`). Nothing was run on a host. The loop: read both hosts, the final, the freeze record and the computers; map into the model's `Facts` (`Config.ToFacts`); call `Next`; journal the intent; perform exactly one interface call; read again and journal `done` only if a fact changed (`noeffect` otherwise, and the same action twice with no effect is an error). The journal is never read to choose an action; it is read for the preflight and warm-up that license a start, the owner's confirmations, and the report of a step the last invocation began and did not end.

**Identity.** An attempt is the freeze record's id and epoch plus the host pair (both hosts report an identity, recorded at the freeze). Every journal entry, and every marker on node B (stage, abort intent, heads), carries it. A journal entry of another record or epoch licenses nothing; one of another pair refuses the whole run; a marker of another record is refused, never reused. Freeze invalidates the earlier preflight and warm-up by changing the id, archives (moves, never deletes) the markers of earlier records with their names written to the journal, and writes the stage `pre` under the new id; the epoch advances on every abort (node B's claim goes to e+2). A second attempt after an abort at any step is tested to a whole successful run.

**The point of no return.** `Markers.Stage` on node B is the durable fact: `pre` from the freeze, `promote-started` written before node A is given any state (the model's promote mark, which precedes the snapshot). An abort is licensed only by `prePONR`: node A readable and its own boot profile old, or node A unreadable and the stage positively `pre` under this attempt's identity. A missing, foreign or unreadable stage is an error. The proof is taken again on every abort call, including a resumed one. Node A is unreachable only when node A's own `Read` says so; a failure of the record read, the final read or the controller after a good `A.Read` is `ErrAFlapped`, never a discarded reading.

**Unknown is not a value.** Every boolean reading is a `Tri` whose zero value is `Unknown`; left markers are an `EpochReading`; a claim has a `ClaimState`; content id, revision, boot id, final id, toplevels, identity and the host's clock must be non-empty or the program refuses; the busy listing says whether it is `Complete`; a check says whether it is `Known`; `PublicNames` empty refuses every command; the computers are a count of running over total.

**Guards.** Before the point of no return and at freeze: owner present, the hour, nothing running (complete listing). After it: owner present and nothing running, and the hour does not hold the fix-forward (stated in `commonGuards`, tested). The abort is held by none. The clock: a journal entry in the future, a clock behind the journal's newest entry, and a host clock more than 30 s from this machine's refuse.

**Refused push.** After `--confirm=push-refused`, `rebased --sa <S'_A> --sb <S'_B> --switch-commit <S'>` checks that both hosts run them and that the switch is complete, then revises the freeze record (same id and epoch, `Rev` + 1); the rest reads against it, and `pushed` and `unfrozen` follow.

**The lock** is taken by the command before the journal is opened; a state directory must be private to its owner.

**Conservative choices where the design left a choice.** (1) The excluded hours are the union of the design's P14 and the brief: 02:25-03:05, 04:25-04:35 and 12:00-13:00 UTC. (2) Crossing the point of no return needs `--confirm-point-of-no-return` on that invocation; abort still works. (3) Every forward act needs `--owner-present`. (4) The preflight must be at most two hours old and the warm-up at most fifteen minutes. (5) The program deletes only node A's `@state` in the abort (a copy of the pinned final, refused unless its parent is that final) and its own W5 scratch; markers are archived, never deleted. (6) The program reads the workflow and main; it never disables, enables or pushes.

**Interfaces (deps.go) and what the join needs.** The contract of each is in its comment; the real implementer must return an error or `Unknown`, never a default.

| Interface | Real thing from | What the join needs |
| --- | --- | --- |
| `Host` (A and B) | B2-3, B2-2, B3 | one remote implementation per host over the forced command; every write temp, fsync, rename, fsync of the directory, read back; idempotent; `ErrUnreachable` only for a connection failure of that call; `Read` gives the identity, the clock, `SitesHome` with the database stopped (a sidecar inside the state written by `adopt-home`: not designed), `ContentRev` and `ContentID` that survive send, receive and snapshot and change on any write |
| `NodeB` markers | B2-2 (the role directory) | `stage.json`, `abort.json`, `heads.json` each with the id and epoch; `WriteMark` atomic and before any state on node A; `ArchiveMarkers` moves, never deletes |
| `NodeA` | B1, B3, U7 | `DeleteState` refuses unless the final is pinned on A, the parent is that final and nothing has the subvolume open |
| `Shipping` | B1, B1b | `ReadFinal` of the newest final; `pull` with the freeze override; the seeds |
| `Controller` | B5 | counts running over total; `StartAll` returns when all are ready, the drill first |
| `Fence` | B2b | `choir-state-fence` as the unit; an error when the state cannot be read |
| `Freeze` | B3 | freeze file and record on both hosts, main's head and containment, the workflow's state (read) |
| `Probe`, `Busy` | the lead, B2-3, B3, B1 | a check that could not be made is an error; a listing that is incomplete says so |
| `Scratch` | **not built**: W5's namespaces | a host script on node B's side; it first removes what a crashed run left |
| `Edge`, `Resolver`, `Build` | lead | off-host `curl --resolve`; A and AAAA at two public resolvers; build of main on each host |
| `Locker` | `FlockLocker` is real (local) | |

**Not done.** `Scratch` has no real implementation. The two-host NixOS test and R6 wait for the join. Profile generation numbers are not compared (a profile re-pointed at the same toplevel is the same system). `File.Sync` on Darwin is not `F_FULLFSYNC`; the hosts are Linux. The remaining-path plan lives in another lane; its B6b row is not edited here.
