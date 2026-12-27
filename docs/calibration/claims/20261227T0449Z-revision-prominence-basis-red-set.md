---
id: 20261227T0449Z-revision-prominence-basis-red-set
recorded: 2026-12-27T04:49Z
who: test sub-agent (paper-prominence-revision-basis)
kind: diagnosis
p: 0.75
settle_by: 2026-12-30T00:00Z
evidence_source: a GitHub Actions lane CI run of internal/textureowner on the test commit with runtime unchanged from 5e0ea3e136
status: open
---
On that run the TestRevisionBasis* tests DelayedGETAfterLaterRevision,
SurvivesLaterSettlement, SurvivesLateSource, KeepsHistoricalCalibration,
KeepsExplicitZero, IneligibleDoesNotBorrow, UnavailableDoesNotBorrow,
NoRowDoesNotBorrow, PrivateDoesNotBorrow, ReplayedWriteKeepsFirst and
ColdGETServesRetainedScore fail on their GET assertion (not on a setup
precondition), IsolatedByOwnerAndComputer passes, and the package compiles.
Falsifier: any other split, a precondition failure, or a compile error.
