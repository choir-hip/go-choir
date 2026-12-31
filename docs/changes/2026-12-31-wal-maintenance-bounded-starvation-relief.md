---
date: 2026-12-31
title: Bounded WAL reset after repeated starvation
class: orange
---
Standing: built | kind: happened | settled-by: local WM1c and WM3b regressions in internal/store/wal_maintenance_test.go, live Paper proof pending

What: After three consecutive starved cycles, the independent maintenance
connection may try one extra TRUNCATE with a 1,000 ms SQLite busy timeout.
The WAL must still be at least 512 MiB and the latest successful, nonbusy
PASSIVE must show a positive log with at most 16,384 frames outstanding.
The worker restores the zero timeout afterward. The escalated_resets counter
counts attempts. Check escalated_reset together with reset_succeeded on
the last cycle to identify a successful escalation.

Why: Paper reported 127 runs, 126 incomplete backfills, one busy skip and
zero resets. The WAL reached 3.51 GiB with 9,870 frames left to copy.
Overlapping short reads can keep a nearly backfilled WAL above the usual
256-frame threshold or prevent an immediate reset. A small tail alone
cannot rule out a pinned reader, so SQLite still needs a bounded wait.

Proof: WM1c exercises eight overlapping readers and continuous commits.
WM3b holds an old snapshot beyond the frame threshold. Live recovery during
K23 retirement remains unproved under claim
20261231T0612Z-wal-maintenance-bounded-starvation-relief.

Replaced: Previously every failed ordinary cycle stopped until the next
maintenance opportunity. Ordinary PASSIVE rounds and immediate retries remain.

Undo: Revert this change to return to zero-wait resets only.
