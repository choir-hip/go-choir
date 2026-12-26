---
date: 2026-12-26
title: Four-stroke editorial image forecasts and non-author outcome settlement (VIS-2)
class: red
---
What: Added Store B `choir.image_forecast` precommitment records, non-author outcome settlement, and aggregate desk/section priors (VIS-2):
- `internal/objectgraph/registry.go` & `internal/kernelservice/kernelservice.go`: registered `choir.image_forecast` with `OwnerCorpusd` and claimed it under `Corpusd`'s `OwnedKinds`.
- `internal/platform/image_forecast.go` & `objectgraph_handlers.go`:
  - `POST /internal/platform/images/forecast`: bound-guest or internal + `requireEditorialPlatformTier`, strict validation bounds, deterministic canonical ID with `InsertObjectIfAbsent` idempotency, metadata matching `scripts/status-podcast-discourse` (`doc_id`, `desk`, `stage`, `section`, `predicted_action`, `status`, `settled`, `created_at`, `settled_at`).
  - Automatic non-author settlement hook in `SelectPublicationImage` / `RefuseStoryImage` (without re-locking `s.writeMu` and without failing the publication image write): settles open `research` forecasts with `settler_desk="texture"`, `oracle_kind="texture_decision"`, exact Brier score; leaves `texture` forecasts `open` (`settled=false`) while recording `action_taken` / `selected_image_id` (Learning Engine Rule 1).
  - `POST /internal/platform/images/forecast-settle`: non-author settlement (`verifier`, `management`, `engagement`, `owner`; bound guests limited to `verifier`/`management`, with `actor_desk` strictly tied to `oracle_kind`), hard `403` refusal on self-settlement / author desks / spoofed `actor_desk` / `texture_decision`, idempotent replay (`200`), and `409 Conflict` on conflicting double-settlement.
  - `GET /internal/platform/images/priors`: aggregate desk/section `settled_count`, `open_count`, `hit_rate`, `mean_brier`, `multi_photo_count`, and `multi_photo_rate` (zero hidden per-user dossiers).
- `internal/siterelay/routes.go`, `routes_parity_test.go`, `docs/reference/COLD-MOVE.md`: relayed all three routes with parity tests.
- `internal/researchtools/image_search.go`: added `ForecastImage`, `SettleImageForecast`, and `ImagePriors` client methods.
- `internal/yaegikernel/`, `internal/deskmanifest/`, `internal/deskprotocol/`: added `ActionForecastImage`, `ActionImagePriors`, `ForecastImagePayload`, `ImagePriorsPayload`, `choir.ForecastImage`, `choir.ImagePriors`, extended `"image.search"` grant (Research + Texture only), bumped `deskprotocol` `27.0.0 -> 28.0.0` with `lock/28.0.0.json` (`27.0.0.json` and older untouched).
- `internal/agentcore/`: wired `forecastImageEgress` and `imagePriorsEgress` gated by `grantImageSearch`, strictly host-binding `owner_id`, `computer_id`, `doc_id`, and `desk = canonicalDeskName(deskRole)`, plus disclosure gate and `worldReadLabels` entries.
- Prompts: `research.yaml` v25 and `texture.yaml` v12 guide desks to consult `choir.ImagePriors` and record `choir.ForecastImage` around `choir.ViewImage`.

Why: Completes the four-stroke learning loop for editorial vision (K25 station V1 / VIS-2) so Research and Texture record precommitments before/after inspecting pixels and learn from non-author settlement outcomes without self-scoring.

Proof: Not proved live yet (pending two-seat RED review, lane CI, merge, deploy, and staging proof via `scripts/status-podcast-discourse --ssh node-b`). Local unit tests and repo gates recorded in the lane report.

Replaced: None (additive alongside VIS-1 `choir.ViewImage`).

Undo: Revert the commit. Historical deskprotocol locks (`27.0.0.json` and older) remain untouched.