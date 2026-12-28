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

### Staging observation

[Deployment 52316257874](https://github.com/choir-hip/go-choir/actions/runs/52316257874)
put af569b8d209b on both staging and Paper. One health sample during guest
replacement could not identify the guest or its process memory. On Dec 28
at 14:51 UTC the next two checks returned ready with zero current-boot OOM
kills. The live producer returned explicit `in_flight: false` before its
first scheduled tick. Its zero sequence counters at that point do not
establish absence of a snapshot. No capture or restart was forced.

At 14:55 UTC the host inventory still showed the 14:03 snapshot at
sequence 19226563 with 22,653 chunks and 11,362 tail events. The guest
still had no evaluation timestamp. The timer starts three minutes after
producer startup and can skip a tick during boot or maintenance. The
sample alone does not distinguish these cases. By boot minute five the
health check counted 18 intake polls and routing progress.

At 14:59:15 UTC the post-sweep health check passed on af569b8d209b
at boot minute eight with 138 progress lines, 28 intake polls, 2.67 GiB
RSS, zero current-boot OOM kills and zero open alerts.

The first observed producer evaluation at 14:56:43 UTC matched the host
snapshot at sequence 19226563 with 11,500 tail events. At 15:06:43 UTC
the same snapshot had 13,048 tail events. The producer reported no capture
in flight, no consecutive refusals and no capture due. At the assumed
113 events per second the estimate rose from 101.77 to 115.47 seconds
against a 240-second bound. These are estimates. No restore was timed.
