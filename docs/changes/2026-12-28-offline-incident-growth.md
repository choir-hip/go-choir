---
date: 2026-12-28
title: Store changed incident fields in the disposable newsroom journal
class: orange
---

What: Desk delta v2 records current scalar fields, changes to each set,
and per-list additions or replacements. It checks the previous incident
digest before applying changes. Desk and front readers reject unknown
tagged schemas. Untagged baselines and v1 updates remain readable.

Why: A continuing story copied its entire incident history on each change.

Proof: [The fixture](../evidence/incident-growth-20261228.log) grew from
19298 to 38690 serialized bytes when doubling from 32 to 64 updates.
Previously it grew from 76121 to 277145. Replay also covered a deletion,
a cleared list, a wrong base and a v1 replacement. All 29 top-level
newsroom tests passed. Rewriting an entire list still costs its size.
No disk, CPU, live guest or production recovery claim.

Replaced: Full upserts for changed incidents. New incidents retain them.

Undo: Revert and recreate the disposable stores. Never downgrade in
place. Older desk readers can mistake unfamiliar deltas for baselines.
