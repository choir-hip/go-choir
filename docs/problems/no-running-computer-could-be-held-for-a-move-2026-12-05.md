# No running computer could be held for a move (2026-12-05)

Standing: governing | kind: happened | settled-by: the drill computer's move reaching `moved` on staging after the fix is deployed

## Problem

The first real cold move, the drill account's computer from Node B to the
newly enrolled site, stopped at its second step: `failed@hold`, "the VM cannot
be proven down on this host (it may still be running)". The mover had just
stopped the VM itself. Nothing was copied; the image was not put aside.

## Evidence

- Home's controller log, 07:54:31 to 07:54:32 UTC: the stop of the VM through
  the registry, "stopped VM", then `COLD-MOVE-STUCK ... step=hold`.
- `internal/vmctl/host_ops.go`: `liveState` called a VM up whenever the
  manager's table held it. `vmmanager.Manager.StopVM` kills the process and
  keeps the instance in the table with state `stopped`. So after its own stop
  the hold read "tracked, therefore up" and refused.
- The tests' fake host deleted a VM on stop. With the fake made to keep it as
  the real manager does, ten tests of the mover fail on the old code.
- After the stop: no VM process for the computer on Node B, `data.img` in
  place, the placement row `placed` on Node B at epoch 1 with `failed@hold`,
  stuck count 1.

## Belief

Every hold of a computer that is running at the time of the move failed this
way, on home and on a site alike; only a computer already hibernated before
the request, or one stopped before the controller last restarted, could have
passed. The refusal is the safe direction: nothing ran twice, nothing was lost.

## Remaining error

- The fix reads the manager's `stopped` and `hibernated` states as "not
  tracked" and lets the process table decide; any other state still counts as
  up. Not yet proved on a real host.
- The drill computer stays stopped and marked stuck until the fix is deployed
  and the move is resumed. The stuck alert fires meanwhile, correctly.
- Other fakes in this package may flatter the real manager in the same way;
  only this one was compared.
