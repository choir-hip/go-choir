---
date: 2026-12-31
title: Show relative version timestamps on stories, categories, and Paper front page
class: orange
---
Why: Readers could see a story's version number and calendar date in Story Viewer, but could not tell at a glance how long it had been since the last version of a story, a category edition, or the Autopaper front page.

What:
- Exposed `edition_published_at` on `FrontPage` in both the production desk serving path (`internal/platform/desk_texture.go`: `DeskTexture.PublishedAt` from `pin.vm.PublishedAt` -> `deskPage`) and legacy `listFrontEdition` (`internal/platform/publication_front.go`), verified in `internal/platform/desk_texture_test.go` and `internal/platform/front_edition_test.go`.
- Added `formatRelativeAge`, `editionVersionLabel`, `paperFreshness`, and `StoryNav.publishedAge` in `mobile/Autoradio3/reader-nav.ts` (exported through `mobile/Autoradio3/app.ts` as `paperTimestamps` and `storyNavigation`) with unit tests in `mobile/Autoradio3/reader-nav.test.ts`.
- Rendered relative age right next to the version number in `mobile/Autoradio3/app.contract`:
  - Story Viewer heading & versions sheet: `Version N of M · <age> · <date>`
  - Autopaper front page & category header (`paper-edition-meta`): `Front page · vN · <age>` / `<Category> · vN · <age>` (showing `vN` when `edition_id` carries a `-v<N>` version suffix and omitting `vN` on unversioned/legacy beat IDs, using `listingFeed`'s `edition_published_at` with fallback to the newest visible story's `updated_at`)
  - Autopaper story cards (`paper-meta-N`): `vN · <age>` rendered cleanly below `paper-read-N` so `story-layout-N` (and desktop lead-story 2×2 grid / Playwright assertions) stay unchanged
  - Refreshing once per minute while Paper or Story Viewer is open and visible (`0 Hz` when closed or hidden).

Replaced: Date-only version heading in Story Viewer and unversioned/undated Paper front, category, and story cards.

Proof: `go test -count=1 ./internal/platform -run TestFrontEdition`, `bun test mobile/Autoradio3/`, `mobile/Autoradio3/check-mobile.sh`, repo gates, Web Playwright checks, and TestFlight 1.3 (520282).

Undo: `git revert` this commit.
