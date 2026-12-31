---
date: 2026-12-31
title: Keep selected stories live in the editor's Texture
class: red
---
What: New Front, category and subbeat index revisions use the stable story
publication ID and bare route for each transclusion. The reporting desk
still identifies the exact public evidence that supported its selection.

Why: An editor opening the link can see corrections without another decision.

Replaced: This replaces a link to the specific revision the desk originally reviewed.

The guest index is an editor workspace. Its quoted excerpt reflects the
decision and is not a live copy of the article. Existing immutable revisions
stay as written. Public resolution and removal of withdrawn stories require
the separate platform read path. The historical builder retains versioned
links for explicit replay.

Proof: TestNewsroomStoryLinks and TestNewsroomBroadsheet failed on versioned links
before the change. Both passed afterward under the race detector alongside
the real worker and recovery checks. The texturedoc package passed.
Staging verification remains open.

Undo: Revert the writer change. Both forms use existing web URL
targets and remain readable across rollback.
