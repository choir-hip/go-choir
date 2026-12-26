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
rows alone, as does a late answer after `forget()`. Each row offers Play, Queue
and Open episode. Read story opens the linked publication from the shelf or a
show page only when the row has a public story route and a title. Rows without
a story title show the episode instead. Actions wrap on narrow screens.

Why: Listeners can discover clips before following a show and go straight from
a quote to its episode or story. The follow prompt stays hidden while clips
are available. Keeping membership apart from the cache prevents clips dropped
by a rotated server answer from crowding fresh rows out of the shelf.

Proof: `cd mobile/AutoradioLab && bun test clips.test.ts clip-play.test.ts radio-runtime.test.ts content-speedups.test.ts account.test.ts radio-writer.test.ts` -> 289 pass, 0 fail, 1548 expect() calls (2.30s), including F1–F8 for membership, order, cache retention, empty, failed and late answers, `forget()`, and Read story gating. `python3 -I mobile/scripts/gen-exact-interface.py` regenerated `mobile/exact-package/exact.json` with only `HearItRow.readStory` added, no unrelated drift. `/usr/bin/lockf -k -t 7200 "$HOME/.cache/autoradio-mac-build.lock" mobile/scripts/exact.sh contract build app.contract --json --errors-only` returned `[]` (exit 0). Two local Exact Web checks passed earlier at 393 × 852 with the first podcast fixture clip linked to /pub/texture/news: they opened Shows from the launcher, checked all three filters and the hidden follow prompt, and tapped through to the story and episode. Device and deployed web playback remain unproved under claim 20261226T0926Z-shows-latest-clips-shelf.

Replaced: Latest previously offered podcast episodes only from followed shows.
The new shelf reuses the story reader's public clip request and cache, and the
existing player handles clips and the episode fallback.

Undo: Revert the shelf commit and rebuild the affected clients. No server or
stored data changes are needed.
