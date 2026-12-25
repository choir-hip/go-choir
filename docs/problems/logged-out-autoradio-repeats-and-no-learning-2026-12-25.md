---
date: 2026-12-25
status: open
---

# Logged-out Autoradio repeats segments and ignores listener signals

## Problem

Logged-out Autoradio listeners hear segments repeat during listening, even though Autopaper holds a deep archive of published stories (`internal/platform/publication_front.go` supports cursor pagination over 19,000+ publications). At the same time, logged-out listeners get zero ranking adaptation from skips, completions, removals, explicit plays, or queues.

## Evidence (verified in `ee203c088`)

1. **Wraparound replay and `open` reset in `listening` mode** (`mobile/AutoradioLab/radio-writer.ts:292-298`):
   - `const skipping = cause === 'open' ? new Set<string>() : toldRoutes(store.sheet.entries);` ignored already-told routes on `open`.
   - `if (items.length === 0 && skipping.size > 0) items = fromFront(front, now.getTime());` ran **before** `if (listening)`, immediately re-queuing the top stories from page 1 once the front subset ran dry.
2. **Race window, non-canonical dedupe, and broken `listening` error path** (`mobile/AutoradioLab/radio-writer.ts:292-311,353`):
   - `skipping` was snapshotted before `await this.d.front()`, `await this.d.mode()`, and each `await yieldTurn(...)`, allowing concurrent `Director.nextOrFill()` (`frontFill`) and `Writer` listening batches to place the same routes with distinct `p-` IDs.
   - `toldRoutes` (`mobile/AutoradioLab/programme-model.ts:393`) did not strip leading `/` or `/vN` suffixes.
   - Throwing `{ kind: 'listening' }` at line 311 fell through line 353 to `failure = { kind: 'other' }`; when `added === 0`, `askOutcome` set `"The desk isn't answering right now."` and triggered `offlineFill()` (which only deduped by title, not route) and failure backoff.
3. **40-story cap and no archive pagination** (`mobile/AutoradioLab/radio-writer.ts:44`, `mobile/AutoradioLab/radio-bridge.ts:235`):
   - `fromFront` truncated candidates to `MAX_ITEMS = 40`.
   - `radio-bridge.ts` only fetched page 1 of `GET /api/platform/publications/front?limit=100` (`LIST_LIMIT`), never advancing `next_cursor` (`internal/platform/publication_front.go:94`) or deepening into Magazine essays (`?section=opinion`).
4. **Dedupe history erased after 50 segments and lost on relaunch** (`mobile/AutoradioLab/runsheet-model.ts:80,392`):
   - `trimTail` (`Bounds.maxTail = 50`) evicted heard and skipped entries past 50 from `sheet.entries`.
   - Both `Writer` and `frontFill` checked only surviving `sheet.entries` (plus in-memory `Director.removedRoutes`), so story #1 became "untold" again after 50 segments or after relaunch following removals.
5. **No local learning for logged-out listeners** (`mobile/AutoradioLab/radio-writer.ts:299-311`, `mobile/AutoradioLab/radio-bridge.ts:228,266`):
   - Listening order used pure `rankStoriesForRadio(stories, now)`, ignoring skips, completions, removals, explicit plays/replays/queues, `"Keep listening"`, and `onboarding-survey.ts` intensity picks.
   - `Director.next()`, `remove()`, `clearUpcoming()`, `finish()`, and `RadioRuntime.keepEnd()` emitted no listener-taste signal.

## Belief

Fixing all five causes in shared Exact code (`mobile/AutoradioLab/`) eliminates repeats across >50 segments and relaunches without adding any server-side hidden dossier:

- Persist a small, user-owned, generation-fenced local seen ledger and four-stroke taste model (`app:/data/radio-taste.json`, wiped at sign-out in `account.ts`).
- Canonicalize route and clip dedupe keys across `toldCanonicalRoutes`, `fromFront`, `frontFill`, `offlineFill`, and `Writer` (re-checking before every placement across `yieldTurn`).
- Remove wraparound replay and spurious failure notices from `listening` mode, and deepen supply through `next_cursor` pagination and Magazine (`?section=opinion`).
- Keep podcast clips strictly manual / fingerprinted (never auto-queued without native `ClipLocator.swift` relocation), while still learning from user-initiated clip/episode plays, skips, and `"Keep listening"`.
- Surface strong settled section preferences transparently via `state-carry.ts` when signing in (never overriding explicit onboarding survey picks).

## Remaining error / open checks

- Confirm live `GET /api/platform/publications/front` `next_cursor` and `?section=opinion` behavior during deployed proof (covered by unit tests first).
- Native fingerprint relocation for auto-queued podcast discourse clips remains future work (`PD-1` / `V-Guest`).
