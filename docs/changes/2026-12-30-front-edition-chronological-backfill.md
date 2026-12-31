---
date: 2026-12-30
title: Backfill unranked recent stories below committed Front and Beat editions
class: orange
---

Why: When the first live global `choir.front_edition` (`edition-2026-12-30-front-1`, 2 entries) committed on `choir.news`, `listFrontEdition` returned only those 2 stories with an empty `next_cursor`, severely degrading the Front page while categories without committed editions continued showing 30 stories.

What:
- `internal/platform/publication_front.go`: Extend `listFrontEdition` and `decodeFrontCursor` so committed edition entries always render first in exact committed order (`rank: 1..k`, `is_lead`, committed `prominence`/`beat_slug`/`folded_under`), followed by a bounded deduplicated chronological tail (`rank: 0`, `is_lead: false`) up to `limit` and seamless cursor pagination across the edition-to-tail boundary (including preserving the scan-cap continuation cursor at `frontSectionScanMax` for section editions). Stories in `edition.Entries` (including read-time revoked/restricted/withdrawn pins) and explicit `edition.Omissions` are strictly excluded from the tail on every page. Section editions backfill only stories scored into that section.
- `internal/platform/front_render_record.go`: Record mixed committed-edition + unranked-tail pages under `decider: "front_edition_backfill"` with an explicit rule naming the edition ID, ranked count, and chronological tail count, keeping pure committed editions under `decider: "front_edition"`.
- `internal/platform/front_edition_test.go`: Update edition traversal/revocation assertions for unranked tail presence while proving revoked pins and explicit `Omissions` never leak, and add `TestFrontEditionBackfillPaginationAndOmissions`, `TestFrontEditionMalformedCursorsAndMultiPageTail`, and `TestFrontEditionSectionTailScanCapContinues`.

Replaced: Truncating `GET /api/platform/publications/front` to only `len(edition.Entries)` stories with no chronological continuation.

Proof: not proved on staging yet. Local uncached Nix Go 1.26.10 tests (`./internal/platform` `TestFrontEdition*` + `TestFrontPin*`), repo gates, GitHub Actions CI, and live staging proof (`GET https://choir.news/api/platform/publications/front?limit=30` returning 30 stories with ranked edition entries pinned at top and `scripts/check-live-paper-health` exit 0) pending deploy.

Undo: Revert this commit. Zero DDL, wire-format breakage, or guest-security changes.
