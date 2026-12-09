---
id: 20261209T0535Z-g1-sequential-drill-one-event-two-origins
recorded: 2026-12-09T05:35Z
who: graph orchestrator
kind: deploy
p: 0.50
settle_by: 2026-12-14T23:59Z
evidence_source: the deployed proof script scripts/proofs/graph-event-identity-deployed.sh run on the drill account after step 2 deploys, its first run
status: open
---
On the two-computer drill after G1 step 2, the sequential case yields one graph event with two origins on the first run of the proof script. Test: the graph read route shows exactly one event for the occurrence with two counted origins and memberships from both computers, on the script's first run on the drill account. False if the first run shows two events, one origin, or fails for any reason.
