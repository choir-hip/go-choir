---
id: 20261206T1006Z-the-digest-exclusion-lane-lands-green-and-refreshes-no-computer
recorded: 2026-12-06T10:06Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-06T16:00Z
evidence_source: GitHub Actions and the deploy's own log - the CI run on the commit pushed to main for lane/svc-digest is green with no re-run (gh run list --commit <sha>), staging serves that commit, and the deploy-impact job's outputs for that run say deploy_active_vm_refresh is false (the change touches only scripts, tests and docs, and no file a guest reads)
status: open
---
The lane that takes host-only nix files out of the guest content digest lands at the first try, deploys, and its own deploy refreshes no computer.
