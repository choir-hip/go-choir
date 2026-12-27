---
id: 20261227T0449Z-revision-prominence-basis-objective
recorded: 2026-12-27T04:49Z
who: test sub-agent (paper-prominence-revision-basis)
kind: landing
p: 0.7
settle_by: 2027-01-03T00:00Z
evidence_source: a GitHub Actions lane CI run of the change that retains a per-revision prominence basis
status: open
---
A change that retains one owner- and computer-scoped prominence basis per
revision at successful forecast persistence, and serves only that on revision
GET, turns every TestRevisionBasis* test green without editing their
assertions, keeps the existing internal/worldmachine and internal/agentcore
ranking tests green, and leaves TopStoryProminence and the sweep unchanged.
Falsifier: any of those tests must be weakened or fails, or present-day ranking
code changes.
