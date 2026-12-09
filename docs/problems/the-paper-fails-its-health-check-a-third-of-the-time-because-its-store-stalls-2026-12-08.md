# The paper fails home's health check about a third of the time, because its store stalls (2026-12-08)

Standing: governing | kind: happened | settled-by: the paper answers home's health probe with 200 on every tick for a day, or a record says why the stall is accepted and what it costs

## Problem

The computer that failed its health check from 2026-12-01 on is the
paper: the only computer placed on Node B, an interactive primary owned
by the paper's account. Home's vmctl logs it as unhealthy about 80 to
100 times an hour, which is roughly a third of its 15-second ticks.
The paper is publishing normally. A first version of this record did
not name the paper.

## Evidence (read-only, 2026-12-08 22:55Z to 23:05Z)

- Publishing: the graph database holds the paper's objects. The newest
  `choir.web_capture` is from 22:58:44Z, the newest `choir.entity_review`
  from 22:46Z, and the newest `choir.entity` from 22:40Z. Over the last
  48 hours it wrote 150 to 460 objects an hour (one hour, 2026-12-07
  03Z, had 24). There is no gap.
- Health: 45 calls to the guest's `/health` from home, two seconds apart.
  44 answered `"status":"ready"` with 200, in 0.05 to 6.2 s. One
  answered 503 `"status":"store_stalled"` in 1.03 s, with
  `"unanswered":["desk_pending_mutations","selfdev_active_operations","live_capsules","effective_release"],"budget_ms":1000`.
  So the guest's health handler answers 503 whenever four store reads
  do not answer within 1 s, and home's probe (`internal/vmmanager/manager.go`
  `probeGuestHealthDetailed`) counts any status other than 200 as a
  failure.
- Memory: the ceiling line `ceiling_mib=1024 ... used_mib=5714..7152
  outcome=returned reclaimed_mib≈3600` appears about 1,000 times a day
  since 2026-12-02. `used_mib` is the guest's own MemTotal minus MemFree.
  1024 is a target for returning clean page cache, not a limit. The
  guest is 8 GiB; the VMM's resident size is 8.37 GB, under its cgroup's
  `memory.high` of guest size plus 1 GiB, with no swap. Each pass also
  runs `compact_memory` inside the guest.
- Effects: the probe only sets a flag and logs. Past a 45-second grace,
  a resolve routes the paper as unready, and a lookup can mark it
  degraded and record a `guest_unhealthy` crash. The last such crash was
  on 2026-11-20. The ring walk holds the paper's ring until it is seen
  healthy. Deploys still refresh it: there were refreshes at 06:40Z and
  07:50Z today, with retry-sweep attempts from 04:34Z to 04:43Z.

## Update 2026-12-09 (read-only, measured on home)

Verdict: watch.

- Probes are `GET /health` with a 3 s timeout every 15 s
  (`internal/vmmanager/manager.go:532-533`, 1882).
- Failures per half hour: 58 at 05:00-05:30Z on 12-08; 67 at 04:00-04:30Z
  and 82 at 05:00-05:28Z on 12-09.
- The refresh at 05:28:12Z lowered settled RSS from 7409 to 5097 MiB and
  gave 3.5 minutes without failures. They resumed at 05:31:48Z at about
  1.7 a minute.
- One `guest_unhealthy` crash was counted at 05:16:45Z. Three in 30
  minutes holds the computer (`internal/vmctl/crash_loop.go:30-31`),
  which is the real risk.
- The log line does not say why a probe failed (timeout, refused or
  non-200). That is a gap of its own.
- The paper still serves: liveness ok at 05:37Z, 169 inference calls in
  30 minutes.

## Belief

The paper's store answers four small reads slower than 1 s some of the
time. The likely causes are its size and its load (about 400 model
calls every 30 minutes). Home reads the guest's 503 as "unhealthy".
Whether the store stalls coincide with the reclaim pass and its memory
compaction once a minute is a hypothesis.

## Remaining error

- Whether a stall and a reclaim pass coincide has not been measured
  against timestamps.
- Whether an unready resolve has ever refused a reader or the publisher
  has not been checked.
- The store's size and its slowest queries on these four reads have not
  been read inside the guest.
