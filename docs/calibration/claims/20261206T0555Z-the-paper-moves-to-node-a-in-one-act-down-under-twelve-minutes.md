---
id: 20261206T0555Z-the-paper-moves-to-node-a-in-one-act-down-under-twelve-minutes
recorded: 2026-12-06T05:55Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-06T12:00Z
evidence_source: the first move of the paper's computer from home to Node A, started on the owner's word (2026-12-06, "yes, do the paper move"), with both hosts on the same commit and no deploy running - the move's receipt on home ends placed on node-a at epoch 2 with equal source and target checksums, its down_millis is under 720000, and the paper's public front page answers 200 after it. False if the first act fails, sticks, is rolled back, or the pause is twelve minutes or more, whatever a second act does.
status: settled
settled: 2026-12-06T06:32Z
outcome: false
evidence: move 2e60b3353c5b copied the image for 1,914 seconds while the paper ran, then stopped at the hold - the paper was busy with one run and the move does not wait or override by itself (home's controller log, 06:30:11 UTC). The paper never paused and stayed placed on home at epoch 1. The first act failed, so the claim is false whatever the second act does. Recorded in docs/problems/a-move-learns-the-computer-is-busy-only-after-the-copy-2026-12-06.md.
brier: 0.360
---
The paper's computer (128 GiB image, about 82 allocated, the largest moved so far; the earlier moves were 32 GiB and down 86 to 88 seconds) moves to Node A in one act, with the image copied while it runs, and is down under twelve minutes.
