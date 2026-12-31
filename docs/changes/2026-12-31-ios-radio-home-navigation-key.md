---
date: 2026-12-31
title: Bind Autoradio home route to latest nav visit so iOS never shows a blank Radio page
class: orange
---
What: Changed `homeId` in `mobile/Autoradio3/app.contract` from `.at(0)` to `.at(-1)` (matching `paperEntryId`, `readerEntryId`, and `showsEntryId`), keyed every retained `home` visit in `stack(nav)` via `for home in stack(nav).filter(entry => entry.name == "home") key=home.id:` (mounting the active `radio-scroll` for `home.id == homeId` and an inert hidden keyed placeholder for older `home` visits so no entry drops to `outlet == 0` / `node == 0` on iOS), added the same inert keyed placeholder for superseded/closed `reader`/`paper`/`shows` entries in `for e in stack(nav)...`, updated `resumePage("shows")` to check `stack(nav).filter(entry => entry.name == "home").length > 1`, updated `revealPlayer` to push `home` onto `nav` on compact phones when `top(nav).name != "home"`, and updated `routeWindow` so compact routed `nav` changes always keep `frontWindow` aligned with `top(nav).name` when no overlay window is in front.

Why: On iOS (`UINavigationController`), Exact binds each `ExactSceneEntry` in `stack(nav)` by matching its `visit_id` to a child's `navigationKey`. Whenever a reader story was open (`readerPage != ""`), tapping Autoradio (`launchRadio`) pushed a new `home` visit onto `nav`, while `homeId` stayed pinned to the first `home` visit (`.at(0)`). The newly pushed top visit had `entry.node == 0`, causing `UINavigationController` to present an empty `SceneContent` (blank burgundy/light background) above `bar-now`, and iOS `RestoringWindowHost` persisted that broken `nav` stack across app relaunches and TestFlight updates.

Proof: Verified with `bun test mobile/Autoradio3/`, `mobile/Autoradio3/check-mobile.sh` (Web, iOS, Android), `mobile/Autoradio3/check-account-http.sh`, `node mobile/Autoradio3/platform-audit.mjs`, static Exact 3 Web Playwright E2E (`landing-check.mjs`, `regressions.mjs`, `shows-check.mjs`, `theme-check.mjs`), and iOS Simulator build exercising Home -> Paper -> Story -> Autoradio (`bar-title` and Simplex) -> Reader -> Close.

Replaced: The `.at(0)` `homeId` lookup and unkeyed `if homeId >= 0:` mount in `mobile/Autoradio3/app.contract`.

Undo: Revert this commit and redistribute the previous client build.
