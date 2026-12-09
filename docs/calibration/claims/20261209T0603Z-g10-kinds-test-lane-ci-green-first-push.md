---
id: 20261209T0603Z-g10-kinds-test-lane-ci-green-first-push
recorded: 2026-12-09T06:03Z
who: graph orchestrator
kind: landing
p: 0.60
settle_by: 2026-12-09T23:59Z
evidence_source: the lane CI run for the head SHA of the first push of lane g10-kinds-test, read with gh run list --commit <sha>
status: settled
settled: 2026-12-09T07:05Z
outcome: true
evidence: lane CI run 48240705408 completed success on head 8e5615e7f, the first push of lane g10-kinds-test, with no re-run and no fixup; main run 48244689980 success
brier: 0.16
---
G10 slice 1 (the test-only package internal/messagekinds that enumerates every message kind) has its lane CI run green on its first push, with no re-run and no fixup commit before it. Test: the run found by head SHA has conclusion success at attempt 1. False if any job fails on that push (a new package may trip a modularity, vocabulary or package-list gate that was not run locally).
