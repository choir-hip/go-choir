---
date: 2026-12-31
title: K23 C3b retires archived Paper objects with empty versions
class: red
---
What: Retirement accepts an explicit empty version and still compares it
and the content hash exactly. Missing, null, padded and invalid UTF-8
versions fail decoding or validation. Export reports list nonempty
`pack_ids` in processing order, including verified dry runs and skips.
Each batch of up to 256 objects can reclaim up to 1,024 pages (4 MiB
at 4 KiB per page), stopping when the free list empties.

Why: The Paper canary failed at item zero. All four sampled kinds used
empty versions. Operators need the pack digest for the apply command.

Proof: Local regressions cover planning, digest reporting, stale versions
and hashes, derived keys, tape replay and offline recovery. Live savings
and Paper health remain unproved under claim
20261231T0320Z-k23-c3b-cold-pack-retire-live-canary.

Replaced: The projection required a nonempty version, reports contained
only totals and each batch reclaimed at most 256 pages.

Undo: Stop submissions and revert before any empty-version append.
After an append, retain empty-version replay support when reverting the
other changes. Recover retired rows from the verified archive offline.
