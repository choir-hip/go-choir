# Paper VM persistent disk growth (87.73%) and broken World Machine feedback loops (2026-12-22)

Status: open; audited live on Node B (`a8a9dd8f1`) at 2026-12-22T07:02Z. Fixes sequenced immediately after the active P0 SQLite `/health` substrate fix and `WM10`.

## Problem

1. **Paper VM persistent disk is at 87.73% (`118.39 / 134.95 GB`, `3.1 GB` before the 90% gate).** `state.db` is `106.6 GB` (`26,029,608` pages, `0` free pages); full compaction cannot run (`compact.go` needs `1.2x` live size free, ~`128 GB`), so only row retirement followed by bounded `incremental_vacuum` can shrink the file.
2. **Multi-horizon prominence never reaches the live front page (`0 / 4,118` rows in `scores.json`, `0 / 100` public front rows).** Front ranking falls back to recency, and old prominence forecasts pile up without supersession.
3. **Emergent beat promotion stalls the entire sweep.** Beat `friedrich-merz` fails promotion on every pass, doubling the sweep interval (`10 → 20 min`).
4. **Capture-compression trust raw-read audits fail on timeouts (`~538` failed audits in retained logs),** keeping the spot-check share pinned at its `0.25` default, while snapshot failures report `CaptureTrustScore: 1.0` instead of unknown/neutral (`wm_capture.go:393`).
5. **Derived-key validation after boot walks `765,300` `actor_wake_outbox` rows at ~`10 rows/s` (~21 h) and restarts on every boot.**

## Evidence (live Node B `a8a9dd8f1` + code audit, 2026-12-22 07:02Z)

- **Disk & snapshots:** Volume `118.39 / 134.95 GB` (`87.73%`, `16.56 GB` free); `state.db` `106.6 GB` (`0` free pages); WAL `0.91 GB` at `03:40Z`. Snapshots are current (`snapshots_overdue=0`, `snapshots_unrecoverable=0`, `snapshots_ahead=0`; last capture `03:40Z` took `17m57s`, re-uploading `22,671 / 25,470` chunks = `14.7 GB`). Host disk is `69%` used (`147 GiB` free: `106 GiB` Paper `data.img`, `92 GiB` artifact store incl. `68 GiB` Paper chunks, `54 GiB` capture bodies, `35 GiB` tape segments, `28 GiB` Postgres, `28 GiB` Nix store).
- **Top three unbounded growers:**
  1. Non-event `og_objects` / `og_bodies` (`~48 GiB` growth since Nov 23, unmeasured composition; `ObjectRetireProjection.Validate` allows only six `choir.event` kinds). First candidate once `?store_composition=start` runs: projected `actor_wake_outbox` rows (~`1 GiB`).
  2. `run_memory_entries`: `2,153,036` rows, of which **`1,239,991` (`58%`)** are kept solely as carry sources aged `7–30` days (`runMemoryCarryMaxAge = 30d` in `internal/store/run_memory_retire.go`).
  3. `actor_updates`: processed rows never prune; rows must **never** be deleted (`update_id` is the replay-deduplication key and redrive family counter), but `content` on rows processed `>7d` ago can be blanked in small batches after auditing readers.
- **Prominence leak:** `RecordTextureWriteProminence` (`internal/agentcore/wm_bundle.go:917`) stamps the run's labels (`owner_private:capture`, `document`, `story`) onto prominence forecasts. `StoryProminenceScore` (`internal/worldmachine/prominence.go:610`) skips owner-private events, and supersession (`prominence.go:240`) skips them too.
- **Sweep mismatch:** Emergent beat detector (`internal/worldmachine/newsroom.go:1273`) counts outlets through citations; promoter (`newsroom.go:2443`) counts only direct sources, so `friedrich-merz` fails on every sweep and triggers exponential sweep backoff (`wm_horizon_sweep.go:503`).
- **WM10 pre-landing traps caught before merge:**
  - `ensureNewsroomGroundForecast` ran from boot with no beats (joining `corpus:choir` while captures mention `entity:*`), expired after `48h` with no sweep renewal, and passing beats at `p=0.5` would trigger permanent surprise casts (`0.46 > 0.35`).
  - `LearningRecord` needs `source_id`, `lead_seconds`, `origin_rank`, `provider`, `model`, `input_tokens`, `cached_tokens`, and `call_ms` before shipping, and `evaluateCaptureRoute` should fold incrementally by sequence cursor rather than reloading all learning records on every flush.

## Belief

1. Stripping only the four `publishAutoLabels` when `publishAutoProvenance` holds (`internal/agentcore/publish_auto_admission.go:41,85`) at `wm_bundle.go:781` and `:917–958` restores live front prominence scoring and supersession without ever leaking private stories (RED, two seats).
2. Lowering `runMemoryCarryMaxAge` from `30` to `7` days (replay-exact named-ID retire op) frees ~`2.5 GiB` + indexes across ~3 incremental vacuum runs, buying immediate disk runway while `?store_composition=start` runs after P0 clears (RED, two seats).
3. Aligning beat-promoter outlet counting with citation traversal, skipping unqualified beats instead of failing the sweep, and issuing ground forecasts from the sweep with real beat entities and base-rate probabilities closes the newsroom loop cleanly (orange, one seat).
4. Reporting unknown/neutral instead of `CaptureTrustScore: 1.0` on snapshot failure eliminates false confidence during store stress.

## Remaining error

- Non-event `og_objects` / `og_bodies` composition (~`48 GiB` growth since Nov 23) is still unmeasured until P0 clears and `?store_composition=start` runs safely on a healthy Paper VM.
- Whether any reader still inspects `actor_updates.content` after `7` days must be audited in code before blanking old processed content.
- Whether `scores.json` prominence reaches `>= 50%` coverage within one news cycle after the label fix must be proved live on staging.

## December 29, 22:32 UTC — check the shared snapshot separately

Paper reported 116,926,799,872 of 134,951,424,000 bytes used at 22:30 UTC
(86.64%, 4.22 GiB to the 90% gate) on be11389edeeb. Five retained guest
console files spanned 18:27:25 through 22:32:42 UTC. Count lines containing
the exact log prefixes below, then intersect with the literal error wrapper
from worldmachine.Store.loadSnapshot, "load worldmachine scope:".

| Prefix | Deadline lines | Also scope load |
| --- | ---: | ---: |
| worldmachine: capture ingest job | 327 | 164 |
| worldmachine: prominence forecasts | 164 | 163 |
| texture commit: prominence for | 165 | 164 |
| worldmachine: newsroom ground prior snapshot | 4 | 4 |
| worldmachine: horizon sweep error | 4 | 4 |

109 ingest lines say "giving up", 55 with that load wrapper. These counts
are log records. A shared load can fail many callers, a capture job retries
and the same revision can attempt prominence twice. No unique loss count
or storage attribution follows. The raw audit prefix had zero matches.

IngestCapturesBatch and wmRecordTextureProminence both acquire the shared
snapshot. An uncached load reads all world-machine kinds in scope. An
ingest attempt has 60 seconds and the independent shared load has 90.
A waiting caller can time out without the wrapper. The recovery candidate
at 7ba28e48a8 still has both paths. Separate loader versus caller failures
and measure bytes by kind on a sealed copy before choosing what to retire.
A receipt-only retirement plan releases zero bytes. Verify cold read parity,
actual returned filesystem bytes and the next growth interval separately.

At 22:35 UTC the public front response (HTTP 200, limit 100) included zero
numeric prominence values in 100 rows. This settles the response coverage
claim only. Missing scores do not mean zero importance. The observation
does not by itself explain a ranking or establish the cause of omissions.

## Live SQLite header and log, 2026-12-29 UTC

At 23:41 the health gate warned at 87.6% used. One subsequent check
timed out on public HTTP and SSH. A repeat with a 30 second timeout
passed, HTTP 200 ready, RSS 3.08 GiB and 4.08 GiB available.

The existing authorized guest GET
`/api/runtime/observability?store_tables=detail&store_tables_seconds=1&store_tables_only=store_meta`
reads the header before walking the named tree. No full scan, new guest
release or host decryption required. The first SSH attempt timed out.
Two subsequent responses were HTTP 200, restricted to store_meta, with
no header error. The PRAGMAs are separate reads, not an atomic snapshot.

| UTC | Page bytes | Pages | Free pages | Auto vacuum | Database bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| 23:49:16 | 4096 | 23601303 | 0 | 2 | 96670937088 |
| 23:50:02 | 4096 | 23601349 | 0 | 2 | 96671125504 |

At 23:50:02 the WAL was 9,719,582,672 bytes. Guest statfs showed
16,670,244,864 available of 134,951,424,000 bytes. Five incremental
vacuum runs had returned 26,334 pages. Mode 2 already supports incremental
vacuum, with no remaining whole free pages in these samples. The current
1.2x copy preflight would need about 116 GB. Intra-page waste and the
amount of live history safe to retire are unknown. Log file length alone
cannot establish how much is pinned, or by which reader. Compare the
producer's pin, checkpoint and WAL counters with volume availability after
the reader releases. Never remove the log file manually.

A follow-up plain GET showed WAL 9,726,570,192 bytes and zero explicit
post-read checkpoints or errors. The producer reported no capture in
flight, zero last pin seconds and its newest snapshot at 2026-12-28
14:03:10 UTC. Its 23:44:22 evaluation was floor limited at 207,127 tail
events. These counters do not count automatic SQLite checkpoints. No
active capture was observed to explain the high water mark.

### 2026-12-30 02:03 UTC · Adjacent full graph reads

After the refresh to 5b6fc026175a the Paper published again. Guest WAL
bytes rose from 67,108,864 at 01:55 to 569,882,552 at 02:03. All 14
maintenance runs reported incomplete backfills with zero errors and resets.
The last copied 107031 of 129802 frames. Repeated scope load timeouts,
growing WAL and incomplete checkpoints may share a cause. The checkpoint
can advance yet fail to catch up if each read takes a new mark before the
next tick. These samples cannot identify the holder or rule out writer load.

The existing full-snapshot slot supplies a boundary between transactions.
Give the existing worker one retry there after an incomplete periodic pass.
Keep the same threshold and failure backoff. Failure list for the drill

- A new filtered read begins before the worker can use a released mark.
- Reads trigger maintenance on an idle store or spin against another pin.
- Cancellation or shutdown strands a reader, or Reopen targets an old worker.
- A checkpoint failure becomes a graph read failure.

Live acceptance still requires repeated resets, continued publication and
bounded guest WAL across ordinary traffic. No main database or host image
shrink follows from this experiment.

### Bound the reader's share of maintenance

Independent review found that even with caller cancellation, a two-minute
worker could exhaust a 90-second load or a 15-second intake deadline.
At 02:06 UTC the same guest observability counters showed 20 incomplete
passes and 895,786,912 WAL bytes. At 02:15 they showed 39 incomplete
passes and 2,244,823,232 bytes. The last pass took 52 ms. Give the
reader at most 250 ms (under 2% of 15 seconds), skipping the offer on
shorter deadlines. This is a conservative wait budget, not a checkpoint
duration prediction. Other readers remain free to take a mark throughout.
Test a stalled worker, a short deadline, rearming after a timed pass,
and wait and reset accounting. A worker still running after the reader's
budget expires must remain governed by the store lifecycle.

The disposable 896999d9a filtered-reader drill (60c5d5e7c4) exposed
three variants of one scheduling problem. A busy reset after complete
backfill did not arm a handoff. Cancellation let the next reader race
the same worker. Another checkpointer could consume the opportunity with
a single busy result. A gap is a short interval shared by adjacent reads,
not an exclusive lock over all SQLite traffic. Accept a busy timed reset
as a reason to offer it. Share the original deadline across cancellation.
Yield once on initial checkpoint contention. Never block unrelated reads
or extend the deadline to guarantee a reset. The first repeated local run
after introducing the budget failed, with the specific assertion lost in
truncated output. The repeat observed a 247 ms reset. Test worker outcome
independently from completion within the reader budget.
