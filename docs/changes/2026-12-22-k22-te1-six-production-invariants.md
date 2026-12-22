---
date: 2026-12-22
title: K22 TE1, six executable production invariants and their counterexample check
class: yellow
---
What: test harnesses (`TestTE1_*`) in `internal/{actor,store,agentcore,worldmachine,platform}`,
their helpers in `internal/te1` (statement recorder, plan scan check, held
writer, invariant verdict), and `scripts/verify-te1-counterexamples`. No
production code changed.

Why: six December 2026 production escapes passed a large test suite, because
each test checked one component on a small fixture. The mapping of invariant to
escape is in
[the design](../design/test-efficacy-and-speed-redesign-2026-12-22.md).

Proof: on a base of `0253e6a3d`, all `TestTE1_*` tests under `-race` pass with
0 skips, and `scripts/verify-te1-counterexamples` proves nine cases, each FAIL on
the broken tree and PASS on the fixed one (local runs on the Mac; CI not run).
All the fixes the cases name are on `origin/main`, including `0253e6a3d`
(prominence labels and the beat promoter) and `e5b97601c` (`runningMu`), so
every invariant is enforced; no known-open list remains.

Replaced: nothing; no test was deleted.

Undo: revert the commit.
