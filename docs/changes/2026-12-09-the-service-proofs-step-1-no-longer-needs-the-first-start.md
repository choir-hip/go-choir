---
date: 2026-12-09
title: step 1 of the service VM and worker proofs takes a service past its first start
class: yellow
---
What: step 1 of `scripts/proofs/service-vm.sh` and `scripts/proofs/service-worker.sh` required BootEpoch 1, the first start after the declaring deploy, so a later run could never pass it, never wrote the baseline step 2 loads, and steps 2 and 6 never ran. BootEpoch 1 is now required only with `--first-deploy` (or `PROOF_FIRST_DEPLOY=1`); otherwise step 1 requires healthy, the declared image, ObeyedEpoch equal to the placement epoch and BootEpoch >= 1. The baseline is written either way, and the step prints which mode ran. Selftest cases: epoch 6 passes without the flag and step 2 loads the baseline, epoch 6 fails with it, epoch 1 passes with it, in both scripts.
Why: the probe was first started on 12-08 and later deploys took it to epoch 6.
Proof: not proved on a deployed host. Local: both `--selftest` runs.
Replaced: the unconditional `boot_epoch == 1` in step 1.
Undo: revert the commit.
