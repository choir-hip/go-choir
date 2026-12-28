# Clean Exact 3 first journey — Web proof (27 December 2026)

## December 28 follow-up

The December 27 record below preserves the original five-track sample,
three tests, four upcoming rows and screenshots. Those counts describe
that build only. The follow-up removed the cap and refreshes both lists
on a move that leaves fewer than seven tracks ahead. Each route and cut
can appear once. Playing the same track again moves its Heard row to
the top. The reader refuses a missing or different route.

Run `bun test mobile/Autoradio3/domain.test.ts` from the repo root.
Build from mobile/Autoradio3 with `exact --static-web build . --out /tmp/k26web28`
and run `STATIC_WEB=/tmp/k26web28 node regressions.mjs` there. FRONTEND
can point to a separate frontend checkout with Playwright installed.
The build reported 115 compiler warnings. Six domain tests and 16
offline Chromium checks passed. See [domain results](exact3-clean-journey-2026-12-27/domain-20261228.log)
and [fixture results](exact3-clean-journey-2026-12-27/fixtures-20261228.log).
No live stale-response rerun or real playback proof for this change.
An unchanged feed cannot supply additional tracks.

## December 27 baseline

First clean Exact 3 client slice, in local lane `k26-clean-journey` only
(branch `k26-clean-journey`, base `be228e5c1a`). No production deployment,
push, store action, account or server-data mutation occurred. This is the
first real journey implementation after the M0 baseline/contracts record; it
is not the parked staged preview and carries no Exact 2 runtime code.

## What was built

Clean app directory: [mobile/Autoradio3](../../mobile/Autoradio3/app.contract).
- Clean Exact 3 app pinned at `f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8`
  (existing Exact 3 pin). No compatibility adapter, no staged AutoradioLab
  copy, no Exact 2 contracts, no TinyVoca.
- One root client (`app.contract`) with two Exact routes: `/` (radio) and
  `/read?page=...` (pushed reading screen). The router owns browser Back,
  visible Back, Close and the platform stack; Android system Back and iOS
  stack Back use the same route stack (device proof still open, below).
- Real public reads: `GET /api/platform/publications/front?limit=100`,
  `GET /api/platform/podcast-clips?limit=200`, and
  `GET /api/platform/publications/resolve?route=...`. `app.ts` joins front
  stories to clips by canonical `story.route` (max five) and projects the
  resolved `render_model` into display blocks. The queue is local app state,
  not a canonical Texture document.
- Clip source version and article revision are **separate**:
  `clipVersion = clip.story.version`, `articleRevision = front.latest_revision`;
  the reader shows `ARTICLE v<resolved> · choir.texture_doc.v1 · CLIP v<clip>`.
  When the resolved article is newer than the clip, a visible
  `reader-newer` note says `clip source vX → resolved vY`; a route mismatch
  shows `reader-identity-warning`. Audio is never relabelled as the latest
  article revision.
- Source span identity is preserved through projection: every display block
  carries `spanId`, `textHash`, `start`, `end`; the reader's keyed blocks use
  `spanId|blockId`.
- Built-in Exact 3 `audio` element plays real public `audio_url` with Web
  media fragment `#t=start,end`; Play/Pause/Next, elapsed/remaining,
  loading/failed/on-air states, Heard, Up next and automatic advance at clip
  end work. The persistent bottom bar remains while reading.
- Signed-out public-paper banner has a dismiss button (`signedout-dismiss`)
  that hides the banner without stopping public listening. No duplicate
  "Play the public paper" card exists.
- Actual Rothko Triad material: [themes/rothko.json](../../mobile/Autoradio3/themes/rothko.json)
  and the four brush PNGs from `mobile/AutoradioLab/assets/brush/` are copied
  byte-for-byte into the clean app; painting uses those values/assets and
  serif/system typography. Reduced motion disables the reader entrance
  animation and pulsing marks via `exactViewport().prefersReducedMotion`.
- Gaps to full Texture, theme and motion fidelity are listed below and are
  intentionally recorded rather than claimed as parity.

## Proof (live, signed-out)

Served the static build from a local same-origin proxy to
`https://choir.news` (no cached fixtures in the proof path). Fresh headless
Chromium contexts, signed out. Commands run from the lane root on 27 December:

```sh
cd mobile/Autoradio3
exact check web .                         # pass (warnings; see gaps)
exact --static-web build . --out /tmp/autoradio3-dist   # pass, 135.4 kB page / 31.1 kB compressed

# from lane root, with the static build served at http://127.0.0.1:8788
BASE=http://127.0.0.1:8788 OUT="$PWD/docs/evidence/exact3-clean-journey-2026-12-27" node mobile/Autoradio3/journey.mjs
BASE=http://127.0.0.1:8788 AUTO=1 node mobile/Autoradio3/journey.mjs
BASE=http://127.0.0.1:8788 node mobile/Autoradio3/regressions.mjs
(cd mobile/Autoradio3 && bun test domain.test.ts)
```

Results: `journey: PASS`, `journey: PASS` (auto), `regressions: PASS`,
`3 pass, 0 fail` (7 expects). Logs and hashes are in
[exact3-clean-journey-2026-12-27/](exact3-clean-journey-2026-12-27/).

Playwright checks proved on 430x932 and 1440x1000:
- live public front/clips/resolve responses HTTP 200; no duplicate public-paper
  text; one `Playing Next` queue with 4 upcoming and `Heard` initially 0;
- signed-out banner visible with dismiss accessible; dismiss hides it and
  public Play remains;
- Play -> `On air`, real public audio advances, elapsed advances;
- Pause -> `Paused`, audio position stops; Play resumes without restart;
- Next -> title changes, Up next count decreases, Heard increments, new
  segment `On air` with real audio;
- Read story -> URL `/read?page=...`, current story title, live resolve 200,
  `choir.texture_doc.v1` version line, canonical render blocks, persistent
  player bar with current title/play control; audio advances while reading;
- article scrolls without losing focus; browser Back returns to `/`, closes
  reader, restores home scroll anchor, restores focus to `radio-onair-cta`
  (`Read story`), playback continues; reopening restores article scroll
  position; visible Close (window Close control) and visible Back both restore
  radio scroll/focus with playback continuing;
- reduced motion: reader entrance `animationName: none`; normal motion:
  `readerIn`;
- automatic advance at clip end while reading: reader keeps its story, bar
  follows the new segment, status stays `On air`, focus remains `reader-close`,
  and closing returns focus to `Read story` for the new segment (28.1 s).

Regression harness (test doubles only in the test file; never shipped):
- empty overlap (front story with no clip, clips with no front story): UI
  states `No public clips for the front page right now.` and shows no invented
  track and an explicit empty Playing Next;
- stale resolve after Back then Next: held A resolve released after the
  current segment becomes B does not replace B's title/version label, reopen
  reader or stop B's playback; opening B shows B and passes identity check;
- older clip vs newer article: front v4 + clip v3 + resolved v4 shows
  `CLIP v3 · FRONT v4`, reader `ARTICLE v4 ... CLIP v3`, and the explicit
  `Newer article than this clip: clip source v3 → resolved v4.` note with no
  identity warning;
- `domain.test.ts`: clip version 3 vs front 4 separated; empty overlap yields
  an empty queue; projected blocks retain id/spanId/textHash/start/end.

### Concrete version problem observed live

At about 20:09 UTC the live join of `front?limit=100` and
`podcast-clips?limit=200` had six story-route matches; the first selected
track had `clip.story.version = 3` while `front.latest_revision = 4`; the other
four selected pairs were 3/3, 3/3, 2/2, 2/2. An earlier in-progress version of
`prepareQueue` used `latest_revision || clip.story.version` for one field,
which would have relabelled the clip's audio as v4. It now retains both fields
and the regression above reproduces the old/new split without relying on the
live feed staying unchanged. `regressions.log` also captured a live stale
request case where track A was `CLIP v3 · FRONT v4` and track B was
`CLIP v3 · FRONT v3`.

## Artifacts

[exact3-clean-journey-2026-12-27/](exact3-clean-journey-2026-12-27/):
`web-phone.webm` (430x932 journey), `web-wide.webm` (1440x1000 journey),
phone/wide PNG stills (initial, playing, next/reader/back as applicable),
`journey.log`, `journey-auto.log`, `regressions.log`, `domain-test.log`,
`journey-api.json`, and `captures.sha256`. All URLs are localhost or public
Choir/audio origins; no secrets or device identifiers are included.

## Gaps and residuals (explicitly not yet full fidelity)

1. **Phone clean builds/proofs not run.** The Mac was under memory/CPU
   pressure and the simulator was shut down by the orchestrator. `exact check
   ios` / `exact check android` at this installed toolchain refuse
   `node.Audio` (and iOS `host.ios.backgroundModes`) as requiring a standalone
   source build/host pack, and Android refuses `scrollBy`; no clean device
   build was made. Therefore Android system Back and iOS visible/stack Back
   are routed through the Exact 3 route stack but not device-proved; the Web
   proof covers browser Back, visible Back, Close and focus/scroll restoration.
   Web audio uses `#t=start,end`; native audio fragment/seek behavior is
   unproved. Cross-platform scroll restoration should avoid Web-only
   `scrollBy` when building phones.
2. **Voice/Mesm narration is not in this slice.** Public podcast clips provide
   real public audio for the first journey; no TinyVoca and no system TTS.
   There is no native Mesm engine; see [MESM-TTS.md](../reference/MESM-TTS.md)
   for actual-vs-target and feasibility. Exact 2 Web already has Phase 1 Mesm
   rotation; Exact 2 iOS 1.2 has TinyVoca default plus optional Kokoro/Phonon
   Core ML packs (native Phase 2 rotation not wired; `NATIVE_VOICE_MAP` is
   only a mapping), Android reports TinyVoca synthesis unavailable, and host
   `/api/autoradio/thin/speech` is 503 without host TTS. So v1.2 true Mesm
   rotation is not feasible without a new native engine/host TTS; existing
   native voices are the only v1.2 narration path.
3. **Texture fidelity.** This slice renders the resolved canonical
   `render_model` (headings, paragraphs, quotes, list items) via a small text
   projection; `spanId`, `textHash`, `start` and `end` are retained in state,
   but full `body_doc` AST source refs/citations, transclusions, figures,
   v4 charts/graphs/scenes, variables, editable state, and shared
   reader/blocks contracts are not implemented. It shows the resolved version
   permalink and schema, not a full source/revision browser.
4. **Theme fidelity.** Only the Rothko Triad palette/asset material is wired,
   with hardcoded colors; the other bundled themes, scheme switching,
   appearance/settings UI, user themes, contrast gates and shared theme token
   runtime are not yet ported. Fonts are system serif/system/mono rather than
   the exact theme token stack.
5. **Motion fidelity.** Reader entrance and pulse animations respect reduced
   motion, but the full Autoradio/Autopaper motion system (window choreography,
   field contours/painterly washes, layout transitions, press feedback, theme
   motion tokens) is not yet ported. Compiler warnings (~109 on Web) remain,
   mostly one-scheme hardcoded colors and three width-padding warnings.
6. **Sign-in/account access.** Signed-out banner dismissal preserves public
   listening; real sign-in/account access and Settings are not wired in this
   first slice. Sign-in reachability after dismissal remains a product gap.
7. **Queue/state.** Queue/heard state is local in-memory app state in this
   slice (per existing contract decision), not persisted across reload and not
   a canonical Texture document; real deck/journal/background/route session
   semantics and lock-screen media metadata are not implemented yet.
8. **Desktop/windows.** Wide Web centers a single radio window and an
   overlapping AUTOPAPER reader window on the same painted field; multi-window
   management, focus restore across arbitrary windows, launcher, chat,
   settings, shows/files/mail are outside this first journey slice.
