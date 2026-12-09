---
id: 20261209T1428Z-graph-train2-third-lane-run-green
recorded: 2026-12-09T14:28Z
who: graph orchestrator
kind: landing
p: 0.75
settle_by: 2026-12-10T23:59Z
evidence_source: the lane CI run of lane graph-train2 on the head pushed after this claim, the first whose gates actually ran, read with gh run view <id> --json attempt,conclusion
status: settled
settled: 2026-12-09T14:47Z
outcome: true
evidence: lane CI run 48324446411 on head 7a04185c2 completed success at attempt 1 with the Landing Gates job success; the train landed on main as 7a04185c2 at about 14:47Z
brier: 0.0625
---
The third push of graph train 2 (the second push plus the vendor hash moved in flake.nix and nix/choir-site-seam.nix) has its lane CI run green at attempt 1. False if any job fails on that run. Prior: four of six lane-CI claims true, and both false ones are this train's, each on a gate not run locally (stated at 0.60 and 0.80: I was overconfident on this train twice). Evidence for: 28 of 30 selected jobs were green on the previous head and the two red ones were one cause; the new hash is the one Nix computed in that run and it was reproduced locally for both filtered sources; nix eval of the site relay, the Node B system and the aarch64 guest release succeeded. Against: no Linux builder was reachable, so no derivation was built locally, and the deploy's prebuild job does not run on a lane.
