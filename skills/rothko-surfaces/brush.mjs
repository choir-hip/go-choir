// Paints the three brush pictures of a Rothko field (C14 of the design system): opacity only, the host gives the colour. `node brush.mjs` writes them for the app and
// for the landing page. Paint lies stroke over stroke on a square that closes on itself, so that two of them side by side show no seam.
import { mkdirSync, writeFileSync } from 'node:fs';
import { deflateSync, crc32 } from 'node:zlib';
import { fileURLToPath } from 'node:url';

export const SIDE = 320, LEVELS = 32, NAMES = ['light', 'dark', 'pigment'];
export const PLACES = ['../../mobile/AutoradioLab/assets/brush/', '../../frontend/src/lib/surface/brush/'].map((p) => fileURLToPath(new URL(p, import.meta.url)));
const N = SIDE;

function random(s) {
  return () => { s |= 0; s = (s + 0x6d2b79f5) | 0; let t = Math.imul(s ^ (s >>> 15), 1 | s); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return ((t ^ (t >>> 14)) >>> 0) / 4294967296; };
}

/** Two planes in -1..1: how thick the paint lies, and how much of the pigment beneath shows. */
export function paint(seed = 7, strokes = 1500) {
  const r = random(seed), g = () => (r() + r() + r() - 1.5) * 1.6;
  const thick = new Float32Array(N * N), shows = new Float32Array(N * N);
  // washes: soft clouds of two sizes
  const wash = (cells) => {
    const G = Float32Array.from({ length: cells * cells }, g), s = (t) => t * t * (3 - 2 * t);
    return (x, y) => {
      const u = (x / N) * cells, v = (y / N) * cells, i = u | 0, j = v | 0, a = s(u - i), b = s(v - j), at = (p, q) => G[(q % cells) * cells + (p % cells)];
      return (at(i, j) * (1 - a) + at(i + 1, j) * a) * (1 - b) + (at(i, j + 1) * (1 - a) + at(i + 1, j + 1) * a) * b;
    };
  };
  const t1 = wash(3), t2 = wash(6), s1 = wash(3), s2 = wash(7);
  for (let y = 0; y < N; y += 1) for (let x = 0; x < N; x += 1) { thick[y * N + x] = t1(x, y) * 0.8 + t2(x, y) * 0.5; shows[y * N + x] = s1(x, y) * 0.8 + s2(x, y) * 0.5; }
  for (let k = 0; k < strokes; k += 1) {
    const late = k / strokes, cx = r() * N, cy = r() * N, long = (26 + r() * 74) * (1 - late * 0.35), broad = (7 + r() * 17) * (1 - late * 0.4);
    const way = r() < 0.62 ? g() * 0.35 : r() < 0.6 ? Math.PI / 2 + g() * 0.4 : r() * Math.PI, c = Math.cos(way), s = Math.sin(way), bend = g() * 0.004;
    const v = g(), w = g(), load = 0.1 + r() * 0.26, dry = 0.2 + r() * 0.8;
    const bristle = Float32Array.from({ length: Math.ceil(broad * 2) + 2 }, () => 0.35 + 0.65 * r()), reach = Math.ceil(long + broad);
    for (let y = Math.floor(cy - reach); y < cy + reach; y += 1) for (let x = Math.floor(cx - reach); x < cx + reach; x += 1) {
      const dx = x - cx, dy = y - cy, p = dx * c + dy * s, q = -dx * s + dy * c + bend * p * p;
      if (p < -long || p > long || q < -broad || q > broad) continue;
      const t = (p + long) / (2 * long), h = q + broad, i = h | 0, hair = bristle[i] * (1 - h + i) + bristle[i + 1] * (h - i);
      const press = Math.min(1, t * 6) * Math.min(1, (1 - t) * 2.2);
      const a = load * Math.min(1, (1 - Math.abs(q) / broad) * 2.6) * press * (1 - dry * t * (1 - hair)) * (0.55 + 0.45 * hair);
      const o = (((y % N) + N) % N) * N + (((x % N) + N) % N);
      thick[o] += (v - thick[o]) * a; shows[o] += (w - shows[o]) * a;
    }
  }
  for (const A of [thick, shows]) {
    let m = 0, d = 0;
    for (const x of A) m += x;
    m /= A.length;
    for (const x of A) d += (x - m) ** 2;
    d = Math.sqrt(d / A.length);
    for (let i = 0; i < A.length; i += 1) A[i] = Math.max(-1, Math.min(1, (A[i] - m) / (2.3 * d)));
  }
  return { thick, shows };
}

/** The opacity of each picture, as levels 0..31. */
export function levels({ thick, shows } = paint()) {
  const of = (f) => Uint8Array.from({ length: N * N }, (_, o) => Math.round(Math.max(0, Math.min(1, f(o))) * (LEVELS - 1)));
  return { light: of((o) => thick[o]), dark: of((o) => -thick[o]), pigment: of((o) => ((shows[o] + 1) / 2 - 0.35) / 0.65) };
}

function png(plane) {
  const chunk = (type, data) => { const b = Buffer.concat([Buffer.from(type), data]), o = Buffer.alloc(b.length + 8); o.writeUInt32BE(data.length); b.copy(o, 4); o.writeUInt32BE(crc32(b), b.length + 4); return o; };
  const raw = Buffer.alloc((N + 1) * N), head = Buffer.alloc(13);
  for (let y = 0; y < N; y += 1) raw.set(plane.subarray(y * N, y * N + N), y * (N + 1) + 1);
  head.writeUInt32BE(N, 0); head.writeUInt32BE(N, 4); head.set([8, 3, 0, 0, 0], 8);
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', head), chunk('PLTE', Buffer.alloc(LEVELS * 3)),
    chunk('tRNS', Buffer.from(Array.from({ length: LEVELS }, (_, i) => Math.round((i / (LEVELS - 1)) * 255)))), chunk('IDAT', deflateSync(raw, { level: 9 })), chunk('IEND', Buffer.alloc(0))]);
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const planes = levels();
  for (const place of PLACES) { mkdirSync(place, { recursive: true }); for (const n of NAMES) writeFileSync(`${place}${n}.png`, png(planes[n])); }
}
