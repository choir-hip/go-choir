---
id: 20261224T0708Z-corpusd-pg-scans-use-indexes
recorded: 2026-12-24T07:08Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: runtime
p: 0.85
settle_by: 2026-12-25T12:00Z
evidence_source: read-only EXPLAIN and SQL counts on Node B's graph Postgres after this commit is deployed to corpusd and restarted, read at least one hour after the lookup backfill completes
status: open
---
On Node B's graph Postgres after deploy and restart: (1) read-only EXPLAIN of
the story-vector sweep DELETE shows no Seq Scan on og_objects or og_edges and
uses an index on publications and a policy-edge index; (2) read-only EXPLAIN of
the `choir.publication` lookups by `source_doc_id` and by `merged_into` shows
`og_lookup_field_keys_pkey` seeking the keys and `og_objects_pkey` reading the
named rows, not a scan of `og_objects`; and (3) `og_lookup_field_keys` has one
row for every `choir.publication` object whose metadata has a non-null
`source_doc_id` and one row for every one whose metadata has a non-null
`merged_into` (the two counts equal those object counts).
