# The first press on Exact Web asked for an idle callback that Exact blocks

Standing: built | kind: happened | settled-by: the live check of `/exact/` shows no page error on the first press, and an open audio output after it

**Problem.** From about 01:36Z to the fix on 2026-12-25, the first press anywhere on `choir.news/exact/` threw `requestIdleCallback() is unavailable in
data sources`. The audio output was then not opened ahead of time, on that press or any later one.

**Evidence.** The live check after the deploy of `66f6357fe`, in Chromium and WebKit. Play still made sound in both: every action that plays opens
the output itself.

**Cause.** `deck-web.ts` asked `typeof requestIdleCallback === 'function'`. Exact replaces the function for data modules with one that throws, so the
question is answered yes. The unit tests run outside Exact and had no such stand-in, and the speed check before the landing took the
missing work for the gain.

**Fix.** The page's own head script waits (`choirWeb.idle` in `app.json`), only in Chromium; anything else opens the output inside the press as before.
The test now gives the module a `requestIdleCallback` that throws. Live checks fail on any page error.

**Remaining.** The speed of a first press was measured without the output being opened at all; it has to be measured again.
