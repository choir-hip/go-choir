---
date: 2026-12-31
title: K27 Front selectivity and prominence-ranked backfill
class: orange
---
What: Beats rank eligible stories locally and reserve Front nominations for
developments of broad interest. Front can omit niche items. Its brief filters
retired and nested Beat nominations and previous entries while retaining the
predecessor edition ID. Below legacy global Front pins, the first backfill
page ranks recent candidates by prominence, with promotions last and ties in
publication order. The cursor preserves displaced stories across score changes.

Why: At 14:36–14:43 UTC on December 31 the legacy edition
`edition-2026-12-31T1304Z-front-08` had one pin. ReactOS and GNU Hurd
updates filled the next two slots ahead of higher-prominence reporting.
Front also received retired Beat records that could no longer supply valid pins.

Proof: Not proved on staging. Local regressions cover the prompts, a retired
Delfi report, predecessor continuity, promo placement and traversal after a
score change. Editorial judgment and the cost of reading the larger candidate
window still need live verification.

Replaced: Unfiltered prior entries and Beat briefs at cutover, and newest-first
selection for the first legacy Front backfill page. Ranked pins, living Desk
Textures, section tails and later chronological pages retain their order.

Undo: Revert this commit. No stored edition changes. Restart pagination from
the first page after rollback because older readers ignore the new cursor data.
