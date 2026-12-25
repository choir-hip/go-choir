# choir.news as Autoradio 1 Exact Web with a WIMP Lens (2026-12-21)

Standing: undecided | kind: wanted | settled-by: owner approval of the Dec 26–30 slice plan and a staging proof of slice W1 (the Exact Web build serving a multi-window desktop at `choir.news` beside server-rendered `/pub/...`) | note: measured engineering spike; no production route, Exact contract or pin was changed by this document

Class: green (design record; rollback: revert). Written 2026-12-21 from `origin/main` at `768ae0844`. Read alongside [the Exact reference](../reference/EXACT.md), [Autoradio in Exact](autoradio-in-exact-2026-11-18.md), [the owner's rule that everything shared code can carry is Exact](../../AGENTS.md) and the [Rothko field design](rothko-field-visual-surface-2026-12-21.md).

**Question.** Can `choir.news` become the Exact Web build of `mobile/AutoradioLab` (Autoradio 1), with a WIMP lens (windows, icons, menus, pointer: several pages visible at once, floated, tiled, focused, resized, driven from the keyboard) in place of the Svelte desktop in `frontend/`? What exists, what does not, and what are the slices?

**How this was measured.** A scratch copy of `mobile/` (nothing written into the repo) with `mobile/.exact-src` linked read-only to the pinned checkout (`0aaf1c7924f8e912208c3bc02447da2c58ce5e30`, Exact 2), Bun 1.4.2, `sh scripts/sync-exact-package.sh`, then `bun exact.mjs web-build --out dist` and `bun exact.mjs serve dist`, driven by headless Chromium (Playwright, SwiftShader, 60 Hz) on an M-series Mac. A second scratch app, a 76-line WIMP probe, was built and driven the same way. Evidence marks follow `docs/reference/EXACT.md`: **[run]** measured here, **[src]** read from Exact's docs or source at the pin, **[inferred]** reasoned.

---

## December 22 owner decision

Bring the Exact Web replacement forward. Keep the current `choir.news`
landing page over the embedded guest desktop. On web at **840 px and wider**,
add windows, icons, menus and pointer controls. On narrow web and in the
mobile app, show a single stack with one page in front. Mobile keeps that
stack even on a wide screen.

Size prose against **each window**. Aim for 65–75 characters per line
(`65–75ch`) where space permits and wrap to fit smaller windows. Test two
documents side by side. Resizing one should reflow only its own text and
leave the other document, scroll position and Markdown preview intact.

### What moves out of Svelte

| Decision | Scope and acceptance |
| --- | --- |
| Preserve in shared Exact | Require approval before sending mail. Keep the full set of Texture editorial actions, faithful PDF and EPUB viewing, and package management in Library. Exercise each before retiring its Svelte page. |
| Keep on the web | Preserve browser cookie-backed sessions and the current landing experience. Serve direct HTML for latest and pinned `/pub/texture/...` links even with JavaScript disabled. |
| Consolidate in [Choir Desk](choir-desk-rlm-api-v0-2026-12-22.md) | Changelog becomes Activity, Compute Monitor becomes Computers, Pulse becomes Health with separate public and operator access, and live Choir-in-Choir telemetry becomes Live. |
| Drop | Leave out Web Lens, Calendar and Slides. Exact Textures can eventually present slides. Calendar can be written afresh in Exact if needed. |

## December 25: what is left before Exact replaces the desktop

Asked by the owner (relayed, 2026-12-24): Exact replaces the desktop embedded in the landing page, Autoradio joins the landing page as Autopaper has, with an easy way over to the whole Autoradio page, and passkeys work in the browser. This table replaces the dates of section 4; section 4 keeps the detail.

| # | Gap | What is true now | What closes it | Waits for |
| --- | --- | --- | --- | --- |
| A1 | Sign in and create an account in the browser | A session made at `/` already signs `/exact/` in, for both use the same HttpOnly cookie. `/exact/` itself offers no sign-in: `account-state.ts` answers `noSignIn`. The phone's path would leave a long-lived key in `localStorage`; it must not be used on the web | The web's own begin and finish routes with cookies, behind the same screen; no key is asked for or kept. Building (lane `exact-web-signin`, red) | two reviews |
| A2 | Sign-in with no e-mail typed | The web route needs the address; only the app's route is discoverable, and it answers a key | A cookie finish for a discoverable passkey (server, red) | A1 |
| A3 | Safari | No tool here drives a passkey sheet in Safari | One person signs in at `choir.news/exact/` on an iPhone and a Mac with the passkey they have | A1 live; **the owner** |
| B1 | One landing page over the Exact app | `PublicLanding.svelte` mounts the Svelte `Desktop` when it nears the view | The same place holds one same-origin frame of `/exact/` (below) | A1 |
| B2 | Autoradio on the landing page | One paragraph and a link to the App Store | A section with the story on air and Play, which plays in that same frame | B1 |
| C1 | `/` for a signed-in person | The Svelte desktop | The Exact app at `/`, addresses `/p/...` and `/pub/texture/...` | A1, D |
| C2 | `/pub/texture/...` | The proxy serves the story as HTML with the Svelte shell | The same HTML with the Exact app as its script; no second template | C1 |
| C3 | Deploy | `/exact/` is installed by hand (`scripts/deploy-exact-web`), so it can lag main | CI builds it and the deploy installs it with the commit it came from; `--rollback` stays | nothing |
| D | What the Svelte desktop does and Exact does not | The list below (D1 to D9) | Page by page, each proved before its Svelte page goes | A1 for anything signed in |

### What the desktop does that Exact does not (D)

From a survey of both code bases (2026-12-25, read from source, not exercised signed in). "Rule" is the owner's list of December 22 above; "ours" is this document's judgement, for the owner to change.

| # | Work | What is true now | Needed before C1 |
| --- | --- | --- | --- |
| D1 | PDF and EPUB opened from Files | Done in shared Exact code (2026-12-25, lane `exact-files-documents`, not yet on main): a PDF or EPUB opened from Files uses the shared document reader. The PDF shows its pages, with Open, Download and Share always, and its extracted text; the EPUB is parsed in shared TypeScript with chapters, table of contents, pictures kept under the app cache and read-aloud; places survive a reload; an unsupported file says why in one sentence with Download and Share, a failed read offers Try again. Imported books share the same parser and now show their pictures. Not proved on a phone or staging; the Svelte app still draws its own pages until the other D rows and A1 are done | yes, rule (done for Exact Web) |
| D2 | Library: list, install, update and remove packages | No such page | yes, rule |
| D3 | Texture: publish, publish as opinion, derivative and proposal; ask the desk to revise; source diagnosis; model provenance; copy and download | Reading, versions, restore, stop, and a Markdown editor with autosave are there. A rich editor is not | yes, rule |
| D4 | Asking the computer from the bar | A signed-in person can type, and nothing sends it: the browser answers no `choirAsk` (`native-answers.ts`) | yes, ours: a desktop that cannot be asked is not a replacement |
| D5 | `/recover`, `/signin/email`, `/device`, `/account/delete`, `/privacy`, `/terms`, `/support` | The Svelte app draws them | no, as long as they keep being served by it; the cutover must not take these addresses |
| D6 | Mail: attach a file, save an attachment, search, the daily digest switch. Approval before sending is there | Every attachment says it cannot be saved yet | approval yes, rule (done); the rest ours: saving an attachment yes |
| D7 | Settings: accounts, API keys, sessions, background picture, choice of computer | Missing | ours: accounts and API keys yes; the rest after |
| D8 | Live updates, notices, "restart to update", recovery after a crash | Exact polls; notices are per page | ours: recovery yes; the rest after |
| D9 | Keyboard: shortcuts, Escape, arrow keys in menus | No authored shortcuts | ours: Escape and menu keys yes |

Autoradio is the other way round: the Svelte desktop has no queue or on-air page. Exact already reads `/p/...` and `/pub/texture/...` addresses (`web-route.ts`); what is missing is the server handing it those addresses at the root.

### The frame (B1, B2)

One frame, one running app. Two copies would play over each other and write the same stored queue. The landing page stays light (350 KB compressed on 2026-12-25); the frame costs about 1.4 MB compressed and is loaded when it nears the view, or when Play is pressed. A slow phone loads it only on a press.

**Going to the whole Autoradio is the frame growing to fill the window**, with the address changed to the app's own. Nothing is loaded again, so what is playing plays on, and Back shrinks it again. A reload at that address opens the app by itself.

Tried on the live site, 2026-12-25 (`scripts/proofs/exact-embed-on-the-landing.mjs`; Chromium and WebKit, 1440 and 390 points wide): a press on a button of the landing page started speech in the frame, and its audio clock ran on while the frame grew from 1160 to 1440 and from 358 to 390 points. Ready after 1.5 to 4.3 s. Not tried: a press before the frame is loaded (a browser may then ask for a second one), a real iPhone, and Back.

### Order

A1, C3 and the survey for D at once; then B1 with B2, which a visitor sees and which leaves the signed-in desktop alone; then D; then C1 and C2 together, last, for they take the old desktop away. A change under `frontend/` restarts the Paper once, so B1 and B2 land together.

## 1. What works in Exact Web today

### 1.1 Autoradio 1 builds and boots for web **[run]**

| Fact | Value |
| --- | --- |
| Build (`web-build`, warm bun cache) | 27 s wall; needs `scripts/sync-exact-package.sh` first (it writes the package's `apple/exact.json`; without it the build stops at `use Theme from "@choir/autoradio"`) |
| Source | 91 top-level (95 total including `ago/` and `signrule/`) non-test `.contract` files, 12,435 top-level / 12,495 total lines; `app.ts` 445 lines, `api.ts` 518, `pages.ts` 239 |
| `dist/` | 12 MB on disk; `app.js` 2,147,950 B (602,429 B gzip); `app.plan` 988,464 B (215,692 B gzip); `sqlite3.wasm` 879,084 B (407,650 B gzip) |
| First load | 37 requests, 4,635 KB uncompressed, 126 DOM nodes on the first screen (onboarding step 1), 30–38 MB JS heap |
| Idle | 0 `requestAnimationFrame` calls in 2 s at 393 px, 5 in 2 s at 1440 px (no loop; the Exact runtime draws on change) |
| Horizontal overflow | none at 393×852 or 1440×900 |
| Errors | one class: `fetch('https://choir.news/api/platform/publications/front?limit=100')` blocked by CORS from `localhost`. `app.ts` hard-codes `ORIGIN = 'https://choir.news'`; served from `choir.news` itself it is same-origin |

The app is the phone app compiled for web, unchanged: at 1440×900 it draws the onboarding screen as one full-width column (see the scratch screenshot described in §2.1). Its native names (`@choir/autoradio`: 18 interface files, 35 names, 2 views; voice, bar, radio, deck, queue, simplex and the rest) have no web implementation, and `ext-autoradio-*.js` in `dist/` is a 41-byte placeholder, so a resource that asks a native module shows its `else` row **[run, src]** (`docs/reference/EXACT.md`, "native-views").

### 1.2 Exact's own multi-window primitives **[src, run on the probe]**

The probe (`/tmp` scratch, 76 lines of Contract, 3.9 s build, 146,864 B `app.js`, 588 KB `dist/`, 43 DOM nodes for three windows) exercised each primitive in a real browser:

| WIMP need | Exact primitive | Measured on the probe |
| --- | --- | --- |
| Floating panes | `column position="absolute" left=w.x top=w.y width=w.w height=w.h` over a `main position="relative"` | three windows laid out; coordinates are state, so they are persistable |
| Focus and z-order | array order of a keyed `for w in wins key=w.id`; `raise` moves a row to the end on `pointerdown` | clicking Mail's title bar changed DOM order to `[files, paper, mail]`; no `z-index` bookkeeping |
| Drag | `pointerdown`/`pointermove`/`pointerup`/`pointercancel` with `PointerEvent.clientX/clientY` | one title bar drag of 30 moves landed the window at (340,160), exactly the expected (340,160) |
| Resize | a corner grip with the same four handlers | 362×262 became 462×312 for a (+100,+50) drag |
| Keyboard shortcuts | `keycapture=key` on the root with `(k: string, e: KeyboardEvent)`; also `aria-keyshortcuts` buttons that hear their chord before any `key` handler | `Alt+3` raised Files; `Alt+W` closed the top window |
| URL routing | a root `routes` table (`desk "/"`, `win "/w/:id"`, `notfound`); `navigate=` takes link clicks and browser history | `/w/mail` drew the `win` route; `/nope` answered HTTP 404 with the not-found route |
| Responsive layout | `@media (min-width: 900px)` style blocks and Media Queries 4 ranges **[src]**; `exactViewport()` is already used by `members-stack.contract` | not exercised on the probe |
| Frame cost while dragging | the runtime redraws on change | 152 frames, p50 16.7 ms, p95 16.8 ms, one 50 ms outlier, in a 60 Hz headless browser: this proves no regression at 60 Hz, not headroom at 120 Hz |

Four traps the compiler or the runtime taught on the way, each one a day lost if met cold:

1. **A node that declares any pointer event holds the pointer.** `pointermove` on an ancestor heard exactly one event (`events=1`) while the title bar declared only `pointerdown`. The holder must declare `pointerdown`, `pointermove`, `pointerup` and `pointercancel` itself, or none of them (`contract-grammar.md`, "Pointer"). **[run]**
2. **No `xs[i]`.** Use `.at(i)` (an option) or keep a `topId` state, as the probe does.
3. **A handler's extra parameter is the event.** `pointerdown=startMove(w.id, w.x, w.y)` plus `e: PointerEvent`; `keycapture=` passes the key name as a `string` first, then an optional `KeyboardEvent`.
4. **`max(a, b)`, not `Math.max`.**

### 1.3 Server-rendered pages exist as an Exact concept **[src]**

`routes` rows take a `render` policy: `build` (at `web-build`), `request` (per request by `exact serve`, with a live API's data), `cached` (kept 60 s) and `client` (the default: the browser draws after `app.js` loads) (`docs/recipes/website.md`). The Autoradio build today declares **no** routes, so every URL is `client`.

---

## 2. Exact gaps for a WIMP multitasking lens over `mobile/AutoradioLab`

Measured in the repo (`grep` over the 91 top-level / 95 total non-test contracts): **0** `routes` tables, **0** `@media` blocks, **0** `aria-keyshortcuts`, **0** `keycapture`, **0** `navigationKey`, 45 `position="absolute"` lines in 16 files.

### 2.1 Gap list

| # | Gap | Evidence | What to build |
| --- | --- | --- | --- |
| G1 | **One page at a time.** `members-stack.contract` keeps an `order` of six open pages (`radio:`, `paper:front`, `textures:`, `file:/`, `mailbox:inbox`, `settings:root`) and `PageHost` draws exactly the top kind. The shared open set (`pages.ts`: `pg.rows`, `pg.top`, `pagesOpen`, `pagesClose`) is TypeScript and already runs on web. | `pages.contract`, `members-stack.contract`, `app.ts:289` | a `Desk` component that draws one `PageHost` per open row in a frame, not one for the top. The probe's `wins` array is the shape. |
| G2 | **No geometry.** The open set has order but no `x, y, w, h, mode`. | `pages.ts` rows carry address and title only | add `frame` to the persisted row (state `persist` is 16 KB; keep frames in `pages.ts` storage, which already persists the set) |
| G3 | **Every page's resources read the single focus.** `pg.top` is "the focus that every page's resources read" (`members-stack.contract` header). Two visible pages would both read the top page's data. | `members-stack.contract:3-7` | thread `address` through each page component (it already receives `address` and `title` props: `PageHost`) and make the page-level resources key on the prop, not on `pg.top`. This is the largest change; do it kind by kind. |
| G4 | **No responsive switch.** The phone layout stretches to 1440 px. | scratch screenshot at 1440×900: a single column, progress bar full width, buttons centred in 1440 px | one `exactViewport()` derive (`vp` exists) that picks `compact` (today's stage) or `desk` (frames) at 840 px, the width Exact's own sheet switch uses (`contract-for-humans.md`, "Navigation") |
| G5 | **No URL per window.** Pages are addressed by strings (`paper:front`), the web URL is always `/`. | `routes` count 0 | a `routes` table mapping `/` (desk), `/p/:kind/*addr` (a focused window, deep-linkable), `/pub/texture/:slug` (§3); `navigate=` already carries history and link clicks |
| G6 | **No keyboard model.** No chord, no tab order authored beyond Exact's defaults. | counts above | `keycapture` root handler (`Mod+1..9` focus window n, `Mod+W` close, `Mod+\` tile, `Mod+K` launcher), `aria-keyshortcuts` on the visible controls, a focus ring per window; the probe proves the mechanism |
| G7 | **Native names have no web provider.** 18 interface files, 35 names; `@choir/autoradio` voice, bar and radio views draw `else` on web. | `exact-package/interface/*.json`; the 41-byte `ext-autoradio` stub | a web implementation of the **non-voice** names (the owner's rule: voice is the only native code); voice on web stays a labelled absence until Web Audio is scoped. Exact 3's `local/autoradio` provider boundary is the same seam ([problem record](../problems/autoradio-exact3-named-sources-lose-runtime-state-2026-12-19.md)). |
| G8 | **Origin is a constant.** `ORIGIN = 'https://choir.news'` in `app.ts`. | `app.ts:64` | read `import.meta.env.API_BASE_URL` (the recipe's way) so staging, a candidate computer and `localhost` serve the same build; same-origin on `choir.news` needs no CORS |
| G9 | **Bundle weight.** 4.6 MB uncompressed, 37 requests, before any page data. The Svelte desktop's `app-*.js` is 357 KB and `shell-slots-*.js` 307 KB (measured in the same session). | §1.1 | measure the compressed first-paint transfer on staging before slice W1 ships to signed-in users; `render=build` for the desk chrome so the first paint does not wait for `app.plan` (988 KB) |
| G10 | **The Rothko field has no Exact consumer.** `frontend/src/lib/surface/field-surface.js` is a Svelte action on the DOM. | [Rothko field design](rothko-field-visual-surface-2026-12-21.md) | the digest, colour and geometry modules are dependency-free ES modules that run in Exact/Bun; an Exact `canvas surface=` or the SVG mask tier carries the plate. Decide in slice W4; do not block W1 on it. |

### 2.2 What is not a gap

- **Shared state across panes** is already solved: the open set and the `Autoradio` component's states are one store; the probe's windows share `wins`, `topId` and `events` without any bridge. The gap is G3 (per-window data keys), not state sharing.
- **Drag, resize, raise, shortcuts, deep links, 404s** work (§1.2).
- **Sign-in on web** uses `@exact/passkeys` with `auth.passkey choir.news`, the same relying party the Svelte site uses; `app.json` already lists `deploy.store.web`.

---

## 3. `/pub/...` articles, `export_html.go` and the Exact desktop

**Today.** Published stories are addressed `/pub/texture/<slug>` (bare, latest) and `/pub/texture/<slug>/v<n>` (pinned). `internal/platform/export_html.go:renderPublicationHTML` renders a standalone HTML document for `GET /api/platform/publications/export?route=…&format=html`: `<title>`, `og:image`, `og:image:alt`, `og:title`, `og:description` and `twitter:card` **only when the story has an image**, a `choir-export-profile` meta, `application/ld+json` (`publicationJSONLD`), the source manifest and the article body. It emits no `og:type`, `og:url`, canonical link or `twitter:title` (read at `768ae0844`, lines 69–100). `docs/system-map.md` §8 describes public pages as served beside the owner-computer desktop by the signed-out host shell (`frontend-current`). **Not traced in this spike:** which process answers a crawler's `GET /pub/texture/<slug>` today; confirm before W2.

**Rule.** *A story URL is a document first and a window second.* Search engines, link unfurlers and the `choir` CLI get HTML with no JavaScript; a person with the desktop gets that same URL as a window.

1. **Keep `/pub/texture/...` server-rendered and canonical.** The edge answers it with `renderPublicationHTML`'s document (add `og:type=article`, `og:url`, `<link rel="canonical">`, `twitter:title` and `twitter:description`, and emit the Open Graph block whether or not there is an image) plus one `<script type="module" src="/app.js">` and the desk shell's `<noscript>`-safe markup. The Exact app is an **enhancement** of that document, never its precondition.
2. **The Exact desktop owns `/`, `/p/...` and `#`-free app paths.** `routes`: `desk "/"`, `window "/p/:kind/*addr"`, and `story "/pub/texture/:slug"` with `render=request` so Exact's own `serve`/edge renders the same story document for the route; where the edge is the Go service, the Go renderer stays the single source and the Exact route is `client` (it adopts the server HTML as its first window). Either way **one renderer per URL**: no second article template.
3. **Adoption, not replacement.** When the desktop loads on a `/pub/...` URL it opens that story as a window in the `desk` and keeps the URL; closing the window leaves `/` in history. A visitor without JS keeps the document.
4. **Cards and the `choir` CLI** continue to read `export?format=html|txt|md`; nothing in the WIMP lens changes that API.
**Built 2026-12-22, not deployed** (rule 1, for the Svelte desktop that still owns `/`): the proxy answers a signed-out `GET /pub/texture/<slug>` with the host shell plus the story's head tags and a `<noscript>` article taken from `renderPublicationHTML` ([change](../changes/2026-12-22-exact-web-proxy-route-and-pub-html.md)). `og:type`, `og:url` and the canonical link were already in that renderer's output (`ca9850bc0`). `/exact/` serves the Exact build beside it.

5. **Checks that keep this honest** (slice W2): for three stories, `curl -s https://choir.news/pub/texture/<slug>` must contain the title, `og:title`, `og:url`, the canonical link and the article text with JavaScript disabled; a Playwright run with JavaScript enabled must find the same story as the focused window with the same `location.pathname`.

---

## 4. Cutover sequence (original December 26–30 estimates)

The December 22 decision brings this work forward. The dates below record
the original estimates. Keep the proof order and restore Paper health first.

Each slice names its proof and its rollback. Nothing ships behind a switch (operating contract): the old Svelte desktop is replaced by a route-level cutover only after its slice's proof, and the rollback is reverting the deploy commit, not a flag.

| Day | Slice | Scope | Proof (staging, `choir.news`) | Rollback |
| --- | --- | --- | --- | --- |
| Dec 26 | **W0 Origin, route table, web providers** | G8 (`API_BASE_URL`); add the `routes` table (`/`, `/p/:kind/*addr`, `notfound`); web implementation of the non-voice `@choir/autoradio` names or a labelled `else` for each (G7); `web-build` in CI beside the Svelte build | `bun exact.mjs test web` green; the built app signs in with a passkey on `choir.news`; front page and one story load with no CORS error; transfer size and DOM nodes recorded | revert; the Svelte desktop is untouched |
| Dec 27 | **W1 The desk** | G1, G2, G4: `Desk` draws one framed `PageHost` per open row at ≥ 840 px; compact stage below it; drag, resize, raise on pointer (the probe's code, four handlers on each holder node); frames persisted in `pages.ts` | Playwright at 1440×900: open Paper, Mail, Files, drag, resize, reload, frames restored; at 393×852 the compact stage is unchanged; 0 horizontal overflow; idle RAF 0 | revert the desk component; `PageHost` single-stage path stays |
| Dec 28 | **W2 Keyboard, URLs, `/pub`** | G5, G6, §3: chords, focus rings, `/p/...` deep links with back/forward, `/pub/texture/...` adoption as a window; the Go document gains `og:url`, canonical, `og:type`, `twitter:title` | the §3 curl and Playwright checks on three stories; `Mod+1..9`, `Mod+W`, `Mod+K` driven by the Exact test driver and by Playwright | revert the route rows and the Go meta addition (`orange`) |
| Dec 29 | **W3 Per-window data** | G3, the riskiest slice: page resources key on `address`, so two visible pages read two different documents; do it for Paper, Reader, Textures, Files, Mail, Settings in that order, one landing each | two Paper windows on two stories render two stories; an edit in one does not change the other; `bun test` for `pages.ts` and the page's data module | land per kind; revert one kind at a time |
| Dec 30 | **W4 Cutover and Rothko fields** | G9, G10: `render=build` desk chrome, a measured first paint; route `/` to the Exact build for signed-in owners **after** W1–W3 proofs pass, signed-out `/` keeps the Svelte `PublicLanding` (field surface, this change) until the Exact landing route is proved at parity; the Rothko plate via the SVG mask tier first | deployed commit verified; first-paint and transfer numbers against §1.1; owner walk-through | route table revert; the Svelte desktop remains deployable for one more release |

**Residual risks, said plainly.**

- The Exact 3 cutover trial (2026-12-19) found that module state is not carried between named-source calls and that the web port needs app-owned `local/autoradio` and `local/passkeys` providers. This plan stays on the **Exact 2 pin**; moving the pin during Dec 26–30 would invalidate §1.
- W3 touches every page's data keys. If it cannot finish for all kinds by Dec 29, the desk ships with **one live data window plus fixed-content windows** (window chrome for all, per-window data for the kinds that landed) and says so on the page, rather than showing two windows with the same data.
- Web playback is still unproved. Test [mesm-tts](../reference/MESM-TTS.md) with a Choir Desk Texture before offering Play.
- The probe's frame numbers come from a 60 Hz headless browser and say nothing about a 120 Hz display or a real GPU.
- The 15 Autoradio page kinds do not cover all 24 Svelte packages. Verify the preserved workflows above before cutover.

**Not proved by this document:** a staging deploy of any Exact build to `choir.news`; the compressed first-paint transfer; real-device frame time; the Go edge's handling of `/pub/...` for crawlers (§3, "Not traced").
