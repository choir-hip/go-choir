---
date: 2026-12-27
title: Editorial score-file overlay, production section parity and indexed dependency scope
class: orange
---
What: `internal/frontoverlay` now owns the scores-file schema parser and
section resolver shared by `internal/platform` (live front read path) and
`internal/editorial` (replay), so there is one classifier and one threshold
policy. `editorial.ScoreOverlay` is an immutable snapshot (exact bytes,
SHA-256 identity, mtime, source); `WitnessOptions` accepts it with an optional
`Section` filter. The witness applies the same overrides as production
(prominence, promo, primary section, all sections, fallback), records
`score_file_status` (`missing|stale|invalid|applied`), SHA-256, mtime,
source and invalid-file error, and per-story `prominence_source`
(`manifest|score_file|absent`) and score basis including the immutable score
file identity and status. Missing, stale (>24h at the explicit witness clock),
corrupt and wrong-version overlays are ignored as a whole exactly as
production ignores them; an overlay row without `prominence` preserves the
manifest score, an explicit zero overrides it, and a section filter validates
like `ListFrontStoriesInSection` (legacy four sections always valid; new-list
sections only with a fresh valid list). Non-members are listed as explicit
`section_not_member` exclusions. The editorial projection schema is v3: world
events map to documents (`editorial_event_docs`) and settlements/citations
map to event references (`editorial_wm_refs`); a world forecast, settlement or
citation now materializes only the publications whose document owns the
changed object, and settlement/citation reads join those indexes instead of
scanning every world object per publication. Unrelated edge kinds no longer
mark every publication for recomputation. `platform.Service` has an unexported
`frontClock` seam (default `time.Now`, unchanged in production) so tests can
compare real `ListFrontStoriesInSection` pages with replay at one explicit
clock and sealed score file. Tests and evidence are in
`docs/evidence/editorial-overlay-and-front-policy-2026-12-27.md`.
Why: The prior editorial replay replayed manifests but not the scores-file
overlay or section list, could not compare section scoring/pagination or
stale/missing/explicit-zero overlays with the real production path, and every
single world-machine event recomputed every publication (with per-publication
full scans of settlement/citation objects). K27 requires fixed-head/clock
parity, explicit score basis, immutable overlay identity and bounded
incremental work; the sports-routing and same-event duplicate policies needed
an explicit disposable-fixture trace to distinguish policy from bugs.
Proof: Local only under `GOTOOLCHAIN=go1.26.10 GOFLAGS=-mod=mod`:
`go test ./internal/frontoverlay ./internal/editorial ./internal/platform`
passes. `TestEditorialReplayMatchesProductionSectionOverlayPaginationAndIdentity`
uses a disposable production-schema PostgreSQL fixture mutated through real
`PublishTexture`/`MergeDuplicatePublication`, a sealed 0444 scores file
whose SHA-256 is unchanged across all reads, and real
`ListFrontStoriesInSection` calls for unfiltered and six section filters
(limit 2, batch size 2 forced across batches), comparing ordered ranks,
scores, lead/eligibility, routes, revision identity, depth, prominence
presence/value, source, promo/sections/fallback and active section list with
editorial incremental/full/rebuilt/migrated witnesses at the same head and
clock; stale and missing overlays are compared on both paths including
legacy `world` empty and new-list `sports` invalid-section behavior.
`TestWorldEventRecomputesOnlyDependentPublicationsWithFullParity` asserts exact
materialization call sets: forecast/settlement for a shared document
materialize only its two publications, a citation materializes its two
documents' publications, unrelated edges/objects materialize none, a
settlement arriving before its forecast materializes none until the forecast
arrives (then includes the settlement), and incremental/FullWitness/Rebuild/
MigrateRebuildDerived witnesses agree. `TestFrontSportsRoutingMultiMembershipFallbackAndLegacyPolicy`
and `TestFrontSameEventDuplicateEligibilityPolicy` trace sports multi-section
membership, primary selection, fallback, legacy section behavior and
same-event duplicate eligibility on disposable fixtures. Existing editorial
and platform front/overlay tests continue to pass. Not deployed, not wired to
production boot/beats/front, no live/private data read, no production ranking
policy change.
Replaced: Duplicate scores-file parsing/section resolution inside
`internal/platform/publication_front_importance.go`; editorial's inability to
replay scores/sections; all-publication recompute and global
settlement/citation scans on world events in `internal/editorial`.
Undo: Revert this commit; it is additive/local to the storage-redesign working
branch. Protected surfaces: read-only local archive/projection fixtures,
sealed local score files and disposable production-schema test stores; no
canonical writes, tape mutation, route projection, acceptance, provider calls,
checkpoint/restore, auth or privacy changes. Limitations: editorial projection
is still not wired into production boot/reads; schema v3 requires rebuilding
old v2 projections from the event log (refused, not partially read); the
production service still reads its live scores file while tests use sealed
files and the clock seam, so live filesystem race/freshness behavior is not
newly proved; isolated migration is only on sealed SQLite fixtures, not the
Paper store or a PostgreSQL copy; production `ListFrontStoriesInSection`
pagination is updated-at keyset order and the client ranks a page, whereas the
witness ranks all candidates in the filtered set, so the test compares pages
by collecting the complete section set and ranking it with the production
`frontrank.RankScored`; no ranking-policy change or live latency/backlog claim.
