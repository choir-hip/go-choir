---
date: 2026-12-25
title: RLM image input (choir.ViewImage) for Research and Texture desks
class: red
---
What: Added end-to-end visual inspection for Research and Texture desks via `choir.ViewImage(candidateIDs ...string)`: corpusd `POST /internal/platform/images/view` (bound guest auth, `requireEditorialPlatformTier`, `editorialImageEligible` non-AI CC0/CC-BY/source-licensed gate, 1..6 deduplicated candidates, resolved-image alias deduplication, 2 MiB per-item / 8 MiB total caps, bounded metadata clipping, Wikimedia Commons revalidation and corpus registration, graceful HTTP 200 per-candidate degradation during Wikimedia backoff), `internal/siterelay` route parity (`routes.go`, `routes_parity_test.go`, `docs/reference/COLD-MOVE.md`), `internal/researchtools/image_search.go` client (`ViewEditorialImages`, 12 MiB response bound), `yaegikernel` `ActionViewImage` / `ViewImagePayload` / `choir.ViewImage`, `deskmanifest` `"image.search"` grant extension (Research + Texture only), `deskprotocol` lock `27.0.0` (`26.2.0` untouched; major bump for `ActionViewImage` added to closed `BrokerAction` enum), `agentcore` `runCanSeeImages` (gating unconditionally on the run's actual `RunRecord.Metadata` order or `PoolChain`, excluding continuation chain so pinned text-only roles return `images_queued: false` without crashing `toolloop.go`) + generalized `shotImageInjector` reusing `imageblob.Store` and `queueImageSet` (FM14 idempotence, `provider.MaxImagesPerRequest = 20`, zero raw base64 in tool output, untrusted-content label clipping), disclosure gate and `worldReadLabels` entries, and `research.yaml` v24 / `texture.yaml` v11 prompt guidance.

Why: Per owner directive of 2026-12-25, Choir's gateway, `imageblob.Store`, `modelcatalog` vision routing (`toolloop.go` `image_capability` failover off `iceman-contributor-free` to `nemotron-3.5-super-vl:free`), and `queueImageSet` already supported image input, but only management's `assignment.shots` grant could inject pixels into turns. Research and Texture can now inspect actual candidate pixels before selecting hero photos, attaching multiple inline `Figure` blocks, or refusing bad matches.

Proof: Not proved live yet (pending two-seat RED review, CI, deploy, and staging proof after P0/landing sequence). Local verification recorded in the lane report.

Replaced: None (additive verb alongside `SearchImages`, `SelectStoryImage`, and `RefuseStoryImage`; management `assignment.shots` behavior unchanged).

Undo: Revert the commit. Historical deskprotocol locks (`26.2.0.json` and older) remain untouched.
