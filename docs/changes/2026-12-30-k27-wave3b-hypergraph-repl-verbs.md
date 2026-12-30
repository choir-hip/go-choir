---
date: 2026-12-30
title: Public claim ledger and concept history in the desk REPL
class: orange
---
What: Desk protocol 31.1.0 adds choir.ClaimLedger and choir.ConceptHistory to
desk.cast.read for Management, Research, Texture, Beat and Front. Capture stays
aggregate-only. Both read the warm snapshot, return warm=false on a miss,
and return at most 25 rows (default 10) within 32 KiB. Results carry world_untrusted.

Why: A desk can now inspect public statements and settlements behind speaker
scores and follow concept evidence counts, shadow Brier deltas and lineage.
A blank selector lists recent settlements or current active and candidate
concepts. The v1 ontology records candidate, active and retired states and a
supersedes link. It has no separate split or merge state.

Proof: Local kernel, manifest, protocol and focused agentcore race tests.
Staging and integrated CI remain unproved.

Replaced: No existing reads. The verbs share the cast action and its grant.
Snapshot misses never initiate a load. Global queries still scan the public
projections of the in-memory events.

Undo: Revert the lane before integration. After release, remove the verbs
with a forward protocol bump and retain historical locks.
