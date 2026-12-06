---
date: 2026-12-06
title: Node A's disk cleared of what it did not need
class: black
---
What: on Node A, three removals. The nix collector deleted 2,474 unreferenced store paths (119 GiB; what its own timer does). Twenty-two guest releases that no VM record named and that were neither the current pair, the previous pair nor the pair the drill computer runs were deleted, leaving six. The four old images that moves away had left for the two test computers were deleted. Free space went from 228 GiB to 357 GiB: 101 from the nix collection (119 by its own count) and 28 from the releases and the images together. The lead had told the owner those two would free about 130 GiB, from their listed sizes; the files share most of their blocks with files that stay (releases are deduplicated against each other, and an old image shares blocks with the image that replaced it), so the sizes overstated what deleting them returns. The same error, smaller, was made on Node B the day before (94 GiB estimated, 54 freed).
Why: the owner asked why Node A had only 237 GiB free, and on being shown the list said "Yes, delete the removable stuff" (2026-12-06). The nix paths were the leavings of about twenty system builds in a week; the releases had no retention job (Node B's cannot run on a site, whose controller does not answer the in-use question); the images are what every move leaves.
Proof: `df` before and after; the five computers on Node A kept running and the three the lead holds keys for answered 200 afterwards.
Replaced: nothing. A site still has no retention job: station N1 of the multi-host mission.
Undo: none. A release is rebuilt by a deploy; an old image is gone.
Left alone: one 4 GiB old image of the owner's primary computer on Node A (not one of the two test computers the lead had named), Node B's backups, the agents and runner VMs, the Mike workstations and their snapshots.
