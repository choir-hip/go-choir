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

Note the explicitly measured remaining linear byte growth in `engine_anchor_bytes` at `2306ecb78f`: `70,776` bytes at `N=8` to `103,113` bytes at `N=128` (~`269 bytes/tick` from inline `ProcessedBatchIDs`, `ProcessedBatchDigests`, and `NoOps`), which caused quadratic cumulative anchor bytes (`283,974 B` at 16 ticks -> `1,856,735 B` at 128 ticks; `94,658 -> 109,220 B/anchor`).

After separating processed batch IDs/digests and no-ops from hot state (`TestDurableFixedActiveSetConstantAnchorBytesAndLinearCumulativeGrowth`, fixed active set post-settlement, `K = 8`, 2 beat desks):
- `ticks=16` (`v=25`, `3` anchors): `engine_anchor_bytes=71,059`, `cumulative_anchor_bytes=272,963` (`90,987.7 B/anchor`).
- `ticks=32` (`v=41`, `5` anchors): `engine_anchor_bytes=71,059`, `cumulative_anchor_bytes=454,941` (`90,988.2 B/anchor`).
- `ticks=64` (`v=73`, `9` anchors): `engine_anchor_bytes=71,059`, `cumulative_anchor_bytes=818,897` (`90,988.6 B/anchor`).
- `ticks=128` (`v=137`, `17` anchors): `engine_anchor_bytes=71,063`, `cumulative_anchor_bytes=1,546,829` (`90,989.9 B/anchor`; `+4 B` total from 2->3 digit counters only; `0 B/tick` structural growth).

Cold reopen scaling (`TestDurableBoundedColdReopenScaling`, `N=7..128`):
- `N=8..128`: `total_snapshot_reads` stays strictly in `[4, 32]`, `intents_listed=0`, `proj_rows_read=1`, `eng_anchor_bytes` stays flat (`69,110 B` at `N=8`, `69,114 B` at `N=16..63`, `69,169 B` at `N=127..128` after one 60s horizon settlement), and `coldReceipt.Digest == liveReceipt.Digest` byte-for-byte with `0` hot-memory `processedIDs`, `batchDigests`, or `noops`.

Clean no-crash vs retained interrupted-batch point-read scaling (`TestDurableFixedActiveSetConstantAnchorBytesAndLinearCumulativeGrowth` and `TestDurableRetainedInterruptedBatchPointReadCostScaling`, `K = 8`, 2 beat desks):
- **Clean no-crash fixture (`I=0`, `N=128` ticks, `v=137`):** `snap_reads=4`, `intents_listed=0`, `interrupted_reads=0`, `interrupted_bytes=0`, `eng_anchor_bytes=71,063`.
- **Axis A — varying retained interrupted batches `I` (`8` clean ticks after):**
  - `I=0` (`v=13`): `interrupted_reads=0`, `interrupted_bytes=0`, `intents_listed=0`, `eng_anchor_bytes=71,055`
  - `I=1` (`v=14`): `interrupted_reads=1`, `interrupted_bytes=645`, `intents_listed=0`, `eng_anchor_bytes=71,365` (`+310 B`)
  - `I=4` (`v=17`): `interrupted_reads=4`, `interrupted_bytes=2,580`, `intents_listed=0`, `eng_anchor_bytes=72,226` (`+1,171 B`)
  - `I=8` (`v=21`): `interrupted_reads=8`, `interrupted_bytes=5,162`, `intents_listed=0`, `eng_anchor_bytes=73,370` (`+2,315 B`)
  - `I=16` (`v=29`): `interrupted_reads=16`, `interrupted_bytes=10,330`, `intents_listed=0`, `eng_anchor_bytes=75,658` (`+4,603 B`; `~288 B` inline per retained `InterruptedBatchRecord`, `~645 B` decoded intent excerpt per point read)
- **Axis B — fixed `I=4` retained interrupted batches while clean ticks scale `N=16..128`:**
  - `N=16` (`v=25`): `snap_reads=4`, `intents_listed=0`, `interrupted_reads=4`, `interrupted_bytes=2,580`, `eng_anchor_bytes=72,227`
  - `N=64` (`v=73`): `snap_reads=4`, `intents_listed=0`, `interrupted_reads=4`, `interrupted_bytes=2,580`, `eng_anchor_bytes=72,227`
  - `N=128` (`v=137`): `snap_reads=4`, `intents_listed=0`, `interrupted_reads=4`, `interrupted_bytes=2,580`, `eng_anchor_bytes=72,231` (`+4 B` from 2->3 digit counters only; point reads and bytes stay strictly invariant to `N`).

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

## Structural assessment: S1 quadratic cumulative anchor bytes on fixed-set ticks (2026-12-29)

### Failure mechanism at `2306ecb78f`

Even with periodic verified anchors at fixed interval `K = 8`, keeping
append-only batch-audit history inline inside `durableEngineSnapshot`
(`ProcessedBatchIDs`, `ProcessedBatchDigests`, and `NoOps`) causes each
anchor's serialized byte size to grow linearly `O(N)` even under pure no-op
ticks on a fixed active set (`70,776 B` at `N=8` to `103,113 B` at `N=128`,
`~269 B/tick`). Writing `N / K` anchors of size `S_active + c * m * K`
produces **quadratic cumulative anchor bytes**:

`sum_{m=1..N/K} (S_active + c*m*K) = (N/K)*S_active + (c/(2*K))*N^2 = Theta(N^2)`.

Tuning `K` (anchor interval) only divides the quadratic constant and worsens
cold-reopen tail reads; it does not eliminate `O(N^2)`.

### Structural separation (no history deletion, no new authority, no caps)

1. **Processed batch ID/digest lookup via existing guest commitment record:**
   Every durable batch already commits an immutable commitment record at
   canonical ID `newsroom:batch:<batchID>` (unique B-tree lookup via
   `GetCommitmentRecord`) containing `durableBatchIntent{BatchID, BatchDigest, Batch, ...}`.
   Duplicate/conflict checks (`CaptureAdapter.Submit`, `processScenarioBatch`,
   `processDurableBatchRun`) perform `O(1)` guest-backed point lookups with
   full body-digest verification instead of copying `ProcessedBatchIDs` /
   `ProcessedBatchDigests` into every hot anchor snapshot.
2. **No-op audit history via scoped indexed inbox + lazy full receipt reconstruction:**
   `NoOpRecord` entries are read only by `BuildReceipt()` and never by active
   desk/routing/publication state. Each durable batch with non-empty no-ops
   commits one system commitment record `newsroom:audit:noops:<ver>` to scoped
   inbox `newsroom-noops:<owner>:<computer>` (zero actor wakes, existing
   `idx_og_objects_record_inbox_seq`) inside the same atomic checkpoint
   `CommitInboxRecords` + `GuestTx`. The hot snapshot carries only
   `(NoOpInbox, NoOpInboxSeq)` (~45 bytes constant), cross-checked against
   `front` trajectory refs and `InboxHead` on reopen. `BuildReceipt()` lazily
   reconstructs all `NoOpRecord`s over `(0, NoOpInboxSeq]` with strict
   sequence-continuity checking, preserving byte-for-byte identical receipts
   and digests without loading no-op history during cold reopen or copying it
   into anchors.
3. **Legacy compatibility:** Legacy pre-separation stores retain inline
   `ProcessedBatchIDs` / `ProcessedBatchDigests` / `NoOps` on read and flush
   legacy `NoOps` in order into `newsroom-noops` on the first upgraded commit.

### Additional failure list (written before tests and code)

10. Under `N = 8, 16, 32, 64, 128, 160` no-op ticks on a fixed active set,
    `EngineAnchorBytes` grows with `N` instead of stabilizing at a constant
    hot payload, and cumulative anchor bytes grow superlinearly (`> 2.1x` when
    doubling `N` from `64` to `128`).
11. Cold `OpenDurable` loads `ProcessedBatchIDs`, `ProcessedBatchDigests`, or
    `NoOps` into memory on an upgraded store, or `BuildReceipt()` after cold
    reopen differs from a live uninterrupted run's `Receipt.Digest` or loses
    any tick/duplicate no-op record.
12. Submitting a duplicate batch ID (from before multiple anchors), a
    conflicting payload under an accepted batch ID, or a corrupted stored
    `newsroom:batch:<id>` record fails to match exact duplicate/conflict/refusal
    semantics via guest-backed point lookup.
13. Tampering `noop_inbox` / `noop_inbox_seq` on the front trajectory or engine
    checkpoint, creating a sequence gap in `newsroom-noops`, or deleting a
    `newsroom:audit:noops:<ver>` record is accepted silently.

## Structural assessment: DeepSeek BLOCK on `6bb500b742` — checkpoint binding for moved no-ops and batch identities (2026-12-29)

### Failure mechanism at `6bb500b742` / `0728bb76b8`

Separating `ProcessedBatchIDs`, `ProcessedBatchDigests`, and `NoOps` out of
`durableEngineSnapshot` eliminated `Theta(N^2)` cumulative anchor bytes, but
dropped independent checkpoint binding for both moved surfaces:

1. **Self-certifying no-op audit records:** Engine checkpoints, anchors, and
   front trajectory refs recorded only `(noop_inbox, noop_inbox_seq)`. Each
   `newsroom:audit:noops:<ver>` record certified only its own local
   `noops_digest` and `Observation.SourceRef`. Coherently rewriting a no-op
   record (e.g. changing a `Reason` and updating both `noops_digest` and
   `SourceRef`), or substituting a cross-inbox/scope/version record with
   matching local self-digests, passed `loadDurableNoOps` and silently altered
   `BuildReceipt()`.
2. **Unauthenticated batch-ID membership and absence:** `lookupAcceptedBatchDigest`
   relied solely on `GetCommitmentRecord("newsroom:batch:" + batchID)`.
   - **Missing accepted batch replay (unauthenticated absence):** Deleting an
     already-accepted `newsroom:batch:<B>` row caused `GetCommitmentRecord` to
     return `nil`; because `OpenDurable` only scans `(intent_inbox_seq, head]`,
     the deletion went unnoticed and re-delivering `B` executed an already-accepted
     batch ID a second time.
   - **Coherent replacement (unauthenticated membership):** Coherently rewriting
     `newsroom:batch:<B>` (updating `Batch`, `BatchDigest`, `Observation.SourceRef`,
     and `SubjectRefs["batch_digest"]` together) passed all local self-digest
     checks and altered duplicate/conflict decisions.
   - **Cross-inbox / scope / legacy gaps:** `lookupAcceptedBatchDigest` did not
     bind `Inbox`, `Addressee`, `InboxSeq`, `ComputerID`, `SourceRef`, or
     `SubjectRefs["batch_digest"]`, and upgrading a legacy store cleared inline
     `ProcessedBatchIDs`/`ProcessedBatchDigests` without migrating them into a
     checkpoint-bound authenticated index.

### Structural binding (existing primitives, bounded lookup, no history deletion)

1. **Authenticated no-op audit hash chain (`NoOpAuditDigest`):**
   Each committed `newsroom:audit:noops:<ver>` record extends a domain-separated
   SHA-256 chain binding `(prev_audit_digest, owner_id, computer_id, inbox, seq,
   state_version, record_id, noops_digest)` and commits `NoOpAuditDigest` (64 hex
   chars, constant size) into every engine snapshot/anchor, every engine delta,
   and the front trajectory's `noop_audit_digest` ref. `stageDurableCheckpoint`
   verifies the exact `InboxCommitReceipt` (`RecordID`, `Inbox`, `InboxSeq ==
   prev + 1`). `loadDurableNoOps` (called by `BuildReceipt()`) verifies every
   record's `RecordID`, strictly increasing `state_version <= persistVer`,
   `Inbox`, `Addressee`, `InboxSeq`, scope (`ComputerID`, `owner_id`,
   `computer_id`), `SourceRef`, `noops_digest`, `prev_audit_digest`,
   `audit_chain_digest`, strict JSON `[]NoOpRecord`, and that the final chain
   digest equals the checkpoint-bound `NoOpAuditDigest`.
2. **Persistent authenticated batch-ID index (content-addressed radix-16 Merkle Patricia Trie):**
   Accepted batch identities (committed and crash-interrupted) are indexed in a
   persistent compressed hex-nibble Merkle Patricia Trie over
   `sha256("choir.newsroom.batch-index-key.v1:" + batchID)`. Each trie node is
   an immutable, content-addressed `CommitmentRecord` (`newsroom:batch-index:node:<sha256>`)
   staged via `GuestTx.AppendCommitmentRecord` inside the same atomic checkpoint
   transaction (zero new SQLite tables, zero new object kinds, zero history
   deletion). Only `(BatchIndexRoot, BatchIndexCount)` (~110 bytes constant) is
   carried in engine snapshots/anchors, engine deltas, and front trajectory refs.
   - **Clean reopen (`OpenDurable`):** Verifies `(BatchIndexRoot, BatchIndexCount)`
     across front refs and engine checkpoint and verifies the single root node in
     `O(1)` (`1` point read); zero full batch scan.
   - **Per-delivery lookup (`O(log_16 N)` point reads, ~2–3 reads at `N=128`):**
     Walks authenticated content-addressed nodes from `BatchIndexRoot`, proving
     both **membership** (returns checkpoint-bound `BatchDigest`, `Status`,
     `InputRecordID`, `IntentInbox`, `IntentInboxSeq`, and cross-verifies the
     backing `newsroom:batch:<B>` record so deletion or coherent rewrite fails
     closed) and **absence** (cryptographically proves `B` is not in the index
     and refuses if an unindexed `newsroom:batch:<B>` record exists on disk).
   - **Per-commit update (`O(log_16 N)` path-copied nodes):** Creates only the
     modified path nodes atomically in the checkpoint `GuestTx`.
3. **Honest legacy integrity & upgrade:**
   Pre-upgrade legacy stores have only the integrity guarantees their legacy
   checkpoint format recorded (inline `ProcessedBatchIDs`/`ProcessedBatchDigests`/
   `InterruptedBatches`/`NoOps` and unsequenced legacy intents cannot prove
   pre-upgrade tampering that occurred outside those inline fields before the
   upgrade commit). On the first upgrading commit, all verified legacy accepted
   batch IDs, interrupted batches, and legacy no-ops are migrated in deterministic
   order into the authenticated Merkle Patricia Trie (marked `legacy: true` when
   inherited) and `newsroom-noops` hash chain, protecting them against deletion,
   substitution, and coherent rewrite from that checkpoint forward.

### Additional failure list (written before tests and code)

14. Coherently rewriting an accepted `newsroom:batch:<B>` record — updating
    `Batch`, `BatchDigest`, `Observation.SourceRef`, and `SubjectRefs["batch_digest"]`
    together so all local self-digests match — is accepted silently or alters
    duplicate/conflict outcomes.
15. Deleting an accepted `newsroom:batch:<B>` record from SQLite and re-submitting
    `B` (with either original or mutated content) causes `B` to execute again
    instead of failing closed.
16. Substituting a `newsroom:batch:<B>` record or `newsroom:audit:noops:<ver>`
    record across inboxes, scopes (`owner_id`/`computer_id`), record IDs,
    versions, or sequence numbers is accepted silently.
17. Coherently rewriting a `newsroom:audit:noops:<ver>` record (changing a
    no-op `Reason` and updating `noops_digest` and `Observation.SourceRef`) is
    accepted silently by `loadDurableNoOps` or `BuildReceipt()`.
18. Upgrading a mixed legacy store (pre-inbox committed batches, legacy
    unsequenced interrupted batch, sequenced intents, and legacy inline no-op)
    drops inherited accepted IDs, fails to bind them into the authenticated
    batch index and no-op chain, or diverges from full receipt parity.
19. Forging `noop_audit_digest`, `batch_index_root`, or `batch_index_count` on
    front/beat trajectories or engine deltas/anchors, or deleting/rewriting a
    batch-index trie node, is accepted silently.
20. Adding checkpoint binding breaks constant hot anchor bytes, linear idle
    cumulative anchor bytes, bounded clean reopen, `O(log N)` per-delivery
    lookup cost, or byte-for-byte full receipt parity through 128+ ticks.

### Measured results with authenticated batch index and no-op hash chain (`047f4c4164` + this patch)

- **Fixed active set scaling (`TestDurableFixedActiveSetConstantAnchorBytesAndLinearCumulativeGrowth`, `K = 8`, 2 beat desks):**
  - `ticks=16` (`v=25`, `3` anchors): `engine_anchor_bytes=71,255`, `cumulative_anchor_bytes=273,550` (`91,183.3 B/anchor`).
  - `ticks=32` (`v=41`, `5` anchors): `engine_anchor_bytes=71,255`, `cumulative_anchor_bytes=455,920` (`91,184.0 B/anchor`).
  - `ticks=64` (`v=73`, `9` anchors): `engine_anchor_bytes=71,255`, `cumulative_anchor_bytes=820,660` (`91,184.4 B/anchor`).
  - `ticks=128` (`v=137`, `17` anchors): `engine_anchor_bytes=71,260`, `cumulative_anchor_bytes=1,550,165` (`91,186.2 B/anchor`; `+5 B` from 2→3 digit counters only; `0 B/tick` structural growth).
  - Clean no-crash reopen at `N=128`: `snap_reads=4`, `intents_listed=0`, `interrupted_reads=0`, `interrupted_bytes=0`, `batch_index_root_reads=1`.
- **Authenticated batch-index lookup scaling (`TestDurableAuthenticatedBindingBoundedLookupAndReceiptParityAtScale`, `136` indexed batches at `ticks=128`):**
  - `ticks=16` (`index_count=24`): `hit_reads=3`, `miss_reads=2`, `eng_anchor_bytes=71,088`, `cum_anchor_bytes=267,433` (`89,144.3 B/anchor`).
  - `ticks=32` (`index_count=40`): `hit_reads=3`, `miss_reads=2`, `eng_anchor_bytes=71,088`, `cum_anchor_bytes=445,725` (`89,145.0 B/anchor`).
  - `ticks=64` (`index_count=72`): `hit_reads=3`, `miss_reads=2`, `eng_anchor_bytes=71,088`, `cum_anchor_bytes=802,309` (`89,145.4 B/anchor`).
  - `ticks=128` (`index_count=136`): `hit_reads=3`, `miss_reads=2`, `eng_anchor_bytes=71,093`, `cum_anchor_bytes=1,515,502` (`89,147.2 B/anchor`).
  - Full `Receipt` JSON and `Receipt.Digest` match byte-for-byte between live uninterrupted run and cold reopen.
- **Retained interrupted-batch scaling (`TestDurableRetainedInterruptedBatchPointReadCostScaling`):**
  - Axis A (`I = 0, 1, 4, 8, 16`, `8` clean ticks): `interrupted_reads = I`, `interrupted_bytes = 0, 645, 2580, 5162, 10330`, `intents_listed = 0`, `eng_anchor_bytes = 71,250 -> 75,854`.
  - Axis B (`I = 4`, `N = 16, 64, 128` clean ticks): `snap_reads = 4`, `intents_listed = 0`, `interrupted_reads = 4`, `interrupted_bytes = 2,580`, `eng_anchor_bytes = 72,423 -> 72,428` (`+5 B` counters only).

## Remaining unbounded dimensions (recorded explicitly)

- **Material editorial/world-model history inside hot snapshots (`O(N_material)`):**
  With `ProcessedBatchIDs`, `ProcessedBatchDigests`, and `NoOps` separated out,
  hot anchor size is constant `O(1)` (`0 bytes/tick` growth) under fixed-active-set
  no-op ticks, and cumulative anchor bytes grow strictly linearly `O(N)`.
  However, *material* append-only history still carried inline inside
  `durableEngineSnapshot` / desk / front snapshots — including `Captures`,
  `SourceKeys`, `Predictions`, `Wakes`, `Research` runs/reuses, `Publications`
  and revisions, `Nominations`, `Editions`, `WitnessStates`, `Lessons`,
  `Scores`, `DeliveryOutcomes`, `Conflicts`, `InterruptedBatches`, `Emitted`,
  `CommitmentIDs`, and per-desk `Incidents`/`Decisions` — still grows linearly
  with *material* events (new stories, new captures, new editions, new wakes).
  Separating settled/cold material history into archive-backed or paginated
  storage without losing replay/witness parity is a separate K23/K27 slice.
- **Physical `state.db` size (`O(N)`):** Append-only delta history, batch
  intents, no-op audit records, and periodic anchors are never deleted; under
  fixed-set ticks, cumulative anchor bytes grow linearly as `(N / K) * S_active`.
- **Deleted-projection disaster rebuild (`O(N)` delta walk):** Rebuilding a
  deleted or severely lagging `editorial.db` (`cur.HeadSequence < anchorCursor.HeadSequence`)
  walks the unbroken historical delta chain `V..2` to replay every committed
  projection event. Ordinary reopen and single-batch projection crashes stay `O(1)`.
- **Retained interruptions (one index walk and one intent read each):**
  On clean no-crash stores (`I = 0`), cold reopen performs `0` interrupted-batch
  point reads (`0 B`). Each crash-interrupted batch retained in
  `e.interruptedBatches` adds `1` point read (`GetCommitmentRecord` by
  `InputRecordID`, `~645 B` decoded intent excerpt for a 1-capture batch, `O(I)`
  total) plus one root-to-leaf index walk on every subsequent cold reopen to hydrate `e.interruptedCaptures`,
  plus `~288 B` inline per `InterruptedBatchRecord` inside `durableEngineSnapshot`
  (independent of clean tick count `N`, verified flat across `N = 16, 64, 128`).
  Separating `InterruptedBatches` / `interruptedCaptures` into an archive or
  indexed lookup if crash counts `I` ever grow large is a separate slice.
- **Crash-interrupted batch evidence recovery:** When an uncommitted batch
  intent actually exists, recovering its partial research casts/reports runs
  keyset-paginated `ListCommitmentRecordsBySubjectRefPage(..., "batch_id", ...)`
  (no silent cap, but evaluates body JSON across `(owner, computer)` commitment
  records); clean reopen performs `0` such queries.
- **Legacy pre-inbox stores prior to upgrade:** A store created before
  `intent_inbox` / `noop_inbox` paginates all legacy intents on open until its
  next commit records `intent_inbox` and `noop_inbox`.
- **On-demand full accessors (`O(N)` when explicitly called):** Explicit calls
  to `Engine.BuildReceipt()` (reads `noOpInbox` `(0, NoOpInboxSeq]`),
  `Engine.ProjectionEvents()`, `Engine.WitnessEdition()`, or
  `worldmachine.Store.Snapshot()` read full history on demand.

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

### Recovery review of the first indexed candidate

Three paths interpreted missing information differently. Recovery accepted
a legacy list containing only interruptions as complete, an indexed ID
could appear again in the unseen tail, and a migrated unsequenced record
could acquire a position. The checkpoint must determine the entire known
identity set and each indexed position before advancing any cursor.
Refuse incomplete legacy coverage rather than rebuilding from mutable
rows. Also count the index nodes read for retained interruptions separately
from the backing intent reads. Reproduce with a committed batch plus an
interruption, a moved accepted intent and the retained-history cost fixture.

The 6bb500b742 format was an intermediate lane experiment. It is absent
from origin/main at be11389ede. Do not upgrade a separated store whose
checkpoint lacks evidence for processed IDs or its nonempty no-op chain.
Recreate disposable fixtures from source. Preserve any non-disposable
store for verified offline recovery. The supported legacy path carries
inline identities and no-ops forward.

The regression suite measured 0, 3, 12, 23 and 45 additional index node
reads at 0, 1, 4, 8 and 16 interruptions respectively. At four retained
interruptions and 16, 64 and 128 clean ticks it measured 12, 12 and 13
additional node reads. Earlier constant counts measure only intent reads.

### Identity coverage is a set property

The previous guard added the lengths of two collections, but historical
interruptions may also appear in the processed list. One interruption can
then hide one missing committed ID. A duplicate list entry or blank ID
has the same problem. Use one distinct-identity check for checkpoint load
and recovery, including the indexed count when available. A complete
overlapping legacy set must still open. An interruption-only checkpoint
with full identity evidence is valid even without committed deliveries.

Coverage also needs the index's canonical ID rule. A padded copy of an
interruption can inflate the distinct count before insertion rejects it.
Exercise both collections and reject malformed IDs even when the number
of valid identities alone suffices. Keep valid overlaps and interruption-only
stores readable.

The cold-read measurement also needs to walk the index for unseen tail
intents before restart recovery. Exercise one committed ID and one pending
intent. Expect one listed intent, one root leaf visited for absence, and
zero retained-interruption lookups. Keep the cost categories separate.

### December 29 — one identity per retained interruption

Coverage, receipts and recovery must all name the same batch. The earlier
fix counted distinct legacy keys but allowed an indexed map to bypass key
validation. Recovery uses the record ID while receipt construction uses
the key. Disagreement can therefore hide a missing interruption. Check the
whole retained map before either counting path. Reject padded or empty
identities, mismatched records and duplicate record aliases. Keep valid
overlap with legacy processed IDs. No historical scan or format change.
