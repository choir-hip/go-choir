# Exact 2 live polish: wide Autopaper dead space, duplicate public panel and window chrome (2026-12-27)

Status: fixed in lane `exact2-live-polish`; not yet landed or deployed; live proof remains for the lead.
Mutation class: orange (shared Exact 2 UI/contracts, shared TS coordinator and the Svelte public landing; no native, no Exact 3).

## Problem

The owner reported four live Exact 2 and landing defects while K26 continues:

1. On `https://choir.news/exact/`, the wide Autopaper front page leaves a massive blank below a short lead story before its Play/Queue actions and a dead area below the first two cards beside the tall In Brief rail. Check Autoradio too.
2. The Autoradio page repeats the public paper in a "Play the public paper" panel above the player; Playing Next and public listening from main Play must stay.
3. On the signed-out landing at `https://choir.news/`, the Play radio button sits below all the stories and an explanatory Autoputer/Autopaper/Autoradio section fills the top. Move Play to the top and remove that explanatory section.
4. In window mode (`deskOn`, web viewport 840 px and wider), the app tray/minimized dock sits above the bar and takes window space instead of living behind the Simplex button. Traffic-light x should always work for every app including the last window (Autoradio's x pauses and minimizes while preserving its queue), and the tile-windows button/feature should be gone entirely.

## Evidence

- The owner-supplied wide Autopaper screenshot shows a short lead card stretched to the height of its neighbour with Play/Queue pinned at its foot, and the grid row starting below a tall In Brief rail rather than under the lead cards.
- `paper.contract` had `align-items="stretch"` plus `ContentCard(... fill=true)` on wide colead and narrow pair rows, `Story` had an empty `box flex=1` before the actions, and `PaperDesk` rendered the grid row after the whole lead/rail row.
- `radio.contract` rendered `Card(testId="radio-public")` with `Play the public paper` and six rows above `radio-onair`; `members-queue.contract` carried `playPublic` and `members-radio.contract` carried `radioPublicPaper`.
- Live landing check on 2026-12-27 12:58Z: `curl -sS -D - https://choir.news/` returned the Svelte shell (`/assets/app-CF0qv1PX.js`, `x-choir-build-commit: 821f57778607…`), and that built asset contains "What Choir is", "Autoputer", "Open Autoradio" and "Get Autoradio 1 on the App Store". `/exact/` is the separate Exact 2 build on the same commit, so the landing fix belongs in `frontend/src/lib/PublicLanding.svelte` and the radio/paper/window fixes in `mobile/AutoradioLab/`.
- `desk-stage.contract` hid Close on fixed pages and rendered a 2-pane tile button; `members-deskstage.contract` refused fixed close, toggled tiling, and rendered `MinimizedDock` in the bar column with `deskDockSpace` reserved from `barLensH`; `desk-stage.ts` carried `tiled`/`floatFrames`/`tileOpenWindows` and `desk-layout.ts` carried `tileFrames`.

## Belief

The dead space has three separable causes with one fix each: equal-height stretching in lead/pair rows, an actions spacer inside the story column, and the wide grid waiting below the rail. Window chrome can keep every window positioned by its address while giving every app a real Close, treating Autoradio's Close as pause+minimize in the host contract and retiring tiling and the bar-column tray. The served landing is Svelte today, so removing its hero and moving its Autoradio play card above the prompt edition directly changes what visitors see.

## Fix (in lane `exact2-live-polish`)

- `paper.contract`: lead/pair side-by-side cards use `align-items="flex-start"`, `fill=false` and no flex spacer before `StoryActions`; three-column `PaperDesk` puts grid columns 0/1 under the lead inside the two-thirds area beside the rail and grid column 2 under the rail, keeping `paper-rail` and every band once.
- `radio.contract` / `members-radio.contract` / `members-queue.contract` / `app.contract`: removed the duplicate `radio-public` panel, `playPublic` and `radioPublicPaper`; `radio-play` and `bar-play` remain wired to `radioPlay`, whose `radioPlayPause` path opens the listening edition when nothing is held and leaves a saved queue intact; `radio-queue-card` Up next/Heard remains.
- `frontend/src/lib/PublicLanding.svelte`: removed the hero (`data-landing-hero`, `What Choir is`, `pl-departments`, `Autoputer`/department cards) and moved the Autoradio card with Play/Pause, Open Autoradio and the App Store link directly below the masthead above the prompt edition; removed the Autoradio lazy observer; kept Sign in/Explore in the top bar and the desktop frame below.
- `desk-stage.contract` / `members-deskstage.contract` / `pages.contract` / `app.contract` / `desk-stage.ts` / `desk-layout.ts` / `web-stage.ts` / `desktop-sync.ts`: removed tiling (`tileFrames`, `tileOpenWindows`, `tiled`, `floatFrames`, `deskTile`, tile button/state), removed `MinimizedDock` from the bar and the reserved `deskDockSpace`/`barSized` measurement; minimized windows remain in the open-pages App Dock behind the Simplex menu (`OpenPagesDock` -> `focusPage` -> `deskShow`); every window renders Close; Autoradio Close calls `queueDo("pause", "")` then `deskMinimize`, preserving page/order/queue; every other app closes from the stage/open set including a fixed page or last visible window.
- `host.test.ts` H4: radio no longer reads `noNative` after the public-paper panel leaves; the guard now checks the spine derives `noNative`, the root provides it, and no other contract reads `hc.mode` directly (account keeps its own raw-mode answer).

## Remaining error

- Local proof is the lightweight Exact 2 loop (`contract build`, targeted `test web` 40 tests, full `bun test` 3798 tests 0 fail), `npm run build` in `frontend/` and Node tests; no native build, simulator or live browser was run for this lane.
- The full `bun exact.mjs test web --no-cache` run fails the same unrelated contract suites on this lane and on an untouched `origin/main` checkout (`paper.test.contract`, `signin.test.contract`, `chat.test.contract`, `consent.test.contract`, `pages-perf.test.contract`, `activity.test.contract`, `unfolding-transclusion.test.contract`); the affected layout/window/bar contracts pass.
- Live `choir.news` acceptance (landing in Svelte, `/exact/` served build, desktop/mobile windows and playback) is the lead's after landing and deploy. The Autoradio page was checked for the same card-stretch rule (none exists there) and its duplicate public panel was removed; visual device proof remains open.
- The radio close pause path is proven by contract/source tests and the shared `queueAct('pause')` (`pauseIfPlaying`) implementation, not by a live sounding deck in a browser.

### Dependent consumers

Independent review found that removing tile and restore actions left the
parked preview rewriting absent source. Running bun test stage.test.ts
failed on the former close-window comment. Landing, documents and native
proofs also addressed retired controls. Verify staging and public playback
separately. A green lane alone cannot demonstrate either interaction.
