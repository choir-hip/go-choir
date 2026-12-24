---
date: 2026-12-24
title: corpusd story sweep and publication metadata lookups use indexes instead of full scans
class: orange
---
What: `vecStoryEligibleSQL` now names `pub.object_kind = 'choir.publication'`
and fences the policy `NOT EXISTS` with `OFFSET 0`, so the story-vector sweep
DELETE probes publications through `idx_og_objects_kind_owner` and policy
edges through `idx_og_edges_from` instead of sequentially scanning `og_objects`
and `og_edges`. The story sweep runs only on a fresh process, hourly, or when
the publication/version mark changed; the capture sweep still runs every pass.
`choir.publication` gains `source_doc_id` and `merged_into` lookup keys in a
new `og_lookup_field_keys` table (with `og_lookup_keys` left as the primary
field's table), written in the same transaction as object writes and deleted
with the object. Each extra field is backfilled in bounded, locked-per-batch,
restartable pages and switched live only after its whole backfill completes;
before and during the backfill its lookups use the JSON comparison, never a
half-filled key read as no match. The incremental story walk was not changed;
what it would take is recorded in
[docs/problems/corpusd-three-repeated-full-scans-2026-12-24.md](../problems/corpusd-three-repeated-full-scans-2026-12-24.md).

Why: A 2026-12-24 profile on Node B reported the story sweep delete using 11%+
of Postgres CPU for 0 rows, and the `source_doc_id` and `merged_into` metadata
lookups scanning 5.3M rows about 11% together. Read-only EXPLAIN on Node B
showed `Seq Scan on og_objects pub`, `Seq Scan on og_edges pe`, and two
parallel index scans of `idx_og_objects_updated` filtered by JSON equality.

Proof: New failure-first tests in `internal/platform/lookup_key_fields_test.go`
and `internal/platform/vector_sweep_scans_test.go`: field lookup answers equal
the JSON scan before/during/after backfill (strings, numbers, 255-rune prefix
collisions, missing/null, updates, deletes), interrupted batch backfill resumes
and does not mark a field live, writes proceed while a batch boundary is paused,
field key seeks/pages use `og_lookup_field_keys_pkey`, the story sweep DELETE
plans through indexes without `Seq Scan` on `og_objects`/`og_edges`, the new
predicate deletes the same rows as the old predicate on every eligibility case,
and scheduling skips within the hour while running on a changed mark.
`GOFLAGS=-mod=mod go test ./internal/platform` (targeted suite) passes; not
proved on staging or Node B yet.

Replaced: the old story sweep predicate and every-pass story sweep; the
implicit "one metadata field per kind" assumption in `og_lookup_keys`.

Undo: revert this commit. The extra `og_lookup_field_keys` table is harmless to
an older binary, which ignores it and falls back to its JSON scan.
