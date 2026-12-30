// The Rothko field in shared code (docs/design/rothko-field-visual-surface-2026-12-21.md): the digest, the OKLCH gamut, the
// contour and its coats, ported from frontend/src/lib/surface/{digest,color,geometry,field-surface}.js so the landing page and
// the app paint the same field for the same content; and the paint of a source field, `fieldPaint(identity, content, theme)`.
//
// Owner direction (2026-12-23): "each rectangle should be basically one color tone, just painterly blended together. The
// multiple colors come from neighboring color fields." (2026-12-24): the shapes were "too regular — they look like flags/waves".
//
// Failure list (written before the code; rothko-field.test.ts and frontend/tests/rothko-contour.test.mjs name each):
//  F3 the same host gets different families, boundaries or colours on two stories, or on the landing page and in the app.
//  F4 a field falls below the contrast gates: dark Rothko ivory >= 7:1 and sand >= 4.5:1 across all four coats; Daylight and
//     other color-field themes >= 4.5:1 against their fg; a theme without a `field` block paints one tonal family from its own
//     paper2/accent/accent2, stands out from paper and paper2, and keeps fg >= 4.5:1 on every coat.
//  F5 one field carries a second contrasting hue.
//  F6 an ordinary surface's projection is the ground's own colour (nothing floats) or black (a drop shadow).

import { brushClip, brushTiles, type BrushTile } from './rothko-brush.ts';
import { windowDabs, type Dab } from './rothko-dab.ts';
import { fieldTier } from './slow-host.ts';
import { rgb } from './theme-color.ts';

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

/** A transclusion's or dock button's colour, and the seed its contour is drawn from (`Ground` asks for that at its own size). */
export type FieldPaint = { seed: string; undercoat: string; body: string; halo: string; band: string };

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
export const FIELD_MAX_SHIFT = 0.15;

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
  padded[+data.length] = 0x80;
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

/** The seed of a field: its content's digest; with an identity, the digest of the two as one string (never an XOR, which is 0 when they are equal). */
export function fieldSeed(content: string, identity?: string): number {
  return digestWord(sha256Bytes(identity ? `${identity}\n${content}` : content), 0);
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

const neighborFamilies = new Map(Object.entries(ROTHKO_NEIGHBOR_FAMILIES));
const gamutPresets = new Map(Object.entries(ROTHKO_GAMUT_PRESETS));

export function selectIdentityGamut(identity: string = '', presetName = 'rothko-triad-cinnabar'): GamutSpec {
  const families = neighborFamilies.get(presetName);
  if (families && families.length) {
    const bytes = sha256Bytes(fieldIdentity(identity));
    return families[digestWord(bytes, 0) % families.length];
  }
  return gamutPresets.get(presetName) || ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar'];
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

export function worstInkContrast(gamut: Gamut, ink: any, maxShift = FIELD_MAX_SHIFT): number {
  let worst = Infinity;
  const lo = 1 - maxShift;
  const hi = 1 + maxShift;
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

export function worstCoatContrast(gamut: Gamut, inks: any[], maxShift = FIELD_MAX_SHIFT): number {
  let worst = Infinity;
  for (const ink of inks) worst = Math.min(worst, worstInkContrast(gamut, ink, maxShift));
  return worst;
}

export function fitGamutToInks(
  contentDigest: any,
  presetOrSpec: string | GamutSpec,
  inks: any[],
  minRatio: number | number[] = FIELD_MIN_CONTRAST,
  /** Which way the coats move to clear the inks: -1 darker, 1 lighter. Absent: from the inks' own lightness. */
  toward?: -1 | 1,
) {
  const preset = typeof presetOrSpec === 'string'
    ? (gamutPresets.get(presetOrSpec) || ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar'])
    : (presetOrSpec || ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar']);
  let spec: GamutSpec = { ...preset, base: { ...preset.base }, range: { ...preset.range } };
  let gamut = sampleRothkoGamut(contentDigest, spec);
  if (!inks.length) return { gamut, spec, steps: 0, worst: Infinity, passed: true };
  const gates = inks.map((ink, i) => ({
    ink,
    min: Array.isArray(minRatio)
      ? (Number.isFinite(minRatio[+i]) ? minRatio[+i] : FIELD_MIN_CONTRAST)
      : (Number.isFinite(minRatio) ? (minRatio as number) : FIELD_MIN_CONTRAST),
  }));
  const inkRgb = inks.map(toRgb01);
  const meanInkL = inkRgb.reduce((s, c) => s + (0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b), 0) / inkRgb.length;
  const direction = toward ?? (meanInkL > 0.5 ? -1 : 1);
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

// ---- The contour and the coats (a port of frontend/src/lib/surface/geometry.js; rothko-field.test.ts holds the two byte for byte)

/** One random stream per (field, coat, side, feature), so no two edges and no two coats move together. */
function stream(seed: number, coat: number, side: number, feature: number): () => number {
  return createPrng((seed ^ Math.imul(coat * 64 + side * 8 + feature + 1, 0x9e3779b1)) >>> 0);
}

const smooth = (t: number): number => t * t * (3 - 2 * t);

/** Value noise in [-1, 1] on irregular knots. Knots are drawn in order from 0, so a longer side keeps the noise it had. */
function raggedNoise(rng: () => number, length: number, wave: number): (x: number) => number {
  const xs = [-wave * rng()];
  const vs = [rng() * 2 - 1];
  while (xs[xs.length - 1] <= length) {
    const u = rng();
    xs.push(xs[xs.length - 1] + wave * (0.35 + 1.5 * u * u));
    vs.push(rng() * 2 - 1);
  }
  let i = 1;
  return (x) => {
    while (i < xs.length - 1 && xs[i] < x) i += 1;
    while (i > 1 && xs[i - 1] > x) i -= 1;
    const t = clamp((x - xs[i - 1]) / (xs[i] - xs[i - 1]), 0, 1);
    return vs[i - 1] + (vs[i] - vs[i - 1]) * smooth(t);
  };
}

const DECKLE = [[52, 0.36], [21, 0.27], [9, 0.19], [4, 0.11]];

/**
 * One side as a hand lays it: outward displacement in units of the amplitude, at `x` points from the side's first corner.
 * Pulls (unequal strokes that lap), deckle (four scales, wetted unevenly) and incidents (bites and overruns).
 */
function paintSide(seed: number, coat: number, side: number, length: number, span: number): (x: number) => number {
  let rng = stream(seed, coat, side, 0);
  const pulls: { from: number; long: number; level: number; lean: number; lap: number }[] = [];
  let at = 0;
  while (at < length) {
    const u = rng();
    const long = span * (0.2 + 1.7 * u * u);
    const lap = rng() < 0.4 ? 2 + rng() * 4 : 8 + rng() * 34;
    pulls.push({ from: at, long, level: (rng() * 2 - 1) * 0.62, lean: (rng() * 2 - 1) * 0.42, lap: Math.min(lap, long * 0.8) });
    at += long;
  }
  // A small piece is painted with a finer brush: no scale of the deckle may be as long as a side.
  const fine = clamp(span / 150, 0.42, 1);
  const octaves = DECKLE.map(([wave, weight], i): [(x: number) => number, number] => [raggedNoise(stream(seed, coat, side, 1 + i), length, wave * fine), weight]);
  const wet = raggedNoise(stream(seed, coat, side, 5), length, 120 * fine);
  rng = stream(seed, coat, side, 6);
  const incidents: { at: number; a: number; b: number; depth: number }[] = [];
  at = 0;
  for (;;) {
    const u = rng();
    at += span * (0.3 + 2.2 * u);
    const a = 2 + rng() * rng() * 30;
    const b = 2 + rng() * rng() * 30;
    const depth = (rng() < 0.62 ? -1 : 0.8) * (0.45 + rng() * 0.75);
    if (at >= length) break;
    incidents.push({ at, a, b, depth });
  }
  let j = 0;
  return (x) => {
    while (j < pulls.length - 1 && x > pulls[j].from + pulls[j].long) j += 1;
    const p = pulls[j];
    let v = p.level + p.lean * ((x - p.from) / p.long - 0.5);
    if (j < pulls.length - 1) {
      const s = (x - (p.from + p.long - p.lap)) / p.lap;
      if (s > 0) v += (pulls[j + 1].level - pulls[j + 1].lean * 0.5 - v) * smooth(clamp(s, 0, 1));
    }
    const w = 0.5 + 0.5 * wet(x);
    const g = 0.2 + 1.2 * w * w;
    for (const [noise, weight] of octaves) v += g * weight * noise(x);
    for (const q of incidents) {
      const t = x < q.at ? 1 - (q.at - x) / q.a : 1 - (x - q.at) / q.b;
      if (t > 0) v += q.depth * (x < q.at ? Math.sqrt(t) : t * Math.sqrt(t));
    }
    return clamp(v, -1.6, 1.4);
  };
}

/**
 * The closed contour of one coat around the box (x0, y0, x1, y1), clockwise from the top left.
 * `amp` is the brush's amplitude in points, `loose` multiplies it, `keep` holds the edge outside the box (the body only).
 */
type Brush = { coat?: number; amp: number; loose?: number; step?: number; keep?: boolean };
export function rothkoContour(seed: number, box: number[], { coat = 0, amp, loose = 1, step = 4.5, keep = false }: Brush): [number, number][] {
  const [x0, y0, x1, y1] = box;
  const span = clamp(Math.min(x1 - x0, y1 - y0) * 1.1, 34, 170);
  const crng = stream(seed, coat, 4, 0);
  const corners = [[x0, y0, -1, -1], [x1, y0, 1, -1], [x1, y1, 1, 1], [x0, y1, -1, 1]].map(([x, y, sx, sy]) => ({
    x: x + sx * crng() * 1.5 * amp,
    y: y + sy * crng() * 1.5 * amp,
    worn: (0.7 + crng() * crng() * 3) * amp,
  }));
  const points: [number, number][] = [];
  for (let side = 0; side < 4; side += 1) {
    const p = corners[side];
    const q = corners[(side + 1) % 4];
    const length = Math.hypot(q.x - p.x, q.y - p.y);
    const tx = (q.x - p.x) / length;
    const ty = (q.y - p.y) / length;
    const edge = paintSide(seed, coat, side, length, span);
    const from = p.worn * 0.7;
    const to = length - q.worn * 0.7;
    for (let x = from; x <= to; x += step) {
      let d = edge(x) * amp * loose;
      // How far the straight side stands outside the box here; the body never dips below it.
      if (keep) d = Math.max(d, 0.2 * amp - (side % 2 === 0
        ? (side === 0 ? y0 - (p.y + ty * x) : p.y + ty * x - y1)
        : (side === 1 ? p.x + tx * x - x1 : x0 - (p.x + tx * x))));
      const near = x < length / 2 ? x / p.worn : (length - x) / q.worn;
      if (near < 1) d -= (x < length / 2 ? p.worn : q.worn) * 0.3 * (1 - near) * (1 - near);
      points.push([p.x + tx * x + ty * d, p.y + ty * x - tx * d]);
    }
  }
  return points;
}

/** A closed path in tenths of a point: absolute start, then relative lines that cannot drift. */
export function contourPath(points: [number, number][]): string {
  const tenth = (n: number): string => (n / 10).toString();
  let px = Math.round(points[0][0] * 10);
  let py = Math.round(points[0][1] * 10);
  let d = `M${tenth(px)} ${tenth(py)}l`;
  for (let i = 1; i < points.length; i += 1) {
    const x = Math.round(points[i][0] * 10);
    const y = Math.round(points[i][1] * 10);
    d += `${i > 1 ? ' ' : ''}${tenth(x - px)} ${tenth(y - py)}`;
    px = x;
    py = y;
  }
  return `${d}z`;
}

/** The brush for a box: amplitude of the edge and reach of the projection, in points. */
export function fieldBrush(width: number, height: number): { amp: number; reach: number } {
  const m = Math.min(width, height);
  // A piece as large as a window lies over other work: its projection draws in, so it does not cover the title of the window behind it.
  const near = 1 - 0.5 * clamp((m - 320) / 160, 0, 1);
  return { amp: clamp(m * 0.028, 1.5, 4.8) * near, reach: clamp(m * 0.11, 5, 22) * near };
}

// Far to near: [colour role, reach, looseness, opacity]. Every coat has a contour of its own, so no two edges coincide.
type CoatRole = 'undercoat' | 'halo' | 'body';
export type GroundCoat = { role: CoatRole; opacity: number; d: string };
const PROJECTION: [CoatRole, number, number, number][] = [
  ['undercoat', 0.95, 1.9, 0.08],
  ['undercoat', 0.72, 1.7, 0.1],
  ['undercoat', 0.52, 1.5, 0.13],
  ['halo', 0.38, 1.4, 0.16],
];
const RIM: [CoatRole, number, number, number][] = [
  ['body', 0.28, 1.7, 0.16],
  ['body', 0.19, 1.5, 0.26],
  ['body', 0.11, 1.3, 0.38],
  ['body', 0.05, 1.15, 0.55],
];
/** Coats that lie together laid as one, at their mean reach and joint opacity, with the contour of the innermost (tier T1, design system section 3). `at` is the first one's place. */
const merged = (list: [CoatRole, number, number, number][], at: number) => {
  const sum = list.reduce((s, c) => s + c[3], 0), last = list[list.length - 1];
  return { coat: at + list.length, role: last[0], far: list.reduce((s, c) => s + c[1] * c[3], 0) / sum, loose: last[2], opacity: 1 - list.reduce((p, c) => p * (1 - c[3]), 1) };
};
const FAR = merged(PROJECTION.slice(0, 2), 0), NEAR = merged(PROJECTION.slice(2), 2), EDGE = merged(RIM, 4);

/**
 * A field for a box of `width` by `height` points: the coats, bottom first, in a drawing `bleed` points larger on every side.
 * The body covers the box (except the worn corners); rim and projection lie outside it. At tier 1 (a slow machine) the same body on three coats in place of eight, and no scumble.
 */
export function rothkoGround(content: string, width: number, height: number, { identity, tier = 2 }: { identity?: string; tier?: number } = {}) {
  const w = Math.max(8, width);
  const h = Math.max(8, height);
  const seed = fieldSeed(content, identity);
  const { amp, reach } = fieldBrush(w, h);
  const bleed = Math.ceil(reach + amp * 4.4);
  const step = clamp((w + h) / 200, 3.5, 9);
  const around = (grow: number): number[] => [bleed - grow, bleed - grow, bleed + w + grow, bleed + h + grow];
  const coats: GroundCoat[] = [];
  const lay = (role: CoatRole, opacity: number, box: number[], opts: Omit<Brush, 'coat' | 'amp'> & { coat?: number }): number => coats.push({ role, opacity, d: contourPath(rothkoContour(seed, box, { coat: coats.length + 1, amp, ...opts })) });
  if (tier < 2) {
    for (const c of [FAR, NEAR, EDGE]) lay(c.role, c.opacity, around(reach * c.far), { coat: c.coat, loose: c.loose, step: c === EDGE ? step : step * 1.6 });
    lay('body', 1, around(0), { coat: PROJECTION.length + RIM.length + 1, step, keep: true });
    return { seed, width: w, height: h, bleed, fullWidth: w + 2 * bleed, fullHeight: h + 2 * bleed, coats };
  }
  for (const [role, far, loose, opacity] of PROJECTION) lay(role, opacity, around(reach * far), { loose, step: step * 1.6 });
  for (const [role, far, loose, opacity] of RIM) lay(role, opacity, around(reach * far), { loose, step });
  lay('body', 1, around(0), { step, keep: true });
  // Two scumbled bands inside the body, in its own family's halo.
  const rng = stream(seed, 0, 5, 0);
  for (let i = 0; i < 2; i += 1) {
    const top = h * (i === 0 ? 0.06 + rng() * 0.2 : 0.5 + rng() * 0.2);
    const tall = h * (0.16 + rng() * 0.2);
    const l = w * (0.03 + rng() * 0.12);
    const r = w * (0.03 + rng() * 0.12);
    for (const [inset, opacity] of [[0, 0.1], [Math.min(4, tall * 0.2), 0.12]]) {
      lay('halo', opacity, [bleed + l + inset, bleed + top + inset, bleed + w - r - inset, bleed + top + tall - inset], { loose: 1.5, step: step * 1.6 });
    }
  }
  return { seed, width: w, height: h, bleed, fullWidth: w + 2 * bleed, fullHeight: h + 2 * bleed, coats };
}

/**
 * A veil (docs/design/rothko-design-system-2026-12-24.md, C13): the field of something that lies over the page, the menu sheet and the bar. The same outline as
 * `rothkoGround`, thin where it holds no words, and solid from `roomX` and `roomY` inward (the padding, less the 1.6 amplitudes a kept edge can wear in).
 * No scumble: eleven coats, or five at tier 1. The opacities are the theme's (`veilOpacity`); here the thin coats carry the ordinary ones, so before the theme answers it is opaque.
 */
export function rothkoVeil(content: string, width: number, height: number, roomX: number, roomY: number, tier = 2) {
  const g = rothkoGround(content, width, height, { tier });
  const { amp } = fieldBrush(g.width, g.height);
  const step = clamp((g.width + g.height) / 200, 3.5, 9);
  // a sheet that is still growing can be smaller than its own margins: the solid part never turns inside out
  const within = (room: number, side: number): number => Math.max(0, Math.min(room - 1.6 * amp, (side - 8) / 2));
  const x = within(roomX, g.width), y = within(roomY, g.height);
  const inner = (coat: number, k: number, opacity: number): GroundCoat => ({ role: 'body', opacity, d: contourPath(rothkoContour(g.seed, [g.bleed + x * k, g.bleed + y * k, g.bleed + g.width - x * k, g.bleed + g.height - y * k], { coat, amp, step, keep: true })) });
  if (tier < 2) return { ...g, coats: [...g.coats, inner(12, 1, 1)] };
  return { ...g, coats: [...g.coats.slice(0, PROJECTION.length + RIM.length + 1), inner(11, 0.5, 0.5), inner(12, 1, 1)] };
}
/** What shows through the thin margin of a veil stays under the contrast of a mark. */
export const VEIL_CAP = 3;
/** The opacity of each coat of a veil over a page of this theme: the thinnest paint at which no two of the theme's colours behind it differ by VEIL_CAP or more. */
export function veilOpacity(theme: FieldTheme, unders: string[], halo: string, tier = 2): number[] {
  const t = theme as Record<string, string | undefined>;
  const paper = themeRgb01(theme.paper || theme.paper2, '#3A070B');
  const behind = [t.paper, t.paper2, t.fg, t.muted, t.accent, t.accent2, t.onAccent, t.success, t.danger].map((color) => (color ? themeRgb01(color, '#000000') : paper));
  const over = (a: Rgb01, b: Rgb01, o: number): Rgb01 => ({ r: a.r * o + b.r * (1 - o), g: a.g * o + b.g * (1 - o), b: a.b * o + b.b * (1 - o) });
  const joint = (coats: [CoatRole, number, number, number][]): number => 1 - coats.reduce((p, c) => p * (1 - c[3]), 1);
  const through = unders.map((u) => behind.map((c) => PROJECTION.reduce((bg, coat) => over(hexToRgb01(coat[0] === 'halo' ? halo : u), bg, coat[3]), c)));
  const strongest = (o: number): number => Math.max(...through.map((set) => {
    const y = set.map((c) => relativeLuminance(over(paper, c, o)));
    return (Math.max(...y) + 0.05) / (Math.min(...y) + 0.05);
  }));
  let body = 0.95;
  for (let o = 94; o >= 30 && strongest(o / 100) < VEIL_CAP; o -= 1) body = o / 100;
  const tau = -Math.log(1 - body), k = tau / 2 / -Math.log(1 - joint(RIM));
  if (tier < 2) return [FAR.opacity, NEAR.opacity, 1 - (1 - EDGE.opacity) ** k, 1 - Math.exp(-tau / 2), 1];
  return [...PROJECTION.map((c) => c[3]), ...RIM.map((c) => 1 - (1 - c[3]) ** k), 1 - Math.exp(-tau / 2), 0.5, 1];
}

/** The contour of one mounted surface, asked by "<seed>|<width>x<height>", or for a veil "<seed>|<width>x<height>~<roomX>x<roomY>" (members-ground.contract). */
export type GroundPaint = { key: string; seed: string; bleed: number; fullWidth: number; fullHeight: number; warm: boolean; veil: boolean; clip: string; hasTiles: boolean; px: number; py: number; pw: number; ph: number; wx: number; wy: number; ww: number; wh: number; tiles: BrushTile[]; coats: (GroundCoat & { id: number })[] };
/** A field with a shorter side than this takes the coats of tier 1: its own would lie closer together than the brush is ragged (design system, section 3). Not a veil: the theme gives one opacity to each coat of its tier. */
export const SMALL = 60;
/** The coats up to the body. The two scumbled bands above it are for a field too small for the washes (C14). */
const BODY_COATS = PROJECTION.length + RIM.length + 1;
export function groundPaint(key: string, tier = fieldTier()): GroundPaint {
  const at = key.lastIndexOf('|');
  const seed = key.slice(0, at);
  const [size, room] = key.slice(at + 1).split('~').map((s) => s.split('x').map(Number));
  const w = size[0] || 8, h = size[1] || 8;
  const g = room ? rothkoVeil(seed, w, h, room[0], room[1], tier) : rothkoGround(seed, w, h, { tier: Math.min(w, h) < SMALL ? Math.min(tier, 1) : tier });
  const margin = Math.ceil(2.9 * fieldBrush(g.width, g.height).amp);
  const tiles = tier < 2 ? [] : brushTiles(g.seed, g.width, g.height, margin), solid = g.coats.filter((c) => c.opacity === 1).at(-1)!;
  return { key, seed, bleed: g.bleed, fullWidth: g.fullWidth, fullHeight: g.fullHeight, warm: (g.seed & 1) === 1, veil: room !== undefined, clip: tiles.length ? brushClip(solid.d, g.fullWidth, g.fullHeight) : 'none', hasTiles: tiles.length > 0, px: tiles[0]?.x ?? 0, py: tiles[0]?.y ?? 0, pw: tiles[0]?.w ?? 0, ph: tiles[0]?.h ?? 0, wx: tiles[1]?.x ?? 0, wy: tiles[1]?.y ?? 0, ww: tiles[1]?.w ?? 0, wh: tiles[1]?.h ?? 0, tiles, coats: g.coats.slice(0, tiles.length && !room ? BODY_COATS : undefined).map((c, id) => ({ id, ...c })) };
}

/**
 * What an ordinary surface's projection is made of. Its body is the theme's own token (paper2, paper, accent), so the
 * theme's text contrast stands; the undercoats are its paper with one accent or the other ground into it.
 */
export type GroundTones = { halo: string; glow: string; glowWarm: string; deep: string; deepWarm: string; veil: number[]; brushed: boolean; dabs: Dab[] };
export function groundTones(theme: FieldTheme, tier = fieldTier()): GroundTones {
  const paper = themeRgb01(theme.paper || theme.paper2, '#3A070B');
  const paper2 = themeRgb01(theme.paper2 || theme.paper, '#560D13');
  const accent = themeRgb01(theme.accent || theme.accent2, '#27B2AA');
  const accent2 = themeRgb01(theme.accent2 || theme.accent, '#E8C67D');
  // Lightness and chroma move toward the pigment; the hue is the pigment's from the first drop. A straight line through OKLab
  // passes near grey when the two are complements (Rothko's crimson and teal gave #4e4c45, a mud).
  const mix = (a: Rgb01, b: Rgb01, t: number): string => {
    const x = linearRgbToOklab(srgbToLinearRgb(a));
    const y = linearRgbToOklab(srgbToLinearRgb(b));
    return gamutMapOklch(oklabToOklch({ l: x.l + (y.l - x.l) * t, a: x.a + (y.a - x.a) * t, b: x.b + (y.b - x.b) * t })).hex;
  };
  const glaze = (a: Rgb01, pigment: Rgb01, t: number): string => {
    const x = oklabToOklch(linearRgbToOklab(srgbToLinearRgb(a)));
    const y = oklabToOklch(linearRgbToOklab(srgbToLinearRgb(pigment)));
    return gamutMapOklch({ l: x.l + (y.l - x.l) * t, c: x.c + (y.c - x.c) * t, h: y.c > 0.005 ? y.h : x.h }).hex;
  };
  const deep = glaze(paper, accent, 0.5), deepWarm = glaze(paper, accent2, 0.5);
  const halo = mix(paper2, paper, 0.5);
  return { halo, glow: glaze(paper, accent, 0.4), glowWarm: glaze(paper, accent2, 0.4), deep, deepWarm, veil: veilOpacity(theme, [deep, deepWarm], halo, tier), brushed: tier === 2, dabs: windowDabs(rgb01ToHex(paper), rgb01ToHex(themeRgb01((theme as { muted?: string }).muted, '#C9B08F')), tier) };
}

/** A theme's colour, in any form themes.ts accepts (hex of 3, 4, 6 or 8 digits, rgb(), rgba()). */
function themeRgb01(value: string | undefined, fallback: string): Rgb01 {
  const c = rgb(value ?? '');
  return c ? { r: c[0] / 255, g: c[1] / 255, b: c[2] / 255 } : hexToRgb01(fallback);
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
  const paper2 = oklchOfRgb(themeRgb01(theme.paper2, '#3A070B'));
  const paperRgb = themeRgb01(theme.paper || theme.paper2, '#3A070B');
  const accent = oklchOfRgb(themeRgb01(theme.accent || theme.accent2, '#27B2AA'));
  const accent2 = oklchOfRgb(themeRgb01(theme.accent2 || theme.accent, '#27B2AA'));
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
export function fieldPaint(identity: string, content: string, theme: FieldTheme): FieldPaint {
  const paper2 = themeRgb01(theme.paper2, '#3A070B');
  const isColorField = theme.fieldMode === 'color-field';
  const id = theme.id ?? '';
  const darkRothko = id === 'rothko' || id === '';
  const lightPaper = relativeLuminance(paper2) > 0.5;
  const preset = id === 'rothko-daylight'
    ? 'rothko-daylight-ochre'
    : darkRothko
      ? 'rothko-triad-cinnabar'
      : (lightPaper ? 'rothko-daylight-ochre' : 'rothko-triad-cinnabar');
  const identityKey = fieldIdentity(identity ?? '');
  const gamutSpec = isColorField ? selectIdentityGamut(identityKey, preset) : themeFieldGamut(theme, identityKey);
  const source = content ?? '';
  const inks = isColorField && darkRothko
    ? [hexToRgb01(IVORY), hexToRgb01(SAND)]
    : [themeRgb01(theme.fg, lightPaper ? '#1A1210' : IVORY)];
  const minRatio: number | number[] = isColorField && darkRothko ? [7.0, 4.5] : FIELD_MIN_CONTRAST;
  // The coats move away from the text on the side its paper already is, so a saturated text colour (red on black) is never chased. A theme's own
  // text clears 4.5:1 on paper2 (themes.ts), so a field that cannot be made readable is painted in paper2 itself.
  const fit = fitGamutToInks(sha256Hex(source), gamutSpec, inks, minRatio, relativeLuminance(paper2) < relativeLuminance(inks[0]) ? -1 : 1);
  const coat = (c: { hex: string }): string => (fit.passed ? c.hex : rgb01ToHex(paper2));
  return {
    seed: sha256Hex(`${identityKey}|${source}`).slice(0, 16),
    undercoat: coat(fit.gamut.undercoat),
    body: coat(fit.gamut.body),
    halo: coat(fit.gamut.halo),
    band: coat(fit.gamut.band),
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
        return fieldPaint(id, c.quote || '', theme);
      }
    }
  }
  return fieldPaint(address || key, '', theme);
}

/** WCAG contrast of two colours, kept as a named export for callers and tests. */
export function contrast(a: any, b: any): number {
  return contrastRatio(a, b);
}
