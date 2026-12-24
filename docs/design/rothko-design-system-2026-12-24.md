# Rothko-Inspired Design System for Choir (2026-12-24)

Standing: undecided | kind: wanted | settled-by: convergence between the two independent design proposals (neon and opus) and owner sign-off | note: independent design-system proposal ("neon") building directly on the canonical Rothko field design (`docs/design/rothko-field-visual-surface-2026-12-21.md`) and `lane/exact-rothko-contour` (`5bb3d902a`). No runtime or contract files are edited here; changes to orchestrator-owned files appear as numbered proposals (`Prop1`–`Prop6`).

Class: green (design doc, agent skill, prototype). Rollback: revert.

---

## 0. Model in Ten Lines

1. **Everything is a content-addressed surface.** Every filled rectangle on Choir is a `rothko_field` derived deterministically from `SHA-256(content)` (mixed with `SHA-256(identity)` when an object has provenance); plain or rounded rectangles are banned.
2. **Six roles replace flat boxes and drop shadows.** `R0 Ground`, `R1 Well`, `R2 Field`, `R3 Float`, `R4 Accent`, and `R5 Transclusion` express hierarchy through tonal register, omnidirectional projection reach, brush scale, and chromatic overlap — never directional shadows, bevels, or 1px borders.
3. **One field, one tone; color comes from neighbors.** Within a single field, coats stay within `±12°` OKLCH hue; chromatic variety arises exclusively across neighboring single-tone fields and alternating dual-accent underpainting.
4. **Computed from a tiny Theme Seed.** Given any bundled or user-installed theme (`paper`, `paper2?`, `fg`, `muted`, `accent`, `accent2?`, `onAccent`), closed-form OKLCH/OKLab formulas compute every role body, cylindrical pigment projection, interaction wash, and neighbor family.
5. **Dual Contrast Gate.** Every text/surface pair and every transclusion coat (including `±15%` glaze overlap) is solved against both WCAG 2.x (`>= 4.5:1`, `>= 7.0:1` dark Rothko) and APCA W3 0.0.98G-4g (`>= 75 Lc` body, `>= 60 Lc` muted, `>= 45 Lc` bold accent).
6. **Interaction is pigment, not altitude.** Hover and press use OKLab pigment blending and projection bloom; keyboard focus renders an outer ragged-contour focus veil behind the opaque body plus a crisp contour stroke — never a rectangular focus box.
7. **Progressive complexity across four tiers (`T0`–`T3`).** From `T0` (1-coat opaque contour for e-ink/SSR/forced-colors) through `T1` (4 coats) and `T2` (canonical 13-coat SVG stack) to `T3` (optional shared GPU world-space optical grain + digest micro-morph).
8. **Cross-tier invariants never break.** Seed, macro silhouette, role polarity, box containment (`body` covers `[0, 0, w, h]`), Dual Contrast compliance, and zero idle animation frames hold identically from `T0` to `T3`.
9. **Type, space, and tone replace chrome.** Choir's semantic typography roles (`fontHead`, `fontText`, `fontLabel`, `fontAction`, `fontMono`) and generous `Breath` spacing do the structural work previously done by hairlines, pills, and borders.
10. **Agents execute rules, not vibes.** Twelve deterministic rules (`R1`–`R12`) in `skills/rothko-surfaces/SKILL.md` ensure two independent models given the same `(content, role, theme)` produce byte-identical surfaces.

---

## 1. Deep Research and Primary Sources

Research was completed before designing any primitive or formula.

### 1.1 Source Article Digest: Serval / Pablo (`@semantic_mess`)

- **Primary source:** Pablo (`@semantic_mess`, Founding Designer at Serval), *"Design system foundations for the AI era"* (Dec 23, 2026), fetched in full from [https://pastebin.com/raw/m0SM7srx](https://pastebin.com/raw/m0SM7srx).
- **What could not be opened:** The pastebin export contained the full article prose and comment thread (340 lines), but embedded X video clips (`00:06`, `00:03`, `00:05`, `00:04`, `00:08` motion studies) were plain text timestamps and could not be played. All design mechanics were recovered from the text and verified mathematically.
- **Core thesis adopted for Choir:**
  1. **Agents copy legacy entropy unless intent is explicit.** Mixing Tailwind, Catalyst, shadcn/ui, and ad-hoc tokens caused coding agents to propagate inconsistent patterns. Encoding a single surface model into an agent skill (`/become-designer` → Choir's `skills/rothko-surfaces/SKILL.md`) forces agents to choose **role first**, letting the engine compute appearance.
  2. **Everything is a surface with a role.** Collapsing disparate component tokens into a small hierarchy (`page`, `inset`, `card`, `float`) lets a single palette change propagate coherently across fills, edges, text, and interaction states.
  3. **Computed OKLCH relationships + contrast solver.** Lightness steps in OKLCH separate roles independently of hue/chroma; a contrast solver guarantees legibility across all surface fills instead of hand-picking hex codes.
  4. **Ink-blend interaction states.** Hover and press mix a single semantic ink/pigment into the surface fill so underlying palette tone shows through.
  5. **Material and motion are orthogonal to content.** Changing rendering richness (e.g., flat vs. frost vs. optical grain) never alters layout geometry or text semantics.
- **What conflicts with Choir's binding Rothko doctrine — and what replaces it:**

| Serval Mechanism | Why It Conflicts With Choir (Owner Directions) | Choir Replacement |
| --- | --- | --- |
| **5-layer directional drop shadows** (`offset = 40 → 20 → 10 → 5 → 2.5px`, `blur = 2 × offset`) | Owner (2026-12-24): *"the point is to transcend the notion of flat design vs fake depth. Rothko fields imply a kind of higher dimensionality by which both the field and its background are a floating projection that blends together."* Shadows posit an opaque card suspended above a wall under a single lamp. | **Four non-light-faking role axes (`C2`, `C3`, `C7`):** OKLCH tonal register step, omnidirectional translucent pigment projection reach (`0.55×` to `1.35×`), brush scale/looseness, and chromatic overlap where neighboring projections optically mix. Never offset downward; never black or gray. |
| **Lightness-stepped 1px borders** (`+2` OKLCH steps above surface) | Owner (2026-11-15, 2026-12-19, 2026-12-24): no pills, no outlines, no divider lines, no hairlines. | **Painted multi-coat edges (`P4`, `P5`):** coverage dissolves through ragged rim and undercoat contours (`4 rim + 4 projection` coats at `T2`). Structure is carried by type, negative space (`Breath`), and tonal field contrast. |
| **sRGB linear RGB ink blending** (`ink × α + surface × (1 − α)`) | Linear sRGB mixing between opposing hues passes through muddy gray and shifts perceptual lightness unevenly across hues. | **Perceptual OKLab blending (`C6`)** for subtle hover/press/selected washes, and **cylindrical OKLCH pigment glazing (`C3`)** for projections so complementary pairs (e.g., Rothko crimson `#3A070B` + teal `#27B2AA`) produce luminous deep spruce `#005854` instead of muddy olive-gray `#4E4F48`. |
| **WCAG 2.x-only contrast solver** | WCAG 2.x `(L1+0.05)/(L2+0.05)` is polarity-blind and overestimates contrast on dark saturated surfaces (like Rothko crimson or deep purple) while mis-scoring mid-light accents. | **Dual Contrast Gate (`C5`):** WCAG 2.x hard floor (legal baseline + `themes.ts` compatibility) paired with polarity-aware **APCA W3 0.0.98G-4g (`|Lc|`)**. |

### 1.2 Research Beyond the Source Article

1. **Perceptual Color Science & Gamut Mapping:**
   - Björn Ottosson, *"A perceptual color space for image processing"* ([https://bottosson.github.io/posts/oklab/](https://bottosson.github.io/posts/oklab/)) and *"sRGB gamut clipping"* ([https://bottosson.github.io/posts/srgb-gamut-clipping/](https://bottosson.github.io/posts/srgb-gamut-clipping/)). Confirms OKLCH's uniform hue linearity (fixing CIELAB's blue-to-purple shift) and constant-hue chroma projection into sRGB — already implemented in `frontend/src/lib/surface/color.js` (`gamutMapOklch`).
2. **Perceptual Contrast (APCA & WCAG 3):**
   - Andrew Somers / Myndex, **APCA W3 0.0.98G-4g** specification and constants (`Rco=0.2126729`, `Gco=0.7151522`, `Bco=0.0721750`, `mainTRC=2.4`, `normBG=0.56`, `normTXT=0.57`, `revTXT=0.62`, `revBG=0.65`, `blkThrs=0.022`, `blkClmp=1.414`, `scale=1.14`, `loOffset=0.027`) ([https://apcacontrast.com/](https://apcacontrast.com/), W3C WCAG 3 working drafts [https://www.w3.org/TR/wcag-3.0/](https://www.w3.org/TR/wcag-3.0/)). Establishes `|Lc| >= 75` for body text, `>= 60` for secondary/content text, and `>= 45` for large/bold UI actions.
3. **Algorithmic Color Engines & Agent-Ready Token Architectures:**
   - **W3C Design Tokens Format Module 2025.10** ([https://www.designtokens.org/TR/2025.10/format/](https://www.designtokens.org/TR/2025.10/format/)) — strict 3-tier token architecture (Seed/Primitive → Computed Semantic → Component) with typed `$value`/`$type` contracts and multi-context Resolvers that stop AI agents from hallucinating raw hex values.
   - **Adobe Leonardo** ([https://leonardocolor.io/](https://leonardocolor.io/)) — contrast-target-first color solving rather than post-hoc checking.
   - **Material 3 HCT Tonal Palettes** ([https://m3.material.io/styles/color/system/overview](https://m3.material.io/styles/color/system/overview)) — deriving full role ladders from arbitrary user seeds.
   - **Linear LCH Theme Engine** ([https://linear.app/blog/how-we-redesigned-the-linear-ui-part-2](https://linear.app/blog/how-we-redesigned-the-linear-ui-part-2)) and **Stripe Accessible Color Systems** ([https://stripe.com/blog/accessible-color-systems](https://stripe.com/blog/accessible-color-systems)) — proving that perceptual lightness stepping from a 2–3 color seed produces coherent themes across arbitrary user colorways.
   - **Radix Colors 12-Step Scale** — explicit separation of canvas (`1–2`), component fills/states (`3–5`), subtle/strong separation (`6–8`), solid accents (`9–10`), and contrast-guaranteed text (`11–12`).
4. **Mark Rothko's Material Practice & Chromatic Interaction:**
   - **Tate Conservation Research:** Bronwyn Ormsby et al., *"Conserving Mark Rothko's Black on Maroon 1958"* ([https://www.tate.org.uk/research/tate-papers/23/conserving-mark-rothkos-black-on-maroon-1958-the-construction-of-a-representative-sample-and-the-removal-of-graffiti-ink](https://www.tate.org.uk/research/tate-papers/23/conserving-mark-rothkos-black-on-maroon-1958-the-construction-of-a-representative-sample-and-the-removal-of-graffiti-ink)). Documents Rothko's actual stratigraphy: raw unprimed cotton duck stained with watery rabbit-skin glue and pigment (the **Ground**), followed by thin turpentine-diluted translucent glazes of oil/egg/resin brushed rapidly outward so edges feather organically into the ground and underlying strata glow through upper coats.
   - **National Gallery of Art:** *Mark Rothko Catalogue Raisonné of Works on Paper* ([https://rothko.nga.gov/](https://rothko.nga.gov/)) and *Mark Rothko Foundation Archives* ([https://www.nga.gov/research/archives/start/rothko.html](https://www.nga.gov/research/archives/start/rothko.html)). Confirms painted edges continuing past structural boundaries and luminous underpainting glowing beneath single-tone masses.
   - **Simultaneous Contrast across Neighboring Fields:** Josef Albers (*Interaction of Color*) and owner direction (2026-12-23): each rectangle is one color tone; multi-color vibration comes from neighboring fields meeting across a thin luminous ground.
5. **Progressive Rendering, Accessibility & E-Ink Standards:**
   - **W3C Media Queries Level 4** §5.4 `update: none | slow | fast` ([https://www.w3.org/TR/mediaqueries-4/#update](https://www.w3.org/TR/mediaqueries-4/#update)) — canonical browser signal for e-ink and print surfaces where translucent alpha haze and animation fail.
   - **W3C Media Queries Level 5** §12 User Preferences: `prefers-reduced-motion`, `prefers-contrast`, `forced-colors` ([https://www.w3.org/TR/mediaqueries-5/#user-preferences](https://www.w3.org/TR/mediaqueries-5/#user-preferences)).
   - **Exact Engine Capabilities** (`docs/reference/exact/rendering-and-motion.md`): Contract renders via UIKit/Core Animation (`CAShapeLayer` for SVG), Android Canvas, Linux Vello/tiny-skia, and Web DOM; GPU modules are strictly optional (`wgpu`/Metal) and `mix-blend-mode` is unsupported on iOS boxes, making geometry-driven SVG paths (`T2`) the true cross-platform baseline and a shared viewport GPU pass (`T3`) a clean progressive enhancement.

---

## 2. General Primitives (`P1`–`P7`)

Every Choir surface across `choir.news`, Exact Web, Autopaper, and Autoradio is composed exclusively from seven numbered primitives.

### `P1` — Substrate (`Ground`)
- **Definition:** The continuous, full-bleed viewport or page background (`R0`) beneath all fields. It has no outer contour, no margin around itself, and no corner radius.
- **Reason & Evidence:** Mirrors Rothko's rabbit-skin-glue stained raw canvas (Tate Papers #23) and `docs/design/rothko-field-visual-surface-2026-12-21.md` §6 ("full-screen pages are the ground"). Neighboring fields project into this shared substrate so they visually blend together rather than floating over a void.

### `P2` — Surface Role (`Role`)
- **Definition:** Exhaustive 6-value semantic enum assigning every visual region its exact hierarchy before any color or geometry is computed:

| Role ID | Name | Semantic Purpose | Replaces (Legacy) |
| --- | --- | --- | --- |
| `R0` | `ground` | Full-screen canvas, desktop stage, page backing | `bg`, `paper` full-screen |
| `R1` | `well` | Recessed areas: text inputs (`FieldWell`), code blocks, quote mats, secondary inset groups | `inputBg`, `panelStrong`, bordered inputs |
| `R2` | `field` | Primary content containers: story cards (`ContentCard`), grouped lists (`ListGroup`), department tiles, briefs, reader notices | `Card`, `paper2`, shadowed cards |
| `R3` | `float` | Elevated overlays & chrome: menu sheets (`Layer`), command/prompt bar, desk windows, popovers, toasts | `sheetBg`, `shadowFloating`, 5-layer elevation shadows |
| `R4` | `accent` | The single primary flow action (`Btn primary=true`, landing CTA/Compose); strictly at most one per flow step or primary action cluster | `pl-button-primary`, filled capsules |
| `R5` | `transclusion` | Provenance-addressed foreign/cited content: expanding source fields (`RothkoField`), transcluded Textures, dock app tiles | `SideNote`, `CiteCard`, multi-band stripes |

- **Non-Field Exclusions (`N1`–`N5`, never painted as a Rothko field):**
  - `N1`: Full-screen pages (`R0` is the substrate itself).
  - `N2`: The three `12pt` desktop window traffic lights (`desk-stage.contract`, explicit owner exception 2026-12-23).
  - `N3`: Progress tracks (`th.rule`, 2–4pt thin tracks).
  - `N4`: Typographic state marks (`2px` underline under `ChoiceWord`/`SegmentFace`, `SelectMark` glyphs, vertical accent cursor/caret).
  - `N5`: Loading skeleton bars standing for lines of text, and inline data-visualization glyphs (sparklines, scatter dots).
- **Reason & Evidence:** `ground.contract` currently collapses `R1 Well` and `R2 Field` into `"card"`, and collapses `R0 Ground` and `R3 Float` into `"paper"`, which loses recessed vs. floating hierarchy on themes like `liquid-metal` (`paper` vs `paper2` `ΔL = 0.009`). Six roles match Serval's 4-level hierarchy (`ground`, `well`, `field`, `float`) plus Choir's two domain roles (`accent` and `transclusion`).

### `P3` — Content Digest (`Seed`)
- **Definition:** Every non-ground surface (`R1`–`R5`) is addressed deterministically by a 32-bit unsigned seed derived from pure synchronous SHA-256 (`frontend/src/lib/surface/digest.js`):
  ```text
  contentKey = "rothko_field|" + kind + "|" + id + "|" + revision + "|" + prompt   (for R1–R4)
             | rawQuoteOrContent                                                    (for R5)
  identityKey = fieldIdentity(identity)   // host string, or Texture doc_id stripped of "@revision"
  seed = (u32_be(SHA256(contentKey), 0) XOR (identityKey ? u32_be(SHA256(identityKey), 0) : 0)) >>> 0
  ```
- **Reason & Evidence:** Owner (2026-12-23): *"the particular irregularity is a function of the content within it."* Exact byte-for-byte parity already tested between `digest.js` and `mobile/AutoradioLab/rothko-field.ts`. Mixing `identityKey` keeps a source's macro provenance stable across stories while one changed content byte produces a visibly distinct silhouette (`frontend/tests/rothko-contour.test.mjs` C3–C4).

### `P4` — Organic Contour (`Contour`)
- **Definition:** The closed hand-painted polygon around `[x0, y0, x1, y1]` generated clockwise from top-left (`geometry.js:rothkoContour`), composed of five non-periodic components evaluated in physical points:
  1. **Pulls:** heavy-tailed unequal brush strokes (`long = span * (0.2 + 1.7 * u^2)`) with independent level, lean, and smooth lap.
  2. **Deckle:** 4-octave value noise on irregular knots (`[52, 0.36], [21, 0.27], [9, 0.19], [4, 0.11]` scaled by `fine = clamp(span / 150, 0.42, 1)`).
  3. **Wetness:** low-frequency modulation (`wave = 120 * fine`) creating quiet stretches and ragged stretches.
  4. **Incidents:** sparse asymmetric bites and overruns (`sqrt(t)` entry, `t * sqrt(t)` exit).
  5. **Worn corners:** independent outward corner drift (`<= 1.5 * amp`) and corner wear (`(0.7 + 3 * u^2) * amp`).
- **Invariants:** Four independent PRNG streams per side (top/bottom correlation `< 0.2`, single-sine waviness `< 0.60`), sequential knot generation from corner 0 (growth extends without redrawing existing edges), and `keep: true` on `body` so the opaque body always covers `[0, 0, w, h]` away from worn corners.
- **Reason & Evidence:** Proved in `frontend/tests/rothko-contour.test.mjs` (C1–C7) against the replaced sine-wave generator (`waviness > 0.85`).

### `P5` — Glaze Coat Stack (`Coats`)
- **Definition:** A stack of independently contoured translucent vector coats painted back-to-front in a viewBox expanded by `bleed = ceil(reach + amp * 4.4)` on every side:
  - **Projection (4 coats at T2):** 3 `undercoat` coats (`reach × [0.95, 0.72, 0.52]`, opacity `[0.08, 0.10, 0.13] × roleProjBoost`) + 1 `halo` coat (`0.38`, `0.16 × roleProjBoost`).
  - **Rim (4 coats at T2):** `body` color (`reach × [0.28, 0.19, 0.11, 0.05]`, opacity `[0.16, 0.26, 0.38, 0.55]`).
  - **Body (1 coat, every tier):** `body` color at `opacity = 1.0`, `keep: true`.
  - **Scumble (4 coats at T2):** 2 inner horizontal wash bands (2 nested coats each at `opacity = [0.10, 0.12]`) in `halo`, strictly inside the body's tonal family.
- **Reason & Evidence:** Replaces CSS blur, `<feTurbulence>`, and directional `box-shadow`. Softness lives purely in stepped overlapping geometry, ensuring identical rendering across Web DOM, iOS `CAShapeLayer`, Android Canvas, and Linux Vello/tiny-skia with zero filter rasterization cost.

### `P6` — Typographic Voice (`Type`)
- **Definition:** Fixed semantic role tokens from `mobile/docs/typography.md` bound to surface roles so type + space replace chrome:
  - `fontHead` (`ui-serif`, 700 titles / 600 list row titles), `fontText` (`ui-serif`, 400 reading prose; italic for spoken lines), `fontLabel` (`system-ui`, 400 muted metadata; 600 uppercase tracked `0.8–1.3px` for section eyebrows), `fontAction` (`system-ui`, 600 always, never uppercase/italic — the sole signifier of a tappable word), `tabular-nums` (figures/readouts only, never prose), `fontMono` (`ui-monospace`, code/addresses).
- **Reason & Evidence:** Owner (2026-11-16): *"use typography to signify what's the difference between static text and a button and a headline."* Enforced by `contract-typography-rules.test.ts`.

### `P7` — Chromatic Neighbor (`Neighbor`)
- **Definition:** Every single field (`R1`–`R5`) is **monotonal**: all coats inside one field (`body`, `halo`, `scumble`) stay within `|ΔH| <= 12°` in OKLCH. Chromatic richness enters through two mechanisms only:
  1. Adjacent `R5 Transclusion` fields draw from distinct single-tone families keyed by `fieldIdentity(identity)`.
  2. Adjacent `R1`–`R3` fields alternate between the theme's cool (`accent`) and warm (`underpaintingGlow` / `accent2`) underpainting glaze via `(seed & 1)`, so neighboring projections optically mix over the shared `R0 Ground`.
- **Reason & Evidence:** Owner (2026-12-23): *"each rectangle should be basically one color tone, just painterly blended together. The multiple colors come from neighboring color fields."*

---

## 3. Computed Relationships (`C1`–`C10`)

Every relationship below is a pure, deterministic function. Constants are pinned so any two implementations produce identical hex values and path coordinates.

### `C1` — Theme Seed Normalization
Any Choir theme — `mobile/themes/*.json` (schema v3), `frontend/src/lib/theme.ts` (schema v2), or a user-installed JSON theme — normalizes to one minimal 10-field `ThemeSeed`:
```text
ThemeSeed = {
  id: string,
  scheme: "light" | "dark",
  paper: Color,                       // mobile: colors.paper  | web: colors.bg
  paper2: Color = paper,              // mobile: colors.paper2 | web: colors.panel
  fg: Color,
  muted: Color,
  accent: Color,
  accent2: Color = accent,
  onAccent: Color,
  fieldElevated?: Color,              // optional hint from theme.field.fieldElevated
  underpaintingGlow?: Color,          // optional hint from theme.field.underpaintingGlow
}
```
Legacy fields (`radii`, `elevation.*.shadow`, `elevation.*.edge`, `effects.shadow*`, `effects.blur`, `colors.border`) are **ignored** by the Rothko surface engine (retained in schema only for backward validation until `Prop5`).

### `C2` — Polarity & Role Tonal Ladder (OKLCH)
Let `L0, C0, H0 = oklch(paper)`, `L2_raw, C2_raw, H2_raw = oklch(paper2)`.
Classify polarity via WCAG relative luminance:
- `isLight = Y(paper) > 0.35` (corresponds to OKLCH `L ≳ 0.68`).
- `brightLight = isLight && L0 >= 0.935` (near-white papers such as `signal` `#FFFFFF`, `newsprint` `#F7F5F0`, `gzhel` `#F9FAFD`, `chrome-pastel` `#F7FBFE`, `depth` `#FFF7FE`, `lantern` `#FBF1E1`).

Compute each role's opaque `body` color in OKLCH, then gamut-map into sRGB via constant-hue chroma binary search (`gamutMapOklch`):

| Role | Formula | Guarantee |
| --- | --- | --- |
| `R0 Ground` | `(L0, C0, H0)` | Exact theme `paper`. |
| `R2 Field` | If `|L2_raw − L0| >= 0.035`: `(L2_raw, C2_raw, H2_raw)`. Else: `L2 = clamp(L0 + dir * step, 0.08, 0.985)` where `(dir, step)` is `(+1, 0.055)` on dark, `(-1, 0.045)` on `brightLight`, `(+1, 0.050)` on tinted light (`C2_raw, H2_raw` preserved). | Guaranteed `|ΔL(R2, R0)| >= 0.035` on every theme, fixing `liquid-metal` (`0.009 → 0.055`) and flat user themes (`0.000 → 0.045`). |
| `R1 Well` | Dark & `L0 < 0.08` (pure black): `L1 = clamp(L2 − 0.055, 0.06, 0.90)`. Other dark: `L1 = clamp(min(L0, L2) − 0.042, 0.05, 0.90)`. `brightLight`: `L1 = clamp(min(L0, L2) − 0.035, 0.78, 0.94)`. Tinted light: `L1 = clamp(L0 − 0.040, 0.72, 0.94)`. Chroma `0.92 × C0`, hue `H0`. | Always recessed below `R2 Field` by `>= 0.035` OKLCH `L`. |
| `R3 Float` | If `fieldElevated` present and `|L(fieldElevated) − L2| >= 0.030`: `oklch(fieldElevated)`. Else dark: `L3 = clamp(max(L0, L2) + 0.045, 0.14, 0.42)`, `C3 = min(0.18, 1.05 × C2)`, `H2`. Else `brightLight`: `L3 = clamp(max(L0, 0.988), 0.985, 0.996)`, `C3 = 0.55 × C0`, `H0`. Else tinted light: `L3 = clamp(max(L0, L2) + 0.032, 0.85, 0.990)`, `C3 = 0.85 × C2`, `H2`. | Lifted above `R2` in lightness; where `R2` is already near-white (`L >= 0.96`), `R3`'s hierarchy is carried jointly by `C7` (`1.35×` projection reach) and `C3` (deeper colored underpainting). |
| `R4 Accent` | `oklch(accent)` | Exact theme `accent`. |

**Ordering Rule:** Always compute `C2` (the surface ladder) **before** `C5` (the ink solver). Solving surfaces against unadjusted muted ink crushes dark themes like `depth(dark)` toward `#000001`; solving inks minimally against the fixed surface ladder preserves every theme's tonal character while guaranteeing legibility.

### `C3` — Projection & Scumble Pigment Derivation (Cylindrical OKLCH Glaze)
Mixing complementary hues (e.g., Rothko `#3A070B` crimson + `#27B2AA` teal) linearly in Cartesian OKLab passes through the neutral gray axis (`#4E4F48`). Instead, underpainting projections use **cylindrical OKLCH glazing**:
```text
glazeOklch(ground, pigment, tL, chromaFactor) = gamutMapOklch({
  l: clamp(L_ground + (L_pigment - L_ground) * tL, 0.08, 0.96),
  c: clamp(C_pigment * chromaFactor, 0.0, 0.19),
  h: C_pigment > 0.005 ? H_pigment : H_ground,
})
```
Let `glow = underpaintingGlow ?? accent2`:
- `underCool = glazeOklch(paper, accent, isLight ? 0.30 : 0.40, isLight ? 0.65 : 0.78)`
- `underWarm = glazeOklch(paper, glow, isLight ? 0.30 : 0.40, isLight ? 0.65 : 0.78)`
- `deepCool  = glazeOklch(paper, accent, isLight ? 0.45 : 0.58, isLight ? 0.80 : 0.92)`
- `deepWarm  = glazeOklch(paper, glow, isLight ? 0.45 : 0.58, isLight ? 0.80 : 0.92)`
- `halo      = mixOklab(R2, R0, 0.45)` (same tonal family as body, used for `R1`/`R2` halo & scumble)
- `haloFloat = glazeOklch(R3, glow, isLight ? 0.14 : 0.22, isLight ? 0.45 : 0.60)` (used for `R3 Float`)

Assignment by role & seed parity `warm = (seed & 1) === 1`:
- `R1 Well`, `R2 Field`: `undercoat = warm ? underWarm : underCool`, `halo = halo`.
- `R3 Float`: `undercoat = warm ? deepWarm : deepCool`, `halo = haloFloat`.
- `R4 Accent`: `undercoat = warm ? deepWarm : deepCool`, `halo = R4`.

### `C4` — Neighboring Transclusion Family Generator (`R5`)
- For `rothko` and `rothko-daylight`, `selectIdentityGamut(identityKey, preset)` selects deterministically from the 6 curated single-tone families in `color.js` (`Vermilion`, `Venetian`, `Maroon`, `Umber`, `Ochre`, `Cerulean` for dark; `Ochre`, `Sand`, `Clay`, `Saffron`, `Olive`, `Porcelain` for daylight).
- For **every other bundled or user-installed theme**, derive a deterministic 6-slot single-tone neighbor ring from `(accent, accent2, R2)`:
  ```text
  slot = digestWord(sha256Bytes(identityKey), 0) % 6
  hueOffsets = [-28, -10, 0, +14, +30, 180]
  anchorHue = (slot % 2 === 0) ? H(accent) : H(accent2)
  base = {
    l: isLight ? clamp(L(R2) - 0.02 - (slot % 3) * 0.015, 0.82, 0.94)
               : clamp(L(R2) + 0.04 + (slot % 3) * 0.015, 0.18, 0.36),
    c: clamp(min(max(C(accent), C(accent2)), 0.14) * (isLight ? 0.40 : 0.55), 0.025, 0.11),
    h: wrapHue(anchorHue + hueOffsets[slot]),
  }
  range = { l: 0.065, c: 0.022, h: 8 }, mode = "tonal"
  ```
- **Light-mode luminous veil rule (applied inside the fit loop, not after):** whenever `L(body) >= 0.62`, replace `undercoat` with `gamutMapOklch({ l: clamp(L(body) + 0.02, 0.03, 0.97), c: clamp(C(body) * 1.08 + 0.01, 0, 0.22), h: H(body) })` so light fields carry a warm luminous veil rather than a muddy dark drop-shadow rim (and never over-step `body` toward pure white).

### `C5` — Dual Contrast Solver (WCAG 2.x + APCA W3 0.0.98G-4g)
Every pair is evaluated by both:
1. **WCAG 2.x:** `(max(Y1, Y2) + 0.05) / (min(Y1, Y2) + 0.05)` (`color.js:contrastRatio`).
2. **APCA W3 0.0.98G-4g:** `|Lc|` using exact constants from §1.2 (`Ytxt`, `Ybg` with `TRC=2.4`, soft black clamp `Y < 0.022`, polarity-branched exponents `0.56/0.57` vs `0.65/0.62`, scale `1.14`, offset `±0.027`).

**Targets and deterministic solving:**
- **`fg` across `[R0, R1, R2, R3]`:** WCAG `>= 4.5:1` **AND** APCA `|Lc| >= 75`. If raw `fg` fails on any role, step `L` in increments of `0.01` (`-0.01` on light, `+0.01` on dark; damping chroma by `max(0.4, 1 − 0.008 × step)`) until all four pass.
- **`muted` across `[R0, R1, R2, R3]`:** WCAG `>= 4.5:1` **AND** APCA `|Lc| >= 60`. Same minimal stepping.
- **`onAccent` on `R4` (semibold 600 Action text):** WCAG `>= 4.5:1` **AND** APCA `|Lc| >= 45`. If raw `onAccent` passes, keep it untouched; otherwise search both polarities (`±0.02` steps + near-white `L=0.99` and near-black `L=0.05`) and pick the candidate maximizing `100·I(pass) + 10·min(W/4.5, A/45) + 0.1·min(W, 12) + 0.01·A`.
- **`R5 Transclusion` coats (`[undercoat, body, halo, band]`):** Step `spec.base.l` by `±0.015` (shrinking `range.l × 0.92`, `range.c × 0.96`, max 64 steps) until:
  - Every coat clears `fg` at WCAG `>= 4.5:1` (`>= 7.0:1` on `rothko` dark) **AND** APCA `|Lc| >= 75`.
  - Every `±15%` sRGB-shifted coat (`FIELD_MAX_SHIFT = 0.15`, bounding overlapping scumble/rim pixels) clears `fg` at WCAG `>= 4.5:1` (`>= 7.0:1` on `rothko` dark) **AND** APCA `|Lc| >= 65`.
  - On `rothko` dark, `muted` (`#D6BEA6`) also clears WCAG `>= 4.5:1` and APCA `|Lc| >= 60` on every coat.
  - Fallback if 64 steps cannot satisfy: paint `body/halo/undercoat` in `R2 Field` and log a diagnostic.

### `C6` — Interaction State Pigment Blending (OKLab)
No elevation lift, no drop shadow, no rectangular focus ring. All states preserve Dual Contrast (`fg >= 4.5:1` and `>= 75 Lc`):

| State | Body Pigment (`mixOklab`) | Projection Modulation | Non-Color Cue (WCAG 1.4.1 / 2.4.11) |
| --- | --- | --- | --- |
| `rest` | `R2` (or role body) | `1.00×` opacity, `1.00×` reach | — |
| `hover` | `mixOklab(body, isLight ? fg : accent2, isLight ? 0.05 : 0.07)` (`R4`: `mixOklab(R4, fg, 0.12)`) | `1.25×` projection opacity; undercoat warms (`underWarm`) | Cursor pointer |
| `press` | `mixOklab(body, isLight ? fg : accent2, isLight ? 0.09 : 0.12)` (`R4`: `mixOklab(R4, paper, 0.16)`) | `1.35×` opacity, `0.90×` reach (tactile compression, no bevel) | Immediate pigment response |
| `focus` | Unchanged (`rest` body, 100% contrast preserved) | Outer translucent `accent` veil (`opacity 0.26` at `reach × 0.62`) painted **behind** opaque `body` | Crisp `2.5px` stroke in `accent` along the field's own ragged contour (`reach × 0.25`, `coat = 15`); `R1 Well` inputs add caret + `2px` bottom accent underline |
| `selected` | `mixOklab(body, accent, isLight ? 0.09 : 0.14)` | `1.30×` opacity; undercoat shifts to full-chroma `accent` | `SelectMark` glyph or `2px` underline (`ChoiceWord`/`SegmentFace`) |
| `disabled` | `gamutMapOklch({ l: L, c: C * 0.35, h: H })` | `0.40×` projection opacity | `aria-disabled="true"`, muted label (`>= 3:1`) |

### `C7` — Real-Length Brush & Role Projection Scaling
Extends `geometry.js:fieldBrush(w, h)` (`m = min(w, h)`, `amp_base = clamp(m * 0.028, 1.5, 4.8)`, `reach_base = clamp(m * 0.11, 5, 22)`):

| Role | `ampScale` | `reachScale` | `projOpacityBoost` | Visual Role Signal |
| --- | --- | --- | --- | --- |
| `R1 Well` | `0.85` | `0.55` | `0.85` | Tight, recessed, quiet edge |
| `R2 Field` | `1.00` | `1.00` | `1.00` | Canonical field baseline (`2026-12-21`) |
| `R3 Float` | `1.05` | `1.35` | `1.35` | Broad luminous projection floating over neighbors/ground |
| `R4 Accent` | `0.90` | `0.75` | `1.10` | Crisp, taut, high-chroma call to action |
| `R5 Transclusion` | `1.05` | `1.15` | `1.15` | Lush painterly provenance block |

`bleed = ceil(reach + amp * 4.4)`. Quantize `(w, h)` to `4px` buckets below `96px` and `8px` buckets at/above `96px` so resize/layout stays cache-stable.

### `C8` — Spacing, Padding & Bleed Coupling
- **Text margin (internal padding):** `pad_min >= ceil(amp * 3.5 + 8)` points so text never touches worn corners: minimum `20px` on landing cards, `16px` on app cards (`R2`), `22–38px` on transclusion fields (`R5`), `12px 22px` on `R4 Accent`.
- **Inter-field breathing gap:** `gap_min >= ceil(reach * 0.85)` (`>= 24px` between `R2`/`R3` cards on desktop, `>= 16px` on phone) so projections meet and optically blend without opaque bodies touching.

### `C9` — Media Masking & Matting
Photographs and video never receive `border-radius` or stroked frames. On web/landing, `rothkoMask(content, w, h)` masks the media box with the 4 rim coats + opaque body in white inset by `ceil(reach * 0.28 + amp * 3)`. In the Exact app (where SVG data-URI CSS masks are not yet wired on iOS), photographs sit square and unrounded inside an `R2 Field` mat (`2026-12-21` §6).

### `C10` — Tier Compression Function
`compressField(seed, box, role, tier, colors)` maps one canonical field specification onto any of the four rendering tiers `T0`–`T3` by varying only coat count, polygon vertex step, optional world-space optical grain, and motion budget — never changing `seed`, `body` coverage, or resolved OKLCH colors.

---

## 4. Progressive Complexity Tiers (`T0`–`T3`)

Choir must keep the same unmistakable Rothko identity and legible role hierarchy whether rendered on a 120 Hz Metal display, a budget phone, an e-ink reader, or server-rendered HTML with JavaScript disabled.

| Property | `T0` — Static / E-Ink / SSR / Forced-Colors | `T1` — Compressed Vector | `T2` — Canonical Vector (Baseline) | `T3` — Full GPU / Optical Pigment |
| --- | --- | --- | --- | --- |
| **Auto-Selection Triggers** | `@media (update: slow)` or `(update: none)`, `(forced-colors: active)`, `(monochrome)`, SSR pre-hydration HTML, or no-JS | `(prefers-reduced-motion: reduce)`, low-power / battery saver, `deviceMemory <= 2`, or sustained `lastSliceMs > 8ms` with `> 24` mounted fields | Default on interactive Web (Chromium, WebKit, Firefox) and Exact iOS / Android / macOS | Opt-in progressive enhancement when WebGL2/WebGPU (web) or shared `CAMetalLayer`/wgpu (iOS/macOS) is available, `update: fast`, `prefers-reduced-motion: no-preference`, thermal/battery nominal |
| **Coats per Surface** | **1 coat:** opaque `body` only (`coat = 9`, `keep: true`). In `forced-colors` or `monochrome` e-ink, add `1.25px` contour stroke along `body` so boundaries remain legible without alpha haze. | **4 coats:** 1 outer `undercoat` (`reach × 0.72`, `0.20 × pMul`), 1 `rim` (`reach × 0.18`, `0.42`), 1 opaque `body`, 1 inner `halo` scumble (`0.11`). | **13 coats** (exact `2026-12-21` canonical stack): 4 projection + 4 rim + 1 opaque body + 4 scumble. | **13 coats** (exact `T2` geometry & OKLCH tokens) rendered into a shared viewport GPU pass + analytical world-space medium grain + optical wet-edge granulation. |
| **Vertex Step (`step`)** | `baseStep × 2.0` (~35–50% fewer vertices; tiny inline SSR SVG or CSS `clip-path: polygon(...)`) | `baseStep × 1.4` (~3× fewer SVG path commands than `T2`) | `baseStep = clamp((w+h)/200, 3.5, 9)` | `baseStep × 0.85` (or analytical contour SDF in fragment shader) |
| **World-Space Grain** | Dropped (e-ink has physical paper tooth) | Dropped | Dropped | Continuous viewport-coordinate linen/rag-paper/porcelain micro-grain (`<= 2.5%` luminance amplitude, strictly inside `FIELD_MAX_SHIFT = 0.15`, non-periodic hash — never a repeating plaid grid) |
| **Motion** | **None (`0ms`)** — zero transitions, zero fade | **Instant or opacity-only (`<= 120ms`)**; `0ms` under `prefers-reduced-motion` | **Opacity fades & Exact layout transitions** (`120–320ms`); `0` rAF loops | Adds **digest-change micro-morph** (`420ms` ease-out when a living story's digest updates in place), then halts immediately to **0 rAF frames** |
| **Fallback / Hysteresis** | Floor (never degrades to plain/rounded rect) | Drops to `T0` on forced-colors / e-ink | Drops to `T1` if flush slice exceeds `8ms` for 3 consecutive flushes | Instant automatic drop to `T2` on WebGL context loss, missing Metal toolchain, or frame time `> 8.3ms` (120 Hz) / `> 16ms` (60 Hz) |

### The Five Cross-Tier Invariants (Never Violated at Any Tier `T0`–`T3`)
1. **Content-Addressed Silhouette Invariance:** `seed = fieldSeed(content, identity)` and corner/pull/incident structure are identical across `T0`–`T3`. Compressing a field from `T3` to `T0` changes edge softness, never the silhouette's identity.
2. **Role Hierarchy & Color Invariance:** Every role (`R0`–`R5`) resolves to the exact same `body` hex and clears the exact same Dual Contrast Gate (`C5`) at `T0`, `T1`, `T2`, and `T3`.
3. **Layout & Containment Invariance:** `body` always covers `[0, 0, w, h]` (away from worn corners) and projection/bleed always lie outside the box; switching tiers never shifts text line breaks, hit targets, or scroll height by a single pixel.
4. **Zero Forbidden Primitives:** Not even `T0` falls back to a rounded rectangle, pill, rectangular box border, divider hairline, or directional drop shadow.
5. **Zero Idle Frame Cost:** Every tier (`T0` through `T3`) runs **0 animation frames** and **0% GPU/CPU** when the page is idle or hidden.

---

## 5. Worked Examples (Deterministic Inputs → Expected Outputs)

Computed directly by running `validate-system.mjs` over the repo's `frontend/src/lib/surface/{digest,color,geometry}.js` and `mobile/themes/*.json`. Two independent models implementing `P1`–`P7` and `C1`–`C10` must reproduce these exact outputs:

| # | Inputs `(theme, scheme, role, content/identity, w×h)` | Digest Prefix / `seed` / Parity | Resolved Coats (`body`, `undercoat`, `halo`) | Ink & Dual Contrast (`WCAG` / `APCA`) | Geometry (`amp`, `reach`, `bleed`, coats `T0/T1/T2`) |
| --- | --- | --- | --- | --- | --- |
| **E1** | `rothko` (dark), `R2_field`, `rothko_field\|story\|pub_901\|4\|`, `340×160` | `764ae110431fd661` / `1984618768` / `warm=false` | `body #560d13` (`L=0.2977 C=0.1040 H=22.4°`), `under #005854`, `halo #490a0f` | `fg #f4ece2` (`12.27:1` / `91.5 Lc`), `muted #d6bea6` (`8.1:1` / `65 Lc`) | `amp 4.48`, `reach 17.6`, `bleed 38`, `1 / 4 / 13` |
| **E2** | `rothko-daylight` (light), `R5_transclusion`, `identity="reuters.com"`, `content="Central banks held rates steady through the fourth quarter."`, `560×180` | `080468ac958cc5c6` / `4210047498` / family `Clay` | `body #ffcfb4`, `under #ffd8c2`, `halo #ffd2bb` | `fg #1d0002` (worst coat `14.05:1` / `83.0 Lc`; worst `±15%` shift `10.05:1` / `65.1 Lc`) | `amp 4.80`, `reach 19.8` (`×1.15` role = `22.77`), `bleed 41` (`45` scaled), `1 / 4 / 13` |
| **E3** | `liquid-metal` (dark), `R2_field`, `rothko_field\|card\|desk-files\|1\|`, `340×130` | `dab2c7f11fdc8184` / `3669149681` / `warm=true` | `body #29323b` (`L=0.3121`, lifted from raw `#1a222b` `ΔL 0.009 → 0.055`), `under #3c6d75`, `halo #232b35` | `fg #f5f8fa` (`12.22:1` / `97.6 Lc`) | `amp 3.64`, `reach 14.3`, `bleed 31`, `1 / 4 / 13` |
| **E4** | `signal` (light), `R3_float`, `rothko_field\|sheet\|launcher-menu\|1\|`, `420×520` | `dd4a6258855dc263` / `3712639576` / `warm=false` | `body #fefefe` (`L=0.996`), `under #80a9ff`, `halo #cddeff` | `fg #000000` (`20.76:1` / `105.2 Lc`) | `amp 4.80`, `reach 22.0` (`×1.35` role = `29.7`), `bleed 44` (`52` scaled), `1 / 4 / 13` |
| **E5** | `gzhel` (light), `R4_accent`, `rothko_field\|cta\|compose\|\|`, `140×44` | `f4823d39cceba273` / `4102176057` / `warm=true` | `body #1440a6` (`L=0.4131 C=0.1712 H=263.2°`), `under #9db9f0`, `halo #1440a6` | `onAccent #ffffff` (`9.08:1` / `94.6 Lc`) | `amp 1.50`, `reach 5.0` (`×0.75` role = `3.75`), `bleed 12` (`10` scaled), `1 / 4 / 13` |

---

## 6. Empirical Validation, Prototype Inspection & What Is Not Proved

### 6.1 Token & Dual-Contrast Validation Across All 27 Theme-Scheme Configurations

We executed the exact `C1`–`C6` solver over **every bundled Choir theme** — all 9 `mobile/themes/*.json` across all claimed schemes (`14` configurations), all `10` presets in `frontend/src/lib/theme.ts`, plus `3` adversarial synthetic user-installed themes (`user-eink-mono` with identical `paper=paper2=#FFFFFF`, `user-midtone-slate` with low-contrast muted ink, and `user-warm-cream` with `ΔL=0.003`) — testing all 6 roles (`R0`–`R5`), all interaction states (`rest`, `hover`, `press`, `selected`), and 6 distinct transclusion identities per theme (`162` transclusion fields).

**Global Worst-Case Metrics (Before vs. After Computed Engine, across all 27 configurations):**

| Metric | Raw Theme Baseline (Worst Case) | Computed Engine `C1`–`C6` (Worst Case) | Target Gate | Pass? |
| --- | --- | --- | --- | --- |
| Tonal separation `\|ΔL(R2, R0)\|` | `0.000` (`user-eink-mono`), `0.009` (`mobile/liquid-metal`) | **`0.039`** (`mobile/lantern` light) | `>= 0.035` | **27/27 Pass** |
| Well separation `\|ΔL(R1, R2)\|` | `0.000` (collapsed to `card`) | **`0.035`** (`mobile/chrome-pastel` light) | `>= 0.030` | **27/27 Pass** |
| Primary ink `fg` on `R0`–`R3` (WCAG) | `9.91:1` (`web/frutiger-aero`) | **`7.45:1`** (`user-midtone-slate` dark) | `>= 4.5:1` | **27/27 Pass (all AAA)** |
| Primary ink `fg` on `R0`–`R3` (APCA) | `81.5 Lc` (`mobile/rothko-daylight`) | **`75.0 Lc`** (`mobile/rothko-daylight` on `R1 Well`) | `>= 75 Lc` | **27/27 Pass** |
| Secondary ink `muted` on `R0`–`R3` (WCAG) | `5.17:1` (`user-midtone-slate`) | **`4.76:1`** (`web/london-salmon` light) | `>= 4.5:1` | **27/27 Pass** |
| Secondary ink `muted` on `R0`–`R3` (APCA) | **`48.3 Lc`** (`user-midtone-slate`), `< 60` on `depth(dark)` & `newsprint(dark)` | **`60.2 Lc`** (`mobile/liquid-metal` dark) | `>= 60 Lc` | **27/27 Pass** |
| Action ink `onAccent` on `R4` (WCAG) | **`3.04:1`** (`web/futuristic-noir` `#FFFFFF` on `#6D8DFF`) | **`4.92:1`** (`web/frutiger-aero` light) | `>= 4.5:1` | **27/27 Pass** |
| Action ink `onAccent` on `R4` (APCA) | `49.0 Lc` (`mobile/depth` dark) | **`47.1 Lc`** (`web/futuristic-noir` solved `#010000` on `#6D8DFF`) | `>= 45 Lc` | **27/27 Pass** |
| Interaction states `fg` (`hover/press/selected`) | Unspecified in current repo | **`7.25:1` / `76.2 Lc`** (`user-midtone-slate` / `vector-heart`) | `>= 4.5 / 75` | **27/27 Pass** |
| Transclusion `R5` coats `fg` (unshifted) | Unchecked for APCA / non-Rothko | **`7.85:1` / `83.3 Lc`** (`user-midtone-slate`) | `>= 4.5 / 75` | **27/27 Pass** |
| Transclusion `R5` coats `fg` (`±15%` shift) | Unchecked for APCA | **`6.63:1` / `65.2 Lc`** (`user-midtone-slate` / `lantern` light) | `>= 4.5 / 65` | **27/27 Pass** |

**Notable Empirical Edge Cases Found by Running the Solver:**
1. **`web/chrome-pastel.hybrid` `R3` vs `R2` lightness:** `panel` (`R2`) is already `#F7FBFE` (`L = 0.982`), leaving only `0.004` lightness headroom for `R3 Float` (`#F9FCFF`). This empirically proves why `R3 Float` cannot rely on lightness alone and requires `C7`'s `1.35×` projection reach + `C3`'s deeper underpainting.
2. **Dark-theme muted ink under APCA:** Four bundled dark themes (`mobile/depth`, `mobile/liquid-metal`, `mobile/newsprint`, `web/futuristic-noir`, `web/carbon-fiber-kintsugi`) passed WCAG 2.x `>= 4.5:1` on `muted` yet fell below APCA `60 Lc` (`51–58 Lc`). Minimal OKLCH `L` nudging (e.g., `depth(dark)` `#B9A8C7 → #C2B2D0`, `newsprint(dark)` `#A3A3A3 → #B9B9B9`) raised every one past `60 Lc` without altering hue.
3. **`web/futuristic-noir` `onAccent` polarity inversion:** Raw white `#FFFFFF` on `#6D8DFF` scores only `3.04:1` WCAG (failing AA) while dark `#010000` jumps to `6.89:1` WCAG (at `47.1 Lc` APCA, clearing the `45 Lc` bold-action floor).
4. **Minimal ink nudge on `rothko-daylight` `R1 Well`:** Introducing recessed `R1 Well` (`#DDC89C`, `L = 0.840`) beneath `#ECD5A4` nudged `fg` minimally from `#2B0709` to `#1D0002` (`ΔL = -0.04`, visually indistinguishable deep oxblood) so `fg` clears `75.0 Lc` APCA even inside the recessed well.

### 6.2 Prototype Page & Visual Inspection Findings

Built [`docs/design/rothko-design-system-prototype-2026-12-24.html`](rothko-design-system-prototype-2026-12-24.html), a self-contained HTML/ES-module lab that imports `frontend/src/lib/surface/{digest,color,geometry}.js` directly and renders every role (`R0`–`R5`), all interaction states, 6 neighboring transclusions, media masking, all 4 tiers (`T0`–`T3`), and a 12-theme matrix across bundled light/dark colorways.

Rendered in headless Google Chrome (`1440px` width) and visually inspected across 6 screenshots:
- **Catch 1 (fixed in prototype & codified in `C6`):** Initially rendering the focus veil's translucent `fill` after the opaque `body` path washed teal tint over the focused card's interior. Moving the focus veil fill *behind* the opaque `body` while keeping only the `2.5px` ragged outer contour stroke in front preserved 100% body contrast (`12.3:1 / 91 Lc`).
- **Catch 2 (fixed in `C3`):** Initial Cartesian OKLab mixing of Rothko crimson `#3A070B` + teal `#27B2AA` produced muddy olive `#4E4F48`. Switching projections to cylindrical OKLCH glazing produced luminous deep spruce `#005854`, clearly visible in the inspected Rothko Triad renders.
- **Confirmed visually:** All 12 colorways in the matrix (including `liquid-metal`, `gzhel` light/dark, `depth` dark, `lantern`, `newsprint`, `chrome-pastel`, `signal` light/dark, `futuristic-noir`) retain unmistakable Rothko field identity without drop shadows, borders, or rounded corners; `T0 → T1 → T2 → T3` side-by-side renders confirm identical silhouettes, role hierarchy, and contrast across tiers.

### 6.3 What Is NOT Proved

- **WebKit / Safari and Firefox rendering** of the prototype page was not run (screenshots were rendered in headless Chromium only).
- **iOS / Android native rendering and simulator screenshots** were not run (per brief boundaries: no native builds, simulators, or deploys).
- **Real e-ink hardware (`update: slow`, 16-level grayscale)** was not tested; `T0` compression is verified visually on an RGB LCD only.
- **`T3` GPU shader pass (WebGL2/WebGPU and `CAMetalLayer`/wgpu)** is represented in the prototype by a static analytical Canvas 2D world-space grain overlay (`0` rAF frames); real 120 Hz mobile frame-time and VRAM budgets for `T3` remain unmeasured and are gated behind the benchmark criteria in §7.
- **Interactive keyboard/screen-reader accessibility** (VoiceOver / NVDA focus traversal and `forced-colors` mode on Windows) was not tested live.

---

## 7. Surface Adoption & Validation Plan Across Choir

1. **Landing Page (`frontend/src/lib/PublicLanding.svelte` & `field-surface.js`):**
   - Remove the 2-theme `ROTHKO_FIELD_THEMES` gate (`Prop1`) so all 10 web themes render content-addressed fields with zero `border-radius`/`box-shadow`/`backdrop-filter` fallback.
   - Adopt `R1 Well` for `.pl-form`, `R2 Field` for department tiles, story cards, and briefs, `R3 Float` for desktop window mats/sheets, `R4 Accent` for primary CTAs, and `R5 Transclusion` for cited source previews.
   - Proof: headless Chromium + WebKit screenshots at `390px` (phone) and `1440px` (desktop) across `rothko`, `rothko-daylight`, `liquid-metal`, `london-salmon`, and `futuristic-noir`, plus automated Dual Contrast + zero-rAF assertions.
2. **Exact Web & Autoradio Phone App (`mobile/AutoradioLab`):**
   - Extend `ground.contract` (`Prop2`) from 3 tones (`card`, `paper`, `accent`) to the 5 non-ground roles (`well`, `field`, `float`, `accent`, `transclusion`) with `C2`/`C3`/`C5`/`C6`/`C7` computed in `rothko-field.ts`.
   - **Native iOS `UIGlassEffect` seam (`ui.contract:Card`, `Layer`):** Keep native iOS glass strictly as a documented platform-material exception on `Layer` only when the owner's theme sets `lens.style == "A"` on iOS 26+, OR converge `Layer` onto `R3 Float` everywhere (preferred long-term so iOS and Web share one borderless, radius-free surface ontology; see `Prop6`). Never allow glass on `R2 Field` content cards or on the web.
   - Proof: `bun test` (parity test between `geometry.js` and `rothko-field.ts`, Dual Contrast over `BUNDLED`, `contract-design-rules.test.ts` extended to forbid any radius/shadow/border on non-excluded boxes), Exact Web staging screenshots (`https://choir.news`), slim simulator iPhone screenshots, and `scripts/check-live-paper-health`.
3. **Autopaper Editions & Expanding Transclusions:**
   - Edition stories use `R2 Field` with `fieldContentKey({ kind: 'story', id: pub_id, revision })`; expanding citations (`SourcePreview`, `SourceExpanded`) use `R5 Transclusion` with `C4` neighbor families on every colorway (not just Rothko themes).
   - E-ink / reader-mode Autopaper views auto-select `T0` via `@media (update: slow), (forced-colors: active)`, delivering zero-haze content-addressed silhouettes with zero JavaScript required for SSR first paint.
4. **Tier `T3` Gate (Future, Strictly After `T2` Is Solid):**
   - Only enable `T3` GPU optical grain / digest micro-morph after a standalone benchmark proves `<= 8.3ms` at 120 Hz on target iPhone and mid-tier Android, `< 2 MB` VRAM, and `0` idle frames, with instant automatic fallback to `T2`.

---

## 8. Numbered Proposals for Orchestrator-Owned Files (`Prop1`–`Prop6`)

Because `frontend/src/lib/surface/*`, `PublicLanding.svelte`, `mobile/AutoradioLab/*`, and `docs/design/rothko-field-visual-surface-2026-12-21.md` are under active work on `lane/exact-rothko-contour`, no edits were made to them. Once the two independent designs converge, apply:

- **`Prop1` (`frontend/src/lib/surface/field-surface.js`, `PublicLanding.svelte`):** Remove the `isRothkoFieldTheme` 2-theme restriction; resolve `ThemeSeed` from computed CSS custom properties (`--choir-bg`, `--choir-panel`, `--choir-fg`, `--choir-muted`, `--choir-accent`, `--choir-accent-2`, `--choir-on-accent`) via `C1`–`C7` so **every** web theme paints Rothko fields and drops legacy `border-radius`/`border`/`box-shadow`/`backdrop-filter` fallbacks. Add `tier` detection (`T0` on `update: slow` / `forced-colors` / SSR, `T1` on `prefers-reduced-motion` / slice budget pressure, `T2` default).
- **`Prop2` (`mobile/AutoradioLab/ground.contract`, `ground-types.contract`, `rothko-field.ts`):** Upgrade `Ground(seed, role, state?)` from 3 tones (`card|paper|accent`) to the 5 non-ground roles (`well|field|float|accent|transclusion`) + interaction state (`rest|hover|press|focus|selected|disabled`), implementing `C2`–`C7` and `C10` (`T0`/`T1`/`T2`) in `rothko-field.ts` with byte-for-byte parity tests against `frontend/src/lib/surface/`.
- **`Prop3` (`frontend/src/lib/surface/color.js`, `mobile/AutoradioLab/rothko-field.ts`):** Add `apcaContrast` (W3 0.0.98G-4g), `glazeOklch` (`C3`), `resolveThemeRoles` (`C2`/`C5`/`C6`), and move the daylight luminous-undercoat replacement inside the `fitGamutToInks` loop (`C4`) so light transclusions keep warm pigment saturation instead of stepping toward white.
- **`Prop4` (`frontend/src/lib/surface/geometry.js`, `mobile/AutoradioLab/rothko-field.ts`):** Add optional `role` (`R1`–`R5`), `tier` (`T0`–`T3`), and `focusRing` parameters to `rothkoGround`, keeping the default (`role='R2'`, `tier='T2'`, `focusRing=false`) 100% backward-compatible with existing byte-parity tests.
- **`Prop5` (`mobile/AutoradioLab/themes.ts`, `frontend/src/lib/theme.ts`):** Unify on one canonical `ThemeSeed` contract (`C1`), add APCA `|Lc|` checks to theme validation alongside WCAG 2.x, and stop emitting legacy `box-shadow`/`edge`/`radii` tokens into new components.
- **`Prop6` (`docs/design/rothko-field-visual-surface-2026-12-21.md`, `mobile/AutoradioLab/ui.contract`):** Cross-link this system document as the governing multi-theme/multi-tier layer above the canonical contour/paint engine; add a standing decision on whether native iOS `Layer` keeps `UIGlassEffect` (`lens.style == "A"`) or converges fully onto `R3 Float`.

---

## 9. Agent Rules (`R1`–`R12`)

The complete, self-contained operational ruleset for coding agents lives in [`skills/rothko-surfaces/SKILL.md`](../../skills/rothko-surfaces/SKILL.md). Summary index:

- `R1` Choose Role First, Never Style
- `R2` Every Filled Surface Is a Content-Addressed Field (Zero Plain/Rounded Rects)
- `R3` Forbidden Primitives (No Pills, Outlines, Divider Lines, Directional Shadows, Bevels, or Fake-Light Gradients)
- `R4` Canonical Content-Key & Identity Addressing
- `R5` One Field, One Tone; Multi-Color Only Across Neighbors
- `R6` Never Hardcode Colors, Fonts, or Radii; Use Resolved Surface Tokens
- `R7` Dual Contrast Gate (WCAG 2.x + APCA Lc) Across All Coats and States
- `R8` Interaction States Use OKLab Pigment Blending & Contour Focus Veils
- `R9` Respect Real Length & Box Containment (Padding Is Text Margin; Bleed Lies Outside)
- `R10` Media Masking & Matting (Images/Video Use `rothkoMask` or Unrounded Mat Inside `R2 Field`)
- `R11` Tier Invariance & Zero Idle Frames (No `requestAnimationFrame` Loops; Honor `prefers-reduced-motion` & `update: slow`)
- `R12` Mandatory Verification Checklist Before Finishing Any UI Change
