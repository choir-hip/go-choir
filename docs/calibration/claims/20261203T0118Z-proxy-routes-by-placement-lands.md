---
id: 20261203T0118Z-proxy-routes-by-placement-lands
recorded: 2026-12-03T01:18Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-03T14:00Z
evidence_source: scripts/land-queue --wait-staging mh-p3-placement-router (exit code, attempts); main's CI run and deploy job; staging health; on Node B the proxy journal after the deploy (placement view reads, any placed_elsewhere or hold lines) and a signed-in page load of a computer
status: open
---

The proxy's routing by placement lands within three attempts, deploys,
staging serves the commit, the proxy's journal shows the placement view
reading with no refusal, hold or placed_elsewhere line for any of the six
home computers in the ten minutes after the deploy, and choir.news answers
200. False if the deploy rolls back, or any home computer's request is
held, refused or answered placement_disagreement.
