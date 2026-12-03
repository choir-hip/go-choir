---
date: 2026-12-03
title: Node B's deploy disk floor is 50 GiB, a bridge until computers move to a second host
class: orange
---
What: `scripts/node-b-deploy-disk-preflight` defaults `DEPLOY_MIN_FREE_KIB` to 50 GiB (52428800 KiB), and its guard is now the live nix min-free plus an overlap of 26 GiB (deploy 8 + guest store compaction 14 + margin 4); the 10 GiB paper-regrowth term is removed. With min-free at 24 GiB the floor is 50 GiB. When min-free cannot be read the floor still fails closed, now to 80 + 26 = 106 GiB (was 116). The host disk alarm and the disk forecast keep warning at 60 GiB, now worded as the warning line above the deploy floor (alarm message text and comments only; the forecast's "60 GiB floor" output strings are unchanged because its tests assert them). `scripts/status-storage` flags at 55 GiB (floor + 5).
Why: owner ruling 2026-12-03, "Lower floor to 50gb". Node B had 56 GiB free of 411 GiB used and nothing safe to delete was left, so the 60 GiB floor refused every deploy, including the work that moves computers off the host. Measured paper image regrowth is about 2.6 GiB a day (docs/problems/node-b-disk-below-the-deploy-floor-2026-12-03.md) and a deploy takes under an hour, so the 10 GiB term covered days, not a deploy.
Proof: `bash scripts/test-node-b-deploy-disk-preflight.sh` (28 passed, 0 failed; the new cases: live min-free 24, default floor, 51 GiB free passes, 49 GiB free refuses, 49 rising to 51 after the reclaim passes) and `python3 -I scripts/test_node_b_disk_policy.py` (8 tests ok), both written failing first in their own commit. Not proved on the host until the next deploy passes its preflight.
Replaced: the 60 GiB default floor and the 36 GiB overlap (and the 116 GiB fail-closed floor).
Undo: revert this commit. The floor returns to 60 GiB when free space is back above 100 GiB or computers have moved off the host; that is the condition for raising it.
