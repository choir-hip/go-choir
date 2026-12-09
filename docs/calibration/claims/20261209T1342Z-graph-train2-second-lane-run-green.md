---
id: 20261209T1342Z-graph-train2-second-lane-run-green
recorded: 2026-12-09T13:42Z
who: graph orchestrator
kind: landing
p: 0.80
settle_by: 2026-12-10T23:59Z
evidence_source: the lane CI run of lane graph-train2 on the head pushed after this claim, the first whose gates actually ran, read with gh run view <id> --json attempt,conclusion
status: open
---
The second push of graph train 2 (the first train plus five fix commits: the rollback statements beside the corpus database code, internal/eventid in the guest content paths, and the retention tests made to do what the design says) has its lane CI run green at attempt 1 with no further fixup. False if any job fails on that run. Prior: four of five lane-CI claims true; the one false was this train's first push, on two gates not run locally. Since then scripts/gates --ci passed locally on the head before the last test-and-prose commit, and the floor-path checks, the epoch check, the build and the whole suites of store, sourcegraph, outlet, eventid, objectgraph, types and platform passed on the last head before the rebase onto 77a760030. Not run locally: the nix gates, the agentcore shards, and anything on the rebased tree beyond the cheap set.
