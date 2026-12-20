# Management task queue holds about 2,750 tasks, oldest 2.6 days (2026-12-20)

Status: open. Mutation class of the record: green (docs). Found while auditing
the Yaegi RLMs ([textures-are-exact-and-yaegi-rlm-audit-2026-12-20](../design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md));
nothing was changed.

## Problem

The paper computer's management task queue does not drain. Intake tasks wait
days while arrivals continue.

## Evidence

Read-only, from the paper VM's console on Node B (the `runtime: management task
queue:` line, logged about once a minute; 109 lines, 02:03 to 07:23 UTC on
2026-12-20):

| time (UTC) | queued | oldest_age_s | running | slots |
| --- | --- | --- | --- | --- |
| 02:03 | 2753 | 217221 | 2 | 4 |
| 03:36 | 2710 | 219112 | 4 | 4 |
| 07:23 | 2761 | 228933 | 2 | 4 |

In the same 5.4 hours 107 tasks closed `done`, about 20 an hour. The management
task run role makes a median 3 model calls a run (gateway journal, 2,580 runs
in 4.3 days). The change log
([changes.md](../changes.md), the task-queue entry) describes the task lane as
as wide as the most task slots (8); the line shows `slots=4`.

## Belief

At about 20 tasks an hour and a standing queue near 2,750 the backlog is about
137 hours deep even if arrivals stopped. Arrivals have not stopped: the depth is
flat. Confidence the queue is throughput-bound and not stuck: medium (tasks do
close, and `running` reaches the slot count). Whether `slots=4` is a
configuration, a provider limit (the gateway shows OpenCode keys parked 1,185
times in the window of 4.3 days) or the store (452 `store_stalled holder`
lines) is unread.

## Remaining error

Not read: why 4 slots and not 8; whether the oldest tasks are for captures a
newer task already covered (the freshness defect in the Kobo goal file points
the same way: old material occludes new); the arrival rate. The run ledger
would answer the first two with an owner key.
