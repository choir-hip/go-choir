# Many open windows poison the Exact 2 web runner with `IterationLimit` (2026-12-25)

Standing: governing | kind: happened | settled-by: live Playwright sweep of `https://choir.news/exact/` in Chromium and WebKit (6-window tile/resize and 16-window maximize) showing zero `poisoned|IterationLimit|refused advance` journal entries after Wave R1b (`ground.contract` by-value lookups + O(1) `bandSeed`/`csvHeadSeed`) ships

## Problem

Opening many windows on `https://choir.news/exact/` and tiling, resizing, or
maximizing them freezes the entire app until the page is reloaded. It is not a
browser crash, OOM, WASM trap, or `pageerror`: Exact 2's Contract runner traps
with `IterationLimit` and permanently poisons the session, refusing every
subsequent action, reply, and advance.

## Evidence

Live Playwright reproduction against `x-choir-build-commit:
239d46bdd96bef56928f255201f96e7043e19f7c` (pre-Wave-R1, viewport `1440×900`,
artifacts under `/tmp/choir-many-windows-repro/`):

- **Chromium & WebKit progressive sweep (`resize-6`, 6 windows):**
  `poisoned (sized): Instance(Trap(IterationLimit { pc: 3 })) in site 10 when subject: past the 65,536 list steps one evaluation may take`
- **Chromium & WebKit open-only sweep (`maximize-16`, 16 windows):**
  same `IterationLimit` trap (`pc: 3`, site 10). Sampled peak DOM/SVG/heap at 16
  windows: 4,763 DOM nodes, 144 SVGs, 896 `<path>` elements, 360 `<img>`
  elements, ~73.6–83.2 MB Chromium JS heap.
- **Minimal 6-window tile probe:** both Chromium (`poisoned (sized)`) and
  WebKit (`poisoned (deskTile)`) trap on `pc: 171`, site 929, then emit
  `refused action: the runner is poisoned; reload` and `refused advance:
  Poisoned`.
- At open-6 before poison, both browsers also showed ~1.6–2.6 s main-thread
  stalls. Zero `page.crash`, `target closed`, `pageerror`, or OOM events
  occurred in either browser.

## Root cause

1. **Quadratic `groundRoomed` hits Exact's 65,536 list-step limit.**
   `mobile/AutoradioLab/members-ground.contract:9-10` nested `keys.filter(...)`
   inside `keys.filter(...)`, giving O(N²) list work per contour ask (~90,000
   steps at default room 300, and worse if `groundAgain` grows the room to
   1200).
2. **Burst contour asks on mount, tile, resize, and maximize.**
   `FieldGround.sized` (`ground.contract:82-92`) fires `groundAsk(seed, size)`
   on mount and on every 4 px quantized size change across 56 fields (6 windows)
   to 70+ fields (16 windows).
3. **Bounded non-trap helpers.** Desk window helpers (`deskRanked`,
   `deskReconcileFrames`, `deskFrameAt`) are O(N²) with `MAX_WINDOWS = 16`
   (<256 ops), so they do not trigger the trap.

## Fix (Wave R1)

Wave R1 linearizes `groundRoomed` via `groundRoomedWith` (computing the seed's
newest 5 keys once, then filtering once: O(N), roughly ~2N steps even at room
1200), unifies `PageFrame`/`PageHost`, replaces quiet `Btn` instances with
`TextBtn`, flattens `FieldGround` washes (`app.plan` 4.61 MB -> 2.69 MB,
`app.js` 4.11 MB -> 3.29 MB, `FieldGround` 777 -> 298), and guards against
nested `keys.filter` in `mobile/AutoradioLab/perf-budgets.test.ts` (`P3`).

## Live staging finding after Wave R1 (`2f5e50677`, 2026-12-25) & Wave R1b fix

Live Playwright verification against published `2f5e5067700e8fe8d919fcdd8a92bd2f130905a8`
(`app.plan` 2,686,971 B raw / 502,866 B gzip, `app-C-1Bp1_7.js` 3,280,875 B raw /
810,353 B gzip) confirmed `site 10` (`groundRoomed`) is gone, but WebKit 6-window
`deskTile` still trapped with:

`t=13698 poisoned (deskTile): Instance(Trap(IterationLimit { pc: 6 })) in site 986 when subject: past the 65,536 list steps one evaluation may take`

Root cause of the second trap: `mobile/AutoradioLab/paper.contract` passed
`seed=b.items.map(s => s.title).join(" ")` into `ContentCard` -> `Ground` ->
`FieldGround` across `lead`, `cluster`, `briefs`/`opinion`, and `river` bands
(and `mobile/AutoradioLab/viewers.contract:174` passed `seed=r.cells.join(" ")`).
Exact compiles component props as unmemoized call-by-name thunks, and
`FieldGround` (`ground.contract`) referenced `seed` inside `grounds.filter(...)`,
re-running `.map(...)`/`.join(...)` on every element of `grounds`
(`O(grounds.length × items.length)` steps per band lookup, `pc: 6`).

Wave R1b fixes both layers without touching `paper.ts`:
- `ground.contract`: moves `grounds.filter(...)` and `brushes.filter(...)` into
  by-value helpers (`fieldHasSeed`, `fieldExact`, `fieldFallback`, `brushExact`)
  so `seed` is evaluated once per lookup instead of once per element.
- `paper.contract`: replaces `b.items.map(s => s.title).join(" ")` with O(1)
  `bandSeed(b)` (`${b.id}|${s.title}|${b.items.length}` when non-empty, else `b.id`).
- `viewers.contract`: replaces `r.cells.join(" ")` with O(1) `csvHeadSeed(info.name, r.cells)`.
- `perf-budgets.test.ts` (`P6`): forbids list operations inside `seed=` across
  all `*.contract` files and checks that `FieldGround` uses the by-value helpers.

## Remaining error & Exact 3 regression invariants

- **Still unproved on staging:** rerun the 6-window tile/resize and 16-window
  maximize Playwright sweep on `https://choir.news/exact/` after Wave R1b
  publishes.
- **Residual scaling at 10–16 windows (latency/heap, not the trap):**
  - `groundKeys` can still grow from 300 toward 1200 via `groundAgain`, and
    `FieldGround.exact` / `mine` still filter the full `grounds` list per
    mounted field (O(fields × keys)).
  - 16 open windows keep 16 full page DOM trees mounted simultaneously
    (4,763 nodes / 144 SVGs / ~74–83 MB heap in Chromium).
  - Unmounting minimized windows (`pages.contract:142`) causes contour churn on
    restore.
- **Exact 3 regression gates required:**
  1. Playwright E2E sweep (Chromium & WebKit, `1440×900`, 2→16 windows +
     tile/float/drag/resize/min/max/scroll/Settings) failing on any
     `poisoned|IterationLimit|Trap\(|runner is poisoned|refused reply|refused
     action|refused advance` journal line, crash, or `pageerror`.
  2. Contract list-step budget invariant forbidding nested list filters
     reachable from `sized`/`groundAsk`/`deskTile` and keeping `groundRoomed`
     at room 1200 comfortably under Exact's step cap.
  3. Exact 3 runtime invariant: an evaluation overrun should fail the offending
     action/resource cleanly with error/retry rather than poisoning the whole
     app permanently.

### Exact 3 staged Web input, December 26

The staged tile helper still looked up each address by scanning the frame
set and then ranked it again. The input already carries dense z ranks and
tiling preserves order. Carry each frame's z into its new rectangle during
one map. The stage test fixes that projection and the two by-value ground
passes in place. This guards these specific paths only. Recovery after an
injected evaluator overrun and the deployed two-engine sweep remain open.

On a65d944a3 Chromium restored 16 frames. WebKit reached four windows,
restored Files from the dock, then failed a real hover for 30 seconds
because Choir Desk intercepted the pointer. The restore action skipped
pagesOpen when the previous pg.top was still Files. A pending minimize can
then publish Choir Desk after the restore. Make the most recent restore
request explicit even while the page snapshot lags, and retain the hover
as a check. This diagnosis needs the repeat WebKit run.
