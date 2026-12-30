---
date: 2026-12-30
title: K23 Z2 compresses new object bodies and compacts existing SQLite rows online
class: red
---
What: Direct and prepared object writes and vocabulary rewrites encode the
body after binding logical header fields. The nine SQL JSON kinds from the
[Z1 audit](2026-12-30-k23-z1-body.md) stay plain. The online worker starts
with derived-key validation after runtime startup. It visits 200 headers at
a time on the read pool, stops at 4 MiB plus at most one final body, closes
the snapshot and encodes before taking the writer. It skips legacy TEXT,
NULL, frames and bodies outside the codec bounds. A replacement must still
match the row ID, canonical ID, kind and exact original BLOB.

Why: Repetitive JSON occupies overflow pages in the Paper store. Rewriting
the whole database needs extra disk and interrupts writers. Transactions
update at most 50 rows. A changed page triggers up to 256 pages of incremental
vacuum on incremental files with free pages. At the head the worker drains
remaining pages until no progress. Each batch and vacuum yields nine times
its elapsed time. WAL checkpoints make the shrink visible on disk.

Proof: Local Nix Go 1.26.10, claim 20261230T1118Z-k23-z2. TestBodyCompactionResume
reloaded progress after 200 of 256 rows and measured 6,070,272 to 823,296
bytes after checkpoint. All bodies and the full SQLite witness matched
across plain, newly encoded and compacted representations. TestBodyCompactionGuardAndExclusions
covers a stale update, legacy TEXT and SQL JSON exclusions. Live savings,
throughput and writer latency remain unproved.

Replaced: Plain body writes and no online backfill. The local file
state.db.zstd-cursor holds the last visited canonical ID, atomically replaced
after successful pages. SQLiteStateExtractor only sees the database. A lost
file repeats guarded work. After replacing the database with an older copy,
remove a stale cursor to revisit earlier IDs. No DDL or tape changes.

Undo: Revert Z2 to Z1. Its readers understand existing frames. Older
readers require restoring plain bodies first.
