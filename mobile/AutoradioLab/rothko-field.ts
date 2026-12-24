// Expanding Rothko transclusion fields: the paint of a source field, in shared code (design 2026-12-23, section 4.4-4.5).
// The canonical OKLCH tonal gamut, content-addressed `rothkoFieldParams` and organic Catmull-Rom field geometry are a
// zero-dependency port of frontend/src/lib/surface/{digest,color,geometry,field-surface}.js so the Svelte surface and the
// Exact surface pick the same single-tone family, the same organic boundary and the same OKLCH coats for the same
// identity and content on web and iPhone (failure F3).
//
// Owner direction (2026-12-23): "each rectangle should be basically one color tone, just painterly blended together. The
// multiple colors come from neighboring color fields." and "our new transclusion rectangles are sharp corners. What
// happened to the Rothko field rectangular complex shapes?? The irregular shapes (and coloring) are essential — the idea
// is that the particular irregularity is a function of the content within it."
//
// Failure list (written before the code; rothko-field.test.ts names each):
//  F3 the same host gets different families, boundaries or colours on two stories, or on web and iPhone.
//  F4 a field falls below the contrast gates: dark Rothko ivory >= 7:1 and sand >= 4.5:1 across all four coats under the
//     worst-case grain endpoints; Daylight and other color-field themes >= 4.5:1 against their fg; a theme without a `field`
//     block paints the organic field in one tonal family from its own paper2/accent/accent2, stands out from paper and
//     paper2, and keeps fg >= 4.5:1 on every coat.
//  F5 one rectangle carries a second contrasting hue: every coat stays within +-range.h of its family base hue, and
//     neighbouring identities span all six tonal families.
//  F6 one content byte does not change the organic boundary, or the boundary collapses to a sharp rectangle or leaves
//     the 0..320 x 0..200 viewBox.
//  F7 duplicate SVG <defs> ids across two citations on one page.
//  F8 text padding no longer clears the feathered organic edge at the narrowest 15rem x 10.5rem field.
//
// Single-source geometry: the SVG boundary is `generateRothkoFieldPath` (closed Catmull-Rom cubic Béziers whose visible
// edge macro-undulation, trapezoidal corner cant and hand-rounded corner radii come from SHA-256 of content + identity),
// painted in aspect-matched viewBoxes (640x220 preview, 720x900 expanded) with `preserveAspectRatio="none"` and crisp
// bristle-drag turbulence/displacement/blur filters. Every rectangle is one OKLCH tone: undercoat, body, halo and band
// coats stay inside one family's narrow hue envelope.

export type Oklch = { l: number; c: number; h: number };
export type Rgb01 = { r: number; g: number; b: number };
export type Rgb255 = [number, number, number];

export type ColorResult = {
  oklch: Oklch;
  oklab: { l: number; a: number; b: number };
  linearRgb: Rgb01;
  rgb01: Rgb01;
  rgb: [number, number, number];
  rgb255: Rgb255;
  hex: string;
  css: string;
  inGamut: boolean;
  chromaClamped: boolean;
};

export type GamutSpec = {
  name?: string;
  label?: string;
  base: Oklch;
  range: { l: number; c: number; h: number };
  mode?: string;
  accentHueOffset?: number;
  substrate?: string;
  inkLight?: string;
  inkDark?: string;
};

export type Gamut = {
  digest: string;
  mode: string;
  substrate: string;
  base: Oklch;
  range: { l: number; c: number; h: number };
  accentHueOffset: number;
  ink: ReturnType<typeof pickReadableInk>;
  undercoat: ColorResult;
  body: ColorResult;
  halo: ColorResult;
  band: ColorResult;
  coats: ColorResult[];
  contrast: {
    bodyInk: number;
    bodyInkAA: boolean;
    bodyInkAAA: boolean;
    bodyHalo: number;
    bodyUndercoat: number;
  };
};

export type FieldPaint = {
  path: string;
  tallPath: string;
  underPath: string;
  tallUnderPath: string;
  filterId: string;
  haloFilterId: string;
  washId: string;
  bloomId: string;
  seed: number;
  dispScale: number;
  blur: number;
  haloBlur: number;
  undercoat: string;
  body: string;
  halo: string;
  band: string;
  washCx: string;
  washCy: string;
  bloomCx: string;
  bloomCy: string;
};

export type FieldTheme = {
  id?: string;
  paper?: string;
  paper2?: string;
  accent2?: string;
  accent?: string;
  fieldElevated?: string;
  fieldMode?: string;
  fg?: string;
  scheme?: string;
};

/** Theme id -> gamut preset, matching frontend/src/lib/surface/field-surface.js. */
export const ROTHKO_FIELD_THEMES: Record<string, string> = Object.freeze({
  rothko: 'rothko-triad-cinnabar',
  'rothko-daylight': 'rothko-daylight-ochre',
});

export const IVORY = '#F4ECE2';
export const SAND = '#D6BEA6';

export const FIELD_MIN_CONTRAST = 4.5;
export const FIELD_MAX_GRAIN_SHIFT = 0.15;

// ---- Pure SHA-256 (ported from frontend/src/lib/surface/digest.js; no node: imports, no WebCrypto)

const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

const H0 = new Uint32Array([
  0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
]);

const TAU = Math.PI * 2;
const DEG = Math.PI / 180;

/** Coerce a string or bytes-like into a Uint8Array view. */
export function toBytes(input: string | Uint8Array | ArrayBuffer | ArrayBufferView | null | undefined): Uint8Array {
  if (typeof input === 'string') return new TextEncoder().encode(input);
  if (input instanceof Uint8Array) return input;
  if (input instanceof ArrayBuffer) return new Uint8Array(input);
  if (ArrayBuffer.isView(input)) return new Uint8Array(input.buffer, input.byteOffset, input.byteLength);
  if (input === null || input === undefined) return new Uint8Array(0);
  return new TextEncoder().encode(String(input));
}

/** Pure synchronous SHA-256 returning a fresh 32-byte Uint8Array. */
export function sha256Bytes(input: string | Uint8Array | ArrayBuffer | ArrayBufferView | null | undefined): Uint8Array {
  const data = toBytes(input);
  const bitLength = data.length * 8;
  const total = ((data.length + 9 + 63) >> 6) << 6;
  const padded = new Uint8Array(total);
  padded.set(data);
  padded[data.length] = 0x80;
  const hi = Math.floor(bitLength / 4294967296);
  const lo = bitLength >>> 0;
  padded[total - 8] = (hi >>> 24) & 0xff;
  padded[total - 7] = (hi >>> 16) & 0xff;
  padded[total - 6] = (hi >>> 8) & 0xff;
  padded[total - 5] = hi & 0xff;
  padded[total - 4] = (lo >>> 24) & 0xff;
  padded[total - 3] = (lo >>> 16) & 0xff;
  padded[total - 2] = (lo >>> 8) & 0xff;
  padded[total - 1] = lo & 0xff;

  const w = new Uint32Array(64);
  const h = new Uint32Array(H0);

  for (let offset = 0; offset < total; offset += 64) {
    for (let i = 0; i < 16; i += 1) {
      const o = offset + i * 4;
      w[i] = ((padded[o] << 24) | (padded[o + 1] << 16) | (padded[o + 2] << 8) | padded[o + 3]) >>> 0;
    }
    for (let i = 16; i < 64; i += 1) {
      const x = w[i - 15];
      const y = w[i - 2];
      const s0 = ((x >>> 7) | (x << 25)) ^ ((x >>> 18) | (x << 14)) ^ (x >>> 3);
      const s1 = ((y >>> 17) | (y << 15)) ^ ((y >>> 19) | (y << 13)) ^ (y >>> 10);
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }

    let a = h[0], b = h[1], c = h[2], d = h[3], e = h[4], f = h[5], g = h[6], hh = h[7];
    for (let i = 0; i < 64; i += 1) {
      const S1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
      const ch = (e & f) ^ (~e & g);
      const temp1 = (hh + S1 + ch + K[i] + w[i]) >>> 0;
      const S0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) >>> 0;
      hh = g;
      g = f;
      f = e;
      e = (d + temp1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (temp1 + temp2) >>> 0;
    }
    h[0] = (h[0] + a) >>> 0;
    h[1] = (h[1] + b) >>> 0;
    h[2] = (h[2] + c) >>> 0;
    h[3] = (h[3] + d) >>> 0;
    h[4] = (h[4] + e) >>> 0;
    h[5] = (h[5] + f) >>> 0;
    h[6] = (h[6] + g) >>> 0;
    h[7] = (h[7] + hh) >>> 0;
  }

  const out = new Uint8Array(32);
  for (let i = 0; i < 8; i += 1) {
    out[i * 4] = (h[i] >>> 24) & 0xff;
    out[i * 4 + 1] = (h[i] >>> 16) & 0xff;
    out[i * 4 + 2] = (h[i] >>> 8) & 0xff;
    out[i * 4 + 3] = h[i] & 0xff;
  }
  return out;
}

export function bytesToHex(bytes: Uint8Array): string {
  let hex = '';
  for (let i = 0; i < bytes.length; i += 1) hex += bytes[i].toString(16).padStart(2, '0');
  return hex;
}

/** Pure synchronous SHA-256 hex digest (64 lowercase hex characters). */
export function sha256Hex(input: string | Uint8Array | ArrayBuffer | ArrayBufferView | null | undefined): string {
  return bytesToHex(sha256Bytes(input));
}

export function clamp(value: number, min: number, max: number): number {
  return value < min ? min : value > max ? max : value;
}

/** Mulberry32 PRNG: deterministic, tiny, [0, 1). */
export function createPrng(seed: number): () => number {
  let state = seed >>> 0;
  return function next(): number {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** Read a big-endian uint32 from digest bytes at a byte offset (wraps). */
export function digestWord(bytes: Uint8Array, offset = 0): number {
  const n = bytes.length;
  if (!n) return 0;
  const at = (i: number): number => bytes[(((offset + i) % n) + n) % n];
  return ((at(0) << 24) | (at(1) << 16) | (at(2) << 8) | at(3)) >>> 0;
}

export const FIELD_SHAPES = Object.freeze(['rect', 'pill', 'seal']);

export const ROTHKO_FIELD_DEFAULTS = Object.freeze({
  width: 320,
  height: 200,
  irregularity: 0.5,
  coats: 3,
  shape: 'rect',
});

/**
 * Deterministic Rothko field parameters from content bytes (and optional identity bytes).
 * Exact port of frontend/src/lib/surface/digest.js `rothkoFieldParams`.
 */
export function rothkoFieldParams(contentBytes: string | Uint8Array | ArrayBuffer | ArrayBufferView | null | undefined, options: {
  width?: number;
  height?: number;
  irregularity?: number;
  coats?: number;
  shape?: string;
  featherPx?: number;
  identityBytes?: string | Uint8Array | ArrayBuffer | ArrayBufferView | null;
} = {}) {
  const width = Number.isFinite(options.width) && (options.width as number) > 0 ? (options.width as number) : ROTHKO_FIELD_DEFAULTS.width;
  const height = Number.isFinite(options.height) && (options.height as number) > 0 ? (options.height as number) : ROTHKO_FIELD_DEFAULTS.height;
  const minDim = Math.min(width, height);
  const aspect = width / height;
  const irregularity = clamp(
    Number.isFinite(options.irregularity) ? (options.irregularity as number) : ROTHKO_FIELD_DEFAULTS.irregularity,
    0,
    1,
  );
  const shape = typeof options.shape === 'string' && (FIELD_SHAPES as readonly string[]).includes(options.shape) ? options.shape : ROTHKO_FIELD_DEFAULTS.shape;
  const coatCount = clamp(
    Math.round(Number.isFinite(options.coats) ? (options.coats as number) : ROTHKO_FIELD_DEFAULTS.coats),
    1,
    3,
  );

  const contentHex = sha256Hex(contentBytes);
  const contentBytes32 = sha256Bytes(contentBytes);
  const identityHex = options.identityBytes !== undefined ? sha256Hex(options.identityBytes) : null;
  const identityBytes32 = identityHex ? sha256Bytes(options.identityBytes) : null;

  // Identity (when present) establishes macro temperament; content digest perturbs it.
  const seed = (digestWord(contentBytes32, 0) ^ (identityBytes32 ? digestWord(identityBytes32, 0) : 0)) >>> 0;
  const rng = createPrng(seed);

  const defaultFeather = clamp(minDim * 0.045, 1.0, 10);
  const featherPx = clamp(
    Number.isFinite(options.featherPx) ? (options.featherPx as number) : defaultFeather,
    0.5,
    Math.max(0.5, minDim * 0.18),
  );

  // Painterly macro-undulation: every edge carries a content-addressed wave, and each field
  // picks the best of 12 deterministic harmonic sets so no content cancels onto a flat edge.
  const ampMax = Math.min(minDim * (0.008 + 0.036 * irregularity), 8);
  const fyAspect = aspect >= 1
    ? clamp(1 / Math.sqrt(aspect), 0.55, 1)
    : clamp(Math.sqrt(aspect), 0.55, 1);
  const makeHarmonics = () => {
    const rawWeights = [0, 0, 0, 0].map(() => 0.6 + rng() * 0.9);
    const weightSum = rawWeights.reduce((s, v) => s + v, 0) || 1;
    return rawWeights.map((w) => {
      const fx = 0.55 + rng() * 0.65;
      const fy = clamp((0.55 + rng() * 0.65) * fyAspect, 0.36, 1.25);
      return { amp: (ampMax * w) / weightSum, fx, fy, phase: rng() * TAU };
    });
  };
  const edgeMinPp = (hs: { amp: number; fx: number; fy: number; phase: number }[]): number => {
    const n = 32;
    const c = 0.94;
    let worst = Infinity;
    for (let side = 0; side < 4; side += 1) {
      let mn = Infinity;
      let mx = -Infinity;
      for (let i = 0; i <= n; i += 1) {
        const t = -0.85 + (1.7 * i) / n;
        const u = side < 2 ? t : (side === 2 ? -c : c);
        const v = side < 2 ? (side === 0 ? -c : c) : t;
        let d = 0;
        for (let k = 0; k < hs.length; k += 1) {
          const h = hs[k];
          d += h.amp * Math.sin(TAU * (h.fx * u + h.fy * v) + h.phase);
        }
        if (d < mn) mn = d;
        if (d > mx) mx = d;
      }
      if (mx - mn < worst) worst = mx - mn;
    }
    return worst;
  };
  let harmonics = makeHarmonics();
  let bestEdgePp = edgeMinPp(harmonics);
  for (let attempt = 1; attempt < 12; attempt += 1) {
    const candidate = makeHarmonics();
    const score = edgeMinPp(candidate);
    if (score > bestEdgePp) {
      bestEdgePp = score;
      harmonics = candidate;
    }
  }

  // Asymmetric edge breath: top/bottom horizons breathe slightly softer where stacked fields
  // meet; left/right stops sit tighter with brisker dry-brush pull.
  const bleedScale = 0.26 * (0.35 + 0.65 * irregularity);
  const bleed = {
    left: (-0.12 + rng() * 0.28) * bleedScale,
    right: (-0.12 + rng() * 0.28) * bleedScale,
    top: (0.06 + rng() * 0.42) * bleedScale,
    bottom: (0.06 + rng() * 0.42) * bleedScale,
  };

  // Content-addressed trapezoidal corner cant: each corner is pulled inward in X and Y by a
  // distinct amount, so one field leans wider at the top and another narrows at a shoulder.
  const cantMax = Math.min(minDim * (0.01 + 0.025 * irregularity), 8);
  const rawCant = [0, 1, 2, 3].map(() => ({ dx: rng(), dy: rng() }));
  const spread = (vals: number[]): number[] => {
    const mn = Math.min(...vals);
    const mx = Math.max(...vals);
    const span = mx - mn;
    return vals.map((v, i) => (span > 1e-9 ? cantMax * ((v - mn) / span) : cantMax * (i / 3)));
  };
  const cantX = spread(rawCant.map((c) => c.dx));
  const cantY = spread(rawCant.map((c) => c.dy));
  const cornerOffsets = rawCant.map((_, i) => ({ dx: cantX[i], dy: cantY[i] }));

  // Squared Rothko corners with distinctly different hand-rounded radii (never circular
  // border-radius or ovals): the four drawn values always span a visible radius range.
  const lift = {
    tl: rng(),
    tr: rng(),
    br: rng(),
    bl: rng(),
  };
  let cornerRadiiNorm: number[];
  if (shape === 'pill') {
    cornerRadiiNorm = [0.92, 0.92, 0.92, 0.92];
  } else if (shape === 'seal') {
    cornerRadiiNorm = [0.5, 0.5, 0.5, 0.5];
  } else {
    const baseCorner = 0.04 + rng() * 0.02;
    const lvals = [lift.tl, lift.tr, lift.br, lift.bl];
    const lmin = Math.min(...lvals);
    const lmax = Math.max(...lvals);
    const lspan = lmax - lmin;
    cornerRadiiNorm = lvals.map((l, i) => {
      const t = lspan > 1e-9 ? (l - lmin) / lspan : i / 3;
      return clamp(baseCorner * (0.55 + 0.9 * t), 0.02, 0.08);
    });
  }

  const coatOffsets = [0, 1, 2].map((i) => {
    const maxShift = 0.055 + 0.025 * irregularity;
    return {
      dx: (rng() * 2 - 1) * maxShift,
      dy: (rng() * 2 - 1) * maxShift * clamp(aspect >= 1 ? 1 : aspect, 0.4, 1),
      twist: (rng() * 2 - 1) * 0.35,
      seed: rng(),
      coat: i,
    };
  });

  const band = {
    center: 0.34 + rng() * 0.32,
    height: 0.13 + rng() * 0.14,
    tilt: (rng() * 2 - 1) * 0.08,
    strength: 0.35 + rng() * 0.35,
    seed: rng(),
  };

  const maxBleedAbs = Math.max(
    Math.abs(bleed.left),
    Math.abs(bleed.right),
    Math.abs(bleed.top),
    Math.abs(bleed.bottom),
  );
  const featherMaxPx = featherPx * (1 + 0.7 * maxBleedAbs);
  // Crisp painterly edge: bristle drag displacement plus a modest Gaussian blur, with the
  // opaque inner margin sized so paths, displaced edges and the undercoat halo never clip.
  const filterScale = clamp(minDim / 220, 0.35, 1);
  const blur = (1.0 + 0.4 * irregularity) * filterScale;
  const haloBlur = (1.5 + 0.5 * irregularity) * filterScale;
  const dispScale = (1.8 + 1.2 * irregularity) * filterScale;
  const fBody = dispScale / 2 + 3 * blur;
  const fHalo = dispScale / 2 + 3 * haloBlur;
  const underGrow = 2.6 * filterScale;
  const edgeMargin = Math.max(fBody, underGrow + fHalo) + 0.6 * filterScale;
  const insetPx = Math.min(ampMax + edgeMargin, Math.max(0, minDim * 0.42));
  const innerHalfW = Math.max(0.5, width / 2 - insetPx);
  const innerHalfH = Math.max(0.5, height / 2 - insetPx);
  const cornerRadiiPx = cornerRadiiNorm.map((v) => clamp(v, 0, 0.95) * Math.min(innerHalfW, innerHalfH));

  return {
    digest: contentHex,
    identityDigest: identityHex,
    seed,
    width,
    height,
    aspect,
    minDim,
    shape,
    coatCount,
    irregularity,
    featherPx,
    featherMaxPx,
    ampMax,
    harmonics,
    bleed,
    maxBleedAbs,
    lift,
    cornerRadiiNorm,
    cornerRadiiPx,
    cornerOffsets,
    insetPx,
    innerHalfW,
    innerHalfH,
    coatOffsets,
    band,
  };
}

// ---- OKLCH / OKLab / sRGB color math (ported from frontend/src/lib/surface/color.js)

export function clamp01(value: number): number {
  return value < 0 ? 0 : value > 1 ? 1 : value;
}

export function srgbToLinearChannel(c: number): number {
  const v = clamp01(c);
  return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
}

export function linearToSrgbChannel(c: number): number {
  const v = clamp01(c);
  return v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055;
}

export function srgbToLinearRgb(rgb: { r: number; g: number; b: number } | [number, number, number]): Rgb01 {
  const r = Array.isArray(rgb) ? rgb[0] : rgb.r;
  const g = Array.isArray(rgb) ? rgb[1] : rgb.g;
  const b = Array.isArray(rgb) ? rgb[2] : rgb.b;
  return { r: srgbToLinearChannel(r), g: srgbToLinearChannel(g), b: srgbToLinearChannel(b) };
}

export function linearRgbToSrgb(lin: Rgb01 | [number, number, number]): Rgb01 {
  const r = Array.isArray(lin) ? lin[0] : lin.r;
  const g = Array.isArray(lin) ? lin[1] : lin.g;
  const b = Array.isArray(lin) ? lin[2] : lin.b;
  return { r: linearToSrgbChannel(r), g: linearToSrgbChannel(g), b: linearToSrgbChannel(b) };
}

export function linearRgbToOklab(lin: { r: number; g: number; b: number } | [number, number, number]): { l: number; a: number; b: number } {
  const r = Array.isArray(lin) ? lin[0] : lin.r;
  const g = Array.isArray(lin) ? lin[1] : lin.g;
  const b = Array.isArray(lin) ? lin[2] : lin.b;
  const l = 0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b;
  const m = 0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b;
  const s = 0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b;
  const l_ = Math.cbrt(l);
  const m_ = Math.cbrt(m);
  const s_ = Math.cbrt(s);
  return {
    l: 0.2104542553 * l_ + 0.793617785 * m_ - 0.0040720468 * s_,
    a: 1.9779984951 * l_ - 2.428592205 * m_ + 0.4505937099 * s_,
    b: 0.0259040371 * l_ + 0.7827717662 * m_ - 0.808675766 * s_,
  };
}

export function oklabToLinearRgb(lab: { l: number; a: number; b: number }): Rgb01 {
  const L = lab.l;
  const a = lab.a;
  const b = lab.b;
  const l_ = L + 0.3963377774 * a + 0.2158037573 * b;
  const m_ = L - 0.1055613458 * a - 0.0638541728 * b;
  const s_ = L - 0.0894841775 * a - 1.291485548 * b;
  const l = l_ * l_ * l_;
  const m = m_ * m_ * m_;
  const s = s_ * s_ * s_;
  return {
    r: 4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    g: -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    b: -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  };
}

export function oklchToOklab(oklch: Oklch): { l: number; a: number; b: number } {
  const h = (oklch.h || 0) * DEG;
  const c = Math.max(0, oklch.c || 0);
  return { l: oklch.l, a: c * Math.cos(h), b: c * Math.sin(h) };
}

export function oklabToOklch(lab: { l: number; a: number; b: number }): Oklch {
  const c = Math.hypot(lab.a, lab.b);
  let h = (Math.atan2(lab.b, lab.a) / DEG) % 360;
  if (h < 0) h += 360;
  return { l: lab.l, c, h };
}

export function isInSrgbGamut(lin: Rgb01, eps = 1e-4): boolean {
  return (
    lin.r >= -eps && lin.r <= 1 + eps &&
    lin.g >= -eps && lin.g <= 1 + eps &&
    lin.b >= -eps && lin.b <= 1 + eps
  );
}

export function rgb01ToHex(rgb: { r: number; g: number; b: number } | [number, number, number]): string {
  const to = (v: number): string => Math.round(clamp01(v) * 255).toString(16).padStart(2, '0');
  const r = Array.isArray(rgb) ? rgb[0] : rgb.r;
  const g = Array.isArray(rgb) ? rgb[1] : rgb.g;
  const b = Array.isArray(rgb) ? rgb[2] : rgb.b;
  return `#${to(r)}${to(g)}${to(b)}`;
}

export function hexToRgb01(hex: string): Rgb01 {
  const s = String(hex).trim().replace(/^#/, '');
  const full = s.length === 3 ? s.split('').map((ch) => ch + ch).join('') : s;
  if (!/^[0-9a-fA-F]{6}$/.test(full)) throw new Error(`invalid hex color: ${hex}`);
  return {
    r: parseInt(full.slice(0, 2), 16) / 255,
    g: parseInt(full.slice(2, 4), 16) / 255,
    b: parseInt(full.slice(4, 6), 16) / 255,
  };
}

export function gamutMapOklch(oklch: Oklch, options: { tolerance?: number; iterations?: number } = {}): ColorResult {
  const tolerance = options.tolerance ?? 1e-4;
  const iterations = options.iterations ?? 26;
  const l = clamp(Number.isFinite(oklch.l) ? oklch.l : 0.5, 0, 1);
  const cInput = Math.max(0, Number.isFinite(oklch.c) ? oklch.c : 0);
  let h = Number.isFinite(oklch.h) ? oklch.h % 360 : 0;
  if (h < 0) h += 360;

  const evalLinear = (c: number): Rgb01 => oklabToLinearRgb(oklchToOklab({ l, c, h }));
  let lin = evalLinear(cInput);
  let clamped = false;

  if (!isInSrgbGamut(lin, tolerance)) {
    clamped = true;
    let lo = 0;
    let hi = cInput;
    for (let i = 0; i < iterations; i += 1) {
      const mid = (lo + hi) / 2;
      if (isInSrgbGamut(evalLinear(mid), tolerance)) lo = mid;
      else hi = mid;
    }
    lin = evalLinear(lo);
    const mappedC = lo;
    return buildColorResult({ l, c: mappedC, h }, lin, cInput - mappedC > tolerance);
  }

  return buildColorResult({ l, c: cInput, h }, lin, clamped);
}

function buildColorResult(oklch: Oklch, lin: Rgb01, clamped: boolean): ColorResult {
  const linR = clamp01(lin.r);
  const linG = clamp01(lin.g);
  const linB = clamp01(lin.b);
  const rgb01 = linearRgbToSrgb({ r: linR, g: linG, b: linB });
  const hex = rgb01ToHex(rgb01);
  const rgb255: Rgb255 = [
    Math.round(rgb01.r * 255),
    Math.round(rgb01.g * 255),
    Math.round(rgb01.b * 255),
  ];
  return {
    oklch: { l: oklch.l, c: oklch.c, h: oklch.h },
    oklab: oklchToOklab(oklch),
    linearRgb: { r: linR, g: linG, b: linB },
    rgb01: { r: rgb01.r, g: rgb01.g, b: rgb01.b },
    rgb: [rgb01.r, rgb01.g, rgb01.b],
    rgb255,
    hex,
    css: `rgb(${rgb255[0]} ${rgb255[1]} ${rgb255[2]})`,
    inGamut: true,
    chromaClamped: clamped,
  };
}

export function oklchToColor(oklch: Oklch, options: { tolerance?: number; iterations?: number } = {}): ColorResult {
  return gamutMapOklch(oklch, options);
}

export function oklchToSrgb(oklch: Oklch): Rgb01 {
  return gamutMapOklch(oklch).rgb01;
}

export function toRgb01(value: any): Rgb01 {
  if (typeof value === 'string') return hexToRgb01(value);
  if (Array.isArray(value)) return { r: clamp01(value[0]), g: clamp01(value[1]), b: clamp01(value[2]) };
  if (value && value.rgb01) return value.rgb01;
  if (value && typeof value === 'object') {
    return { r: clamp01(value.r), g: clamp01(value.g), b: clamp01(value.b) };
  }
  throw new TypeError('expected an rgb object, [r,g,b] array or hex string');
}

export function relativeLuminance(color: any): number {
  const rgb = toRgb01(color);
  const r = srgbToLinearChannel(rgb.r);
  const g = srgbToLinearChannel(rgb.g);
  const b = srgbToLinearChannel(rgb.b);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

export function contrastRatio(a: any, b: any): number {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  const light = Math.max(la, lb);
  const dark = Math.min(la, lb);
  return (light + 0.05) / (dark + 0.05);
}

export const DEFAULT_INK_LIGHT = '#F7F1E6';
export const DEFAULT_INK_DARK = '#1A1210';

export function pickReadableInk(background: any, options: { light?: string; dark?: string } = {}) {
  const lightHex = options.light ?? DEFAULT_INK_LIGHT;
  const darkHex = options.dark ?? DEFAULT_INK_DARK;
  const lightRgb = typeof lightHex === 'string' ? hexToRgb01(lightHex) : toRgb01(lightHex);
  const darkRgb = typeof darkHex === 'string' ? hexToRgb01(darkHex) : toRgb01(darkHex);
  const lightContrast = contrastRatio(background, lightRgb);
  const darkContrast = contrastRatio(background, darkRgb);
  const chooseLight = lightContrast >= darkContrast;
  const chosen = chooseLight ? lightRgb : darkRgb;
  const chosenHex = chooseLight
    ? (typeof lightHex === 'string' ? lightHex.toLowerCase() : rgb01ToHex(lightRgb))
    : (typeof darkHex === 'string' ? darkHex.toLowerCase() : rgb01ToHex(darkRgb));
  return {
    hex: chosenHex,
    rgb: [chosen.r, chosen.g, chosen.b] as [number, number, number],
    rgb01: chosen,
    contrast: chooseLight ? lightContrast : darkContrast,
    meetsAA: (chooseLight ? lightContrast : darkContrast) >= 4.5,
    meetsAAA: (chooseLight ? lightContrast : darkContrast) >= 7,
    light: { hex: String(lightHex).toLowerCase(), contrast: lightContrast },
    dark: { hex: String(darkHex).toLowerCase(), contrast: darkContrast },
  };
}

export const GAMUT_MODES = Object.freeze(['monochrome', 'tonal', 'duotone', 'polychrome']);

export const DEFAULT_GAMUT: GamutSpec = Object.freeze({
  base: { l: 0.43, c: 0.125, h: 34 },
  range: { l: 0.16, c: 0.055, h: 14 },
  mode: 'tonal',
  accentHueOffset: 142,
  substrate: 'linen',
});

export function fieldIdentity(identity: string = ''): string {
  const s = String(identity ?? '').trim();
  if (!s.startsWith('texture:')) return s;
  const rest = s.slice('texture:'.length);
  const at = rest.indexOf('@');
  return at < 0 ? rest : rest.slice(0, at);
}

export const ROTHKO_GAMUT_PRESETS: Record<string, GamutSpec> = Object.freeze({
  'rothko-triad-cinnabar': {
    label: 'Rothko Triad Cinnabar',
    base: { l: 0.4, c: 0.15, h: 27 },
    range: { l: 0.16, c: 0.06, h: 12 },
    mode: 'tonal',
    accentHueOffset: 165,
    substrate: 'linen',
  },
  'rothko-daylight-ochre': {
    label: 'Rothko Daylight Ochre',
    base: { l: 0.82, c: 0.1, h: 82 },
    range: { l: 0.13, c: 0.05, h: 16 },
    mode: 'tonal',
    accentHueOffset: 150,
    substrate: 'rag_paper',
  },
  'gzhel-cobalt': {
    label: 'Gzhel Cobalt',
    base: { l: 0.52, c: 0.17, h: 262 },
    range: { l: 0.2, c: 0.06, h: 18 },
    mode: 'tonal',
    accentHueOffset: 180,
    substrate: 'porcelain',
  },
  duotone: {
    label: 'Duotone',
    base: { l: 0.48, c: 0.13, h: 30 },
    range: { l: 0.18, c: 0.05, h: 10 },
    mode: 'duotone',
    accentHueOffset: 150,
    substrate: 'linen',
  },
  polychrome: {
    label: 'Polychrome',
    base: { l: 0.5, c: 0.125, h: 40 },
    range: { l: 0.2, c: 0.055, h: 24 },
    mode: 'polychrome',
    accentHueOffset: 125,
    substrate: 'rag_paper',
  },
});

export const ROTHKO_NEIGHBOR_FAMILIES: Record<string, readonly GamutSpec[]> = Object.freeze({
  'rothko-triad-cinnabar': Object.freeze([
    Object.freeze({ name: 'Vermilion', base: Object.freeze({ l: 0.4, c: 0.15, h: 27 }), range: Object.freeze({ l: 0.16, c: 0.06, h: 12 }), mode: 'tonal', accentHueOffset: 165, substrate: 'linen' }),
    Object.freeze({ name: 'Venetian', base: Object.freeze({ l: 0.36, c: 0.14, h: 16 }), range: Object.freeze({ l: 0.15, c: 0.055, h: 10 }), mode: 'tonal', accentHueOffset: 165, substrate: 'linen' }),
    Object.freeze({ name: 'Maroon', base: Object.freeze({ l: 0.31, c: 0.12, h: 5 }), range: Object.freeze({ l: 0.13, c: 0.045, h: 8 }), mode: 'tonal', accentHueOffset: 165, substrate: 'linen' }),
    Object.freeze({ name: 'Umber', base: Object.freeze({ l: 0.36, c: 0.105, h: 40 }), range: Object.freeze({ l: 0.14, c: 0.045, h: 10 }), mode: 'tonal', accentHueOffset: 165, substrate: 'linen' }),
    Object.freeze({ name: 'Ochre', base: Object.freeze({ l: 0.4, c: 0.115, h: 68 }), range: Object.freeze({ l: 0.14, c: 0.05, h: 11 }), mode: 'tonal', accentHueOffset: 165, substrate: 'linen' }),
    Object.freeze({ name: 'Cerulean', base: Object.freeze({ l: 0.37, c: 0.095, h: 232 }), range: Object.freeze({ l: 0.14, c: 0.045, h: 11 }), mode: 'tonal', accentHueOffset: 165, substrate: 'linen' }),
  ]),
  'rothko-daylight-ochre': Object.freeze([
    Object.freeze({ name: 'Ochre', base: Object.freeze({ l: 0.82, c: 0.1, h: 82 }), range: Object.freeze({ l: 0.13, c: 0.05, h: 12 }), mode: 'tonal', accentHueOffset: 150, substrate: 'rag_paper' }),
    Object.freeze({ name: 'Sand', base: Object.freeze({ l: 0.84, c: 0.075, h: 72 }), range: Object.freeze({ l: 0.12, c: 0.04, h: 9 }), mode: 'tonal', accentHueOffset: 150, substrate: 'rag_paper' }),
    Object.freeze({ name: 'Clay', base: Object.freeze({ l: 0.8, c: 0.095, h: 52 }), range: Object.freeze({ l: 0.13, c: 0.045, h: 10 }), mode: 'tonal', accentHueOffset: 150, substrate: 'rag_paper' }),
    Object.freeze({ name: 'Saffron', base: Object.freeze({ l: 0.83, c: 0.11, h: 93 }), range: Object.freeze({ l: 0.12, c: 0.045, h: 10 }), mode: 'tonal', accentHueOffset: 150, substrate: 'rag_paper' }),
    Object.freeze({ name: 'Olive', base: Object.freeze({ l: 0.81, c: 0.07, h: 118 }), range: Object.freeze({ l: 0.12, c: 0.035, h: 9 }), mode: 'tonal', accentHueOffset: 150, substrate: 'rag_paper' }),
    Object.freeze({ name: 'Porcelain', base: Object.freeze({ l: 0.83, c: 0.065, h: 225 }), range: Object.freeze({ l: 0.12, c: 0.035, h: 10 }), mode: 'tonal', accentHueOffset: 150, substrate: 'rag_paper' }),
  ]),
});

export function selectIdentityGamut(identity: string = '', presetName = 'rothko-triad-cinnabar'): GamutSpec {
  const families = ROTHKO_NEIGHBOR_FAMILIES[presetName];
  if (families && families.length) {
    const bytes = sha256Bytes(fieldIdentity(identity));
    return families[digestWord(bytes, 0) % families.length];
  }
  return ROTHKO_GAMUT_PRESETS[presetName] || ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar'];
}

function normalizeDigestBytes(digest: any): Uint8Array {
  if (typeof digest === 'string' && /^[0-9a-fA-F]{64}$/.test(digest)) {
    const bytes = new Uint8Array(32);
    for (let i = 0; i < 32; i += 1) bytes[i] = parseInt(digest.slice(i * 2, i * 2 + 2), 16);
    return bytes;
  }
  if (digest instanceof Uint8Array && digest.length >= 32) return digest.slice(0, 32);
  return sha256Bytes(digest === undefined ? '' : digest);
}

export function normalizeGamutSpec(gamutSpec: any = {}): GamutSpec & { accentHueOffset: number; substrate: string; mode: string } {
  const baseIn = gamutSpec.base || DEFAULT_GAMUT.base;
  const rangeIn = gamutSpec.range || DEFAULT_GAMUT.range;
  const base = {
    l: clamp(Number.isFinite(baseIn.l) ? baseIn.l : DEFAULT_GAMUT.base.l, 0.02, 0.98),
    c: Math.max(0, Number.isFinite(baseIn.c) ? baseIn.c : DEFAULT_GAMUT.base.c),
    h: Number.isFinite(baseIn.h) ? ((baseIn.h % 360) + 360) % 360 : DEFAULT_GAMUT.base.h,
  };
  const range = {
    l: clamp(Number.isFinite(rangeIn.l) ? rangeIn.l : DEFAULT_GAMUT.range.l, 0, 0.45),
    c: clamp(Number.isFinite(rangeIn.c) ? rangeIn.c : DEFAULT_GAMUT.range.c, 0, 0.2),
    h: clamp(Number.isFinite(rangeIn.h) ? rangeIn.h : DEFAULT_GAMUT.range.h, 0, 180),
  };
  const mode = (GAMUT_MODES as readonly string[]).includes(gamutSpec.mode) ? gamutSpec.mode : DEFAULT_GAMUT.mode!;
  const accentHueOffset = Number.isFinite(gamutSpec.accentHueOffset)
    ? gamutSpec.accentHueOffset
    : (DEFAULT_GAMUT.accentHueOffset as number);
  const substrate = typeof gamutSpec.substrate === 'string' && gamutSpec.substrate
    ? gamutSpec.substrate
    : (DEFAULT_GAMUT.substrate as string);
  return { ...gamutSpec, base, range, mode, accentHueOffset, substrate };
}

function wrapHue(deg: number): number {
  const h = deg % 360;
  return h < 0 ? h + 360 : h;
}

function signed(rng: () => number): number {
  return rng() * 2 - 1;
}

/**
 * Sample deterministic OKLCH pigment coats within a caller-supplied gamut.
 * Exact port of frontend/src/lib/surface/color.js `sampleRothkoGamut`.
 */
export function sampleRothkoGamut(digest: any, gamutSpec: any = {}): Gamut {
  const normalized = normalizeGamutSpec(gamutSpec);
  const { base, range, mode, accentHueOffset, substrate } = normalized;
  const bytes = normalizeDigestBytes(digest);
  const digestHex = bytesToHex(bytes);
  const rng = createPrng(digestWord(bytes, 4) ^ 0x9e3779b9);

  const r = Array.from({ length: 20 }, () => rng());
  const jitterHue = (spread: number, rand: number): number => wrapHue(base.h + (rand * 2 - 1) * range.h * spread);
  const varyL = (offset: number, rand: number, scale = 1): number => clamp(base.l + range.l * (offset + (rand * 2 - 1) * scale), 0.03, 0.97);
  const varyC = (factor: number, offset = 0, rand = 0.5): number =>
    Math.max(0, base.c * factor + range.c * offset + (rand - 0.5) * range.c * 0.6);

  let undercoatOklch: Oklch;
  let bodyOklch: Oklch;
  let haloOklch: Oklch;
  let bandOklch: Oklch;

  if (mode === 'monochrome') {
    undercoatOklch = { l: varyL(-0.75, r[0], 0.2), c: varyC(0.82, -0.1, r[1]), h: base.h };
    bodyOklch = { l: varyL(0.15, r[2], 0.65), c: varyC(1.0, 0, r[3]), h: base.h };
    haloOklch = { l: varyL(0.85, r[4], 0.3), c: varyC(0.62, 0.05, r[5]), h: base.h };
    bandOklch = { l: varyL(0.35, r[6], 0.5), c: varyC(0.9, 0, r[7]), h: base.h };
  } else if (mode === 'tonal') {
    undercoatOklch = { l: varyL(-0.7, r[0], 0.25), c: varyC(0.88, -0.05, r[1]), h: wrapHue(base.h + range.h * -0.5 * (0.4 + 0.6 * r[8])) };
    bodyOklch = { l: varyL(0.12, r[2], 0.6), c: varyC(1.0, 0, r[3]), h: jitterHue(0.35, r[9]) };
    haloOklch = { l: varyL(0.82, r[4], 0.35), c: varyC(0.66, 0.05, r[5]), h: jitterHue(0.8, r[10]) };
    bandOklch = { l: varyL(0.36, r[6], 0.45), c: varyC(0.92, 0, r[7]), h: jitterHue(0.5, r[11]) };
  } else if (mode === 'duotone') {
    const secondary = wrapHue(base.h + accentHueOffset);
    undercoatOklch = { l: varyL(-0.65, r[0], 0.25), c: varyC(0.85, -0.05, r[1]), h: jitterHue(0.18, r[8]) };
    bodyOklch = { l: varyL(0.1, r[2], 0.55), c: varyC(1.0, 0, r[3]), h: jitterHue(0.28, r[9]) };
    haloOklch = {
      l: varyL(0.7, r[4], 0.4),
      c: Math.max(range.c * 0.55, base.c * (0.62 + 0.28 * r[5])),
      h: wrapHue(secondary + signed(() => r[10]) * range.h * 0.35),
    };
    bandOklch = {
      l: varyL(0.28, r[6], 0.45),
      c: Math.max(range.c * 0.6, base.c * (0.78 + 0.2 * r[7])),
      h: wrapHue(secondary + signed(() => r[11]) * range.h * 0.35),
    };
  } else {
    const secondary = wrapHue(base.h + accentHueOffset);
    const tertiary = wrapHue(base.h + accentHueOffset * 0.5);
    undercoatOklch = {
      l: varyL(-0.6, r[0], 0.3),
      c: varyC(0.9, 0, r[1]),
      h: wrapHue(base.h - accentHueOffset * 0.22 + (r[8] - 0.5) * range.h),
    };
    bodyOklch = { l: varyL(0.12, r[2], 0.6), c: varyC(1.0, 0, r[3]), h: jitterHue(0.5, r[9]) };
    haloOklch = {
      l: varyL(0.78, r[4], 0.4),
      c: Math.max(range.c * 0.6, base.c * (0.7 + 0.25 * r[5])),
      h: wrapHue(secondary + (r[10] - 0.5) * range.h * 0.6),
    };
    bandOklch = {
      l: varyL(0.3, r[6], 0.5),
      c: Math.max(range.c * 0.55, base.c * (0.75 + 0.25 * r[7])),
      h: wrapHue(tertiary + (r[11] - 0.5) * range.h * 0.6),
    };
  }

  const undercoat = oklchToColor(undercoatOklch);
  const body = oklchToColor(bodyOklch);
  const halo = oklchToColor(haloOklch);
  const band = oklchToColor(bandOklch);

  const ink = pickReadableInk(body.rgb01, {
    light: normalized.inkLight,
    dark: normalized.inkDark,
  });

  return {
    digest: digestHex,
    mode,
    substrate,
    base,
    range,
    accentHueOffset,
    ink,
    undercoat,
    body,
    halo,
    band,
    coats: [undercoat, body, halo, band],
    contrast: {
      bodyInk: ink.contrast,
      bodyInkAA: ink.contrast >= 4.5,
      bodyInkAAA: ink.contrast >= 7,
      bodyHalo: contrastRatio(body.rgb01, halo.rgb01),
      bodyUndercoat: contrastRatio(body.rgb01, undercoat.rgb01),
    },
  };
}

// ---- Contrast gates and ink fitting (ported from frontend/src/lib/surface/field-surface.js)

function scaleRgb01(rgb: Rgb01, factor: number): Rgb01 {
  return {
    r: Math.min(1, Math.max(0, rgb.r * factor)),
    g: Math.min(1, Math.max(0, rgb.g * factor)),
    b: Math.min(1, Math.max(0, rgb.b * factor)),
  };
}

export function worstInkContrast(gamut: Gamut, ink: any, maxGrainShift = FIELD_MAX_GRAIN_SHIFT): number {
  let worst = Infinity;
  const lo = 1 - maxGrainShift;
  const hi = 1 + maxGrainShift;
  for (const coat of gamut.coats) {
    worst = Math.min(
      worst,
      contrastRatio(coat.rgb01, ink),
      contrastRatio(scaleRgb01(coat.rgb01, lo), ink),
      contrastRatio(scaleRgb01(coat.rgb01, hi), ink),
    );
  }
  return worst;
}

export function worstCoatContrast(gamut: Gamut, inks: any[], maxGrainShift = FIELD_MAX_GRAIN_SHIFT): number {
  let worst = Infinity;
  for (const ink of inks) worst = Math.min(worst, worstInkContrast(gamut, ink, maxGrainShift));
  return worst;
}

export function fitGamutToInks(
  contentDigest: any,
  presetOrSpec: string | GamutSpec,
  inks: any[],
  minRatio: number | number[] = FIELD_MIN_CONTRAST,
) {
  const preset = typeof presetOrSpec === 'string'
    ? (ROTHKO_GAMUT_PRESETS[presetOrSpec] || ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar'])
    : (presetOrSpec || ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar']);
  let spec: GamutSpec = { ...preset, base: { ...preset.base }, range: { ...preset.range } };
  let gamut = sampleRothkoGamut(contentDigest, spec);
  if (!inks.length) return { gamut, spec, steps: 0, worst: Infinity, passed: true };
  const gates = inks.map((ink, i) => ({
    ink,
    min: Array.isArray(minRatio)
      ? (Number.isFinite(minRatio[i]) ? minRatio[i] : FIELD_MIN_CONTRAST)
      : (Number.isFinite(minRatio) ? (minRatio as number) : FIELD_MIN_CONTRAST),
  }));
  const inkRgb = inks.map(toRgb01);
  const meanInkL = inkRgb.reduce((s, c) => s + (0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b), 0) / inkRgb.length;
  const direction = meanInkL > 0.5 ? -1 : 1;
  const clears = (g: Gamut): boolean => gates.every((gate) => worstInkContrast(g, gate.ink) >= gate.min);
  let steps = 0;
  let worst = worstCoatContrast(gamut, inks);
  while (!clears(gamut) && steps < 64) {
    steps += 1;
    spec = {
      ...spec,
      base: { ...spec.base, l: Math.min(0.99, Math.max(0.01, spec.base.l + direction * 0.015)) },
      range: { ...spec.range, l: spec.range.l * 0.92, c: spec.range.c * 0.96 },
    };
    gamut = sampleRothkoGamut(contentDigest, spec);
    worst = worstCoatContrast(gamut, inks);
  }
  if (gamut.body.oklch.l >= 0.62) {
    // Light/daylight fields: the edge veil is a warm, luminous tint close in lightness to
    // the body coat, never a murky grey drop shadow peeking under the paint.
    const body = gamut.body;
    const undercoat = oklchToColor({
      l: Math.min(0.96, Math.max(0.03, body.oklch.l + 0.02)),
      c: Math.min(0.22, Math.max(0, body.oklch.c * 1.08 + 0.01)),
      h: body.oklch.h,
    });
    const coats = [undercoat, body, gamut.halo, gamut.band];
    const next: Gamut = {
      ...gamut,
      undercoat,
      coats,
      contrast: {
        ...gamut.contrast,
        bodyUndercoat: contrastRatio(body.rgb01, undercoat.rgb01),
      },
    };
    if (clears(next)) {
      gamut = next;
      worst = worstCoatContrast(gamut, inks);
    }
  }
  return { gamut, spec, steps, worst, passed: clears(gamut) };
}

// ---- Content-addressed organic field geometry (ported from frontend/src/lib/surface/geometry.js)

export const FEATHER_FILTER_PREFIX = 'rothko-feather-';

/** Compute the canonical derived geometry for a raw or prepared field spec. */
export function resolveFieldGeometry(spec: any = {}) {
  if (
    spec &&
    Number.isFinite(spec.innerHalfW) &&
    Number.isFinite(spec.innerHalfH) &&
    Array.isArray(spec.cornerRadiiPx) &&
    Array.isArray(spec.harmonics)
  ) {
    return spec;
  }
  const width = Number.isFinite(spec.width) && spec.width > 0 ? spec.width : 320;
  const height = Number.isFinite(spec.height) && spec.height > 0 ? spec.height : 200;
  const minDim = Math.min(width, height);
  const irregularity = clamp(Number.isFinite(spec.irregularity) ? spec.irregularity : 0.5, 0, 1);
  const featherPx = clamp(
    Number.isFinite(spec.featherPx) ? spec.featherPx : clamp(minDim * 0.045, 1.0, 10),
    0.5,
    Math.max(0.5, minDim * 0.18),
  );
  const harmonics = Array.isArray(spec.harmonics) ? spec.harmonics : [];
  const ampMax = harmonics.reduce((sum: number, h: any) => sum + Math.abs(Number(h.amp) || 0), 0);
  const bleed = spec.bleed || { left: 0, right: 0, top: 0, bottom: 0 };
  const maxBleedAbs = Math.max(
    Math.abs(bleed.left || 0),
    Math.abs(bleed.right || 0),
    Math.abs(bleed.top || 0),
    Math.abs(bleed.bottom || 0),
  );
  const featherMaxPx = featherPx * (1 + 0.7 * maxBleedAbs);
  const filterScale = clamp(minDim / 220, 0.35, 1);
  const blur = (1.0 + 0.4 * irregularity) * filterScale;
  const haloBlur = (1.5 + 0.5 * irregularity) * filterScale;
  const dispScale = (1.8 + 1.2 * irregularity) * filterScale;
  const fBody = dispScale / 2 + 3 * blur;
  const fHalo = dispScale / 2 + 3 * haloBlur;
  const underGrow = 2.6 * filterScale;
  const edgeMargin = Math.max(fBody, underGrow + fHalo) + 0.6 * filterScale;
  const insetPx = Math.min(ampMax + edgeMargin, Math.max(0, minDim * 0.42));
  const innerHalfW = Math.max(0.5, width / 2 - insetPx);
  const innerHalfH = Math.max(0.5, height / 2 - insetPx);
  const cornerRadiiNorm = Array.isArray(spec.cornerRadiiNorm) && spec.cornerRadiiNorm.length === 4
    ? spec.cornerRadiiNorm
    : [0.2, 0.2, 0.2, 0.2];
  const cornerRadiiPx = cornerRadiiNorm.map((v: number) => clamp(Number(v) || 0, 0, 0.95) * Math.min(innerHalfW, innerHalfH));
  const cornerOffsets = Array.isArray(spec.cornerOffsets) && spec.cornerOffsets.length === 4
    ? spec.cornerOffsets
    : [{ dx: 0, dy: 0 }, { dx: 0, dy: 0 }, { dx: 0, dy: 0 }, { dx: 0, dy: 0 }];
  return {
    ...spec,
    width,
    height,
    minDim,
    irregularity,
    shape: spec.shape === 'seal' || spec.shape === 'pill' ? spec.shape : 'rect',
    featherPx,
    featherMaxPx,
    ampMax,
    harmonics,
    bleed,
    maxBleedAbs,
    insetPx,
    innerHalfW,
    innerHalfH,
    cornerRadiiNorm,
    cornerRadiiPx,
    cornerOffsets,
  };
}

function harmonicDisplacement(u: number, v: number, harmonics: any[]): number {
  let disp = 0;
  for (let i = 0; i < harmonics.length; i += 1) {
    const h = harmonics[i];
    if (!h) continue;
    disp += (Number(h.amp) || 0) * Math.sin(TAU * ((Number(h.fx) || 0) * u + (Number(h.fy) || 0) * v) + (Number(h.phase) || 0));
  }
  return disp;
}

function fmtNum(n: number, precision = 2): string {
  const s = Number(n).toFixed(precision);
  return s.replace(/\.?0+$/, '') || '0';
}

/** Trace organic boundary points in pixel space (outward normals included). */
function traceBoundaryPoints(g: any, samplesPerEdge: number): { x: number; y: number }[] {
  const cx = g.width / 2;
  const cy = g.height / 2;
  const W = g.width;
  const H = g.height;
  const s = g.insetPx;
  const co = Array.isArray(g.cornerOffsets) && g.cornerOffsets.length === 4
    ? g.cornerOffsets
    : [{ dx: 0, dy: 0 }, { dx: 0, dy: 0 }, { dx: 0, dy: 0 }, { dx: 0, dy: 0 }];
  const radii = g.cornerRadiiPx;
  const raw: { x: number; y: number; nx: number; ny: number }[] = [];

  if (g.shape === 'seal') {
    const count = Math.max(16, samplesPerEdge * 4);
    for (let i = 0; i < count; i += 1) {
      const a = (i / count) * TAU - Math.PI / 2;
      const ca = Math.cos(a);
      const sa = Math.sin(a);
      const x = cx + g.innerHalfW * ca;
      const y = cy + g.innerHalfH * sa;
      let nx = ca / g.innerHalfW;
      let ny = sa / g.innerHalfH;
      const len = Math.hypot(nx, ny) || 1;
      nx /= len;
      ny /= len;
      raw.push({ x, y, nx, ny });
    }
  } else {
    const corners = [
      { x: s + (Number(co[0].dx) || 0), y: s + (Number(co[0].dy) || 0) },
      { x: W - s - (Number(co[1].dx) || 0), y: s + (Number(co[1].dy) || 0) },
      { x: W - s - (Number(co[2].dx) || 0), y: H - s - (Number(co[2].dy) || 0) },
      { x: s + (Number(co[3].dx) || 0), y: H - s - (Number(co[3].dy) || 0) },
    ];
    const arcCount = Math.max(3, Math.round(samplesPerEdge / 2));
    for (let i = 0; i < 4; i += 1) {
      const p = corners[i];
      const q = corners[(i + 1) % 4];
      const prev = corners[(i + 3) % 4];
      const dpx = q.x - p.x;
      const dpy = q.y - p.y;
      const lp = Math.hypot(dpx, dpy) || 1;
      const tx = dpx / lp;
      const ty = dpy / lp;
      const dvx = p.x - prev.x;
      const dvy = p.y - prev.y;
      const lv = Math.hypot(dvx, dvy) || 1;
      const inTx = dvx / lv;
      const inTy = dvy / lv;
      const r = radii[i];
      const pIn = { x: p.x - inTx * r, y: p.y - inTy * r };
      const pOut = { x: p.x + tx * r, y: p.y + ty * r };
      for (let k = 0; k < arcCount; k += 1) {
        const t = k / arcCount;
        const x = (1 - t) * (1 - t) * pIn.x + 2 * (1 - t) * t * p.x + t * t * pOut.x;
        const y = (1 - t) * (1 - t) * pIn.y + 2 * (1 - t) * t * p.y + t * t * pOut.y;
        const dx = 2 * (1 - t) * (p.x - pIn.x) + 2 * t * (pOut.x - p.x);
        const dy = 2 * (1 - t) * (p.y - pIn.y) + 2 * t * (pOut.y - p.y);
        const l = Math.hypot(dx, dy) || 1;
        raw.push({ x, y, nx: dy / l, ny: -dx / l });
      }
      const qIn = { x: q.x - tx * radii[(i + 1) % 4], y: q.y - ty * radii[(i + 1) % 4] };
      for (let k = 0; k < samplesPerEdge; k += 1) {
        const t = k / samplesPerEdge;
        raw.push({
          x: pOut.x + (qIn.x - pOut.x) * t,
          y: pOut.y + (qIn.y - pOut.y) * t,
          nx: ty,
          ny: -tx,
        });
      }
    }
  }

  const points: { x: number; y: number }[] = [];
  for (let i = 0; i < raw.length; i += 1) {
    const p = raw[i];
    const u = (p.x - cx) / g.innerHalfW;
    const v = (p.y - cy) / g.innerHalfH;
    const disp = harmonicDisplacement(u, v, g.harmonics);
    let x = p.x + p.nx * disp;
    let y = p.y + p.ny * disp;
    x = clamp(x, 0.25, g.width - 0.25);
    y = clamp(y, 0.25, g.height - 0.25);
    points.push({ x, y });
  }
  return points;
}

function closedCatmullRomPath(points: { x: number; y: number }[], precision = 2): string {
  const n = points.length;
  if (n < 3) return '';
  let d = `M${fmtNum(points[0].x, precision)} ${fmtNum(points[0].y, precision)}`;
  for (let i = 0; i < n; i += 1) {
    const p0 = points[(i - 1 + n) % n];
    const p1 = points[i];
    const p2 = points[(i + 1) % n];
    const p3 = points[(i + 2) % n];
    const c1x = p1.x + (p2.x - p0.x) / 6;
    const c1y = p1.y + (p2.y - p0.y) / 6;
    const c2x = p2.x - (p3.x - p1.x) / 6;
    const c2y = p2.y - (p3.y - p1.y) / 6;
    d += `C${fmtNum(c1x, precision)} ${fmtNum(c1y, precision)} ${fmtNum(c2x, precision)} ${fmtNum(c2y, precision)} ${fmtNum(p2.x, precision)} ${fmtNum(p2.y, precision)}`;
  }
  return `${d}Z`;
}

/**
 * Generate the organic closed SVG path + feather filter definition for the field.
 * Exact port of frontend/src/lib/surface/geometry.js `generateRothkoFieldPath`.
 */
export function generateRothkoFieldPath(fieldSpec: any, options: { samplesPerEdge?: number; precision?: number } = {}) {
  const g = resolveFieldGeometry(fieldSpec);
  const samplesPerEdge = Math.max(4, Math.round(options.samplesPerEdge ?? 24));
  const precision = options.precision ?? 2;
  const points = traceBoundaryPoints(g, samplesPerEdge);
  const path = closedCatmullRomPath(points, precision);
  const irr = clamp(Number.isFinite(g.irregularity) ? g.irregularity : 0.5, 0, 1);
  const filterScale = clamp(g.minDim / 220, 0.35, 1);
  const blur = Math.max(0.2, (1.0 + 0.4 * irr) * filterScale);
  const dispScale = clamp((1.8 + 1.2 * irr) * filterScale, 0.6, 4);
  const digest = typeof g.digest === 'string' && g.digest ? g.digest.slice(0, 8) : 'field';
  const seedNum = Number.isFinite(g.seed) ? (g.seed % 997) + 1 : 17;
  const filterId = `${FEATHER_FILTER_PREFIX}${digest}`;
  const filterDef =
    `<filter id="${filterId}" x="-22%" y="-22%" width="144%" height="144%" color-interpolation-filters="sRGB">` +
    `<feTurbulence type="fractalNoise" baseFrequency="0.022 0.26" numOctaves="3" seed="${seedNum}" result="bristle"/>` +
    `<feDisplacementMap in="SourceGraphic" in2="bristle" scale="${fmtNum(dispScale, 2)}" xChannelSelector="R" yChannelSelector="G" result="dragged"/>` +
    `<feGaussianBlur in="dragged" stdDeviation="${fmtNum(blur, 2)}"/></filter>`;
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" width="${fmtNum(g.width, 2)}" height="${fmtNum(g.height, 2)}" ` +
    `viewBox="0 0 ${fmtNum(g.width, 2)} ${fmtNum(g.height, 2)}"><defs>${filterDef}</defs>` +
    `<path d="${path}" fill="#fff" filter="url(#${filterId})"/></svg>`;
  return {
    path,
    d: path,
    points,
    filterId,
    filterDef,
    width: g.width,
    height: g.height,
    svg,
  };
}

/**
 * The slightly expanded and offset undercoat boundary: the same content-addressed
 * organic shape nudged modestly by the undercoat's stored coat offset and grown outward
 * by a small fixed margin so its blurred halo stays inside the viewBox without clipping.
 */
export function generateRothkoUndercoatPath(fieldSpec: any, options: { samplesPerEdge?: number; precision?: number } = {}): string {
  const g = resolveFieldGeometry(fieldSpec);
  const samplesPerEdge = Math.max(4, Math.round(options.samplesPerEdge ?? 24));
  const precision = options.precision ?? 2;
  const base = traceBoundaryPoints(g, samplesPerEdge);
  const off = Array.isArray(g.coatOffsets) && g.coatOffsets[0] ? g.coatOffsets[0] : { dx: 0, dy: 0 };
  const cx = g.width / 2;
  const cy = g.height / 2;
  const grow = 1.25;
  const dx = clamp(Number(off.dx) || 0, -0.05, 0.05) * g.width * 0.025;
  const dy = clamp(Number(off.dy) || 0, -0.05, 0.05) * g.height * 0.025;
  const points = base.map((p) => ({
    x: clamp(cx + (p.x - cx) * (1 + grow / Math.max(1, g.innerHalfW)) + dx, 0.5, g.width - 0.5),
    y: clamp(cy + (p.y - cy) * (1 + grow / Math.max(1, g.innerHalfH)) + dy, 0.5, g.height - 0.5),
  }));
  return closedCatmullRomPath(points, precision);
}

function round2(value: number): number {
  return Math.round(value * 100) / 100;
}

function pct(value: number): string {
  return `${Math.round(clamp(value, 8, 92))}%`;
}

function themeRgb01(value: string | undefined, fallback: string): Rgb01 {
  const raw = typeof value === 'string' ? value.trim() : '';
  if (raw.startsWith('#')) {
    try { return hexToRgb01(raw); } catch { return hexToRgb01(fallback); }
  }
  const m = /^rgba?\(([^)]+)\)$/i.exec(raw);
  if (m) {
    const parts = m[1].replace(/\//g, ' ').split(/[\s,]+/).filter(Boolean);
    if (parts.length >= 3) {
      const chan = (t: string): number => {
        const pct = t.endsWith('%');
        const n = parseFloat(pct ? t.slice(0, -1) : t);
        return Number.isFinite(n) ? clamp01(pct ? n / 100 : n / 255) : NaN;
      };
      const r = chan(parts[0]);
      const g = chan(parts[1]);
      const b = chan(parts[2]);
      if (Number.isFinite(r) && Number.isFinite(g) && Number.isFinite(b)) return { r: clamp01(r), g: clamp01(g), b: clamp01(b) };
    }
  }
  return hexToRgb01(fallback);
}

function oklchOfRgb(rgb: Rgb01): Oklch {
  return oklabToOklch(linearRgbToOklab(srgbToLinearRgb(rgb)));
}

/**
 * A theme without a `field` block still paints the organic field: one tonal family derived from its own paper2
 * lightness, accent and accent2 hue and chroma, varied deterministically by identity so neighbours differ as
 * they do in Rothko. fitGamutToInks keeps fg >= 4.5:1 on every coat.
 */
function themeFieldGamut(theme: FieldTheme, identityKey: string): GamutSpec {
  const paper2Hex = theme.paper2 || '#3A070B';
  const paper2 = oklchOfRgb(themeRgb01(paper2Hex, '#3A070B'));
  const paperRgb = themeRgb01(theme.paper, paper2Hex);
  const accentHex = theme.accent || theme.accent2 || '#27B2AA';
  const accent = oklchOfRgb(themeRgb01(accentHex, '#27B2AA'));
  const accent2 = oklchOfRgb(themeRgb01(theme.accent2, accentHex));
  const light = relativeLuminance(paperRgb) > 0.5;
  const bytes = sha256Bytes(identityKey);
  const u1 = digestWord(bytes, 0) / 0xffffffff;
  const u2 = digestWord(bytes, 4) / 0xffffffff;
  const u3 = digestWord(bytes, 8) / 0xffffffff;
  const hueStep = ((accent2.h - accent.h + 540) % 360) - 180;
  const baseHue = wrapHue(accent.h + hueStep * 0.5 + (u3 - 0.5) * 12);
  const baseChroma = Math.min(accent.c, accent2.c) * 0.55 * (0.85 + 0.3 * u2);
  const baseLight = paper2.l + (light ? -0.20 : 0.20) + (u1 - 0.5) * 0.07;
  return {
    name: 'Theme field',
    label: 'Theme field',
    base: { l: clamp(baseLight, 0.25, 0.85), c: clamp(baseChroma, 0.02, 0.12), h: baseHue },
    range: { l: 0.065, c: 0.025, h: 5 },
    mode: 'tonal',
    accentHueOffset: 160,
    substrate: 'tinted',
  };
}

/** The paint of a source field: `fieldPaint(identity, content, theme)`. */
export function fieldPaint(identity: string, content: string, theme: FieldTheme, idSalt = ''): FieldPaint {
  const paper2 = theme.paper2 || '#3A070B';
  const isColorField = theme.fieldMode === 'color-field';
  const id = theme.id ?? '';
  const darkRothko = id === 'rothko' || id === '';
  const lightPaper = relativeLuminance(hexToRgb01(paper2)) > 0.5;
  const preset = id === 'rothko-daylight'
    ? 'rothko-daylight-ochre'
    : darkRothko
      ? 'rothko-triad-cinnabar'
      : (lightPaper ? 'rothko-daylight-ochre' : 'rothko-triad-cinnabar');
  const identityKey = fieldIdentity(identity ?? '');
  const gamutSpec = isColorField ? selectIdentityGamut(identityKey, preset) : themeFieldGamut(theme, identityKey);
  const source = content ?? '';
  // Aspect-matched viewBoxes: 640x220 for the State 1 preview card and 720x900 for the
  // State 2 expanded field, so one viewBox unit is about one rendered pixel on both cards.
  const spec = rothkoFieldParams(source, {
    width: 640,
    height: 220,
    shape: 'rect',
    irregularity: 0.65,
    identityBytes: identityKey,
  });
  const tallSpec = rothkoFieldParams(source, {
    width: 720,
    height: 900,
    shape: 'rect',
    irregularity: 0.65,
    identityBytes: identityKey,
  });
  const inks = isColorField && darkRothko
    ? [hexToRgb01(IVORY), hexToRgb01(SAND)]
    : [hexToRgb01(theme.fg || (lightPaper ? '#1A1210' : IVORY))];
  const minRatio: number | number[] = isColorField && darkRothko ? [7.0, 4.5] : FIELD_MIN_CONTRAST;
  const fit = fitGamutToInks(spec.digest, gamutSpec, inks, minRatio);
  const traced = generateRothkoFieldPath(spec, { samplesPerEdge: 24, precision: 1 });
  const tall = generateRothkoFieldPath(tallSpec, { samplesPerEdge: 24, precision: 1 });
  const underPath = generateRothkoUndercoatPath(spec, { samplesPerEdge: 24, precision: 1 });
  const tallUnderPath = generateRothkoUndercoatPath(tallSpec, { samplesPerEdge: 24, precision: 1 });
  const token = sha256Hex(`${identityKey}|${source}${idSalt ? `|${idSalt}` : ''}`).slice(0, 8);
  const offU = spec.coatOffsets[0];
  const offH = spec.coatOffsets[2];
  const band = spec.band;
  const irr = spec.irregularity;
  const filterScale = clamp(spec.minDim / 220, 0.35, 1);
  return {
    path: traced.path,
    tallPath: tall.path,
    underPath,
    tallUnderPath,
    filterId: `rf-f-${token}`,
    haloFilterId: `rf-h-${token}`,
    washId: `rf-w-${token}`,
    bloomId: `rf-b-${token}`,
    seed: (spec.seed % 997) + 1,
    dispScale: round2(clamp((1.8 + 1.2 * irr) * filterScale, 0.6, 4)),
    blur: round2(Math.max(0.2, (1.0 + 0.4 * irr) * filterScale)),
    haloBlur: round2(Math.max(0.3, (1.5 + 0.5 * irr) * filterScale)),
    undercoat: fit.gamut.undercoat.hex,
    body: fit.gamut.body.hex,
    halo: fit.gamut.halo.hex,
    band: fit.gamut.band.hex,
    washCx: pct(36 + offH.dx * 100 + band.tilt * 10),
    washCy: pct(28 + offH.dy * 100 + (band.center - 0.5) * 20),
    bloomCx: pct(70 + offU.dx * 100),
    bloomCy: pct(74 + offU.dy * 100),
  };
}

export type FieldCiteLike = { anchor?: string; kind?: string; target?: string; host?: string; quote?: string };
export type FieldDocLike = {
  address?: string;
  cites?: readonly FieldCiteLike[];
};

/** Resolve deterministic FieldPaint for one "<address>|<anchor>" key across all mounted Reader windows. */
export function fieldPaintForCite(key: string, docs: readonly FieldDocLike[] | null | undefined, theme: FieldTheme): FieldPaint {
  const sep = key.indexOf('|');
  const address = sep < 0 ? '' : key.slice(0, sep);
  const anchor = sep < 0 ? key : key.slice(sep + 1);
  if (Array.isArray(docs)) {
    for (const d of docs) {
      if (!d || d.address !== address || !Array.isArray(d.cites)) continue;
      const c = d.cites.find((x: FieldCiteLike) => Boolean(x && x.anchor === anchor));
      if (c) {
        const id = c.kind === 'texture' ? (c.target || '') : (c.host || '');
        return fieldPaint(id, c.quote || '', theme, key);
      }
    }
  }
  return fieldPaint(address || key, '', theme, key);
}

/** WCAG contrast of two colours, kept as a named export for callers and tests. */
export function contrast(a: any, b: any): number {
  return contrastRatio(a, b);
}
