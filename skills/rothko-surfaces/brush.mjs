// Paints the four pictures of a Rothko field (C14 and C16 of the design system): opacity only, the host gives the colour. `node brush.mjs` writes them, as PNG files for
// the app and as one module for the landing page (its production build copies no picture from src/: the first strokes never reached choir.news/ for that reason).
// Each picture is one whole wash, laid once over a field and stretched to it. It never repeats, so it needs no seam, and it holds nothing smaller than a haze, so that
// stretching shows no stroke (owner, 2026-12-24: "Rothko-like again, with LESS visible brush strokes").
//   pigment  how much of the colour beneath shows: at the worn margin, and in a breath over the rest
//   light    where the paint lies thicker
//   dark     where it lies thinner
//   block    the two blocks of the page's ground, one hung above the other
import { mkdirSync, writeFileSync } from 'node:fs';
import { deflateSync, crc32 } from 'node:zlib';
import { fileURLToPath } from 'node:url';

export const SIDE = 192, LEVELS = 64, NAMES = ['pigment', 'light', 'dark', 'block'];
const at = (p) => fileURLToPath(new URL(p, import.meta.url));
export const APP = at('../../mobile/AutoradioLab/assets/brush/'), LANDING = at('../../frontend/src/lib/surface/brush-pictures.js');
const N = SIDE;

function random(s) {
  return () => { s |= 0; s = (s + 0x6d2b79f5) | 0; let t = Math.imul(s ^ (s >>> 15), 1 | s); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return ((t ^ (t >>> 14)) >>> 0) / 4294967296; };
}
const clamp = (v) => Math.max(0, Math.min(1, v));
const smooth = (t) => t * t * t * (t * (t * 6 - 15) + 10);
/** A cloud of `across` by `down` puffs over the picture, about -1..1. */
function cloud(r, across, down) {
  const G = Float32Array.from({ length: (across + 1) * (down + 1) }, () => r() + r() - 1), g = (i, j) => G[j * (across + 1) + i];
  return (u, v) => {
    const x = u * across, y = v * down, i = Math.min(across - 1, x | 0), j = Math.min(down - 1, y | 0), a = smooth(x - i), b = smooth(y - j);
    return (g(i, j) * (1 - a) + g(i + 1, j) * a) * (1 - b) + (g(i, j + 1) * (1 - a) + g(i + 1, j + 1) * a) * b;
  };
}
const plane = (f) => Float32Array.from({ length: N * N }, (_, o) => f(((o % N) + 0.5) / N, (((o / N) | 0) + 0.5) / N));
/** Mean 0, and `reach` standard deviations at 1. */
function even(A, reach) {
  let m = 0, d = 0;
  for (const v of A) m += v;
  m /= A.length;
  for (const v of A) d += (v - m) ** 2;
  d = Math.sqrt(d / A.length);
  return A.map((v) => Math.max(-1, Math.min(1, (v - m) / (reach * d))));
}

/** The four pictures as opacities 0..1. */
export function paint(seed = 11) {
  const r = random(seed), sway = cloud(r, 3, 3), broad = cloud(r, 3, 5), pulled = cloud(r, 5, 11), dry = cloud(r, 9, 30), worn = cloud(r, 7, 7), frayed = cloud(r, 18, 18);
  // An arm's pull across the canvas: broad, level and long, with only a breath of the dry brush.
  const thick = even(plane((u, v) => { const w = clamp(v + sway(u, v) * 0.12); return broad(u, w) + 0.55 * pulled(u, w) + 0.16 * dry(u, v); }), 2.4);
  const breath = even(plane((u, v) => worn(v, u) + 0.6 * pulled(v, u)), 2.4);
  const inside = (u, v) => Math.min(u, v, 1 - u, 1 - v);
  const pigment = plane((u, v) => 0.9 * (1 - smooth(clamp((inside(u, v) + 0.035 * worn(u, v) + 0.012 * frayed(u, v)) / 0.075)))).map((v, i) => clamp(v + 0.3 * clamp(breath[i] * 0.5 + 0.35)));
  const hung = (u, v, top, foot) => smooth(clamp((Math.min(u - 0.045, 0.955 - u, v - top, foot - v) + 0.03 * worn(u, v) + 0.012 * frayed(u, v) + 0.006 * dry(u, v)) / 0.075 + 0.35));
  const block = plane((u, v) => Math.max(hung(u, v, 0.04, 0.6), 0.72 * hung(u, v, 0.655, 0.965))).map((v, i) => clamp(v * (0.86 + 0.14 * thick[i])));
  return { pigment, light: thick.map((v) => clamp(v)), dark: thick.map((v) => clamp(-v)), block };
}

/** The opacity of each picture, as levels 0..63. */
export function levels(planes = paint()) {
  return Object.fromEntries(NAMES.map((n) => [n, Uint8Array.from(planes[n], (v) => Math.round(v * (LEVELS - 1)))]));
}

export function png(picture) {
  const chunk = (type, data) => { const b = Buffer.concat([Buffer.from(type), data]), o = Buffer.alloc(b.length + 8); o.writeUInt32BE(data.length); b.copy(o, 4); o.writeUInt32BE(crc32(b), b.length + 4); return o; };
  const raw = Buffer.alloc((N + 1) * N), head = Buffer.alloc(13);
  for (let y = 0; y < N; y += 1) raw.set(picture.subarray(y * N, y * N + N), y * (N + 1) + 1);
  head.writeUInt32BE(N, 0); head.writeUInt32BE(N, 4); head.set([8, 3, 0, 0, 0], 8);
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', head), chunk('PLTE', Buffer.alloc(LEVELS * 3)),
    chunk('tRNS', Buffer.from(Array.from({ length: LEVELS }, (_, i) => Math.round((i / (LEVELS - 1)) * 255)))), chunk('IDAT', deflateSync(raw, { level: 9 })), chunk('IEND', Buffer.alloc(0))]);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const planes = levels();
  mkdirSync(APP, { recursive: true });
  for (const n of NAMES) writeFileSync(`${APP}${n}.png`, png(planes[n]));
  writeFileSync(LANDING, `// Written by skills/rothko-surfaces/brush.mjs: the pictures of a Rothko field, the same as mobile/AutoradioLab/assets/brush/. Carried in the code, so that no build\n// can leave them behind and no page asks for them.\nexport const BRUSH = Object.freeze({\n${NAMES.map((n) => `  ${n}: 'data:image/png;base64,${png(planes[n]).toString('base64')}',\n`).join('')}});\n`);
}
