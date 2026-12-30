---
date: 2026-12-30
title: Choir Desk shows the persistent newsroom and Front edition evidence
class: orange
---
What: The v4 architecture graph follows captures through Research, Texture, Beat and Front to separate section and global exports. The briefing and health views report the Front edition ID, explicit story ranks and distinct Beat IDs with edition evidence from one request for up to 30 stories.

Front edition IDs can contain colons and underscores that v4 reads as URI schemes or Markdown. Either can break both routes. For IDs containing either character, the views report “Front edition committed.” and retain the rank and Beat counts.

Why: The old graph skipped editorial decisions and called a pinned sample the newest stories. The platform currently returns only section IDs and labels. Those cannot establish which sections have committed editions, so the Beat count remains unavailable until the response includes section edition IDs.

Proof: TestChoirDeskNetwork checks graph edges, cue coverage and v4 validation. TestChoirDeskFrontEditions checks the builder and both HTTP routes for valid v4 documents with scheme-like IDs, emphasis, invalid and empty IDs, label-only sections and probe failures. Staging and client rendering are unproved.

Replaced: The six-node walkthrough and eight-story probe. The v4 envelope and routes are unchanged.

Undo: Revert this change to restore the prior bundles and sample size.
