---
date: 2026-12-30
title: Speed up Exact 3 article switching, story caching, and Web shell load
class: orange
---

Why: CDP profiling of live `https://choir.news/exact3/` showed article opens taking 1.6-4.9s on mobile (4x CPU) despite 33-51 ms server `/api/platform/publications/resolve` latency because: (1) the ~750 KB `clips` payload (200 clips plus acoustic fingerprints) lived inside Exact reactive state and was passed by value into `prepareQueue`, `relatedStories`, and `storyHearIt`, forcing ~240 ms on Mac (~1,000 ms on phone) of `JSON.stringify` in `$hold()`/`state()`/`appEsmSync()` per flush; (2) `shell.html`/`index.html` inlined a ~1.94 MB runtime `<script>` with `Cache-Control: no-store`, bypassing Safari's external-JS bytecode cache; and (3) there was no client-side story LRU cache, no prev/next story prefetch, and `storyPanels()` re-fetched `/resolve` a second time for typed stories.

What:
- Added `mobile/Autoradio3/story-cache.ts` (staged across Web, iOS, and Android via `stage-app.sh`), built on top of `fb75bba694` (`Cache-Control: public, max-age=60, stale-while-revalidate=300` on `/api/platform/publications/resolve`):
  - Moves the `/api/platform/podcast-clips?limit=200` catalogue into TS module memory (`fetchPublicClips`) with an O(1) bare-route index, `cache: 'no-store'` on explicit refresh (`tick > 0`), and a monotonic `clipsFetchSeq` race guard; replaces `resource clips` in `app.contract` with a ~40-byte `ClipFeedSummary` (`{ ready, gen, count }`), passing `clips.gen` to `prepareQueue`, `relatedStories`, and `storyHearIt`.
  - Adds a bounded 24-entry LRU cache + in-flight coalescing for `/api/platform/publications/resolve` (`resolveStoryCached`) that caches strictly when responses carry a positive `Cache-Control: max-age` (clamped at 300s for pinned `/vN` permalinks and 60s for bare routes, pruning cacheability metadata on eviction/expiry).
  - Binds explicit reload (`readerReload` + `readerReloadRoute`) per route with `cache: 'no-store'` and per-route `routeFetchSeq` guards so stale in-flight fetches never overwrite a fresh reload.
  - Prefetches valid pinned `prevPage`/`nextPage` stories via an Exact mutation after render when the current story is cacheable, capped globally at 2 active prefetches, and hands verified non-`no-store` raw `Resolved` JSON directly to `storyPanels()` to avoid a second `/resolve` fetch on typed `v2`/`v4` stories.
- Updated `mobile/Autoradio3/package-web.mjs` with a sequential tag-level `externalizeRuntimeScript` scanner to extract plain inline `<script>` blocks >100 KB into content-hashed `exact-app.<hash12>.js` registered in `routes.json` `files` (served immutable by `internal/proxy/exact_web.go`), shrinking `shell.html`/`index.html` from ~2.84 MB to ~85 KB.
- Added unit tests (`mobile/Autoradio3/story-cache.test.ts`, isolated via `beforeEach` reset) and a Playwright cache/prefetch/reload regression in `mobile/Autoradio3/regressions.mjs`.

Replaced: Reactive `source publicClips()` and `source resolveStory()` in `app.contract`, redundant `storyPanels()` `/resolve` fetch, and the ~2.8 MB inline runtime script in packaged Exact 3 HTML files.

Proof: `bun test` (both from repo root `bun test mobile/Autoradio3/` and inside `mobile/Autoradio3`), `check-mobile.sh` (`web`, `ios`, `android`), packaged Web build (`shell.html` + `exact-app.*.js` sizes), Playwright `regressions.mjs`, Chromium + WebKit `theme-check.mjs` (including `front-check.mjs`), and repo gates (`check-entries`, `check-doc-standing`, `check-autoradio-native-boundary`).

Undo: Revert this commit (`git revert <sha>`). No persistent state schema or server wire format changed.
