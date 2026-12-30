---
date: 2026-12-30
title: Harden K27 fixed-clock Paper observation boundaries, predecessor failure durability, HTTP anomaly refusal, and overlay mtime checks
class: orange
---
What: Closed five boundary-integrity defects in the K27 fixed-clock Paper
observation producer (`internal/platform/paper_observations*.go` and
`internal/platform/publication_front_importance.go`):
(1) `RecordPaperObservation` opens the UTC-day JSONL ledger `O_RDWR|O_APPEND`
under `fileMu.Lock()`, inspects the last byte of any non-empty existing file,
and prepends `\n` when missing so a prior torn or malformed line cannot glue
onto and poison subsequent appends while staying intact as a detectable
anomaly;
(2) `PaperObservationScheduler.RunSlot` preserves fail-closed error refusal on
corrupt or unreadable predecessor ledgers while clearing cached predecessor
state and durably recording an explicit `unavailable` `edition_cutoff` record
(`previous_edition_ledger_corrupt` or `previous_edition_ledger_unreadable`,
with `backlog: nil`);
(3) `HandleInternalPaperObservations` (`GET /internal/platform/paper-observations`)
and `HandleInternalPaperObservationSnapshot` (`GET /internal/platform/paper-observations/snapshot`)
now share identical fail-closed HTTP `500` handling (`error: "paper observation
ledger integrity failure"` plus `anomalies`) whenever ledger anomalies are
present;
(4) `frontImportanceCache.snapshotAt` opens `scores.json` once, reads its
bytes, checks both the opened descriptor's `ModTime` (before and after reading)
and `scored_at` against `observedAt` (refusing as `future_excluded` if either
is strictly after `observedAt`, and `stale` if either exceeds
`frontImportanceMaxAge`), while preserving legitimate historical fixtures; and
(5) `observePublicationSnapshotTx` fails closed with
`unavailable_reason = "edition_corrupt_version_timestamp"` when a version
carries a non-empty unparseable `published_at`, preserving the legacy
`created_at` fallback only when `published_at` is absent.

Why: Prevent damaged predecessor history from disappearing as silent downtime,
prevent HTTP window queries from returning `200 OK` on corrupt ledgers, stop
unterminated lines from destroying later valid appends, prevent a later
`scores.json` rewrite from leaking into earlier snapshots, and prevent corrupt
non-empty `published_at` values outside the interval window from silently
producing `observed` editions with fabricated timestamps.

Proof: Precommit diagnosis claim `20261230T0432Z-k27-edition-boundaries-repro`
settled true on disposable PostgreSQL 17 against `ecddc15878` before the fix
(all 5 targeted tests failed; absent `published_at` control passed). Post-fix
uncached `-race` suite (`go test -race -count=1 -v -run
'TestPaperObservation|TestHostPaperObligations|TestFrontImportance'
./internal/platform/`), `go test -count=1 ./cmd/corpusd/...`, `go vet
./internal/platform/... ./cmd/corpusd/...`, `scripts/check-entries --base
ecddc15878`, and `scripts/check-doc-standing --base ecddc15878` all pass
locally. Not proved on CI or live staging (`choir.news`).

Replaced: Silent omission of `edition_cutoff` records on corrupt predecessor
refusal, `200 OK` anomaly responses on `/internal/platform/paper-observations`,
raw `O_APPEND` without tail-newline isolation, `scored_at`-only overlay
freshness checks in `snapshotAt`, and unconditional `created_at` fallback for
invalid non-empty `published_at` in `observePublicationSnapshotTx`.

Undo: Revert the commit (`rollback: revert`); no schema, index, gateway,
capture readiness, embedding usage, or live front ranking paths changed.

### Ledger scope and drift

The daily file previously enumerated configured owners and accepted a
modified slot drift with the original digest. Both failures reproduced
in TestPaperObservationScopeAndDrift. Bind the sorted owner set by
digest and include drift in content checks. Keep recorded_at outside
the digest so identical samples can be finalized at different times.
The scope digest supports comparison and can reveal membership guesses.
The ledger remains internal. Published links and titles follow the
published-piece retention decision in account_purge.go. This does not
provide file rotation or independently authenticated timestamps.

Red host evidence change before first deployment. No new authority or
change to front selection. Revert this commit to undo the wire change.
Do not mix earlier fixture files into a prospective baseline.
