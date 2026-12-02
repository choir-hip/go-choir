---
id: 20261202T2256Z-site-module-lands-and-node-b-is-unchanged
recorded: 2026-12-02T22:56Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-03T12:00Z
evidence_source: scripts/land-queue --wait-staging mh-n1-site-module (exit code, attempts); main's CI run and deploy job; on Node B the unit file of go-choir-vmctl before and after the deploy (sha256 of systemctl cat) and the count of running computers
status: open
---

The site module lands within two attempts, deploys, staging serves the
commit, and on Node B the go-choir-vmctl unit text is byte-identical before
and after the deploy apart from store paths of the release itself, with the
same computers running afterwards. False if the deploy rolls back or the
unit's settings differ. Review: seat 1 accepted the second review, seat 2
the third.
