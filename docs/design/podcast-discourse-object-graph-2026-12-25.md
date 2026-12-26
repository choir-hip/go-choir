# Podcast-as-Discourse Object Graph, Unified Voice Pipeline, and Four-Stroke Learning Loop (2026-12-25)

Standing: governing | kind: wanted | settled-by: owner podcast/discourse, multi-picture, and vision/voice learning directives of 2026-12-25

Class: green (design specification). Rollback: revert.

## 1. Owner Directives & Cross-Team Split

On 2026-12-25 the owner issued connected directives across podcasts, takes, vision, and Textures:

1. **Podcast-as-Discourse & Radio Density:** Higher podcast density and frequency, many voices (never a single voice; AI DJ voice rotates naturally), and ~50% of radio time as podcast time. Analyze **every transcribed podcast** as primary source material, treating podcasts as a **discourse**: connecting episodes on shared content inside the Autopaper object graph and interlinking their topics with world events.
2. **ONE Unified Voice Pipeline (all four voice kinds):** Every voice item — **podcast episode**, **podcast clip**, **user take** (`choir.take`), and **spoken answer** — flows through one pipeline:
   `capture -> word-timed transcribe -> embed -> object-graph discourse (topics/entities/claims/speakers) -> Texture/discourse article -> clipping/match -> airing -> outcome settlement`.
   For **takes** specifically: record/transcribe -> embed (`vec_takes`) -> discourse -> Texture article, link to what the take responds to (`responds_to` edge), and play back with multi-voice rotation (`DJ_ROTATION_CAST` / `resolveSpeakerVoice`) and citations/transclusions (`BlockTransclusion` + podcast handles).
3. **Vision as a Four-Stroke Perception Modality (`VIS-1`, `VIS-2`):** Research and Texture RLMs **forecast** what image(s) should fit before inspecting; `choir.ViewImage` (`VIS-1`, `lane/rlm-image-input`) lets them inspect candidate pixels directly; record precommitment forecasts (`choir.image_forecast`) and **settle** against non-author outcomes (hero selection, visual verifier/management verdict, reader click/listen engagement) so image choice adapts per show, topic, and entity. Images use natural aspect-ratio crops with editorial overlap, support **2+ rights-checked pictures per Texture** where useful, and show related-story `image_url`, `image_alt`, and `image_provenance`.
4. **Learning-Engine Adaptive Prioritization:** Forecast the expected value of analyzing/transcribing each episode or take (`choir.discourse_forecast`: relevance to upcoming world events, predicted clip/airtime yield, listener demand, diversity), settle from actual airing/listen/skip/read/citation outcomes (`choir.take_outcome` + radio/reader telemetry), and feed lessons into feed weights, queue priority, and prompts. **Per-user personalization lives strictly in user-readable files — zero hidden dossiers.**

Cross-team ownership (zero overlapping file boundaries):

| Workstream | Owner | Scope |
| --- | --- | --- |
| Scale, vectors, radio share | Efficiency & Throughput | Continuous server-side transcription worker scale (off Mac-only dependency), `vec_podcast_*` / `vec_takes` backfill (~97k passages), `V-Host-1b` semantic clip matching, ~50% podcast radio share (`api_autoradio_programme.go`) |
| Natural multi-voice & editorial image layout | Exact Web / Rothko | `DJ_ROTATION_CAST`, `COMPACT_ROTATION_CAST`, `pickSegmentVoice`, `NATIVE_VOICE_MAP`, `resolveSpeakerVoice` in `voice-choice.ts`/`deck-web.ts`; Exact editorial image overlap & natural crop (`reader.contract`, `FigureView`); preserving/rendering related-story pictures (`reader-parse.ts` `parseRelated`, `reader-refs.ts`, `reader.contract`) |
| Discourse object graph, unified voice Textures, vision perception, metrics | Exact Textures / RLM | `VIS-1`/`VIS-2` (`choir.ViewImage` + `choir.image_forecast`) and slices `PD-0`–`PD-3` below; web `texture-v2.css` natural-crop/overlap parity after V4-1; verifying related-story image fields across all backend related signals |

Already-landed foundation:
- `choir.podcast_episode`, `choir.podcast_transcript`, and `choir.podcast_clip` in corpusd Store B ([podcast-clips-2026-11-15.md](podcast-clips-2026-11-15.md)).
- `choir.take`, `choir.take_audio`, `choir.take_outcome`, `choir.take_report`, and `choir.take_block` (`internal/platform/takes.go`).
- Corpus-native `GET /internal/platform/published/podcast` and guest `podcast:ep:` / `podcast:clip:` handles with zero duplicate `choir.web_capture` rows (`6b8692c78`, `cac9ac0ed`).
- `BlockTransclusion` vocabulary lock `3.0.0` (`cac9ac0ed`) and `choir.texture_doc.v4` core schema/lock `4.0.0` (`lane/texture-v4-core` `73ce844dc`, both RED seats passed, in lane CI).
- `vec_podcast_passages` and `vec_podcast_clips` tables (`d378957f7`, awaiting backfill) and `V-Host-2b` host readers (`lane/vectors-host-readers`, pending rebase after P0 recovery).

---

## 2. Object-Graph Model, Four-Stroke Records & Custody (`PD-1` / `VIS-2`, red)

Owner refinement, 2026-12-26. Extract timestamped claims, segments, entities and attributed speakers across all topics in each transcript. Preserve segment evidence on cross-podcast links and on each `discourse_links_story` edge. Search the preceding 7–14 days relative to the episode date because recording and release can be days apart. PD-3 world-event bundles retrieve those passages directly as primary sources even when no episode Texture exists. A claim records what a speaker said, without implying independent verification.

| Data kind | Store & key | Custody & rules |
| --- | --- | --- |
| `choir.podcast_discourse` | Autopaper object graph (Store B, `og_objects`), owner `platform`, keyed by `(voice_kind, source_id, transcript_content_hash)` | All authorized corpus transcripts (episodes/clips) and public voice items (takes/spoken answers; never private account subscriptions). Immutable per transcript content hash; a longer transcript supersedes the prior version. Zero duplicate `choir.web_capture` rows. |
| `choir.discourse_forecast` | Store B `og_objects` | Precommitment forecast for analyzing/transcribing an episode or take: world-event relevance, predicted clip/airtime yield, listener demand, diversity score. Settled by non-author outcomes (airing, listen/skip, `choir.take_outcome`, reads, citations); lessons feed queue priority, feed weights, and prompts (user-readable personalization files only). |
| `choir.image_forecast` | Store B `og_objects` | Precommitment forecast before/after `choir.ViewImage` (`VIS-2`): expected visual fit (subject relevance, P18 accuracy, natural crop, 1 vs 2+ photos). Settled by non-author outcomes (hero selection, management/verifier verdict, reader click/listen engagement) per show/topic/entity. |
| `discourse_for` edge | `og_edges`: `choir.podcast_discourse` -> `choir.podcast_episode` or `choir.take` | Provenance link binding extracted discourse to its source voice item. |
| `discourse_links_podcast` / `shares_topic` edge | `og_edges`: `choir.podcast_discourse` -> `choir.podcast_discourse` | Connects episodes/takes sharing extracted topics, canonical entities, or claims (with stance/overlap metadata and timestamps). |
| `discourse_links_story` edge | `og_edges`: `choir.podcast_discourse` -> `choir.publication` | Connects voice discourse directly to Autopaper world-event stories. |
| `covers_podcast` / `covers_take` / `responds_to` edge | `og_edges`: `choir.publication` -> `choir.podcast_episode` / `choir.take`, and `choir.take` -> target story/episode | Records Texture coverage and links each user take to what it responds to. |

Extraction discipline:
- **Single-call batched extraction per voice item:** feed metadata and timestamped transcript segments in one call (up to real vendor context limits) to extract topics, canonical entities, timestamped claims, speaker labels, and candidate world-event links — never one call per segment or per claim.
- **Adaptive + newest-first ordering:** prioritize the rolling last 7 days first (`3,179` transcribed episodes on 2026-12-25) weighted by open `choir.discourse_forecast` expected value, then bounded backfill over older episodes.
- **Deterministic idempotence:** re-running on an unchanged `(voice_kind, source_id, transcript_content_hash)` is a no-op.

---

### Living Show Texture (PD-1)

The default destination for each featured show is one living Show Texture keyed by normalized feed identity. Read the current corpus on each visit so new episodes update the same address. Lead with recent clips and newest episodes, then let readers search and page through the entire stored catalog, including episodes without a standalone publication. Each page transcludes bounded transcript excerpts with source handles. Keep metadata-only entries visible when no transcript exists. A show review targets `podcast:show:<feed-id>` and an episode review targets `podcast:ep:<episode-id>`. These are review identities. Evidence still requires a clip or a bounded time range. Preserve the selected target even when a newer episode arrives.

The PD-1 read model resolves `GET /internal/platform/published/podcast?show_id=<feed-id>` under the existing guest admission check. Popular feeds supply `show_id`. The response carries `body_doc`, `source_entities`, show and episode review routes, and a continuation cursor. Use `q` for case-insensitive episode title search and pass `next` as `after` with the same query. The first page draws highlights from the show’s active clips, even if the associated story has left the front page. Catalog pages carry up to 50 episode titles. The v2 document can hold six transclusions, so search narrows the selection for a reader looking for a specific excerpt. Quotations that fail v2 validation are omitted without changing their text and the episode remains in the catalog. The projection follows the current feed without creating a publication version on each read. A separate publication must pin its evidence before citing this view.

Failure cases include private or delisted feeds, an old episode falling outside the intake index, catalog truncation, stale updates, fabricated targets and a review silently switching to a related story.

## 3. Selected Episode & Public Take Discourse Texture Generation + Multi-Picture Plan (`PD-2`, red)

Select newsworthy shows with large audiences using Apple chart or popularity evidence, news/editorial tier and the episode’s precommitted `choir.discourse_forecast`. Keep unselected episodes available to research. Link and transclude the several stories discussed across recent days. A public review uses `responds_to` and a pinned `BlockTransclusion` of the original episode Texture when published. Otherwise cite the bounded transcript directly and retain the episode link.

Each selected episode and public take receives a structured Discourse Texture (`choir.texture_doc.v2` or `choir.texture_doc.v4`) authored through normal custody:

- **Direct corpus citations & verbatim transclusions:** cite `podcast:ep:` and `podcast:clip:` handles directly (zero duplicate captures) and embed verbatim quotes using `BlockTransclusion` (`3.0.0`) with deterministic timestamp ranges.
- **Discourse graph & world-event links:** link cross-podcast agreements/rebuttals (`discourse_links_podcast`), what a take responds to (`responds_to`), and world-event stories (`kind=texture` / `relies_on` / `discourse_links_story`).
- **Multi-speaker attribution:** preserve per-speaker turns and labels so Autoradio playback aligns naturally with Exact Web's `resolveSpeakerVoice` and `DJ_ROTATION_CAST` / `COMPACT_ROTATION_CAST` (never a single flat voice).
- **Vision-guided multiple rights-checked pictures per Texture (zero v4 lock change needed):**
  - `internal/texturedoc/v2.go` and `choir.texture_doc.v4` (`4.0.0.json`) **already allow multiple `Figure` blocks per document with no `MaxFigures` cap** alongside the top-level publication hero (`SelectStoryImage`) and bundle `media_candidates` (`pictures`).
  - `PD-2` forecasts visual needs (`VIS-2`), visually inspects candidates via `choir.ViewImage` (`VIS-1`), and attaches **2+ rights-checked pictures where useful** (hero via `SelectStoryImage` plus inline `Figure` blocks using vetted `img-<64 hex>` corpus IDs, honest `alt`, credit-bearing `caption`, and provenance `ref`).
  - Editorial overlap above text/metadata and natural aspect-ratio cropping belong strictly in themes/renderers (preserving v4's data-only boundary).

---

## 4. World-Event Story Integration & Related-Story Pictures (`PD-3`, orange/red)

- **Podcast & take context in world-event research bundles:** feed `choir.podcast_discourse` records and `vec_podcast_*` / `vec_takes` semantic neighbours (coordinated with Efficiency `V-Host-1b` backfill and semantic clipping) into newsroom story research bundles so world-event articles cite/transclude relevant clips (`Clip` + `BlockTransclusion`), link to podcast/take discourse Textures, and optionally include a v4 discourse `graph` block showing cross-show positions.
- **Related-story pictures end-to-end:** backend `RelatedLink` (`internal/platform/publication_related.go`, embedding `FrontStory.ImageFields` populated by `s.publicationHero` in `publication_front.go`) already returns `image_url`, `image_alt`, and `image_provenance`. Exact Web/Rothko preserves those fields in `mobile/AutoradioLab/reader-parse.ts` (`parseRelated`) and renders them in `reader.contract`; Exact Textures/RLM verifies `image_url`/`image_alt`/`image_provenance` stay populated across every related signal (including `vec_story_passages` and `relies_on` in `publication_related_extensions.go`).
- **Web renderer parity:** in a follow-up lane after V4-1 lands, replace the fixed `aspect-ratio: 3/2` & `16/9` `object-fit: cover` crop in `frontend/src/packages/texture/texture-v2.css` with natural aspect-ratio framing and editorial overlap matching Exact Web/Rothko.

---

## 5. Rerunnable Coverage Metrics & Live Baseline (`PD-0` / `PD-0b`)

Run `scripts/status-podcast-discourse --ssh node-b [--window-days 7] [--json]` (read-only against corpusd Postgres; pure compute verified by `python3 -I scripts/status-podcast-discourse --selftest`).

Live baseline captured read-only from `node-b` at **`2026-12-25T11:53:29Z`** (`window_days=7`):

| Metric | All-time | Last 7 days | Coverage / note |
| --- | ---: | ---: | --- |
| Featured/stored episodes (`choir.podcast_episode`) | 6,568 | 3,189 | Denominator for transcription rate |
| Transcribed episodes (`choir.podcast_transcript`) | 5,586 | 3,179 | **85.05%** all-time, **99.69%** last 7d |
| Podcast clips (`choir.podcast_clip`) | 1,874 | 593 | Across **936** stories all-time, **311** last 7d (`clips/story = 2.0021`) |
| Discourse objects (`choir.podcast_discourse`) | 0 | 0 | **0.00%** of transcripts (`PD-1` target) |
| Podcast articles (`covers_podcast` distinct episodes) | 0 | 0 | **0.00%** (`articles_per_podcast = 0.0000`; `PD-2` target) |
| Article density (`citations/article`, `clips/article`) | 0.0000 / 0.0000 | n/a | `citations_total = 0` (`PD-2` / `PD-3` target) |
| Cross-podcast edges (`discourse_links_podcast` + `shares_topic`) | 0 | 0 | `PD-1` / `PD-2` target |
| World-event links (`discourse_links_story`) | 0 | 0 | `PD-1` / `PD-3` target |
| Publications citing `podcast_clip` / `podcast_transcript` handles | n/a | 0 | Window manifest check (`PD-2` / `PD-3` target) |
| Duplicate `choir.web_capture` rows with `podcast:` URL | 0 | n/a | Must stay **0** |
| User takes (`choir.take`) / transcribed | 2 / 0 | 0 / 0 | Unified voice pipeline (`PD-1` / `PD-2` target) |
| Take outcomes (`choir.take_outcome`) / discourse / Texture | 0 / 0 / 0 | 0 | Non-author outcome settlement |
| Discourse forecasts (`choir.discourse_forecast`) / settled | 0 / 0 | n/a | Adaptive prioritization four-stroke loop |
| Image forecasts (`choir.image_forecast`) / settled | 0 / 0 | n/a | Vision four-stroke loop (`VIS-2`) |

Note: `choir.podcast_clip.metadata` holds `story_route` (newer rows offload `body`), so `status-podcast-discourse` reads `metadata->>'story_route'` with `body` fallback.

---

## 6. Sequencing & Blockers

| Step | Slice | Effort | Gate / dependency |
| --- | --- | --- | --- |
| 0 | `PD-0` / `PD-0b` (this doc + `scripts/status-podcast-discourse` + live baseline) | 0.5d | Done in lane; lands after P0 recovery lifts freeze |
| 1 | Clear P0 Paper OOM (`90b9c5e94`) + land `V-Host-2b`, `choir-desk-live-health`, `VIS-1` (`lane/rlm-image-input`), and `choir.texture_doc.v4` `V4-1` -> `V4-2` Choir Desk -> `V4-3` proof | in flight | P0 deploy/verify owned by Efficiency |
| 2 | `VIS-2`: `choir.image_forecast` precommitment + non-author outcome settlement | 1d | Two-seat RED review; `VIS-1` + `V4-2` |
| 3 | `PD-1`: unified `choir.podcast_discourse` ingestion (episodes + takes) + `choir.discourse_forecast` + cross-podcast & world-event edges | 1.5–2d | Two-seat RED review; P0 resolved |
| 4 | `PD-2`: selected episode & public take Discourse Textures (`v2`/`v4`, `responds_to`, multi-speaker, 2+ pictures via `VIS-1`/`VIS-2`) | 1.5–2d | Two-seat RED review; `PD-1` + Exact Web `resolveSpeakerVoice` |
| 5 | `PD-3`: world-event story bundle integration + adaptive queue/feed weights (user-readable files only) + related-story picture verification + web CSS parity | 1–1.5d | Orange/Red review; `PD-1` + Efficiency `V-Host-1b` backfill improves recall |

External blockers for full scale:
- **Live Paper OOM (P0):** blocks all `origin/main` landings until `scripts/check-live-paper-health` returns `OK` on `90b9c5e94`.
- **Server-side transcription worker scale:** continuous production transcription must not rely solely on an operator Mac session.
- **Podcast & takes vector backfill:** `vec_podcast_passages`, `vec_podcast_clips`, and `vec_takes` (~97k passages) are empty until Mac export/import or AWS backfill completes (Efficiency-owned).
