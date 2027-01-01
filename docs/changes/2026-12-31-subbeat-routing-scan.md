---
date: 2026-12-31
title: Keep Paper subbeat routing warm across editor writes
class: red
---
What: The guest maintains sparse desk and event keys in og_key_index. The
reader requires both families in one SQLite snapshot and falls back to the
original predicates on distrust. Existing stores backfill through online
validation. The narrow cache applies committed changes by canonical ID,
including removals and writes during a load. Newsroom bootstrap starts the
shared load asynchronously. A router pass stops waiting after its first
failed lookup, with a 250 ms deadline per lookup. Affected events stay
eligible for retry.

Why: On Paper, seven scan timeouts held the router guard during a 37m30s
pass and delayed live event flushes. See the [trace and failure list](../problems/resolve-subbeat-full-table-scan-under-router-guard-2026-12-31.md).

Proof: Local race tests compare warm answers with a cold SQL rebuild and
count one shared load. The analyzed SQLite plan seeks idx_og_key_index_recent,
then headers by canonical ID and bodies by rowid. Live throughput and
first-pass cost remain unproved under claim 20270101T0404Z-subbeat-routing-scan.

Replaced: Whole-cache eviction on editor writes, repeated JSON scans on
trusted stores and five-minute waits per assignment. The protected surfaces
are the derived projection and routing cache. Tape contents, access checks,
custody and assignment rules stay unchanged.

Undo: Revert this commit. Earlier readers ignore the extra derived families.
No canonical data migration is required.
