---
id: 20261224T1153Z-read-only-disk-restart-lane-ci-first-run
recorded: 2026-12-24T11:53Z
who: lead (Claude Opus 5.6)
kind: ci
p: 0.8
settle_by: 2026-12-24T18:00Z
evidence_source: the first GitHub Actions CI run of lane/site-restart-unwritable-disk
status: settled
settled: 2026-12-24T12:15Z
outcome: false
evidence: CI run 51579296071 on 1052adcad was red in one required job, Go Test (race, non-runtime shard 1); the race detector caught this lane's own vmctl test helper replacing http.DefaultTransport while another test's move read it; the product code was not at fault
brier: 0.64
---
The first CI run of the lane that lets the site watch restart a computer with a
read-only disk ends green in every required job, with no rerun. The full
`agentcore`, `vmctl` and `updater` suites have not run on this version; only
focused tests have. A red required job, whatever its cause, is false.
