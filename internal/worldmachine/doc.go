// Package worldmachine implements the unified four-stroke hypergraph storage
// primitive and pure derived views specified in
// docs/design/world-machine-spec-2026-12-10.md (ratified 2026-12-16) and
// model-checked in docs/evidence/four-stroke-tla-2026-12-10/FourStroke.tla.
//
// Every stored relation is persisted onto the existing objectgraph.Store under
// six kernel-owned commons object kinds (choir.wm_entity, choir.wm_source,
// choir.wm_event, choir.wm_backing, choir.wm_citation, choir.wm_settlement)
// and four structural edge kinds (wm_mentions, wm_joins, wm_backs, wm_cites):
//
//   - Law L1: Every derived view (CheckForecast, OutcomeEventView, MatchSource,
//     CoOccurrences, VirtualVectorEdges, Neighborhood, UnderlyingOutlets,
//     WorldModelLessons, SelfVsExternalDifference, SourceTrust,
//     CorpusReputation, CarryExerciseScore) is a pure function of the stored
//     relations.
//   - Law L2: Each attached source backs at most one outcome event (keyed by
//     source ID); Split and Merge move backing rows atomically via conditional
//     batches without losing or duplicating any source.
//   - Law L3: SettleAtHorizon refuses before now > horizon + grace_buffer,
//     stamps choir.wm_settlement once idempotently, and never flips on later
//     attachments, splits, or merges while preserving raw append-only sources.
//   - Law L4 (strict per-source): A forecast is witnessed only by a strictly
//     post-call attached source (arrived_at > called_at and within the forecast
//     span/horizon) that itself mentions a joined entity.
//   - Law L5: Computing scores or derived views never mutates stored rows.
//   - Law L8: Subscription matching never emits a self-delivery (sender ==
//     receiver); self-scores and external scores are strictly separated.
//   - Law L9: UnderlyingOutlets walks backs and cites recursively (cycle-safe)
//     to distinct external OriginPublishers so citing a Choir story counts
//     strictly as its underlying external outlets.
package worldmachine
