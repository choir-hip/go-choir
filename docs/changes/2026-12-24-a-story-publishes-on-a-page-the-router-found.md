---
date: 2026-12-24
title: a new story publishes when its second outlet is a page the router's search found
class: red
---
What: the publish-auto admission traces a story the host's Capture Router opened
through the stored records of the captures its opening Cast names, not through
poll arrival records (`routerCastSources`). Each record is read again and must
pass the check the router made before it opened the story: labels served, well
formed, none owner-private. It must also name its source. One failure or failed
read refuses the publish and ends the walk; nothing is remembered. A story any
other author opened is traced through arrival records, as before.

The check is as strong as the labels captures are stored with. Nothing labels a
web capture today unless its writer does, so a page nothing labelled counts as
public. New exposure: a page reachable by its address alone, such as an unlisted
share link someone gives a Research desk, can now be named by a story that
publishes. Before, its missing arrival record refused that story.

Also changed by the same walk: such a story's prominence forecasts lose the
capture, document, evidence and story labels, like every other publish-auto
story's (`wmProminenceProvenanceLabels`).

Why: a page the router's search or a Research read captured has no arrival
record, so every story that needed one for its second outlet was refused, and
the Paper made no first publication
(docs/problems/no-new-story-publishes-when-its-second-outlet-came-from-search-2026-12-24.md).

Proof: `TestARouterStoryOnACaptureItsSearchFoundIsAdmitted`, failing first,
through `openStoryFromRouter` and the real gate. It also pins the refusals, for a
searched page and for a polled one that has an arrival record. Not proved on
staging; claim 20261224T1018Z-router-stories-publish-for-the-first-time.

Known gaps: only the opening Cast's captures are walked, so captures fed later
are checked by the router when it feeds them and not again here (as before). Each
read is bounded at 20 s, with no bound on the whole walk, which also runs at each
prominence write. A story already held publishes only on its next
revision.

Replaced: arrival records as the way to trace a router story's captures.

Undo: revert the commit. Nothing stored changes.
