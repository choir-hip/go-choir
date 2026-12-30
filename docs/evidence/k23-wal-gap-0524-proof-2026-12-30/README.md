# K23 Disposable Overlay Evidence for Combined Candidate `0524880667`

Standing: built | kind: happened | settled-by: checkout c2866dd43e61e8d28be323aef1821faf591f0e7a (code equal to 052488066723902897c0803f334b3750b1329917) + go test -race -count=2 -overlay (claim 20261230T0230Z-k23-wal-gap-0524-overlay-evidence)

## Scope & Method

- **Candidate code under test:** `052488066723902897c0803f334b3750b1329917`.
- **Overlay checkout:** `c2866dd43e61e8d28be323aef1821faf591f0e7a` (or a later docs-only refinement commit on this branch whose `internal/`, `cmd/`, and `nix/` trees match `052488066723902897c0803f334b3750b1329917` by exact SHA comparison). Note that `052488066723902897c0803f334b3750b1329917` itself does not contain the overlay file.
- **Overlay file:** [wal_gap_0524_evidence_test.go.overlay](wal_gap_0524_evidence_test.go.overlay)
- **Claim:** `20261230T0230Z-k23-wal-gap-0524-overlay-evidence` ([docs/calibration/claims/20261230T0230Z-k23-wal-gap-0524-overlay-evidence.md](../../calibration/claims/20261230T0230Z-k23-wal-gap-0524-overlay-evidence.md))
- **Corrections over prior `60c5d5e7` overlay:**
  1. **Production threshold untouched (`> 128.00 MiB`):** `c.triggerBytes` is never lowered; every scenario asserts `TriggerBytes == 134,217,728 B` (`128.00 MiB` = `2 * dbx.SQLiteJournalSizeLimit`) and seeds `132` × `1 MiB` pad rows in one transaction, producing `139,416,712 B` (`132.96 MiB`) of WAL.
  2. **Real filtered reader:** Every graph snapshot read runs through `s.ogReadStore.ReadObjectSnapshotFiltered`.
  3. **Single-shot timed cycles via `beforePassive` barrier:** `ev0524RunSingleTimedCycle` installs a `beforePassive` hook that resets `c.interval = time.Hour` and clears `c.beforePassive` **before** releasing the timed cycle to execute `PRAGMA wal_checkpoint(PASSIVE)`, preventing a second timed tick from racing with the gap window.
  4. **Event semantics & ordering:** Ordered events are recorded via `ev0524EventLog` without a `200ms` sleep probe. Note that `timed_before_passive`, `gap_before_passive`, `gap_passive_r1`, and `gap_passive_r2` fire **before** `PRAGMA wal_checkpoint(PASSIVE)` executes (not after PASSIVE completes), and `timed_before_reset` / `gap_before_reset` fire **before** `PRAGMA wal_checkpoint(TRUNCATE)` executes.
  5. **Strict separation of Assertions vs Observations:** Deterministic assertions are separated from non-forced observations (cold `132.96 MiB` cycle time vs `250ms` `snapshotGapWait`, and mixed continuing-writer traffic in S5).
  6. **Measurement definitions:**
     - **Parity checks** (`ev0524AssertParity`) verify exact row counts (`ev0524_pad`, `ev0524_writes`), filtered object count (`12`), and `PRAGMA quick_check == ok` (not full row/body content hashes).
     - **Cycle `Duration`** (`WALMaintenanceCycle.Duration`) is full `runWALCycle` wall time (DB/conn open, PRAGMAs, Stage 1 `PASSIVE`, Stage 2 `TRUNCATE`, and `walFileBytes`), **not** `PASSIVE` execution time alone.

## Exact Reproduction Command

Run from a checkout that contains the overlay file (starting at `c2866dd43e61e8d28be323aef1821faf591f0e7a`, or a later docs-only commit `<checkout-sha>` verified to have identical code trees to `052488066723902897c0803f334b3750b1329917`; Go `1.26.10`):

```sh
CHECKOUT_SHA=$(git rev-parse HEAD)  # checkout containing this overlay
# 93328db0c9 is the rebased candidate with identical code, available on
# the landing branch even when the original experiment branch is absent.
git diff --exit-code 93328db0c9b11613b7ae08c42f5fa7746c82fb4a "$CHECKOUT_SHA" -- internal/ cmd/ nix/ || exit 1
export GOTOOLCHAIN=go1.26.10 GOFLAGS="-trimpath -gcflags=github.com/yusefmosiah/go-choir/...=-dwarf=false"
OVERLAY=$(mktemp)
trap 'rm -f "$OVERLAY"' EXIT
printf '{"Replace":{"%s/internal/store/wal_gap_0524_evidence_test.go":"%s/docs/evidence/k23-wal-gap-0524-proof-2026-12-30/wal_gap_0524_evidence_test.go.overlay"}}' "$PWD" "$PWD" > "$OVERLAY"
go test -race -count=2 -v -overlay="$OVERLAY" -run '^TestK23WALGap0524DisposableEvidence$' ./internal/store
```

Observed result on `c2866dd43e61e8d28be323aef1821faf591f0e7a`: **`PASS` (`ok github.com/yusefmosiah/go-choir/internal/store 53.770s`, 2/2 runs green under `-race`, zero data races).**

## Failure List Covered (Written Before Execution)

| ID | Failure mode checked | Scenario |
| --- | --- | --- |
| F1 | Cold `> 128.00 MiB` `BackfillIncomplete` timed pass fails to arm `gapEligible` once or breaks counts/`quick_check` across adjacent `ReadObjectSnapshotFiltered` handoff | S1 |
| F2 | `ResetBusy` at `mxFrame` fails to arm `gapEligible`, or real SQLite `WAL_CKPT_LOCK` `busy=1` on `gap && round == 1` aborts instead of retrying into round 2 | S2a, S2b |
| F3 | Canceling a gap-opening caller causes replacement `ReadObjectSnapshotFiltered` to emit a duplicate `GapOffers` or fail to complete cleanly | S3a |
| F4 | Caller with `<= 250ms` deadline consumes `gapEligible`, or waiting past `snapshotGapWait` fails to record `GapWaitTimeouts`, breaks counts/`quick_check`, or re-offers on subsequent reads | S3b |
| F5 | Unrelated long `ReadDB` reader causes gap-retry spin on subsequent filtered reads instead of running once and recovering after release | S4a |
| F6 | Maintenance `openHook` error during gap fails `ReadObjectSnapshotFiltered`, fails to record `Errors`/`ConsecutiveFailures`, or spuriously re-arms `gapEligible` | S4b |
| F7 | Continuing writer + repeated adjacent `ReadObjectSnapshotFiltered` at `> 128.00 MiB` suffers write/read errors or row/object count or `quick_check` regressions | S5 |

## Deterministic Assertions (Passed 2/2 Under `-race`)

| Scenario | Narrowed Asserted Invariants & Ordered Events (`before_*` = before PRAGMA executes) | Run 1 | Run 2 |
| --- | --- | --- | --- |
| **S1** | `TriggerBytes=134,217,728 B` (`128.00 MiB`), `WALPinned=139,416,712 B` (`132.96 MiB`), `GapOffers=1`, `GapRuns=1`, `Runs=2`, `Errors=0`, counts (`132` pad, `12` objs) + `quick_check=ok`; order `r1_keep_entered < timed_before_passive < r1_released < gap_before_passive` | PASS (3.50s) | PASS (3.14s) |
| **S2a** | `ResetBusy` at `mxFrame` (`BusySkips=1`) armed gap; `GapOffers=1`, `GapRuns=1`, `GapResets=1`, `Resets=1`, `WALAfter=0 B`, counts + `quick_check=ok`; order `r1_mxframe_keep_entered < timed_before_passive < timed_before_reset < r1_released < gap_before_passive < gap_before_reset < r2_keep_entered` | PASS (3.34s) | PASS (3.09s) |
| **S2b** | Real competing `PRAGMA wal_checkpoint(FULL)` held `WAL_CKPT_LOCK` (verified by `busy_timeout=0` probe `busy==1`); gap retried round 1 -> round 2 (`PassiveRounds=2`, `BackfillIncomplete=false`), `GapOffers=1`, `GapRuns=1`, `GapResets=1`, `WALAfter=0 B`, counts (`132` pad, `1` write, `12` objs) + `quick_check=ok`; order `timed_before_passive < competitor_holds_ckpt_lock < gap_passive_r1 < gap_passive_r2 < competitor_full_done < gap_before_reset < r2_keep_entered` | PASS (3.29s) | PASS (3.27s) |
| **S3a** | **Proves no duplicate offers (`GapOffers=1`), not actual shared wait duration** (shared-deadline wait is proved deterministically by `TestWALMaintenanceGapSharedDeadline` under `testing/synctest` in `internal/store/wal_snapshot_gap_test.go`): `R_cancel` returned `context.Canceled` with `phase=snapshot_gap` timing log; replacement ran without incrementing `GapOffers` (`GapOffers=1`, `GapRuns=1`, `GapResets=1`, `GapWaitTimeouts=0`, `WALAfter=0 B`), counts + `quick_check=ok`; order `gap_open_entered < r_cancel_returned < r_repl_before_gap_enter < gap_open_released < gap_before_passive < gap_before_reset < r_repl_before_gap_exit < r_repl_keep_entered` | PASS (3.14s) | PASS (3.06s) |
| **S3b** | **Proves short-deadline skip (`150ms` -> `GapOffers=0`) and total `GapWaitTimeouts=1` while `openHook` stays blocked** (no pre-`R_timeout` delta was measured after `R_cancel`, so `GapWaitTimeouts=1` establishes total timeouts across `R_cancel` + `R_timeout`, not per-caller attribution): `GapOffers=1`, `GapWaitTimeouts=1`, `GapWaitMillis=251`, `R_timeout` counts + `quick_check=ok`; third post-expiry read did not re-offer or increment timeouts (`GapOffers=1`, `GapWaitTimeouts=1`); after `gap_open_released`, background worker reset `WALAfter=0 B` (`GapRuns=1`, `GapResets=1`, `Errors=0`); order `timed_before_passive < gap_open_entered < r_cancel_returned < r_timeout_before_gap_enter < r_timeout_before_gap_exit < r_timeout_keep_entered < gap_open_released < gap_before_passive < gap_before_reset` | PASS (3.38s) | PASS (3.42s) |
| **S4a** | Unrelated long `ReadDB` pin: `GapOffers=1`, `GapRuns=1`, `GapResets=0`; second filtered read did not spin (`Runs=2`, `GapOffers=1`); post-release timed pass reset `139,416,712 B` (`132.96 MiB`) -> `0 B` (`Resets=1`, `Runs=3`, counts + `quick_check=ok`) | PASS (3.33s) | PASS (3.43s) |
| **S4b** | Injected `openHook` failure: `R1` succeeded with counts + `quick_check=ok`, `Errors=1`, `ConsecutiveFailures=1`, `R2` did not re-offer (`GapOffers=1`, `Runs=2`); post-clear timed recovery reset `139,416,712 B` (`132.96 MiB`) -> `0 B` (`Resets=1`, `ConsecutiveFailures=0`) | PASS (3.22s) | PASS (3.32s) |
| **S5** | Continuing writer + `R1 -> R2 -> R3` at `> 128.00 MiB`: `TriggerBytes=134,217,728 B`, `WriteErrs=0`, `WritesPin=2`, `WritesHandoff=1`, `TotalWrites=3`, `GapOffers=1`, `GapRuns=1`, `Errors=0`, row counts (`132` pad, `3` writes) + object count (`12`) + `PRAGMA quick_check=ok` | PASS (3.03s) | PASS (3.14s) |

## Honest Non-Forced Observations

| Scenario | Metric | Run 1 | Run 2 | Observed Facts vs Inference |
| --- | --- | --- | --- | --- |
| **S1** (Cold `132.96 MiB` WAL from frame 0, writer paused) | `GapWaitTimeouts` / `GapWaitMillis` / full cycle `Duration` / `GapResets` / `WALAfter` | `1` / `250ms` / `443ms` / `1` / `0 B` | `1` / `250ms` / `312ms` / `1` / `0 B` | **Observed:** Full gap cycle wall time (`443ms`/`312ms`, not `PASSIVE` alone) exceeded the `250ms` `snapshotGapWait` cap on both runs (`GapWaitTimeouts=1`, `GapWaitMillis=250`). `R2` returned cleanly after the `250ms` cap while the background worker completed `TRUNCATE` (`132.96 MiB -> 0 B`, `GapResets=1`). |
| **S2a** (Pre-backfilled `132.96 MiB` WAL, armed by `ResetBusy`) | `GapWaitTimeouts` / `GapWaitMillis` / full cycle `Duration` / `GapResets` / `WALAfter` | `0` / `24ms` / `24ms` / `1` / `0 B` | `0` / `23ms` / `22ms` / `1` / `0 B` | **Observed:** Once Stage 1 backfill had already caught up on the prior timed cycle, the full gap cycle completed in `24ms`/`22ms` (`GapWaitTimeouts=0`, `GapResets=1`, `WALAfter=0 B`). |
| **S2b** (Real `WAL_CKPT_LOCK` contention on round 1 -> 1-page competitor `FULL`, `139,424,952 B` = `132.97 MiB`) | `GapWaitTimeouts` / `GapWaitMillis` / full cycle `Duration` / `PassiveRounds` / `GapResets` | `0` / `90ms` / `89ms` / `2` / `1` | `0` / `92ms` / `91ms` / `2` / `1` | **Observed:** Full gap cycle (including the `50ms` round-1 retry pause, competitor `FULL` completion, round-2 `PASSIVE`, and Stage 2 `TRUNCATE`) completed in `89ms`/`91ms` (`GapWaitTimeouts=0`, `PassiveRounds=2`, `GapResets=1`). |
| **S3a** (Pre-backfilled `132.96 MiB` WAL, replacement after cancel) | `GapWaitTimeouts` / `GapWaitMillis` / full cycle `Duration` | `0` / `22ms` / `22ms` | `0` / `22ms` / `22ms` | **Observed:** Full gap cycle completed in `22ms` on both runs with `GapOffers=1`, `GapWaitTimeouts=0`, `GapResets=1`, `WALAfter=0 B`. |
| **S5** (Mixed traffic: continuing writer on `s.db` + adjacent `R1 -> R2 -> R3`, **non-forced**) | `WALPinned` -> `WALAfterR2` -> `WALAfterR3` -> `WALFinal` | `139,416,712` (`132.96 MiB`) -> `139,433,192` (`132.97 MiB`) -> `67,108,864` (`64.00 MiB`) -> `67,108,864 B` | `139,416,712` (`132.96 MiB`) -> `139,433,192` (`132.97 MiB`) -> `67,108,864` (`64.00 MiB`) -> `67,108,864 B` | **Observed counts/metrics:** `WritesPin=2`, `WritesHandoff=1`, `TotalWrites=3`, `WriteErrs=0`, `GapOffers=1`, `GapRuns=1`, `GapResets=0`, `Resets=0`, `GapWaitTimeouts=0`, `GapWaitMillis=73ms/72ms`, `PassiveRounds=2`, `LogFrames=-1`, `Checkpointed=-1`, `BackfillIncomplete=true`, full cycle `Duration=72ms/72ms`, writer latency `p50=63.198ms / max=312.531ms` (Run 1) and `p50=60.095ms / max=307.315ms` (Run 2). **Inference (not directly measured):** SQLite does not expose the `WAL_CKPT_LOCK` holder to the test; attributing the `busy=1` (`LogFrames=-1, Checkpointed=-1`), `307-312ms` writer max latency, and shrink to `64.00 MiB` (`SQLiteJournalSizeLimit`) to `s.db`'s `wal_autocheckpoint=1000` is inferred from those concurrent observations. |

## Remaining Limits & Problems Observed

1. **Cold `> 128.00 MiB` full cycle wall time vs `250ms` `snapshotGapWait` cap (S1):** Even at `132.96 MiB` (`139,416,712 B`) on local NVMe, the cold unbackfilled gap cycle took `443ms`/`312ms` end-to-end (full cycle time, not `PASSIVE` alone), exceeding `snapshotGapWait` (`250ms`) and recording `GapWaitTimeouts=1`. Once a timed cycle has already caught up to `mxFrame` (S2a `ResetBusy`), the full gap cycle took `24ms`/`22ms`.
2. **S3a / S3b coverage boundaries:** S3a proves no duplicate `GapOffers` (`1`) and clean completion after caller cancellation, not actual shared remaining-window wait duration (covered by `TestWALMaintenanceGapSharedDeadline` under `testing/synctest`). S3b establishes total `GapWaitTimeouts == 1` across `R_cancel` + `R_timeout` while `openHook` stays blocked (plus no increment on `R_after_expiry`), not a per-caller delta isolating `R_timeout` alone.
3. **S5 lock-holder attribution & non-reset gap cycle:** Under continuing writes on `s.db`, both runs observed `GapResets=0`, `PassiveRounds=2`, `LogFrames=-1`, `Checkpointed=-1`, `BackfillIncomplete=true` (`72ms` full cycle), while the WAL dropped from `132.97 MiB` to `64.00 MiB` between `R2` and `R3`. That the competing `WAL_CKPT_LOCK` holder was `s.db`'s `wal_autocheckpoint=1000` is inferred rather than directly measured.
4. **Parity scope:** `ev0524AssertParity` checks row counts (`ev0524_pad`, `ev0524_writes`), filtered object count (`12`), and `PRAGMA quick_check == ok`; it does not verify per-row/body byte digests.
5. **Disposable local Mac proof only:** This overlay proves in-process SQLite behavior on local APFS and does not replace staging (`choir.news`) Paper telemetry under real multi-GiB WAL and live reader/writer arrival rates.
6. **Initial overlay setup bug fixed before `c2866dd43` run:** The first draft of S2b/S3a/S3b ran `PRAGMA wal_checkpoint(PASSIVE)` before opening `holdTx`, so SQLite assigned `holdTx` read mark `0` (not pinning the WAL). Opening `holdTx` while `nBackfill == 0 < mxFrame` fixed the test setup; all numbers above come from the `c2866dd43` overlay against unmodified `0524880667` code.
