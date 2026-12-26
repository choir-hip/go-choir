---
date: 2026-12-26
title: Research can read and cite featured podcast passages near a story
class: orange
---
What: CorpusNear shares one query vector across captures, stories and featured
podcast passages. Desk protocol 28.1.0 exposes a timestamped reference and
excerpt for each matching episode. Research includes up to six distinct shows
in a world_untrusted section under the digest's existing deadline and budget.
The opening log records digest_podcasts.

Why: Research can use a speaker's own words as source material and follow the
reference back to the transcript without fetching a web page.

Proof: Not proved on staging. Claim 20261226T0927Z-podcast-passages-in-research
counts Paper openings with podcast excerpts after deployment. Local tests cover
vector reuse, live visibility, missing tables, byte cuts, cell access, framing,
deduplication and failure isolation.

Replaced: CorpusNear returned only captures and stories. The digest ended with
nearby captures even when the graph held relevant transcripts.

Undo: Revert this change before landing. After landing, restore the prior reader
and digest behavior while retaining published protocol locks. The vector index
and existing podcast citations need no migration.
