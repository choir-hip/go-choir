# Choir Desk: the `choir.desk.snapshot.v0` API

Standing: undecided | kind: wanted | settled-by: nothing yet; the owner asked on 2026-12-22 for a spike that helps design this API

> Continued by [choir-system-definition-2026-12-24.md](choir-system-definition-2026-12-24.md) §4–§5: every doc becomes an Exact Texture tracking GitHub, the Choir Desk RLM synthesizes doc/code change report textures, and any added GitHub repo becomes a full repo desk (Choir Desk moves to an icon on page 2 of a swipeable 3×3 grid).

The owner, 2026-12-22: "we should make a choir desk web app with exact. we can
get all of our docs and live data visualized in it. just making it work now as a
spike will help us design the api for fitting it as a rlm inside choir. and
making the ui will be v0 of the ui inside choir.news and autoradio 1 apps".

## What Choir Desk produces (owner, December 22)

Choir Desk is the staging ground for [K24](../definitions/choir-exact-textures-cutover-and-markdown-deprecation-2026-12-22.md).
Prove notes, interactive briefings and efficient edits here before moving
all desks to Exact and retiring Markdown Texture authoring. Previewing a
repository file leaves its source unchanged.

Choir Desk is to be a **Texture-producing desk**. A reader opens a document
and gets an automatic Markdown preview in that window. The desk also prepares
campaign briefings, reports from live telemetry and declarative `graph`
diagrams in Exact Textures. The canonical version goes through Texture
custody. A snapshot is a way to read the result.

Autoradio plays those Textures aloud. For immediate speech in a browser,
test [mesm-tts](../reference/MESM-TTS.md). When Choir itself is news, cover
a Choir release as one would a Claude, Gemini, GPT or DeepSeek release.
Autopaper can embed the relevant public passage or diagram by reference
(transclusion). Pin the source Texture, revision, block, producer, underlying
evidence and measurement time so readers can trace the claim after updates.
Keep private operational records out of public Textures and speech.

## Live Choir-in-Choir telemetry (proposed `choir.telemetry.v0`)

1. A compact read route in the Paper guest reports the measurement time,
   pending work, last completed flush, publication progress and disk usage.
   Read current counters without loading the full event history.
2. The host checks owner authority and combines that reading with placement,
   deploy and health data. Return a timestamp and availability for each
   source. A missing guest leaves a dated last reading or an unknown state.
   Never route this aggregate through the public snapshot or ship it in a build.
3. One shared Exact **Live** tab in Choir Desk serves web and Autoradio 1,
   with no new Swift or Kotlin. Activity absorbs Changelog, Computers absorbs
   Compute Monitor and Health absorbs Pulse. Keep the public health summary
   separate from operator diagnostics. Check that signed-out readers cannot
   retrieve owner data and that stale readings cannot appear healthy.

The [web cutover](choir-news-exact-wimp-lens-2026-12-21.md) keeps the
landing page and adds desktop windows only on wide web. The same Texture
opens on the mobile stack. Test one briefing through preview, playback and
a pinned public excerpt, then update the briefing and verify the excerpt.

## What is built, and what is not

Built: the shapes, the shared Exact page, and a developer script that writes a
snapshot from this repository; `/exact/` is live, and `lane/choir-desk-live-health`
(queued behind `paper-train-3`) adds the unauthenticated coarse public live
paper-health read (`/api/desk/choir/public-telemetry`) plus the fail-closed
stale-snapshot guard (`generatedAt` older than `STALE_AFTER_MS` displays
`Unmeasured` / `stale (unmeasured)` and never `Broken` or `Healthy`).
**Not built:** any Go RLM, any custodian-written `choir.texture_doc.v4` Choir
Desk Texture, or any self-Texture. The app never claims the desk is live data
unless a live read succeeded: every screen says whether it is showing live
telemetry, a cached read, or the shipped snapshot.

## Upgrade path: v0 snapshot (stale-snapshot guard) -> v2/v4 Exact Textures

1. **v0 snapshot + stale-snapshot guard (current / `lane/choir-desk-live-health`):**
   - `scripts/build-exact-web` refreshes the shipped public-tier snapshot (`choir-desk-snapshot.json`) offline.
   - Signed-out views read only `/api/desk/choir/public-telemetry` (coarse health status and newest story age; zero owner diagnostics, commits, VM/computer IDs, alerts, or internal errors). Owner diagnostics remain strictly gated behind `/api/desk/choir/telemetry`.
   - When live telemetry is unreachable or the snapshot's `generatedAt` is stale (`> STALE_AFTER_MS`), both Live and Overview fail closed to `Unmeasured` / `stale (unmeasured)` and never show `Broken` or `Healthy` from stale data.
2. **v2 (`3.0.0`, live) -> `choir.texture_doc.v4` (lock `4.0.0`, next milestone):**
   - Vocabulary lock `3.0.0` is taken by `BlockTransclusion` (`bebdbc0a6`; `internal/texturedoc/lock/3.0.0.json` is immutable). All v1, v2 (`2.0.0`/`2.1.0`), and `3.0.0` decoders stay live.
   - Visualizations for Choir Desk (`chart`, `graph`, `scene`, and pure `StateAt`) are built as **`choir.texture_doc.v4`** (lock `4.0.0`, [texture-doc-v4-visualizations-2026-12-25.md](texture-doc-v4-visualizations-2026-12-25.md)), produced through Texture custody instead of snapshot, Markdown, or HTML scraping.
   - Converting Choir Desk to custodian-accepted `v4` Textures is the primary acceptance evaluation proving Exact Textures work end to end (see [texture-typography-columns-and-rothko-transclusion-2026-12-23.md](texture-typography-columns-and-rothko-transclusion-2026-12-23.md), [choir-system-definition-2026-12-24.md](choir-system-definition-2026-12-24.md), and [K24](../definitions/choir-exact-textures-cutover-and-markdown-deprecation-2026-12-22.md)).

| Part | File |
| --- | --- |
| Shapes (normative for v0) | `mobile/AutoradioLab/choir-desk-types.contract` |
| Validation and sources | `mobile/AutoradioLab/choir-desk.ts` |
| Page | `mobile/AutoradioLab/choir-desk.contract` |
| Shipped data | `mobile/AutoradioLab/choir-desk-snapshot.json` |
| Generator | `scripts/choir-desk-snapshot.py` (`--live`, `--selftest`) |

## Roadmap W1–W4 (Opus 5.6's design, 2026-12-22)

A direction, not built except W1. None of the names below exists in the code.

| Step | What | State |
| --- | --- | --- |
| W1 | The page plays locally and builds for `/exact/`: `scripts/exact-web-local`, `scripts/build-exact-web`; a browser with no player asks for no radio work and offers no voice or sign-in control. | scripts built; `/exact/` is live; live public telemetry fix queued on `lane/choir-desk-live-health` |
| W2 | Data as records: `choir.dataset` and `choir.public_dataset` are separate kinds with a physical fence between them (a public reader cannot reach a private dataset), read by four REPL verbs: `DataHead`, `DataOpen`, `DataSeries`, `DataDiff`. | not built |
| W3 | Texture blocks `chart`, `graph` and `scene` as **`choir.texture_doc.v4`** (lock `4.0.0`; `3.0.0` is already taken by `BlockTransclusion`, landed in `bebdbc0a6`). See [texture-doc-v4-visualizations-2026-12-25.md](texture-doc-v4-visualizations-2026-12-25.md). | specified (V4-0), not built |
| W4 | One pure `StateAt(resolvedScene, frame)` drives the interactive web/Exact view, Autoradio narration cues, an FFmpeg MP4 render and a 48 kHz live broadcast (part of `choir.texture_doc.v4`). | specified (V4-0), not built |

## The route a desk RLM would serve

`GET /api/desk/choir/snapshot` returns one `ChoirDeskSnapshot`:
`schemaVersion`, `meta`, `paper`, `campaign`, `learning`, `architecture`,
`docs`, `bigPicture`, `liveFront`.

The client's rules, which a server implementation can rely on:

- `schemaVersion` must equal `choir.desk.snapshot.v0`, or the answer is ignored.
- Every field of every shape is required; unknown fields are dropped. A wrong
  type anywhere rejects the whole answer and the last good data stays.
- Numbers not measured are `-1`; text not known is `""`; `paper.measured=false`
  means health was not read, and is never shown as healthy; `reasons` carries the
  checker's failures or warnings.
- `paper.healthStatus` is `ok`, `degraded`, `broken` or `unknown`.
- The request is sent only on the page's Refresh, with no credential. The shipped
  snapshot answers on open, offline included.
- `liveFront` in the snapshot is a fallback. The page reads the public
  `/api/platform/publications/front?limit=8` itself.

## Two tiers

The owner's ruling of 2026-12-22 (K9 mission, on main): a public Choir Desk with
no PII and no exact live host or VM operations, and a deeper owner-private view.
The shipped snapshot is the public tier: coarse `healthStatus`, the newest
story's age, no HTTP status, memory, OOM count, alerts, reasons or deploy ids.
`--owner --out FILE` writes the exact figures for local use; never commit it.
Not decided by this spike: whether the campaign, architecture and calibration
text, parsed from repository docs and shipped in app builds, is all public-tier.

## Open questions for the desk RLM

1. **Who may read it.** The exact figures belong on an owner-only route. The
   spike sends no credential and the route does not exist.
2. **Custody.** A Choir Desk would be a package desk with its own data custody
   ([agent product doctrine](../agent-product-doctrine.md)); it should read
   campaign, health and calibration through records, not by parsing Markdown and
   an HTML page as the script does.
3. **Versioning.** Which changes warrant a new `choir.texture_doc.v4`
   briefing on the tape (preserving historical v2/`3.0.0` revisions), and which
   only refresh the Live tab?
4. **Authored content.** Station text is parsed from the control-room HTML.
   Pipeline, slices, deletions, bottlenecks, law names, stroke invariants and the
   product sequence are written in the script. An RLM must own these as records.

## Web

In `mobile/AutoradioLab`, with `EXACT2` naming an Exact checkout:

```
EXACT2=<checkout> bun exact.mjs web            # then http://127.0.0.1:8765/?page=choir-desk  (or /#/p/choir-desk)
EXACT2=<checkout> bun exact.mjs web-build --out dist
EXACT2=<checkout> bun exact.mjs serve dist     # then http://127.0.0.1:8765/p/choir-desk
```

On choir.news the proxy serves the `scripts/build-exact-web` output under
`/exact/` from `PROXY_EXACT_WEB_ROOT` (default
`/var/www/go-choir/exact-current`), with any page address answered by
`shell.html`. No deploy step installs a build there yet, so it answers 404.

The desk is also in the menu: the mark, then the Choir Desk icon on the second page of icons.

**Addresses** (`web-route.ts`, over `desk-layout.ts`'s codec; web only). The
launch address is read from `#/p/...`, `?page=...` or the path below the
deployment base (the document's `<base href>`), and the page in front is written
back under that base: a change of page adds a history entry
(`history.pushState`), the launch write and the write after Back or Forward
replace; `popstate` brings the named page forward. A page with no readable
address is written as the base itself. Exact hides `location` and `history` from app code, so app.json's
`host.web.head` hands them over as `window.choirWeb`; native hosts never read
it ([problem record](../problems/exact-web-hides-location-from-app-code-2026-12-22.md)).
On a launch that names a page, the first-run offer waits for the next launch.

Limits:

- Exact's dev server (`bun exact.mjs web`) answers 404 to `/p/...`, so there the
  app writes `/?page=...`. A launch on a path keeps paths.
- `exact serve` answers `/p/...` with status 404 and the app shell: it opens and
  reloads, but a static host for staging needs its single fallback page set to
  `shell.html`. No staging deploy of Exact Web was made here.
- A plain `exact web` or `exact serve` on localhost shows the snapshot's
  stories and says so: the app calls choir.news, which sends no CORS header.
  `scripts/exact-web-local` avoids this.

**Play it locally:** `./scripts/exact-web-local` builds the web app with its API
at `http://127.0.0.1:8765`, serves it (any page address answers with the app
shell) and relays public `GET /api/...` reads to choir.news. Other methods get
405, other paths 403, and no cookie or key is sent on.

**The `/exact/` build:** `scripts/build-exact-web --out DIR` builds a copy of the
app with base `/exact/` and without the two Google sign-in grants. It has not
been deployed. On 2026-12-22 it was tried locally under `/exact/`, served by the
proxy's handler to a headless Chromium with no API behind it: deep link, page
changes, Back, Forward and reload stayed under `/exact/`.

On web the radio's Play control is still drawn and plays nothing.
