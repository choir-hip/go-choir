---
id: 20261207T0414Z-first-train-of-five-lands-in-one-landing
recorded: 2026-12-07T04:14Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-07T08:00Z
evidence_source: the lander's log for lane train-1; main's CI run and the staging deploy; staging's build commit; Node B's home services; Node A's follow; a publication on the public front route dated after the deploy
status: settled
settled: 2026-12-07T05:00Z
outcome: false
evidence: the lander's first attempt was set aside at its local gates 41 minutes in and pushed nothing (lander log, attempt 1). One check of 69 failed, `scripts/test-state-paths-eval.py` S5 - the guest system's derivation differed from main's with only the change's Go files. Cause - the home-guard commit adds a test data file under `cmd/vmctl/testdata/`, the guest's source filter in `flake.nix` takes every non-test file under `cmd/` and `internal/`, and the check counted only `.go` files as Go source. No lane run had run this check; CI does not run it.
brier: 0.303
---

Five reviewed changes, batched into one lane (`train-1`) under the owner's
ruling on batching, land in one landing on the lander's first attempt: the
test PostgreSQL leak fix, the key scope `operator:podcasts` (K1), state
shipping, the service images and the `choirSite.services` option (S4), and
the home guard's tolerance of proven-down service traces (S5b1). Main's CI
is green, staging serves the new commit, Node A follows it and keeps its
five computers, and the paper publishes a story after the deploy's refresh
(read on the public front route, not on health).

False if the lander needs a second attempt, CI or the deploy is red, a
commit has to be dropped from the train, or no story is published within
45 minutes of the paper's refresh. The risk seen so far: each change passed
its own lane run, but they have not run together, and three of them touch
`nix/`.
