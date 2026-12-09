---
date: 2026-12-09
title: race shard 6 no longer runs vmctl, capsule and snapshot whole
class: yellow
---
What: `internal/vmctl`, `internal/capsule` and `internal/snapshot` join the split packages of `scripts/go-test-non-runtime-shards` (`scripts/go-test-split-packages`), so their tests are dealt by name over all eight non-runtime shards, with weights for their slow tests in `scripts/go-test-split-weights`. No test is dropped: the shard discovery test checks that each split test runs on exactly one shard.
Why: in run 48217286632 (lane/train2) "Go Test (race, non-runtime shard 6)" ran 962 s while shards 0-5 and 7 ran 400-550 s, and it ended the run at +1771 s of 1840 s. Its whole-package share took 779 s (110 packages, summed package time 1825 s: vmctl 418 s, capsule 331 s, snapshot 196 s, podcastworker 180 s, deskprotocol/extract 128 s) against 208 s on shard 7 (summed 782 s). Whole packages are dealt by list index parity, which put those heavy packages together on shard 6. The same shard was the last to finish in run 48230376711 (ended 05:04, others 04:48-04:55). The job also waited about 12 minutes for a runner in that run, which this does not change.
Proof: not proved on CI. The shard discovery test and the planner's selftests pass locally; the saving is an estimate (shard 6 from about 960 s toward 500 s) until a lane run shows it.
Replaced: index-parity dealing of those three packages to the whole-package shards.
Undo: revert the commit.
