---
id: 20261208T2330Z-source-rows-per-revision-drop-on-the-paper
recorded: 2026-12-08T23:30Z
who: builder N2 (k7-source-refs)
kind: deployed-outcome
p: 0.8
settle_by: 2026-12-15T00:00Z
evidence_source: the paper guest's op counters read by someone other than the author: choir.source_ref plus choir.source_entity object_recorded ops per Texture revision batch, over the 24 hours after commit 2 deploys, against the 28 per revision measured on 2026-12-08
status: settled
settled: 2026-12-23T05:17Z
outcome: false
evidence: live Paper VM count on 2026-12-23 (settled past 2026-12-15 settle_by): choir.source_ref grew from 884,781 on 2026-11-24 to 3,831,239 rows on 2026-12-23 (4.33x over 29 days, straddling the 2026-12-09 deploy, about 16-20 GiB). Code inspection shows internal/store/texture_source_set_safety.go:66 rejected every leaf containing obj: or edge:, while every Autopaper revision carries obj:choir.web_capture:<owner>:key-<hex> capture ids, inferring that turn revisions stayed on the fallback row writer rather than achieving the predicted >=85 percent drop; exact post-deploy rows/revision and non-turn writer share remain unmeasured.
brier: 0.64
---
After both commits are deployed to the paper (readers first), Texture turn revisions write on average at most 4 choir.source_ref plus choir.source_entity rows per revision (revisions a replay could change, and those of the owner-editor and update paths, still write rows), a drop of at least 85 percent from about 28, with no "source set of revision ... is unreadable" line in the Texture API logs and the revision API still answering source_refs and source_entity_objects for new revisions.
