# Durable newsroom reload lineage, fresh projection bootstrap, and linear recovery cost (2026-12-29)

Standing: built | kind: happened | settled-by: independent review (DeepSeek #4, #6, #7) and local offline cold-reload tests on c46e5b34229b2024ee93f776139e7b366b31d119

## Clustered failure assessment

Between 2026-12-27 and 2026-12-29, the offline durable newsroom persistence and
recovery subsystem (`internal/newsroom/durable*.go`) accumulated more than three
distinct failures in one week:

1. Mid-batch crash splits across worldmachine, commitments, trajectories, and
   editorial projection (`durable-newsroom-midbatch-crash-and-checkpoint-copy-growth-2026-12-27.md`).
2. Post-crash false acknowledgements, lost interrupted capture identity,
   unbound research question scope, partial report verdict drift, and growing
   research/incident checkpoint deltas (`durable-newsroom-midbatch-crash-and-checkpoint-copy-growth-2026-12-27.md`).
3. Divergent branch merge conflicts against main v2 refusal and edition-clock
   guards (`k23-storage-recovery-2026-12-29.md`).
4. Independent upstream review findings #4, #6, and #7 against `e39b6f81a8`
   (carried into integrated base `c46e5b34229b2024ee93f776139e7b366b31d119`):
   unverified cold-reload record/schema/version/lineage identity, stale
   projection/sidecar attachment on fresh bootstrap, and unbounded linear cold
   recovery reads.

**Structural cause of the cluster:** the reload and bootstrap paths trusted
untagged JSON payloads and loose pointer conventions across separately stored
trajectory records, commitment records, and the local SQLite editorial
projection. Because desk and front baseline snapshots omit a `"schema"` field,
the chain walkers treated any schema-less payload anywhere in the chain as a
valid baseline, ignored envelope/record identity and cross-desk version/engine
pointers, and allowed `OpenDurable` to open an existing `editorial.db` (or
stale SQLite sidecars) during a fresh bootstrap.

**Substrate boundary for this fix (red; rollback: revert before activation):**
Keep changes offline-only and scoped to cold-reload verification
(`durable_reload.go` and verification helpers), `OpenDurable` opening/reopening
in `durable.go`, tests, and this problem entry. Preserve all integrated main v2
protections and supported mixed v1/v2 delta and legacy full-snapshot chains. Do
not introduce compaction, snapshot anchoring, or history reclamation here.

## Problems and evidence

### DeepSeek #4 — Unverified snapshot/checkpoint chain reload and lineage

- `loadDeskSnapshotChain` and `loadFrontSnapshotChain` (`internal/newsroom/durable_reload.go`)
  fetch records by version number without verifying `RecordID`, `ComputerID`,
  `Learning.DecisionID`, `Action`, `Desk`, `SubjectRef`, `DeskTrajectory.Schema`,
  `DeskID`, `Role`, `BeatSlug`, or `StateVersion`.
- Because baselines have `schema: ""`, replacing a mid-chain delta with `{}` or
  any schema-less JSON breaks the chain early and silently discards earlier
  history. Unmarshaling without rejecting unknown fields also allows swapped
  front/desk payloads or deltas stripped of `"schema"` to decode silently.
- `applyDeskDelta` only compares delta ID when `base.ID != ""`, and
  `applyFrontDelta` returns no error and silently ignores nil/mismatched
  schemas.
- `OpenDurable` (`internal/newsroom/durable.go`) does not check that every desk
  and front trajectory matches the engine checkpoint's `PersistVersion`,
  `latest_engine_record`, `latest_snapshot_record`, `processed_batches`, or
  that restored desk incidents and front editions match the restored engine
  lineage (`saved.IncidentOrder`, `saved.Editions`).

### DeepSeek #6 — Fresh bootstrap attaches to stale projection files or sidecars

- `OpenDurable` opens `ProjectionPath` with `editorial.Open` before checking
  whether the guest store is performing a fresh bootstrap. With `Fresh: true`
  (or a new scope with no front trajectory), an existing `editorial.db` with the
  same scenario digest passes `BindScope`, causing `bootstrapDurableFresh` to
  record a stale nonzero `ProjectionCursor` into baseline v1 with an empty
  guest journal.
- Leftover `-wal`, `-shm`, or `-journal` sidecars at `ProjectionPath` are not
  refused on new bootstrap, unlike main's `Open` path (`internal/newsroom/engine.go`).
- If the front trajectory is absent while beat desk trajectories or engine
  checkpoint v1 already exist for the same `(owner, computer)` scope,
  `OpenDurable` falls into fresh bootstrap instead of refusing the incomplete
  state.

### DeepSeek #7 — Unbounded linear cold recovery cost (measured, not compacted)

- Every cold `OpenDurable` walks all engine deltas back to the baseline while
  accumulating the full `ProjectionEvents` slice in memory, walks every front
  and beat desk snapshot record from `PersistVersion` down to the baseline, and
  lists all batch intent records (`limit 100000`).
- Per-open snapshot record reads scale strictly as `(N + 1) * (desks + 2)` and
  batch intent reads scale as `N` for `N` committed batches. Observed on
  disposable SQLite stores (`TestDurableLinearColdReloadCostMeasurement`,
  2 beat desks):
  - `N=8` (`v=9`, `base=1`): `engine=9`, `front=9`, `desks=18`, `total_snapshot_reads=36`, `batch_intents_listed=8`, `journal_events=2`, `elapsed=22.8ms`.
  - `N=16` (`v=17`, `base=1`): `engine=17`, `front=17`, `desks=34`, `total_snapshot_reads=68`, `batch_intents_listed=16`, `journal_events=2`, `elapsed=58.9ms`.
  - `N=32` (`v=33`, `base=1`): `engine=33`, `front=33`, `desks=66`, `total_snapshot_reads=132`, `batch_intents_listed=32`, `journal_events=2`, `elapsed=64.9ms`.
- No compaction, snapshot rotation, or reclamation is added in this patch; the
  linear scaling is explicitly measured by tests and remains an open K23/K27 S1
  residual.

## Belief

Enforcing strict envelope, strict JSON payload (`DisallowUnknownFields`),
anchor-version-bound delta-vs-baseline rules, trajectory-to-engine pointer/version
alignment, and cross-lineage incident/edition parity during cold reload refuses
every incomplete, truncated, or substituted state while preserving valid legacy
full snapshots and mixed v1/v2 delta chains. Requiring an exclusively reserved,
sidecar-free projection path on every new bootstrap (and refusing partial guest
scopes missing only the front trajectory) closes stale-projection attachment
while keeping reopen catch-up and `editorial.ErrScopeMismatch` intact.

## Failure list (written before tests and code)

1. Pointing a beat desk trajectory's `latest_snapshot_record` at another beat
   desk's snapshot or the front snapshot is accepted silently.
2. Pointing the front trajectory's `latest_snapshot_record` at a beat desk
   snapshot or engine checkpoint is accepted silently.
3. Replacing a mid-chain desk or front delta with `{}`, a delta missing
   `"schema"`, or a schema-less snapshot payload truncates history instead of
   refusing.
4. Corrupting envelope metadata (`DeskID`, `Role`, `BeatSlug`, `StateVersion`,
   `Schema`, `Action`, `ComputerID`, or mismatched `RecordID`) on an engine,
   front, or desk record is accepted silently.
5. Mismatched `latest_engine_record`, `state_version`, `latest_snapshot_record`,
   or `processed_batches` between the front trajectory, any beat desk
   trajectory, and the restored engine checkpoint is accepted silently.
6. A desk or front delta carrying a wrong desk ID, wrong front ID, wrong beat
   slug, or foreign incident `BeatID`, or a v1 delta carrying v2 fields, is
   accepted silently.
7. An engine checkpoint whose `IncidentOrder` or `Editions` disagrees with the
   restored beat desks or front state is accepted silently.
8. Supported mixed chains (baseline v1 -> v1 legacy delta -> v2 incremental
   delta) and legacy full-snapshot baselines fail to reload after hardening.
9. `OpenDurable` with `Fresh: true` (or a new scope bootstrapping fresh)
   accepts an existing `editorial.db` (same scope or different scope), a
   leftover `-wal`/`-shm`/`-journal` sidecar, or a non-plain URI path.
10. `OpenDurable` with `Fresh: false` silently re-bootstraps when the front
    trajectory is missing while beat trajectories or engine v1 still exist.
11. Reopening an existing scope against another scope's projection loses
    `editorial.ErrScopeMismatch` or breaks legitimate WAL reopen catch-up.
12. Cold reload read amplification across `N` batches is unmeasured.

## Remaining error

- **DeepSeek #7 remains open:** cold reopen still performs `O(N * (desks + 2))`
  snapshot record reads, `O(N)` batch intent reads, and full in-memory
  projection journal accumulation. Bounded working-set recovery requires
  compacted/anchored checkpoints in a separate reviewed change.
- **Scope boundary:** DeepSeek #1, #2, #3, #5, and #8 are outside this reload
  and bootstrap patch (integrated base `c46e5b34229b2024ee93f776139e7b366b31d119`
  preserves main's v2 replay and refusal protections; remaining durable adapter
  items require their own changes).
- **Proof class:** local offline deterministic tests on disposable SQLite
  stores only; no production boot wiring, live Paper data, or d@e drill.

### Publication links on cold reopen

Helium's December 29 review identified another instance of incomplete
lineage. restoreEngineSnapshot skips missing target publications and the
verifier checks only incident keys. A missing target, swapped document,
dropped incident mapping or duplicate publication order could change what
a later revision updates. Require the saved indexes to agree with the
publication creation order, including siblings. Test cloned guest stores
with an altered final delta. This is an offline recovery boundary only.

### Revision targets after reopen

The engine indexes and the desk's revision pointer are two copies of the same
opening decision. At 95b3792ae the former were checked in isolation. A desk
could direct a revision to another valid story even with intact indexes.
Test swapped and missing desk targets, divergent publication lists, wrong beats,
and invalid siblings on cold reopen. Sibling openings have distinct incidents.
