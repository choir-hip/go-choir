---
date: 2026-12-30
title: Exact 2 Story Viewer feature parity in Exact 3
class: orange
---
What: Brought full Exact 2 Story Viewer parity into single-source Exact 3 (`mobile/Autoradio3/app.contract`, `reader-nav.ts`, `app.ts`) across Web, iOS, and Android: unified article header (`AUTOPAPER`/section kicker + `Listen` + `···` story menu, aligned on the same row with mobile `×` close, and a standalone left-aligned headline without the duplicate dek paragraph above the Gzhel divider while keeping article body and quotes justified), tappable `Version N of M · Date ›` heading row opening a latest-first gap-preserving Versions bottom sheet (`storyVersions`), `···` Story Action Sheet (`Play now`, `Add to queue`, `Versions`, `Sources` jump, `Ask about this document`, `Share`, `Open on the web`, `Reload`) with an always-in-app Share sheet exposing both `Copy link` and `Copy content` alongside platform `Share…`, `GzhelAxis` adjacent-story strip positioned under the version/date line, "Hear it" podcast clips (`storyHearIt`) with `Play`, `Queue`, and `Open episode`, AI disclosure note, and unified "Sources & related stories" (`storyRefs`) with `SOURCE · HOST` / `CITED STORY` / `CITED STORY · RELATED` / `RELATED STORY` eyebrows and a balanced 6-row preview with `Show all N sources & related stories` / `Show fewer` toggle.

Why: Close the remaining Story Viewer UX gap between Exact 2 and Exact 3 before the Play v1.3 release while honoring the owner's rule that tapping Share always opens Choir's in-app Share sheet with both Copy link and Copy content.

Proof: `bun test` in `mobile/Autoradio3` passed 191/191 tests (including new failure-list-first `storyHearIt`, `storyRefs`, and `storyVersions` tests in `reader-nav.test.ts`); `check-mobile.sh` exited 0 across `web`, `ios`, and `android`; offline static Web Playwright suite (`regressions.mjs`, `theme-check.mjs`, `front-check.mjs`, `desktop-check.mjs`, `shows-check.mjs`, `account-check.mjs`, `ask-check.mjs`, `workspace-check.mjs`) passed all assertions including Wave 8 E2E checks; repo gates (`check-entries`, `check-doc-standing`, `check-autoradio-native-boundary`) passed.

Replaced: The separate bottom `reader-footer` (Share/Version row) and split Sources / Related stories sections in `mobile/Autoradio3/app.contract`.

Undo: Revert the Wave 8 commit in `mobile/Autoradio3/` and delete this changelog entry.
