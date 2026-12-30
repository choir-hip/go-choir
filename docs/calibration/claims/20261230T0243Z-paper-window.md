---
id: 20261230T0243Z-paper-window
recorded: 2026-12-30T02:43Z
who: agent
kind: experiment
p: 0.58
settle_by: 2027-01-01T02:43Z
evidence_source: Paper guest observability WAL counters and live Paper health after rollout
status: open
---

During the first hour following the minute-seven sweep of a Paper guest
carrying 0524880667 or its code-equivalent rebase, there will be at least one
observed gap reset and a passing health check with a story published since
the refresh. A small WAL after a reboot or an ordinary writer reset alone
does not count as a worker reset. If the build is not deployed or samples
are unavailable, record the missing evidence. A single reset does not
prove long-run storage stability.
