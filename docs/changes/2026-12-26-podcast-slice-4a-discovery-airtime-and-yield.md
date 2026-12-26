---
date: 2026-12-26
title: podcast catalog to 1,760 feeds, clip-read access check, airtime evaluator and per-feed clip-yield ranking
class: orange
---
What:
- Catalog (`config/podcast-feeds.json`, `scripts/discover-podcast-feeds`): 952 -> 1,760 feeds, the old 952 unchanged and in order. Discovery adds 7 storefronts, per-genre iTunes top charts, a wider search plan (78 -> 228 calls), Apple's 403 rate-limit backoff, and refuses off-beat genres (self-improvement, sexuality, sports and so on) and titles (sleep and rain sounds, meditation, re-uploads, machine-made county weather). The sweep found 13,291 candidates and verified 4,775 (fast 1,541, regular 1,220, slow 2,014); the 1,100 freshest were selected, all `fast`, and the off-beat filter then removed 292 of them offline (225 by genre, 67 by title), leaving 808 added: fast 808, regular 0, slow 0. Rejections: newest older than 30 days 5,184, non-English 1,512, RSS over 4 MiB 997, one episode in 60 days 290, enclosure fetch 198, RSS fetch 163, no audio items 106, XML error 64, other 2.
- Clip read (`internal/platform/podcast.go`): the unfiltered `GET /api/platform/podcast-clips` now applies the front list's access rule to each story's latest version; a publication with no version is skipped. The full-walk safety-cap log names stories kept, not "found 0/0 requested routes"; the 5,000 cap is unchanged.
- Ranking (`internal/platform/podcast_priority.go`): the clip-count term is replaced by `3 * p_clip_yield`, `p = (yielding + 1) / (trials + 4)` over the newest 1,000 transcribed episodes, weighted by a 24 h half-life; an unclipped transcript under 30 minutes old is not yet a trial; with no clip anywhere the table is empty and every feed sits at the prior 0.25. A trial "yields" when the episode has at least one clip (not the clip count, so `p` stays a probability). One `corpusd podcast priority:` line at most every 10 minutes reports build ms, counts, pooled yield and the top and bottom three featured feeds.
- Evaluator (`scripts/status-podcast-density`): max clips per story, stories with more than 3, distinct stories; `--host` adds live 72 h clips and shows, episodes published over 6 h after their story, and `vec_podcast_clips` coverage; `--programme` (opt-in, `$CHOIR_API_KEY`) reports `podcast_share_of_airtime`, target about 0.50. `--programme` is not read-only: it is one real model call and the key's computer records the stretch and its forecasts.

Why: matching had a 952-show pool; the unfiltered clip read could show a story whose latest version had gone non-public (Slice 3a finding 1); nothing measured how much of a programme is podcast audio; and raw clip counts favoured feeds that were merely transcribed often.

Proof: Local only, not proved live. `discover-podcast-feeds --self-test` 10/10; `scripts/test-status-scripts.sh` 227/0 (includes PD6-PD9 and PD10 on fixtures) and the remote SQL run once against a throwaway local PostgreSQL; `go vet` on platform, podcast-feeds and podcast-worker; `go test -race` on the podcast, AF, MW, P and Y tests; the full uncached `internal/platform` (814 s) and `internal/podcastworker` suites; `TestAF1`-`TestAF4` and `TestY1`-`TestY6` new. `--programme` has not been run against a live computer. Claim `20261226T0252Z-podcast-slice4a-catalog-and-airtime`.

Known limits: explicit `?route=` clip requests still do not check the access policy. The access check costs a version and manifest read per front story in the 72 h window on each uncached unfiltered read. About 800 more 10-minute-tier feeds will raise poll traffic and the untranscribed backlog; transcription capacity, not the catalog, then decides coverage. Trials count clips on current front stories only, so a clipped episode whose story left the 48 h front reads as unclipped.

Replaced: the 952-feed catalog; `min(3, ln(1 + clips))` as the yield term.

Undo: `git revert` the landing commit. No schema, tape or guest security change.
