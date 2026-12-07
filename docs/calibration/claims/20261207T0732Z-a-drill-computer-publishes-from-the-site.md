---
id: 20261207T0732Z-a-drill-computer-publishes-from-the-site
recorded: 2026-12-07T07:32Z
who: lead
kind: deployed-proof
p: 0.4
settle_by: 2026-12-07T12:00Z
evidence_source: the proof run on the drill account's computer with both hosts on 56dad82fe - move receipts, the public route's version time, home's and the site's logs
status: settled
settled: 2026-12-07T08:55Z
outcome: false
evidence: false by its own terms - the first run (proof log, 07:35 to 08:27 UTC, both hosts on 56dad82fe) did not publish a story from the site, because nothing in the product lets the lead cause a publication from the drill computer without the drill account's credential, and its first move home was refused for busy after 21 asks in 20 minutes (the script's step 3 FAILED). What the run did show on deployed code - the computer moved home to site and site to home three more times, each receipt `moved` with the full step list, epoch 11 to 14, no stuck mark, the busy wait and the one busy override both behaving as built; it ended at home, placed and healthy. Publishing from a site, the relayed story route and the release report from a site remain not proved on a deployment.
brier: 0.160
---

On the first run of the deployed proof, the drill account's computer moves
to the site with a receipt that carries the work check's warnings, a story
published from it there is readable on the public route, one relayed story
route and the release report answer 200 from the site, and the computer
moves back to home and answers through the public address.

False if any of those steps fails or cannot be run as the product stands
(for example if there is no way to cause a publication from the drill
computer without a bypass), or a move ends stuck. This path has never run
on a real site: the tests used a real controller and verifier, but local.
