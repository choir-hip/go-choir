// Pure OKLCH <-> OKLab <-> linear sRGB <-> sRGB color math, gamut mapping,
// callable pigment gamut sampling and WCAG contrast helpers.

import { sha256Bytes, bytesToHex, createPrng, digestWord, clamp } from './digest.js';

const DEG = Math.PI / 180;

export function clamp01(value) {
  return value < 0 ? 0 : value > 1 ? 1 : value;
}

export function srgbToLinearChannel(c) {
  const v = clamp01(c);
  return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
}

export function linearToSrgbChannel(c) {
  const v = clamp01(c);
  return v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055;
}

export function srgbToLinearRgb(rgb) {
  const r = Array.isArray(rgb) ? rgb[0] : rgb.r;
  const g = Array.isArray(rgb) ? rgb[1] : rgb.g;
  const b = Array.isArray(rgb) ? rgb[2] : rgb.b;
  return { r: srgbToLinearChannel(r), g: srgbToLinearChannel(g), b: srgbToLinearChannel(b) };
}

export function linearRgbToSrgb(lin) {
  const r = Array.isArray(lin) ? lin[0] : lin.r;
  const g = Array.isArray(lin) ? lin[1] : lin.g;
  const b = Array.isArray(lin) ? lin[2] : lin.b;
  return { r: linearToSrgbChannel(r), g: linearToSrgbChannel(g), b: linearToSrgbChannel(b) };
}

/** Linear sRGB (D65) -> OKLab. */
export function linearRgbToOklab(lin) {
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

/** OKLab -> linear sRGB (unclamped; can leave [0, 1]). */
export function oklabToLinearRgb(lab) {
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

export function oklchToOklab(oklch) {
  const h = (oklch.h || 0) * DEG;
  const c = Math.max(0, oklch.c || 0);
  return { l: oklch.l, a: c * Math.cos(h), b: c * Math.sin(h) };
}

export function oklabToOklch(lab) {
  const c = Math.hypot(lab.a, lab.b);
  let h = (Math.atan2(lab.b, lab.a) / DEG) % 360;
  if (h < 0) h += 360;
  return { l: lab.l, c, h };
}

export function isInSrgbGamut(lin, eps = 1e-4) {
  return (
    lin.r >= -eps && lin.r <= 1 + eps &&
    lin.g >= -eps && lin.g <= 1 + eps &&
    lin.b >= -eps && lin.b <= 1 + eps
  );
}

export function rgb01ToHex(rgb) {
  const to = (v) => Math.round(clamp01(v) * 255).toString(16).padStart(2, '0');
  const r = Array.isArray(rgb) ? rgb[0] : rgb.r;
  const g = Array.isArray(rgb) ? rgb[1] : rgb.g;
  const b = Array.isArray(rgb) ? rgb[2] : rgb.b;
  return `#${to(r)}${to(g)}${to(b)}`;
}

export function hexToRgb01(hex) {
  const s = String(hex).trim().replace(/^#/, '');
  const full = s.length === 3 ? s.split('').map((ch) => ch + ch).join('') : s;
  if (!/^[0-9a-fA-F]{6}$/.test(full)) throw new Error(`invalid hex color: ${hex}`);
  return {
    r: parseInt(full.slice(0, 2), 16) / 255,
    g: parseInt(full.slice(2, 4), 16) / 255,
    b: parseInt(full.slice(4, 6), 16) / 255,
  };
}

/**
 * Gamut-map an OKLCH color into sRGB by reducing chroma (binary search), keeping
 * lightness and hue fixed so the hue never shifts. Always returns sRGB in [0, 1].
 */
export function gamutMapOklch(oklch, options = {}) {
  const tolerance = options.tolerance ?? 1e-4;
  const iterations = options.iterations ?? 26;
  const l = clamp(Number.isFinite(oklch.l) ? oklch.l : 0.5, 0, 1);
  const cInput = Math.max(0, Number.isFinite(oklch.c) ? oklch.c : 0);
  let h = Number.isFinite(oklch.h) ? oklch.h % 360 : 0;
  if (h < 0) h += 360;

  const evalLinear = (c) => oklabToLinearRgb(oklchToOklab({ l, c, h }));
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
    return buildColorResult({ l, c: mappedC, h }, lin, inputChromaClamped(cInput, mappedC, tolerance));
  }

  return buildColorResult({ l, c: cInput, h }, lin, clamped);
}

function inputChromaClamped(input, mapped, tolerance) {
  return input - mapped > tolerance;
}

function buildColorResult(oklch, lin, clamped) {
  const linR = clamp01(lin.r);
  const linG = clamp01(lin.g);
  const linB = clamp01(lin.b);
  const rgb01 = linearRgbToSrgb({ r: linR, g: linG, b: linB });
  const hex = rgb01ToHex(rgb01);
  const rgb255 = [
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

/** Convenience: OKLCH -> full sRGB color object (gamut mapped). */
export function oklchToColor(oklch, options = {}) {
  return gamutMapOklch(oklch, options);
}

export function oklchToSrgb(oklch) {
  const mapped = gamutMapOklch(oklch);
  return mapped.rgb01;
}

/** Coerce rgb-ish input to {r,g,b} in [0,1]. */
export function toRgb01(value) {
  if (typeof value === 'string') return hexToRgb01(value);
  if (Array.isArray(value)) return { r: clamp01(value[0]), g: clamp01(value[1]), b: clamp01(value[2]) };
  if (value && value.rgb01) return value.rgb01;
  if (value && typeof value === 'object') {
    return { r: clamp01(value.r), g: clamp01(value.g), b: clamp01(value.b) };
  }
  throw new TypeError('expected an rgb object, [r,g,b] array or hex string');
}

/** WCAG relative luminance of an sRGB color in [0, 1]. */
export function relativeLuminance(color) {
  const rgb = toRgb01(color);
  const r = srgbToLinearChannel(rgb.r);
  const g = srgbToLinearChannel(rgb.g);
  const b = srgbToLinearChannel(rgb.b);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/** WCAG 2.x contrast ratio (1..21). */
export function contrastRatio(a, b) {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  const light = Math.max(la, lb);
  const dark = Math.min(la, lb);
  return (light + 0.05) / (dark + 0.05);
}

export const DEFAULT_INK_LIGHT = '#F7F1E6';
export const DEFAULT_INK_DARK = '#1A1210';

/**
 * Pick the more readable of two ink candidates over a background.
 * Returns the chosen ink with its ratio and both candidate ratios.
 */
export function pickReadableInk(background, options = {}) {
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
    rgb: [chosen.r, chosen.g, chosen.b],
    rgb01: chosen,
    contrast: chooseLight ? lightContrast : darkContrast,
    meetsAA: (chooseLight ? lightContrast : darkContrast) >= 4.5,
    meetsAAA: (chooseLight ? lightContrast : darkContrast) >= 7,
    light: { hex: String(lightHex).toLowerCase(), contrast: lightContrast },
    dark: { hex: String(darkHex).toLowerCase(), contrast: darkContrast },
  };
}

export const GAMUT_MODES = Object.freeze(['monochrome', 'tonal', 'duotone', 'polychrome']);

/**
 * The identity of a field: a host, or the document id of a Texture (the
 * revision does not change the family).
 */
export function fieldIdentity(identity = '') {
  const s = String(identity ?? '').trim();
  if (!s.startsWith('texture:')) return s;
  const rest = s.slice('texture:'.length);
  const at = rest.indexOf('@');
  return at < 0 ? rest : rest.slice(0, at);
}

export const DEFAULT_GAMUT = Object.freeze({
  base: { l: 0.43, c: 0.125, h: 34 },
  range: { l: 0.16, c: 0.055, h: 14 },
  mode: 'tonal',
  accentHueOffset: 142,
  substrate: 'linen',
});

/** Accepted starter gamuts for the prototype lab and callers. */
export const ROTHKO_GAMUT_PRESETS = Object.freeze({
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

/**
 * Six single-tone neighbouring families per Rothko preset. Each rectangle is ONE
 * color tone (mode 'tonal', tight hue spread) whose four OKLCH coats blend
 * painterly inside it; color variety comes from neighbouring fields, not from
 * second hues or hardcoded stripes inside one rectangle.
 */
export const ROTHKO_NEIGHBOR_FAMILIES = Object.freeze({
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

/**
 * Pick the one deterministic tonal family for an identity under a preset.
 * Hashing only `fieldIdentity(identity)` keeps the family stable across
 * stories, revisions and web/Exact hosts.
 */
export function selectIdentityGamut(identity = '', presetName = 'rothko-triad-cinnabar') {
  const families = ROTHKO_NEIGHBOR_FAMILIES[presetName];
  if (families && families.length) {
    const bytes = sha256Bytes(fieldIdentity(identity));
    return families[digestWord(bytes, 0) % families.length];
  }
  return ROTHKO_GAMUT_PRESETS[presetName] || ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar'];
}

function normalizeDigestBytes(digest) {
  if (typeof digest === 'string' && /^[0-9a-fA-F]{64}$/.test(digest)) {
    const bytes = new Uint8Array(32);
    for (let i = 0; i < 32; i += 1) bytes[i] = parseInt(digest.slice(i * 2, i * 2 + 2), 16);
    return bytes;
  }
  if (digest instanceof Uint8Array && digest.length >= 32) return digest.slice(0, 32);
  return sha256Bytes(digest === undefined ? '' : digest);
}

export function normalizeGamutSpec(gamutSpec = {}) {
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
  const mode = GAMUT_MODES.includes(gamutSpec.mode) ? gamutSpec.mode : DEFAULT_GAMUT.mode;
  const accentHueOffset = Number.isFinite(gamutSpec.accentHueOffset)
    ? gamutSpec.accentHueOffset
    : DEFAULT_GAMUT.accentHueOffset;
  const substrate = typeof gamutSpec.substrate === 'string' && gamutSpec.substrate
    ? gamutSpec.substrate
    : DEFAULT_GAMUT.substrate;
  return { ...gamutSpec, base, range, mode, accentHueOffset, substrate };
}

function wrapHue(deg) {
  const h = deg % 360;
  return h < 0 ? h + 360 : h;
}

function signed(rng) {
  return rng() * 2 - 1;
}

/**
 * Sample deterministic OKLCH pigment coats within a caller-supplied gamut.
 * digest may be a 64-char hex digest, bytes, or any content string/bytes.
 */
export function sampleRothkoGamut(digest, gamutSpec = {}) {
  const normalized = normalizeGamutSpec(gamutSpec);
  const { base, range, mode, accentHueOffset, substrate } = normalized;
  const bytes = normalizeDigestBytes(digest);
  const digestHex = bytesToHex(bytes);
  const rng = createPrng(digestWord(bytes, 4) ^ 0x9e3779b9);

  const r = Array.from({ length: 20 }, () => rng());
  const jitterHue = (spread, rand) => wrapHue(base.h + (rand * 2 - 1) * range.h * spread);
  const varyL = (offset, rand, scale = 1) => clamp(base.l + range.l * (offset + (rand * 2 - 1) * scale), 0.03, 0.97);
  const varyC = (factor, offset = 0, rand = 0.5) =>
    Math.max(0, base.c * factor + range.c * offset + (rand - 0.5) * range.c * 0.6);

  let undercoatOklch;
  let bodyOklch;
  let haloOklch;
  let bandOklch;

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
    // polychrome: three-plus related hues spread around the supplied accent offset.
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
