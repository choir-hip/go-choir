# Editorial replay misses the score-file overlay and recomputes every publication on one world event (2026-12-27)

Status: mitigated locally on the working branch (not deployed); recorded
before changing the editorial projection. Evidence was the working-branch code
after `2ec3c9ad41`; no live Paper data or private store was read.

## Problem

`internal/editorial` now replays production projection objects and calls
`frontrank.RankScored`, but two gaps keep it from matching the real
`ListFrontStoriesInSection` read path or from staying bounded:

1. **The scores-file overlay and section list are not replayed.** Production
   `ListFrontStoriesInSection` reads `scores.json` (`internal/platform/
   publication_front_importance.go`): a fresh file overrides each publication's
   `Prominence`, `Promo`, `Section`, `Sections` and `SectionFallback`, while a
   missing, stale, invalid or wrong-version file is ignored as a whole. The
   overlay is keyed by publication id and applies to the latest version even
   when the row names an older revision; the section list's thresholds place a
   story into every section it crosses and fall back to the highest-probability
   section when none reaches its threshold. Neither the fresh overlay nor its
   stale/missing/invalid states are in `editorial.WitnessOptions` or the
   witness, so section pages, explicit-zero overlay scores, promotion demotion
   and multi-membership cannot be compared at a fixed head and clock against
   production. Nothing binds the comparison to the immutable bytes/SHA-256 of
   one scores file.
2. **One world-machine event materializes every publication.** In
   `internal/editorial/replay.go` `applyEventObjectsTx` sets `affectedAll` for
   every `choir.wm_event`, `choir.wm_settlement`, `choir.wm_citation` and for
   any edge kind other than `has_version`/`has_manifest`. `ApplyWithExpectation`
   then calls `materializeAndStorePublicationTx` for every publication in the
   projection. `materializePublicationTx` also scans all settlement and
   citation objects in the database for each publication rather than reading
   indexed dependencies. A single prominence forecast or settlement therefore
   costs work proportional to the whole paper, not one document's dependent
   publications.
3. **The sports and same-event duplicate policies were unrecorded in this
   context.** The K27 joint storage contract asks to keep multi-section
   membership/primary/fallback, legacy section compatibility, and same-event
   duplicate eligibility explicit, distinguish policy from bugs, and include a
   production `ListFrontStoriesInSection` pagination comparison rather than
   only a whole-front check.

## Belief

The editorial witness should take an explicit immutable score overlay
(exact bytes, SHA-256 identity, modification time) and an explicit witness
clock, apply the same parser and section placement as production
(`frontoverlay`, shared with `internal/platform`), report score-file status and
per-story prominence source/score basis, and support a section filter so the
witness can be compared with real `ListFrontStoriesInSection` pages (including
bounded pagination, multi-membership, fallback, explicit zero vs absent, stale
and missing overlays). The reducer should index world-machine event/document
dependencies and materialize only publications whose document owns the changed
object, with work-count tests and full-reconstruction parity.

## Remaining error

- Not yet mitigated until the overlay, section filter and indexed dependency
  scope are implemented and tested.
- The editorial projection remains off the production boot/read path; only
  disposable production-schema fixtures and immutable local files prove it.
- No production ranking policy changes are implied: `frontrank.RankScored` and
  the platform scoring/section rules stay authoritative.
