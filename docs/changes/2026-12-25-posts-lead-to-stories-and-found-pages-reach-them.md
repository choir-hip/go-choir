---
date: 2026-12-25
title: a post can lead to a story, and a found page reaches the event that asked
class: orange
---
What: When the Paper searches for a second outlet, the page it finds is now
offered the event the search was for. Found pages are filed before new searches
start. A post on Bluesky or Mastodon can start one search, and a story opens only
if that search finds two independent outlets. The post itself counts as none.
An untitled post's opening words name its event.

Why: On the live Paper 60 of 62 found pages were filed as new events and one
flush waited seven minutes behind new searches. Two thirds of events were led by
posts and never searched. Record:
[the problem](../problems/paper-corroboration-reads-the-wrong-page-2026-12-24.md).

Proof: Not proved live. Tests: `corroboration_lead_test.go`. Claims:
`20261225T0010Z-found-pages-join-the-event-that-asked` and
`20261225T0011Z-paper-publishes-three-times-as-many-stories`.

Replaced: Posts were parked as `not_promising`; each finished search started
its own routing pass.

Undo: Revert the commit. No stored format changes: old attempts keep their
purpose, and lead attempts are ignored by the older code.
