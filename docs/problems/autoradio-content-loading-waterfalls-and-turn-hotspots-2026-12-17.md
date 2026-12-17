# Autoradio content loading waterfalls and Exact turn hotspots (2026-12-17)

Standing: governing | kind: exists | settled-by: Bun measurements in `mobile/AutoradioLab/content-speedups.test.ts` before/after the fix, plus CI Exact tests; the phone's Hermes timings remain unmeasured | note: Bun is not Hermes; counts of clones, writes, queries and fetch waterfall rounds are engine independent

## Problem

K12 A3 was asked to find why Autoradio content loading is slow and why Exact turns overrun the 100 ms turn budget instead of only raising `turnBudgets`. The owner remembered trying and failing to speed up content loading.

## Evidence (measured in Bun, before the fix)

- `runsheet-model.apply()` called `structuredClone(sheet)` on every op: a 318 KiB sheet (50 ended + 1 on air + 20 ahead entries with ~4.3 KiB text) took 0.508 ms/apply and 0.930 ms per `store.place` with 80 `structuredClone` calls in 40 places; a 636 KiB sheet (50+90) took 0.930 ms/apply and 1.813 ms per `store.place` with 110 clones in 40 places (the extra 30 are the ahead-full listener replacement's remove ops). `boundedEntry` also deep-cloned the entry again, and `entryJSONSize` encoded one character at a time with `new TextEncoder().encode(ch)` for an 8 KiB body.
- Forty synchronous placements in one stretch serialized the whole sheet twice (`save()` started a synchronous `JSON.stringify` before deferring to its trailing write).
- `app.ts` called `accountNative()` on every source answer, which made a native `accountStores` call before `settleAccount()` returned its already-held launch result.
- Paper `focus: away` re-read and re-parsed `paper-front.json` (100 stories) on every ask (1.555 ms/call); an error answer was deleted from `kept`, so switching views asked the server again; a category view awaited the front list before asking its section (two waterfall rounds). At launch `focus: away` could compose an empty front while another source (edition picks/cards) started the same front-list read during the held-list disk read.
- Files repeated concurrent folder reads and concurrent recent-file reads (the second recent read saw an empty list while the first read was still on disk); Textures fired duplicate documents+edition request pairs for concurrent asks; podcasts read the library and cached feeds once per concurrent page and ran duplicate identical directory searches; clips `showClips` returned early empty rows to a second concurrent caller; `pagesOpen` ran set save, recent-pages write and native pages mirror sequentially.
- Content sync called `store.has()` as one database query per item (40 version queries for 40 stories); `enforceBudget` rescanned all rows on every eviction (25.9 ms for 1200 items in Bun).
- Reader texture opens waited for the document response before starting the revision list/revision reads, and parsed Texture documents synchronously in one turn; `normalised`/`sentenceEnds`/inline word checks used regex literals inside per-character loops.

## Belief

The largest costs were engine/CPU work that repeats on every op or answer (deep clones, per-character encoding, per-answer native probe, duplicate disk/network reads) and avoidable sequential host awaits (waterfalls), not the network itself. Fixing these removes work rather than hiding it behind larger turn budgets.

## Remaining error

- None of these numbers are on a phone's Hermes engine; the before/after timings in Bun are indicative (a roughly 8x Hermes slowdown is observed in other lanes), while the eliminated work (clone count 0, one stringify/write per stretch, one query per kind, one request per in-flight read) is engine independent.
- `turnBudgets` were NOT raised or lowered: `{ radioHold: 400, radioWrite: 400, accountSignOut: 1000 }` stays as measured on 2026-11-28 in `docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md`. A simulator/phone proof run after this change should confirm that the previously dropped turns now finish under budget (or say what still overruns).
