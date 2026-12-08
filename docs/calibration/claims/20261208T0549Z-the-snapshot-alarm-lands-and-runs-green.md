---
id: 20261208T0549Z-the-snapshot-alarm-lands-and-runs-green
recorded: 2026-12-08T05:49Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-09T06:00Z
evidence_source: the lander's log for lane snapshot-alarm (one run of land7.sh); main's CI run and its staging deploy; then on home, systemctl show and the journal of go-choir-snapshot-currency.service, and the platform's GET /internal/platform/snapshots/currency, read by the lead
status: settled
settled: 2026-12-08T08:18Z
outcome: false
evidence: the lander log (land7.sh snapshot-alarm): attempt 1 set the lane aside at the local gates (scripts/test-choir-follow-home.sh case 10, a load flake: the same test passed 3 of 3 on main); attempt 2 landed 040a03373, main run 48012547905 green, Deploy to Staging (Node B) success, staging 040a03373d. On home at 08:18:15Z go-choir-snapshot-currency.service Result=success ExecMainStatus=0 on its one-minute timer, and corpusd /health reads snapshots_overdue 0, snapshots_unrecoverable 0. False only because the claim required no set-aside.
brier: 0.3025
---

The snapshot currency alarm (lane `snapshot-alarm`, rebased on the
self-healing change) lands in one run of the lander, without the lane being
set aside, and deploys green; within ten minutes of the deploy,
go-choir-snapshot-currency.service on home has run and its last run
succeeded, and the currency route names no computer as unrecoverable.

False if the lander sets the lane aside, the deploy is not green, the unit
has not run or its last run failed, or the route names an unrecoverable
computer.
