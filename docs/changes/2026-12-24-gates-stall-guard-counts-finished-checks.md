---
date: 2026-12-24
title: the gates' stall guard counts finished checks as progress
class: yellow
---
What: `scripts/gates` ends a run as stalled only when no check has started or
finished for `GATES_STALL` seconds.

Why: it watched only the number of running checks. While each finished check is
at once replaced by the next, that number does not move, so a slow but working
run was ended after 30 minutes. The landing of wave 2 was, on 2026-12-24
([record](../problems/the-nix-evaluation-checks-stall-the-gates-under-disk-load-2026-12-07.md)).

Proof: `scripts/selftest-gates-runner` F24 fails on the old guard and passes on
the new one; the hung, stopped and serial cases (F17, F21, F22, F23) still end
the run. Not proved on a loaded landing.

Replaced: the guard on the running count alone.

Undo: `git revert`.
