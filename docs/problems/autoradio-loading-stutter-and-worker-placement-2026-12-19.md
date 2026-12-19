# Autoradio loading-screen animation stuttering and Exact worker-placement constraints (2026-12-19)

Standing: governing | kind: exists | settled-by: Exact primary-source reads (`ExactCore/Owner.swift`, `ExactKit/Frames.swift`, `ExactSvg/SvgScene.swift`, `host/apple/src/svg_lower.rs`, `js/src/source.rs:305-313`, `js/src/prelude.js:621-630`) and owner device observations on Builds 8 (`507116`) and 10 (`507224`) | note: Build 11 moves launch loading onto Core Animation (`CAKeyframeAnimation` on `backboardd`) from frame 0 and pauses `every(frame)` (`mkHot`) during `launchLoading`; worker-placement constraint remains governing for future background Hermes work

## Problem

On iPhone TestFlight builds, the animated Tetramark on the `radio-loading` launch screen visibly stutters while the app hydrates its run sheet, paper front, and account state.

## Evidence

- **Not GPU rendering:** `TetraMark` draws three flat SVG `<polygon>` blades with no filters, masks, or blend modes. Exact sends them over `OP_SVG_SIMPLE` (`host/apple/src/svg.rs:426`) into `SvgScene.applySimple()` (`host/apple/Sources/ExactSvg/SvgScene.swift:349-452`), which updates three reused `CAShapeLayer`s in place inside a disabled-actions `CATransaction`.
- **Single-thread contention on `Owner.shared`:** Exact runs all Rust runner work — including Contract `every(frame)` ticks (`Frames.swift:89-95` -> `sendAdvance` -> `Owner.shared.post`) AND `main`-placed Hermes `app.hbc` top-level evaluation plus every `app.ts` startup resource turn — serially on `ExactCore/Owner.swift` (`Owner.shared`). While `Owner.shared` is executing a 50–260 ms startup Hermes turn (`radioPulse`, `radioWrite`, `radioHold`, `paperFront`, `settleAccount`, `ensureTelemetryLoaded`, `contentSync`, etc.), `Frames.swift:89-95` holds and drops every incoming `CADisplayLink` frame (`held = true`) until the turn finishes.
- **Secondary contributors:** `AutoradioModule.init(context:)` runs synchronously on the UIKit main thread once after first pixel (`SessionActivation.swift:100-101`), and `Frames.swift:178-190` requests `CAFrameRateRange.default` (60 Hz) rather than ProMotion 120 Hz for `tasks`-only frames. Build 8 also injected `mkT` directly into `RadioPage` and animated `left`/`top` layout attributes; Build 9/10 isolated `RadioLoadingBouncer` onto `translate` (removing per-frame layout).
- **Why flipping `typescript.placement` to `"worker"` alone fails (`js/src/source.rs:305-313`):**
  - Exact's worker executor runs one turn to completion and refuses any answer that awaits a promise started by another answer (`FailureKind::Unsupported`: `"the answer awaits work another answer started (a shared fetch or storage queue), which a worker-placed source cannot wait for; make each answer's own fetch, or share the resolved value rather than the promise"`).
  - `mobile/AutoradioLab` currently shares in-flight promises across answers in ~12 modules: `account.ts:settling` (awaited by every answer via `app.ts:355`), `paper.ts:frontInflight`/`kept`, `api.ts:discovering.p`, `content-run.ts`, `notebook-run.ts`, `notebook-topics.ts`, `texture-edit.ts`, `clips.ts`, `retrieval-run.ts`, `cards.ts`, and `edition-picks.ts`.
  - Additionally, on `Placement::Worker`, `setTimeout` does not preempt an awaited `fetch` or `native.later` (`js/src/prelude.js:621-630`; `js/src/turns.rs:92-103`).

## Belief

Eliminating loading-screen stuttering cleanly requires either (or both):
1. **Render-server loading animation (`CAKeyframeAnimation`):** animating the launch mark / bouncer via Exact CSS `@keyframes` lowered to Core Animation (`backboardd`), which runs on the GPU render server completely independent of both `Owner.shared` and the app's main thread.
2. **Full worker-placement migration:** refactoring the ~12 shared-promise modules in `mobile/AutoradioLab` to share resolved values (not pending promises) and ensuring every bounded `fetch` / `native.later` uses native timeouts rather than `Promise.race(..., setTimeout)`, then enabling `typescript.platforms.{ios,macos,android}.placement = "worker"` with real device proof.

## Remaining error

- Exact frame-drop durations during cold launch on iPhone have not yet been captured with `ExactFrameHealth` logs; once `RadioLoadingBouncer` (`translate`) is observed on Build 10, compare whether launch stutter is dominated by `Owner.shared` Hermes turns (pointing to path 1 or 2 above).
