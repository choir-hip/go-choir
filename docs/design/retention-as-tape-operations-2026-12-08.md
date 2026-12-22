# Retention as tape operations (K7 station R1)

Standing: undecided | kind: wanted | settled-by: nothing; built in lane k7-retention and not deployed, to be settled by the deployed reading named in docs/calibration/claims/20261208T2330Z-retention-carry-slot-cap.md

Status: built in lane `k7-retention`, not deployed, not proved on the paper.
Class red (the tape, retirement operations, the replay that applies them).
Mission: `docs/definitions/choir-autopaper-at-scale-2026-12-08.md`, station R1.
Evidence: the investigation "why the paper's state.db is 82 GiB" (2026-12-08),
whose figures are the only ones used here; no new reading was taken on the paper.

## What exists, and what this adds

Retention today is two daily tape operations, both applied by replay at the
position they were appended, so a rebuilt store equals the live one:

- `object_retire_recorded` removes `choir.event` rows of named event kinds from
  a recorded half-open slice `[updated_from, updated_before)` of at most 24
  hours (the emitter writes one-hour slices). The window is chosen by the live
  job from the wall clock, and written into the op; replay never reads a clock.
  `internal/store/telemetry_retire.go` holds the groups, `object_retire.go` the
  apply.
- `run_memory_retire_recorded` removes the entries of the runs it names (at most
  100 a op). The age rules are judged by the live pass; the op carries run ids.

This station adds: a closed retention decision for every event kind with a
validator that enforces it, a row bound on every retire op, an age cap on the
carry-slot rule, and an event-kind split in the composition reading. It adds no
retire group. It adds no new op kind, so an older binary replays the new
ops exactly as it replays the old ones.

## Determinism: how age is kept off the replay

Both ops are a function of the tape: the slice or the run ids are inside the
op. The age rule is evaluated once, by the live job, at append time. The one
fact a retire op reads that is not in the op is the set of event ids the run
acceptances cite (`keep_cited`); replay reads it from the store at the op's
position. The live job's snapshot of that set (taken to avoid a 14 GB read a
run) is used by an apply only while a fingerprint of the acceptances (count,
newest update, newest content hash) still equals the one taken with the snapshot;
otherwise the apply reads them in its own transaction, as replay does. The
fingerprint is a hash over every acceptance's id, content hash, tombstone and
superseded_by in id order, so it depends on no clock and changes whenever a body
changes; it costs one pass over the acceptance headers per `keep_cited` op, and
the apply computes it inside the batch transaction. Cost: a full scan of the
acceptance headers and a sha256 per `keep_cited` op (not per pass); recomputing only when the table's row count or
max rowid moved is not safe, because an acceptance is rewritten in place.
`TestRetireKeepsALineCitedByAnAcceptanceRecordedMidPass`. A test
replays the tape under a different cap and window and gets the same rows
(`TestRetentionRebuildFromTapeEqualsLiveAndKeepsLearningRecords`). Nothing in
this change reads the clock inside a projection.

## The reader audit (standing question 4)

Method: every reference to the kind found by search, in Go (by constant name and
by literal), in the frontend, in scripts. A kind with any reader that cannot be
bounded in age is not retired. "Window" is the age after which nothing reads it.

### Retired from events by this change: nothing new

Review rounds 1 and 2 (2026-12-08) took the proposed group down to nothing. The
standing question's rule is that a kind with a reader you cannot bound is not
retired, and none of the four candidates passes:

| Kind | Reader that cannot be bounded | Decision |
| --- | --- | --- |
| `loop.delta` | `agentcore/run_memory.go:1317` counts deltas ("omitted_delta_events") in the compaction summary of a live or re-warmed run, and passivated runs are kept forever; also the run events API (`api.go:463`, `api_run_events.go:73`) and `live_ws.go:79` catch-up. No record cites a delta's id (acceptances cite lifecycle, document-revision and compaction lines: `run_acceptance.go` `addEventEvidence` callers). Its volume on the paper is unmeasured, so there is no measured gain to weigh against a changed summary | deferred |
| `loop.compaction.completed` | a stored acceptance cites it and IS recomputed: `agentcore/api.go:389` and `run_acceptance.go:50-179` re-synthesise it from the trajectory's events and upsert it, so a retired line drops out of the next synthesis | deferred |
| `loop.compaction.started`, `loop.retry` | read by a re-warmed passivated or blocked run's compaction summary (`run_memory.go`) | deferred |

The six kinds the daily job already retired (`tool.invoked`,
`texture.agent_revision.progress`, `loop.progress`, `desk.cell`, `desk.egress`,
`tool.result`) are exactly as on origin/main. What the change retires is
completed document-agent carry slots that finished 30 days or more before a pass
(below).

What it adds around that: the decision for every event kind, a validator that
refuses any other kind, a row bound on every retire op, the live-equals-replay
fix for the cited-id snapshot, and a composition reading split by event kind,
which is what lets the deferred kinds be proposed again with numbers.

### Not retired, and why

| Kind or class | Why left | What would let it move |
| --- | --- | --- |
| `desk.cell.summary` (added 2026-12-22) | a run's cell failure-class counts, evidence for desk learning; one small line per run, counts only | a learning fold that holds the counts |
| `model.served`, `search.served` | read by `DocumentModelProvenance` for as long as the document lives; evidence of which model produced which claim | a decision that provenance moves into the document's own record |
| `disclosure.decision`, `trust.breaker`, `system1.judgment`, `story.relation`, `story.entities`, `calibration.read`, `texture.search.queried` and the `texture.*` canonical and decision events, `email.draft.*`, `platform.computer.*` | learning, authority or custody records: exempt by kind | none in this station |
| `loop.delta`, `loop.retry`, `loop.compaction.started`, `loop.compaction.completed` | see the table above | a composition reading by event kind, the acceptance re-synthesis keeping what it holds, and a rule keyed on a run's state recorded on the op |
| `loop.submitted`, `loop.started`, `loop.completed`, `loop.failed`, `loop.blocked`, `loop.cancelled`, `activation.passivated` | `agentcore/search_run_summary.go` reads `loop.started` of a run of any age; `trace_tail` and `trace_run_assemble` read all of them; the run events API; no bound on any of these readers. The existing code comment calls them "product reads" | a per-kind composition reading (this change makes one possible) and a decision on the trace tools' age |
| `runtime.health`, `runtime.degraded` | read by `agentcore/api.go` and the compute monitor; rare, so little to gain without a measured volume | the per-kind reading |
| `channel.message`, `browser.*`, `desktop.*`, `content.item.created`, `media.*`, `theme.updated`, `setting.updated`, `file.changed` | owner acts and product state a reader or a replay follows | none |
| every non-event object kind (commitment records, support and oped verdicts, citation checks, capture labels, dispositions and overrides, source references and entities, world events, event membership, run acceptances, attestations, review, consent, publications, revisions, commands, runs) | a retire op may name only `choir.event` (`ObjectRetireProjection.Validate`); `TestRetireOpNamesOnlyChoirEvent` sweeps every `choir.<name>` literal in the source and fails if a retire op can name any other | a station that writes a reader audit for that class and widens the validator and the test together |
| passivated and blocked runs' run memory | `kept_state_passivated` and `kept_state_blocked` today: a passivated run can be re-warmed, a blocked one resumed; no age is known after which neither happens | a census of how many such runs are older than 30 days (the census reports them by disposition) |

### Carry-slot age cap

`LatestActorRunMemoryEntries` takes the newest completed or passivated run of a
document custodian's agent that holds a message or compaction entry
(`run_memory_carry.go`). The retirement keeps the newest two such runs of every
document agent whatever their age. On the paper (reading of 2026-12-07 23:04 to
23:33 UTC, 4,386,960 entries) 1,539,241 entries were kept as carry sources aged 7
to 30 days and 584,462 as carry sources over 30 days: 2.12 million, 48 percent,
held by this rule alone.

New rule: a slot whose run finished 30 days or more before the pass takes no
slot (`runMemoryCarryMaxAge`). It is retired by the ordinary rules (terminal
record, past the 7-day window). The age is of the run's finish, the carry order's
own key, so a retired slot is never newer in the carry order than a kept one: the
reader cannot fall through to an older run than the one the cap retired. A
dormant document's agent that wakes finds `ErrNotFound` and starts a fresh
conversation, which is what an agent with one run already does. Tested in
`TestRunMemoryCarryCapRetiresDormantSlotsOnly`. The cap binds completed slots
only: a passivated run is kept by the passivated rule (it can be re-warmed), so a
dormant agent whose last run is passivated still carries it after 30 days
(asserted in the same test). A run whose record has no finished, updated or created time at all
is not judged old (a record with only an old `UpdatedAt` is dated by it).

The reader walks an agent's candidate runs newest first and falls through a run
that holds nothing to the next older one (`carryCandidates`, `run_memory.go`; the
selection calls the same function, there is no second copy of its filters or its
order). So releasing a newer slot while any older run still holds carry entries
would hand the agent the older conversation. The rule, enforced by
`keepCarrySourceSafe` (`run_memory_retire.go`): a run among the newest two holders
of an agent is released only if every older holder is released with it or before
it; otherwise it stays. The check is on entries held, not on the reason: an older
passivated run, a run inside the 7-day window, mixed-owner rows, a record with no
dates, or a run the pass's bound did not reach all pin the newer slots. Release is
oldest first per agent (`plan.order`), one agent's runs contiguous, so after ANY
op (a pass stopping early or failing midway included) each agent's source is the
same as before or none. When an older run was only not reached by the bound, the
safety pass plans it too, oldest first, at most as many as the pass's own bound
(a pass names at most its bound plus the scan cap, 21 times the bound, and usually one to three times it: the plan holds the first bound's worth, and each group taken afterwards is checked against the scan cap before it is taken); a slot whose older holders do not all fit
stays kept this pass, and the next pass pulls the next oldest, so an agent drains
suffix by suffix (`TestBoundedPassesDrainAnAgentOfManyOldRuns`: 14 old runs,
bound 2, no pass over 4 runs). Without the pull a bounded pass whose first runs
were all blocked would retire nothing and never advance. A group the selection
cannot read (an unreadable time, a padded loop id) counts as a holder
(`TestUnreadableOlderGroupBlocksTheNewerSlots`). A slot the rule drops, and a pulled run that is kept, do not
count against the pass bound: the fill reads further groups, in loop id order,
until the pass holds its bound's worth of runs that stay planned (the pull budget counts runs planned at pull time; a later drop can still remove one), so pinned agents
sorting ahead of the retirable runs do not stall a pass
(`TestPinnedAgentDoesNotStallABoundedPass`, `TestManyPinnedAgentsDoNotStallBoundedPasses`).
The scan costs one record read per group and is capped at 20 times the bound (100,000
reads a pass at the production bound of 5,000, against 121,538 runs on the paper on
2026-12-07); a scan is not an op, no tape event. Below the cap a pass retires its
bound whenever that many safe runs exist; if more retirable groups than the cap sort ahead of
the first safe run (each pinned agent contributes at most its two newest slots, so roughly ten times the bound in pinned agents), a pass retires nothing until the pinned ones are fewer:
that is the one remaining way a pass can stall. Replay is unaffected: ops name run ids, the apply is a delete
by loop id and reads no clock or count; the entries other runs held at pass time
decided which ids were named, and the ops in order are the record. Cost: how many
capped slots stay pinned is unknown until the carry-slot census by finish age is
read on the paper; an old passivated run pins its agent's newer slots indefinitely.
Option (b), a recorded stop in the reader, would free those rows and needs a new op
field and a reader change; not built. Tests: `TestBoundedPassNeverHandsTheCarryToAnOlderRun`
(the reviewer's counterexample, pass bound 1), `TestOlderRunKeptForAnyReasonBlocksTheNewerSlots`
(mixed-owner rows, no dates, entries inside the window, passivated),
`TestCarrySourceIsTheSameOrNoneAfterEveryOp` (random agents of one to five runs over
every state, equal and absent finish times, entry ages independent of finish ages,
random pass bounds, checked after every op), and the witness test.

Readers audited: `LatestActorRunMemoryEntries` (the carry; unchanged),
`ListRunMemoryEntries` for a live or just-finished run (unaffected, inside the
window), `get_run_memory_entry` by id (a retired run answers not-found, a visible
refusal as before), the inbox cursor (never retired). The age after which nothing
reads a slot is the cap itself: after 30 days a Texture run on the same document
starts without the carried conversation and rebuilds from the document.

Thirty days is the existing no-record hold. A shorter cap would retire more; the
census by age (7 to 30 days: 1,539,241 entries on the paper) says how much, and
the choice is the owner's after one daily growth reading shows what 30 did.

## The exemption by kind, tested

`types/event_retention.go` decides every EventKind: retired, learning, product or
deferred, with a reason. Three tests hold it:

1. `TestEveryEventKindHasARetentionDecision` parses the constants and fails when
   one has no decision, or a decision has no constant or no reason: a new
   learning kind added without a decision fails the build.
2. `TestRetiredEventKindsAreExactlyTheBatchedTraceLines` and
   `TestRetireGroupsAreExactlyTheKindsDecidedRetired` fail when a group names a
   kind that is not decided retired, or a retired kind has no group.
3. `TestRetireTelemetryNeverRetiresAKindDecidedExempt` seeds an ancient line of
   every kind not decided retired and runs the whole job: every one survives.

The exemption is also enforced at apply: `ObjectRetireProjection.Validate`
(internal/computerevent) refuses any event kind outside
`ObjectRetirableEventKinds`, on the live apply and on replay, and
`TestRetireOpNamesOnlyKindsDecidedRetired` ties that list to the decision table.
Old tapes: the groups of every version of `telemetry_retire.go` in git history
(`git log --follow`) name only `tool.invoked`, `texture.agent_revision.progress`,
`loop.progress`, `desk.cell`, `desk.egress` and `tool.result`; all are on the list,
so every op already on a tape validates. A d@e or lane tape written by a branch
that named another kind would fail to replay: none is known.

The object kinds are held structurally by `TestRetireOpNamesOnlyChoirEvent`.
The whole-job test counts commitment records before and after (unchanged).

## Failure list and tests (written before the code)

| Failure | Test | What makes it fail |
| --- | --- | --- |
| a learning record retired | `TestRetireTelemetryNeverRetiresAKindDecidedExempt`, `TestLearningEvidenceKindsAreNeverRetired`, `TestRetireOpNamesOnlyKindsDecidedRetired` (refused at validation) | adding `model.served` to a group, or loosening Validate |
| an acceptance recorded mid-pass makes live and replay differ | `TestRetireKeepsALineCitedByAnAcceptanceRecordedMidPass` | ignoring the fingerprint |
| one hour of a storm deleted in one transaction | `TestRetireTelemetryBoundsRowsPerOp` | dropping the row cut |
| the cap keyed on the entries, not the finish | `TestRunMemoryCarryCapIsKeyedOnTheRunsFinish` (both directions and the boundary) | keying on `g.last` |
| a group and the decision table drift | `TestRetireGroupsAreExactlyTheKindsDecidedRetired` | removing or widening a group |
| a reader finding a hole | `TestRetireTelemetryKeepsTheDeferredKinds` (loop.delta, loop.retry and the compaction lines kept at any age; the earlier groups still retire) | adding a deferred kind to a group |
| replay from before and after the rule's position diverging; witness diverging | `TestRetentionPassesLeaveARebuildFromTheTapeWitnessEqual` (internal/agentcore: the real `LiveStoreWitness` of the live store equals the rebuilt probe store's and `ReplayCompleteness` is equivalent, after both passes, with a negative control); `TestRetentionRebuildFromTapeEqualsLiveAndKeepsLearningRecords` (internal/store: row equality under a different cap and window at replay, commitment count) | a clock read in the apply, a cap read at replay, a retirement that skipped the tape |
| the cap breaking the carry of a dormant agent that wakes | `TestRunMemoryCarryCapRetiresDormantSlotsOnly` (no fall-through to an older run; in-cap carry intact) | cap raised, or the cap keyed on entry age instead of finish age |
| a resumed planned-restart run | no new path: the pass selects only terminal-record runs; passivated and blocked stay kept (same test) | not covered by a new test beyond the passivated case |
| a rule keyed on wall time at replay | the replay half of the rebuild test | as above |
| an unbounded delete in one transaction | the row cut above: the emitter ends a slice at the `updated_at` of the 5,000th matching row, per table, and records it (ties at the cut go to the next op), so replay deletes the same rows; the existing rest of four times the op's own time and 2,000 ops a group a run | raising the bound |
| deleting rows shrinks the file | not claimed: the file keeps its size; incremental vacuum returns about 1 GiB a day at most |  |

Whole-store equality: proved with the real witness in
`internal/agentcore/retention_witness_test.go`, which rebuilds the store from its
tape through the product's replay probe (`openReplayProbe`, as the self-development
replay tests do) after the telemetry and run-memory passes, and compares
`LiveStoreWitness` of both stores. An earlier draft of the store test hashed rows
by hand and left out the event index and projection heads because they differed at
baseline. That was the store test harness, not the product: it replays a
synthetic tape (`vocabUpcastTapeFromBatches`, `vocab_upcast_deposit_test.go:333`)
whose positions and event ids differ from the recording tape the live store wrote
(`tape_seq` 4 against 3), so those rows differ with no retirement at all. In the
product's own harness the control (before any retirement) is equivalent. The hand
digest is removed. Not covered by the witness test: the row bound and an
acceptance recorded between a pass's snapshot and its op need store knobs that
agentcore cannot reach; `internal/store` tests pin them with row equality.

## Interactions with the other K7 lanes

- `k7-run-memory` (run memory written once a turn): the carry-cap selection reads
  `run_memory_entries` by loop id and the run's record, and appends the existing
  `run_memory_retire_recorded` op with run ids. It assumes nothing about how
  entries are written, only that a run's rows carry a `loop_id`, a kind in
  `runMemoryCarryKinds` and a `created_at`. If that lane writes a turn as one
  entry, the selection works unchanged.
- `k7-source-refs` (source references per revision): this station never retires
  an object other than a `choir.event` row, so no revision, source reference or
  source entity row is touched, and a later revision may inherit from any of them.

## What stays after the rule has run

A rule that has run cannot restore rows to the store: the tape keeps them, the
working store does not. The file does not shrink: deleted pages are reused or go
back at the incremental vacuum's bound.

## As built

- `internal/types/event_retention.go` and its test: the closed decision table.
- `internal/computerevent/projection_batch.go`: `ObjectRetirableEventKinds`, checked by `Validate`.
- `internal/store/telemetry_retire.go`: no new group; the row cut
  (`retireRowBound`, `object_retire.go`); the acceptance fingerprint beside the cited snapshot.
- `internal/store/run_memory_retire.go`: `runMemoryCarryMaxAge`, 30 days.
- `internal/storecomposition/storecomposition.go`: an event line counts under
  `choir.event.<event kind>`.
- Twenty older tests that pin the slot rules at ages of 32 to 50 days lift the
  cap through `carryCapPastTheFixtures`, so they still pin the rules they were
  written for.

## What a live reading would change

1. A composition reading at a quiet hour (`store_composition=start`), now with the
   event kinds split out: it ranks the deferred lifecycle kinds, `runtime.health`
   and the learning kinds by bytes. If `loop.started`, `loop.completed` or
   `loop.failed` hold a large share, a second change can retire them after a longer
   window once the trace tools' age is decided.
2. The run-memory census by finish age of the carry slots (the existing census
   reports them by entry age: 7 to 30 days and over 30 days): a 14-day cap would
   retire part of the 1.54 million.
3. How many passivated and blocked runs are older than 30 days.

## Old tapes and the withdrawn group

`Validate`'s fixed list is proven from main's history (`git log --follow` over
`telemetry_retire.go`: six kinds in every version). The round-1 group of this lane
(`loop.delta`, `loop.retry`, `loop.compaction.*`) was never pushed to main or
deployed, so no real tape holds another kind.

## The true bound of one op

Rows that share one `updated_at` cannot be split by the cut (the slice is a time
range): more than the bound of them go in one op (`TestRetireRowBoundDoesNotSplitOneTimestamp`); event
lines carry nanosecond stamps, so this is a degenerate case. The row bound counts `og_objects` and `choir_events` rows (about 5,000 each). A
telemetry partition's rows (`retirePartitions`) are not row-bounded: the op
retires the slice's rows in each live partition, and the slice is already cut to
the bounded span. Partitions are off by default and none is live on the paper, so
the bound that matters there is the one above; where one is live, an op is bounded
by its slice's width, at most one hour.

## Residual: selection and apply are two steps

Selection reads on the read pool; the apply deletes by loop id and rechecks
nothing (as on origin/main). A run that gains carry entries between the two loses
them, and the property above rests on the entry counts seen at selection. The only
way a terminal run gains entries is `run_reactivated` (`store/lifecycle.go:5706`: it
clears `FinishedAt` and returns the run to a working state). On origin/main the
same window exposes a reactivated run's entries to deletion; here it could also let
an older run that is reactivated and writes between the two steps become the source
after a newer slot is released. A correct recheck would have to run inside the
apply's transaction and decide per op, which would make the apply depend on more
than the op, so replay would differ from live; or be made before the append, which
needs the writer's lock across selection and append. Both are larger than this
change, and the window is the seconds between selection and the op, for a run
reactivated in it, while the run's last entry is over 7 days old. Not built; named.
