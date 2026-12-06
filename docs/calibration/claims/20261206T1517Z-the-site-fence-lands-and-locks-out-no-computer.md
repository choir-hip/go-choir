---
id: 20261206T1517Z-the-site-fence-lands-and-locks-out-no-computer
recorded: 2026-12-06T15:17Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-07T06:00Z
evidence_source: GitHub Actions and both hosts after the deploy - lane/svc-fence lands at the first attempt with CI on main green and no re-run (gh run list --commit <sha>); staging serves it; on Node B the controller, corpusd, gateway and auth are active with 0 failed units; on Node A the site controller is active and reports the same six computers it held before the landing
status: open
---

The site fence (service contract station S2a) lands at the first attempt, and after the deploy neither host has lost a computer: home starts (its new guard does not refuse), and the site controller on Node A re-adopts all six computers.

It is false if the landing needs a second attempt or a CI re-run, if home's controller refuses to start, or if Node A's controller comes back with fewer than six computers.

Why 0.65 and not higher: two of the last four landings needed a second attempt (a classifier gate once, a flaky proxy test once); the fence's audit read refused=0 on both hosts at the reviewed commit, which is the direct evidence for the second half.
