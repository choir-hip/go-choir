---
id: 20261209T2227Z-st4-claims-count-unchanged-on-drill
recorded: 2026-12-09T22:27Z
who: object-graph-orchestrator
kind: landing
p: 0.9
settle_by: 2026-12-11T00:00Z
evidence_source: the drill computer's claims list count, read before the deploy that carries this commit and again after it
status: open
---
The claim reads now leave out precommits that carry a forecast kind, and no producer writes one yet. So the drill computer's claims list returns the same count before and after the deploy that carries this commit. Test: read the drill computer's claims list count before the deploy and again within an hour after it, with no new claim written in between (or the difference equal to the claims written in between).
