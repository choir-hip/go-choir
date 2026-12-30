---
date: 2026-12-30
title: K23 Z2b visits large object kinds first during online body compression
class: red
---
Why: Paper at eb45275bc2e3 reportedly stayed at 25,809 compressed rows
for over ten minutes. Z2 paged and checkpointed every 200 headers even
inside excluded kinds. The count alone cannot distinguish slow scanning
from a blocked worker.

Failure cases: Discovery walks every excluded header, scans miss the kind
index, small kinds go first, a legacy cursor skips work, a restart loses
position within or between kinds, idle pages churn the cursor file, or
physical compression changes the logical SQLite witness.

What: Seek past each distinct kind with the existing kind and ID index.
Skip the nine SQL JSON kinds. Visit texture revisions, source refs, source
entities and run memory first, then other kinds in lexical order. Keep the
200-header and 4 MiB plus one body read bounds, guarded 50-row transactions,
ninefold writer and vacuum pauses and 256-page vacuum bound. Log the kind
alongside cumulative savings.

Replaced: The global ID cursor becomes kind, NUL, then ID. A legacy ID
or missing kind restarts discovery. Save after a changed page, at a kind
boundary and every 20 idle pages. Idle reads yield for their elapsed time
up to 10 ms. Losing the hint repeats guarded work. New kinds arriving
mid-pass use the existing write-time encoder.

Proof: SQLite EXPLAIN reports covering index searches on
idx_og_objects_kind_id for both discovery and paging. Local Nix Go 1.26.10
uncached tests resumed after 200 of 256 rows and shrank the checkpointed
fixture from 6,070,272 to 823,296 bytes. A legacy cursor restarted at
texture revisions ahead of 10,000 excluded headers. All six eligible
kinds resumed in order across boundaries. Both SQLiteStateExtractor
comparisons had zero differences. The first idle checkpoint was at
4,000 headers. See claim 20261230T1258Z-k23-z2b-kind-compactor. Live throughput,
savings and writer latency remain unproved.

Undo: Revert to K23-Z2 and remove state.db.zstd-cursor while the worker
is stopped so its global walk starts fresh. Both versions read the same
frames. No schema change.
