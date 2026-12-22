---
date: 2026-12-22
title: /health reads from the read pool; two full scans indexed
class: orange
---
What: `Store.Head`, the pending-mutation count, the self-development operation
reads and the other read-only store lookups use the WAL read pool instead of
the one write connection. A partial index serves the pending count, and the
redrive-family read is two primary-key seeks.

Why: the Paper VM's `/health` still answered `store_stalled` after three rounds
of read-load fixes: its probes queued on the write connection, and two queries
walked all history. See
[the problem record](../problems/paper-store-stalled-health-on-write-conn-and-unindexed-scans-2026-12-22.md).

Proof: failure-first tests for both query plans and for `/health`'s reads under
a held write connection, red before the change. Not proved on staging or the
live Paper VM.

Replaced: health and lookup reads on the write handle; the `OR`/`LIKE`
redrive-family query. A held write connection alone no longer makes `/health`
answer 503; a stalled read side still does.

Undo: revert the commit. The extra index is harmless to an older binary.
