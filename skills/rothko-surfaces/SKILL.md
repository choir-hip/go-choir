---
name: rothko-surfaces
description: Mandatory design-system skill for any UI, styling, layout, theme, or visual-surface work in Choir (choir.news landing page, Exact Web, Autopaper, Autoradio). Enforces the content-addressed Rothko field surface model, six semantic roles, computed OKLCH/OKLab relationships, Dual Contrast (WCAG + APCA), and progressive complexity tiers (T0-T3) so agents stop copying legacy rounded/bordered/shadowed patterns.
---

# Rothko Surfaces — Choir Design System Skill

Load and follow this skill before creating or editing any visual surface, card, sheet, button, input, transclusion, media frame, or theme in Choir.

**Canonical references:**
- Surface system spec: [`docs/design/rothko-design-system-2026-12-24.md`](../../docs/design/rothko-design-system-2026-12-24.md)
- Field contour & paint engine: [`docs/design/rothko-field-visual-surface-2026-12-21.md`](../../docs/design/rothko-field-visual-surface-2026-12-21.md)
- Typography contract: [`mobile/docs/typography.md`](../../mobile/docs/typography.md)
- Interactive specimen lab: [`docs/design/rothko-design-system-prototype-2026-12-24.html`](../../docs/design/rothko-design-system-prototype-2026-12-24.html)

**Core warning against copying legacy code:** Older files in this repo still contain `border-radius`, `border: 1px solid`, `box-shadow`, `backdrop-filter: blur(...)`, and hardcoded colors. **Do not copy them.** When you touch a legacy surface, migrate it to the surface role model below.

---

## Step 1: Pick the Role Before Writing Any Markup

Every visual region in Choir belongs to one of **six surface roles (`R0`–`R5`)** or one of **five explicit non-field exclusions (`N1`–`N5`)**. Decide the role first; the surface engine supplies fill, contour, projection, and contrast.

| If you are building… | Role | Content Key (`P3`) | Notes |
| --- | --- | --- | --- |
| Full-screen page, desktop backdrop | **`R0` `ground`** | None (full-bleed substrate) | Never bounded; never a card. |
| Text input (`FieldWell`), code block, recessed quote/well | **`R1` `well`** | `rothko_field\|well\|<id>\|<rev>\|` | Compact `0.55×` projection; focus uses caret + `2px` bottom underline. |
| Story card, list group (`ListGroup`), department tile, notice, toast body | **`R2` `field`** | `rothko_field\|<kind>\|<id>\|<rev>\|<prompt>` | Canonical `1.0×` brush & projection. |
| Menu sheet (`Layer`), command/prompt bar, desk window, popover | **`R3` `float`** | `rothko_field\|sheet\|<id>\|<rev>\|` | Replaces drop shadows with `1.35×` projection reach + deep underpainting. |
| **The** single primary flow CTA (`Btn primary=true`, Compose) | **`R4` `accent`** | `rothko_field\|cta\|<id>\|\|` | At most one per flow step (`contract-design-rules.test.ts` R7). Other actions are accent `fontAction` text, not boxes. |
| Cited web source, transcluded Texture (`RothkoField`), app dock tile | **`R5` `transclusion`** | `content=quoteOrBody`, `identity=hostOrDocId` | Identity-addressed single-tone neighbor family (`C4`). |
| Traffic lights (`12pt` desktop chrome), progress tracks (`th.rule`), `2px` `ChoiceWord`/`SegmentFace` underline, `SelectMark` icon, skeleton line bars, chart glyphs | **Exclusions `N1`–`N5`** | None | Never wrap these in a Rothko field. |

---

## The Twelve Rules (`R1`–`R12`)

Every rule is deterministic: two different models given the same `(content, role, theme, bounds)` must produce the exact same surface.

### `R1` — Choose Role First, Never Style
Declare the component's semantic role (`R0`–`R5`) before any layout or visual property. Never invent ad-hoc surface variants (`card-alt`, `soft-pill`, `elevated-box-2`).
- **Reason:** Prevents token sprawl and legacy copy-paste drift (Serval `/become-designer` lesson).

### `R2` — Every Filled Surface Is a Content-Addressed Field
Every filled rectangle (`R1`–`R5`) MUST render through the Rothko field surface (`Ground` / `FieldGround` / `RothkoField` in Exact; `use:rothkoField` / `rothkoGround` on web). Plain CSS rectangles and rounded rectangles (`border-radius > 0`) are forbidden on filled surfaces.
- **Reason:** Owner (2026-12-24): *"We are looking to replace all rects/rounded rects with Rothko fields."*

### `R3` — Forbidden Primitives
Never emit any of the following on a Rothko surface or page layout:
1. **No pills or capsules** (`th.radiusPill`, `border-radius >= min(w,h)/2`, outlined tag bubbles).
2. **No outlines or borders** (`border-style: solid`, `border-width > 0` with color, `box-shadow: inset 0 0 0 1px ...`).
3. **No divider hairlines** (no `<hr>`, no `border-bottom` between list rows or under mastheads; use `Breath` negative space, vertical padding, and typography).
4. **No directional drop shadows or bevels** (`box-shadow` with y-offset, fake top specular highlight `inset 0 1px 0 rgba(255,255,255,...)`, fake-light linear gradients).
5. **No CSS blur or SVG `<feTurbulence>` filters** on fields (`filter: blur(...)`, `backdrop-filter: blur(...)` on web). Softness lives strictly in the stepped contour coats (`P5`).
- **Reason:** Owner (2026-11-15, 2026-12-19, 2026-12-24) and `contract-design-rules.test.ts` (R2–R7).

### `R4` — Canonical Content-Key and Identity Addressing
Always compute the contour seed deterministically from real content using `fieldSeed(contentKey, identityKey)` (`digest.js` / `rothko-field.ts`):
- For `R1`–`R4`: `contentKey = "rothko_field|" + kind + "|" + id + "|" + revision + "|" + prompt`. Never pass `Math.random()`, `Date.now()`, array index alone, or a constant string shared by distinct items.
- For `R5`: pass `identity = fieldIdentity(hostOrTextureTarget)` (strips `@revision` from `texture:<doc>@<rev>` so a document keeps its tonal family across revisions) and `content = quoteOrBody`.
- **Reason:** Same content at the same size must yield byte-identical contours on every device; changing one byte of content must visibly shift the silhouette.

### `R5` — One Field, One Tone; Multi-Color Comes Only From Neighbors
Never paint stripes, multi-hue gradients, or contrasting seams inside a single field. Inside one field, all coats (`body`, `halo`, `scumble`) stay within `|ΔH| <= 12°` OKLCH.
- Color variety comes only from adjacent `R5` neighbor families (`C4`) and alternating cool/warm underpainting projections (`(seed & 1)` in `C3`).
- Underpainting projections use **cylindrical OKLCH glazing (`glazeOklch`)**, never Cartesian OKLab/sRGB mixing of opposite hues (which turns complementary red+teal into muddy gray).
- **Reason:** Owner (2026-12-23): *"each rectangle should be basically one color tone, just painterly blended together. The multiple colors come from neighboring color fields."*

### `R6` — Never Hardcode Colors, Fonts, or Radii
Components never write raw hex codes, `rgb()`, font family names, or pixel radii. Bind exclusively to resolved theme/surface tokens (`R0`–`R5` body/undercoat/halo, solved `fg`/`muted`/`onAccent`, and semantic font tokens `fontHead`, `fontText`, `fontLabel`, `fontAction`, `fontMono` from `mobile/docs/typography.md`).
- **Reason:** Guarantees every Choir colorway (all 9 bundled mobile themes, all 10 web presets, light, dark, and any user-installed theme) works automatically without per-theme overrides.

### `R7` — Dual Contrast Gate (WCAG 2.x + APCA W3 0.0.98G-4g)
Every rendered text/surface combination must satisfy **both** gates across all colorways and all coats (including `±15%` sRGB glaze shift `FIELD_MAX_SHIFT = 0.15` on `R5`):
- Primary text (`fg` on `R0`–`R3`, `R5`): **WCAG `>= 4.5:1`** (`>= 7.0:1` on `rothko` dark) **AND APCA `|Lc| >= 75`** (`>= 65` at `±15%` glaze shift).
- Secondary text (`muted` on `R0`–`R3`): **WCAG `>= 4.5:1` AND APCA `|Lc| >= 60`**. (On `R5 Transclusion` outside `rothko` dark, use `fg` for all text/actions, never `muted`.)
- Action label (`onAccent` on `R4`, semibold 600 `fontAction`): **WCAG `>= 4.5:1` AND APCA `|Lc| >= 45`**.
- **Solve order:** Compute the surface role ladder (`C2`) **first**, then minimally step ink OKLCH lightness (`C5`) if a theme's raw ink fails. Never crush dark surfaces to `#000000` to chase a dim muted ink.

### `R8` — Interaction States Use OKLab Pigment Blending and Contour Focus Veils
Never lift cards with shadows on hover or draw rectangular CSS `outline` boxes around organic fields:
- **Hover:** `mixOklab(body, isLight ? fg : accent2, isLight ? 0.05 : 0.07)` + `1.25×` projection opacity.
- **Press:** `mixOklab(body, isLight ? fg : accent2, isLight ? 0.09 : 0.12)` + `1.35×` projection opacity and `0.90×` reach.
- **Focus (`focus-visible`):** Paint an outer `accent` veil (`opacity 0.26`, `reach × 0.62`) **behind** the opaque `body` (so body contrast is never diluted!) plus a `2.5px` `accent` stroke along the field's own ragged contour (`reach × 0.25`, `coat = 15`). For `R1 Well` inputs, use caret + `2px` bottom `accent` underline.
- **Selected:** `mixOklab(body, accent, isLight ? 0.09 : 0.14)` + full-chroma `accent` undercoat + non-color typographic cue (`SelectMark` or `2px` underline).

### `R9` — Respect Real Length, Box Containment, and Breathing Gaps
- Always generate contours at the element's real measured pixel/point size (quantized to `4px` buckets `< 96px`, `8px` buckets `>= 96px`). Never stretch a fixed-aspect drawing across different box sizes.
- `body` always uses `keep: true` so it covers `[0, 0, w, h]` away from worn corners; projection and rim extend outward by `bleed = ceil(reach + amp * 4.4)`.
- Padding is real text margin: `pad >= ceil(amp * 3.5 + 8)` (`>= 20px` landing cards, `>= 16px` app cards, `>= 12px 22px` `R4 Accent`).
- Inter-field gaps: `gap >= ceil(reach * 0.85)` (`>= 24px` desktop, `>= 16px` phone) so projections overlap and mix without opaque bodies colliding.

### `R10` — Media Masking and Matting
Photographs and video never take `border-radius` or stroked frames. Mask media with `rothkoMask(content, w, h)` on web/landing, or place media square and unrounded inside an `R2 Field` mat in the Exact app.

### `R11` — Tier Invariance and Zero Idle Frames
Respect the four complexity tiers (`T0`–`T3`):
- **`T0` (E-Ink `update: slow|none`, `forced-colors`, SSR):** 1 opaque content-addressed `body` coat (`2×` vertex step, `0ms` motion, `1.25px` contour stroke if monochrome/forced-colors). Still NEVER a plain/rounded rect.
- **`T1` (`prefers-reduced-motion`, low-power, `> 24` dense fields):** 4 coats (`1 undercoat + 1 rim + 1 body + 1 scumble`, `1.4×` step), instant or `<= 120ms` opacity fade (`0ms` under reduced motion).
- **`T2` (Canonical baseline):** 13 coats (`4 proj + 4 rim + 1 body + 4 scumble`), `8ms` time-sliced flush.
- **`T3` (Optional GPU enhancement):** Exact `T2` geometry + shared viewport world-space grain (`<= 2.5%` L) + digest micro-morph (`420ms`), auto-dropping to `T2` on context loss or frame overrun.
- **Zero idle cost:** Never add a `requestAnimationFrame` loop. Paint only on mount, content change, quantized resize, or theme change. Defer painting while `document.hidden` or `data-idle`.

### `R12` — Mandatory Verification Checklist Before Finishing
Before declaring any UI change done, verify and report:
1. **No forbidden primitives:** `grep` / `contract-design-rules.test.ts` confirms zero added `border-radius`, `border-style: solid`, `box-shadow`, or `backdrop-filter` on filled surfaces.
2. **All states inspected:** Check `rest`, `hover`, `press`, `focus`, and `selected` — verifying focus veil stays behind the opaque body and never dims text.
3. **Cross-colorway check:** Verify in **Rothko Triad (dark)**, **Rothko Daylight (light)**, **at least one non-Rothko dark theme (`liquid-metal` or `gzhel` dark)**, and **at least one high-contrast light theme (`signal` or `newsprint` light)**.
4. **Tier check:** Verify identical silhouette, layout geometry, and Dual Contrast at **`T0` (e-ink/SSR)** and **`T2` (canonical vector)**, plus `prefers-reduced-motion: reduce`.
5. **Contrast telemetry:** Confirm zero WCAG `< 4.5:1` and zero APCA `< 75 Lc` (`fg`) / `< 60 Lc` (`muted`) / `< 45 Lc` (`onAccent`) regressions.

---

## Anti-Pattern Trap Table (Legacy Code → Correct Rothko Pattern)

| Legacy Pattern Found in Repo | Do NOT Copy — Write This Instead |
| --- | --- |
| `border: 1px solid var(--choir-border); border-radius: 12px; box-shadow: var(--choir-shadow-soft);` | Role `R2 Field` (`use:rothkoField` / `Ground(seed, role="field")`), `border: 0; border-radius: 0; box-shadow: none;` |
| `background: var(--choir-panel); border-radius: 999px;` (pill/chip) | `ChoiceWord` (word in `fontAction` + `2px` accent underline when selected) or `R2`/`R4` Rothko field |
| `border-bottom: 1px solid var(--choir-border);` between list rows | `Breath` / vertical row padding (`padding: 12px 16px`), zero hairlines |
| `box-shadow: 0 24px 60px rgba(0,0,0,0.46)` on sheet/modal | Role `R3 Float` (elevated tonal step + `1.35×` projection reach + deep underpainting) |
| `outline: 2px solid var(--choir-accent)` rectangle around a field | `C6` contour focus veil behind body + `2.5px` ragged contour stroke (`coat = 15`) |
| `if (!isRothkoFieldTheme(id)) return;` | Resolve `ThemeSeed` via `C1`–`C6` for **every** bundled and user-installed theme |

---

## Worked Verification Examples (Expected Deterministic Outputs)

Use these 3 golden fixtures to verify your implementation produces byte-identical surface tokens:

1. **Story card on dark Rothko:**
   - Input: `theme=rothko (dark)`, `role=R2`, `content="rothko_field|story|pub_901|4|"`, `size=340×160`
   - Expected: `seed=1984618768` (`warm=false`), `body=#560d13`, `undercoat=#005854`, `halo=#490a0f`, `fg=#f4ece2` (`12.27:1` / `91.5 Lc`), `amp=4.48`, `reach=17.6`, `bleed=38`, coats `T0=1 / T1=4 / T2=13`.
2. **Card on Liquid Metal (proving `C2` tonal separation fix):**
   - Input: `theme=liquid-metal (dark)`, `role=R2`, `content="rothko_field|card|desk-files|1|"`, `size=340×130`
   - Expected: `seed=3669149681` (`warm=true`), `R0=#1c242e`, `R1=#131a23`, `R2=#29323b` (`ΔL=0.055`, up from raw `0.009`), `R3=#343d48`, `undercoat=#3c6d75`, `fg=#f5f8fa` (`12.22:1` / `97.6 Lc`).
3. **Transclusion on Rothko Daylight:**
   - Input: `theme=rothko-daylight (light)`, `role=R5`, `identity="reuters.com"`, `content="Central banks held rates steady through the fourth quarter."`, `size=560×180`
   - Expected: `seed=4210047498`, family `Clay`, `body=#ffcfb4`, `undercoat=#ffd8c2`, `halo=#ffd2bb`, `fg=#1d0002`, worst coat `14.05:1` / `83.0 Lc`, worst `±15%` shift `10.05:1` / `65.1 Lc`.
