---
id: 20261206T1134Z-the-service-contract-lands-and-its-landing-uses-the-lane-run
recorded: 2026-12-06T11:34Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-06T18:00Z
evidence_source: the landing's full output and GitHub Actions - lane/svc-contract (accepted by seat 2 at its fourth review) lands at the first attempt with CI on main green and no re-run (gh run list --commit <sha>), and the kept gates output of that landing contains the line that says the lane's green run covered the portable checks
status: settled
settled: 2026-12-06T12:39Z
outcome: partial
evidence: landed as fdfb0e78e at the first attempt - CI run 47649241330 on main, attempt 1, success; staging serves it. The lane's run did NOT stand for the gates - the landing ran the gates with --covered-by-lane-run, but the lane's own run 47644525314 concluded failure on one test outside the change (internal/proxy TestTakePublishNamesPublisherFromCredentialOnly, race shard 7), so the landing fell back to its own verify run 47646779453, which passed.
---
The service VM contract package lands at the first try, and its landing is one where the lane's green GitHub run stands for the portable landing gates, shown by the landing's own output.
