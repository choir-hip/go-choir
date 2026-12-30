---
id: 20261230T0045Z-wal-size-drill
recorded: 2026-12-30T00:45Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-31T00:45Z
evidence_source: Local disposable Go test measuring physical WAL bytes, worker reset, data checks and elapsed time
status: open
---

With traffic quiescent after one reader releases, a single independent
cycle will reset a WAL of at least 10 GiB to zero within two minutes on
the Mac, with row and byte totals intact and SQLite quick_check ok.
This says nothing about active production readers or guest performance.
