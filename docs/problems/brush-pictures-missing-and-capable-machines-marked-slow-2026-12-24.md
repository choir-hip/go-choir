# The landing page lost its brush pictures, and flat fields in some test loads

Standing: built | kind: happened | settled-by: the live check of `choir.news/` shows no failed picture, and no load of the local site ends without fields

## 1. The pictures never reached the live landing page

**Evidence.** On 2026-12-25 at 01:55Z, with `66f6357fe` deployed, `https://choir.news/` asked for `/assets/brush/pigment.png`, `light.png` and `dark.png` and got 404 for each, in Chromium and WebKit. `https://choir.news/exact/assets/brush/pigment.png` gave 200.

**Cause.** The production build of the frontend copies a list of file types from `frontend/src` (`flake.nix`, the source filter of the frontend package). `.png` is not among them, so Vite left the address as it was written. The build in a checkout has the files, which is why the local proof passed.

**Correction.** The pictures are carried in the code (`frontend/src/lib/surface/brush-pictures.js`, written by `brush.mjs`) and set once as properties of the page's root. No build can leave them behind, and the page asks for nothing. B5 holds them equal to the app's.

## 2. Some test loads ended with flat fields

**Evidence.** In rounds of the built app on a busy Mac, one fresh 2000 by 1070 browser now and then showed plain rectangles: no contour, no wash. Of 67 loads in parallel on two local builds (one older than the softer fields), one on each build. None of 24 loads of `https://choir.news/exact/` and none in WebKit. No such page carried `data-slow`.

**Cause.** The browser's log of both bare pages names it: the request for the engine's late script `resize-glue-*.js` failed at the connection. No element is then told its size, so no field asks for its contour. The local test server (`scripts/exact-web-local`) kept a queue of five connections, and several browsers at once overran it.

**What we first believed.** That `slow-host.js` had marked the machine slow. It had not. Its rule was tightened anyway, as a precaution and not as this fault's correction: only a scroll within 1.5 seconds of a person's wheel or finger is timed, and three late runs of the first five are needed (stored as `choir.lateFrames`).

**Correction.** The local server's queue is 128.

**Remaining error.** The engine asks for that script once per element and does not try again, so a phone that loses this one request on a bad network keeps flat fields until the page is loaded again. Not seen live. The place to correct it is the engine (`host/web-js/observers.js`, which could use its own `retryTransient`). A capable machine that is overloaded through three real scrolls is still marked slow for a day.
