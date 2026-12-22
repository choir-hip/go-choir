# Test suite 10–100× efficacy & speed redesign (2026-12-22)

Standing: governing | kind: decided | settled-by: owner ruling 2026-12-22 ("we can 10-100x our test efficacy, impact per line of code"; "tests 3 slice redesign need be its own mission")

Measured at `origin/main` `3430aa4a7` (read-only audit by GPT-6.3 Astra Low, 2026-12-22). Implemented by mission **K22** ([choir-test-efficacy-and-speed-2026-12-22.md](../definitions/choir-test-efficacy-and-speed-2026-12-22.md)).

## 1. Measured baseline (`3430aa4a7`)

| Area | Test files | Test LOC | Prod LOC | Go tests | `t.Parallel()` | `Sleep / After / Ticker` |
|---|---:|---:|---:|---:|---:|---:|
| `internal/agentcore` | 524 | 142,296 | 125,234 | 2,817 | 32 | 151 / 95 / 0 |
| `internal/store` | 217 | 60,378 | 57,369 | 1,077 | 1 | 27 / 43 / 0 |
| `internal/textureowner` | 97 | 17,518 | 18,470 | 339 | 4 | 6 / 3 / 0 |
| `internal/platform` | 207 | 68,127 | 69,621 | 1,308 | 0 | 52 / 14 / 0 |
| `internal/worldmachine` | 15 | 10,713 | 18,101 | 108 | 29 | 1 / 4 / 0 |
| `mobile/AutoradioLab` | 171 | 35,955 | 42,138 | — | — | — |
| `mobile/AutoradioKit` | 95 | 17,685 | 26,553 | — | — | — |
| **All Go** | **2,602** | **668,612** | **686,359** | **14,897** | **126** | **535 / 453 / 1** |
| **All surveyed** | **3,018** | **759,316** | **828,217** | | | |

- Only **120 of 14,897 Go test functions (`0.81%`)** call `t.Parallel()`.
- Fixture amplification: `agentcore.testRuntime` (`535` call sites), `radioRuntime` (`267`), `store.openTestStore` (`368`), `platform.openTestPlatformStore` (`155` = `310` fresh Postgres DB creations re-running full migrations).
- GitHub Actions race run `50983925134` (`a8a9dd8f1`): **18m26s** wall clock to Go gate completion, **143m28s** combined runner time across 16 Go shards (`8` runtime shards `458–600s`, `8` non-runtime shards `428–629s`, Nix eval `512s`, landing gates `363s`).

## 2. Escape analysis: six real production defects that slipped past 759k test LOC

| Live escape | Why existing tests missed it | Executable invariant required |
|---|---|---|
| `/health` writer contention & `RedriveFamilyStatus` `OR LIKE` scan | Health tests checked bounded timeout, actor tests checked reader access; neither checked work bounds on large history or read-pool attribution with `s.db` held | Hold writer, exercise all registered health & polling reads, assert read-pool attribution + bounded row visits as unrelated history grows |
| Prominence **0/4,118** (`owner_private` leak) | Bundle tests checked synthetic unlabelled forecasts; real publish-auto runs carried `owner_private` labels that hid them from scoring and supersession | Generate realistic IFC label combinations end-to-end through `write → score → supersede → public front`, asserting authorized visibility AND strict private exclusion |
| `cb4a68cc4` live intake stopped | Arrival routing wrote valid records with no live consumer | Every accepted arrival must reach a registered consumer and durable work item or explicit terminal disposition; replay never duplicates work |
| **7.7 GiB** Paper VM OOM | Small fixtures missed concurrent snapshots and dense graph expansion | Replay dense graphs under concurrent sweeps; bound peak live bytes, full-scope reads, and allocation scaling `N → 2N` |
| `?section=opinion` 502 planner trap | Correct empty results hid Postgres backward scan over unrelated object kinds | Skewed-distribution `EXPLAIN` plan gates across all latency-sensitive SQLite and Postgres queries (empty, sparse, dense, cursor) |
| `friedrich-merz` beat sweep stall | Detector counted cited outlets, promoter counted direct sources; unit tests each agreed with their own code | Every detected eligible candidate must be promotable against the same snapshot; one rejected proposal leaves other candidates progressing |

## 3. Three-slice execution plan (`TE1`–`TE3`)

### Slice 1 (`TE1`): Six executable production invariants (+1.5–3k LOC)
1. SQL execution-boundary inventory + registered query contract check.
2. Skewed-fixture SQLite `EXPLAIN QUERY PLAN` & PostgreSQL JSON `EXPLAIN` plan gates (modeled on the Opinion 12,000-capture planner test).
3. Read/write pool attribution harness exercising `/health` and polling paths while `s.db` holds a write transaction.
4. Generated arrival → duplicate delivery → crash/planned restart → replay property tests checking canonical equivalence and Law L6.
5. IFC label-combination & mixed citation-graph producer-consumer matrix tests (visibility + zero private leak + Law L9 detector/promoter parity).
6. Historical counterexample harness replaying all six historical defects against their broken commits (each invariant MUST fail on the broken SHA and pass on the fix).

#### `TE1` as built (2026-12-22)

`scripts/verify-te1-counterexamples` runs each case in a scratch export of
HEAD, with the fix taken out (or put in, when HEAD lacks it), and counts only
a named test's PASS or FAIL, never a build error. All nine cases proved in one
run on the Mac on 2026-12-22.

| Escape | Invariant and test (`TestTE1_…`) | Fix used as counterexample |
|---|---|---|
| redrive-family scan | `ActorPollReadsSeekOnSkewedBacklog` records the SQL the mailbox issues and refuses a walk of `actor_updates` | `bd1c196da` |
| pending-count history walk | `HealthCountAndObjectListsSeekOnSkewedStore` | `bd1c196da` |
| `/health` and reads on the writer | `HealthAndCriticalReadsIgnoreAHeldWriter` | `bd1c196da` |
| live intake stop | `ArrivalReachesAConsumerThroughDuplicateCrashAndReplay` | `b98274107` |
| prominence 0 of 4,118 | `PublicationGateAndProminenceAgreeOnEveryLabelSet` | `0253e6a3d` |
| `friedrich-merz` sweep stall | `EmergentBeatDetectorAndPromoterAgree` | `0253e6a3d` |
| 7.7 GiB OOM | `EmergentBeatDetectionScalesLinearly` (overlaid on `b98274107^`) | `b98274107` |
| opinion planner trap | `FrontQueriesKeepTheirPlanOnACaptureHeavyCorpus` | `e06f19758` |
| `runningMu` hang | `HealthAnswersWhileALifecycleTransitionIsStuckOnTheWriter` | `e5b97601c` |

Not covered: the OOM's other two causes (four concurrent cold snapshots on the
write connection; the retirement spin) have only the shared-scope-read bound.
The SQL gate covers the queries listed above, not an inventory of every query.
There is no generated (randomized) arrival sequence and no planned-restart leg;
the arrival table is fixed and the restart is a crash boot.

### Slice 2 (`TE2`): Template-DB fixtures, fake clocks & parallelism (−10–25k LOC, ~30–40% faster CI)
1. Build one closed, checkpointed SQLite template per schema version per test process; clone into isolated test dirs (keep dedicated cold-open/migration tests).
2. Bootstrap immutable PostgreSQL templates once per test process; clone `control` and `graph` databases via `CREATE DATABASE ... TEMPLATE`.
3. Split `testRuntime` / `radioRuntime` callers into pure decision tests, store-backed integration, and full runtime.
4. Replace `time.Sleep` scheduling waits with explicit completion channels or virtual clocks; remove process-global poll state in `testRuntime` so `t.Parallel()` runs cleanly under `-race -shuffle=on`.
5. Emit per-test timing + DB-open counts in CI and refresh `scripts/go-test-runtime-weights`.

### Slice 3 (`TE3`): Consolidate redundant examples & brittle source-text tests (−60–120k LOC, 10–100× kills/LOC)
1. Consolidate repeated auth, routing, pagination, and malformed-input examples into table/matrix contract tests.
2. Audit and replace brittle source-string assertions (`69` `AutoradioLab` `readFileSync` test files, `373` Go `os.ReadFile`/`parser.ParseFile` test files) with behavioral or AST architecture checks.
3. Preserve all security negatives, migration history, crash semantics, production incident reproductions, and real database planner tests.
4. **Hard deletion rule:** delete a test ONLY after its replacement catches the same historical defect or seeded fault (including every unique negative case).

## 4. Metric

Track **distinct historical regressions + seeded faults caught per 1,000 maintained test lines** alongside **CI runner-seconds per detected fault** and **wall-clock Go gate time** (target: `18m26s → 9–13 min`, `70–140k` fewer maintained test lines).
