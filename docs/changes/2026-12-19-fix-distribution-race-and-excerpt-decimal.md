---
date: 2026-12-19
title: Fix distribution draft image race and decimal/abbreviation citation excerpt truncation
class: orange
---
What: `createDistributionDraftFromResolvedSource` now prefers a ready publication image attachment for a `texture_story` source, and when an idempotent create returns an editable draft whose source or cuts still lack an image while the publication version now has a ready image, it refreshes the draft through `EditDraft` (advancing the version/hash so adoption stays honest). Citation excerpt/title sentence splitting now shares `citationSplitSentences`, leaving decimal numbers, domains, ellipses, initials, dotted initialisms and common abbreviations (`Dr.`, `Mr.`, `Mrs.`, `Ms.`, `St.`, `Inc.`, `Ltd.`, `Corp.`, `No.`, `vs.`, `e.g.`, `i.e.`) intact while splitting real sentence boundaries.
Why: `TestDistributionDraftFlowApprovalAndPublish` raced `PublishTexture`'s async `queueDistributionFromPublication` against the publication image attachment becoming ready: the async draft could be created without an image, then the explicit idempotent create returned that stale draft. `citationTitleFromExcerpt` split on any `.`/`!`/`?`, truncating `2.36 billion` to `2`, and excerpt splitting broke `U.S. officials`/`Dr. Smith` at abbreviation periods.
Proof: `GOFLAGS=-mod=readonly go test -race -count=10 -p 2 ./internal/platform -run TestDistributionDraftFlowApprovalAndPublish` passed 10/10; `GOFLAGS=-mod=readonly go test -count=1 -p 2 ./internal/platform -run 'Reference|Excerpt|Related'` passed, including new regression cases for decimals, abbreviations, domains, ellipses and multi-sentence excerpts.
Replaced: The unguarded idempotent draft return on missing publication artwork and the bare punctuation scan in `citationExcerpt`/`citationTitleFromExcerpt`.
Undo: Revert this commit.
