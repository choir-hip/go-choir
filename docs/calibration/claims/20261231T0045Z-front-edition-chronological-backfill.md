---
id: 20261231T0045Z-front-edition-chronological-backfill
recorded: 2026-12-31T00:45Z
who: gemini-4-neon
kind: landing
p: 0.90
settle_by: 2027-01-01T00:45Z
evidence_source: GitHub Actions CI run plus live staging GET https://choir.news/api/platform/publications/front?limit=30 returning 30 stories (ranked front_edition entries at positions 1..k followed by unranked chronological tail) and scripts/check-live-paper-health exit 0
status: open
---
Backfilling recent unexcluded public stories below committed Front and Beat
editions in listFrontEdition will pass CI, restore https://choir.news/ Front
page from 2 stories to a full 30-story paginated list with ranked edition
stories pinned at the top, and keep scripts/check-live-paper-health exit 0.
