---
id: 20261206T1404Z-placements-get-their-kind-column-on-the-live-database
recorded: 2026-12-06T14:04Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-06T23:00Z
evidence_source: GitHub Actions and Node B after the deploy - lane/svc-placements lands at the first attempt with CI on main green and no re-run (gh run list --commit <sha>); staging serves it; on Node B the controller is active with no failed unit, and a read-only query of the control database shows placements has the kind column, all 6 rows kind=computer, and the constraint placements_kind_form present; Node A's controller is active and its six computers run
status: settled
settled: 2026-12-06T15:00Z
outcome: true
brier: 0.09
evidence: landing 74a9f256c pushed once; CI run 47663242146 green; Deploy to Staging success and staging serves 74a9f256c; read-only query on the home database after the deploy returned rows 6, kind computer 6, the kind-form constraint 1, the service state table 1; home services active with 0 failed units and the site controller active with 6 computers
---
The first schema change of the service VM work (station S1, accepted by seat 2 at reviews 2 and 3) lands at the first try and migrates the live table at the first start without refusing or hanging - the precheck matched 0 of 6 rows when run read-only beforehand.
