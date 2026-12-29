---
date: 2026-12-29
title: Reconcile the storage journal candidate with offline replay v2
class: red
---
What: Recover e39b6f81a8 on 7233599a9e. Resolve citations and lessons
against the active guest transaction. Validate adapter editions against
committed captures and clocks across reopen, after checking exact retries.
Why: The two branches introduced overlapping offline readers. Main added
evidence refusal, private identity checks, stable trust receipts and report
reconciliation. The guest branch added durable staging and recovery.
Proof: Local disposable fixtures only. The initial merge lacked durable
state and shared-body accounting. The combined crash test then panicked at
a citation and adapter replay refused its first edition. A separate stale
clock regression accepted a repeated timestamp. See the recovery problem
and calibration record. Deployment, capacity and live recovery are unproved.
Replaced: Separate implementations of the shared replay and measurement
paths. Kept main's command, scenario v2, migration path handling, physical
page reconciliation and test fixtures. Reapplied durable and logical-body
changes against their common source versions.
Undo: Discard the unpublished candidate or revert the merge against its
first parent before activation. Never downgrade a migrated store in place.

## Mechanism inventory

- Offline measurement and lifecycle declarations remain on main's baseline.
  Shared-body logical bytes have separate parity tests. Sealed Paper page
  attribution, growth and the fivefold saving remain unmeasured here.
- historycatalog, historyarchive and historyread implement verified lookup,
  catch-up and refusal. Runtime callers cover events, memory, carry and
  cursors. Lifecycle transactions, retirement selection, cursor cache and
  handler fallbacks still require hot data. retirementplan and retentiondeps
  evaluate holds only. No retirement is authorized.
- contentmanifest and store round-trip shared Texture bodies. versionfence,
  storeschema, updater and restore journals check compatibility and swap
  recovery. Physical power loss, real cold storage and rollback on a restored
  computer still require independent drills.
- editorial and frontoverlay compare fixed-head ranking. The newsroom
  adapter journals guest batches and rebuilds a separate projection. The
  two commits are distinct. Live bounded corpus queries, active-set costs,
  historical rendering and K27 editorial acceptance remain open.

Protected surfaces include evidence, canonical Texture reads and writes,
snapshot replacement, version floors, runtime history, guest transactions
and recovery authorities. No change to tape authority or doctrine. The
candidate is for independent review only.

## Upstream review follow-up on c46e5b3422

The following red changes stay local. Undo by reverting the follow-up
commits in reverse order and rebuilding disposable data. Preserve any
quarantined index for inspection. No authority or retention change.

- H1. A startup refusal returned HTTP 200 and nil errors without a usable
  head or scope. Check that explicit reader before ordinary eligibility.
  A healthy reader without an exact head still uses complete hot rows.
- H2–H4. The boot path opens the catalog after materialization. A committed
  swap previously left all old catalog components at the live name.
  Quarantine the closed index and sidecars during committed cleanup before
  removing the journal. Rollback keeps the old catalog. A new pending swap
  while the store is open now refuses until a closed boot. This is a
  defensive check because ordinary boot already recovers before open.
  Refuse orphan backups even with a live database. A nonempty directory
  at a cleanup path reproduced silent failure. Keep the journal for retry.
  The tests exercise local file replacement, not power loss or host backfill.
- H5. The producer already assigns one keep policy per operation. Reject
  contradictory sets at catalog admission. No schema change. This does not
  audit previously populated indexes for contradictory direct writes.
- H6. Logical coverage alone failed to authorize a tape read as intended.
  Keep schema markers distinct from coverage. Rebuild did install over an
  orphan WAL. Refuse destination sidecars, use a private staging directory,
  verify a truncating checkpoint and install without replacing a concurrent
  creator. The destination filesystem must support hard links.
- H7–H8. Validate a batch before publishing any observations or mutations.
  Inbox planning now sees pending command receipts, heads, records and
  unread casts. A repeated command had conflicted with itself. A repeated
  command and a distinct command now produce sequences 1, 1, 2. Unsupported
  projection edge checks still refuse.
- Durable replay identified offline research as a registered desk. Use
  the v2 fixture actor, inquiry namespace and schema-bound checkpoint scope.
  Reject conflicting registrations. Pre-v2 disposable fixtures need a clean
  rebuild. See the recovery problem for the remaining adapter blockers.

### Local reproduction

On Go 1.26.10 the final code passed all 15 uncached suites below. The
second selection passed in eight packages with the 93 test names declared
in their changed test files. The guest checkpoint / projection boundary
also passed a separate verbose run at after_checkpoint, before_projection
and after_projection, alongside TestMixedCheckpointColdChain and
TestDurableEvidenceRefusalInvalidatesBatch. The test hooks simulate process
failure on disposable data. No deployed proof or independent approval.

```sh
export GOTOOLCHAIN=go1.26.10 GOPROXY=off
go test -count=1 ./internal/{newsroom,editorial,isolatedmigration,versionfence,historyread,storeoffline,historyarchive,historycatalog,contentmanifest,retentiondeps,retirementplan,storeschema,storagelifecycle} ./cmd/{choir-store-measure,choir-newsroom-replay}
pattern=$(git diff 7233599a9e HEAD --name-only | grep '_test.go$' | grep -E 'internal/(store|agentcore|autoputer|platform|vmctl|updater|objectgraph|siterelay)/' | xargs grep -h '^func Test' | cut -d'(' -f1 | cut -d' ' -f2 | grep -v '^TestMain$' | paste -sd '|' -)
go test -p 2 -count=1 -run "^($pattern)$" ./internal/{store,objectgraph,agentcore,autoputer,platform,updater,vmctl,siterelay}
```

### December 29 — cold publication index verification

Four disposable cold reopens accepted broken publication links at e33c2c479b.
Rebuild both indexes in publication creation order, preserving the latest
sibling for an incident, and require the saved links and order to agree.
Reject missing targets, a swapped document, a removed incident mapping and
duplicate publication order. The four cases failed before the change and
the full uncached newsroom and replay CLI tests passed afterward on Go
1.26.10. This protects offline checkpoint recovery only. Discard the
unpublished candidate to undo. No data rewrite or live proof.

### Cold revision routing

Five disposable cold opens accepted divergent revision pointers, missing targets,
wrong publication lists, a foreign beat or a forward sibling. The offline reader
now checks both sides of the opening decision before admitting a revision.
One publication belongs to one incident, and siblings point to earlier stories on
the same beat. Both uncached newsroom and replay suites passed on Go 1.26.10.
Red checkpoint change. No new authority, learning rule or live activation.
Discard the candidate to undo. Legacy divergent records require investigation.

### Pinned synthetic snapshot measurement

At a689b7ff1a the offline test reader opens a pinned directory of synthetic
encrypted chunks on demand. This avoids materializing another plaintext
database. Restore and measurement share record, chunk geometry and store
marker checks. The existing production restore order and file-backed report
contract remain unchanged. There is no production reader activation.

Both synthetic reports matched their file baselines. All six integrated
snapshot, offline measurement, measurement CLI, version fence, updater and
store schema suites passed uncached on Go 1.26.10. See calibration claim
20261229T1439Z-k23-pinned-source for the workloads. Random 4 KiB reads had
968-fold read amplification. Paper throughput, disk bounds and retention leases
remain unproved. The fixture rejects a future floor. A live reader must check
compatibility before data inspection and reconcile marker requirements with
the captured floor. Red restore and evidence surfaces. No new authority or
change to learning policy. Revert a689b7ff1a to remove the extracted helpers
and pinned test source.

### Bounded cold reads and verified full history

The offline candidate replaces a scan of every checkpoint and up to 100,000
intents with periodic snapshots, a sequenced intent inbox and keyset pagination.
It keeps the full guest delta history for disaster rebuild. With two fixture
beats and unchanged activity, the integrated run read four snapshot records at
128 batches and 32 at the longest tail. It read one projection row at the
aligned checkpoint. This measures record counts only. Engine snapshot bytes
grew from 70,776 at eight batches to 103,113 at 128. Retaining a full copy
of linearly growing history every eight batches can cost quadratic cumulative
bytes. S1 remains open. Legacy scans and a lost projection still cost a full
rebuild.

Deleting the earliest projection row left nine events that the candidate
returned as complete. Explicit full reads and edition witnesses now verify
ordered event digest, count and head against the held cursor. Read errors
cannot return a memory suffix. Ordinary reopen checks the tail only.
Red guest checkpoint, evidence and projection change. No new authority,
history deletion or live proof. Discard before activation. After writing new
inbox or anchor references, retain a compatible reader until migration.

### Intent sequence continuity

Legacy upgrade now proves that every sequenced intent from one through the
head occurs exactly once. Before committing an intent the writer requires one
receipt for its record and inbox at the next position. A fixture which removed
the head but left sequenced records now exercises the refusal on a separate
copy. The valid mixed upgrade and the malformed range and receipt tests passed
locally. Red offline recovery boundary. No history deletion, new authority or
live changes. Discard the candidate before activation to undo.

### Preserve the previous event cursor across writes

With a deleted first event, a later insert used to replace the cursor with
a digest of the shortened history. The existing ordered scan now excludes
only newly inserted IDs when checking the prior count, head and digest.
The regression reproduced the loss after reopen and passed with the fix,
including an out-of-order insert. The editorial package passed uncached.
This checks event identities and stored hashes. Explicit full reads also
validate payloads. The ordered write scan remains linear. Red projection
boundary, no new authority or history deletion. Discard before activation.

### Archive identity and editorial replay

Red. Versioned archive handles can contain incidental path vocabulary in the
encoded digest. Validate their binary shape and keep the legacy filter for
other names. Duplicate migration proofs must agree on the tape ordinal as
well as the event. Replay selects the earliest created live manifest edge,
using sequence, operation and ID for equal timestamps. Rebuild verifies the
retained events against the cursor before replacing derived state. A failed
batch apply rolls back the open transaction. No new authority or deletion.

Local regression evidence covers the reported handle, conflicting proofs,
edge replacement, truncated migration and failed batch rollback. The
pre-inbox writer at 291ddb94dc omitted Inbox. The writer at 90c8c3a03b
already used CommitInboxRecords, so tagged zero sequences remain invalid.
No staging proof. Revert before activation to undo.

### Separate batch history from checkpoints

Red. The periodic checkpoints copied every processed batch ID and no-op,
so even idle ticks accumulated quadratic retained bytes. Resolve duplicates
through guest intent records, store no-op audit records atomically with
the checkpoint and reconstruct them on receipt reads. Sort the forecast
IDs before accumulating scores for deterministic replay. No new authority
or history deletion. Local fixture measurements separate anchor bytes from
reads and retained interruptions. Growing editorial state and retained
interruptions remain unbounded. No staging or Paper scale proof. Discard
before activation. After use, retain compatible readers for the new cursors.

Batch rollback now covers preflight as well as SQL errors. Both cancelled
and malformed second applies reproduced a committed first event before
the fix. Local test checks that CommitBatch refuses and the cursor stays
empty. Same projection boundary and rollback as above.

After event:read succeeds, a handle outside the requested computer and
an absent handle now return the same 404 body. Previously the former
returned 403. Capability and placement refusals still occur before lookup.
The guest treats missing archive data as unavailable and refuses the read.
Red host evidence change, no new grant or authority. Local platform tests
TestHistoryLookupRefusalResponse and TestHostHistoryLocator* passed after
the response regression failed on the old mapping. No staging proof.
Revert this commit to restore the prior mapping.

### Bind separated audit history to the checkpoint

Red. Local record checks alone let a missing accepted ID look new and
could let rewritten no-op evidence change a receipt. Checkpoints now carry
a persistent batch index root and count plus a digest covering the ordered
no-op records. Lookup checks membership or absence against that root.
Receipt construction checks the entire no-op chain on demand. The existing
guest transaction commits the index nodes and checkpoint together. No new
authority, retention exceptions or history deletion.

Legacy checkpoints can carry forward the identities and no-ops they kept
inline. An intermediate experimental checkpoint with a nonempty no-op
inbox and no chain digest is refused. Do not activate this on experimental
stores without verifying their format. Cold open checks the root, not
every descendant. Receipt reads still scale with history, index updates
retain copied paths, and material state and interruptions still grow.

Uncached local newsroom, editorial, worldmachine and replay suites passed
on the combined archive and audit tree. No staging or production-scale
proof. Before activation revert the change. After writing the new format
keep a compatible reader and preserve the original guest state.

Recovery now refuses incomplete legacy identity counts and previously
indexed IDs in the uncommitted tail before advancing the cursor. Migrated
unsequenced intents must stay unsequenced. All three regression cases
failed before the correction and the full uncached newsroom suite passed
afterwards. Metrics include retained-interruption index walks separately.
The unreleased separated format without checkpoint evidence has no
automatic migration. Same red boundary and rollback as above.

Checkpoint load and recovery now count distinct nonblank legacy identities
across processed and interrupted records. An interruption recorded twice
could hide a missing committed ID. Indexed stores check the root count
against processed and interrupted counts without walking history. The
overlap, blank ID and undersized index cases failed before the fix and
the uncached newsroom suite passed afterwards. Red checkpoint correction,
no authority change or new exceptions. Revert before activation.

The legacy coverage check now rejects blank or padded IDs using the
index's canonical spelling rule. An extra padded identity previously
inflated coverage. The cold-read fixture now measures uncommitted tail
index visits separately from retained interruptions. Padded identities
and a missing tail read reproduced locally before the correction.
Same red recovery boundary, no new authority. Revert before activation.

December 29 correction. Check each retained interruption against its
canonical map key before counting indexed or legacy coverage. This replaces
the indexed length shortcut and prevents receipts and recovery from naming
different batches. Both formats accepted duplicate record aliases before
the fix. Local focused race tests passed after it. No deployed proof.
Red checkpoint read boundary. No change to stored bytes, authority or
exceptions. Revert this commit before activation to undo the correction.

### CI run 52618988653 repairs and bounded offline sealed-chunk measurement

Red/yellow iteration 1 on `f245bcb86a`. No live operations, key handling,
retention activation or deployment.

- **CI gates and race-shard repairs (no weakened gates):**
  - `internal/historyread/catchup.go`: removed `opMu` and replaced it with a
    `stopping` flag under `mu` so `Close()` releases `mu` before `<-done` and
    concurrent `Start(ctx)` waits for draining without holding `mu` (respecting
    `ctx.Done()`), clearing `lockscope` without growing its baseline.
  - `internal/agentcore/rematerialize_history_lifecycle_test.go`,
    `internal/historyread/reader_lifecycle_test.go`: bounded `<-b.release`
    waits with `select` + `ctx.Done()` + `time.After(10s)` to satisfy
    `scripts/check-test-hang-guards.sh`.
  - `internal/deskprotocol/version.go`, `internal/deskprotocol/lock/28.1.0.json`:
    bumped `deskprotocol.Version` `28.0.0 -> 28.1.0` (minor) for optional
    `types.LearningRecord.DeskTrajectory` and `types.DeskTrajectorySnapshot`
    without modifying historical locks.
  - `nix/guest-floor-paths.txt`, `nix/guest-content-paths.txt`: added
    `internal/versionfence` to the floor list and the six K23 guest-imported
    packages (`contentmanifest`, `frontoverlay`, `historyarchive`,
    `historycatalog`, `historyread`, `versionfence`) to the content list.
  - `internal/platform/tape_sweep_refs_review_test.go`: allowlisted read-only
    `internal/platform/history_archive.go` in `TestAppendReceiptRowWritersAreKnown`.
  - `internal/computerevent/projection_batch_v3_test.go`: registered the four
    K23 shared-reader/restore-floor `WriteFloor` guards in
    `TestReaderReleaseWritesNoStoreFloor`.
- **Bounded offline sealed-chunk measurement and shrink diagnostic (S0):**
  - Promoted the pinned read-only directory source and encrypted-chunk SQLite
    VFS out of `*_test.go` into `internal/storeoffline/pinned_source.go` and
    `internal/storeoffline/sealed_chunks.go` (`RunSealedChunks`,
    `SealedChunkSchema` v1, `DecodeAndValidateSealedChunkReport`,
    `DecodeAndValidateAnyReport`).
  - Replaced the test-only 1-chunk cache with a bounded LRU plaintext chunk
    cache (`DefaultSealedCacheChunks = 16`, `MaxSealedCacheChunks = 64`) that
    zeroes every evicted/discarded chunk buffer while `verify()` still bypasses
    the cache on both pre- and post-scan authentication passes.
  - Added `internal/storeoffline/shrink.go` (`SummarizeShrink`) and wired
    `cmd/choir-store-measure --sealed-dir` (strict owner-only key file, bounded
    cache, optional `--io-stats-out`, zero plaintext DB assembly on disk) plus
    `--verify --shrink-summary` to separate physical bytes, reusable freelist
    pages (`immediately_truncatable_bytes` = freelist only when
    `auto_vacuum = 2`), intra-page unused bytes, `VACUUM INTO` free-space
    requirements (`1.2x` live), and logical stored-column payload.
  - Proof: synthetic fixtures and local race/gate runs only; no real Paper
    snapshot has been measured yet. Undo: revert this commit.
