---
date: 2026-12-27
title: Offline persistent-newsroom replay for Sports, Geography and a distinct front editor
class: yellow
---
What: Add `internal/newsroom`, a deterministic offline K27 replay that joins
the existing world-machine and editorial primitives with no network or provider
calls and no live writes. It drives a sealed Sports/Geography scenario through
`worldmachine.BootstrapNewsroomTree`, `ResolveBeatForSnapshot`,
`OpenOutcomeEvent`/`Attach`, `MatchSource` prediction subscriptions,
`RecordStoryProminenceForecasts`/`SettleDueForecasts`,
`DeskCalibrationSummary`, `Learn` lessons, `Cite` support/prediction/transclusion
citations and `RecordFrontTeachingScore` host-rule scores. It builds a distinct
persistent front trajectory over cross-beat nominations, reconciles overlapping
nominations once, challenges/commissions open single-source omissions, records
lead and omission predictions, and publishes fixed-head/fixed-clock editions
through production `choir.publication`/`choir.publication_version`/
`choir.artifact_manifest`/`choir.wm_event`/`choir.wm_settlement`/
`choir.wm_citation` projection batches, `editorial.Projection`/`Witness`,
`frontoverlay` fresh score-file bytes and `frontrank.RankScored` (via the
witness). Capture routing and wake batching are deterministic: one wake per
affected desk per batch, while duplicate captures, same publisher/URL reposts,
conflicting duplicates, clock ticks and unchanged/redelivered nominations are
explicit no-ops. Equivalent research questions from Sports and Geography
coalesce into one `types.CommitmentRecord` precommitment/report run with
attributed results; a sufficient answer is reused with a recorded reason and
each new investigation records why it is worth its cost. Same-account
corrections/delayed updates revise the same route with citation additions,
removed-citation reasons, supersession and manifest-anchor lineage; distinct
angles/events are recorded siblings with a reason, and watch-guide vs result
and San Francisco vs Los Angeles controls are kept separate despite shared
entities. Per-outcome and total costs count unique research runs once, record
shared research by reference, and leave model tokens, provider spend and live
editorial quality explicitly unknown instead of zero or a synthetic quality
claim. `cmd/choir-newsroom-replay` exposes the offline path and receipt writer.
Why: K27 N1/N2 require persistent beat and front trajectories, prediction
subscriptions, batched material wakes, coalesced attributed research,
revision-vs-sibling lineage, cross-beat nominations and ranked reproducible
editions before any paired holdout or live rollout. Existing primitives were
separate and no service-free replay could exercise them together; see
[docs/problems/persistent-newsroom-beat-and-front-replay-is-not-integrated-2026-12-27.md](../problems/persistent-newsroom-beat-and-front-replay-is-not-integrated-2026-12-27.md).
Proof: Local only, no provider/network call or live data:
`GOTOOLCHAIN=go1.26.10 GOFLAGS=-mod=mod go test ./internal/newsroom -count=1 -v`
passes nine tests: `TestSportsGeographyAndSeparateEventControls`,
`TestPredictionSubscriptionsBatchedWakesAndCoalescedResearch`,
`TestRevisionSiblingCitationLineageAndCorrection`,
`TestDelayedDuplicateEvidenceAndNoOp`,
`TestReplayUsesProductionWorldMachineAndEditorialPrimitives`,
`TestFrontEditorNominationsChallengesAndReproducibleEditions`,
`TestRestartFullReplayAndInterruptedWork`,
`TestConflictingDuplicateCaptureIsRefusedWithoutChange` and
`TestPerOutcomeCostsAndUnknownsHonest`. They prove Sports/Geography routing and
four separate incidents, met/lapsed prediction settlements, coalesced and
reused research, a same-route correction with citation removal/additions and
world-machine citations, a distinct watch-guide sibling and SF storm control,
delayed evidence revising a second geography revision without flipping a
settled lapsed forecast, zero wakes on duplicate/clock/no-op batches, four
front editions with fixed-head witness digests and section emphasis, earlier
witnesses reproduced after later batches, full `editorial.RebuildWithEpoch`
equality at the final head/clock, byte-identical fresh full replays, clean
archive resume equality, an interrupted open research obligation closed as
`interrupted by a restart` without repeat of completed revisions or research,
and honest nil token/spend fields with unknown reasons. The CLI receipt from
`GOTOOLCHAIN=go1.26.10 GOFLAGS=-mod=mod go run ./cmd/choir-newsroom-replay
-scenario internal/newsroom/testdata/sports_geography.json` yields receipt
digest `c7bb3625dca9ecf5c425ac7ef9f131bb406c5f44198c06cbe80fc685dca0b8f8`
(scenario digest `81abff5737400bd1f10ea6f145baf2ad328db7ebf5ce52ce6a008dc5f12edd87`,
projection head 7, four edition witness digests). Local deterministic proof
only. Not proved:
staging deployment, live model-driven desk decisions, paired arm quality or
token savings, on-disk world-machine snapshot streaming, and K27 N1/N2 two-seat
review. Claim `20261227T2200Z-k27-offline-newsroom-replay` remains open.
Replaced: Nothing in production; it is an additive offline replay path reusing
the existing world-machine, frontoverlay/sectionlist, editorial projection and
frontrank components instead of adding a second ranker or model client.
Undo: Revert this commit; delete `internal/newsroom` and
`cmd/choir-newsroom-replay` with the change record, problem record and claim.
Protected surfaces: offline local SQLite editorial projection under the
caller's path and in-memory world-machine store only; no tape/evidence,
canonical Texture writes, route projection, acceptance, provider calls,
checkpoint/restore, auth or privacy changes.
Limitations: the replay policy is deterministic (no model), research answers
come from the sealed scenario fixture, wake/research/edition decisions are
fixture policy rather than a live RLM, the projection path is local SQLite
without PostgreSQL service parity, and the full replay/resume rebuilds the
in-memory world-machine from the sealed input prefix rather than reading a
persistent guest store. These remain integration gaps before N1/N2 or live
paired comparison.
