---
id: 20261203T0021Z-site-module-second-try
recorded: 2026-12-03T00:21Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-03T12:00Z
evidence_source: scripts/land-queue --wait-staging mh-n1-site-module (exit code, attempts); main's CI run and deploy job; on Node B the text of the go-choir-vmctl unit before and after the deploy with store hashes masked, and the count of running computers
status: open
---

With the placement test fixed on main, the site module lands within three
attempts, deploys, staging serves the commit, and on Node B the
go-choir-vmctl unit text with store hashes masked is identical before and
after the deploy. False if the deploy rolls back or the unit differs. Three
attempts because local gates fail at random while builders run them.
