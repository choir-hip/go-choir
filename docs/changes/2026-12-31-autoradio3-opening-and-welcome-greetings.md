---
date: 2026-12-31
title: Restore Autoradio 3 opening and welcome-back launch greetings
class: orange
---
Why: Autoradio 3 only called `POST /api/autoradio/programme` with `cause: "extend"` (which the server forbids from returning `opening` segments) and had not ported Exact 2's `buildWelcomeBackLine` opener, so launching the app jumped cold into story text or a mid-session podcast without greeting the listener.

What:
- Added `timeOfDayPhrase` and `buildWelcomeTrack` in `mobile/Autoradio3/programme.ts` (and exported `timeOfDayGreeting` in `mobile/Autoradio3/app.ts`) to format time-of-day greetings (`Good morning` / `Good afternoon` / `Good evening`) naming the opening story or show and up to two upcoming stories.
- Extended `sheetClient` (`loadRunSheet`) so a signed-in launch onto an empty run sheet (`allowOpen = !seeded`) calls `POST /api/autoradio/programme` with `cause: "open"` (carrying local RFC 3339 time and unseen candidates) to play the Autoradio desk's personalized `opening` segment first before `extendProgramme` fills in the stretch behind it, falling back cleanly to a local welcome track on native if the opening call fails.
- On native resume onto an existing run sheet (`activeTracks.length > 0`, `includeWelcome = page.platform != "web"`), `sheetClient` prepends a transient `welcome-back-*` greeting unless the sheet already starts with an opening, transition, or YouTube entry.
- On logged-out or fallback native launch, `mobile/Autoradio3/app.contract` resolves `timeOfDayGreeting()` and prepends a transient local `"Good morning/afternoon/evening, welcome to Autoradio — starting with …"` track (`id: "welcome-back-..."`, `record: "desk:opening"`) so it never posts ops to `/api/autoradio/sheet/ops` and never pollutes `heard` or `seenStories`.
- Added unit tests `O1`–`O4` in `mobile/Autoradio3/programme.test.ts`.

Replaced: Cold-start queue seeding with no opening segment or welcome-back greeting.

Proof: `bun test mobile/Autoradio3/` (269 pass), `mobile/Autoradio3/check-mobile.sh` (web, iOS, Android), repo gates, lane CI + Exact Web, `https://choir.news` deploy, and TestFlight 1.3 (520283).

Undo: `git revert` this commit, roll back Exact 3 Web (`scripts/deploy-exact-web --site exact3 --rollback`), and ship a replacement TestFlight build.
