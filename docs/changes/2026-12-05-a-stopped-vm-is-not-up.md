---
date: 2026-12-05
title: a VM the manager holds as stopped is no longer taken for running
class: red
---
What: the host side of a move (`HostController.liveState`) no longer calls a VM up because the manager's table holds it. An entry the manager marks `stopped` or `hibernated` falls through to the process table, which alone proves down; every other state still counts as up.
Why: the first real move stopped at `failed@hold`: the mover stopped the VM, the manager kept it in its table as stopped, and the proof of down refused. No running computer could be moved. Record: docs/problems/no-running-computer-could-be-held-for-a-move-2026-12-05.md.
Proof: the test fake now keeps a stopped VM as the real manager does; ten mover tests failed on the old code and pass on the new, with one new test of the rule. Not proved on staging until the drill move completes.
Replaced: "tracked means up", and a fake that forgot a VM on stop.
Undo: revert this commit; moves of running computers refuse at the hold again.
