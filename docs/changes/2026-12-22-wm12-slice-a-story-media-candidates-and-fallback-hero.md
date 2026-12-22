---
date: 2026-12-22
title: story pictures from the object graph, a "File photo" hero and a collection in Sources
class: orange
---
What: a new `story_media_candidates` table links each Autopaper story version
to license-clear Commons pictures of its central entities and near its text in
the image corpus. Front rows and story reads serve the first as `image_url`
("File photo") when nothing else is attached, story reads list the collection
as `media_candidates`, and Sources shows it on web and Exact. A Wikidata class
item (P279) no longer supplies any entity picture.

Why: no story on the live front page had a picture. Publishing only carried an
image forward, AI artwork is off, and entity and corpus images were not wired
to publications. See
[the design](../design/wm12-webxtract-and-story-image-graph-2026-12-22.md).

Proof: not proved on staging yet. Failure-list tests in
`internal/platform/story_media_test.go`, a web Sources spec and Exact reader
tests. How many live stories get a picture is not measured.

Replaced: front and story reads taking the publication attachment alone.
Distribution drafts still take only an attachment.

Undo: revert the commit. The table is additive and an older binary ignores it.
