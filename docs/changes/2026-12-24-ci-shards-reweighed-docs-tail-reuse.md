---
date: 2026-12-24
title: CI is shorter between a push and staging (shard weights, docs-like tail)
class: red
---
What: two things. The race-shard weights are new, in tenths of a second, from run 51519253933, and the whole-package shards are given 220 s for their whole packages instead of 120 s. A push to main also skips the Go test lanes when a finished, successful push run of an ancestor ran every required job and every path changed since is docs-like; and under either reuse rule a failed required job on the pushed commit, on the tested commit or on any commit between them now forces a full run.

Why: CI and deploy queues hold back Paper fixes. The slowest non-runtime shard took 618 s against a mean of 370 s, and run 51493232115, a docs push over a test-only commit, ran the whole Go tree again (160.7 runner minutes).

Proof: the contract tests (`go-shard-discovery-test`, `ci-find-green-pr-run-test`); read-only against the real history, 24dcd35fb, whose own run later failed a shard, is now refused. A simulation of the planners on run 51519253933's own test times puts the slowest runtime shard near 295 s (was 376 s) and the slowest non-runtime shard near 410 s (was 618 s). That is in-sample: on the slower, cold-cache times of run 51510688926 the new non-runtime split is not better than the old. Not proved: any of it on main (claim filed with this entry). A Go test that reads a docs-like file can break unseen until the next code change (listed in [ci-prove-once](../design/ci-prove-once-2026-10-24.md)).

Replaced: weights from 2026-12-12; the rule that an ancestor tested on a lane was never extended over later commits.

Undo: revert the commit for the part concerned; nothing is stored outside the repository.
