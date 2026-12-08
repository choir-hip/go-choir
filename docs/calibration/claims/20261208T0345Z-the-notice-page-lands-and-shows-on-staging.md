---
id: 20261208T0345Z-the-notice-page-lands-and-shows-on-staging
recorded: 2026-12-08T03:45Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-08T12:00Z
evidence_source: the lander's log (within two attempts); main's CI run for the landed commit; the staging deploy; a document request to staging for the drill account while its computer is stopped, which must return the public page with the notice and not a JSON body
status: open
---

The change that gives a signed-in person the public page with a notice when
their computer cannot be reached (lane `unavailable-page`, head `85c986fa2`)
lands within two attempts, deploys, and on staging a page load for the drill
account with its computer stopped returns HTML carrying the notice.

False if it needs a third attempt, the deploy fails, or the deployed page
load still returns the JSON error body.
