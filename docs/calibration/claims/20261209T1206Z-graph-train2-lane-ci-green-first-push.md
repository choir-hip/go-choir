---
id: 20261209T1206Z-graph-train2-lane-ci-green-first-push
recorded: 2026-12-09T12:06Z
who: graph orchestrator
kind: landing
p: 0.60
settle_by: 2026-12-10T23:59Z
evidence_source: the first lane CI run of lane graph-train2 whose gates actually ran (a run refused in its first minute because the head did not contain origin/main is not counted), read with gh run view <id> --json attempt,conclusion
status: open
---
The second graph train (the attribution writer of G2a commit 2 with the fix forward of the key function, the host side of graph event identity of G1 step 1b, the fix forward of the G10 self-settlement stamp, and the owner's acceptance wording in the goal file) has its lane CI run green the first time its gates run, with no fixup commit. False if any job fails on that run. Prior: four of four lane-CI claims true at p 0.60 to 0.80. Lower here: this is the largest train of the four (45 files across outlet, sourcegraph, objectgraph, platform, agentcore and types), it adds two tests with a wall-clock ceiling, and the whole agentcore suite was not run locally.
