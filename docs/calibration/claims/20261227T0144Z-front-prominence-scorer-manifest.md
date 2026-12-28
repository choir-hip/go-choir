---
id: 20261227T0144Z-front-prominence-scorer-manifest
recorded: 2026-12-27T01:44Z
who: implementation sub-agent
kind: landing
p: 0.9
settle_by: 2026-12-30T00:00Z
evidence_source: the next lane CI run of internal/platform and internal/frontimportance on the commit carrying the scorer correction, read from the GitHub Actions job log
status: settled
settled: 2026-12-28T13:58Z
outcome: true
brier: 0.01
evidence: 'Lane CI 52040153318 passed all six cache cases, the three platform scorer checks and the manifest, skip, explicit-zero and absent cases. See docs/evidence/front-sweep-20261228.log.'
---
On that lane CI run: (1) `TestProminenceCacheAcrossRevisions` passes all three
modes and both arms, including `cached/distinct` where revision 2's manifest
0.3 replaces both the same-revision poisoned cache row and the served front
after rescoring; (2) the new scorer tests pass: its front request carries the
manifest-only opt-out so its input shows 0.3 independent of the overlay, a
same-revision classifier skip repairs the cache without any Jev call, explicit
0 is preserved as present through the scores file and overlay, and the existing
absent-value policy tests hold; (3) the public-overlay assertions pass: the
front before rescoring still serves the cached row, and public wire shapes are
unchanged. Not executed locally.
