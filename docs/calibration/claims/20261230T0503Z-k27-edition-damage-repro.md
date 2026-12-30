---
id: 20261230T0503Z-k27-edition-damage-repro
recorded: 2026-12-30T05:03Z
who: lead
kind: diagnosis
p: 0.9
settle_by: 2026-12-31T05:03Z
evidence_source: local sequential disposable PostgreSQL GOMAXPROCS=2 go test -p=1 -count=1 against 2de251ec91 reproducing the DeepSeek K27 edition-damage, scheduler, coverage, and UTC-day findings before the fix
status: settled
settled: 2026-12-30T05:05Z
outcome: true
evidence: Local sequential disposable PostgreSQL run (GOMAXPROCS=2 go test -p=1 -count=1) against 2de251ec91 at 2026-12-30T05:05Z passed genuine_empty_and_non_eligible_remain_observed and failed all 16 defect subtests (12 edition-damage cases silently emitted observed or returned raw errors, RunSlot left [] on build failure and blocked edition on backlog write failure, coverage double-counted 11:00Z unavailable inside missing_edition_slots, and single-day read missed misplaced UTC-day record with anomalies=[]).
brier: 0.01
---
On 2de251ec91 before the fix, the new reproducing tests on disposable
PostgreSQL will fail on all targeted defect classes while genuine empty
store cases pass: (1) corrupt and duplicate has_version edges are silently
omitted instead of yielding unavailable; (2) damaged publication metadata,
zero-version published rows, missing/tombstoned versions, and corrupt
version metadata/manifests are silently skipped or return raw errors without
typed unavailable records; (3) RunSlot returns without persisting an
unavailable edition_cutoff on build error and aborts the edition attempt
when backlog recording fails; (4) PaperObservationCoverage double-counts
unavailable edition slots inside missing_edition_slots; and (5) a record
placed in the wrong UTC day file is not flagged as an anomaly on read.
