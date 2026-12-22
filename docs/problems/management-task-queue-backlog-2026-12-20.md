# Management task queue holds about 2,780 tasks, oldest 2.7 days (2026-12-20)

Status: partly fixed in code, not deployed, not proved (K19 T0). The record's
mutation class is green; the fix is orange (rollback: revert). Root cause fixed
in code 2026-12-21 (Slice 3, red; lane, not deployed, not proved on d@e): see
"Fix, Slice 3" below. Found while
auditing the Yaegi RLMs
([textures-are-exact-and-yaegi-rlm-audit-2026-12-20](../design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md)).

## Problem

The paper computer's management task queue does not drain. Intake tasks wait
days while arrivals continue.

## Evidence

All read-only, 2026-12-20, from Node B: the paper VM's console
(`vm-state/<paper>/console.log*`, five retained files, 03:50 to 09:19 UTC, 5.5
hours, with two planned restarts at 04:39 and about 09:00), the
`go-choir-gateway` journal since 02:00, and the code at `origin/main`
(179823b2c). No `data.img` was mounted, no key minted, nothing written. The run
ledger and the task rows were not read (they need an owner-scoped key).

### The queue and its rates

The `runtime: management task queue:` line, 73 lines between 03:51:37 and
09:17:29 (5.43 h): queued 2,708 to 2,782, oldest 219,457 s to 234,787 s,
`slots=4` on every line.

| | per hour |
| --- | --- |
| tasks started (75) and closed (76) | 13.8 and 14.0 |
| arrivals (queue growth 74 plus starts 75) | 27.4 |
| net growth | +13.6 |

The earlier window (02:03 to 07:23, 107 closes) drained about 20 an hour; the
two planned restarts lowered this one. Started
tasks lease 3.1 captures on average (380 captures in 123 tasks over 7.2 h): 53
of 123 hold one capture, 12 hold twelve and carry 144 of the 380.

### Why `slots=4`

It is a constant, not a configuration. `provideriface.DefaultManagementTaskSlots`
is 4 and `MaxManagementTaskSlots` is 8
([config.go](../../internal/provideriface/config.go)); only the env
`RUNTIME_MANAGEMENT_TASK_SLOTS` raises it and nothing in `nix/` or the VM's
environment sets it. The 8 the change log
([changes.md](../changes.md), the task-queue entry) calls "as wide as the most
task slots" is the cap and the width of the task's dispatcher lane
(`internal/actorruntime/adapter.go`), not K. The queue line says `slots=4`
because K is 4.

### What a task costs, and where

Tasks that started and closed in the window (73): mean 648 slot-seconds a task
(done 38 at median 377 s; deadline 17 at 850 s; run failed 14 at 764 s;
passivated 4). The 17 deadline and 14 failed rows hold 62% of the slot-time.
Of 76 started runs, 18 (24%) ended at the activation deadline and 13 (17%)
failed with "model call exceeded its per-call timeout (3m0s)" (one more on the
event appender's pin call).

The slot is held long before the model is called. For the 58 runs that have both
a first model call and a closure: start to first model call median 257 s (p90
833 s), first to last call median 150 s, last call to closure median 77 s. 52%
of all slot-seconds pass before the first model call, and 17 of the 76 started
runs made no model call at all. One run was claimed at 04:26:12 and called the
model at 04:32:38; another was claimed at 05:01:26 and read its first capture at
05:25:59, 14 minutes past its 10-minute activation budget.

### The slots were not even full

Mean `running` was 3.07 of 4 over the 73 queue lines (3.15 outside the two
restart windows) with 2,700 queued: about a fifth of the capacity idle (all four
slots busy on 31 samples, three on 27, two or fewer on 15). A closure mints the
durable start wake of the next queued task, and that wake crosses the shared
actor wake sweep, which dispatches one wake at a time. The console's `actor
wake latency` line (the wake's mint to its dispatch, then the dispatch itself;
printed only when either is 2 s or more) has 229 task wake lines in 5.5 hours:
waited median 23 s, mean 83 s, p90 3m46s, max 16m33s; dispatch median 2.2 s
(1.6 to 48 s). The sweep's dispatch is a tape write on a saturated store, so a
wake waits behind every desk's wakes. About a third of those wakes are
closures' (76 closes): at the mean wait that is about 8% of the four slots; the
rest of the idle is not attributed.

### The task lane was full of something that is not a task

`dispatcher: activation wait agent=management-task:...` has 163 lines; the 81
with `cause=noroom` show the lane (8 wide) at 7.9 of 8 on average while the
started and closed lines show 3.8 task rows open. Claimed tasks waited 2m45s,
9m21s, 10m59s and 14m14s for a lane slot before their run began, holding a slot
the whole time. Who holds the other four is **not identified**: the dispatcher
logged only the waiter. (The wait line now names the holders.)

### What is not the cause, in this window

- **Provider parking.** The gateway journal since 02:00 has 2,311 inference
  requests to the task model, 12 `ratelimit` lines for it, 9 "every OpenCode key
  is parked" refusals and two keys parked: about one refusal an hour. The 1,185
  parkings in 4.3 days were about 11 an hour; they were not the limit now. The
  3-minute call timeouts (17% of runs) are the model's latency tail, a separate
  provider problem.
- **`run_memory_agent_list`.** 123 slow lines: management 47 (the persistent
  desk, 20,646 rows a read, median 3.5 s), research 40, texture 29,
  management-task 7 (1.8 to 3.9 s each). On the task path that is about 25
  seconds in 5.5 hours.
- **Duplicated captures.** A capture leased to an open task cannot be leased or
  disposed again (`captureDelegable`, the store's lease check), so one capture
  is never in two queued tasks. Whether queued tasks are about the same event or
  URL is unread.
- **`store_stalled`.** 162 lines, 03:59 to 09:19, every holder stack inside
  sqlite's `_seekAndRead < _unixRead` (a disk read) in `objectgraph` reads. At
  03:59 the write pool (one connection) had 46,444 waits for 2,898,680 ms and the
  read pool (four) 26,871 waits for 5,199,611 ms: about 62 ms and 193 ms a wait,
  counters since boot. This is the shared substrate under every desk. It probably
  lengthens the start phase, but this data cannot say how much; recorded as a
  residual, not fixed here.

## Belief

The queue is throughput-bound, not stuck: tasks start and close continuously and
`running` reaches the slot count. The backlog is deeper than the drain can
cover (2,780 tasks is about 200 hours at 13.8 an hour, longer while arrivals run
at 27).

The causes, by what the evidence shows (confidence in each as a cause):

1. **K = 4 cannot keep up with the arrivals even fully busy** (high). Arrivals
   27.4 an hour times 648 s is 4.9 slots; four slots at 648 s drain 22 an hour.
2. **Slots sat idle while 2,700 tasks queued, in part waiting for the shared
   wake sweep** (high that they idled; medium on the sweep's share, about 8%
   of the capacity).
3. **A claimed task's run waits for a dispatcher lane slot the lane does not
   have to spare** (high that it happens; low on who holds the slots).
4. **A run's own start takes about half its slot-time** (high that it does;
   medium that it is the store: the opening reads the story page and candidates
   through a store whose reads queue 193 ms each).
5. **The model's latency tail ends 17% of runs at the 3-minute call timeout**
   (high); not changed here.

Not belief: that old queued tasks are covered by newer ones. Nothing readable
says so, and D3 of the K19 goal file allows closing only a task whose covering
task the trace names. Nothing was closed or superseded.

## Fix (orange; rollback: revert)

1. A task run's end starts the next queued task at once
   (`requestManagementTaskStart`), instead of waiting for the wake sweep. The
   durable wake stays as the backstop; a crash boot's closures start nothing.
2. `DefaultManagementTaskSlots` is 8 (the cap): the 4.9 slots the arrivals need
   with margin, 17 MiB a task.
3. The task lane is 16 wide, twice the most task slots, so the activations that
   are not live runs cannot fill it against a claimed task's run.
4. Observation: the queue line and `/api/runtime/observability` carry
   `queued_captures`; the dispatcher's `noroom` wait line names the lane's
   holders with their ages.

Even with these the backlog does not clear quickly. At the measured cost a full
eight slots drain 44 an hour against 27 arriving: a net 17 an hour, 6.8 days for
2,780. The per-task cost (items 4 and 5) is what has to fall, and what the
holders line and a read of the run ledger will say.

## Fix, Slice 3: Capture Desk cutover and supersede (red; rollback: revert)

The 2026-12-21 live observation below shows that more slots only add contention
to a queue that is the wrong shape: one per-poll task per arrival. Slice 3
([design](../design/capture-desk-entity-visuals-and-exact-textures-2026-12-21.md);
[change](../changes/2026-12-21-capture-desk-cutover-and-legacy-task-supersede.md)):

1. A capture arrival mints no management task. It is stamped `routed_to:
   capture_desk`, wakes no one, and its captures go through the Capture Desk's
   local-region router (attach, backs, forecast surprise casts, beat sweep).
   New arrivals add nothing to this queue.
2. `SupersedeLegacyIntakeTasks` closes the queued host-minted intake tasks with
   closure reason `superseded` (owner 2026-12-21: "Yes, mark old tasks
   superseded"; K19 D3 allows it as reversible): rows kept, captures unfated and
   delegable again, leases released, no wake, no next-task start, bounded by a
   limit, idempotent. Running tasks and tasks management delegated are left
   alone. Nothing calls it yet: it runs as a host call once the cutover is
   proved on d@e, so the backlog clears in one pass instead of draining for
   days.

Still open: whether the Capture Desk's wakes carry captures to stories at the
rate the task queue did (the live proof), who triggers the sweep on the paper,
and the store contention under `objectgraph` reads the 2026-12-21 observation
names, which this change does not touch.

Update, same day: the premature live-arrival part of Slice 3 was rolled back
after the paper stopped publishing and OOM-killed (`paper-oom-and-premature-
capture-desk-cutover-2026-12-21.md`). Live capture arrivals mint their intake
task and opening Cast again while keeping the Capture Desk's world-machine
writes; `SupersedeLegacyIntakeTasks` remains available as a host call, to run
once the Capture Desk actually opens and feeds stories.

## Remaining error

- Who holds the lane (item 3): the next `noroom` line says.
- Whether queued tasks cover one another (same event, same URL, same story): the
  task rows and run ledger need an owner-scoped read. Until then no task is
  superseded.
- How much of the start phase is the store: a per-phase timing of the task
  opening is the measurement.
- Whether eight slots raise the store's stalls enough to cost more than they
  gain: read `store_stalled` and `running` after the deploy.

## Proof to take after the deploy

On staging, the paper's `runtime: management task queue:` line: `slots=8`, the
mean `running` over an hour against 3.07, `queued` falling or flat, and the
`actor wake latency` waits for task-start wakes no longer the slot gap. The
next `cause=noroom` task-lane line shows its `holders=`.

## Post-deploy live observation (2026-12-21, `10:32`–`11:44 UTC`)

Read-only inspection of the live paper VM console on Node B
(`/var/lib/go-choir/vm-state/vm-1669020adcece51c2f5ff9b6df399ef5/console.log`,
`71 min` window, `10:32:41`–`11:43:59 UTC`) directly answers the remaining-error
question about whether raising `slots` from 4 to 8 worsens store stalls:

- **Queue depth still growing:** `queued` rose from `2,945` (`oldest_age_s=268047`,
  `queued_captures=10696`) at `10:45:44Z` to `2,986` (`oldest_age_s=270616` =
  3.13 days, `queued_captures=10834`) at `11:41:22Z` (+41 tasks / +138 captures
  in 56 min), despite `running=8 slots=8` on every sample. Only `9`
  `management_task` cell summaries completed in the 71-minute window (~7.6/hr).
- **Store contention jumped 13× on the write pool:** at `11:43:59Z`,
  `write_pool{max_open=1 open=1 in_use=1 wait_count=41757 wait_ms=34725278}`
  (**832 ms** mean wait, vs. 62 ms pre-T0) and
  `read_pool{max_open=4 open=4 in_use=4 wait_count=41226 wait_ms=6168678}`
  (**150 ms** mean wait). Between `11:32:13Z` and `11:43:59Z` (11.7 wall-clock
  minutes), `write_pool` accrued `+1,928` waits (`+1,252,548 ms` = 20.9 min of
  serialized wait) and `read_pool` accrued `+2,380` waits (`+991,046 ms` = 16.5
  min), with holder stacks in SQLite `_seekAndRead < _unixRead` inside
  `objectgraph.(*SQLStore).GetObject`, `ListObjectsByMetadata`,
  `ReadObjectSnapshotFiltered`, `GetObjectByMetadata`, and
  `actor.(*SQLiteLog).PendingAgents`.
- **Lane holders identified:** `dispatcher: activation wait ... cause=noroom`
  occurred `175` times (`67` for `management-task`), with `slots=12/12`
  (`due_agents=457`) held for 11–35 minutes per run by active `texture:*` and
  `research:*` agents (`texture:10ccb9e6` 34m52s, `texture:d66e92d3` 24m16s,
  `research:efed4a29` 17m27s).
- **Implication:** raising `slots` to 8 confirmed the residual hypothesis:
  without reducing per-run SQLite read/write pressure (or superseding covered
  tasks under D3), higher concurrency amplifies `write_pool` serialization
  enough to cut net task completion rate. Next structural target is the
  paper-VM SQLite read/write hotspot (`objectgraph` scans & `write_pool`
  serialization) rather than raising slots further.
