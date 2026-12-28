---
date: 2026-12-28
title: Avoid a false controller rollback on an early closure match
class: orange
---
What: Check each controller binary against every path returned by the
system closure query. Keep exact whole-line matching and pipefail.
Why: An early grep exit could break the writer's pipe, treating a verified
binary as missing during a switch or recovery.
Proof: The old code returned 1 instead of 0 in case 9a with 20,000 paths
after the matching binary. The full test-choir-follow-home.sh suite then
passed, including case 19 for a missing binary. No live switch was attempted.
Replaced: Quiet grep that could close the pipe on the first match.
Undo: Revert this commit.
