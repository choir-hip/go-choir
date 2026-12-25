---
date: 2026-12-25
title: Exact Web plan and JS cut down, with fast-mode budgets
class: orange
---
What: Four structural cuts to Exact Web (and the same shared code on phones). `PageStage` instantiates `PageFrame`, and so `PageHost`, once for the desk and the single stage instead of once each: a phone's page stands in the window frame that has no address, with no chrome, clip or `desk-stage`. A new `TextBtn` (the quiet button without a painted field) replaces the 86 `Btn(primary=false)` sites outside `choir-desk.contract`. `FieldGround` draws its three washes as three images from flat fields (`hasTiles`, `px`..`wh`, `pigment`, `light`, `dark`) instead of a loop over tiles that filtered coats. `groundRoomed` finds a seed's newest five keys once, not once for every key. `perf-budgets.test.ts` holds these and the tier-1 (slow machine) invariants.

Measured with `contract build app.contract` and `web-build` (exact as pinned in the lead's build tree), before (309822791) and after:

| | before | after | change |
| --- | --- | --- | --- |
| `app.plan` bytes (gzip -9) | 4,609,044 (800,273) | 2,686,891 (494,680) | -42% (-38%) |
| `app-*.js` bytes (gzip -9) | 4,106,663 (918,370) | 3,292,946 (811,126) | -20% (-12%) |
| slots / derives / resources | 1,906 / 8,654 / 121 | 1,152 / 4,678 / 121 | |
| actions / nodes / regions | 2,015 / 15,841 / 7,783 | 1,261 / 8,933 / 3,826 | |
| `FieldGround` bytes (instances) | 1,571,488 (777) | 883,816 (298) | -44% |
| `Ground` instances / `PageHost` instances | 734 / 2 | 272 / 1 | |

Why: Owner, 2026-12-25, resource-optimization co-directive: an old phone (Galaxy A13) downloads, parses and builds all of it. The aim was about half; the plan is short of that by 8 points and the JS by much more.

Proof: `bun test` in `mobile/AutoradioLab`, and `exact.mjs test web` over every `*.test.contract`: the same 26 tests fail at the same lines on 309822791 and after, none new. Not proved: nothing is deployed; no load or frame time was measured on any device; no native build.

Replaced: the two-branch `PageStage`, the per-tile coat filter in `FieldGround`, the field machinery on quiet buttons.

Undo: revert the commit.
