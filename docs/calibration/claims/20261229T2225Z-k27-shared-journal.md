---
id: 20261229T2225Z-k27-shared-journal
recorded: 2026-12-29T22:25Z
who: lead
kind: diagnosis
p: 0.85
settle_by: 2026-12-30T12:00Z
evidence_source: TestSharedJournal and TestOmittedWriterPrefix exit and row counts on 3372dbbe33
status: settled
settled: 2026-12-29T22:26Z
outcome: true
evidence: TestSharedJournal refused six valid rows and TestOmittedWriterPrefix accepted sequences 7 through 9 on 3372dbbe33
brier: 0.0225
---
The offline exporter will refuse the complete interleaving and accept a
three-row writer tail that begins at sequence seven.
