---
date: 2026-12-22
title: Choir Desk v0, a shared Exact page over the campaign, the paper and the plan
class: orange
---
What: a `Choir Desk` page in the Autoradio app (its own row in the menu), pure shared Exact: five views (overview and paper, campaign, learning, architecture, docs), the `choir.desk.snapshot.v0` shapes, and `scripts/choir-desk-snapshot.py`, which writes the shipped snapshot from the repository and, with `--live`, the paper health gate and the public front page. The shipped snapshot is the public tier (coarse health, no exact host or VM figures). On Exact Web the address follows the page: `/p/choir-desk`, `/?page=choir-desk` and `/#/p/choir-desk` open the desk, and every page with an address does the same. A web-only head script in app.json gives app code the address.

Why: the owner, 2026-12-22: a choir desk web app with Exact, as a spike to design the API of a desk RLM and as v0 of the UI in choir.news and Autoradio 1, and to play with it on the web right away.

Proof: `bun test`, `contract build` with no diagnostics, the Exact web driver test `choir-desk.test.contract`, and a Chrome run against `exact web` and `exact serve` (deep link, reload, menu, address updates, popstate, the local fallback). Not proved: any native build or device, a deployed Exact Web site, a live front read in a browser, and the desk route, which does not exist. `exact web` answers 404 to a `/p/` path; use `?page=` there.

W1 (same day): `scripts/exact-web-local` plays the app on localhost with the live front page, and `scripts/build-exact-web` builds the `/exact/` site. In a browser the radio no longer sends hold after hold ([record](../problems/exact-web-radio-hold-loop-2026-12-22.md)), and no voice, sign-in, Take or first-run control is offered there. The Campaign tab carries K22 and K9's WM0–WM12. Play is still drawn on web and plays nothing.

Replaced: nothing. The control-room HTML stays and is the source of the station and release text.

Undo: revert the commit.
