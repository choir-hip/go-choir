---
id: 20261209T0535Z-g1-step1-lane-ci-green-first-push
recorded: 2026-12-09T05:35Z
who: graph orchestrator
kind: landing
p: 0.40
settle_by: 2026-12-11T23:59Z
evidence_source: the lane CI run for G1 step 1's head SHA, read with gh run list --commit <sha>
status: open
---
G1 step 1 (host and every reader, no writer) has its lane CI run green on its first push, with no re-run and no fixup commit before it. Test: gh run list --commit <head sha of the first push of the step 1 lane> conclusion success at attempt 1. False if any job fails on that push.
