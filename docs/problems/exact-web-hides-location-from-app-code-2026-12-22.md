# Exact Web hides `location` from app code, so the app never read its own page's origin (2026-12-22)

Status: the address bar is bridged; the API origin is not fixed.

## Problem

`mobile/AutoradioLab/origin.ts` says a web build uses its own page's origin for
the API (same-origin on choir.news and every preview). The built web app never
did: it sent every request to `https://choir.news`, so a page served from
anywhere else was refused by CORS.

## Evidence

- Exact's web build replaces `window`, `location`, `history`, `document` and
  `localStorage` with `undefined` in app code (`host/web-js/build.mjs`, the
  `absent` list; `ts-fetch.js` `appGlobal`).
- A Chrome run of the built app at `http://127.0.0.1:8799/` logged CORS
  refusals for `https://choir.news/api/platform/publications/front`.
- `origin.test.ts` passed throughout: Bun has no such sandbox.

## Belief and what was done

app.json `host.web.head` (web only) now sets `window.choirWeb` with `href`,
`replace` and `onPop`, and `web-route.ts` reads and writes the address through
it. The API origin was left alone: reading it through the same bridge sends web
requests to the page's own origin, and six Exact web driver tests whose fixtures
answer `https://choir.news` URLs then fail (`axis`, `reading`,
`unfolding-transclusion`).

## Remaining

- A web build served anywhere but choir.news still calls `https://choir.news`
  and is refused by CORS. Fixing it means using the bridge in `origin.ts` and
  moving those fixtures to the page's origin, or baking `API_BASE_URL`.
- A test under Bun cannot see Exact's web sandbox; only a browser run can.
- choir.news sends no `Access-Control-Allow-Origin`, so a local page cannot
  read the live front page.
