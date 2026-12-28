---
date: 2026-12-28
title: Distinguish a running snapshot from its last result
class: orange
---
What: Report in_flight in snapshot_producer on the existing runtime
observability route. Use the planned restart guard's atomic value through
the capture and cost record. No restart or persistence behavior changes.
Why: A previous backoff remains visible during a new capture.
Proof: The held Take test failed with the field missing before the change.
The uncached TestProducer selection passed with true during Take and
explicit false after completion. No live proof or progress guarantee.
Replaced: Inferring activity from timestamps and the last outcome.
Undo: Revert the status field and its test.
