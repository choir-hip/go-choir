---
date: 2026-12-25
title: Logged-out Autoradio zero repeats and local learning
class: red
---
What: Added a persistent, user-owned, generation-fenced local seen-route ledger (bounded to the 2,000 newest terminal routes via `MAX_SEEN = 2000`) and four-stroke listening taste model (`mobile/AutoradioLab/radio-taste.ts`, `app:/data/radio-taste.json`, registered in `account.ts` `WIPES` and `wipedPaths()`). Canonicalized story/clip route dedupe (`canonicalRoute`, `toldCanonicalRoutes` in `programme-model.ts`) across `fromFront`, `frontFill`, `offlineFill`, and `Writer`. Removed wraparound replay, `open` dedupe reset, the 40-story cap, and spurious desk-error notices / `offlineFill` fallbacks from `listening` mode in `radio-writer.ts`. Extended `paper.ts` with `fetchFrontPage` (`cursor`/`section`) and wired `next_cursor` + Magazine (`?section=opinion`) deepening in `radio-bridge.ts`. Wired `onListenerSignal` and start-time forecast hooks across `radio-director.ts`, `radio-runtime.ts`, and `radio-bridge.ts` so skips, completions, removals, clears, explicit plays, replays, queues, and `"Keep listening"` update local taste weights and settle pre-start engagement forecasts for Brier calibration live, while respecting explicit `onboarding-survey.ts` intensity picks and section diversity damping. Appended strong settled learned section interests transparently in `state-carry.ts` after explicit survey picks.

Why: Logged-out listeners hit repeating segments after exhausting page 1 or passing `trimTail`'s 50-entry window, and received zero adaptation from skips, completions, plays, or queues ([problem record](../problems/logged-out-autoradio-repeats-and-no-learning-2026-12-25.md)).

Proof: Not proved yet on live staging; local `bun test`, isolated `exact.mjs contract build`, repo gates, and two-seat RED review pending.

Replaced: Unbounded wraparound replay of page-1 stories in `listening` mode, non-canonical `toldRoutes` dedupe tied only to surviving `sheet.entries`, page-1-only 40-story pool, and static `rankStoriesForRadio` ordering for logged-out listeners.

Undo: Revert this commit; removing `radio-taste.ts` and the `account.ts` entry returns Autoradio to its prior `listening` mode and `frontFill` behavior (`app:/data/radio-taste.json` becomes unused).
