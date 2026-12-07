# The home switch program: structural assessment and a changed approach

Standing: undecided | kind: wanted | settled-by: the model check of station H0 on appendix A, then the scratch runs of H2 to H4 | note: one agent's reading, on 2026-12-07, of the three reviews of station B6b (both seats each), of the lane trees `switch-program` (70fc26920), `switch-path-design`, `state-move`, `switch-controller`, `state-ship` and `home-guard-traces`, and of the lead's btrfs host log. Revision 3, the same day and the last in prose: section 4 onward rewritten after both seats reviewed revisions 1 and 2 (adopt with changes, twice); appendix A is the contract. No code was changed, built or run, and no host was touched.

The switch program (station B6b of
[planned-home-switch-2026-12-06](planned-home-switch-2026-12-06.md), "the
switch design" below) drives the window in which home moves from Node B to
Node A. Two seats sent it back three times. The operating contract says:
after three rounds without convergence, stop patching, write a structural
assessment and change the approach. This is that assessment. It recommends a
different shape (section 4) and writes that shape's failure list before any
code (section 5). Both seats then attacked the recommended shape; section 4
is its third revision, 4.9 answers them item by item, and appendix A is
the contract a builder transcribes.

**Limits of this reading.** Only the final tree of the lane was read, not
the trees the first two reviews saw. "Caused by an earlier fix" is therefore
judged from the reviews' own text and their closure notes, not from a diff
between rounds. Counts are of numbered findings as the seats wrote them; a
defect both seats reported counts twice.

## 1. The findings of three rounds, by root

A finding is named `round.seat.item`: `3.2.B4` is round 3, seat 2, blocking
finding 4; `N` is non-blocking.

| Round | Findings | Blocking | Caused by an earlier fix | Blocking and caused by a fix |
| --- | --- | --- | --- | --- |
| 1 | 23 | 11 | n/a | n/a |
| 2 | 17 | 5 | 9 | 2 |
| 3 | 21 | 9 | 12 | 6 |

**21 of the 38 findings of rounds 2 and 3 sit in code or contract text that
the fix for an earlier finding wrote.** Blocking findings went 11, 5, 9. In
round 3, six of nine blocking findings were in mechanisms that did not exist
in round 1: the lease, the provenance fields and the stage marker.

Ten clusters. "(F)" marks a finding caused by an earlier fix.

| # | Cluster | Round 1 | Round 2 | Round 3 | The one structural reason |
| --- | --- | --- | --- | --- | --- |
| C1 | **Whose attempt is this fact?** A marker, a journal line or a confirmation of another attempt is taken for this one | 1.1.B1, 1.1.B2, 1.2.B2, 1.2.N5 | 2.1.N2 (F), 2.1.N3 (F), 2.2.N3 (F), 2.2.N4 (F) | 3.1.N1 (F), 3.2.N5 (F) | An attempt's identity is assembled from five places (the freeze record on two hosts, the claim's epoch, node B's markers, the journal on a third machine, the command's flags), each written by its own non-atomic write. No single number is minted in one place and checked where each effect happens |
| C2 | **A check made at one time is relied on at another**: read, then act; or checked once after an act and never again | 1.1.B6 | 2.1.B3, 2.1.N4 | 3.1.B1 (F), 3.2.B2 (F), 3.2.N2 | Every precondition is evaluated on a third machine from a reading taken over the network, and the effect is a second network call that carries only the verb. The host, which could hold a lock across the check and the act, is never given the expected value |
| C3 | **Two writers** | 1.1.B4, 1.2.N4 | 2.2.B2 | 3.1.B2 (F), 3.2.B3 (F), 3.2.N3 (F) | The writer lives on neither host, so excluding a second one is a lock across three machines. A lease kept by time, held on one host and not checked at the place of every effect, is not exclusion |
| C4 | **Is node A's copy what node B last held?** | 1.2.N6 | 2.1.B1 (F), 2.2.N2 | 3.1.B3 (F), 3.1.B4, 3.1.B5, 3.2.N1 (F) | "The final" has no identity fixed at the moment it is made. The program re-derives which snapshot is the final on every reading ("the newest") and compares fields gathered from two hosts at different times, where one host could seal once and name what it sealed |
| C5 | **Unknown read as a value** | 1.1.B5, 1.1.N2, 1.2.N2 | none | 3.2.N6 | About forty loose fields cross eight interfaces; each needs its own way to say "could not be read" |
| C6 | **Is it still before the point of no return?** | 1.1.N3, 1.1.N4, 1.2.B1 | none | 3.1.N3 (F), 3.2.B4 (F) | The fact is on node A; the abort must sometimes be decided without node A. So a stand-in is kept on node B, written by a third party in a separate write from the act it predicts, through an interface whose durability is a comment |
| C7 | **Guards hung on commands** (owner present, the hour, nothing else running, the clock) | 1.1.N5, 1.2.B3, 1.2.B4, 1.2.N3 | 2.2.N1 (F) | 3.1.N4, 3.2.B1 | The guards are a list applied by hand to each command and each of 21 action kinds; a new command starts unguarded. The hour is read from the wrong machine's clock |
| C8 | **The tail after the window** (the push, a refused push, DNS, the unfreeze) | 1.1.B3, 1.1.N1 | 2.1.B2 (F), 2.2.B1 | none | The program records the owner's and the lead's acts made after home is up again. To carry a rebased commit the freeze record became editable, which reopened C1 |
| C9 | **The tests prove the model, the contracts are comments** | 1.1.B7, 1.2.N1 | 2.1.N1 (F), 2.1.N5 (F), 2.2.N5, 2.2.N6 | 3.1.N5, 3.1.N6, 3.2.N4 | No interface has a real implementation. The fakes are the model's own transitions, so the tests check the model against itself, and each review is of implementations a reviewer must imagine |
| C10 | **State kept off the hosts** (the journal, its directory, its durability) | 1.1.N6 | 2.1.N6 | 3.1.N2 (F) | A journal on a laptop that licenses a start and holds the confirmations is a second source of truth beside the hosts |

| Cluster | R1 | R2 | R3 | Total | Caused by a fix | Trend |
| --- | --- | --- | --- | --- | --- | --- |
| C1 identity | 4 | 4 | 2 | 10 | 6 | falling, each fix leaking |
| C2 check, then act | 1 | 2 | 3 | 6 | 2 | **rising** |
| C3 two writers | 2 | 1 | 3 | 6 | 3 | **rising** |
| C4 provenance | 1 | 2 | 4 | 7 | 3 | **rising** |
| C5 unknown | 3 | 0 | 1 | 4 | 0 | closed by patching |
| C6 point of no return | 3 | 0 | 2 | 5 | 2 | reopened by its fix |
| C7 guards | 4 | 1 | 2 | 7 | 1 | not closing |
| C8 the tail | 2 | 2 | 0 | 4 | 1 | closed by patching |
| C9 fakes and contracts | 2 | 4 | 3 | 9 | 2 | not closing |
| C10 off-host state | 1 | 1 | 1 | 3 | 1 | steady |
| | 23 | 17 | 21 | 61 | 21 | |

Which fix caused what:

- Round 1's identity fix (record id, pair, epoch advance, archived markers):
  2.1.N3, 2.2.N4, 3.1.N1, 3.2.N5.
- Round 1's refused-push fix (the `rebased` command): 2.1.B2, 2.1.N2,
  2.2.N3, 2.2.N1.
- Round 1's contract fix (a written content-identity contract that nothing
  in btrfs satisfies; the three-valued readings): 2.1.B1, 2.1.N5, 2.1.N1.
- Round 1's stage marker (for 1.2.B1): 3.2.B4.
- Round 2's provenance fix (for 2.1.B1): 3.1.B1, 3.2.B2, 3.1.B3, 3.2.N1,
  3.1.N3.
- Round 2's lease (for 2.2.B2): 3.1.B2, 3.2.B3, 3.2.N3, 3.1.N2.

**What the table says.** Patching worked where the defect was about a
value: C5 and C8 closed. It did not work where the defect was about two
machines agreeing: C2, C3 and C4 grew every round, and each fix there was a
new distributed mechanism (a lease, a set of provenance readings, a stage
file) whose own contract became the next round's blocking finding. C9 says
why no round could end it: with nothing real behind the interfaces, a
reviewer can always describe one more implementation that honours the
comment and breaks the switch.

Two parallel stations met the same root and are evidence for the remedy. The
controller for the switch was sent back for a check before the act; it was
accepted when the check and the count moved into one critical section on the
host. The state move was sent back because "a remembered proof is trusted
later"; its repair repeats the proof before every step, on the host.

## 2. What the thing is

Today: a program on a third machine that holds a journal, a lease and a
model, and reaches two hosts through eight interfaces with about 45 methods,
none of them real yet. It decides one of 21 kinds of action at a time from a
reading of both hosts.

What it is for: **handing a single-writer role from one host to another,
with the data, across a point after which the old copy is stale.** That job
has hard parts of its own. The table separates them from the parts this
shape added.

| Hard problem | Inherent to the job? | Why |
| --- | --- | --- |
| Never two writers | **Inherent**, and already answered on the hosts | The fence (a claim inside the state, a left marker outside it, a read-write mount) refuses PostgreSQL and the controller at the place they start. Nothing off the hosts is needed for this |
| The point of no return, and knowing which side of it you are on | **Inherent** in a small form | Once node A accepts a write, node B's copy is stale. Whether node A has crossed is a fact on node A. If node B is ever to return without asking node A, node B must know durably that it never let go. That is one durable state on node B, written by node B. The stage file written by a third party, and the question of that write's durability, are artifacts |
| Provenance: node A starts from exactly node B's last content | **Inherent** as a requirement; the difficulty is an artifact | The design takes the final snapshot first and sets the state read-only minutes later, so "nothing was written in between" has to be proved afterwards by comparing generations read at different times. If the state is read-only **before** the final is taken, the final holds the last content by construction (section 4) |
| Abort after partial progress | **Inherent** before the point of no return; its size is an artifact | Node B must be restorable. With 21 actions on two hosts there are dozens of half-done states to abort from; with a few host operations there are a handful |
| The identity of an attempt | **Inherent** in a small form | A second attempt must not read the first one's leavings. One number that only grows, kept by each host, is enough. Five carriers of identity are an artifact |
| Check, then act | **Artifact** for every check a host can make about itself | A host process can hold a lock from its first read to its last write. What remains inherent is a host acting on a fact about the other host; that is safe only if the fact cannot become false without the acting host's own cooperation (section 4, invariant 6) |
| The lease, the second program | **Artifact** | They exist because the writer is on neither host and resumes from anywhere. Two people with root on the hosts remain, as in the switch design's I4 |
| The clock | **Artifact**, all four uses | The age of a preflight is a remembered proof (check at the act instead). The lease's liveness goes with the lease. The journal's ordering goes with the journal. The excluded hours are a fact about each host's own timers, which that host can read from its own clock and its own locks |
| The journal | **Artifact** | The design's own invariant I2 says the next action comes from the hosts' facts |
| The tail (push, DNS, unfreeze) | **Not part of the handoff** | Home is up; nothing is racing. It is a checklist with read-only checks |

So the inherent core is small: a fence on each host, one durable handoff
state per host, one sealed final, one number per attempt, and a rule for
the two cross-host preconditions. Most of what the reviews found lives in
the machinery around that core.

## 3. Five shapes

### (a) Keep the remote program; every host effect checks a fencing token

Each host stores the highest attempt token it has seen and refuses any
effect carrying a lower one. The lease's clock and takeover go.

- **Disappears**: lease liveness, heartbeats, takeover by name (most of C3).
- **Remains**: the loop, the journal, eight interfaces, 21 actions, the
  reading taken before the act (C2), provenance by comparison (C4), the
  fakes (C9).
- **New failure**: the token must be checked by every effect, and effects go
  through three other stations' surfaces (the controller's routes, the
  shipping commands, the freeze files); one unchecked path is finding
  3.2.B3 again. And a token on each host does not fence across hosts: a new
  writer that cannot reach node A raises the token only on node B, and the
  old writer still passes node A's check. That is 3.1.B2 unchanged.
- **C2 under this shape**: closed only if every effect also carries the
  values it expects (the generation with the read-only flag, the final with
  the delete), which rewrites all the host contracts. At that point the
  guard has moved to the host and the remote program is a courier.
- **Built by**: the host module (forced commands), the controller, shipping.
- **Tested**: as now, on fakes. **Proved**: the two-host test, after the
  join.
- **Windows**: unchanged.
- **Verdict**: a fourth patch. It answers round 3's lease findings and
  predicts round 4's: token coverage.

### (b) A local agent on each host owns its half as a state machine

No state off the hosts. Each host runs a small unit that keeps its own
durable file and moves one step at a time when told "advance to step N with
token T". The operator's tool reads both and sends one such order.

- **Disappears**: the journal, the lease, the remote reading before an act
  for everything a host can check about itself (C2, C3, C10), most of C5.
- **Remains**: the step count. If the agent keeps the present granularity,
  the model's `Next` is split in two and every one of its cross-host
  conditions becomes an order the tool must sequence correctly; the abort is
  still defined from every step.
- **New failure**: a long-lived privileged service on both hosts with an
  interface to command it, which must survive its own host's activation of a
  new system. "Advance to step N" brings a step number back as an input,
  which I2 forbids as a resume key.
- **Clusters**: C1, C3, C10 gone; C2 gone for local checks; C4, C6, C7
  smaller; C8, C9 as now unless cut separately.
- **Built by**: a new station, plus a unit in the host module.
- **Tested**: each agent alone on a Linux machine with real btrfs; the
  interleaving of orders by a model check. **Proved**: scratch subvolumes on
  both hosts.
- **Windows**: unchanged.
- **Verdict**: the right place for the state, too many steps, and a daemon
  where a command would do. Shape (c) is this with the steps collapsed and
  the daemon removed.

### (c) A few coarse host operations, each atomic under one host lock

Each host has a handful of commands. Each takes the host's own lock, reads
its own facts, acts, writes its own state file and prints a record. The
cross-host order is carried by those records. The full contract is in
section 4.

- **Disappears**: the remote loop, the eight interfaces, the lease, the
  journal, the freeze record's identity role, the stage, abort-intent and
  heads markers as separate files, the content and generation comparisons
  across time, the sidecar that says who is home while PostgreSQL is
  stopped, the `rebased` command, and the scratch runner as a new thing
  (shipping's `rehearse` already makes a writable copy in a namespace with
  no route out).
- **Remains**: the fence; the claim and the left marker; the two cross-host
  preconditions (node A may take only what node B released; node B may
  return after releasing only if node A declined); the long operation on
  node A after the point of no return, which must resume from node A's own
  facts. (Revision 2 shrinks that tail: the home adoption moves before the
  point of no return, onto node A's own copy.)
- **New failure**: (1) a host operation that dies half way leaves its host
  in that operation's in-progress state, so each state must say which of
  the rerun and the inverse it accepts (appendix A.2); (2) the records are carried by a person or a thin
  tool, and the hosts do not authenticate them: a forged record is root's
  act, outside I4 as today, and what each host enforces is its own state;
  (3) an operation run over a remote shell can lose its caller, so it runs
  as a transient unit and the caller polls.
- **Clusters**: C1 one number; C2 gone for local checks, cross-host only on
  facts that cannot be withdrawn; C3 a host lock; C4 by construction; C5
  smaller (fewer readings, all local); C6 a host state written by its own
  host; C7 host locks and the host's clock at one operation; C8 cut; C9
  real btrfs and PostgreSQL in the tests, seven contracts with code behind
  them; C10 gone.
- **Built by**: station B6b, rewritten smaller; the state move's list of writers
  and its quiescence proof reused for the seal; shipping's final and its
  private PostgreSQL; the gate, the fence and the controller (4.7).
- **Tested**: stubs for the host's commands, then real btrfs on two loop
  images with a real PostgreSQL (shipping's real tier does this today), a
  kill at every internal write of every operation; a model check of the
  operations in any order by any number of operators. **Proved**: the
  operations on scratch subvolumes on both hosts; the take inside the
  real-closure rehearsal (R6); the stop and quiescence half in window 1.
- **Windows**: window 1 unchanged. Window 2: node B's change to its site
  system leaves the window (section 4); a person typing seven commands adds
  an estimated one to two minutes; about the same 16 minutes. Not measured.

### (d) A runbook the lead executes; host-side checks only; no program

- **Disappears**: all of `switchprog`.
- **Remains**: every inherent problem, held in a person's attention: the
  order of writes (fence before act, claim last), the abort's order, the
  resume after a power cut.
- **New failure**: an error of order under a 20-minute budget; about forty
  hand-typed commands do not fit 16 minutes; nothing about it can be tested
  without hosts, and "a cut at every rename" cannot be rehearsed at all.
- **Clusters**: C3, C9, C10 gone by absence; C1, C2, C6 moved into the
  lead's head; C4 smaller only if the read-only flag is set before the
  final.
- **Built by**: nobody. **Proved**: by the window.
- **Windows**: window 2 roughly doubles (an estimate).
- **Verdict**: right about one thing: this runs once or twice, and a person
  is present. The good form of the runbook is shape (c) seen from the
  operator's chair: seven commands, each of which checks itself.

### (e) Hand the database over by its own means

A streaming standby on node A and a promotion: PostgreSQL's timeline is the
fencing token and the write-ahead position is the provenance.

- **Disappears**: the final pass, the seal, provenance for the database;
  the database's downtime falls to seconds.
- **Remains**: everything under the state that is not the database (the
  gateway's token files, the file store, the controller's records), which
  still needs a copy and its own cut; so two mechanisms where there was
  one.
- **New failure**: the stream itself. The remaining-path plan names it a
  dead end for this mission (the option is unset on both hosts, six review
  items were deferred) and cuts it.
- **Verdict**: not available on this path; it would reopen cut stations. It
  is the right frame for a later, unplanned failover.

A sixth idea was weighed and refused: let ownership travel in the snapshot
(node B writes "node A owns this at the next epoch" into the state before
sealing). It saves node A's claim write, but it makes every received copy on
node A an armed home. Today a received copy carries node B's claim and is
inert until node A's own act; that default is worth keeping.

## 4. Recommendation (revision 3, the last in prose)

**Shape (c), built from stations that exist, with the tail cut and the lead
at the keys.** It removes the three clusters that grew (C2, C3, C4) by
construction; its tests run against real btrfs and PostgreSQL before any
host is touched, which is what ends C9; and it deletes more than it adds.

Both seats reviewed revision 1 and revision 2 and both times said: adopt
with changes; the shape stands. Revision 2's own defects were in exactly
the parts it changed. Revision 3 answers them (4.9) and then stops being
prose: **appendix A is the contract.** The tables there are what station
H0 encodes and what the scratch tests are generated from. Where this
section and appendix A differ, appendix A governs and this section is
wrong. No further reading of this document settles anything; the model
check and the scratch runs do.

**The conservative option, and the working answer**: no off-host writer.
The lead runs each host command from a printed list, with the owner present
at `take`; the off-host tool only reads both hosts' status.

### 4.1 The procedure's changes against the switch design

1. **Read-only first, then the final, both inside `seal`.** The final's
   identity is fixed before node A is asked to do anything. The lead's host
   log supports it: the read-only flag did not move the generation; a
   snapshot moved the source's generation to the snapshot's generation at
   creation; a later write moved it again; a received copy's received
   identifier equalled the sent snapshot's; a writable snapshot named the
   received copy as parent.
2. **Node A adopts home on its own copy before node B lets go.** `receive`
   makes node A's writable copy W and runs the adoption on it with a
   private PostgreSQL that no unit and no network can reach.
   `cmd/vmctl/adopt_home.go:32-36`: the act changes the roles in the sites
   table of the database it is pointed at "and nothing else", and wants
   every control service stopped; none exists on W.
3. **The point of no return is one file write on node A**: its handoff file
   reading `committed(T)`. Node B's own irrevocable write is `releasing(T)`.
   They are two writes on two hosts; what joins them safely is the record
   rule of 4.3, not a shared artifact.
4. **Everything that could write the state, start a computer or rebalance
   the file system refuses on its own host's handoff file.** Three unit
   conditions read it (appendix A.5): the gate (every writer of the state),
   the controller in its site role, and the maintenance units. The site
   system carries the second and third too. No unit mask is written.
6. **Nothing can write after the final, and the read-only flag is not what
   proves it.** Measured by the lead on a host (btrfs, kernel 6.18): the
   flag can be set while a process holds a file open, and a write through
   that descriptor afterwards succeeds; and a write made just before the
   flag moves the generation only at the next file system sync. So `seal`
   **unmounts the state** after its writers stop. A plain unmount fails
   while any process holds a file, a directory or a mapping there, which
   is the kernel's own total proof and not a scan that can race. The scan
   the state move uses is run too, but only to refuse early (s0) and to
   name the holder when the unmount fails. With the state unmounted `seal`
   reaches it through a mount of the file system's top level in the
   operation's own mount namespace, where no other process can hold a
   descriptor; it syncs, sets the flag, syncs again, reads the generation,
   has the final taken, syncs and compares. The state stays unmounted;
   if a reboot mounts it again the flag is already set, so every
   descriptor opened from then on is read-only.
5. **Node B changes system after node A is home; the window program ends
   when the computers are back.**

### 4.2 Names written before the thing exists

An inverse can remove only what it can identify. So every object an
operation creates is named in that host's handoff file by a durable write
**before** it is created, by a name we choose; its uuid is added after.
Between those two writes the inverse identifies it by the chosen name and
its parent.

| Object | Made by | Its name is written | Identified by the inverse as |
| --- | --- | --- | --- |
| The final F on node B | `seal` s5 | `final_id`, minted by shipping without creating anything, in the `sealing(T)` write (s0) | the snapshot with that id whose parent is S |
| The received copy R on node A | `receive` v1 | it carries `final_id`, held in the `sealed` record stored by the `receiving(T)` write (v0) | shipping's copy of that id; never deleted, only unpinned |
| Node A's writable state W | `receive` v3 | its path, `w_path`, in the `receiving(T)` write (v0), which also checked under the lock that nothing is there | the subvolume at `w_path` whose uuid is the recorded W, or, before W's uuid is recorded, whose parent is R |
| The private PostgreSQL's run directory and namespace | `receive` v5 | `pg_run`, in v0 | by that name |
| The home system's closure on node A | built before the window; activated by `take` k7 | `home_closure`, an argument of `receive`, in v0; `take` takes no path | the recorded path; the site system to return to is `cur` and `prof`, recorded in v0 |
| The site system's closure on node B | activated by `step-down` d1 | `site_closure`, in the `stepping-down(T)` write (d0) | the recorded path |
| The left marker | `release` l1 | a fixed path; `releasing(T)` (l0) precedes it | the file at that path naming T |
| Each record | the operation that prints it | stored in the handoff write that ends the operation | reprinted from the file |
| A transient unit per operation | the command | named from the operation and T | by that name |

Nothing after `committed(T)` has an inverse, and everything `take` makes
after it derives from `home_closure`.

### 4.3 Tokens, records, first files

- **The handoff file** is one file per host in the role directory on the
  root file system: directory `0755 root:root`, file `0644 root:root`,
  because the fence runs as the PostgreSQL user. Every write is temporary
  file, fsync, rename, fsync of the directory, read back. The claim inside
  the state is written the same way.
- **Who writes the first one.**
  - Node B's `home(e)`: the host module's activation in landing G0,
    before window 1, with `layout=dirs` (section 8.3; `+w1`). The state
    move does not write a first file. `init-home` is the repair when
    activation could not write it (8.3; `+w1c`).
  - Node A's `site(0)`, and any fresh host's: the host module's activation,
    once, only when no handoff file exists **and** nothing is at the state's
    place. A host with a state but no file gets none and refuses
    everything; that is the restore case of the last bullet, not a fresh
    host. The operator never writes one.
  - A host knows its own name from the value the host module bakes into the
    installed command, the same one the gate is given
    (`nix/choir-home-state.nix:98` in lane `state-layout`), not from the
    file.
- **The token T** is the epoch the new home will hold. Only `seal` mints,
  as node B's token plus one. A restore leaves node B at T+1 in both the
  claim and the file. **Lemma, for the checker**: node B's token is never
  below node A's, a host's token never falls, and no operation returns a
  host to a state for a token it has left.
- **Identifiers**: S, the state subvolume's uuid on node B; F, the final's
  uuid (parent S); R, the received copy's uuid on node A (received uuid F);
  W, node A's state's uuid (parent R).
- **Five records**, each naming the host it is from, the host it is for and
  T: `sealed` (S, F, `final_id`, the database's control values read after
  it halted, a digest of each credential file that lives outside the
  state); `received` (F, R); `released` (F); `declined` (F); `home`.
- **Records are inputs anyone may replay**; every operation is safe against
  every record ever printed, at any time, in any order, repeated. They are
  not authenticated. That residual is sharpest on `declined(T)`: node B
  returns on it, and what makes that safe is node A's own refusal after
  printing it. A forged `declined(T)` while node A sits in `received(T)`
  gives two homes. No host can ask the other to confirm, so here the
  operator's honesty is the boundary; the runbook has the lead read node
  A's `status` before handing `declined(T)` to node B.
- **Not covered**: a host whose role directory is lost, restored from a
  backup or reinstalled. Its gate would admit at an old token while the
  other host is home. Between `seal` and `step-down` no host is restored or
  reinstalled, and the lead holds that, as a hold on the two machines, not
  a line in a checklist. A token mark on the boot partition, which a
  subvolume restore does not roll back, would close it and is not built.

### 4.4 The rule for an interrupted operation

Before a host's own irrevocable write an interrupted operation is undone,
not resumed; after it, it is resumed, not undone. So from every in-progress
state exactly one of "the same operation again" and "its inverse" is
accepted, and which one depends only on that host's file (appendix A.2).
A rerun repeats every check its first run made that can be repeated; an
operation's stored inputs (the record it was handed, the closure it was
given) are in the in-progress write, so a rerun takes none.

### 4.5 Invariants

1. An operation reads only its own host's facts and the one record it is
   handed; it contacts the other host never, except `receive`'s pull.
2. Every operation holds its host's operation lock and its host's deploy,
   move and shipping locks from first read to last write, and writes its
   in-progress state before any other effect. `status` takes no lock.
3. A handoff file moves only along rows of appendix A.2, which is total.
4. A host's token never falls; a left token is never re-entered.
5. Every operation is safe against any record ever printed.
6. A host acts on a fact about the other host only when that fact cannot
   stop being true without the acting host's own cooperation: `take` on
   `released(T)`; `restore` from `released(T)` on `declined(T)`.
7. A host writes the state only when its own handoff file says so, read by
   the gate at every start (A.5). The two hosts never both say so.
8. The final is made once per token, inside `seal`, after the read-only
   flag; `release` checks that nothing was written since.
9. Everything an operation creates is named first (4.2).
10. `restore` and `decline` are never refused by the hour or for want of
    the owner; nothing restores from `released(T)` without `declined(T)`.
11. No decision reads a log, a remembered check or the caller's clock.
12. A reading that cannot be made refuses. After `committed(T)` nothing
    re-derives provenance.

### 4.6 The model check

`internal/homeswitch` keeps its host model and its checker; `Next` becomes
appendix A as code. Lane `switch-h0` is encoding it.

- **The adversary**: any operation, on either host, at any time, by any
  number of operators, including each host's operations run on the other
  host; a bag of every record ever printed, any of which may be handed to
  any operation any number of times, or withheld; a kill before and after
  every step of A.3; a reboot of either host at every step, which boots
  what A.4 says and runs the three unit conditions; node A unreachable for
  any span. Not modelled, and said so in the test's header: a forged
  record; a host whose handoff file is lost or rolled back.
- **The properties, checked after every transition**:
  1. **Never two homes**: never both hosts with the gate expression of A.5
     true.
  2. **Always a way to one home**: from every reachable state some sequence
     of accepted operations with no further fault ends with exactly one
     home: node B if node A never wrote `committed`, node A otherwise. With
     node A unreachable after `releasing(T)` the only answer is to wait.
  3. **One lineage**: the only final of a token is the F made in `seal`;
     a host whose gate is true holds S itself or a W whose parent is the R
     received from that F; and nothing was written to S between F and node
     B's gate becoming true again. ("No acknowledged write lost" follows
     from this plus s4's unmount and the syncs of s5 and s7, which the model
     takes as given; U13 must be settled on a host before H2 starts.)
  4. **Totality**: outside the two end states no state refuses every
     operation, and no in-progress state accepts both the rerun and the
     inverse.
  5. **Nothing orphaned**: in every reachable state, every subvolume,
     pin and run directory an operation made is named in that host's file
     or was removed.
  6. **Stopped means proven stopped.** The first wording ("nothing runs
     where its condition is false") was too strong for the instant between
     a state write and the stop that follows it, and the design was too
     weak in one place (a running site controller could still start a
     computer). The property needed for safety, in four checkable parts:
     - **6a, nothing starts where false.** Every start of a writer, a
       controller or a maintenance unit, and every start of a computer by
       a running controller of either role, happens only at an instant
       when its expression of A.5 is true of that host's file. The
       computer's case is enforced at the effect: the controller holds the
       host's operation lock shared from its reading of the file until the
       machine's process exists, and every operation holds that lock
       exclusive, so a start is wholly before an operation (and visible to
       its scan) or wholly after its state write (and refused).
     - **6b, no step proceeds on an unproven stop.** Each step in A.7's
       table runs only when the named proof holds in the world, not when
       the stop was merely issued.
     - **6c, after a kill.** The one operation A.2 accepts from an
       in-progress state begins with step Q and then either establishes
       the same proof before the step that needs it or is listed in A.7 as
       needing none.
     - **6d, finished states are clean.** In every state that is not an
       in-progress state, nothing runs whose expression is false.
- **The checker must find the seats' sequences in the earlier tables.**
  Revision 1's and revision 2's tables are test fixtures and the check must
  fail on each. On revision 1: (a) seal, receive, release, decline, receive
  with the old `sealed`, take with the old `released`, B's return on the
  old `declined`: two homes; (b) take killed between the profile write and
  `committed`, node A rebooted: nothing accepted; (c) release killed after
  the left marker: nothing accepted on node B; (d) receive twice around a
  release: take refused for good. On revision 2: (e) receive killed after
  the writable copy is made, decline, receive: refused for good, and
  property 5 fails first; (f) node A with no handoff file: receive never
  accepted; (g) take's commit, a power cut, the site controller starts a
  computer, the home controller refuses: no home; (h) the gate on node A
  after `home(T)` and a reboot: refused on the marker. On revision 3
  before its last amendment, found by the check itself (lane `switch-h0`,
  427,791 states): (i) take stops the site controller, the controller is
  started again before the commit, and after the commit it starts a
  computer.

### 4.7 What each neighbouring station must provide

| Station (lane) | The contract | Where the lane stands |
| --- | --- | --- |
| **The gate and the fence** (window 1's commit: nix in lane `state-layout`, the script in lane `state-move`) | The expressions of A.5, exactly, in `ensure`, in `fence postgres` and `fence vmctl`, and two new verbs, `role site-controller` and `role maintenance`, as `ExecCondition=` of the units named there, **in the home system and in the site system**. A set read-only flag on the subvolume counts as not writable. The claim is the one marker file | `ensure` today admits only the phase `home` and reads no handoff file (`scripts/choir-state-gate:78`); `fence` reads the mount options, which do not show the subvolume's read-only flag (`:117`). The marker and the claim are already one file, `.choir-home.json` (`:23-24, :43`); the name `.choir-state-move.json` on the layout page (`HOME-STATE-LAYOUT.md:175-176`) is retired and the page corrected. Every writer requires the gate (`nix/choir-home-state.nix:24-30, 81-85`); the list includes auth, proxy, the gateway, the controller and PostgreSQL. **The site system with the two `role` conditions must be deployed on node A before window 2** |
| **The state move** (lane `state-move`, sent back once) | Callable by `seal` and `restore`: the gate's dependents in the running system, each with its type (long-running, one-shot that stays active, timer-started one-shot, timer); the proof that no process holds a file under a root open for writing or mapped writable, made fresh at each call; `init-home` in window 1. And one of: the credential files that live outside the state (`nix/choir-home.nix:416-418`) move into it in window 1's commit, or they stay and `seal` records their digests | The unit list is written out in the script (`scripts/home-state-move:178`). Its review found a proof skipped on a resume. Its masks are not used by the switch |
| **The controller for the switch** (lane `switch-controller`, sent back twice) | (1) a planned stop of every computer, asked of each site, with each answer; (2) a durable hold read by a controller starting in its home role; (3) home's first start on a former site, refusing beside a live computer; (4) the unit carries the `role site-controller` condition in its site role; (5) **every start of a computer, in either role, takes the host's operation lock shared, reads the handoff file, refuses unless `VM_START` of A.5 is true (an unreadable file refuses), and keeps the lock until the machine's process is in the process table or the start has failed and left nothing** (model property 6a) | (2) and (3) are built. The property it was sent back for, "complete means nothing will start", is still not needed, and seat 2's objection to dropping it is met at the site, not at the issuer: the site controller's unit is refused by node A's handoff file from `committed(T)`, `take` stops it and scans the process table before the commit under node A's lock, and a rerun of `take` stops and scans again. A signed instruction is valid for two and a half minutes (`internal/vmctl/site_instruction.go:45-48`) but a stopped, refused controller executes none |
| **Snapshot shipping** (lane `state-ship`, accepted, ready to land as it is) | Next station, for the switch: (1) `new-id`: mint a snapshot id, create nothing; (2) `final --id`: a pinned read-only snapshot now, only of a source whose read-only flag is set; (3) on the replica, pull a named final: send exactly it, take no snapshot, refuse an unknown id, and when it is already complete send nothing and pin it again; a partial copy is never complete; the freeze override only with a named final; (4) its private PostgreSQL callable on a named subvolume, under a given run name, with one command to run and a query to read back; (5) the two seeds | none of the five exists. Its private server already brings its own configuration file and socket (`internal/stateship/real_pg.go:195, 214-217`), so node A needs no PostgreSQL unit, and the link `postgresql.conf` into node B's store is let through (`symlinks.go:19`) |
| **The home guard** (lane `home-guard-traces`, accepted) | The total process scan and the guard's decision as a command with an exit status, callable without starting a controller; "could not scan" distinct from "none" | built as functions (`cmd/vmctl/home_services_guard.go:61`); the verb is to add |
| **The host module** | Both forced commands refuse on the freeze file; node A's follow command takes the operation lock; the role directory with the modes of 4.3; the first `site(0)`; the host's name baked into the command; the list of keys, tokens and environment files the home system needs (the activation's list at `nix/choir-home.nix:83-98` **and** the secret rows of the layout page's inventory, `HOME-STATE-LAYOUT.md:62-76`); no lease | not started |

**The checklist after the window**, each with a read-only check: the hold
lifted and each computer up; DNS; the push (main contains the commit whose
systems the hosts run); a build of main on each host gives the activated
path; `step-down`; both shipping seeds on both hosts; and only then, with
node B reading `site(T)`, the freeze files removed and the workflow
enabled. Node B's freeze file is never removed before `site(T)`: until
then its deploy user exists.

### 4.8 Facts about the hosts this design assumes

These become H1's first tests. "Repo" facts were read at the lines given.
"UNVERIFIED" facts need the host read named.

| # | Fact | Evidence |
| --- | --- | --- |
| A1 | Every writer of the state requires the gate and is ordered after it; the gate is wanted by no target and stops with the mount | repo, lane `state-layout`: `nix/choir-home-state.nix:24-30, 81-93` |
| A2 | The state's mount is `nofail` and selected by `subvol=` | repo, same lane: `nix/disks.nix:27`, `choir-home-state.nix:63-71` |
| A3 | The claim is `<state>/.choir-home.json` with site, epoch, phase; the left marker is `left.json` in the role directory | repo, lane `state-move`: `scripts/choir-state-gate:23-24, 43, 132` |
| A4 | Five home services and the controller are not restarted by a switch | repo: `nix/choir-home.nix:909, 976, 1053, 1114, 2042`; `nix/choir-site.nix:327` |
| A5 | Stopping the controller leaves Firecracker processes alive | repo: `nix/choir-site.nix:390` (`KillMode = "process"`) |
| A6 | A site's controller starts a computer only on home's signed instruction | repo: `internal/vmctl/site_mode.go:27-33` |
| A7 | A home unit runs a copied binary when one is present, the store's otherwise; the pointer sync reads each unit's `ExecStart` from the running systemd | repo: `nix/choir-home.nix:353-363`; `scripts/node-b-sync-service-pointers:138-148` |
| A8 | The home system's activation makes any key it does not find | repo: `nix/choir-home.nix:83-98` |
| A9 | The gateway may take eleven minutes to stop | repo: `nix/choir-home.nix:2060` |
| A10 | Checkpoint settling is a timer-started one-shot that does not stay active | repo: `nix/choir-home.nix:1259-1264` |
| A11 | Node B's name is not set in its site options today | repo: `nix/choir-site.nix:142-147` |
| A12 | Node B's bootloader is GRUB on EFI | repo: `nix/node-b.nix:271-273` |
| U1 | `systemctl stop` of the gate stops every unit that requires it, PostgreSQL after its clients, and a later timer start fails at the gate | UNVERIFIED: a NixOS test machine with the gate and three dummy writers (K6) |
| U2 | A unit whose `ExecCondition` fails is skipped, not failed, and a `switch-to-configuration` that meets one still exits 0 | UNVERIFIED: the same test machine |
| U3 | **Settled false, measured by the lead** (btrfs, kernel 6.18, scratch subvolumes). The read-only flag can be set while a file is open for append, and a later write through that descriptor succeeds and is in the file; the flag stops only new opens for writing. A write just before the flag left the generation unchanged when read at once; after `sync` and a file system sync it had moved, then stayed for 35 s. The flag itself did not move it. So the design relies on neither: s4 unmounts, s5 and s7 sync before every generation reading | measured |
| U4 | A write to a sibling subvolume, synced, does not move this subvolume's generation: **measured true**. A balance: UNVERIFIED (K3); s0 refuses while one runs and the maintenance condition stops one starting | half measured |
| U5 | On node A nothing is mounted at the state's place and PostgreSQL is not active: **measured**. That its configuration can carry the host module's units: UNVERIFIED, read its private configuration | partly measured |
| U6 | On node A `/var/lib/go-choir/services` lists nothing, not even a pointer for the controller: **measured**. So v0's and k2's "no pointer for a home service" hold today, and k8's sync makes the first ones | measured |
| U7 | Node A's bootloader, and what an interrupted switch leaves | UNVERIFIED: two option values; a power cut in the rehearsal (K9) |
| U8 | `vmctl adopt-home` runs against a private server over a socket with no credential file | UNVERIFIED: scratch, in H3 |
| U9 | On the live database no placement names node B and node A's site row is active, so the adoption is not refused | UNVERIFIED: two read-only queries on node B (the read-only `check` runs them) |
| U10 | A transient unit running `take` survives the switch it starts | UNVERIFIED: the rehearsal (K7) |
| U11 | A switch into the site system on node B stops the home units it no longer declares and starts the controller in its site role | UNVERIFIED: a NixOS test machine; then the rehearsal |
| U12 | Starting the gate's long-running dependents and timers by list brings home up as a boot does | UNVERIFIED: scratch in H2; window 1 does it for real |
| U13 | A plain unmount fails while any process holds a file, a working directory or a mapping under the mount; the flag can be set and a snapshot taken through a top-level mount in a private namespace while the subvolume is mounted nowhere; systemd does not mount the state again by itself after s4 | **SETTLED in part** (lead, scratch btrfs on the site host, kernel 6.18): the unmount fails "target is busy" (exit 32) with a process holding an open file under it, and with one whose working directory is under it, and succeeds with no holder; with the subvolume mounted nowhere, setting the flag and a read-only snapshot through the parent path both succeed. A holder that has only a shared writable mapping (descriptor closed) also makes the unmount fail (exit 32). With the flag then set and S0 taken, a write through that mapping did not land: the process died of a bus error at the write, the difference S0 to S1 was empty and S1's bytes were unchanged. So the flag refuses a mapped write, unlike a write through a held descriptor; a mapped writer of home's embedded databases left running past the flag crashes and does not corrupt, one more reason the stop proof (s2, s4) comes before the flag. **Not measured**: a page dirtied in the mapping before the flag and written back after it. The design covers it without the measurement: s4's unmount proves no mapping exists before the flag, and if one did, s5 syncs before the flag and again before reading the generation, and s7 reads it again after a further sync, so a late write-back moves the generation and `seal` refuses. **Corrected by a later measurement (`+w1e`)**: a unit in its own mount namespace keeps the mount, and may hold a file, after the host's unmount has succeeded. So s4's unmount proves "no holder in the host's namespace" only; the holders of other namespaces are found by `w_quiet`, read over every process (A.8), which s4 also runs, and the kernel evidence for `seal` remains s7's generation equality. Also not measured: systemd mounting the state again by itself, before H2 |
| U16 | The file system's difference between two read-only snapshots names every change under a tree (section 8, m10) | **SETTLED in part** (same place): after S0, a write through a descriptor held from before S0, a delete and a rename, then S1; the incremental send without data, dumped, printed an extent update for the written file, the unlink, and the link and unlink of the rename; a pair with no change between printed nothing but the snapshot, time and end lines. A write through a shared writable mapping, with no flag and no sync, is named too (the snapshot flushes the page). **Not measured**: a change of mode or extended attribute only; a write of identical bytes |

### 4.9 The reviews, item by item

"F" numbers are section 5's. "A" numbers are appendix A's.

**Review of revision 2.**

| Review item | The change | Pinned by |
| --- | --- | --- |
| Seat 1, 1 and seat 2, B6: the gate asks for a move marker that nobody writes on node A; the "or" clauses are ambiguous; `home` does not check the claim | **Adopted.** One boolean expression with explicit grouping (A.5). The marker is the claim, one file, as the built gate has it; node A's is written by `receive` v4. Mount, writability and the claim's site sit outside the disjunction; every branch names the claim's epoch and phase | F54, F18 |
| Seat 1, 2: the pointer sync runs before the units exist; a rerun from `committed` has no closure path, leaves the site controller up, and checks the controller too early | **Adopted.** `home_closure` is recorded in v0; the sync runs after activation (k8) and its copies are compared with the closure's binaries (k9); activation is skipped only when the running system and the profile are both the closure (k7); every run of the post-commit part stops the controller first (k6); the controller is outside k9 | F55, F56, F53 |
| Seat 1, 3 and seat 2, B1: W has no name; `decline` cannot delete it; node A wedges | **Adopted, as a class** (4.2): every created object is named first. W's path is in v0, its uuid in v3; `decline` identifies it by uuid or, before that, by path and parent R (n2); `take` re-checks it (k1) | F49, F38, property 5 |
| Seat 1, 4 and seat 2, B2: node A's first handoff file is nobody's job; modes; how a host knows its name | **Adopted** (4.3): the host module's activation writes `site(0)` once; modes fixed; the name is baked into the command | F50, F51 |
| Seat 1, 5: restore's "each is active" fails on timer-started one-shots; units that hold or rebalance the state are not gate dependents | **Adopted, differently from the smallest change offered.** `restore` starts and checks only long-running units, one-shots that stay active, and timers (r5). Readers are not stopped: with the read-only flag first, only a writable open file matters, and the proof asks exactly that (s3). The rebalancer and the other maintenance units refuse on the handoff file (A.5) instead of joining the gate, because they also exist in the site system, where there is no gate | F57 |
| Seat 2, B3: a rerun from `committed` skips the stop and the scan; the site controller boots after a power cut | **Adopted.** The site controller's unit refuses on the handoff file from `committed(T)`, in the site system too (A.5); the post-commit part repeats the stop, the scan and the guard on every run (k6). A computer found alive after the commit is exit 4 with its process named: stopping it is the forward repair | F52, F53 |
| Seat 2, B4: auth and the gateway are not fenced; the credential outside the state is a "should" | **Answered with evidence, and adopted.** Auth, proxy and the gateway are gate dependents (A1), so `seal` stops them; what still listens on 443 is the edge with nothing behind it. `seal` refuses unless each named writer is among the gate's dependents (s0). The outside credential files are either moved into the state in window 1 or their digests ride in the `sealed` record and `receive` refuses on a difference (s6, v0) | F58 |
| Seat 2, B5: "who holds home" is checked after the services start, with no repair | **Adopted.** The adoption's read-back is in `receive` (v5); `take` proves W untouched since (k1, by generation); the post-commit read (k10) has a forward repair: stop the services, adopt again on the running database, read again. The old F26 is rewritten to match | F59, F26 |

All eleven blocking items (seat 1's five, seat 2's six) are adopted; two
by a different mechanism than the one offered, as the rows say.

The notes of that review: taken are the reprint of `received(T)` and the
refusal of a different `sealed` record; stored inputs for reruns and "no
record at `site(T)`"; the closure check for the follow user before the
commit (k2) and the fuller key list (4.7); the re-pin on a repeated pull;
the site controller started again when `take` stops before the commit
(now by `decline` from `taking(T)`, u1); the tmpfiles rule in r1; the freeze order; the token lemma; the
forged `declined` stated where it bites; property 3 replaced; the
(`committed`, claim `home`) pair in A.5; the wrong-host tests; the claim's
atomic write; the site closure's mounts in `step-down` (d0); trace (a)
without the deleted operation's name. **Not taken**: seat 2's token mark
on the boot partition, which is named in 4.3 as the closure of an accepted
residual and not built for a switch done once; and seat 2's view that the
controller's drain property must stay, which is answered at the site (4.7)
because that is where the reviews of that station said it can be enforced.

**Review of revision 1** (unchanged in substance; the pins are renumbered
where the operations moved).

| Review item | The change | Pinned by |
| --- | --- | --- |
| Seat 1, 1 | the commit is the handoff write; `take` accepted in `committed` whatever runs; reprint at `home` | F19, F16, F15 |
| Seat 1, 2 | adoption in `receive`; the site controller stopped; executables checked; the controller restarted | F25, F26, F27 |
| Seat 1, 3 | `releasing(T)`; one `restore`; `release` unmounts nothing (since the amendment `seal` does, at s4, where `restore` is the one way on); the mount check | F14, F12, F11 |
| Seat 1, 4 | an interrupted seal is undone, never resumed | F13 |
| Seat 1, 5 | the final in `seal`; a named pull; `receiving` left by `decline`; `take` re-checks | F31, F32, F33, F34 |
| Seat 1, 6 | no masks | F23, F24 |
| Seat 1, 7 | 4.7; every operation takes the locks | F43 |
| Seat 1, 8 | refusals before the commit; the claim at T−1; hosts in records; no `decline` in `site` | F28, F29, F36, F7, F9 |
| Seat 2, B1 | tokens never fall; `declined(T)` final | F2, F3, F9 |
| Seat 2, B2 | one expression | F18, F19, F20 |
| Seat 2, B3 | in part: the file is the boundary; no fixed fallback boot entry | F19, F21 |
| Seat 2, B4 | the heads digest deleted; control values after the halt | F36 |
| Seat 2, B5 | in part: nothing restores without `declined(T)`; the word-of-an-operator override refused | F22 |
| Seat 2, B6 | the tables are the contract; undo before, resume after | F10, F11, F15, F4 |

### 4.10 Build order

Each station is one builder and one review. "Scratch" is real btrfs and a
real PostgreSQL on loop images or scratch subvolumes, with its own role
directory and unit names, touching no real state. Everything down to H4
is proved in scratch before either window.

| # | Station | Depends on | Proved in scratch by |
| --- | --- | --- | --- |
| H0 | Appendix A as code and the model check of 4.6, with revisions 1 and 2 as failing fixtures | nothing; pure Go; in progress in lane `switch-h0` | the check |
| H1 | The handoff file and the claim's writer, the records, the lock, `status`, `init-home`; the tests of 4.8's repo facts | H0's names | cut and torn writes on a loop image; `status` under a held lock |
| G1 | The expressions of A.5 in the gate script and as unit conditions in both systems | H1's format | a NixOS test machine: every row of F54, and U1, U2 |
| S1 | Shipping's five verbs | shipping landed | its real tier |
| H2 | `seal`, and `restore` from `sealing` and `sealed` | H1, G1, S1, the state move's list and scan; **U13 settled** | a scratch state with dummy writers on the test machine; kill and reboot at every step |
| H3 | `receive` and `decline` | H1, S1 | two loop images; then scratch subvolumes on the two hosts (settles K1, U8) |
| H4 | `release`, `restore` from `released`, `take` through k5 | H2, H3, the home guard's verb | the same; every record into every state |
| H5 | `take` from k6, and `step-down` | H4, the host module's closures | not in scratch: the real-closure rehearsal |
| H6 | The after-window checks and the printed runbook | H5 | read-only, against the rehearsal |

The claim for the ledger, for the lead to enter before H0's review: the
model check finds all eight traces of 4.6 in the two fixtures and none in
appendix A; and the reviews of H2 to H4 with their scratch runs return no
blocking finding in clusters C2, C3 or C4.

### 4.11 What is kept, changed and deleted

The B6b lane is not on main, so "deleted" means not landed.

| Thing | Fate |
| --- | --- |
| `switchprog/program.go`, `guard.go`, `commands.go`, `owner.go`, `journal.go`, `deps.go`, the lease, the fakes and the three test files (about 3,000 lines and 73 tests) | **Deleted as code; the tests kept as the list of section 5** |
| `switchprog/facts.go` | **Changed**: the lineage checks move into `seal`, `release`, `receive`, `take` |
| `cmd/home-switch` | **Changed**: the host-side command and a read-only view of both hosts |
| The preflight's checks (P1 to P16) | **Kept** as a read-only `check`. A passed check licenses nothing |
| `internal/homeswitch/model.go` and the checker | **Kept**, with the adversary of 4.6 |
| `internal/homeswitch/next.go` | **Changed, smaller**: appendix A |
| The stage, abort-intent and heads files; the freeze record as identity; the sidecar for who is home; the credential copy; unit masks; node A's left marker; the throwaway adoption copy; the name `.choir-state-move.json` | **Deleted** |

## 5. The failure list, before any code

Each is a test. "Kill" is a kill before and after every step of A.3;
"reboot" a restart of the host at each. F10, F11, F12 and F54 are
generated from appendix A, not written by hand.

**Tokens and records**

- F1. An operation naming a token other than the host's is refused, except
  the rows of A.2 that say otherwise.
- F2. Seal, receive, release, decline; then `receive(T)` with the old
  `sealed` and `take(T)` with the old `released` are refused; node B
  restores with `declined(T)`; one home.
- F3. Every record ever printed, into every operation in every state of
  both hosts, repeated: only A.2's rows accept. Expected-accepted, and
  safe: an old `sealed(T)` into `site(T)` after a cleared receive.
- F4. A second attempt after an abort at any point reaches `home` on node
  A with a higher token. After a restore the file's token and the claim's
  epoch are one number; a rerun does not raise it.
- F5. A handoff file missing, torn, unparsable or naming another host
  refuses every operation but `status`, and all three unit conditions.
- F6. Power cut after the temporary file, the rename, the directory sync,
  for every handoff write **and every claim write**: old or new, never a
  third.
- F7. A record from or for another host is refused.
- F8. No decision changes when the host's log is deleted.
- F9. `decline` in `site` is refused. In `receiving` it prints nothing and
  ends in `site(T)`; then `receive(T)` is accepted. From `declined(T)`,
  `receive(T)` is refused and `receive(T+2)` accepted.

**The tables**

- F10. For every row of A.2 the real command does what the row says.
- F11. Kill at every step: the one operation A.2 accepts next succeeds;
  the other is refused.
- F12. Reboot at every step: what boots, mounts and runs is A.4's row;
  then F11's continuation succeeds.
- F13. `seal` killed after the writers stopped: `seal` refused, `restore`
  brings home back.
- F14. `release` killed before and after the left marker: the rerun, with
  no record handed in, completes; `restore` without `declined(T)` refused.
- F15. A finished operation run again prints the identical stored record;
  `receive` in `received(T)` reprints `received(T)` and refuses a `sealed`
  record that differs from the stored one.
- F16. `take` in `home(T)` reprints `home(T)`; `step-down` in `site(T)`
  exits 0 and prints the state, there being no record.
- F17. `status` answers while an operation holds the lock for minutes.

**The point of no return**

- F18. As F54, for the two fence verbs.
- F19. Kill and power cut around k5. Before: `decline` succeeds; `take`
  again needs the flags and the record. After: `decline` refused; `take`
  proceeds whichever system runs.
- F20. Node A booted by hand into the home system in `received(T)`:
  nothing starts on W.
- F21. Power cut during k7 leaving the profile and the bootloader
  disagreeing: `status` prints what it can read and "unknown" for the
  rest; after a boot into either system `take` completes.
- F22. `restore` from `released(T)` without `declined(T)` refused, node A
  reachable or not; no flag changes it.

**The operations as systemd and NixOS acts**

- F23. Stopping the gate stops every dependent, a timer-started one-shot
  in mid-run included; a later start by a timer, a socket, a path unit or
  a person fails at the gate.
- F24. No mask in any unit search path after any operation.
- F25. A site-role controller running at `take` is stopped before k5.
- F26. The adoption's read-back in v5 names node A; W's generation at k1
  equals the one recorded at v6; a W written in between refuses `take`.
- F27. After `take` the controller's health line says home; a controller
  process of either role left by a reboot is replaced (k12 restarts).
- F28. `take` refuses before k5, writing nothing, on each of: a missing
  key, token or environment file (each one); a credential digest that
  differs; the closure missing, unrooted, not a home system or declaring
  the follow user; a pointer for a home service already present; too
  little room; a virtual machine process; a scan that could not be made;
  the guard saying no; a running system or profile other than recorded; no
  freeze file.
- F29. The follow user is absent at k13 and the deploy user at d3;
  `status` reports both from facts on every call.

**Check and act, provenance**

- F30. A process holding a file open under the state when `seal` runs:
  found by s0's scan, exit 3, nothing changed. One that opens a file after
  s0 and still holds it at s4: the unmount fails, exit 4, the holder is
  named, the file reads `sealing(T)`, and only `restore` is accepted.
- F31. A write between s5 and s6 (the flag flipped by hand through another
  mount) leaves `seal` not finished at s7.
- F32. `receive` twice, and by two operators at once: no second snapshot
  of S on node B.
- F33. Superseded by F49.
- F34. `take` refuses when R is missing, unpinned or writable, when W's
  uuid or parent differ from the file's, or W's claim is not node A,
  `promoting`, T.
- F35. `release` refuses when S is writable or its generation moved; it
  checks the named F.
- F36. `receive` refuses a copy whose claim is not node B, `quiesced`,
  T−1, or whose control values differ from the record's.
- F37. An older received copy on node A is neither used nor a reason to
  refuse.
- F38. `decline` deletes only the subvolume n2 identifies, unmounted and
  unheld; anything else at `w_path` is exit 4 and named; R is never
  deleted and is unpinned only after W is gone.
- F39. Shipping's `final` refuses a writable source; the pull refuses an
  unknown id and the override without one; a repeated pull pins again; a
  partial copy is never complete.

**Two writers, unknown, guards, the tail, the tests**

- F40. Two invocations of one operation, and every pair of operations on
  one host at once, at every kill point of the first.
- F41. The model check of 4.6 with its eight required failures.
- F42. Each reading of each step made to fail in turn: refused or not
  finished, never done.
- F43. `seal` refused during a deploy, a move, a shipping pass or a
  balance, without the freeze file, and in the excluded hours by node B's
  clock; `restore` and `decline` run in those hours without the owner and
  wait for the locks.
- F44. `take` crossing k5 without both flags is refused; a rerun in
  `committed` needs neither.
- F45. The after-window check: "pushed" only when main contains the commit
  whose systems run; the seeds on both hosts; "ready to unfreeze" only at
  `site(T)`.
- F46. Every case that can run in scratch does; a stub-only case is listed
  as unproved.
- F47. A deliberate break of each precondition and of the lock fails a
  named test.
- F48. An operation whose shell drops completes or stops at a step
  boundary; `take` survives its own activation.

**Added by the review of revision 2**

- F49. `receive` killed before and after each of v1 to v5, then `decline`:
  W is gone whether or not its uuid was recorded, the private server and
  its run directory are gone, R is unpinned, the file reads `site(T)`, and
  `receive(T)` then succeeds. The same with `adopt-home` made to refuse.
- F50. A fresh host's first activation writes `site(0)` once and never
  again; a host with a subvolume at the state's place and no file gets
  none, and refuses.
- F51. The fence, run as the PostgreSQL user with its unit's sandbox,
  reads the handoff file.
- F52. Power cut right after k5: the site system boots, its controller's
  unit is skipped by its condition, a signed start instruction delivered
  then starts nothing, and `take` completes.
- F53. `take` run again in `committed` stops the controller, scans and
  asks the guard before anything else. A planted virtual machine process
  gives exit 4 naming it; after it is killed `take` completes.
- F54. The three expressions of A.5 against every combination of their
  inputs (the truth table is generated). Named rows: node A after
  `home(T)` and a reboot is admitted; (`committed`, claim `home`) is
  admitted; (`home`, claim at another epoch) is refused; a set read-only
  flag is refused though the mount says `rw`.
- F55. The pointer sync runs after activation and never before; a copied
  binary that differs from the closure's is replaced and its unit
  restarted.
- F56. A rerun with the profile at the closure and the running system not:
  k7 activates again. The controller is not among k9's units.
- F57. `restore` starts no timer-started one-shot and waits for none. In
  every state but `home` and `site` the maintenance units' condition
  refuses; a balance cannot start while node B is sealed.
- F58. `seal` refuses when a named writer is not among the gate's
  dependents. A credential file changed on node A after the seal's digest
  refuses `receive` and `take`.
- F59. With the sites row flipped back by hand after k5, k10 repairs it
  and `take` completes.
- F60. Each of node B's four operations on a host in node A's states, and
  each of node A's three on a host in node B's states: refused by A.2.
- F61. `step-down` refuses a closure that mounts the state, lacks the
  site controller's condition, or declares a home unit or the deploy user;
  its rerun takes no record.
- F62. `take` refused in k0 to k2 changes nothing. Stopped at k3 or k4 it
  leaves `taking(T)` with the controller down and unstartable; `decline`
  starts it and returns to `received(T)`, from which `take` is accepted
  again. The model's trace (i): a start of the site controller between k3
  and k5, by a timer, a person or a unit restart, is skipped by its
  condition.
- F63. A process that holds a descriptor open for append across the
  read-only flag and writes after it (the lead's measured case): with the
  state mounted this cannot reach s5, because s4's unmount fails first;
  the test also sets the flag by hand on a mounted scratch copy and shows
  the write landing, so the reason for s4 stays visible.
- F64. A write made just before s4 and not yet synced: s5's first sync
  commits it before the flag, G1 is read after the second sync, and F
  holds the write. With the syncs removed (a mutant) the generation read
  at s5 differs from the one at s7 and the test fails.
- F65. `receive` whose private server left a process holding W, or an
  unsynced write behind it: v6 refuses to record a generation; `take`
  after a write to W that was not yet synced at k1 is refused.

Window 1 (`+w1e`, section 8). Each names the review item it answers:
r1 and r2 are the two reviews of the state move's code, d and d2 the two
reviews of this section's design; s1 and s2 the seats.

- F66. (r2 s1.1, r1 s1.5) The live configuration, with the edge, the
  search service and the resolver naming the old directory only as
  inaccessible paths or environment files: `move-state` does not refuse.
  The program holds no list of units and scans no unit file.
- F67. (r2 s1.2, r1 s2.B1, r1 s1.3) A timer-driven one-shot, a balance, a
  socket-activated or failed service, inactive at m1: its timer or socket
  fires during the copy. The gate refuses each start. A socket left
  failed by refused starts is reset and started by m13.
- F68. (r2 s1.3, r1 s2.B2) Between any two steps the host reboots, systemd
  reloads, or an activation runs: in `moving(e)` and `unmoving(e)` no
  writer starts, and the names stay empty immutable directories. Nothing
  that holds is a link or a cached state.
- F69. (r2 s1.4, r2 s2.5, r1 s1.1, d s1.1) Kill after every step of m0 to
  m18 and x0 to x6, with a reboot or not: exactly one of `move-state` and
  `unmove` is accepted, it begins with Q and its own proofs, and ends in
  `home(e)` of one layout. Before m12 nothing has been written on W by a
  writer, and `unmove` returns the old layout whole.
- F70. (r2 s2.1, r1 s1.4) `status` and every refusal of m0 change nothing
  on the host. A kill inside m4 leaves the top level mounted only in a
  namespace that died with the process.
- F71. (r2 s2.2, d s1 nb6) After m8 the key files are inside the file
  store's tree in W under today's names, and m14 reads the same digests
  through the mounted name. An activation that runs while nothing is
  mounted at a name can make no key there: the directory is immutable.
- F72. (r2 s2.3) A healthy home that deletes log segments and consumes
  mail after m13: m14 passes. No check counts files in a live tree.
- F73. (r2 s2.4) A tree that cannot be listed, a `find` that fails, a
  sample of zero files: exit 4 at that step, never a pass.
- F74. (d s2.3) A process in another mount namespace holds a bind of an
  old tree and no descriptor: m3 names the mount, read from that
  process's own mount table under the set-aside name, and refuses. One that
  holds a descriptor is named by m3; one that m3 missed and that writes
  after S0 is named by m11's difference, and after S1 by m15's.
- F75. (d s2.2) A subvolume nested under a tree, or one under the two
  parent directories that the table does not name: m0 refuses, naming it.
  The legacy store that is a subvolume today is named as staying, and the
  move neither copies nor touches it.
- F76. (d s2.5) A tablespace link, a `pg_wal` link, or any link in a tree
  whose target is outside it: m4 refuses on S0, before any server starts.
- F77. (d s2.4, d s1.2) After m2, and after the commit: a generation from
  before G0 chosen at the boot menu, a unit with a compiled-in old path, a
  script body that names one: each fails at its first create in an empty
  immutable directory, or on a tombstone, and writes nothing. After m18 no
  generation from before G0b is in the profile or the boot menu.
- F78. (d s1.3) A push to main at any point: in an in-progress state the
  deploy's check refuses before switching; in a finished state the same
  closure starts on whichever layout the file names. No closure is built
  for a layout.
- F79. (d s2.1, d s1 nb4) G0a on a host where activation cannot write the
  first file, or finds a torn or foreign one: the deploy's health check
  fails and rolls back; no writer was restarted, because none requires
  the gate yet. `init-home` writes the file when the old layout is proven
  in place and refuses otherwise. G0b is refused by the deploy's check on
  a host whose gate would be false.
- F80. (d s2.6) `home(e)` of layout `subvol` with W not mounted or the
  claim unreadable: no maintenance unit runs; `move-state` is accepted,
  runs m13 and m14 and exits 4 naming the cause.
- F81. (d s2 nb3) A file with an extended attribute, an access list or a
  capability: present and equal in W, compared by m7.
- F82. (d s1 nb5) A change of the gate's script in a later deploy restarts
  no dependent.
- F90. (d2 s2.1) Kill between every exchange and its flag in m2, then a
  boot of the default system and of a generation from before G0 that
  writes at every name: `unmove` ends in `inplace`, or, where the old
  generation wrote into an unflagged stand-in, exits 4 naming it. No name
  is ever absent.
- F91. (d2 s2.3) A deploy that begins while `move-state` runs waits on
  the lock; one that holds the lock makes m0 wait. A later closure with a
  changed gate program restarts neither the gate nor any dependent.
- F92. (d2 s2.4, nb6) A subvolume made under a tree after m0 and before
  m1's stop ended; a file with a second name outside the copied set:
  refused at m4 and m0.
- F93. (d3 s2.B1) After G0a: the gate is true on the old layout by hand
  and after a boot. After G0b's deploy: the gate was not restarted and a
  tree rule's effect is present.
- F94. (d3 s1.B1) A deploy while the file is in an in-progress state:
  the wrapper exits non-zero at once and the floor has not moved; the
  rerun of the operation gets the lock. A killed operation's children do
  not hold the lock.
- F95. (d3 s1.B2, HZ1) PostgreSQL with the gate down, on the default
  system and on a generation from before G0, at a bare immutable
  directory: no cluster is made. A tmpfiles rule from any module naming
  a tree fails the build.
- F96. (d3 s1.B3) The gate's mounts show in the host's mount table and
  in a dependent started after it.
- F83. Build time (d s1.2c, d s2.7): a unit granted a tree, a parent of a
  tree or a path under one, by its settings or in the text of a script it
  runs, that does not require the gate, fails the evaluation; so does a
  writers entry naming no unit, and a unit that only reads a tree and is
  not ordered after the gate. The check reads each unit's effective
  settings after every module, PostgreSQL's included. The fixture has one
  unit of each kind.
- F84. (d2 s1.B1) One copy of the handoff file torn or lost, in every
  state: nothing changes. Both lost under the old layout: `init-home`.
  Both lost after the commit: `restore-handoff` from the copy inside W;
  `init-home` is refused. Both lost in `moving` or `unmoving`: both
  refused, and the refusal says the repair is the owner's.
- F85. (d2 s1.B2) PostgreSQL's unit, with the state directory its module
  declares, starts on the mounted name under both layouts; a generation
  from before G0 cannot make a new cluster in the immutable directory.
- F86. (d2 s1.B3) A boot and a system switch with the gate down and with
  it up: the general tmpfiles run names no tree and succeeds; the rules
  unit applies the tree rules after the gate, and the subdirectories, owners
  and modes they make are present in W.
- F87. (d2 s1.B4) The backup with nothing mounted at a tree's name, and
  with a tombstone at a record's: it refuses and reports failure; with
  the mounts it stores the trees' contents, shown by a restore listing.
- F88. (d2 s1.B5) A deploy by the service-pointer path in an in-progress
  state restarts nothing: `DEPLOY_OK` is the program's first act.
- F89. (d2 s1.N3, the lead's measurement) A unit that kept the state's
  mount in its own namespace after the host unmounted, holding a file:
  `seal` s4 and `unmove` x2 name it by `w_quiet` and do not go on. With
  every writer running on W, m15's two scans of the set-aside trees pass
  (d3 s2.B2). The computers' machine processes in the controller's group are
  listed at m1 and are not a refusal.

## 6. What stays unknown, and the smallest test of each

| # | Unknown | Smallest test | Who |
| --- | --- | --- | --- |
| K1 | Does node B receive an incremental stream made on node A against a snapshot node B itself made? | the lead's script with the two ends on the two hosts; H3 repeats it through the commands | lead, H3 |
| K2 | Settled by measurement (4.8, U3): a write just before the flag moves the generation only at the next sync; the flag alone does not move it. A flip and back with no write: still unmeasured, and nothing rests on it | | |
| K3 | Is the generation moved by a sibling subvolume's writes or by a balance? | the log's readings under both | lead |
| K4 | Do shipping's snapshot and standing checks accept a read-only source? | one case in its real tier | S1 |
| K5 | Settled by measurement (4.8, U3): the flag does **not** refuse a writer that already holds an open file. Hence s4 | | |
| K6 | Does stopping the gate stop its dependents in a clean order, and does a later start fail there? | the test machine of G1 | G1 |
| K7 | Does a transient unit running `take` survive its switch? | the rehearsal | H5 |
| K8 | Does a start by list after `restore` equal a boot? | scratch in H2; window 1 | H2 |
| K9 | Node A's bootloader, and an interrupted switch | two option values; a power cut in the rehearsal | lead, H5 |
| K10 | How long are `seal`, `receive` with its adoption, and `take`? | scratch copy of the state on node B; the rehearsal | lead, H5 |

The rest of what is assumed about the hosts is 4.8's list.

## 7. The owner's questions, with the working answers

The lead has taken these as the working answers.

| # | Question | Working answer |
| --- | --- | --- |
| 1 | May the lane of the program on fakes be dropped? | Yes; kept as an archive until the switch is done |
| 2 | Who drives window 2? | The lead types seven host commands and carries five small records; the off-host tool only reads |
| 3 | May node B stay in its home system, its writers refused by the gate, until node A is home? | Yes |
| 4 | If node A is unreachable between node B's release and node A's commit? | Node B waits. No command returns it without node A's `declined` record |
| 5 | A real `seal` and `restore` on the live home as a rehearsal? | Only inside window 1 and only if H2 has landed; window 1 is never delayed for it |
| 6 | Where must the owner be present? | At `take` |
| 7 | What is held by the hour? | `seal` only, by node B's clock |
| 8 | No host is restored or reinstalled between `seal` and `step-down`? | Yes; the lead holds both machines |
| 9 | New: the site system with the two unit conditions must run on node A before window 2, which is one more deploy to node A. Accepted? | Yes; it rides the host module's landing |
| 10 | New (`+w1g`): the computers' disk images stay on the root file system in window 1. Does "a movable home" need them? | No: in window 1 it means the state of home's services; the computers move by the mover, as today |

## 8. Window 1 as a host operation (`+w1e`)

The state move (lane `state-move`, sent back twice) holds writers down
with a list of units and a link per unit; its blocking findings are the
class of section 1. Window 1 is instead one more operation on node B,
held by the same gate as the switch, in the same model.

Two frame changes came from the design reviews. First: **the layout is
data, not configuration**; one closure serves both layouts, a deploy
never changes the layout and the move never changes the system. Second,
after the review of the form that reached the trees through a view of
links: **the names do not change.**

### 8.1 Two frames, and the choice

Both keep "layout is data". They differ in how a unit reaches a tree.

- **Frame A, a view of links.** Units name trees through links the gate
  retargets; a tombstone file stands at each old name.
- **Frame B, mounts at the old names.** At each old tree name stands an
  empty directory with the immutable flag, and under the new layout the
  gate bind-mounts the tree from the state subvolume over it. Under the
  old layout the real directory is at the name and the gate mounts
  nothing there.

What each needs changed in the repository, counted from seat 1's list:

| | Frame A | Frame B |
| --- | --- | --- |
| The eight values of the paths module | all eight, to links | two (the two record directories, below) |
| Writers' state-directory settings (`nix/choir-home.nix:928`, `:1065`, `:1136`, `:1318`; `nix/choir-site.nix:403`) | five removed | none |
| PostgreSQL's directory and the state directory its module declares | forced through a link, against the module | none |
| tmpfiles rules on trees (`nix/choir-home.nix:2635-2665`, fifteen) | removed, and an owner found for what they made | moved (37 on node B, from every module) to one file that the rules unit applies after the gate |
| Hiding of trees from other units by name (`:395-424`) | re-pointed | none |
| Grants of the parent directory (`:2124`; `nix/choir-site.nix:407`) | replaced, unit by unit | none |
| The backup's paths (`nix/node-b.nix:174-179`; `scripts/off-host-backup.sh:208-210`, `:260`, `:267`) | resolved through links; what the backup tool stores for a link is unmeasured | one check added |
| New rules for the build-time check | six | two |
| Unmeasured facts it rests on | the databases through a link; the backup tool on a link | a parent grant over the mounts (U20) |

Frame A put a new name in front of every reader and writer, and each one
that still used the old name was a finding: four of seat 1's five. Frame
B changes no name, so a reader that the design never heard of keeps
working after the move, and with the gate down it finds an empty
directory it cannot write. **Frame B is chosen.** The view, the ban on
state directories, the prefix rule and station V1 are deleted.

Measured for it by the lead (scratch btrfs on the site host): in an
immutable empty directory, as root, creating a file, mkdir, rmdir and
renaming it away are refused; a bind mount over it succeeds; reads and
writes through the name land in the mounted tree; a strictly protected
unit granted the name works; a snapshot of the subvolume works while
mounted. Two behaviours the design is built on:

- A unit started **before** the gate's mount does not see it: its write
  is refused. So every dependent is ordered after the gate, and one that
  is not fails closed and loudly.
- A unit running **with** the mount keeps it in its own namespace after
  the host unmounts, and the host's unmount succeeds even while that unit
  holds a file. **So an unmount in the host's namespace proves nothing
  about another namespace.** Every scan of A.8 reads every process, in
  every namespace, here and in the switch (`seal` s4, A.7; `+w1e`).

What frame B costs, plainly:
- **The records that are single files** (three of the gateway's in the
  parent directory, eight of the controller's beside the computers'
  images) are replaced by rename, and a file cannot be a mount point for
  that. They get two directory names, `gateway-files` and
  `vmctl-records`, set once in the paths module in G0b. Under the old
  layout each name is a **symbolic link** to the directory the files live
  in today, so the files do not move, a rollback of G0b needs no repair,
  and the gate mounts nothing under the old layout. m2 exchanges each
  link for a mount point like any tree, and under the new layout the gate
  binds the state's directory there (`+w1g`). A bind of today's directory
  onto the name was the earlier wording and is rejected: the source is an
  ancestor of the mount point, so every walker (the backup, the meters,
  the sweeps) would meet the parent's whole content a second time.
  systemd's handling of a link in a unit's paths is measured (U18).
- A unit that only reads a tree must also start after the gate, or it
  sees the empty directory until restarted. The build-time check covers
  readers.
- A generation from before G0 booted after the move finds empty immutable
  directories; its writers fail at their first write. For the single
  files it finds tombstone files (U17). Same protection as before.
- Anything that renames or replaces a tree's top directory fails on a
  mount point. None is known; T1 looks.

Rejected, with reasons, and kept on record:
- **A gate that is true with no handoff file**: a hold that fails open.
- **The overmount** of the first form: one namespace, gone at a reboot,
  blind to an earlier bind.
- **A closure per layout**: the commit came before evidence, and every
  push could deploy the wrong one.
- **Frame A**: above.
- **W as a writable snapshot of the root, pruned**: a rename cannot cross
  subvolumes, so building from a snapshot still means a copy; the pruned
  form puts a recursive delete of a root beside the state.
- **The immutable flag on every old file; a read-only bind remount.**
- **A second commit write with `unmove` allowed from `relaid`**: with no
  system switch after the commit, all it would guard is done before m12.
- **A rollback that loses writes, and the doors.**

### 8.2 The gate, the file, the deploy

- **The gate's start** makes the mounts for `H.layout` (A.8), then
  evaluates GATE. Its stop removes nothing; mounts are removed only by an
  operation, with its proofs. **The gate unit runs in the host's mount
  namespace with none of the home units' sandbox defaults**
  (`nix/choir-site.nix:71-96`): the build-time check asserts it has no
  system protection, private mounts, mount flags, private temporary
  directory, root directory or bind paths (`+w1g`).
- **A changed gate program takes effect only at the next boot or at a
  planned restart of the gate**, which stops every dependent and is a
  short declared window of its own. So G0a lands the final program.
- **The tree rules** (`+w1g`). Node B's effective tmpfiles configuration
  has 37 rules naming the state root (23 `d`, 13 `z`, one `f+`), from
  several modules; PostgreSQL has none. All of them leave the general run
  and go to one file, applied by a one-shot unit, **the rules unit**,
  which requires the gate, is ordered after it and before every
  dependent, and which the deploy restarts after every switch. That keeps
  the cadence the `z` rules had for the files the embedded databases make
  anew. The build-time check asserts over the **final** tmpfiles set of
  every module that no rule names a tree or a path under one.
- **Hazard HZ1, PostgreSQL makes a new cluster** (`+w1g`). Its unit
  declares a state directory for its data directory and its pre-start
  runs `initdb` when the directory is empty. An empty immutable directory
  at the name is exactly an empty data directory. Three guards, each
  tested on T0: PostgreSQL requires the gate, so with the gate down its
  pre-start never runs; `initdb` in a bare immutable directory fails (a
  create is refused, M3); the state-directory setting on a bare immutable
  directory fails the start and on a mounted one changes nothing in W. A
  generation from before G0 has only the second guard, which is
  measured.
- **The handoff file has two copies** on the root file system, written
  one after the other, each with a sequence number; "readable" means at
  least one copy is whole, and the reader takes the higher number. Under
  the new layout a third copy is kept inside the state. **Repairs when no
  copy on root is readable**: `init-home` when the old layout is proven
  in place; `restore-handoff` when the state subvolume exists at its
  fixed name and its copy and claim name this host. In an in-progress
  state with both root copies lost, neither is accepted and the repair is
  the owner's; two copies are there so that a single fault never gets
  that far.
- **`DEPLOY_OK` is checked in the deploy's wrapper** (`+w1g`), under its
  lock (`scripts/node-b-ci-gate:295`, an exclusive `flock` on the gate
  floor's lock file) and **before the floor advances** (`:323`). False
  means the wrapper exits non-zero at once, the floor unmoved, and CI
  retries; it never waits while holding the lock. The wrapper is the one
  entry to both branches of the program (the system switch,
  `.github/scripts/node-b-ci-deploy:335-336`, and the service-pointer
  path, `:325-326`, `:437-479`, `:526-553`), which runs with the
  descriptor closed.
- **The two credential scripts run over ssh**
  (`nix/deploy-mail-creds.sh:131-139` and the gateway's) take the same
  lock, check `DEPLOY_OK`, and no longer `install -d` a tree's top
  directory.
- **The host's change lock** is that `flock` on a file of the root file
  system; the kernel releases it when its holder dies. The wrapper holds
  it for the whole deploy; every operation takes it with a bounded wait
  (the wrapper's own wait is up to an hour) and holds it for its whole
  run, opened close-on-exec so that no child (the private PostgreSQL, the
  private namespace) inherits it; m0 asserts it holds it. So a deploy and
  an operation never overlap, and between a killed operation and its
  rerun a deploy finds an in-progress state and waits.
- **The gate unit is never restarted or stopped by a deploy**: both
  settings are asserted by the build-time check. A changed gate program
  therefore takes effect at the next boot or at a restart the lead plans,
  never under running writers.
- **A tear is found when it happens**: every write of the handoff file
  reads both copies back; `status` compares them; the host's alert unit
  reads both hourly and alerts on a copy that is not whole or older than
  the other. The next write repairs a single bad copy. This holds in
  every state, the finished ones under a running gate included.
- **The backup** runs only where `MAINTENANCE` is true, which on a home
  includes the gate's facts; its script also refuses a state path,
  required or optional (`:262-267`), that is not a non-empty directory
  with a mount on it under the new layout (today its test is "exists",
  `:208-210`, which an empty mount point would pass).

### 8.3 What the move is

`move-state` on node B, inverse `unmove`; rows in A.8.

1. `H := moving(e)`, naming first everything the run makes. The gate is
   false. Step Q. Stop the gate; proof as k10b, with one exception named
   in m1: the computers' machine processes outlive the controller's stop
   by design (`nix/choir-site.nix:390`), are listed, and are subject to
   `aside_hold0`.
2. Rename each tree root into one set-aside directory beside it and make
   the immutable empty directory, with the tree's owner and mode, at the
   name. Rename each single-file record aside and leave a tombstone file.
   A rename holds in every mount namespace and survives a reboot.
3. `aside_binds0` and `aside_hold0`, over every process.
4. Snapshot S0. On S0: no link leaves its tree, no tablespace, `pg_wal`
   a directory. Make W, copy by reflink with all attributes, verify,
   keys (into the file store's tree in W, the names they have today),
   claim, the file's third copy.
5. Mount W with the gate's own function, at the state's place and at
   every name, and run shipping's private PostgreSQL on its directory
   under its real name: the evidence that the new layout works.
6. Snapshot S1; `diff(S0,S1)`; the scans again.
7. **Commit**: `H := relaid(e)`, layout `subvol`: the first write that
   permits a writer on W. Before it only `unmove`, which loses nothing;
   after it only `move-state`.
8. The tail: ensure the gate, checks, then as one step a third snapshot,
   `diff(S1,S2)` and the scans, then `home(e)` as the very next act, then
   the clean-up.

**Nothing sits between the last evidence and the write it permits.** The
commit m12 and the finishing write m17 each have as precondition evidence
taken by the step immediately before: a snapshot, the difference,
`aside_binds0`, `aside_hold0`. What remains is the time of that step. A hidden holder
that writes in it, or after m17, is named by the next difference from S2,
which is kept for this: W1c takes S3 and requires `diff(S2,S3)` before
the set-aside trees are deleted. Such a write is still whole in the
set-aside tree; the lead reconciles it on the owner's decision. It is
never lost silently; it can be late.

What no kernel act closes: after the scans find nothing, the set-aside
trees can be reached only by opening the set-aside name as root, or
through a namespace that holds the parent directory (the computers'
machines do, and write no tree). The differences name such a write; they
do not prevent it.

**After the commit W is the truth.** The set-aside trees are stale and
are never a source of restore except by the owner's act with a
difference. If W will not mount, the gate is false, home is down, and the
repair is `move-state` from `home(e)` of layout `subvol`, which mounts by
the fixed name and says why it cannot.

**What stays on the root, deliberately**: the secrets, the signing
material for sign-in, the units' environment files, the deployed
binaries, the guest images and the computers' disks, the backup's cache,
the host build, the meters, the alerts, the deploy's own records, the
caches, and the legacy stores, one of which is the nested subvolume the
lead found (layout page, rows 7 and 10 to 18). They are host-local,
secret or rebuilt; a second host has its own. `subvols0` names the legacy
subvolume as staying.

Space: the set-aside trees share their extents with W until W1c deletes
them (trees, S2, S3; the mount points and tombstones stay). S2 is a
snapshot of the whole root, so W1c is days after the window. m0's floor
is 40 GiB free plus 2 KiB per file to copy; node B has 208 GiB free.

### 8.4 What is deployed first

- **G0a** (`+w1g`): the handoff library and `status`; **the final gate
  program** and its unit, required by nothing; the rules unit and its
  file (the general tmpfiles block stays until G0b; applying a rule twice
  is harmless); the two record names as links, made by activation only
  where the name is absent; activation writes the first file, `home(e)` with
  `layout=dirs`, once, only when no copy exists, nothing is at the state
  subvolume's name and every tree is a real directory at its name. If it
  cannot, activation says so and the deploy's health check fails; no
  writer is affected.
- **G0b** (`+w1g`), one landing, with the gate already active and
  unchanged: every writer and reader of a tree requires the gate and is
  ordered after it; the paths module points the two record paths at the
  two names; the tree rules leave the general run; `DEPLOY_OK`; the
  credential scripts; the backup's check; the build-time check,
  enforcing. Its acceptance includes: no gate restart happened, and a
  tree rule's effect is present. The gate is never restarted or stopped
  by a deploy. G0b changes PostgreSQL's unit, which a deploy restarts: a
  short announced restart of home. T1 includes "reboot between G0a and
  G0b, then deploy G0b".
- **The build-time check** (an evaluation test over both hosts' systems):
  a unit is granted a tree when a tree, a parent of one or a path under
  one occurs in its effective settings after every module (command line,
  environment, working, state, read-write, read-only or bind paths) or
  in the text of a script it runs. Every such unit requires the gate and
  is ordered after it, or carries `MAINTENANCE`; every writers entry
  names a unit. An inaccessible path is not a grant. It is not the only
  guard: a unit it misses finds an empty immutable directory when the
  gate is down.

### 8.5 Kept and deleted from `scripts/home-state-move`

| Kept | Deleted |
| --- | --- |
| `--check`, `--rehearse`, `--cleanup` | every mask and hold link, the control directory, the probe |
| the table of trees and the reflink copy, no byte fallback, with extended attributes, access lists and capabilities (adding the vault roots record and the two record directories; the keys copied inside the file store's tree; the controller's directory mode fixed) | the unit lists, the stop-set computation, the active-unit listing |
| verification against the snapshot, every listing's exit status checked, an empty sample a failure | the unlisted-writer scan of unit files |
| the tape comparison and the database's control facts | the doors |
| the throwaway PostgreSQL of the rehearsal, as m10 | the journal and every remembered proof |
| the claim's writer; the set-aside by rename | `--system`, `--verify`, `--open`, `--rollback`, `--lose-writes`, the count floor on live trees, the clock refusal, the separate key directory |

### 8.6 The second design review, adjudicated (`+w1f`)

Seat 1's five are taken in 8.1 to 8.4 (F84 to F89). Seat 2 read the form
with the view of links; each of its findings against the frame chosen:

| Finding | Under mounts at the old names | What changed |
| --- | --- | --- |
| 1, the gap between the rename and the tombstone | **applies** | the name set is written first (`H.names`); m2 exchanges atomically, so a name is never absent; the remaining gap is an empty unflagged stand-in, which m3 and x4 refuse if anything wrote into it |
| 2, a lost or torn handoff file | **applies**; taken with seat 1's | two copies and one in the state, read back at every write, checked hourly; `restore-handoff`; in the model |
| 3, check-then-switch, and the gate restarting | **applies** | one lock held by the deploy from before its check to the end of activation and by every operation for its run; the gate's two settings asserted at build time |
| 4, a subvolume made after m0 | **applies** | `subvols0` is m4's precondition, read after the stop and immediately before the snapshot, and S0 is scanned |
| 5, G0b deployed before its only test | **applies** | T0, green on the test machine before G0b reaches a host |
| nb1, the order of evidence | **applies** | scans, then snapshot, then difference, then the write, in m11 and m15. A difference in a database tree is never merged: before the commit the window is aborted; after it, it is a named loss for the owner |
| nb2, a file bound over a tombstone | applies only to the eleven single-file records | `aside_binds0` also refuses a mount at an old record name; the file-over-file bind stays unmeasured (T1) |
| nb3, read-only occurrences must go through the view | **falls away** with the view | its second half is kept: readers require the gate, and m13 exits 4 on an inactive dependent |
| nb4, repair after the commit | **applies** | m14: forward only; W is the truth |
| nb5, the set-aside trees reachable by a walk | **applies** | one directory, root only, outside every unit's paths, excluded from the backup and the sweeps by name |
| nb6, hard links | **applies** | `hardlinks0` at m0; link counts compared at m7 |

### 8.7 The third design review, adjudicated (`+w1g`)

Both seats: revise first, three blocking each, all inside the frame.
This is the last amendment on paper; the model runs once more and the
rest is the builders' and the rehearsal's.

| Finding | Taken as |
| --- | --- |
| seat 2 B1, G0a's gate cannot be true and G0b's program never runs | G0a lands the final program, the rules unit and the two record names; the rule that a gate change waits for a boot or a planned restart (8.2, 8.4) |
| seat 2 B2, the scans cannot pass once dependents run | the facts split: `aside_binds0`, `aside_hold0` about the set-aside trees (m3, m11, m15, x4); `w_quiet` about W (m10b, x2, `seal` s4) |
| seat 2 B3, the record names fail open under the old layout | taken with a different means: links under the old layout (nothing hidden can be written, 8.1), immutable mount points from m2 on; both in `inplace`, `points`, `status` and the build check |
| seat 2 nb1 to nb6 | r0h reads `points`, so it works with W mounted; the lock is a `flock`, asserted at m0; `MAINTENANCE` is false in every in-progress state (A.5) and the record names are in the check's grant set; snapshot ids are a sequence; m1 has no unmount left and its proof is read after the stop; the third copy is written at every handoff write and r0h also requires the claim's phase and no left marker |
| seat 1 B1, the lock is the wrapper's and the floor advances first | the check moves into the wrapper, under its lock, before the floor; false exits at once (8.2) |
| seat 1 B2, rules from every module, and PostgreSQL's pre-start | the assertion over the final set; 37 rules, not 15; hazard HZ1 with its three tests |
| seat 1 B3, the gate must not be sandboxed | asserted by the build check; T0 reads the host's mount table |
| seat 1 nb | the credential scripts; the rules unit keeps the cadence; optional backup paths; the copy in W rewritten at m12 and m17; owner question 10 (section 7); top-directory replacement in Go code is T1's to look for |

### 8.8 The window's length, and what is proved where

No system switch is in the window. The copy and its verification
dominate; U15 is unmeasured, and a snapshot cannot be taken of less than
the subvolume, so the difference is filtered, not narrowed. The working
figure stays about 15 minutes until the rehearsal's sum replaces it.

- Scratch btrfs: U15; m2 to m11 and x1 to x4 on a throwaway tree with a
  kill after each.
- A NixOS test machine with the closure that will run on node B (the one
  list in Appendix B): U14, U20, G0a, G0b, the whole of A.8 with a kill and a reboot after every
  step, a boot of a generation from before G0 in every state, a deploy by
  both paths in every state, the backup against an unmounted name, a
  switch with the gate down. It is the same closure, not a stand-in.
- Node B: only W1b.

## Appendix A. The contract, for the machine

This appendix governs. `*` in the last column marks a row added or changed
in revision 3.

### A.1 Facts

Per host, each read under the lock; each may be `unknown`, which refuses.

| Name | Meaning |
| --- | --- |
| `me` | this host's name, baked into the command |
| `H.state`, `H.token`, `H.host` | the handoff file |
| `H.S`, `H.final_id`, `H.F`, `H.R`, `H.W`, `H.Wgen`, `H.w_path`, `H.pg_run`, `H.home_closure`, `H.site_closure`, `H.cur0`, `H.prof0`, `H.rec[...]` | what the handoff file names (4.2) and the records it stores |
| `C.site`, `C.epoch`, `C.phase` | the claim inside the state, or `none`. The unit conditions read it at the state's mount; node A's operations read and write it at `w_path`, which does not need the mount |
| `L` | the left marker's epoch, or `none` |
| `M` | the state's place is the mount point of a btrfs subvolume |
| `RW` | that mount is read-write **and** the subvolume's read-only flag is off |
| `cur`, `prof` | the running system; the boot profile's target |
| `ctl` | the controller's unit: `inactive`, `site`, `home` |
| `vmm` | the number of virtual machine processes, by the home guard's total scan |
| `at(p)` | what is at path `p`: `absent`, or a subvolume's (uuid, parent uuid) |
| `w_path` and "the state's place" (***) | two paths to one subvolume. `w_path` is the subvolume's path under the file system's top level, where it is created and where node A's operations read it (through a top-level mount in the operation's own namespace, as `seal` s5 does). "The state's place" is the mount point at which the home system mounts that subvolume by name. "Nothing at the state's place" in v0 means both: `at(w_path)=absent` and `M` false |
| `freeze` | the freeze file exists |

### A.2 Transitions

Verdicts: `run` (the steps from the one named), `reprint` (exit 0, the
stored record, nothing changed; no step of A.3 runs), `noop` (exit 0,
nothing printed but the state; no step of A.3 runs), blank rows do not exist: **every pair not listed is refused, exit
3, nothing changed.** A token other than `H.token` is refused unless the
row's input says otherwise.

| Host chain | State | Operation | Input | Verdict | Ends in | rev 3 |
| --- | --- | --- | --- | --- | --- | --- |
| B | `home(t)` | `seal` | none | run s0 | `sealed(t+1)` | |
| B | `sealing(T)` | `restore` | none | run r0 | `home(T+1)` | |
| B | `sealed(T)` | `seal` | none | reprint `sealed(T)` | | |
| B | `sealed(T)` | `release` | `received(T)`, F equal | run l0 | `released(T)` | |
| B | `sealed(T)` | `restore` | none | run r0 | `home(T+1)` | |
| B | `releasing(T)` | `release` | none (stored) | run l1 | `released(T)` | * |
| B | `released(T)` | `release` | none | reprint `released(T)` | | |
| B | `released(T)` | `restore` | `declined(T)`, F equal | run r0 | `home(T+1)` | |
| B | `released(T)` | `step-down` | `home(T)`; a site closure path | run d0 | `site(T)` | * |
| B | `restoring(T)` | `restore` | none (stored) | run r1 | `home(T+1)` | |
| B | `stepping-down(T)` | `step-down` | none (stored) | run d1 | `site(T)` | * |
| B | `site(T)` | `step-down` | none | noop | | * |
| A | `site(t)` | `receive` | `sealed(T)`, T ≥ t; a home closure path | run v0 | `received(T)` | * |
| A | `receiving(T)` | `decline` | none | run n0 | `site(T)` | |
| A | `clearing(T)` | `decline` | none | run n1 | `site(T)` | |
| A | `received(T)` | `receive` | `sealed(T)` equal to the stored one | reprint `received(T)` | | * |
| A | `received(T)` | `take` | `released(T)`, F equal; both flags | run k0 | `home(T)` | *** |
| A | `taking(T)` | `decline` | none | run u0 | `received(T)`; prints no record | *** |
| A | `untaking(T)` | `decline` | none | run u1 | `received(T)` | *** |
| A | `mending(T)` | `take` | none (stored) | run k10b | `home(T)` | *** |
| A | `home(T)` | `seal` | none | run s0 | `sealed(T+1)` | *** |
| B | `site(t)` | `receive` | as the row for `site(t)` | run v0 | `received(T)` | *** |
| A | `received(T)` | `decline` | none | run n0 | `declined(T)` | |
| A | `declining(T)` | `decline` | none | run n1 | `declined(T)` | |
| A | `declined(t)` | `receive` | `sealed(T)`, T > t; a home closure path | run v0 | `received(T)` | * |
| A | `declined(T)` | `decline` | none | reprint `declined(T)` | | |
| A | `committed(T)` | `take` | none (stored) | run k6 | `home(T)` | * |
| A | `home(T)` | `take` | none | reprint `home(T)` | | |

**The chain column is a label, not an input.** Rows are keyed by the
state alone: any host in `home(t)` accepts `seal`, any host in `site(t)`
accepts `receive`, and the two rows marked `***` above say so for the
host that took the other role in an earlier switch. That is the return
switch, another commit and another window; a model may bound the number
of attempts but must not treat those rows as absent. `taking(T)` is left
only by `decline`, which there returns node A to `received(T)` and is not
final for T; `decline` in `received(T)` is the final one.

### A.3 Steps

Each step: what must be true (else exit 3 before the first durable write
of the operation, exit 4 after it), the durable write if any, the effect.
Steps run in order. "Skip if" names the fact that shows the effect done.

**Step Q, the one rule for maintenance units (`****`).** It is a step of
every operation: it runs immediately after the operation's first durable
write, and first of all in every rerun (before the step A.2 names).
Effect: stop each maintenance unit that is active and cancel a running
balance. Proof, else exit 4: none of them is active and the file system
reports no balance. In every in-progress state `MAINTENANCE` is false, so
none can start again; they start again by their own timers once the file
reads `home`, `site` or `declined`. A backup cut this way loses nothing
(`nix/node-b.nix:205-206`). `seal` s0 no longer refuses on a running
balance: Q stops it. In `sealed`, `released`, `received`, `site`-bound and
every other state where `MAINTENANCE` is false they are proven stopped by
the Q of the operation that wrote the state.

**`seal`** (node B; running system: the home system). `**` marks the rows
changed by the amendment for the lead's measurements; s4 is new, the old
s4 to s7 are now s5 to s8.

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| s0 | `H.state=home`; `C=(me, H.token, home)`; `L=none` or `L<H.token`; `M`; `RW`; `freeze`; the locks taken; outside the excluded hours by this host's clock; each of auth, proxy, gateway, mail, corpus, controller, PostgreSQL is among the gate's dependents; the state move's holder scan finds no process holding a file, a directory or a mapping under the state that is not a unit among the gate's dependents (an early refusal, exit 3; not the proof) | `H := sealing(T) {S, final_id}` with `final_id` from shipping's `new-id` | none | **** |
| s1 | | `C := (me, T−1, quiesced)` | | |
| s2 | | | `systemctl stop` the gate; then: no dependent is active or activating | |
| s3 | the database's control file says "shut down" (read while the state is still mounted) | | | ** |
| s4 | (`+w1e`) the state's binds at the tree names are unmounted first, then the state's place; then `w_quiet`, read over every process (A.8), since the host's unmount says nothing of another namespace. After the effect: mountinfo shows this file system's subvolume S mounted nowhere, and its top level mounted nowhere outside this operation's namespace. If the unmount fails or either reading is otherwise: exit 4, the holders named by the scan; the file stays `sealing(T)` and A.2 accepts only `restore` | | plain unmount of the state's place, never lazy, never forced | ** |
| s5 | | | in the operation's own mount namespace, mount the file system's top level; file system sync; read-only flag on S; file system sync; read S's generation, G1; then mountinfo as in s4 once more, else exit 4 | *** |
| s6 | | `H.F := uuid` after | shipping `final --id final_id`, given S's path under that private mount | ** |
| s7 | after a file system sync: F's parent is S; F read-only and pinned; S's generation equals F's generation at creation; read again after one more sync, it is unchanged; S read-only; S still mounted nowhere else. Any failure: exit 4, `sealing(T)`, `restore` | | read the control values from F; digest each credential file outside the state | ** |
| s8 | | `H := sealed(T) {rec.sealed}` (was s7) | print | ** |

**`restore`** (node B; running system: the home system)

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| r0 | `H.state` ∈ {`sealing`, `sealed`}; or `released` with `declined(T)` whose F equals `H.F`; the locks taken (waits) | `H := restoring(T) {how authorised}` | | |
| r1 | at the state's place: the mount point of subvolume `H.S`; or not a mount point (the usual case after s4) and holding no regular file (directories only), then mount it and check again | | mount if needed | ** |
| r2 | | | read-only flag off. Skip if off | |
| r3 | the snapshot `final_id`, if it exists, has parent S (in every case, also when r0 came from `released`: the token is dead and node A's copy is node A's own) | | unpin and delete it. Skip if absent | *** |
| r4 | | `C := (me, T+1, home)`. Skip if it reads so | | |
| r5 | | | start PostgreSQL, its role unit, and every dependent of the gate that is long-running or a one-shot that stays active; check those are active; never start or wait for a timer-started one-shot. **No timer is started: `seal` stops none** (timers do not require the gate; what they start is refused by the gate or by `MAINTENANCE`). The database's system identifier equals the stored one if one is stored | *** |
| r6 | | `H := home(T+1)`, keeping only `S`; `final_id`, `F` and every record are dropped, their objects being gone (r3) | | *** |

**`release`** (node B)

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| l0 | `H.state=sealed`; the record's F equals `H.F`; S is mounted nowhere, or only read-only-flagged at the state's place after a reboot; after a file system sync, S read-only and S's generation equals F's generation at creation; F pinned; the locks | `H := releasing(T) {rec.received}` | | ** |
| l1 | | the left marker `{epoch T−1, final F, token T}`. Skip if it reads so | | |
| l2 | | `H := released(T) {rec.released}` | print | |

**`step-down`** (node B; running system: the home system until d1)

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| d0 | `H.state=released`; the record is `home(T)`; the closure exists, is rooted, declares no home unit and no deploy user, mounts nothing at the state's place, and carries the site controller's condition; the locks | `H := stepping-down(T) {rec.home, site_closure}` | | * |
| d1a | | | profile := `site_closure`. Skip if `prof` equals it | *** |
| d1b | | | `site_closure`'s `switch-to-configuration switch`: first the bootloader's entry is written, then the units are switched (`cur`). A cut between the two boots the site system with the old units gone. Skip only if `H.switched` is set and `cur` equals the closure | *** |
| d1c | | `H.switched := true` | | *** |
| d2 | | | `systemctl restart` the controller; its role is `site` | |
| d3 | no home unit active; nothing listens on 443; the deploy user and its key file absent | | | |
| d4 | | `H := site(T)`, keeping `rec.home`, `site_closure` and `S` (the old state, read-only, is still on disk and stays named); `switched` dropped | | **** |

**`receive`** (node A; running system: the site system throughout)

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| v0 | `H.state=site` and T ≥ `H.token`, or `declined` and T > `H.token`; the record is `sealed(T)` from the other host for `me`; `points` (the mount points exist at every tree name on this host: the site system's activation makes each one only where the name is absent; `+w1e`); nothing at the state's place (`at(w_path)=absent` and `M` false; on a host that was home before, the old state named by `H.S` must already be gone, and no operation removes it: that deletion is the owner's act of the switch design's D6, and until then a return `receive` is refused; v0's write drops an `H.S` whose subvolume is absent); room; every key, token and environment file of the host module's list present; each outside credential's digest equals the record's; the closure exists, is rooted, is a home system, declares no follow user; no pointer for a home service under the services directory; `freeze`; the locks | `H := receiving(T) {rec.sealed, w_path, pg_run, home_closure, cur0, prof0}` | | **** |
| v1 | | `H.R := uuid` after | shipping's pull of `final_id`; then: the copy's received uuid is F; it is read-only, complete, pinned | * |
| v2 | R's claim is (the other host, T−1, quiesced); R's control values equal the record's | | | |
| v3 | `at(w_path)=absent` | `H.W := uuid` after | writable snapshot of R at `w_path`; its parent is R | * |
| v4 | | in W: `C := (me, T, promoting)` | | * |
| v5 | | | under `pg_run`: shipping's private PostgreSQL on W's database; the home closure's `vmctl adopt-home` from the other host's site to `me`; read back: home is `me`; clean stop; the control file says "shut down" | * |
| v6 | the server under `pg_run` has exited and its run directory is gone; the holder scan finds no process holding anything under `w_path`; then a file system sync, and W's generation is read | `H := received(T) {rec.received, Wgen}` | print | ** |

**`decline`** (node A; running system: the site system)

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| n0 | `H.state=receiving` or `received`; the locks (waits) | `H := clearing(T)` from `receiving`; `H := declining(T)` from `received` | | |
| n1 | | | stop the server under `pg_run`; remove its run directory and namespace. Skip if absent | * |
| n2 | let R' be shipping's copy of the `final_id` named in `rec.sealed`, if it has one (it equals `H.R` when that is set). `at(w_path)` is: `absent`; or uuid = `H.W` and parent = R'; or `H.W` unset and parent = R'. And not mounted, held by no process. Anything else: exit 4, named | | delete it. Skip if absent | *** |
| n3 | | | ask shipping for its copy of `final_id` and unpin it if there is one, **whether or not `H.R` was recorded** (the pull pins before v1's write); a partial copy is shipping's to sweep; never delete a complete one | *** |
| n4 | | | start the controller if `ctl=inactive` | |
| n5 | | from `clearing`: `H := site(T)`, dropping `rec.sealed`, `R`, `W`, `w_path`, `pg_run`, `home_closure`, `cur0`, `prof0`. From `declining`: `H := declined(T) {rec.declined}`, dropping the same but keeping F inside the record | print the record if any | *** |

`decline` from `taking(T)` (node A; the site system) undoes only what
`take` did before the commit, and is not final for T:

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| u0 | `H.state=taking`; the locks (waits) | `H := untaking(T)` | | *** |
| u1 | | | start the controller if `ctl=inactive` (admitted in `untaking`) | *** |
| u2 | | `H := received(T)`, everything `received(T)` held kept | | *** |

**`take`** (node A)

Before the commit the running system is the site system. A refusal in k0
to k2 writes nothing and is exit 3. From k2w on the file reads `taking(T)`,
in which `SITE_CONTROLLER` is false: the controller stopped at k3 cannot be
started again by a timer, a person or a unit restart, because its own start
condition refuses on the host. A failure at k3 or k4 is exit 4 in
`taking(T)`, and A.2 accepts only `decline`, which starts the controller
again and returns to `received(T)`.

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| k0 | `H.state=received`; the record is `released(T)` from the other host for `me`, F equal; both flags; `freeze`; the locks | | | |
| k1 | R present, read-only, pinned, complete; `at(w_path)` = (`H.W`, `H.R`); the holder scan finds no process under `w_path`; after a file system sync W's generation = `H.Wgen`; W's claim = (me, T, promoting) | | | ** |
| k2 | the keys, tokens, environment files and credential digests as in v0; `home_closure` exists, is rooted, declares no follow user; no pointer for a home service; room; `cur=H.cur0` and `prof=H.prof0` | | | * |
| k2w | | `H := taking(T) {rec.released}` | | *** |
| k3 | | | `systemctl stop` the controller; then `ctl=inactive` | *** |
| k4 | `vmm=0` (a scan that could not be made is exit 4); the home guard, asked without starting anything, says a home would start; `ctl=inactive` still. With 6a's lock this is the proof that no computer runs and none can start | | | **** |
| k5 | `H.state=taking` | **`H := committed(T) {rec.released}`: the point of no return** | | *** |

From here every run, the first and every rerun from `committed(T)`, does
all of k6 to k14 in order, each preceded by step Q (a rerun from
`mending(T)` runs Q, then k10b, k10c, and continues at k7d). What is running is one of: the site system (before k7, or after a
reboot that the bootloader sent there) or the home system.

| Step | Must be true | Durable write | Effect | rev 3 |
| --- | --- | --- | --- | --- |
| k6 | after the effect: `vmm=0`, else exit 4 naming each process (stopping it by hand is the repair); the home guard says yes, else exit 4 | | if `ctl≠home`: `systemctl stop` the controller | * |
| k7a | | | profile := `home_closure`. Skip if `prof` equals it | *** |
| k7b | | | `home_closure`'s `switch-to-configuration switch`: first the bootloader's entry is written, then the units are switched (`cur`). A cut before the entry boots the site system; after it, the home system. Skip only if `H.activated` is set and `cur` equals the closure. **k7b checks nothing after itself, whether it ran or was skipped**: that the gate and PostgreSQL are active is checked only by k7d, which runs on every run; that the controller is not running is checked only by k6 and k12 | **** |
| k7c | | `H.activated := true` | | *** |
| k7d | | | **ensure the gate; never skipped, on any run**: `systemctl start` the gate, then PostgreSQL, its role unit and every long-running dependent, as r5; check each is active. A start of an active unit changes nothing. This is what repairs a cut that left the gate stopped | **** |
| k8 | the home system is running | | the pointer sync for the home services and the controller (it reads the running units) | * |
| k9 | | | for each long-running home service, **not** the controller: active, and its process's executable is inside `home_closure` or is a copied binary byte-equal to the closure's; else restart it and check again | * |
| k10 | home, read from the running database, is `me`. If it is: go to k11. If not: k10a | | | *** |
| k10a | | `H := mending(T)`, in which `GATE` is false | | *** |
| k10b | | | `systemctl stop` the gate. **Proof before going on, else exit 4**: every dependent of the gate is stopped and the database's control file says "shut down". **"Stopped" means, here and in s2 and m1**: the blocking `systemctl stop` of the gate has returned (it cancels a queued start job and stops a dependent that is activating, as it stops an active one); then, waiting no longer than the longest stop timeout among the dependents, every dependent reads inactive or failed, has no queued job, and has an empty control group. A dependent still activating, deactivating or with a job at the deadline is exit 4, never "stopped". Then shipping's private PostgreSQL on W's database; `vmctl adopt-home`; read back: home is `me`, else exit 4; clean stop | **** |
| k10c | | `H := committed(T)`, `activated` kept. It comes before any start because the gate is false in `mending` | | **** |
| k10d | | | no effect of its own: continue at **k7d**, then k8, k9, k10 | **** |
| k11 | | in W: `C := (me, T, home)`. Skip if it reads so | | |
| k12 | `vmm=0` | | `systemctl restart` the controller; its health says home for `me`, and held | * |
| k13 | the follow user and its key file are absent | | | |
| k14 | | `H := home(T) {rec.home}`, with `H.S := H.W` (a home's state subvolume is its S); kept: `S`, `R` (still pinned, named until shipping's seed releases it), `home_closure`, `rec.home`; dropped: `W`, `Wgen`, `w_path`, `pg_run`, `cur0`, `prof0`, `activated`, the other records | print | **** |

### A.4 After a reboot, per state

What the bootloader starts, what gets mounted, and what the unit
conditions of A.5 let run. "Refused" means the unit's condition failed and
systemd skipped it.

| Chain | State | System that boots | The state's place | Writers of the state | Controller | Maintenance units | rev 3 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| B | `home(t)` | home | mounted, writable | run | runs, home role | run | |
| B | `sealing(T)` | home | unmounted from s4 on; a boot mounts it when a writer's start pulls the gate; writable or read-only by how far s5 got | refused | refused (fence) | refused | ** |
| B | `sealed(T)`, `releasing(T)`, `released(T)` | home | unmounted since s4; a boot mounts it, read-only flag set, so no descriptor can be opened for writing | refused | refused | refused | ** |
| B | `restoring(T)` | home | mounted; writable after r2 | refused until r4's claim is on disk; then run | as the writers | refused until `home` | * |
| B | `stepping-down(T)` | home before d1; after d1 whichever the bootloader holds | mounted under the home system; not mounted under the site system | refused; or do not exist | home system: refused. Site system: runs, site role | refused | * |
| B | `site(T)` | site | not mounted | do not exist | runs, site role | run | * |
| A | `site(t)`, `declined(t)` | site | nothing there | do not exist | runs, site role | run | |
| A | `receiving(T)`, `clearing(T)`, `received(T)`, `declining(T)` | site | W may exist, unmounted | do not exist | runs, site role (`take` stops it at k3; `decline` starts it at n4) | refused | * |
| A | `taking(T)`, `untaking(T)` | site | W exists, unmounted | do not exist | `taking`: **refused**. `untaking`: runs, site role | refused | *** |
| A | `committed(T)` | the site system if cut before k7b wrote the bootloader's entry, else the home system | site system: unmounted. Home system: mounted, writable | site system: do not exist. Home system: run | site system: **refused**. Home system: refused until the claim reads `home`, then home role | refused | *** |
| A | `mending(T)` | home | mounted, writable | **refused** (the gate is false) | refused | refused | *** |
| A | `home(T)` | home | mounted, writable | run | runs, home role | run | * |

If node A is booted by hand into the home system before `committed(T)`,
the gate is false and nothing runs on W.

### A.5 The unit conditions

With the names of A.1, on the host that evaluates them:

```
BASE   :=  H is readable  AND  H.host = me
           AND  M  AND  RW
           AND  C is readable  AND  C.site = me
           AND  ( L = none  OR  L < C.epoch )

ROLE   :=  ( H.state = home       AND  C.epoch = H.token      AND  C.phase = home )
       OR  ( H.state = restoring  AND  C.epoch = H.token + 1  AND  C.phase = home )
       OR  ( H.state = committed  AND  C.epoch = H.token
                                  AND  ( C.phase = promoting  OR  C.phase = home ) )

GATE              :=  BASE  AND  ROLE
FENCE_POSTGRES    :=  GATE
FENCE_CONTROLLER  :=  GATE  AND  C.phase = home          (home role only)

SITE_CONTROLLER   :=  H is readable  AND  H.host = me
                      AND  H.state IN { site, receiving, clearing, received,
                                        untaking, declining, declined,
                                        stepping-down }
                      (false in taking, committed, mending, home and every
                       state of the sealing host)                        ***
                                                          (site role only)

MAINTENANCE       :=  H is readable  AND  H.host = me
                      AND  H.state IN { home, site, declined }
                      (false in every in-progress state and in sealed,
                       released, received, committed)                 ****

VM_START          :=  ( role = site  AND  SITE_CONTROLLER )
                  OR  ( role = home  AND  FENCE_CONTROLLER )
                      evaluated by the running controller, holding the
                      operation lock shared, before every start of a
                      computer                                        ****
```

- `GATE` is the condition of the gate unit, which every writer of the state
  requires. `FENCE_POSTGRES` and `FENCE_CONTROLLER` are `ExecCondition=` of
  those two units in the home system. `SITE_CONTROLLER` is the
  `ExecCondition=` of the controller's unit when its role is site, in
  every system that has that unit. `MAINTENANCE` is the `ExecCondition=` of
  the rebalancer, the disk collector and the off-host backup.
- There is one marker file, the claim. No other file inside the state is
  read by any condition.
- All of A.5 is new or changed in revision 3 against revision 2's table.
- `GATE` is false in `mending(T)` and `taking(T)` because neither is in
  `ROLE`; nothing was added to `ROLE`.

### A.6 Every stop, and the state that keeps it stopped

The model check's finding was a stop with no durable state behind it. The
rule, for every operation: **no effect stops a thing unless the file
already reads a state in which that thing's own start condition is
false.** The sweep:

| Step | What is stopped | The state already on disk | The condition that then refuses a restart | rev 3 |
| --- | --- | --- | --- | --- |
| `seal` s2 | the gate, and so every writer, PostgreSQL and the home controller | `sealing(T)` (s0) | `GATE`, both fences | |
| every operation, step Q | the rebalancer, the collector, the backup, and a running balance | the operation's in-progress state (its first write) | `MAINTENANCE` | **** |
| `seal` s4 | the state's mount | `sealing(T)` | nothing forbids a mount: a writer's start pulls the mount before the gate refuses. So s5 reads mountinfo again **after** the flag is set and s7 once more; a mount seen at either is exit 4 and `restore` | *** |
| `release` | nothing | | | |
| `restore` | nothing; it starts | | | |
| `step-down` d1b | the home units the site system no longer declares | `stepping-down(T)` (d0) | they do not exist in the site system; under the home system `GATE` is false | |
| `step-down` d2 | the controller, restarted | `stepping-down(T)` | `SITE_CONTROLLER` is true there, so the restart is admitted in its site role; the home role's fence is false | |
| `receive` v5, `decline` n1 | the operation's own private server | `receiving(T)`, `clearing(T)`, `declining(T)` | it is no unit; nothing starts it but the operation, under the lock | |
| `take` k3 | the site controller | **`taking(T)` (k2w)** | `SITE_CONTROLLER` | *** |
| `take` k6 | the controller, either role | `committed(T)` | `SITE_CONTROLLER`; the home fence until the claim reads `home` | |
| `take` k9 | a home service, restarted | `committed(T)` | a restart, admitted by `GATE`; nothing is to stay stopped | |
| `take` k10b | the gate and every writer | **`mending(T)` (k10a)** | `GATE` | *** |
| `take` k12 | the controller, restarted | `committed(T)` with the claim `home` | admitted by the home fence | |
| `decline` u1, n4 | nothing; they start the site controller | `untaking(T)`, `clearing(T)`, `declining(T)` | `SITE_CONTROLLER` is true in each | *** |

### A.7 The proof each step waits for (`****`)

For model property 6b and 6c. "Needs none" means the operation's end is
the thing running, so it tolerates it running at the start.

| Step that must not proceed | What must be proven stopped | The positive proof | After a kill, the accepted operation |
| --- | --- | --- | --- |
| `seal` s5 (the flag, then the final) | every writer of the state, and every holder | s2's check, then **s4's unmount succeeding** and mountinfo showing S nowhere | `restore`: needs none (it ends with the writers running; if they still run it changes the claim under them and checks them active) |
| any step after Q, in every operation | the maintenance units and a balance | Q's check | the accepted operation runs Q first |
| `take` k5 (the commit) | the site controller, and every computer | k3's `ctl=inactive` **and** k4's total process scan `vmm=0`, taken under the exclusive lock, with 6a forbidding a start since k2w | `decline` (u0 to u2): needs none; a controller left running in `taking(T)` can start nothing (6a) |
| `take` k7b and k12 | the controller of the old role, and every computer | k6's stop and scan; k12's scan | `take` again: k6 first |
| `take` k10b's private server | every writer on W | k10b's check: no dependent active, the control file "shut down" | `take` from `mending(T)`: Q, then k10b's stop and check again |
| `receive` v6, `take` k1 (reading W's generation) | the private server and any holder of W | the run directory gone and the holder scan empty, then a sync | `decline`: n1 stops the server before n2 deletes |
| `decline` n2 (the delete) | any holder of W | not mounted, the holder scan empty | `decline` again: n1, then n2's checks again |

### A.8 Window 1 (`+w1e`)

Rows marked `+w1e` changed when the view of links was replaced by mounts
at the old names (8.1): the facts `view` (deleted), `inplace`, `aside`,
`binds0` (since split), `mounts`, `points`; GATE and the gate's start; i0, r0h, m0, m1,
m2, m4, m8, m10a, m13, x2, x4; the reboot table; the file's copies.
The rest was rewritten for the first design review and is `+w1c`.
Deleted against the form the model last checked: the fact `ov`; the
steps m12a, m12b1, m12b2, m12c and the old x5 (the profile check; the
steps after m11 and x4 are renumbered); the names `new_closure`, `cur0`,
`prof0`, `activated`; `sys.layout`; the reboot rows keyed by which system
boots.

Facts added to A.1:
- `H.layout` in {`dirs`, `subvol`}.
- `H is readable` (`+w1e`): at least one of the two copies on the root
  file system is whole; the one with the higher sequence number is H.
  Every write of H writes both, and under `subvol` with W mounted a third
  inside W.
- `inplace` (`+w1g`): every tree root of the table is a directory that is
  not empty, not immutable and not a subvolume, and every single-file
  record a file without the immutable flag, at its name in the root
  subvolume; each of the two record names is a link to the directory its
  files live in; no set-aside directory exists.
- `aside` (`+w1f`): every tree root and single-file record is inside the
  set-aside directory named by `aside_id`; at each tree's name is a
  **mount point** (an **empty** directory with the immutable flag and the
  tree's owner and mode); at each single-file record's old name a
  **tombstone** (an **empty** file with the immutable flag). A name is
  never absent: m2 changes each by one atomic exchange.
- The set-aside directory (`+w1f`) is one directory for all trees, on the
  root subvolume directly under the common parent of the two old
  directories, owned by root, mode 0700, named with `aside_id`; no unit's
  settings name it or a path under it, and the backup and the disk
  sweeps exclude it by name.
- `hardlinks0` (`+w1f`): no file in a tree or record has a name outside
  the copied set.
- `points` (`+w1e`): at each tree's name and at the two record names is a
  mount point or a mount.
- `mounts(L)` (`+w1e`): read from the host's mount table. For `subvol`:
  the state subvolume is mounted at the state's place, and each tree and
  each record directory of it is bound at its name. For `dirs`: nothing
  is mounted at the state's place, at a tree's name or at a record name
  (`+w1g`).
- `subvols0`: no subvolume lies under a tree; every subvolume under the
  two parent directories is named in the table as staying.
- `aside_binds0` (`+w1g`): the mount table of every process is read (one
  per mount namespace), after m2's exchanges; none shows a mount of this
  file system whose root is at or under the set-aside directory, and none
  shows a mount at a single-file record's old name. Mounts of W are not
  its concern. A mount of a parent of the set-aside directory is not
  refused; each is printed. The host's own table does not show another
  namespace's bind (measured, U19).
- `aside_hold0` (`+w1g`): no process holds a file, directory or mapping
  whose device and inode are those of any file or directory in the
  set-aside directory, at any depth. It can be true while every writer
  runs on W.
- `w_quiet` (`+w1g`): no mount table but the host's and the operation's
  own shows the state subvolume or a part of it, and no process but the
  operation's holds a file, directory or mapping in it. Needed only where
  W must be still: m10b, x2, and `seal` s4.
- `links0(S)`: in snapshot S no link in a tree points outside it, the
  tablespace directory is empty and `pg_wal` is a directory.
- `diff(a,b)`: the file system's difference from snapshot a to b names no
  path in the set-aside directory.

Names written before the thing: `aside_id`, `names` (the list of tree
names and single-file record names this run exchanges, from the table;
`+w1f`), `s0_id`, `s1_id`, `s2_id`, `w_path`, `pg_run`. Snapshot ids are a sequence (`+w1g`): `s0_id`,
`s1_id`, then one new id for every run of m15, each written before its
snapshot; a difference is always between adjacent ones; W1c starts from
the last.

```
GATE  :=  H is readable  AND  H.host = me  AND  mounts(H.layout)   +w1e
          AND  (  ( H.layout = dirs    AND  H.state = home  AND  inplace )
              OR  ( H.layout = subvol  AND  A.5's BASE  AND  A.5's ROLE ) )
ROLE gains        OR  ( H.state = relaid  AND  C.epoch = H.token
                        AND  C.phase = home )
MAINTENANCE  :=  A.5's  AND  ( H.state = home  IMPLIES  GATE )
VM_START          :  unchanged
DEPLOY_OK    :=  the wrapper holds the host's change lock           +w1g
                 AND  the floor has not been advanced yet
                 AND  H is readable  AND  H.host = me
                 AND  H.state IN { home, site, declined }
                 AND  ( H.state = home  IMPLIES  the new closure's GATE )
                 false: exit non-zero at once, the floor unmoved.
                 The lock is kept until activation has ended; every
                 operation of A.2 and A.8 takes the same lock for its
                 whole run and passes it to no child
seal s0, receive v0 gain   :  H.layout = subvol on a host that has a state
```

The gate's start, in order (`+w1e`; it applies no rule itself, `+w1g`:
the rules unit does, after it): read H; if `H.state` is none that
GATE names for `H.layout`, fail and mount nothing; make each mount of
`mounts(H.layout)` that is missing (never over a directory that is not a
mount point, never a second time); evaluate GATE. Its stop unmounts nothing. It is not
restarted or stopped by a deploy. **A start that fails leaves the mounts
it made**; they are harmless, because every dependent requires the gate
and it is not active. **A start of an active gate does
nothing and reads nothing**, which is why every state write that makes
the gate false is followed by an explicit stop with its proof (A.6), and
why "ensure the gate" means: start it and then check GATE's facts
directly, not trust that it is active.

- **The layout property**: in every state at most one layout is one that
  a writer can start on, and in a finished `home(e)` exactly one. It is
  zero in `moving(e)` and `unmoving(e)`. This holds for a writer that does
  not require the gate too (a generation from before G0, a compiled-in
  path): from m2 until x4 the names are empty immutable directories and
  tombstones, with nothing mounted on them before m10a.
- **A reboot is an ordinary edge** from every state. So is **a deploy**:
  refused unless `DEPLOY_OK`, and when allowed it changes no fact of this
  section.

Transitions (everything else refused, exit 3):

| Host chain | State | Operation | Input | Verdict | Ends in | |
| --- | --- | --- | --- | --- | --- | --- |
| B | no readable copy for this host | `init-home` | e | run i0 | `home(e)`, `dirs` | +w1c |
| B | no readable copy for this host | `restore-handoff` | none | run r0h | what the copy inside the state says: `relaid(e)` or `home(e)`, `subvol` | +w1e |
| B | `home(e)`, `dirs` | `move-state` | none | run m0 | `home(e)`, `subvol` | +w1c |
| B | `moving(e)` | `unmove` | none | run x0 | `home(e)`, `dirs` | +w1c |
| B | `unmoving(e)` | `unmove` | none | run x1 | `home(e)`, `dirs` | +w1c |
| B | `home(e)`, `dirs` | `unmove` | none | run x6 only | the same | +w1c |
| B | `relaid(e)` | `move-state` | none, or `acknowledged` with m15's digest | run m13 | `home(e)`, `subvol` | +w1c |
| B | `home(e)`, `subvol` | `move-state` | none | run m13, m14 and m18 (the repair when the gate is false; the clean-up if it was cut) | the same | +w1c |
| B | `home(e)`, `dirs` | `seal`, `step-down`, `receive` | any | refused | the same | +w1c |

Steps. Q runs after m0's write, after x0's, and first in every rerun.

| Step | Must be true | Durable write | Effect | |
| --- | --- | --- | --- | --- |
| i0 | no readable copy names this host (a torn copy is renamed aside first; one naming another host is exit 3); `inplace`; no subvolume at `w_path`; nothing mounted at the state's place | `H := home(e)`, `layout=dirs` | | +w1e |
| r0h | no readable copy on root names this host; `points` (read through the mount table, so it holds with W mounted or not); the subvolume at `w_path` exists; mounted privately, its copy of H is whole, names this host, is `relaid` or `home` with `layout=subvol`, and its claim reads `(me, H.token, home)` and no left marker exists (so a copy left behind by a later `seal`, whose claim reads `quiesced`, is refused) | H on root := that copy | then `move-state` is the accepted operation. With no copy inside W, or one in another state: exit 3; the repair is the owner's | +w1g |
| m0 | `H.state=home`, `H.layout=dirs`, GATE true; the running system is G0b or later (the gate unit exists, is active, and every writer lists it as required: a system from before G0 is exit 3); `mounts(dirs)`; the change lock held by this process, close-on-exec; `inplace`; `subvols0`; `hardlinks0`; the set-aside directory's place is in the same subvolume as every tree (M4); the host's change lock taken (kept to the end of the run: a deploy cannot start inside one); no mount under a tree in the host namespace; nothing at `w_path` at the top level; nothing mounted at the state's place; free space at least 40 GiB plus 2 KiB per file to copy; no deploy holds its lock; every tree can be listed | `H := moving(e) {aside_id, names, s0_id, s1_id, s2_id, w_path, pg_run}` | | +w1g |
| m1 | | | `systemctl stop` the gate. Proof, else exit 4: every dependent stopped in k10b's sense, the control file "shut down"; the tape's head and the database identifier read. One exception to "empty control group": the controller's group may still hold the computers' machine and jailer processes, which outlive its stop by design; each is listed by its executable and is subject to `aside_hold0`; anything else there is exit 4. The proof is read after the stop has returned, so a dependent that a socket started in the gap is seen | +w1g |
| m2 | | | make the set-aside directory (root, 0700). For each entry of `H.names` (tree names, the two record names, which are links, and the single-file records' old names), in order, skipping one already done: make an empty stand-in inside the set-aside directory (a directory with the tree's owner and mode, or an empty file); **exchange** it with the name in one atomic call (`renameat2` with the exchange flag, a verb of the handoff command); set the immutable flag on what is now at the name. The gap is between the exchange and the flag: the name then holds an empty plain directory or file, never nothing. Sync the directories; read back `aside`, which requires each to be empty | +w1g |
| m3 | `aside` (each mount point and tombstone empty and flagged: a stand-in something wrote into during m2's gap is exit 4 naming it) | | `aside_binds0` and `aside_hold0`, else exit 4 naming each mount and process | +w1f |
| m4 | `subvols0`, read now, after m1's stop and immediately before the snapshot | `H.S0` after | private mount namespace, top level mounted there only; read-only snapshot of the root subvolume as `s0_id`; `links0(S0)` and, on S0, no subvolume stub under a tree (S0 itself is scanned), else exit 4 | +w1f |
| m5 | | `H.W` after | create the subvolume at `w_path`; mount it in the private namespace only | +w1c |
| m6 | | | reflink copy of every tree and record from S0's set-aside directory into W, with extended attributes, access lists and capabilities; a refused reflink is exit 4 | +w1c |
| m7 | | | verify W against S0: names, counts, bytes, owners, modes, link targets and link counts, attributes, content; any listing error or an empty sample is exit 4 | +w1c |
| m8 | | `H.keys` (digests) after | the key files into the file store's tree in W, under the names they have today; compared | +w1e |
| m9 | | | the claim `(me, e, home)` in W, read back; the third copy of H in W. From here every write of H also rewrites that copy while W is mounted, m12 and m17 included | +w1g |
| m10a | | | make `mounts(subvol)` in the host namespace with the gate's mount function; `M`, `RW`; private PostgreSQL on the database directory under its real name, at `pg_run`: started; identifier and tape head equal m1's | +w1e |
| m10b | | | its clean stop; the run directory gone; `w_quiet`; sync | +w1g |
| m11 | | `H.S1` after | in this order, and m12 is the next act: `aside_binds0` and `aside_hold0`; then the read-only snapshot as `s1_id`; then `diff(S0,S1)`. A named path is exit 4 and the window is aborted by `unmove`; nothing is merged, in a database tree least of all | +w1f |
| m12 | every proof of m1 to m11 made in this run | `H := relaid(e)`, `layout := subvol` (the commit) | | +w1c |
| m13 | | | ensure the gate, never skipped: clear the failed state of every dependent; start the gate (it makes any missing mount), PostgreSQL, its role unit, every long-running dependent and every socket; each active, any that is not is exit 4 naming it (the gate is not stopped: forward only); `mounts(subvol)` read directly. Maintenance units return by their timers | +w1e |
| m14 | | | `M`, `RW`, the claim reads `(me, e, home)`; identifier as m1's; the tape's head extends m1's; the key files read from W have `H.keys`' digests; the controller healthy; else exit 4. W may already hold writes, so there is no way back: the cause is repaired and `move-state` run again; W is the truth | +w1f |
| m15 | | the new id before, its uuid after | the single last step before m17: in this order: `aside_binds0` and `aside_hold0`; a read-only snapshot under a new id; the difference from the previous snapshot of the sequence to it. If the difference names a path: exit 4 printing each path and a digest of the list, the state stays `relaid`, the snapshots stay. The rerun proceeds only with `acknowledged` and that digest (a named file in a file tree is carried over by hand; a named path in a database tree cannot be merged and is a named loss the owner decides on), stores the digest in H, and runs m15 again as a new snapshot against the last one | +w1g |
| m17 | m15 was the step before, in this run | `H := home(e)`, `layout=subvol`, `S := W`; kept: `aside_id` and every snapshot id; every other name dropped | | +w1d |
| m18 | `H.state=home`, `H.layout=subvol` | every snapshot id but the last dropped after (the last and `aside_id` stay for W1c) | delete every snapshot but the last by uuid, absent is done; remove every generation from before G0b from the profile and rewrite the boot menu; read both back; print. There is no m16 | +w1d |
| x0 | `H.state=moving` | `H := unmoving(e)` | | +w1c |
| x1 | | | stop the private server if `pg_run` exists; the run directory gone | +w1c |
| x2 | | | unmount every bind of W at a name and W at the state's place, where mounted; `w_quiet`; delete W by `H.W`, or with none recorded the subvolume at `w_path`; absent is done | +w1g |
| x3 | | | delete the snapshots named `s0_id`, `s1_id`, `s2_id`; absent is done | +w1c |
| x4 | nothing mounted at any name | | for each entry of `H.names`, by what is at the name and in the set-aside directory: (a) the tree or record at the name and nothing or an empty stand-in aside: remove the stand-in; done. (b) an empty directory or file at the name, flagged or not, and the tree or record aside: clear the flag, exchange back, remove the stand-in. (c) a non-empty stand-in at the name and the tree or record aside (something wrote in m2's gap, or a generation from before G0 after the flag was cleared): exit 4 printing the name and its contents; the repair is the owner's. A name is never absent; one that is, is exit 4. Remove the empty set-aside directory; sync; read back `inplace` | +w1f |
| x5 | `inplace` | `H := home(e)`, `layout=dirs`, names dropped | | +w1c |
| x6 | | | ensure the gate as m13, for `mounts(dirs)`; print | +w1c |

Proofs, for A.7:

| Step that must not proceed | What must be proven | The positive proof | After a kill, the accepted operation |
| --- | --- | --- | --- |
| m4 (the snapshot the copy reads) | every writer stopped; the trees unreachable by name; no mount and no holder | m1's check; `aside`; `aside_binds0`; `aside_hold0` | `unmove`: needs none (the gate stays false until x5) |
| m10a (a server on W) | nothing leads out of W | `links0(S0)`; m7 | `unmove`: x1 first |
| m12 (the commit) | no write to a tree since S0; the new layout mounts and its database starts | `diff(S0,S1)`, by the file system; `aside_binds0`, `aside_hold0` again; m10a | `unmove` |
| m17 (the finished state) | no write to the abandoned trees since S1 | m15, the step before: `diff(S1,S2)` or its acknowledgement, `aside_binds0`, `aside_hold0`. A later write is W1c's `diff(S2,S3)` | `move-state`: Q, then m13 |
| x2 (the delete) | the private server, any holder of W | the run directory gone; not mounted; `w_quiet` | `unmove`: x1 first |
| x5 (writers permitted on the old layout) | the old layout whole | `inplace` | `unmove`: x1 to x4 are idempotent |

After a reboot (`+w1e`; every mount and the private namespace are gone;
no process survives; the renames, mount points and tombstones stay). The
system that boots is the profile's default, the same closure in every
row; the last two rows are a generation from before G0 chosen by hand.

| Chain | State | At the tree names | Mounts after the gate's start | Writers of the state | Controller | Maintenance units | |
| --- | --- | --- | --- | --- | --- | --- | --- |
| B | `home(e)`, `dirs` | the trees | none (the record names are links) | run | runs | run | +w1e |
| B | `moving(e)` before m2 finished | some trees, some mount points, at most one empty plain stand-in (the exchange done, the flag not yet); never an absent name | none: the gate's start fails on `H.state` before any mount | refused | refused | refused | +w1f |
| B | `moving(e)` after m2 | mount points | none; W exists, bound nowhere | refused | refused | refused | +w1e |
| B | `unmoving(e)` | mount points or trees, by how far x4 got | as above | refused | refused | refused | +w1e |
| B | `relaid(e)` | mount points | `mounts(subvol)` | run | runs | refused | +w1e |
| B | `home(e)`, `subvol` | mount points | `mounts(subvol)` | run | runs | run | +w1e |
| B | `moving` after m2, `unmoving`, `relaid`, or `home` of `subvol`; a generation from before G0 (until m18 removes them) | mount points, nothing mounted | none | every writer fails at its first create in an empty immutable directory, or on a tombstone | fails the same way | run unconditionally; they write no tree; a backup from before G0b stores empty directories and reports success, which is one reason m18 removes those generations | +w1e |
| B | `home(e)`, `dirs`; a generation from before G0 | the trees | none | run, without the gate, as before G0 | runs | run | +w1c |

**What the model must gain** before it is run on these rows:
- an action **deploy**, as three steps (take the lock, check, switch) so
  that an operation cannot begin between the check and the switch;
  enabled in every state, with the verdict of `DEPLOY_OK`; when allowed
  it restarts units and must change no fact;
- m2 as one step per name and two acts per step (exchange, flag), with
  the writer of a generation from before G0 able to write into an
  unflagged stand-in;
- an action **boot of a generation from before G0**, whose writers ignore
  the gate and succeed only when `inplace`;
- an action **the handoff file is lost or torn**, one copy or both, in
  every state, with `init-home` and `restore-handoff` as modelled
  operations; the property: with one copy lost nothing changes; with both
  lost, neither repair can produce a state that permits a writer on a
  layout other than the one that holds the last accepted write;
- **mounts as facts per namespace class** (the host's; a dependent's,
  which dies with it; a survivor's, which keeps what it had): the host's
  unmount must not be read as "no holder";
- an actor **hidden holder**, which m3 may miss, that may write to the
  set-aside trees at any time; the property is that every such write
  before m17 is named by a difference, and none is lost silently;
- the acknowledgement input of m15;
- **`init-home`**, not modelled yet. To be modelled it must satisfy: its
  precondition reads only facts (no readable file for this host,
  `inplace`, nothing at `w_path`, nothing mounted at the state's place);
  it makes one durable write and no effect; and the property to check is
  that it is refused in every world reachable after m2 has begun and
  before x4 has ended, and in every world after m12, so it can never
  declare the old layout home while a tombstone stands or W holds a
  write. The adversary gains "the handoff file is lost or torn" as an
  action in every state.

Confirmed or corrected: a failed gate start leaves its mounts and no
active gate (corrected: there is no view any more); a start of an active
gate re-reads nothing; maintenance units of a
generation from before G0 run unconditionally; m0 refuses under such a
system; a hidden holder's write after m17 is W1c's.

Writers stay one boolean per layout. No finding depends on writers per
tree: a writer that skips the gate is the second action above, and a
tree left out of the copy is `subvols0` and m7, which are checks on
programs, not states.

Host facts, for 4.8:

| # | Fact | Standing |
| --- | --- | --- |
| U14 | A stop of the gate reaches a dependent that was running before it required the gate | UNVERIFIED: test machine, with G0b |
| U15 | The time of three snapshots of the real root subvolume and of two differences without data | UNVERIFIED: scratch on node B |
| U16 | The difference names every write, delete and rename, through a descriptor or a mapping | settled (4.8) |
| U17 | An immutable empty file at a name refuses every use of the name | **SETTLED** (lead, scratch btrfs on the site host), as root: open for write and append, mkdir at and under the name, a rename of a directory or a file onto it, its removal, its rename away, its replacement by a link, and a bind of a directory over it are all refused. **Not measured**: a bind of a file over it. Clearing the flag as root removes it: the tombstone stops accidents, units and old generations, not an operator |
| U18 | (frame A's fact: systemd and the stores through links) | measured in part by the lead; **no longer used**: frame A is not built |
| U20 | A parent grant over the gate's mounts; a state directory on a mounted name | **SETTLED in part** (lead, scratch on the site host): a strictly protected unit granted the parent read-write writes under a tree bound beneath it before the unit started (it lands in W) and writes a sibling; with the mount absent its write into the bare immutable directory is refused; with no grant the mounted tree is read-only to it. **Not measured**: a state-directory setting on a mounted name; an inaccessible-path setting on a mounted tree. Both on T1, **before G0b deploys** |
| U21 | tmpfiles on a bare immutable directory | **SETTLED** (same place): `d` and `z` rules and a `d` for a subdirectory fail and the tool exits 73; with the mount present they exit 0 and the subdirectory is made in W. **Not measured**: what a real system switch does with exit 73 (T1). **Choice, kept as written**: the tree rules leave the general run and the rules unit applies them after the gate. Ordering the gate before the general run instead would leave every boot and every switch in an in-progress state, where the gate is false by design, failing with 73; with the rules moved, the general run never names a tree, and a deploy on a host whose gate is down is refused whole by `DEPLOY_OK` before anything is switched |
| M3 | Immutable empty directory as a mount point | measured by the lead (8.1): create, mkdir, rmdir, rename away refused for root; bind over it succeeds; a unit started before the mount is refused its write; a unit with the mount keeps it after the host unmounts, and the host's unmount succeeds while that unit holds a file |
| M4 | The atomic exchange (m2, x4) | measured by the lead (scratch btrfs on the site host; coreutils 9.11 on both hosts has `mv --exchange`): the exchange of a tree with a plain empty stand-in directory succeeds, the name then holds the empty directory and the tree is at the stand-in's name; with the stand-in already immutable it is refused, so the flag is set after the exchange; with a process holding an open file and its working directory inside the tree it still succeeds, and the holder's later write through the descriptor lands in the moved tree, where `aside_hold0` and the difference find it; the flag on the directory then at the name refuses a write; an exchange across two subvolumes is refused. **Rule**: the stand-in, the set-aside directory and the tree are in the same subvolume, the root's; m0 refuses otherwise |
| U19 | A rename under a bind held in another mount namespace | **SETTLED** (same place): the rename succeeds; the host's mount table does not show the bind; a read of every process's table finds it, with the new name as its root; a write through the bind after the rename lands in the renamed tree, where the difference names it |
| M1 | Node B: the subvolumes are the root, the data and swap subvolumes, three of the system's own, and the legacy corpus store under the old directory; no mount lies under the old directory or the database's; processes run in at least five mount namespaces | measured by the lead, read-only |
| M2 | Node B: the database directory has no tablespace and `pg_wal` is a directory; extended attributes exist under the old directory; 208 of 476 GiB are free | measured by the lead; m4 and m0 prove them again each run |

Cases of section 5 outside the model, which knows states and steps and
not programs or evaluations:

| Case | Why a model cannot carry it | What carries it |
| --- | --- | --- |
| F70 | it is about effects the tables do not name | W1a's scratch test: a digest of the unit state, the old names and every mount table before and after `status` and every m0 refusal; a kill inside m4 |
| F72 | it is the absence of a check | T1, with a dummy writer that deletes and consumes files after m13 |
| F73, F75, F76, F81 | they are how a program reads a tree | W1a's unit tests and scratch runs: an unreadable tree, a failing `find`, an empty sample, a nested subvolume, a link leaving a tree, an attribute |
| F82 to F88 | they are properties of the evaluated configuration, of a deploy and of other programs (the backup, tmpfiles) | the evaluation test in CI with its fixture units; T1 |

## Appendix B. Ready to build (`+w1e`)

What the lead hands to builders. Paths marked "new" are proposed names;
no two stations own the same file. Each station is one builder in its own
lane and one review. The model check (lane `switch-h0`,
`internal/homeswitch/`) is the oracle for every table row and is owned by
H0 alone. Station V1 (the view) is deleted.

| Station | Lands | Proves | Owns | After |
| --- | --- | --- | --- | --- |
| H0 | Appendix A and A.8 as tables, with A.8's additions | the check, on A.8 as it now stands | `internal/homeswitch/` | |
| H1 | the handoff file's format with two copies and a sequence number, the copy inside the state, writer and reader, the records, the host lock, `status`, `init-home`, `restore-handoff` | cut and torn writes on a loop image, one copy and both; `status` under a held lock; both repairs' refusals | new `internal/handoff/`, new `cmd/choir-handoff/` | H0 |
| G0a | the final gate program and its unit, required by nothing, unsandboxed; the rules unit and its file; the two record names as links; activation writes the first file | deployed: `status` on both hosts reads the first file; the gate starts by hand and is true on the old layout; it is true again after a boot | `scripts/choir-state-gate`, new `nix/choir-handoff.nix` | H1 | 
| G0b | every writer and reader of a tree requires the gate; the two record paths point at the two names; the tree rules leave the general run; the build-time check with its three new assertions; `DEPLOY_OK` in the wrapper; the credential scripts; the backup's check | T1; then deployed in an announced restart: every writer a dependent of an active gate | `nix/choir-home-state.nix` (from lane `state-layout`), `nix/choir-home-paths.nix`, the tmpfiles block of `nix/choir-home.nix`, new `scripts/test-state-gate-eval.sh`, `scripts/node-b-ci-gate`, `nix/deploy-mail-creds.sh`, `nix/deploy-provider-creds.sh`, `scripts/off-host-backup.sh` | G0a deployed; **T0 green on the test machine before G0b deploys to any host** |
| W1a | `move-state` and `unmove` as A.8, per 8.5 | scratch on real btrfs: m2 to m11 and x1 to x4 with a kill after each; F69 to F76, F81; U15 | `scripts/home-state-move`, `scripts/test-home-state-move.sh`, `docs/reference/HOME-STATE-LAYOUT.md` | H1; the copy and verification can start at once |
| T0 | the test machine with G0b's closure, before any host has it | the T0 lines of the list below | new `nix/tests/home-state-gate.nix` | G0b built |
| T1 | the same machine, the move | the T1 lines of the list below | new `nix/tests/home-state-move.nix` | T0, W1a built |
| W1b | window 1 on node B, in the pre-approved window | the deployed proof: `home(e)` of layout `subvol`, the tape's head extends, home healthy, the next backup holds the trees | no file; the lead's run and its record | G0b deployed, T1 green, W1a reviewed |
| W1c | the deletion of the set-aside trees, on the owner's word | `diff(S2,S3)` names nothing, or what it names is reconciled; then the trees, S2 and S3 deleted | no file; the lead's act | W1b, and the owner |
| S1 | shipping's five verbs | its real tier | lane `state-ship`'s files | nothing |
| H2 to H6 | the switch's operations, as 4.10, with the gate's mounts and A.7's note on namespaces | as 4.10 | new files under `cmd/choir-handoff/` per operation, split so H2 and H3 touch different files | H1, G0b, S1; H2 and H3 in parallel |

In parallel from today, by separate builders: H1, S1, and W1a's copy and
verification. Then G0a, then G0b (each changes the systems of both hosts,
so one at a time). T1 before node B is touched by the move. Window 1
waits for no switch station. 4.10 governs H2 to H6.

**The one measurement list** (`+w1g`; both seats' lists merged). Each
line passes only as written.

| # | On | Measure | Passes when |
| --- | --- | --- | --- |
| 1 | T0 | the gate after G0a on the old layout, by hand and after a boot | GATE true; nothing mounted; the two links resolve |
| 2 | T0 | G0b's deploy over a running G0a | the gate's start time unchanged; every writer and reader its dependent; a tree rule's effect present |
| 3 | T0 | a gate start that fails half way (one mount made), then again | no dependent started; the second start completes; no mount made twice |
| 4 | T0 | the host's mount table and each dependent's after the gate's start under the new layout, with the units' real sandboxing; the same with a gate given the home defaults | every bind in the host's table and in each dependent's; the sandboxed gate fails the build check |
| 5 | T0 | U14: stop the gate with dependents started before they required it, one of them with a socket | all stopped; a socket's start in the gap is seen by the proof; none restarts by itself |
| 6 | T0 | U20's rest: a state-directory setting on a mounted name and on a bare immutable one; an inaccessible-path setting on a mounted tree | mounted: starts, owner and mode in W unchanged; bare: the start fails; the hidden tree is hidden |
| 7 | T0 | HZ1: PostgreSQL on a bare immutable directory with the gate down, on the default system and on a generation from before G0 | no cluster made, in either |
| 8 | T0 | PostgreSQL and each embedded store on mounted names: write, kill with signal 9, restart | each recovers with its data |
| 9 | T0 | a boot and a real system switch with the gate down, and with it up | the general tmpfiles run and the switch succeed (no rule names a tree); the rules unit fails closed when down and applies when up; the deploy's verdict is as `DEPLOY_OK` says |
| 10 | T0 | the lock: a deploy and an operation racing; signal 9 to each; a reboot; a killed operation's children | never both inside; the lock is free after the kill; no child holds it; the refused deploy left the floor unmoved |
| 11 | T0 | the credential scripts and the pointer path in an in-progress state | nothing restarted, nothing created at a tree's name |
| 12 | T0 | the backup with the gate down, with a bare name among the optional paths, and after the move; the meters and sweeps across the mounts | refuses when down or bare; after the move a restore listing shows the trees once; no meter counts a tree twice; the set-aside directory is in no run |
| 13 | T0 | a changed gate program in a later closure | neither the gate nor a dependent restarts; the change is live after a boot |
| 14 | T0 | the handoff file: tear one copy and both, body first and number first, in every finished state; `restore-handoff` with W mounted and after a boot; a stale copy in W; `init-home` in every state from m2 to x4 and after m12 | one torn: nothing changes and the alert fires; both: the right repair is accepted and the other refused; a stale copy is refused |
| 15 | scratch | U15 on node B's real root: three snapshots and two differences without data | the sum fits the window's budget, stated before the run |
| 16 | T1 | every row of A.8 with a kill, and a kill then a reboot, after each step; in m2 between every exchange and its flag; in x4 between clearing a flag and the exchange | exactly one of `move-state` and `unmove` accepted; it ends in `home(e)` of one layout; no name is ever absent |
| 17 | T1 | a generation from before G0 booted in every state, writing at every name | writes land only when `inplace`; elsewhere each fails; a write into an unflagged stand-in makes `unmove` exit 4 naming it |
| 18 | T1 | m15 with every service running on W, and again with a hidden holder (a descriptor, a mapping, a bind in another namespace) writing a set-aside tree | passes in the first; names the path in the second |
| 19 | T1 | the controller after m13 with machines that outlived its stop | it adopts them; none holds a set-aside file |
| 20 | T1 | a file bound over a tombstone; a search of the Go code and a run for anything that renames or replaces a tree's top directory | the bind is refused or `aside_binds0` names it; nothing replaces a top directory |
| 21 | CI | the build check's fixtures: a script body, an environment file, a parent grant, a reader not ordered after the gate, a tmpfiles rule from another module, a sandboxed gate, a writers entry naming no unit | each fails the build alone |

Open after this amendment: nothing on paper. Lines 1 to 21 are the
remaining proof; none needs node B except line 15 and W1b.
