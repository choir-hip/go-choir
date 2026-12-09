---
id: 20261209T0705Z-g1-step1a-lane-ci-green-first-push
recorded: 2026-12-09T07:05Z
who: graph orchestrator
kind: landing
p: 0.80
settle_by: 2026-12-09T23:59Z
evidence_source: the lane CI run for the head SHA of the first push of lane g1-step1a, read with gh run list --commit <sha>
status: settled
settled: 2026-12-09T08:10Z
outcome: true
evidence: lane CI run 48253470150 completed success at attempt 1 on head ba025fde9, the first push of lane g1-step1a, with no re-run and no fixup; main run 48256447865 success
brier: 0.04
---
G1 step 1a (one test file in internal/sourcegraph that pins "only New captures are Captured", with the G1 design and its claim files) has its lane CI run green on its first push, with no re-run and no fixup commit before it. Test: the run found by head SHA has conclusion success at attempt 1. False if any job fails on that push.
