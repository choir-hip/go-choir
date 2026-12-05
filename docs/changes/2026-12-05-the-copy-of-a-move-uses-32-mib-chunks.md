---
date: 2026-12-05
title: the copy of a move uses 32 MiB chunks
class: red
---
What: the unit of a cold move's copy is 32 MiB, up from 4 MiB.
Why: each chunk costs the target about 40 ms beyond its bytes (two syncs and a request), even an empty one, so a 32 GiB image holding 4 GiB took 345 s and one holding 24 GiB took about 700 s. The paper's image is 128 GiB holding 82. Record: docs/problems/the-mover-defects-of-the-first-real-moves-cluster-2026-12-05.md.
Proof: none of a gain. Measured after the deploy on the drill computer (32 GiB holding 24): copy 614 s and 659 s, against 673 s and 735 s at 4 MiB, and the image takes 28,960 MiB on the target, up from 24,097. The claim of under 400 s settled false. An image that is mostly empty should copy much faster; that is not measured.
Cost: an empty stretch is skipped only when a whole chunk is empty, so an image whose data is scattered sends more bytes and keeps less of its sparseness on the target than at 4 MiB (a reviewer's point; not measured). Each end holds a few copies of a chunk in memory.
Replaced: 4 MiB chunks.
Undo: revert; both hosts must run the same size before a move.
