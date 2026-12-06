---
id: 20261206T1641Z-the-service-launch-path-lands-and-changes-nothing-on-a-host
recorded: 2026-12-06T16:41Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-07T08:00Z
evidence_source: GitHub Actions and both hosts after the deploy - the launch path commit (service contract station S3a) is pushed to main once, with at most one full CI run before the push failing for a reason outside the change (the two racing proxy tests recorded on 2026-12-06 count as outside); CI on main green; staging serves it; Node B's controller, corpusd, gateway and auth active; Node A's site controller active with six taps and six VM processes
status: settled
settled: 2026-12-06T19:20Z
outcome: true
brier: 0.16
evidence: pushed once as 949b7c98f, one attempt, no CI run lost; CI run 47689314100 on main green and its Deploy to Staging job succeeded; choir.news serves 949b7c98f; Node B's vmctl, proxy, gateway, auth and corpusd active; Node A followed to 949b7c98f, its controller active, re-adopted all six computers at 19:15 UTC, six taps and six VM processes
---

The service launch path (S3a) lands, and because nothing calls it until a later station, both hosts look the same after the deploy as before: home's services active, the site controller on Node A holding the same six computers.

It is false if CI fails on a test the change touches, if the landing is set aside, or if either host's controller is not active with its computers after the deploy.

Why 0.6: the change is unreachable code plus a check-only path in BootVM, accepted by seat 2 at four reviews, so the host half is likely; but today's landings have lost a CI run to unrelated flaky tests twice in five, and I count a failure of a test this change touches, under the race detector in CI where it has not yet run, as a real possibility.
