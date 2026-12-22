---
date: 2026-12-22
title: Exact Web at /exact/ beside the desktop, and story HTML at /pub/texture
class: orange
---
What: the proxy serves an Exact Web build from `PROXY_EXACT_WEB_ROOT` (default
`/var/www/go-choir/exact-current`) under `/exact/`, public like
`frontend-current`. Any page address there answers with `shell.html`; paths
that leave the root, and missing files with an extension, are 404. Only the
files `routes.json` lists as content-named are cached for good. The app reads
and writes its addresses under the document's `<base href>`, and a change of
page adds a history entry, so Back and Forward move between pages. A signed-out
`GET /pub/texture/<slug>[/v<n>]` is the desktop shell with the story's title,
canonical link, OpenGraph and Twitter tags, JSON-LD and, inside `<noscript>`,
the article, all read from corpusd's one export renderer. The choice is made by
session, not by User-Agent: a signed-in request is the computer's desktop as
before. An unknown story is 404 with the shell; a corpusd error, a policy that
refuses html or five seconds without an answer gives the plain shell, as
before. `scripts/build-exact-web` now writes the build's commit into its
temporary copy, so it writes nothing into the checkout.

Why: the Exact Web build had no address on choir.news, its deep links and Back
did not work below a base path, and a crawler or a reader without JavaScript
got an empty shell for a published story.

Proof: not proved on staging. Local: `go test -race ./internal/proxy/...`
(including a page from the real corpusd renderer on embedded Postgres) and the
`mobile/AutoradioLab` `bun test`. A built `/exact/` site served by the new
handler to a headless Chromium, with no API behind it, kept deep link, page
changes, Back, Forward and reload under `/exact/`. A story page written into
the built desktop shell showed its article first with JavaScript off. Not done:
no deploy step installs a build in `exact-current`, so `/exact/` answers 404 in
production.

Replaced: `/pub/texture/...` answering the bare desktop shell to everyone signed
out; `history.replaceState` for every address write.

Undo: revert the commit. Nothing is stored.
