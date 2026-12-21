# Rothko Field Visual Surface (`rothko_field`) — Canonical Design & Compute Bounds (2026-12-21)

Standing: governing | kind: decided | settled-by: owner review of v2 dry-brush prototype and 2026-12-21 direction wiring `rothko_field` onto `choir.news` landing surfaces | note: canonical design for the pure `rothko_field` surface library, interactive lab, compute-bounds benchmark, and `choir.news` landing integration (§8).

**Owner naming ruling (2026-12-21):** this visual surface is called the **Rothko field** and its identifier is `rothko_field`, not `rothko_rect`. Earlier design references were renamed in the same change.

Class: yellow (pure prototype library, interactive lab, benchmark, tests and design doc; rollback: revert). Written 2026-12-21 from `origin/main` at `700e29058`. No `App.svelte` or production route was modified.

Read alongside [Layout as Content: Texture-as-Layout, Transclusion Unfolding, Visual Surfaces, and Typography](texture-as-layout-and-visual-surface-2026-12-21.md) §3, [Universal Texture-as-Agent-Context and the Yaegi–Exact Bridge](universal-texture-agent-context-and-exact-bridge-2026-12-21.md), and the [operating contract](../../AGENTS.md).

---

## 1. What Is Built (Isolated Prototype)

| Surface | Path | Role |
| --- | --- | --- |
| Digest + params | `frontend/src/lib/surface/digest.js` | Pure synchronous SHA-256 (UTF-8 strings or bytes) and deterministic `rothkoFieldParams(contentBytes, { width, height, featherPx, irregularity, coats, shape, identityBytes })` |
| OKLCH color | `frontend/src/lib/surface/color.js` | OKLCH ↔ OKLab ↔ linear sRGB ↔ sRGB conversions, chroma-preserving hue-fixed gamut clamp, `sampleRothkoGamut(digest, gamutSpec)`, WCAG `contrastRatio` / `pickReadableInk`, starter presets |
| Geometry + masks + cache | `frontend/src/lib/surface/geometry.js` | Aspect-aware feathered SDF `evalRothkoFieldSDF` / `evalRothkoFieldAlpha`, `sampleRothkoFieldGrid`, organic SVG path `generateRothkoFieldPath`, lightweight data-URI mask `generateRothkoMaskSVG`, bounded LRU `createFieldCache` keyed on `(digestHex, quantizedW, quantizedH, gamutKey)` |
| WebGL2 surface | `frontend/src/lib/surface/webgl.js` | `ROTHKO_VERTEX_SHADER`, `ROTHKO_FRAGMENT_SHADER`, on-demand `createRothkoWebGLRenderer(canvas)` (context loss handling, DPR cap 2, no RAF loop, media texture masking) |
| Barrel | `frontend/src/lib/surface/index.js` | Public exports for the library |
| Interactive lab | `frontend/scripts/rothko-field-lab.html` | Standalone live prototype page importing the barrel |
| Benchmark | `frontend/scripts/bench-rothko-field.mjs` | Reproducible Node compute-bounds benchmark (1, 20, 60, 200 fields; cold/warm p50/p95/p99 µs; retained heap) |
| Tests | `frontend/tests/rothko-field.test.mjs` | `node --test` unit suite covering vectors, determinism, aspect invariance, OKLCH gamut, WCAG contrast, SVG mask validity, LRU cache and shader contract |

Everything in `frontend/src/lib/surface/` is zero-dependency modern ES modules (`.js`) with no Node built-ins, no bundler-specific syntax and no build step: the same files run in Node, browsers, and Exact/Bun.

---

## 2. The Four-Layer Algebra

Every visual container or media mask is a pure function of four orthogonal inputs:

```
rothko_field(params, gamut, medium)
  = Digest(SHA-256(contentBytes))
  × Geometry(aspect-aware feathered SDF in bounds)
  × Gamut(caller-supplied OKLCH coats)
  × Medium(world-space fabric grain)
```

### 2.1 Layer 1 — Content Digest (SHA-256)

- `sha256Hex(input)` / `sha256Bytes(input)` implement SHA-256 synchronously over UTF-8 strings, `Uint8Array`, `ArrayBuffer` or views, verified against NIST vectors (`""`, `"abc"`, 56-byte and 112-byte multi-block messages, 1,000,000 × `"a"`).
- A deterministic Mulberry32 PRNG seeded from digest words maps the 32-byte digest into bounded field parameters. Optional `identityBytes` establishes a macro temperament (`seed` XORs the identity digest) while `contentBytes` still drives the content digest and micro-shifts.
- `rothkoFieldParams` extracts:
  - **Aspect-aware edge harmonics** — 4 harmonic waves in normalized inner coordinates with amplitudes summing to `ampMax = minDim × (0.008 + 0.032 × irregularity)`; frequencies are aspect-compressed on the long axis so wide and tall fields keep equivalent cadence.
  - **Brush-lift corner softness** — per-corner normalized radii `cornerRadiiNorm` (rect: `0.05..0.46 × min(innerHalfW, innerHalfH)`; pill: `0.92`; seal: ellipse).
  - **Bleed asymmetry** — per-side bleed `left/right/top/bottom` in `±0.14 × irregularity`.
  - **Coat offsets** — 3 offset records `(dx, dy, twist, seed)` (within `±0.08` normalized) plus a tilted secondary **band** coat `(center, height, tilt, strength)`.
- Changing one byte of content changes the digest, so harmonics, bleeding, corner lift, coat offsets and pigment colors shift subtly; the field's bounds, aspect and feather envelope do not change. A test asserts the mean alpha grid shift is visible and bounded.

### 2.2 Layer 2 — Aspect-Aware Geometry / Feathered SDF

- Geometry lives in the bounding box `(width, height)`; all harmonic coordinates are normalized by the **inner half extents** `(innerHalfW, innerHalfH)`, not by a single radius. The inner box is inset so the entire feathered skirt fits inside the layout bounds:

```
featherMax = featherPx × (1 + 0.7 × maxBleedAbs)
inset      = min(featherMax + ampMax + 0.5, minDim × 0.42)
innerHalf  = (width/2 − inset, height/2 − inset)
```

- `evalRothkoFieldSDF(px, py, spec)` returns signed distance in pixels (negative inside): rounded-box SDF with per-corner radii (or elliptical seal SDF), displaced by the harmonic field `disp(u, v)`.
- `evalRothkoFieldAlpha(px, py, spec)` applies a local feathered smoothstep over `[sdf − featherLocal, sdf + featherLocal]` where `featherLocal` is stretched by the side bleed. The result is strictly in `[0, 1]`, equals `0` at every box border and corner, and reaches `1` throughout the interior.
- **Aspect-ratio invariance:** verified for 16:9 hero, 1:1 tile, 3:4 article card, 9:16 story, 18:1 pill and 1:1 seal — center alpha > 0.99, border/corner alpha < 1e-4, outside alpha exactly 0, no circular `border-radius`.
- `generateRothkoFieldPath(spec, { samplesPerEdge })` traces the organic closed boundary (Catmull-Rom → cubic Béziers) with a Gaussian feather filter definition.
- `generateRothkoMaskSVG(spec)` returns `{ svg, dataUri, cssMaskImage, width, height, path, filterId }`: a ~1.9–3.1 kB SVG data URI for `mask-image` / `-webkit-mask-image` on `<img>`, `<video>` and container backgrounds. Same field geometry as the shader.
- **Bounded LRU cache:** `createFieldCache({ maxEntries })` with `get` / `set` / `getOrCompute`, promotion on hit, strict eviction, and `{ hits, misses, evictions, sets, size }` stats. Key: `makeFieldCacheKey(digestHex, quantizedW, quantizedH, gamutKey, step = 8)` quantizes dimensions in 8 px buckets.

### 2.3 Layer 3 — Caller-Supplied OKLCH Gamut & Multi-Coat Blending

- Conversions follow Björn Ottosson's OKLab matrices with exact sRGB transfer functions; `gamutMapOklch` binary-searches chroma down while holding `l` and `h` fixed so hue never shifts under clamping. Every returned RGB channel is strictly `[0, 1]`; `chromaClamped` reports truncation. `oklchToSrgb` / `oklchToColor` / `rgb01ToHex` / `hexToRgb01` round-trip within sRGB tolerance.
- `sampleRothkoGamut(digest, gamutSpec)` accepts a caller-supplied accepted range:

```js
{
  base: { l, c, h },              // L 0..1, C, H degrees
  range: { l, c, h },             // allowed variation
  mode: 'monochrome' | 'tonal' | 'duotone' | 'polychrome',
  accentHueOffset: 142,           // degrees, used by duotone/polychrome
  substrate: 'linen' | 'rag_paper' | 'porcelain' | 'eink' | 'none'
}
```

- Returns four pigment coats: `undercoat`, `body`, `halo`, `band` (3 coats + optional secondary band), each `{ oklch, oklab, linearRgb, rgb01, rgb, rgb255, hex, css }`, plus `ink` (WCAG readable ink from `pickReadableInk`) and contrast metrics (`bodyInk`, `bodyInkAA/AAA`, `bodyHalo`, `bodyUndercoat`).
- Mode semantics verified by tests: **monochrome** keeps one hue across all coats; **tonal** stays within `±range.h` of base; **duotone** separates base-family coats from a secondary hue at `base.h + accentHueOffset`; **polychrome** spreads 3+ distinct hues. Every shipped preset (`rothko-triad-cinnabar`, `rothko-daylight-ochre`, `gzhel-cobalt`, `duotone`, `polychrome`) is valid in every mode.
- In GLSL the coats are passed as OKLab `vec3[4]` and blended in OKLab/linear RGB with wet-on-wet domain-warped `fbm` noise: undercoat, body, tilted band mask, and a luminous scumbled halo concentrated on the feathered skirt (`4·α·(1−α)`). Output is gamma-encoded to sRGB.

### 2.4 Layer 4 — World-Space Medium (and Media Masking)

- World-space grain is evaluated at `worldPx = uWorldOrigin + px`, so sibling fields rendered with page/world origins share one continuous fabric without seams. Mediums: `linen` (woven warp/weft + thread + fiber), `rag_paper` (fbm tooth + fibers), `porcelain` (subtle wobble + speckle), `eink` (quantized hash grain), `none`.
- **Image/video masking:** the same field alpha masks media two ways:
  1. **CSS/SVG:** `mask.src = mask.cssMaskImage` on `<img>`, `<video>` or a container (no GPU context needed; tier 0 fallback).
  2. **WebGL2 texture:** `renderer.render(spec, gamut, { media: canvasOrVideoOrImage, mediaRect })` uploads `uMediaTex` and composites the sampled media tinted by the coat palette, then multiplies by the exact same `fieldAlpha` — edges dissolve into the fabric.
- **Future typography/headline field applications:** the same gamut/medium/alpha contract is intended for headline coloration and feathered type plates; no production typography is wired in this change.

---

## 3. Exact Compute-Bounds Analysis (Mobile & Web)

### 3.1 Measured CPU/JS Library Bounds

Measured on this Mac worktree with `node frontend/scripts/bench-rothko-field.mjs` (Node v22.19.0, `--expose-gc` auto re-exec for stable retained heap). Work per field: SHA-256 digest + params + OKLCH gamut + SVG mask + 64×64 SDF alpha grid sample. "Cold" computes everything with no cache; "warm" is a cache hit on params/gamut/mask plus the 64×64 SDF grid evaluation.

| Simultaneous fields | Cold p50 µs | Cold p95 µs | Cold p99 µs | Cold batch p50 ms | Warm p50 µs | Warm p95 µs | Warm p99 µs | Warm batch p50 ms | Retained heap KiB | Heap / field B | Cache hit % |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 665.1 | 817.9 | 824.0 | 0.67 | 508.46 | 523.21 | 598.54 | 0.51 | 8308.5 | 33234 | 100.0 |
| 20 | 595.4 | 623.0 | 654.2 | 11.91 | 505.12 | 584.19 | 707.57 | 10.10 | 7922.3 | 31202 | 100.0 |
| 60 | 576.5 | 589.8 | 589.8 | 34.59 | 501.16 | 525.99 | 546.16 | 30.07 | 9074.0 | 30972 | 100.0 |
| 200 | 630.0 | 680.5 | 680.5 | 126.00 | 540.75 | 568.56 | 568.56 | 108.15 | 12100.5 | 30977 | 100.0 |

Reading the numbers:

- **Per-field cold cost is ~577–665 µs** and is dominated by the 64×64 SDF grid (4,096 `evalRothkoFieldAlpha` calls). Digest + params + gamut + SVG mask for the entire 60-field batch costs **~35 ms cold** synchronously; cache hits avoid recomputation.
- **Retained cache footprint is ~31 kB per field** (params + gamut objects + SVG mask/data-URI strings), bounded strictly by `maxEntries` (512 entries ≈ 16 MB worst case; production tiers should size to visible fields, e.g. 128–256 entries ≈ 4–8 MB). Easy reduction: retaining only `dataUri` instead of `svg + dataUri + cssMaskImage` duplicates.
- **Warm retrieval + 64×64 SDF grid is ~0.5 ms/field**; for 60 fields that is ~30 ms on one JS thread, which is why scrolling must use cached bitmaps/textures rather than re-evaluating SDFs per frame.
- The 8 px dimension quantization (`makeFieldCacheKey`) means resize jitter and DPR/subpixel changes reuse buckets instead of thrashing the cache.

### 3.2 Fragment Shader ALU Budget (Analytic Estimate)

Per fragment, the prototype fragment shader executes:

- **Geometry/SDF:** 4 harmonic `sin` (SFU) + ~20 ALU; rounded-box SDF (or seal) ~25 ALU + 1 `sqrt`; bleed-scaled smoothstep alpha ~10 ALU.
- **Pigment blending:** 3 × `fbm` (4 octaves × 4 hashes each) ≈ ~450 ALU + ~40 ALU of mixing and edge-halo math.
- **Medium grain:** 1 medium branch (linen ≈ 6 `sin` + hash, rag_paper ≈ another `fbm`, porcelain/eink much cheaper).
- **Total:** roughly **~550–700 ALU/SFU operations per covered fragment**, with early-out (`alpha <= 0.0005`) skipping outside pixels.

Analytic GPU scaling (estimates, not real-device measurements):

- A 320×180 hero at DPR 2 covers up to `640×360 = 230k` fragments → ~130–160 M ops per full repaint; a phone 360×780 page with ~6 visible fields at DPR 2 over ~60% coverage is roughly `6 × 180×150×0.6 ≈ 1M` fragments → ~0.6 G ops per full repaint.
- Mid-tier mobile GPUs deliver tens to low hundreds of GFLOP/s with tiled fragment pipelines, so one full repaint of all fields is ~1–5 ms class. That is acceptable for **invalidation events** (content digest change, new dimension bucket, palette/edit change) but **not** for every scroll frame.

### 3.3 Why One Shared Instanced-Quad Surface / Cached Bitmap Beats Per-Card Contexts

- **One shared WebGL2 context** (`createRothkoWebGLRenderer`) compiles the shader once (measured compile in the lab header; typically a few ms) and reuses a single program, VAO, quad VBO, uniform locations and a single media texture unit. Browsers cap live WebGL contexts (~16 in Chromium; less on iOS WKWebView); per-card contexts would exhaust contexts, duplicate shader programs/VRAM and cause context-loss churn on scroll.
- **Cached static bitmap / mask tier:** render a field once into an offscreen canvas/texture keyed by `(digest, quantizedW, quantizedH, gamutKey)` and reuse it while scrolling or while nothing changed. Invalidation happens only on a content-digest change or a dimension-bucket change. Steady-state scrolling then costs only compositing the cached bitmap (GPU texture blit), with **zero fragment-shader work**, targeting **< 0.5 ms/frame on 120 Hz mobile** (8.33 ms frame budget; 0.5 ms leaves > 7.8 ms for layout/paint). The lab's shared-renderer flow demonstrates the single-context + bitmap-copy model (`render()` followed by `drawImage(sharedCanvas, …)`).
- **Zero idle work:** the renderer has no RAF loop; it draws only on demand. The lab's only RAF loop is the explicit media "Play" toggle, cancelled on pause/hidden/visibility change. Idle tabs spend 0 GPU frames.
- **DPR capping:** rendering uses `min(devicePixelRatio, 2)`; DPR above 2 adds pixels quadratically with little perceptual gain for soft feathered pigment fields.
- **Tier 0 fallback (SSR / e-ink / reduced motion / no WebGL):** deterministic SVG `<path>` + `<filter>` mask data URI (`~2–3 kB`) + CSS gradient paint; zero GPU context overhead. Verified in tests and used by every lab card's right pane.

### 3.4 Media Masking Cost

- CSS `mask-image` on `<img>`/`<video>` composites on the GPU with the same SVG data URI; no JS loop.
- WebGL media texture path adds one texture sample (`texture(uMediaTex, uv)`) and one mix per fragment; video textures update via `texImage2D` per changed frame only (media sync in the lab updates at ~30 fps while playing, zero while paused).

---

## 4. Interactive Prototype Lab

Open `frontend/scripts/rothko-field-lab.html` through the Vite dev server (e.g. `pnpm --dir frontend run dev` then `/scripts/rothko-field-lab.html`) or any static file server rooted at `frontend/`.

The lab demonstrates:

1. **Content input** — type/edit one character; every field re-digests and its feathered edge/wash shifts live while layout bounds and aspect stay fixed.
2. **Caller OKLCH controls** — preset selector (Rothko Triad Cinnabar, Rothko Daylight Ochre, Gzhel Cobalt, Duotone, Polychrome), mode, base L/C/H, accent hue offset, substrate/medium, irregularity.
3. **Aspect-ratio grid** — 16:9 hero, 1:1 tile, 3:4 article card, 9:16 story and 18:1 pill rendered side-by-side as **WebGL2** (via the one shared context) and **SVG/CSS mask fallback**, with per-card draw time and mask size.
4. **Live image/video masking demo** — a procedural “photo/video” canvas is masked in two ways: CSS `mask-image` on an `<img>` and WebGL2 `uMediaTex` sampling through the field alpha; Play/Pause controls the only RAF loop and stops it when hidden.
5. **60-field stress/FPS telemetry** — 7 passes of 60 simultaneous fields on the shared context; reports cold frame ms, warm avg/p50/p95, FPS equivalent, 120 Hz headroom, cache hits/misses/evictions, hit rate, shader compile ms, context count and idle RAF frames.

---

## 5. Proof & Verification

- **Headless Chrome smoke test of the lab** (Chrome `--headless=new` with SwiftShader WebGL2 on this Mac): shader compiled in 4.10 ms, `WebGL2 ready · 1 shared context`, 60-field stress ran 7 passes with 85.7% cache hit rate (60 cold misses, 360 warm hits), warm frame avg 2.00 ms / p95 2.40 ms (**software rasterizer, not a device measurement**), zero page JS errors. This exercises GLSL compilation, uniform upload, media texture masking and the card grid, not real mobile GPU timing.
- `node --test frontend/tests/rothko-field.test.mjs` — 11/11 tests pass: NIST SHA-256 vectors, determinism and 1-byte avalanche sensitivity, option clamping, aspect-ratio invariance (16:9, 1:1, 3:4, 9:16, 18:1 pill, seal), raw-spec geometry resolution, OKLCH/OKLab/linear-sRGB round-trips and hue-preserving gamut clamp, gamut modes/contrast/presets, WCAG contrast helpers, SVG mask data-URI validity and bounds, LRU eviction/hit/key quantization behavior, and GLSL ES 3.00 shader uniform/syntax contract.
- `node frontend/scripts/bench-rothko-field.mjs` — results in §3.1 (cold p50 ~577–665 µs/field for 1–200 fields; ~31–33 kB retained heap per cached field; 100% warm cache hits).
- `pnpm --dir frontend run build` — passes with zero regressions (frontend production build + contract/package/kernel checks).
- Gates: `python3 -I scripts/check-entries`, `python3 -I scripts/check-doc-standing --base origin/main`, `scripts/check-goal-files` all pass.

**Not proved:** real iPhone/mid-tier Android GPU frame time and battery under a production surface (no device build or staging deploy in this isolated change); visual/typographic sign-off by the owner; production integration into `App.svelte`, Exact contracts or Autoradio.

---

## 6. Residual Risks & Next Steps

- Retained mask strings duplicate SVG + data URI (~31 kB/field); trim to one representation when productionizing and cap cache size to visible field count.
- The fragment pigment `fbm` cost (~450 ALU) may be reduced with 2–3 octave noise or a pre-baked noise texture if device telemetry shows pressure; static bitmap caching already removes it from scroll.
- SVG feather filter uses `feGaussianBlur` and approximates the analytic SDF skirt; visually close but not bit-identical to WebGL alpha.
- Next step: owner review of the lab + benchmark, then (if accepted) a production tier integration behind a real surface with device frame-time measurement (Safari/Chrome mobile, Instruments/Xcode GPU trace) and DPR-aware bitmap cache lifecycle (evict on scroll-out).

## 7. Replaced / Undo

- **Replaced:** no production behavior. Renames `rothko_rect` → `rothko_field` in the three 2026-12-21 design/definition documents and adds the library, lab, benchmark, tests and this doc.
- **Undo:** revert the commit; the new `frontend/src/lib/surface/` directory, lab, benchmark, tests, doc and changelog entry disappear and the three docs return to the old `rothko_rect` wording.

## 8. First production wiring (2026-12-21, orange)

`frontend/src/lib/surface/field-surface.js` is the first production consumer: the `rothkoField` Svelte action paints a content-addressed plate (or masks an image) from the one shared WebGL2 context, with no animation frame, deferral while hidden or idle, a time-sliced queue, a 1 Mpx backing-store cap, a static SVG tier for reduced motion or no WebGL2, and a lightness fit that keeps every coat at WCAG AA against the theme's text, muted and accent inks. It is wired onto `PublicLanding.svelte` in the two Rothko themes only. Still **not proved**: a real-GPU frame time, the Autopaper desktop window (package modules cannot import it until the SDK exports it), and the WebGL media-texture mask path (the landing uses the CSS/SVG mask tier). See [the change](../changes/2026-12-21-rothko-fields-on-choir-news-and-exact-wimp-spike.md) and [the Exact WIMP spike](choir-news-exact-wimp-lens-2026-12-21.md).
