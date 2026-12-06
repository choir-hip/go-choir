---
id: 20261206T1921Z-state-shipping-lands-with-no-effect-on-a-host
recorded: 2026-12-06T19:21Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-07T08:00Z
evidence_source: GitHub Actions and both hosts after the deploy - the state shipping commit (cmd/stateship, internal/stateship, nix/choir-state-ship.nix) is pushed to main once, with no full CI run before or after the push failing on a test or gate the change adds or touches; CI on main green; staging serves it; Node B's controller, proxy, gateway and auth active; Node A's site controller active with six taps and six VM processes; no stateship unit exists on either host
status: settled
settled: 2026-12-06T22:50Z
outcome: false
brier: 0.49
evidence: not landed. The lander set the change aside three times at the gates (scripts/check-test-hang-guards.sh, an unbounded channel receive in internal/stateship/fakes_test.go), and the lane's CI run 47690461942 failed four jobs (Landing Gates, Vocabulary Gates, the race shard 7 and Go Vet + Test + Build). Nothing was pushed; both hosts unchanged. The builder had never run the full gates script and I sent it to land without requiring that
---

State shipping lands as code no host imports: the module is not in either host's configuration, so the deploy changes no unit and both hosts look the same afterwards.

It is false if CI fails on a test or gate this change adds or touches (the new package under the race detector, the gates that list its scripts, the classifier test), if the landing is set aside, if either host's controller is not active with its computers after the deploy, or if a stateship unit appears on a host.

Why 0.7: the package's suites pass locally under the race detector and the real tier passed on Node B at the final commit, and no host imports the module; but it is a large new package that CI has never run, it adds scripts that three gates read, and the builder twice met the classifier test on the way.
