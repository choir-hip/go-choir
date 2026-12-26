---
date: 2026-12-26
title: Living Show Textures and podcast review targets
class: red
---
What: Featured shows expose a stable show ID. The published podcast read accepts show_id, optional title query q and episode cursor after. It builds a current v2 document with recent clips and catalog excerpts. Takes can target a featured show or an episode using the existing responds_to route.
Why: A listener needs a continuing home for the show even when an episode receives no standalone article.
Proof: Not proved on staging. TestPodcastShowLivingCatalog exercises the corpus read and review targets.
Replaced: The published podcast route previously answered only a clip or bounded transcript request. Both remain available. New takes reject unsupported podcast routes. The Exact programme preserves show and episode references.
Undo: Revert the Show Texture change. No stored episode or transcript migration is required.
