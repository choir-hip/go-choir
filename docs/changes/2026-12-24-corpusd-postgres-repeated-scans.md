---
date: 2026-12-24
title: corpusd story sweep and publication metadata lookups use indexes instead of full scans
class: orange
---
What: `vecStoryEligibleSQL` now names `pub.object_kind = 'choir.publication'`
and fences the policy `NOT EXISTS` with `OFFSET 0`, so the story-vector sweep
DELETE probes publications through `idx_og_objects_kind_owner` and policy
edges through `idx_og_edges_from` instead of sequentially scanning `og_objects`
and `og_edges`; the same predicate is reused by vector search, related-story
and corpus story queries, so those queries get the same fenced probe plan. The
story sweep runs only on a fresh process, hourly, or when the
publication/version mark changed; the capture sweep still runs every pass,
including when the story mark cannot be read (a story-mark error fails the
pass after the capture sweep). `choir.publication` gains `source_doc_id` and
`merged_into` lookup keys in a new `og_lookup_field_keys` table (with
`og_lookup_keys` left as the primary field's table), written in the same
transaction as object writes and deleted with the object in that same
transaction (`DeleteObject` commits the object and both key tables together).
Each key backfill reads a primary-key range page of `obj:<kind>:` ..
`obj:<kind>;` without any row lock; the page query seeks `og_objects_pkey`
under both generic and custom prepared plans, and its kind test is written as
`(object_kind || '')` so no expression on `object_kind` can use the kind
index. Only objects whose key is missing or wrong are then locked and re-read
by primary key in short transactions, and matching rows take no lock and no
write. Each extra field is switched live only after its whole backfill
completes; before and during the backfill its lookups use the JSON
comparison, never a half-filled key read as no match. A retry never clears a
live flag and backfills only unfinished kinds/fields. JSON lookup values use
PostgreSQL's `json` text form (raw number spelling and object/array text),
matching the Go key form; a value holding NUL is refused in both. The
incremental story walk was not changed; what it would take is recorded in
[docs/problems/corpusd-three-repeated-full-scans-2026-12-24.md](../problems/corpusd-three-repeated-full-scans-2026-12-24.md).

Why: A 2026-12-24 profile on Node B reported the story sweep delete using 11%+
of Postgres CPU for 0 rows, and the `source_doc_id` and `merged_into` metadata
lookups scanning 5.3M rows about 11% together. Read-only EXPLAIN on Node B
showed `Seq Scan on og_objects pub`, `Seq Scan on og_edges pe`, and two
parallel index scans of `idx_og_objects_updated` filtered by JSON equality.
A prepared backfill statement's generic plan walked the kind index and sorted
the whole kind; locking every page row with `FOR SHARE` dirtied every heap
page (up to ~2.4 GB of WAL on Node B's registered objects).

Proof: New failure-first tests in `internal/platform/lookup_key_fields_test.go`,
`internal/platform/vector_sweep_scans_test.go` and
`internal/platform/corpusd_review_fixes_test.go`: field lookup answers equal
the JSON scan before/during/after backfill (strings, numbers, raw object/
number JSON forms, 255-rune prefix collisions, missing/null, updates,
deletes, NUL refusal), interrupted batch backfill resumes without clearing
live flags or redoing completed fields, pages do not lock matching rows and
re-read candidate rows under lock when a writer races between scan and
repair, writes proceed while a batch boundary is paused, the backfill page
EXPLAINs through `og_objects_pkey` without a sort under both
`plan_cache_mode = force_generic_plan` and `force_custom_plan` while the old
text fails that check, `DeleteObject` does not expose the object without its
key while a key lock is held, field key seeks/pages use
`og_lookup_field_keys_pkey`, the story sweep DELETE plans through indexes
without `Seq Scan` on `og_objects`/`og_edges`, the new predicate deletes the
same rows as the old predicate on every eligibility case, scheduling skips
within the hour while running on a changed mark, and a story-mark error still
runs the capture sweep. `GOFLAGS=-mod=readonly go test ./internal/platform`
passes uncached. On Node B at 13:20Z on 2026-12-24, ten minutes after the first start
on it (`14985165c`), all 18,795 publications had a `source_doc_id` key, keyed
lookups took 0.3 to 2 ms and the log had no database error. Its effect on
Postgres's CPU is not measured.

Limits: metadata of a keyed kind that is not a JSON object, or a key value
holding a NUL, is refused when written. One such row already stored would keep
every keyed lookup on its old JSON scan; a read-only count on Node B on
2026-12-24 found none in 1.46 million rows. A policy edit or a withdrawal that
moves no count or newest time waits for the hourly story sweep.

Replaced: the old story sweep predicate and every-pass story sweep; the
implicit "one metadata field per kind" assumption in `og_lookup_keys`; the
locked-page backfill and the two-commit object/key delete.

Undo: revert this commit. The extra `og_lookup_field_keys` table is harmless to
an older binary, which ignores it and falls back to its JSON scan.
