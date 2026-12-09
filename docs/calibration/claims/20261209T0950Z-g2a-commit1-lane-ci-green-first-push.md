---
id: 20261209T0950Z-g2a-commit1-lane-ci-green-first-push
recorded: 2026-12-09T09:50Z
who: graph orchestrator
kind: landing
p: 0.70
settle_by: 2026-12-10T23:59Z
evidence_source: the first lane CI run of lane g2a-step1 whose gates actually ran (a run refused in its first minute because the head did not contain origin/main is not counted), read with gh run view <id> --json attempt,conclusion
status: settled
settled: 2026-12-09T10:53Z
outcome: true
evidence: lane CI run 48277853925 completed success at attempt 1 on head 062de8d33, the first and only run of lane g2a-step1, with no fixup; landed as a fast-forward after train6; main run 48282562048 success, Deploy to Staging success, staging serves 062de8d33
brier: 0.09
---
G2a commit 1 (outlet.PublisherKey on the public suffix list, relay_kind on the 253 registry rows, the edge kinds relayed_by and published_by, InsertEdgeIfAbsent, owner-scoped DeleteEdgesFrom, Service.PutEdgeUnchecked; no writer wired) has its lane CI run green the first time its gates run, with no fixup commit. False if any job fails on that run. Prior: three of three lane-CI claims true at p 0.60 to 0.80; this change is larger (18 files, a registry JSON every desk reads) and the whole agentcore suite was not run locally.
