---
id: 20261228T0004Z-paper-vector-readiness
recorded: 2026-12-28T00:04Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-28T01:00Z
evidence_source: retained live Paper console event_flush counters
status: settled
settled: 2026-12-28T00:04Z
outcome: false
evidence: '41 event_flush summaries all ok, 54 missing_unembedded of 192 queued (28.125 percent), below half. See the Linux triplicate problem record.'
brier: 0.5625
---
For all complete event flush summaries with vector_state=ok during 23:00 through 23:59 UTC on December 27, the sum of missing_unembedded exceeds half of summed queued captures, with at least 100 queued. This window excludes the known Linux opening bursts.
