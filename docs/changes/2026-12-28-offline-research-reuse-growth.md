---
date: 2026-12-28
title: Append research reuse history in offline checkpoints
class: orange
---

What: The disposable newsroom writes engine delta v2. When only paired
requests and reuses grow, it stores the additions and a digest of the
previous run. Recovery checks the base before advancing the snapshot.
It reads v1 replacements too. No production reader or writer is activated.

Why: Each reuse copied every earlier request and reuse into the journal.

Proof: [Serialized delta measurements](../evidence/reuse-growth-20261228.log)
for 32 and 64 fixed-width additions fell from 145211 and 537195 bytes to
23722 and 47370. All 27 top-level newsroom tests passed. This measures
serialized engine deltas only. Full prefix comparisons and hashing still
cost time proportional to history. Incident growth and real guest disk
savings remain open.

Replaced: Full upserts for paired appends. Corrections and changes to
other fields still replace the run.

Undo: Revert and recreate disposable fixtures. Older readers reject v2.
