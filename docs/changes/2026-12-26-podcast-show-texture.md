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

### Red change record (retrospective, 2026-12-26)

- Conjecture delta. A stable show identity and projection over existing corpus
  records should support a searchable show without publishing every episode.
  Test that a new episode appears under the same identity and that delisted
  feeds cannot supply excerpts or new review targets.
- Protected surfaces. Featured-feed visibility, bounded transcript quotations,
  server-resolved take targets and Exact citation identity. The in-memory index
  can miss concurrent writes from another process.
- Evidence class. Lane b904cda508 passed CI 51933974255 and Exact Web
  51933974236. Staging and reader acceptance remain unproved. The earlier
  local Bun failures have no resolution inferred from the green CI run.
- Heresy delta. The show is a computed read over existing records. No new
  canonical writer, stored episode publication or autonomous show agent is
  introduced. A preserved reference alone does not establish navigation.
- Rollback. Revert the projection and citation patches together. Check any
  existing review references before reverting. No corpus migration is needed.
