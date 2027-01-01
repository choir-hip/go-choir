---
date: 2026-12-31
title: Wire personalized Autoradio run sheet, heard settlement ops, and local heard tracking in Exact 3
class: orange
---
Why: Reopening `choir.news` or the Autoradio phone app always dropped listeners back onto rank #1 of the public Autopaper front page even after they had already listened to it, because Exact 3 kept `tracks` and `heard` purely in memory and never read the listener's computer run sheet (`GET /api/autoradio/sheet`) or reported air outcomes (`POST /api/autoradio/sheet/ops`) to settle the Autoradio desk's 14-day heard index.

What:
- Added `sheetClient`, `sheetOpsClient`, `sheetToTracks`, `buildSheetOps`, `storySeenKey`, and `filterUnseenTracks` in `mobile/Autoradio3/programme.ts` (exported via `mobile/Autoradio3/app.ts` as `loadRunSheet` and `reportSheetOps`), sharing owner + active interactive computer verification and `playableClip` fingerprint validation.
- Wired `GET /api/autoradio/sheet` hydration in `mobile/Autoradio3/app.contract` so signed-in listeners resume their personalized Autoradio desk's `on_air` and `ahead` entries (with `HEARD` history and heard-key filtering) immediately on launch instead of restarting at public front #1.
- Wired `POST /api/autoradio/sheet/ops` (queued mutation) to report `aired(on_air)` on playback start, self-healing 2-op `aired(on_air)` + `aired(heard, outcome: "finished", last_block)` on natural end (settling desk forecasts so the 14-day heard index never repeats heard stories), `aired(skipped, outcome: "skipped")` on user skip, and `remove` when removing an upcoming desk entry.
- Added bounded, account-scoped local heard persistence (`state seenStories: string[160] = [] persist` + `state seenOwner = "" persist`) storing revision-versioned `route@vN` keys so both signed-out and signed-in listeners skip already-heard stories on relaunch (while still playing newer revisions of updated stories) and never leak history across account switches or sign-out.
- Added unit tests `S1`–`S4` in `mobile/Autoradio3/programme.test.ts`.

Replaced: Ephemeral in-memory-only queue seeding at `prepared[0]` with no run-sheet hydration, no settlement ops, and no persisted heard tracking.

Proof: `bun test mobile/Autoradio3/`, `mobile/Autoradio3/check-mobile.sh`, repo gates, packaged Web Playwright checks (`landing-check.mjs`), and TestFlight 1.3 (520282).

Undo: `git revert` this commit and distribute a replacement TestFlight build.
