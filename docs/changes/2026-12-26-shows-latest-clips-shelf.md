---
date: 2026-12-26
title: Latest Clips in Shows
class: orange
---
What: Shows → Latest displays up to twelve public clips in the newest successful
whole-set answer's order under All and Podcasts. Omitted clips, show fetches,
story-route fetches and remembered rows stay cached for playback without
joining or reordering the shelf; an empty answer clears the shelf and a failed,
malformed or older late answer leaves the last successful membership and cache
rows alone, as does a late answer after `forget()`. Returning to Shows → Latest
on the same tick (or after a let-go refusal) asks again once; a same-page redraw
after a server failure still waits for a retry tick or return. Waiting answers
on one completed whole-set ask all await that flight's single replacement
(never a duplicate fetch, loop, another generation's flight or stale merge);
`forget()` and account changes drop an in-flight answer and its waiters. Each row offers
Play, Queue and Open episode. Read story opens the linked publication from the
shelf or a show page only when the row has a public story route and a
non-whitespace title (titles are trimmed). Rows without a story title show the
episode instead. Actions wrap on narrow screens.

Why: Listeners can discover clips before following a show and go straight from
a quote to its episode or story. The follow prompt stays hidden while clips
are available. Keeping membership apart from the cache prevents clips dropped
by a rotated server answer from crowding fresh rows out of the shelf. A failed
or let-go first ask must not leave the shelf empty for the whole tick.

Proof: `cd mobile/AutoradioLab && bun test clips.test.ts clip-play.test.ts radio-runtime.test.ts content-speedups.test.ts account.test.ts radio-writer.test.ts` -> 299 pass, 0 fail, 1611 expect() calls (2.38s), including F1–F8 for membership, order, cache retention, empty, failed and late answers, `forget()`, and Read story gating, F9–F12 for same-tick return after failure, let-go refusal, shared-flight let-go retry, and whitespace story titles, and F13–F18 for two three-caller shared replacement races (let-go refusal and retry-tick failure, deferred replacement with exactly two fetches), terminal refusal/failure and same-page failure policy, and `forget()`/account drop without stale merge, join or `asked`. Committed shared Exact Web contract proof `mobile/AutoradioLab/shows-latest-clips.test.contract` (393 × 852, first podcast fixture clip linked to the valid `/pub/texture/news` route) covers the shelf, All/Podcasts/YouTube filters, Read story to `pub:/pub/texture/news` and Open episode: `/usr/bin/lockf -k -t 7200 "$HOME/.cache/autoradio-mac-build.lock" mobile/scripts/exact.sh test web shows-latest-clips.test.contract` -> 2 passed, 0 failed. `/usr/bin/lockf -k -t 7200 "$HOME/.cache/autoradio-mac-build.lock" mobile/scripts/exact.sh contract build app.contract --json --errors-only` returned `[]` (exit 0). `scripts/check-entries` ok and `scripts/check-doc-standing --base origin/main` 425 Standing lines ok. Device and deployed web playback remain unproved under claim 20261226T0926Z-shows-latest-clips-shelf.

Replaced: Latest previously offered podcast episodes only from followed shows.
The new shelf reuses the story reader's public clip request and cache, and the
existing player handles clips and the episode fallback.

Undo: Revert the shelf commit and rebuild the affected clients. No server or
stored data changes are needed.
