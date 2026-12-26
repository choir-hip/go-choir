---
date: 2026-12-26
title: raise server programme clip lookup limit to 300, skip malformed UTF-8/NUL/CRLF routes before cache key, and expand catalog to 2,051 feeds
class: orange
---
What:
- Raised `programmeClipLimit` in `internal/agentcore/api_autoradio_programme_serverclips.go` from `200` to `300` to match `podcastClipsMaxLimit = 300` in `internal/platform/podcast_read.go` (`40` candidates x `6` clips = `240` was previously truncated at `200`), and updated the stale comment (`default 120 / max 200` -> `default 180 / max 300`). Updated `TestS1_S2_TheServerAttachesClipsInOneCall` and added `TestS12_FortyCandidatesAttachOver200ClipsAtLimit300` proving `askPodcastClips` sends `limit=300` and `withServerClips` attaches all `240` clips across `40` candidates.
- Guarded `ListPodcastClips` in `internal/platform/podcast_read.go` (before cache-key assembly) and `filterPublicRoutes` in `internal/platform/podcast.go` against routes containing NUL, CR, LF (`\x00\r\n`), or invalid UTF-8 (`!utf8.ValidString(route)`). Malformed `?route=%00`, `?route=%FF`, and newline-injected `?route=A%0AB` inputs now skip cleanly without poisoning shared multi-route cache keys (and all-invalid explicit requests return HTTP 200 with empty clips instead of falling back to unfiltered `"*"` or returning PostgreSQL error `22021` / HTTP 500), while preserving valid sibling routes. Added `TestPodcastSlice5_NewlineRouteDoesNotPoisonMultiRouteCache` alongside `RF1`-`RF3` in `internal/platform/podcast_slice5_test.go`.
- Expanded `config/podcast-feeds.json` from `1,708` to `2,051` (`+343`, after removing 7 AI-voiced shows flagged in Seat 2 review: Jump Daily AI podcast, Liuwa Pod, Quickly Quantum, The AI Situation Report, metacurate.io, India Markets Brief by toroIQ, and The AI Gist) live-verified active English HTTPS `fast`-tier feeds using `scripts/discover-podcast-feeds`:
  - Added `SLICE5_GENRE_CHART_IDS` (verified Apple sub-genre charts for Daily News, Politics, Tech News, News Commentary, Investing, Entrepreneurship, Nature, Astronomy, Chemistry, Earth Sciences across 15 storefronts), `SLICE5_SEARCH_PLAN`, and `--plan` / `--charts-only` flags.
  - Tightened `SPAM_HOSTS` (`github.io`, `raw.githubusercontent.com`, `static.dailyaibyai.news`, `audio.agora-intelligence.com`, `limitless-ai-podcasts.s3.us-east-2.amazonaws.com`, `ai-briefing-feed.timjohnsonod.workers.dev`, `locl.co.za`) and `OFF_BEAT_TITLE_RE` (sleep/snoozy, astrology, exopolitics, kids news, weather bots, AI-by-AI synthetic feeds, ambient sound loops, sermon titles, Burmese edition), covered by `test_slice5_tightened_filters` (12/12 self-tests passing).
  - Discovered `8,125` unique sub-genre chart candidates (`8,973` chart IDs), live-verified `2,491` active English HTTPS feeds (`fast=768`, `regular=745`, `slow=978`), audited the top `600` `fast`-tier candidates (excluding `136` Entrepreneurship coaching/mindset feeds, `12` spam hosts, `18` off-beat titles, `13` disallowed genres, `63` manually audited outlier/non-English/hobby titles, and `8` manually audited synthetic/promo hosts), and merged the remaining `350` clean `fast`-tier feeds via `merge_feeds_preserve_order`.
  - Programmatically verified the first `952` entries (SHA-256 `2253a7adf257439a8ca125f26aa4775f290616d799aafc20916eb6116eb4d9b3`) and entire prior `1,708`-entry prefix (SHA-256 `ff6cdb9a59b0c242695611746b5d863cc9ec4f8e7367e23bf934631d8f0392cf`) are unchanged, with zero normalized or `www.`-alias duplicates, zero `_ga=` tracking params, zero plain `http://`, zero spam hosts, and zero Podbean possessive clones among newly added entries.
- Precommitted calibration claim `docs/calibration/claims/20261226T0740Z-podcast-slice5-programme-and-catalog-2k.md` predicting live `>= 2,000` feeds, `>= 100` distinct shows in top-300 clips, and `>= 98%` playability after deploy.

Why: Server-side programme attachment requested `limit=200` against a platform cap of `300`, truncating full `40 x 6 = 240` candidate clip sets; Sonnet review (Low #1) flagged `?route=%00` and `?route=%FF` returning HTTP 500 via PostgreSQL text/UTF-8 errors; and expanding the catalog past `2,000` with strictly audited `fast`-tier feeds increases distinct-show coverage across daily news, politics, tech, investing, and science.

Proof: Local only, not proved live.
- Before-fix tests reproduced both bugs: `TestPodcastSlice5_MalformedRoutesSkipCleanlyAndKeepValidSiblings` returned HTTP 500 (`lookup value holds NUL` / `SQLSTATE 22021`), and `TestS1_S2` / `TestS12` saw `limit=200`.
- After-fix tests passed with `-race`: `internal/platform` (`-run 'TestPodcast|TestRB'`) and `internal/agentcore` (`-run 'TestAutoradioProgramme|TestServerClips|TestL1|TestS[0-9]|TestProgrammeAcceptsSix|TestDirectorPrompt'`).
- `scripts/discover-podcast-feeds --self-test`: 12/12 passed.
- Offline catalog audit: `1,708 -> 2,051` (`+343` after dropping 7 AI-voiced feeds), exact 952-entry and 1,708-entry prefix hashes matched, zero duplicates / `_ga=` / spam hosts / Podbean possessive clones.

Replaced: `programmeClipLimit = 200`; unvalidated `filterPublicRoutes` metadata lookups; 1,708-entry catalog tail.

Undo: `git revert` the commit.
