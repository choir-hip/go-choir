---
date: 2026-12-17
title: Autoradio content loading speedups and Exact turn hotspots
class: orange
---
What: Measured and removed the concrete content-loading and turn-work hotspots in `mobile/AutoradioLab/`:
- `runsheet-model.ts` `apply()` uses shallow structural sharing (copies `entries` and `applied_ops` arrays; replaces only the entries an op touches) instead of `structuredClone(sheet)`; `runsheet-entries.ts` `boundedEntry()` shallow-copies and clones only nested records it edits; `entryJSONSize()` and `validId()` no longer allocate a `TextEncoder` per character/full string (new `bytes.ts` `utf8Length`).
- `runsheet-store.ts` `save()` coalesces per synchronous stretch (N placements make ONE stringify and ONE write; an in-flight write still makes one trailing write), `namesDevicePath()` scans op strings without `JSON.stringify(op)`, and batch byte sizes are cached per op.
- `app.ts` skips the native `accountStores` probe/`settleAccount` call once the launch settle is held (`accountSettled()`), and skips the finished demo-leftovers pass (`demoLeftoversSettled()`).
- `paper.ts` memoizes the parsed held front for `focus: away` within a pull-to-refresh tick (and uses another source's front-list ask if one started while the held list was read), memoizes composed fronts by listing+args, keeps error/empty answers for the tick (one ask per list, retries only on pull/`tick`), and starts a category view's section list in parallel with the front list.
- `files.ts` coalesces in-flight folder listings per net/path/account generation and shares one recent-files disk read; `textures.ts` coalesces in-flight documents+edition requests; `podcast.ts` coalesces library loads, cached feed reads and identical search flights, starts show/episode library+feed in parallel and overlaps the first home feed report with feed loads; `clips.ts` awaits a show's in-flight clip request so concurrent callers both receive rows and shares the in-flight bulk set.
- `pages.ts` `pagesOpen`/`pagesClose`/`pagesReopen`/`pagesFocus`/`pagesPin` start the independent set write, recent-pages write and native mirror together.
- `content.ts` adds `ContentStore.versions(kind)` so each sync step checks held versions in ONE query instead of one per item, and `enforceBudget` computes totals/oldest lists in O(n log n) instead of rescanning on every eviction.
- `reader.ts` starts a texture revision address's document, revision and revision-list reads together and decodes Texture documents with a yielding `parseRevisionAsync` (serialized with story decoding); `reader-parse.ts` hoists hot regexes, rewrites `normalised` to UTF-16 bounds without `Array.from` per cite and caches normalized blocks.
- `turnBudgets` was NOT changed (`radioHold: 400, radioWrite: 400, accountSignOut: 1000`); no switches or limits were added.

Why: K12 A3 asked for measured content loading speedups and Exact 100 ms turn hotspot fixes rather than blindly raising turn budgets. Record: `docs/problems/autoradio-content-loading-waterfalls-and-turn-hotspots-2026-12-17.md`, plus the existing `docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md` and `docs/problems/phone-pages-stall-placard-2026-11-24.md`.

Proof: `bun test content-speedups.test.ts` (22 tests; the failure list was written before the code and failed before it, and all 22 pass after) and the existing suite/gates. Measured in Bun before -> after (`content-speedups.test.ts` benchmark lines):
- 318 KiB sheet (50 ended + 1 on air + 20 ahead): `apply` 0.508 -> 0.013 ms/op, `store.place` 0.930 -> 0.08-0.14 ms/op, `structuredClone` calls in 40 places 80 -> 0.
- 636 KiB sheet (50+90): `apply` 0.930 -> 0.01 ms/op, `store.place` 1.813 -> 0.09-0.13 ms/op, clones 110 -> 0.
- 40 synchronous placements: sheet stringifies 2 -> 1, storage writes 2 -> 1; one op no longer stringifies via `namesDevicePath`.
- Paper away 100 stories: 1.555 -> 0.15-0.25 ms/call; disk reads 10 -> 1 in the 10-call benchmark; switching views after an error answer asks the server 2 -> 1 times; category view waterfall 2 rounds -> 1.
- Files concurrent folder read 2 -> 1 request; concurrent recent reads 2 disk reads/empty second -> 1 disk read/both rows. Textures concurrent asks 4 -> 2 requests. Podcasts concurrent pages: library reads 3 -> 1, cached feed reads 3 -> 1, search requests 2 -> 1. Clips concurrent show reads: 1 request and both non-empty (was second empty). Pages open: 3 sequential effect rounds -> 1 (all three start before any resolves). Content sync 40-story version queries 40 -> 0 (one `versions('story')` query); `enforceBudget` 1200 items 25.9 -> 5.8-6.5 ms, identical dropped list/order. Reader large `parseBundle` 400 paragraphs 3.5 -> ~2.0 ms in Bun and a large revision now yields >10 times (same document).
Not proved on a simulator or phone in this lane; `turnBudgets` stays as measured on 2026-11-28.

Replaced: deep whole-sheet/entry `structuredClone`, per-character `TextEncoder` sizing, per-op device-path stringify, per-section-item version queries, O(n^2) budget eviction, sequential page-mirror writes, and uncoalesced file/texture/podcast/clip/paper loads.

Undo: revert the commit; the budgets and wire shapes are unchanged, so reverting restores the earlier loading paths without a state migration.
