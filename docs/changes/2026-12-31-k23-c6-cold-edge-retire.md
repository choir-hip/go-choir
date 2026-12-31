---
date: 2026-12-31
title: Retire orphan and unused WorldMachine edges through the guest tape
class: red
---
Standing: built | kind: happened | settled-by: local regression tests, Paper proof pending

Failure list before implementation

- Malformed, unordered, oversized, V1 or cross-computer batches enter the tape.
- A stale scan deletes a live pair or a kind outside the four WorldMachine kinds.
- Live apply and replay differ, or retirement invalidates warm story and WorldMachine caches.
- A spoofed guest request, invalid later batch or dry run causes an append.
- A host scan includes young edges, leaks headers to a public address or miscounts chunks.

Why: Paper reported 6.67 million edges with 3.42 GB of payload. Object
retirement leaves edges behind. The recoverable fraction is unmeasured.

What: The host scans a read-only reflink in edge ID order and sends batches
to the host-only guest route. Dry runs validate at the guest without writing.
The V2 cold_edge_retire operation checks each named row in the projection
transaction. Orphan mode requires a missing endpoint. The wm_unused scan
requires at least seven days of age. Only the kind is checked on replay.
The guest attempts bounded page reclamation after each durable batch.

WorldMachine writes wm_mentions, wm_joins, wm_backs and wm_cites but builds
its snapshot from objects. Guest Texture joins use document_revision. Generic
migration, replay validation and residue export can inspect edges of any kind.
A later residue export will omit retired rows. Original writes remain on tape.
Use a fresh scan because an edge can be rewritten after selection.

Replaced: Previously all these edges remained in the working graph.

Proof: Local tests cover strict envelopes, replay witnesses, cache generations,
host identity, dry runs, age and batch limits. CI and live savings remain open
under claim 20261231T0710Z-k23-c6-cold-edge-retire.

Undo: Before the first append revert the change while retaining epoch 139.
After an append stop the host command and retain the V2 reader. To restore
edges reconstruct the pre-retirement graph offline from tape and reconcile
later writes before issuing compensating edge writes. Reverting alone cannot
restore rows.
