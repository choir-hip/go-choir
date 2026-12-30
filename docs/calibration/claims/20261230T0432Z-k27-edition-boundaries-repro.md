---
id: 20261230T0432Z-k27-edition-boundaries-repro
recorded: 2026-12-30T04:32Z
who: lead
kind: diagnosis
p: 0.9
settle_by: 2026-12-31T04:32Z
evidence_source: local disposable PostgreSQL go test -count=1 on ecddc15878 reproducing all five K27 observation boundary defects before the code fix
status: settled
settled: 2026-12-30T04:35Z
outcome: true
evidence: Local disposable PostgreSQL go test -count=1 against ecddc15878 at 2026-12-30T04:35Z failed all five targeted tests (HTTP window_route returned 200 on corrupt ledger; all 4 corrupt-predecessor/unterminated-append subtests failed; later-mtime overlay returned status=present; non-empty corrupt published_at emitted status=observed using created_at; snapshotAt unit test returned status=present for later ModTime) while the absent published_at control subtest passed.
brier: 0.01
---
On ecddc15878 before the fix, the five new failure-mode tests on real
disposable PostgreSQL will all fail: (1) RunSlot on a corrupt predecessor
ledger will leave no durable unavailable edition_cutoff record; (2) GET
/internal/platform/paper-observations will return HTTP 200 instead of 500
on a ledger with anomalies; (3) RecordPaperObservation after a torn line
without a trailing newline will glue the new record onto the corrupt line
and lose it on read; (4) frontImportanceCache.snapshotAt will attach a
scores file whose ModTime is after observedAt when scored_at is earlier;
and (5) observePublicationSnapshotTx will emit status=observed using
created_at fallback when a top-60 version carries a corrupt non-empty
published_at outside the interval window.
