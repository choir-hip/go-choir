---
date: 2026-12-25
title: corpus-native citable podcast clips and bounded transcript spans
class: red
---
What: Added `GET /internal/platform/published/podcast` (host corpusd, proxy exact-path GET carve-out for bound guests, and siterelay parity entry) serving featured-feed `choir.podcast_clip` rows and timestamp-bounded `choir.podcast_transcript` spans (5–900 s, `max_chars` capped at 16,384, preserving original `seg:<idx>` indices, zero `web_capture` rows, never exposing non-featured account-subscribed feeds or full transcripts). Extended `resolveAnchors` to verify canonical `choir.podcast_clip` and `choir.podcast_transcript` anchors directly against the corpus object graph (rejecting empty-CID transcript embeds and >16,384 bytes per transcript per publication). Added additive `omitempty` podcast metadata fields on `PublicationReference` (`audio_url`, `show`, `episode_title`, `episode_id`, `clip_id`, `start_sec`, `end_sec`, `fingerprint`), populated strictly from verified transclusion anchors (`tr.Ref.Doc`). Updated Exact shared reader (`reader-refs.ts`, `reader-parse.ts`) to display podcast labels/timestamps without collapsing distinct clips from the same episode or leaking `podcast:` pseudo-URIs or forged routes.

Why: Owner directive (2026-12-25) requires podcasts and clips to be first-class citable sources with timestamp/span pinning and zero duplicate web captures. Host-only scope touches zero paths in `nix/guest-floor-paths.txt`, causing zero Paper VM restart.

Proof: Not proved live yet. Local tests: `internal/platform/podcast_citable_test.go`, `internal/proxy/oped_search_test.go` (`TestGuestPublishedPodcastCarveOutIsNarrow`), `internal/siterelay/routes_parity_test.go`, `mobile/AutoradioLab/reader-unified-refs.test.ts` (U8), `mobile/AutoradioLab/reader-parse.test.ts` (P20). Claim: `20261225T0315Z-podcast-citable-sources-host-only-lands-zero-restart`.

Replaced: Podcast clips and transcripts could not be read or anchored natively as publication citations without going through external web captures.

Undo: Revert the commit. All new `PublicationReference` fields are additive `omitempty`, no stored object schema changes, and no guest-floor files are modified.
