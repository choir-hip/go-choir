# corpusd's three repeated full scans in Postgres (2026-12-24)

Status: story sweep and both metadata lookups fixed in this change. The story
walk (C) is replaced on 2026-12-25 by one statement that names the version
edges without a vector; the change feed asked for below was not needed
(`corpusd-story-search-returns-nothing-2026-12-25.md`, which also records that
this change broke the story vector search from 13:10Z on 2026-12-24).

## Problem

A profiling pass on 2026-12-24 reported three statements taking CPU on Node B's
`graph` database:

- A. `sweepVectors` story delete (`DELETE FROM vec_story_passages ...`) took
  11% or more of Postgres CPU and matched 0 rows.
- B. Metadata lookups by `source_doc_id` (`image_editorial.go` near line 729)
  and `merged_into` (`publication_merge.go` near line 229) each scanned 5.3M
  `og_objects` rows, usually found nothing, and took about 11% together.
- C. The story walk (`eligibleStoryVersions`, `vector_worker.go` near line 350)
  re-reads all 18.6k publications each pass.

## Evidence (read only on Node B)

`graph` held 5,317,135 `og_objects` rows (18,794 `choir.publication`), 4,147,514
`og_edges` rows (69,048 live `has_policy` edges), 149,838
`vec_story_passages` and 441,700 `vec_captures`.

`EXPLAIN` of the old story delete showed:

```
Delete on vec_story_passages v (cost=0.00..71974711.12 rows=0)
  -> Seq Scan on vec_story_passages v (cost=0.00..71974711.12 rows=131376)
       SubPlan 1 -> Index Scan using og_objects_pkey on og_objects ver
       SubPlan 3 -> Seq Scan on og_objects pub (cost=0.00..898550.44 rows=26393)
       SubPlan 5 -> Nested Loop -> Seq Scan on og_edges pe (cost=0.00..320037.12 rows=69509)
```

`pub` had no index predicate because the publishable check did not name
`object_kind`, and the policy `NOT EXISTS` was decorrelated into a hashed
`SubPlan` over every `has_policy` edge. With `pub.object_kind =
'choir.publication'` and `OFFSET 0` fencing the policy subquery, `EXPLAIN`
shows the publication check through `idx_og_objects_kind_owner` and the policy
check as a per-version `idx_og_edges_from` probe; no `Seq Scan` reaches
`og_objects` or `og_edges`.

`EXPLAIN` of the `source_doc_id` lookup was:

```
Limit (cost=1000.46..45090.73 rows=4)
  -> Gather Merge
       -> Parallel Index Scan Backward using idx_og_objects_updated on og_objects
            Filter: object_kind = 'choir.publication'
              AND ((metadata::jsonb #>> '{source_doc_id}'::text[]) = 'doc-x')
```

and `merged_into` likewise walked `idx_og_objects_updated` with a filter. No
index could serve the metadata equality.

## Belief

The metadata fields need lookup keys. The old key table holds one field per
kind and has one global live switch; adding fields to it while it is live (or
before backfill) would either collide with `publication_id` values or read a
half-filled key as no match. A new field table with a per-field live switch
keeps both old answers and old keys intact. The story sweep's cost was both
the two full scans in its predicate and running it on every pass; scheduling it
hourly or when the publication/version mark changes removes the repetition.

## Not fixed: the incremental story walk (C)

The story walk still re-reads every publication and its `has_version` edges
when the mark moves (a new story or version moves it). A small change cannot
make it incremental and keep the answers exact:

- A minor version update deliberately leaves the publication's `updated_at`
  unchanged (`docs/changes/2026-12-22-story-version-churn-control-and-reversible-merge.md`),
  so publication timestamps cannot select changed publications.
- Withdrawals, tombstones, route changes and policy object edits touch
  publications, versions, policy objects and edges, not one timestamped table.
- A has_version edge is a separate row; selecting changed edges needs an index
  on edge kind and creation/update time over 4.1M edges, and still misses
  tombstoned/deleted rows.

What it would take: a durable per-publication version list or a dirty set
written in the same transactions as publication/version/policy/edge writes (or
triggers/FKs that record changed publication ids), drained in batches and
reconciled against the full walk on restart/backfill. Until then the walk stays
as it is; it is one set of reads on a mark change, not a per-pass sweep.

## Remaining error

- Not proved on staging or Node B after deploy; the local tests and read-only
  EXPLAIN above are the proof so far. Claim
  `20261224T0708Z-corpusd-pg-scans-use-indexes` states the deployed result.
- The capture sweep still runs on every pass; it was not named in the
  2026-12-24 profile as a full scan (it probes `vec_captures` by key), and is
  unchanged here.
- The story walk stays O(publications + edges) when its mark moves; see above.
- The policy subquery's `OFFSET 0` is a planner fence: removing it returns to
  the hashed full-edge scan even though the answers are unchanged.
