---
id: 20261208T2330Z-source-rows-per-revision-drop-on-the-paper
recorded: 2026-12-08T23:30Z
who: builder N2 (k7-source-refs)
kind: deployed-outcome
p: 0.8
settle_by: 2026-12-15T00:00Z
evidence_source: the paper guest's op counters read by someone other than the author: choir.source_ref plus choir.source_entity object_recorded ops per Texture revision batch, over the 24 hours after commit 2 deploys, against the 28 per revision measured on 2026-12-08
status: open
---
After both commits are deployed to the paper (readers first), Texture turn revisions write on average at most 4 choir.source_ref plus choir.source_entity rows per revision (revisions a replay could change, and those of the owner-editor and update paths, still write rows), a drop of at least 85 percent from about 28, with no "source set of revision ... is unreadable" line in the Texture API logs and the revision API still answering source_refs and source_entity_objects for new revisions.
