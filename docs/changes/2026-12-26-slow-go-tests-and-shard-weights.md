---
date: 2026-12-26
title: Slow Go tests refactor and CI shard weights refresh
class: yellow
---
What: Refactored the 7 slowest Go `-race` tests (test-only edits; zero production code changes; assertions preserved, with two documented path adjustments noted below), refreshed `scripts/go-test-split-weights` (1,674 entries, `@whole 2660`) and `scripts/go-test-runtime-weights` (1,238 entries) from CI run `51860151344` (`106b791c0`), and simulated 8 vs 10 vs 12 shards for both non-runtime and runtime matrices.

Why: In CI run `51860151344`, stale shard weights from `51519253933` stacked four of the slowest tests (`203.0s`, `120.9s`, `98.5s`, `56.1s`) onto non-runtime shard 1 (500 s execution, plus 3m 15s runner queue wait), while `TestSplitMigratesFixtureStore` ran 184.7 s on shard 2 and `TestSubCallsRouteReadsTheLedger` triggered an unnecessary 86.2 s cold `cmd/autoputer` build on runtime shard 6.

Before/after `-race -count=1` timings (local Apple Silicon Mac, and CI `51860151344`):

| Test | Package | CI `51860151344` | Local before | Local after | Speedup | Root cause & fix |
| --- | --- | ---: | ---: | ---: | ---: | --- |
| `TestEveryRelayedHandlerReadsABoundedBodyBeforeItAuthorizes` | `internal/platform` | 203.03s | 27.11s | 5.48s | 4.95x | Byte-by-byte `' '` loop in `endlessBody.Read` + 192 MiB probe fed to all 5 `boundedByTheDoorOnly` residuals (960 MiB wasted whitespace scanning). Switched to `copy` from a 64 KiB block, bounded non-residual probes to `limit + 1 MiB` (strictly above `limit + 256 KiB`) and residuals to `4 KiB` (still proves `read > 0`), and ran probes concurrently against the thread-safe handler. |
| `TestCarryAfterThePassIsTheSameSourceOrNone` | `internal/store` | 96.68s | 74.98s | 13.51s | 5.55x | Seeded 444 runs via 444 `PutBatch` + 1,332 individual tape-appended `AppendRunMemoryEntry` transactions, then ran 512+ `LatestActorRunMemoryEntries`/`carryCandidates` full-table JSON scans on an unvalidated `og_key_index`. Batched seeding into 1 `PutBatch` + batched `runMemoryEvents` ops, verified a 10-case subset (`size == 1` plus `size == 2` `mask=1`/`mask=10`) on the unvalidated JSON-scan path for parity, then ran `ValidateDerivedKeys` once for the full 128-case indexed sweep. |
| `TestEventTableNothingStampsInDeploy1` | `internal/store` | 120.88s | 51.93s | 5.82s | 8.92x | `listExportData` ran `go list -export` across all `./internal/... ./cmd/... ./scripts/...` (including leaf binaries and unrelated packages) and type-checked ~45 packages serially. Split metadata discovery from `-export` (exporting only imports of `computerevent`-dependent packages) and parallelized `go/types` checking heaviest-first with per-worker importers. |
| `TestSplitMigratesFixtureStore` | `internal/store` | 184.68s | 61.19s | 7.84s | 7.80x | `newSplitFixture` omitted the 1-in-70 large-body cap on `choir_events` (inserting 444 x 200 KiB = 91 MB of `'z'` blobs), ran 16,000 unprepared `tx.Exec` calls, allocated `string(v)` per column in `splitDigest`, and verified 2,000 sampled rows redundantly on top of full-table SHA-256 digests. Matched the 1-in-63 large-body cap on `choir_events`, prepared insert statements, wrote `sql.RawBytes` directly to SHA-256, sized fixture to `1500`/`1200` (5-6 copy batches each, > sample), and set `headerBodySplitSample = 100` (still exercising random-sample verify while `oldSplitDigests`/`newSplitDigests` verify 100% of rows). |
| `TestReopenWithManyRowsDoesNotTouchOgObjects` | `internal/store` | 98.53s | 25.59s | 3.52s | 7.27x | Seeding 3,000 rows called `objectgraph.WriteObjectTx` (6,000 unprepared SQL parses under `-race`) and `sqliteTableDigest` reflection-formatted every row via `fmt.Fprintf("%v")`. Switched seeding to prepared `objectgraph.WriteObjectStmts` (keeping all 3,000 rows) and streamed `quote()`d `[]sql.RawBytes` in `sqliteTableDigest` so NULL, empty TEXT, empty BLOB, and TEXT/BLOB byte collisions stay distinct. |
| `TestSubCallsRouteReadsTheLedger` | `internal/agentcore` | 86.15s | 5.79s | 0.59s | 9.81x | `newSubCallFixture` unconditionally called `deskTestWorkerBin(t)` (`go build ../../cmd/autoputer`), even for ledger/API tests that never spawn a desk worker. Moved `deskTestWorkerBin(t)` into `subCallFixture.research`. |
| `TestT3_ACutInsideSpeechKeepsEveryWordOnce` | `internal/podcastworker` | 56.07s | 29.99s | 6.17s | 4.86x | `synthWAV` computed 64M `math.Sin` samples per test, fake `ffmpeg` copied 128 MB, `DecodeFile` ran 40,000 unused 1024-point FFTs in `wavTrack`, and `TestMain2FakeTSTT` did per-frame `io.ReadFull` calls under `-race`. Precomputed periodic WAV cycles in `synthWAV`, hard-linked in fake `ffmpeg`, batched reads in `TestMain2FakeTSTT`, and called `tr.transcribeWAV` directly in `TestT3` (`DecodeFile` remains covered by `TestT1T2T3`, `T4`, `T6`, `T9`). |

Shard balance simulation (`plan_split` / `plan_deal` over 5,095 non-runtime split test names + 3,302 runtime tests with refreshed weights, `@whole = 266.0s`, 20-runner account cap):

| Matrix | Shards | Max shard | Min shard | Skew | Est. test wall | Concurrent runners (with ~8-9 gate jobs) |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| non-runtime | 8 | 295.7s | 295.7s | 0.0s | ~296s | 16 test + ~8-9 gates = 24-25 (>20 cap) |
| non-runtime | 10 | 266.0s (`@whole`) | 229.2s | 36.8s | ~266s | 18-20 test + ~8-9 gates = 26-29 |
| non-runtime | 12 | 266.0s (`@whole`) | 183.3s | 82.7s | ~266s | 20-24 test + ~8-9 gates = 28-33 |
| runtime | 8 | 266.5s | 266.4s | 0.1s | ~267s | 16 test + ~8-9 gates = 24-25 (>20 cap) |
| runtime | 10 | 213.2s | 213.1s | 0.1s | ~213s | 18-20 test + ~8-9 gates = 26-29 |
| runtime | 12 | 177.7s | 177.6s | 0.1s | ~178s | 20-24 test + ~8-9 gates = 28-33 |

Recommendation: keep both matrices at 8 shards given the 20-runner cap (8+8 plus ~8-9 gates already reaches 24-25 concurrent jobs, so bumping to 10-12 shards worsens queueing). At 10+ shards, non-runtime hits the `@whole = 266.0s` floor on the two whole-package shards immediately (only 29.7 s max gain at 10, 0 s more at 12), and adding 4-8 more shards increases runner queueing beyond the 3+ minute queue delays already seen in `51860151344`.

Proof: Local `-race -count=1` runs passed for all 7 refactored tests and companion tests in modified files, full `go test -race -count=1 ./internal/podcastworker` passed, `.github/scripts/go-shard-discovery-test` passed, `scripts/check-test-hang-guards.sh` passed, and `python3 -I scripts/check-entries` passed. CI run proof pending landing.

Replaced: Unbatched/unprepared test fixtures, serial/over-broad `go list -export` in `event_table_stamp_guard_test.go`, unconditional `deskTestWorkerBin` in `newSubCallFixture`, and stale CI `51519253933` shard weights in `scripts/go-test-split-weights` and `scripts/go-test-runtime-weights`.

Undo: `git revert` this commit; no production code or schema is affected.
