# Problem: Durable newsroom cold reopen scales linearly across checkpoints, batch intents, and projection journal (DeepSeek #7)

Standing: built | kind: happened | settled-by: independent review (DeepSeek #7) and local offline bounded cold-reload tests on c70f8173eb5a0ea45a7f5e21bb9c2ce1e29ab599

## Problem

At pinned commit `c70f8173eb5a0ea45a7f5e21bb9c2ce1e29ab599`, cold `OpenDurable` in
`internal/newsroom` performs unbounded `O(N)` work on every reopen across three
distinct ledgers, even when the active newsroom working set is fixed:

1. **Unbounded checkpoint/snapshot chains:** `loadEngineCheckpointChainVerified`,
   `loadFrontSnapshotChainVerified`, and `loadDeskSnapshotChainVerified` walk all
   `V = N + 1` records back to `v = 1`, reading `(N + 1) * (desks + 2)` commitment
   records per open.
2. **Full batch intent scan with silent 100,000 cap:** `recoverDurableState`
   calls `ListCommitmentRecordsBySubjectRef(..., "record_kind", "newsroom_batch_intent", 100000)`
   on every cold reopen, scanning, decoding, sorting, and hashing all `N` historical
   batch intents even on a clean reopen with zero uncommitted intents, and silently
   truncating past 100,000 rows. Interrupted batch evidence recovery likewise calls
   `ListCommitmentRecordsBySubjectRef(..., "batch_id", ..., 100000)`.
3. **Full projection journal scan and RAM accumulation:** `reconcileEditorialJournal`
   calls `proj.Events(ctx)` (`SELECT event_json FROM editorial_events ...`), scanning
   and hashing every historical editorial event even when `editorial.db` is already
   caught up or lags only by the tail, and `OpenDurable` retains the full historical
   event slice in `Engine.projEvents`.

## Evidence (pinned `c70f8173eb` vs bounded reopen)

Before (pinned `c70f8173eb`, `TestDurableLinearColdReloadCostMeasurement`, 2 beat desks):
- `N=8` (`v=9`, `base=1`): `total_snapshot_reads=36`, `batch_intents_listed=8`, `journal_events=2`.
- `N=16` (`v=17`, `base=1`): `total_snapshot_reads=68`, `batch_intents_listed=16`, `journal_events=2`.
- `N=32` (`v=33`, `base=1`): `total_snapshot_reads=132`, `batch_intents_listed=32`, `journal_events=2`.

After (this patch, `TestDurableBoundedColdReopenScaling`, `K = 8`, 2 beat desks, fixed active set):
- `N=7` (`v=8`, pre-anchor `base=1`): `total_snapshot_reads=32` (`8/8/16`), `intents_listed=0`, `proj_rows_read=2`, `engine_anchor_bytes=449`, `total_snapshot_bytes=141706`, `elapsed=49.4ms`.
- `N=8` (`v=9`, anchored `base=9`): `total_snapshot_reads=4` (`1/1/2`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=70776`, `total_snapshot_bytes=87556`, `elapsed=66.4ms`.
- `N=15` (`v=16`, max-tail `base=9`): `total_snapshot_reads=32` (`8/8/16`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=70776`, `total_snapshot_bytes=100895`, `elapsed=63.1ms`.
- `N=16` (`v=17`, anchored `base=17`): `total_snapshot_reads=4` (`1/1/2`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=72931`, `total_snapshot_bytes=89711`, `elapsed=56.9ms`.
- `N=31` (`v=32`, max-tail `base=25`): `total_snapshot_reads=32` (`8/8/16`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=75083`, `total_snapshot_bytes=105205`, `elapsed=38.1ms`.
- `N=32` (`v=33`, anchored `base=33`): `total_snapshot_reads=4` (`1/1/2`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=77235`, `total_snapshot_bytes=94015`, `elapsed=100.9ms`.
- `N=63` (`v=64`, max-tail `base=57`): `total_snapshot_reads=32` (`8/8/16`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=83691`, `total_snapshot_bytes=116005`, `elapsed=93.7ms`.
- `N=64` (`v=65`, anchored `base=65`): `total_snapshot_reads=4` (`1/1/2`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=85894`, `total_snapshot_bytes=103298`, `elapsed=48.3ms`.
- `N=127` (`v=128`, max-tail `base=121`): `total_snapshot_reads=32` (`8/8/16`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=100961`, `total_snapshot_bytes=131735`, `elapsed=89.5ms`.
- `N=128` (`v=129`, anchored `base=129`): `total_snapshot_reads=4` (`1/1/2`), `intents_listed=0`, `proj_rows_read=1`, `engine_anchor_bytes=103113`, `total_snapshot_bytes=120517`, `elapsed=39.8ms`.

Note the explicitly measured remaining linear byte growth in `engine_anchor_bytes`: `70,776` bytes at `N=8` to `103,113` bytes at `N=128` (~`269 bytes/tick` from inline `ProcessedBatchIDs`, `ProcessedBatchDigests`, and `NoOps`), while snapshot record reads (`4..32`), batch intents listed (`0` on clean reopen, `1` on mid-batch crash), and projection event rows read (`1`) remain constant `O(1)` across 16x history growth (`N=8..128`).

## Reframing

- **Real object:** Cold reopen is a three-ledger cursor-bounded working-set
  reconstruction (guest checkpoint lineage + uncommitted batch intent inbox +
  editorial projection catch-up), not merely a periodic snapshot dump.
- **Invariants to preserve:**
  - Append-only history is never deleted: the unbroken delta chain `v=1..V` and
    every historical batch intent remain intact on disk.
  - No silent result caps anywhere in recovery or legacy pagination.
  - Verified anchor records written beside deltas every `K = 8` versions
    (`v = 9, 17, 25, ...`) are atomically bound in every trajectory's `SubjectRefs`
    by `anchor_version`, canonical anchor record IDs, and SHA-256 content digests
    (`anchor_engine_digest`, `anchor_state_digest`). Any forgery, substitution,
    cross-trajectory drift, or post-anchor snapshot truncation fails closed.
  - Batch intents commit through the existing indexed inbox substrate
    (`CommitInboxRecords` / `idx_og_objects_record_inbox_seq`) into a scoped
    system inbox (`newsroom-intents:<owner>:<computer>`, zero actor wakes), while
    keeping exact `RecordID = "newsroom:batch:<batchID>"` and `SubjectRefs`.
    Reopen checks `InboxHead` and range-seeks `(IntentInboxSeq, ∞)` with
    sequence-continuity verification and `O(|interruptedBatches|)` point lookups
    for retained interrupted batch captures. Legacy pre-inbox stores fall back to
    unbounded keyset pagination (`ListCommitmentRecordsBySubjectRefPage`).
  - Editorial reconciliation verifies the 1-row `editorial_cursor` plus an indexed
    `EventsSince` tail check (`O(|tail|)`) when caught up or within the anchor tail,
    and walks the unbroken delta chain backwards only on disaster recovery (deleted
    or severely lagging `editorial.db`). `Engine.ProjectionEvents()` reads lazily
    from `editorial.Projection` for durable engines so `OpenDurable` holds zero
    historical projection events in memory.

## Failure list (written before tests and code)

1. Cold `OpenDurable` across increasing `N` (both anchor-aligned `8, 16, 32, 64, 128`
   and worst-case max-tail `7, 15, 31, 63, 127`) reads `O(N)` snapshot records,
   scans `O(N)` batch intents, or scans all historical `editorial_events` instead
   of staying bounded (`<= K * (desks + 2)` snapshot reads, `0` intents on clean
   reopen, `O(tail)` projection event reads).
2. Anchored cold reopen diverges from full historical delta replay (`v=1..V`) in
   receipt digest, worldmachine working set, editorial projection cursor, or
   edition witness, or deletes/overwrites historical delta records.
3. Tampering an anchor record payload, forging `anchor_version`, mismatching
   `anchor_*` refs across trajectories, substituting a non-anchor or foreign
   anchor record, or placing a full snapshot after `anchor_version` is accepted
   silently.
4. Advancing `intent_inbox_seq` past `InboxHead`, mismatching `intent_inbox` or
   `intent_inbox_seq` between front trajectory and engine checkpoint, deleting an
   uncommitted intent record to create a sequence gap, or deleting a retained
   interrupted batch intent record is accepted silently.
5. Mid-batch crashes at any boundary (`before_intent`..`after_projection`) right
   on an anchor version (`v = 9`, `v = 17`) or in the tail (`v = 10`, `v = 16`)
   lose committed projection events, fail to close obligations, repeat research,
   or corrupt subsequent reopens.
6. Deleting `editorial.db` after multiple anchor intervals with publications
   spanning across anchors fails to rebuild `editorial.db` byte-for-byte from
   the unbroken historical delta chain.
7. Legacy un-anchored / pre-intent-inbox stores (including mixed v1/v2 delta
   chains, legacy full-snapshot baselines at `v > 1`, and legacy uncommitted
   intents) fail to reopen cleanly or fail to upgrade into bounded mode on
   subsequent commits.
8. Duplicate batch delivery, conflicting duplicate batch content, duplicate
   capture delivery, or interrupted capture re-delivery across anchor boundaries
   regresses.
9. Keyset pagination (`ListCommitmentRecordsBySubjectRefPage`) silently truncates
   results when matching records span multiple pages.

## Remaining unbounded dimensions (recorded explicitly)

- **Anchor payload size (`O(N_history)` bytes inside `durableEngineSnapshot` / desk / front):**
  Snapshot *record read count*, batch intent scan count, and projection event scan
  count are bounded `O(1)` at fixed active set, but append-only audit fields kept
  inline inside `durableEngineSnapshot` (`ProcessedBatchIDs`, `ProcessedBatchDigests`,
  `NoOps`, `Wakes`, `DeliveryOutcomes`, `Captures`, `Editions`, etc.) still grow
  linearly in serialized JSON bytes as `N` increases. Measured explicitly in tests.
- **Physical `state.db` size (`O(N)`):** Append-only history is never deleted, and
  periodic anchors add amortized `O(anchor_bytes / K)` per batch.
- **Deleted-projection disaster rebuild (`O(N)` delta walk):** Rebuilding a deleted
  or severely lagging `editorial.db` (`cur.HeadSequence < anchorCursor.HeadSequence`)
  walks the unbroken historical delta chain `V..2` to replay every committed
  projection event. Ordinary reopen and single-batch projection crashes stay `O(1)`.
- **Crash-interrupted batch evidence recovery:** When an uncommitted batch intent
  actually exists, recovering its partial research casts/reports runs keyset-paginated
  `ListCommitmentRecordsBySubjectRefPage(..., "batch_id", ...)` (no silent cap,
  but evaluates body JSON across `(owner, computer)` commitment records); clean
  reopen performs `0` such queries.
- **Legacy pre-inbox stores prior to upgrade:** A store created before `intent_inbox`
  paginates all legacy intents on open until its next commit records `intent_inbox`.
- **On-demand full accessors:** Explicit calls to `Engine.ProjectionEvents()` or
  `worldmachine.Store.Snapshot()` still read the full log/snapshot when requested.

### Full reads after bounded reopen

The tail check cannot prove completeness of an older event prefix. At
2306ecb78f the lazy event accessor falls back to a partial memory slice on
read error. A missing older row can also reach edition reconstruction.
Require an explicit full read to verify the complete ordered history against
the engine cursor before returning events or building witnesses. Keep the
ordinary reopen path bounded.

### Cursor continuity during upgrade

At 90c8c3a03b a legacy scan checked only the last record. A missing first
record, duplicate position or reset head could be accepted. The intent write
also accepted an empty receipt. Verify the whole newly sequenced interval
during legacy upgrade and the exact next receipt before committing a batch.

### Cursor replacement after a partial projection read

A tail check and a full-read check leave a third path. The next projection
update rehashes the table and can endorse a lost prefix before a full read.
Require the pre-insert event identity set to reproduce the held cursor during
the same transaction, including when events arrive out of order.
