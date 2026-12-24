---
date: 2026-12-23
title: Research casts scored externally by Texture's committed citations
class: red
---
What: A Research Cast now gets an external outcome from Texture's own
committed revision, beside Research's self-score. `recordResearchOutcome`
still writes the self-score record unchanged as history, and when the Report
was paired to an exact Cast it also marks the Cast open with an append-only
LearningRecord (`stroke: outcome`, desk the document custodian, action
`cast_research`, `ParentID` the gap forecast record, deterministic
`DecisionID` `research-external-pending:<doc>:<cast>`). At Texture's revision
commit (`internal/textureowner/texture_cell_author.go` calls
`agentcore.SettleResearchOutcomeForTextureRevision` after the commit; only
`AuthorAppAgent` revisions, so owner edits are not Texture's use) the host
reads the stored Report packets in Texture's inbox and the committed
revision's actual citations and source entities (`texturewrite.CitedSourceKeys`),
matching by capture id, or by normalized URI with `sources.NormalizeURL` when
the Report source has no capture id. Sources already cited by the parent
revision are excluded. The first committed revision after Texture's read
cursor reaches the Report writes `research-external-unused:<doc>:<cast>`
(cited none) or `research-external-used:<doc>:<cast>` (cited one); a later
revision that newly cites a Report source upgrades unused to used once, and a
Report Texture has not read leaves the Cast pending, never unused. Learning
read/write errors are logged and never fail or alter the revision.
`ResearchGapPosteriorSummary` keeps its fields with changed meanings
documented in its comment: Total/Supported/Wasted count externally settled
Casts (used/unused), Probability is the Beta(2,2) posterior over external
used/unused, ExpectedQualityGain values a used Cast 0.75 (half plus a quarter
for its delivered origin), Brier is against external used/unused, and
TotalNewClaims/TotalNewOrigins remain Research's self-reported totals over
externally settled Casts only. New fields `used`, `unused`, `pending`,
`self_supported_unused` and `self_unsupported_used` show the counts and the
self-versus-external difference. Old self-score-only history is counted in
none of them. The Texture and Research track record now states the external
used/unused/pending counts and the self-supported-but-unused count, with no
gap, claim or source text. Added cost per Texture commit: one in-memory fold
lookup (the existing cache cold-loaded once per runtime); when open or unused
Casts exist for the story, one Texture read-cursor point read, one parent
revision point read, and one indexed point read per stored Report record of
each such Cast, with a learning append only when a state is recorded. No
tape scan runs per commit. No switch and no new model call.

Why: Rule 1 of the learning engine, amended 2026-12-09, encourages
self-scoring but bars it from standing as sole authority and names the
difference between self-score and external score as the key signal
(`docs/learning-engine.md` section 2). `recordResearchOutcome` alone drove
the posterior and track record, measuring whether Research reported
something rather than whether the story used it
(`docs/problems/exact-texture-v2-has-no-live-writer-and-research-scores-itself-2026-12-23.md`
section 2).

Proof: not proved on staging. Local targeted `-race` tests in
`internal/agentcore/research_external_score_test.go`,
`internal/agentcore/research_gap_learning_test.go`,
`internal/texturewrite`, and
`internal/textureowner/research_external_score_test.go` cover cited, unused,
upgrade once, pre-cited source, normalized URI, two Casts in one round,
interim plus final Report counted once, replay, unread Report pending, owner
edit, learning write failure leaving the commit intact, old self-only history
not counted, the difference counts and track record. Live share of used Casts
is left to claim `20261224T0438Z-paper-external-research-use-share`.

Replaced: the self-score-only posterior and track record in
`internal/agentcore/research_gap_learning.go`, which counted Research's own
`research-outcome:*` verdict as the only authority.

Undo: revert the commit. The append-only `research-external-*` learning
records stay on the tape; the reverted code ignores them and returns to the
self-score-only posterior.
