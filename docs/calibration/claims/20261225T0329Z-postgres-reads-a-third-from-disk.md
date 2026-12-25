---
id: 20261225T0329Z-postgres-reads-a-third-from-disk
recorded: 2026-12-25T03:29Z
who: claude
kind: runtime
p: 0.75
settle_by: 2026-12-27T12:00Z
evidence_source: /sys/fs/cgroup/system.slice/postgresql.service io.stat and memory.stat on Node B after the deploy of the commit that adds this file
status: open
---
With MemoryHigh=8G and MemoryMax=12G on Node B primary, the PostgreSQL unit reads at most a third as much from
disk. Baseline: 93.7 TB in the 15.3 days to 2026-12-25 03:20Z on the mirror
(`io.stat` 9:127), a mean of 71 MB a second. Test: the mean of the same counter
over the 24 hours that begin one hour after PostgreSQL restarts on that commit
is at most 24 MB a second, and the unit has no `oom_kill`. The vector worker's
change of the same day also reduces reads, so a true outcome does not divide
the credit between the two.
