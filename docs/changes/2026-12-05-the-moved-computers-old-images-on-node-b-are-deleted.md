---
date: 2026-12-05
title: the moved computers' old images on Node B are deleted
class: black
---
What: the nine `data.img.superseded-<epoch>` files of the five computers that now live on Node A were deleted on Node B, with the five hard links to them left in those VMs' jail folders. Free space on Node B went from 51 GiB to 105 GiB. Nothing else was touched: the paper's image, the credential images and the tombstone folders stay.
Why: Node B was one GiB above the 50 GiB deploy floor, and relieving its disk is what the move to Node A was for. The owner approved the deletion on 2026-12-05 ("Delete them").
Proof: before, the five placements read `node-a`, `placed`, and no Firecracker process for those VMs ran on Node B; after, `df` read 105 GiB and the drill, second test and owner's primary computers and the paper answered 200 through staging.
Replaced: the old images were kept for ever (the mover never deletes them).
Undo: none. A computer moved back to Node B is copied from Node A again.
