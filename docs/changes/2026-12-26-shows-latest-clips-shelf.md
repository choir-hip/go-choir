---
date: 2026-12-26
title: Latest Clips in Shows
class: orange
---
What: Shows → Latest displays up to twelve public clips in rank order under All
and Podcasts. Each row offers Play, Queue and Open episode. Read story opens the
linked publication from the shelf or a show page. Rows without a story title
show the episode instead. Actions wrap on narrow screens.

Why: Listeners can discover clips before following a show and go straight from
a quote to its episode or story. The follow prompt stays hidden while clips
are available.

Proof: The four focused Bun suites passed all 237 tests. The shared Exact
contract built successfully. Two local Exact Web checks passed at 393 × 852
with the first podcast fixture clip linked to /pub/texture/news. They opened
Shows from the launcher, checked all three filters and the hidden follow
prompt, and tapped through to the story and episode. Device and deployed
web playback remain unproved under claim 20261226T0926Z-shows-latest-clips-shelf.

Replaced: Latest previously offered podcast episodes only from followed shows.
The new shelf reuses the story reader's public clip request and cache, and the
existing player handles clips and the episode fallback.

Undo: Revert the shelf commit and rebuild the affected clients. No server or
stored data changes are needed.
