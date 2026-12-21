# Layout as Content: Texture-as-Layout, Transclusion Unfolding, Visual Surfaces, and Typography (2026-12-21)

Standing: undecided | kind: wanted | settled-by: owner review of this design, mobile compute-bounds prototype for visual surfaces, and the first unified Texture-unfolding Autopaper build on Exact | note: new design direction capturing the owner's 2026-12-21 principles; nothing in this document is built yet.

Class: green (design doc). Rollback: revert. Written 2026-12-21 from `origin/main` at `fdf94998c`.

Read alongside [Textures ARE Exact and Yaegi RLM audit](textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md), [Autoradio Gzhel, Simplex, and Scripta unification](autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md), and [the operating contract](../../AGENTS.md).

---

## 1. Core Thesis: Inversion of Layout Control

> "We need more, better, inversion of, control of layout. All the way to the typography, eventually. With Exact and Texture, we turn layout into content, updated at the speed of tokens." — owner, 2026-12-21

Today, layout is frozen in application code (separate Autopaper, Reader, and Texture apps), while content is treated as plain text poured into rigid chrome. That inversion is backwards for an automatic computer whose desks compose live work continuously.

The new design direction inverts control:

1. **Layout is content.** Spatial arrangement, fold/unfold state, editorial hierarchy, surface treatment, and typography belong to the **Texture** (`choir.texture_doc.v2` + Exact), not to separate hardcoded apps.
2. **One unified Exact Texture surface.** Autopaper, the story reader, and personal Texture documents collapse into a single Texture renderer. Updating a layout — a front page, a story's reading composition, a briefing, or a custom edition — happens **at the speed of tokens** (authored, revised, and streamed by desks or the owner inside the Texture itself), never waiting on an app release.
3. **Typography and visual surface are first-class.** Turning layout into content extends from macro page structure all the way down to typographic voice, headline coloration, and the procedural visual fields ("visual textures") that hold content and mask imagery.

---

## 2. Autopaper *is* a Texture: Transclusion Unfolding

Autopaper and Texture are separate apps today; moving Texture to Exact exists to end that split.

### 2.1 The Edition as a Texture
An Autopaper edition — the Front Page, My Edition, a section, or a prompt-composed edition — **is itself a Texture** whose content blocks are **`BlockTransclusion`s** referencing Story Textures (`TextureTarget`, see §4.5 of [textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md](textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md)):

- Each transclusion carries a **projection / fold state**: e.g. `brief`, `card`, `lead`, or `open` (unfolded).
- The Autopaper editorial formatting (masthead, lead prominence, clusters, briefs, section rivers) is **part of the edition Texture's content**, not external app scaffolding.

### 2.2 Unfolding in Place
Tapping or clicking a headline does not switch apps or push a separate reader view:

- **The transcluded Story Texture unfolds in place** — visually, a nested visual field (a new `rothko_field` / Color Field) emerging smoothly from within its parent edition field, or expanding to full reading focus.
- **Recursive uniformity:**
  - An edition Texture unfolds a Story Texture.
  - A Story Texture unfolds a cited or referenced earlier Story Texture (`texture_ref` / `BlockTransclusion`) by the exact same mechanism.
  - Any personal Texture document (note, dossier, briefing) can transclude live Autopaper stories, sections, or entire editions using the exact same block.
- Every unfolded Texture automatically carries the full Texture substrate: inline citations, source inspection, revision history, live agent revisions, and audio/radio playback.

### 2.3 Reading Chrome & Full-Screen Principle
Layout-as-content requires getting static app chrome out of the reader's way:

- **Headings scroll with content.** Neither an edition masthead nor an article headline stays permanently pinned while reading.
- **Full-screen reading mode:** tapping any non-interactive surface toggles chrome visibility — hiding the bottom bar (Simplex button, prompt bar, transport controls) to yield the entire viewport. Restoring the bottom bar while scrolled down also reveals the page's heading cleanly; the moment the page scrolls again, that revealed heading recedes.

---

## 3. Visual Texture Library (`rothko_field` and Beyond)

"Texture" names both Choir's document primitive and its visual surface primitive: fabric, pigment, brushwork, print, and image/video masking unified under one deterministic, general-purpose library.

### 3.1 Four-Layer Algebra
Instead of hardcoded CSS `border-radius` rectangles and static hex fills, every visual container or mask is generated from four orthogonal inputs:

1. **Dual Cryptographic Digest (`identityBytes`, `contentBytes`):**
   - `identityHash = SHA-256(entityId)` establishes macro temperament (brush hand, band structure, corner character) so an object remains recognizably itself across revisions.
   - `contentHash = SHA-256(contentBytes)` perturbs edge irregularity, glaze balance, and pigment warmth within the allowed gamut. When content updates — **even if bounding dimensions do not change** — the surface performs a quiet, living micro-movement into its new digest.
2. **Dimension- & Aspect-Aware Geometry / SDF (`bounds: { w, h }`, `shape`):**
   - Shape generation is explicitly ratio- and size-dependent: a wide prompt bar (`18:1`, single lateral brush pass with lifted ends) has different brush cadence and band geometry than a portrait story card (`3:4`, stacked 2–3 band Rothko field) or a square seal (`1:1`).
   - Generalized beyond rectangles to a perturbed Signed Distance Field / alpha mask `α(x, y) ∈ [0, 1]` supporting `rect`, `band`, `seal`, `frame`, and `path`.
   - **Image and video masking:** because the output is an alpha/contour field, the exact same `rothko_field` geometry that paints a tonal field also masks `<img>` and `<video>` elements — dissolving photographs and video into the substrate with painterly edges instead of hard rectangular crops or rounded corners.
3. **UI- & Content-Supplied Perceptual Color Gamut (OKLCH):**
   - The library never hardcodes a single palette. The UI, theme, or content supplies an accepted perceptual color gamut in OKLCH (`base`, `underpainting`, optional polychrome `accents[]`, contrast-bounded `deltaL` / `deltaC` / `deltaH`, and mode: `tonal | duotone | polychrome | wash | print`).
   - Contrast bounds mathematically guarantee WCAG AA/AAA text legibility for text-bearing surfaces while allowing richer multi-hue fields, prints, and story-image-derived palettes where appropriate.
4. **Shared World-Space Medium (`medium`):**
   - Fabric and surface grain (`linen`, `rag_paper`, `porcelain`, `eink`) are evaluated in continuous viewport/world coordinates `(x, y)` (following the analytical zero-texture-download approach already proved in `SimplexMetalShaders.swift`).
   - Neighboring surfaces sit on **one continuous fabric** and carry feathered alpha skirts over a shared underpainting glow, enabling genuine visual blending *inside* and *between* adjacent rects.

### 3.2 Research-First & Compute-Bounds Gate (Mandatory Before Broad Rollout)
This library must **not** be rushed onto mobile or web as unmeasured per-element canvases or expensive SVG filters (`<feTurbulence>`). Before replacing UI containers broadly, a dedicated **research + prototype** track must prove real compute, memory, battery, and idle-freeze bounds:

- **Quantized bounds caching:** bucket `(w, h)` (e.g. 8–16 px / log-aspect steps via one batched observer) to avoid per-pixel regeneration during resize or scroll.
- **Tiered rendering architecture:**
  - **Tier 0 (SSR / Kobo e-ink / Reduced Motion / fallback):** deterministic aspect-aware SVG `<path>` / `<mask>` + CSS glaze (zero GPU context overhead).
  - **Tier 1 (Web interactive):** single shared viewport WebGL2 backdrop pass (uniform buffer of visible surfaces, <2 MB VRAM budget) paired with lightweight SVG/CSS masks for `<img>` / `<video>`.
  - **Tier 2 (Autoradio iOS/Android Exact + Metal/Vulkan):** shared off-main-thread GPU surface pass reusing the `SimplexMetalHost` pattern, with strict idle-freeze compliance (0 frames drawn when idle or hidden).
- **Acceptance proof required before broad adoption:** measured frame time (<= 16 ms / <= 8.3 ms at 120 Hz on target iPhone and mid-tier Android), VRAM ceiling, zero idle-tab CPU, and visual legibility sign-off from the owner on a standalone prototype.

---

## 4. Typography as Content (Open Research & Craft Direction)

Turning layout into content reaches **all the way down to typography** — and our typography craft needs a deliberate step change rather than ad-hoc font tweaks.

Open design and research questions to explore alongside the visual surface prototype:

1. **Typographic voice as a Texture property:** how a Texture (or editorial desk) expresses display vs body voice, optical sizing, measure, leading, drop caps, pull quotes, and section rhythm cleanly inside Exact without breaking Dynamic Type or Kobo/web accessibility.
2. **Surface-coupled text coloration:** extending the OKLCH gamut system to text — e.g. headlines or kickers carrying subtle, contrast-bounded pigment drawn from the story's imagery or underlying Rothko field, while keeping body prose calm and AAA-legible.
3. **Print & broadsheet craft on small and large screens:** studying how real editorial grids, asymmetric hierarchy, white space (Rothko "Breath"), and typographic contrast make Autopaper feel unmistakably like a living publication rather than a list of cards.

---

## 5. `choir.news` as the Autoradio 1 Exact Web App, Per-User Branching, and Desktop WIMP Unification

The same Exact + Texture unification applies directly to `choir.news` on the web — not as a from-scratch rewrite, but by shipping the **Autoradio 1 Exact Web App** on `choir.news` and folding desktop WIMP concepts into it.

### 5.1 One Codebase Across Phone, Tablet, and Desktop Web
- `mobile/AutoradioLab` already carries Autopaper, Reader, Radio, Podcasts, Shows, Chat, Files, Mail, Settings, Rothko themes, and Gzhel axes in Exact; Exact's web runtime is ~20 KB (`docs/reference/exact/internals.md`) and supports `bun exact.mjs web-build`.
- **Read-only audit of the `@choir/autoradio` bridge (`mobile/exact-package/exact.json`):**
  - 35 named native bridge sources/actions (`choirPlayer`, `deckPlay`/`deckEnqueue`/`deckAct`/`deckState`, `voice*`, `takesRecorder`, `pip*`, `diagnostics`, etc.), each already declaring safe default substitutes in `exact.json`, plus 2 native views (`web-page`, `simplex-view`).
  - Only the platform-only audio/voice/Simplex/auth seams need thin web adapters (HTML5/Web Audio + server speech cache `/api/autoradio/thin/speech/<id>`, existing `choir.news` session cookies/passkeys, web Simplex SVG/canvas, iframe/reader for `web-page`).
- Extending *"everything that shared code can carry is Exact"* to `choir.news` ends the two-codebase drift between `frontend/` (Svelte) and `mobile/AutoradioLab/` (Exact).

### 5.2 Unifying Newspaper, Social Chat Feed, and Desktop WIMP Windows
On phone viewports, the Exact app stays focused and single-pane (with Gzhel horizontal axes and tap-to-toggle full-screen reading). On wide desktop viewports, **`choir.news` unifies three paradigms over the exact same Exact Texture substrate**:

1. **The Newspaper (Autopaper):** multi-column broadsheet editions and in-place unfolding Story Textures.
2. **The Social Media / Chat Feed:** live conversations, desk streams, rooms, and prompt-composed editions flowing directly beside or inside the paper.
3. **Desktop WIMP Windows:** draggable, resizable, arrangeable windows on the desktop canvas — where each window is simply a frame hosting an Exact Texture (a story, an edition, a chat room, a file, a mail thread, a research workspace).

### 5.3 Per-User Branching When Every App / Page / AppAgent Is an Exact Texture
Treating every "app", "page", and "AppAgent" as an **Exact Texture** solves per-user branching and supervised self-development cleanly:

- **Forking an app is branching a Texture:** every user's computer already gives Textures revisions, branches, diffs, rollback, and Object Graph publication/adoption.
- **AppAgents collapse into Desks projecting into Exact Textures:** instead of bespoke Svelte bundles and custom RPCs, a custodian desk projects live state into a Texture and receives typed precommitments/actions back.
- **Two composable levels of live form-rewriting (both sandboxed, zero arbitrary JS):**
  1. **Token-speed Texture-as-Layout (`choir.texture_doc.v2`):** layout, fold/unfold transclusions, bands, interactive scenarios, charts, controls, and desk actions mutate live as validated typed blocks with zero build step.
  2. **Exact-compiled Texture Plans:** when a user or desk rewrites a page's deeper interactive form, the computer compiles the Texture's Exact `.contract` into a verified, capability-bounded Exact plan (using the same zero-native-rebuild plan boundary Exact already supports) stored directly on that Texture revision — statically checked before commit and instantly roll-backable.

---

## 6. Phased Execution Sequence

Immediate product priorities stay ahead of speculative visual engineering:

- **Phase 0 (Now — Autopaper relief & Autoradio 1.1):** complete front-page article image backfill (`corpusd`), make Autopaper front-page and article headings scroll naturally, ship tap-to-toggle full-screen reading mode in Autoradio, fix DAI podcast clip relocation skips, land web Rothko defaults + Simplex on `choir.news`, and prepare Autoradio 1.1 for App Store submission.
- **Phase 1 (Autoradio 1 Web Spike + Unified Texture surface — K19 T4):** mount the `bun exact.mjs web-build` output of `mobile/AutoradioLab` at a live preview route on `choir.news` alongside the existing site, and implement `BlockTransclusion` with fold/unfold states (`brief | card | lead | open`) in `choir.texture_doc.v2` and Exact so Autopaper editions render directly as Textures with in-place article unfolding.
- **Phase 2 (Desktop WIMP + Visual Texture & Typography prototype):** layer desktop WIMP draggable Texture windows + unified newspaper/chat feed onto the Exact web host; in parallel, build an isolated benchmarkable prototype of the 4-layer visual surface library (`rothko_field`, image/video masking, world-space medium, OKLCH gamut) + typography studies and prove mobile/web compute bounds before broad adoption.
- **Phase 3 (Token-speed layout & branchable Exact Texture plans):** graduate the Exact web app to `choir.news` `/` (retiring the duplicate Svelte shell) and expose structured layout, fold, surface-gamut, typography, and compiled Exact Texture plans so every page/app can be branched and reshaped per user at the speed of tokens.
