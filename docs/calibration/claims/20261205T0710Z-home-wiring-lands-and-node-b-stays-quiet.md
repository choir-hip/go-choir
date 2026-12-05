---
id: 20261205T0710Z-home-wiring-lands-and-node-b-stays-quiet
recorded: 2026-12-05T07:10Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-05T12:00Z
evidence_source: the landing queue's result and the main CI run and deploy job for the home wiring; on Node B afterwards no failed unit, home's instruction key present with its public half, vmctl logging its tunnel line, GET /internal/vmctl/sites answering, every running computer appending and the paper's health 200
status: settled
settled: 2026-12-05T07:52Z
outcome: false
evidence: it took a third attempt. The first attempt failed the gates on a doc header the lead had pushed to main an hour earlier (an unknown standing word); the lead stopped the second, which would have failed the same way, fixed the header inside the lane, and the third landed as d255b9612. The observable half held: main run green with the deploy job success on its first try at 80 GiB free, staging serves d255b9612, and on Node B no failed unit, home's instruction key and its public half present, vmctl logging its tunnel network, the sites route answering with home's row only, zero stuck moves, and the three running computers (the paper among them) appending within two minutes of the deploy.
brier: 0.3025
---

The home wiring (instruction key, site enrolment, the site's controller over
the tunnel only) lands within two attempts and its deploy passes the disk
preflight and completes on the first try, and nothing observable changes for
the computers on Node B. False if it needs a third attempt, if the deploy is
refused or fails, or if any computer cannot boot or append because of it.
