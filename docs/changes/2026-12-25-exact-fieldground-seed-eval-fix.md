---
date: 2026-12-25
title: Prevent O(grounds x items) FieldGround seed re-evaluation in Exact Web (Wave R1b)
class: orange
---
What: Contract-only fix across `mobile/AutoradioLab/{ground,paper,viewers}.contract`,
regression gate `P6` in `mobile/AutoradioLab/perf-budgets.test.ts`, and problem
record update in `docs/problems/exact-web-many-windows-runner-poison-2026-12-25.md`.
`ground.contract` extracts `fieldHasSeed`, `fieldExact`, `fieldFallback`, and
`brushExact` by-value helpers so `FieldGround` and `PageField` evaluate `seed`
and `brushKey` once before filtering `grounds`/`brushes` instead of once per
element. `paper.contract` replaces all four `b.items.map(s => s.title).join(" ")`
band seeds with O(1) `bandSeed(b)` (`${b.id}|${firstTitle}|${b.items.length}`, or
`b.id` when empty). `viewers.contract` replaces `r.cells.join(" ")` with O(1)
`csvHeadSeed(info.name, r.cells)`. No Go, `paper.ts`, `paper-types.contract`, or
native code changed.
Why: Live WebKit verification on `https://choir.news/exact/` at `2f5e50677`
confirmed Wave R1 cleared `site 10` (`groundRoomed`), but 6-window `deskTile`
still poisoned Exact 2's runner with `IterationLimit { pc: 6 }` at `site 986`:
Exact compiles component props as unmemoized call-by-name thunks, so referencing
`seed=b.items.map(s => s.title).join(" ")` inside `grounds.filter(...)` ran
`O(grounds.length × items.length)` list steps per band lookup.
Proof: In `/Users/wiz/Dev/go-choir/.lane/trees/exact-many-windows-seed-fix`:
`EXACT2=/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src bun exact.mjs contract build app.contract --json --errors-only` printed `[]`;
`bun test perf-budgets.test.ts paper.test.ts desk-stage.test.ts`: 94 pass, 0 fail,
925 expect() calls across 3 files; `check-entries: ok`,
`check-doc-standing: 420 Standing lines ok`,
`check-goal-files: 96 files scanned, all goal files pass`,
`guest-security-epoch: PASS: origin/main..HEAD (security_epoch 129)`.
Not proved: live staging WebKit and Chromium 6-window tile/resize and 16-window
maximize sweep after Wave R1b publishes.
Replaced: Inline `grounds.filter(...)` / `brushes.filter(...)` inside
`FieldGround`/`PageField` and list-stepping `seed=` expressions in
`paper.contract` and `viewers.contract`.
Undo: `git revert` the commit (rollback: revert).
