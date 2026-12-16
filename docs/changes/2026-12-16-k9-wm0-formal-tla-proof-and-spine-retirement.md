---
date: 2026-12-16
title: K9 WM0 formal TLA+ verification of per-source L4, grace-buffered L3, and supersession
class: yellow
---
What: Updated `docs/evidence/four-stroke-tla-2026-12-10/FourStroke.tla` to enforce strict per-source L4 matching, grace-buffered horizon settlement (`Grace=1`, stamped `settled`), and R92 forecast supersession, ran exhaustive TLC2 verification, recorded the full results in `docs/evidence/four-stroke-tla-verification-2026-12-10.md`, audited the four local 2026-12-09 `SPINE.v3` lanes as superseded, and marked station `WM0` proved in K9 (`docs/definitions/choir-world-machine-learning-engine-2026-12-16.md`).
Why: The earlier 2026-12-10 TLC run uncovered two unseeded design faults (phantom pre-call entity plus post-call date match under event-union L4, and unstable verdicts flipping on late attachment after the horizon) and only tested forecast supersession randomly. Closing all three formally unblocks K9 Phase 1 (`WM1`) Go implementation on a verified specification.
Proof: TLC2 v2.19 exhaustive runs all exited 0 with zero errors: `sup_ok` (12,793,580 generated / 2,643,084 distinct, 72s), `boot_chain_ok` (6,160,140 / 1,355,725, 23s, with `L7_chain_bound`), and `boot_full_ok` (96,725,259 / 19,794,401, 365s, depth 23); all 5 seeded defects (`seeded_union_l4`, `seeded_early`, `seeded_early_l10`, `seeded_ratchet`, `seeded_self_l8`) failed on their exact target invariants; all 4 reachability probes (`pr_met`, `pr_lapsed`, `pr_sup_settled`, `pr_late_attach`) were hit.
Replaced: The 2026-12-10 `FourStroke.tla` draft that carried the L4 and L3 faults and lacked exhaustive supersession verification.
Undo: Revert this commit to restore the 2026-12-10 `FourStroke.tla` and `WM0` pending status.
