// The Rothko field's contour and coats (docs/design/rothko-field-visual-surface-2026-12-21.md, sections 3 and 4).
// Pure, no DOM. `mobile/AutoradioLab/rothko-field.ts` carries a port; frontend/tests/rothko-field.test.mjs holds the two byte for byte.

import { clamp, createPrng, fieldSeed } from './digest.js';

/** One random stream per (field, coat, side, feature), so no two edges and no two coats move together. */
function stream(seed, coat, side, feature) {
  return createPrng((seed ^ Math.imul(coat * 64 + side * 8 + feature + 1, 0x9e3779b1)) >>> 0);
}

const smooth = (t) => t * t * (3 - 2 * t);

/** Value noise in [-1, 1] on irregular knots. Knots are drawn in order from 0, so a longer side keeps the noise it had. */
function raggedNoise(rng, length, wave) {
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
function paintSide(seed, coat, side, length, span) {
  let rng = stream(seed, coat, side, 0);
  const pulls = [];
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
  const octaves = DECKLE.map(([wave, weight], i) => [raggedNoise(stream(seed, coat, side, 1 + i), length, wave * fine), weight]);
  const wet = raggedNoise(stream(seed, coat, side, 5), length, 120 * fine);
  rng = stream(seed, coat, side, 6);
  const incidents = [];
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
export function rothkoContour(seed, box, { coat = 0, amp, loose = 1, step = 4.5, keep = false }) {
  const [x0, y0, x1, y1] = box;
  const span = clamp(Math.min(x1 - x0, y1 - y0) * 1.1, 34, 170);
  const crng = stream(seed, coat, 4, 0);
  const corners = [[x0, y0, -1, -1], [x1, y0, 1, -1], [x1, y1, 1, 1], [x0, y1, -1, 1]].map(([x, y, sx, sy]) => ({
    x: x + sx * crng() * 1.5 * amp,
    y: y + sy * crng() * 1.5 * amp,
    worn: (0.7 + crng() * crng() * 3) * amp,
  }));
  const points = [];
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
export function contourPath(points) {
  const tenth = (n) => (n / 10).toString();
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
export function fieldBrush(width, height) {
  const m = Math.min(width, height);
  // A piece as large as a window lies over other work: its projection draws in, so it does not cover the title of the window behind it.
  const near = 1 - 0.5 * clamp((m - 320) / 160, 0, 1);
  return { amp: clamp(m * 0.028, 1.5, 4.8) * near, reach: clamp(m * 0.11, 5, 22) * near };
}

// Far to near: [colour role, reach, looseness, opacity]. Every coat has a contour of its own, so no two edges coincide.
const PROJECTION = [
  ['undercoat', 0.95, 1.9, 0.08],
  ['undercoat', 0.72, 1.7, 0.1],
  ['undercoat', 0.52, 1.5, 0.13],
  ['halo', 0.38, 1.4, 0.16],
];
const RIM = [
  ['body', 0.28, 1.7, 0.16],
  ['body', 0.19, 1.5, 0.26],
  ['body', 0.11, 1.3, 0.38],
  ['body', 0.05, 1.15, 0.55],
];
/** Coats that lie together laid as one, at their mean reach and joint opacity, with the contour of the innermost (tier T1, design system section 3). `at` is the first one's place. */
const merged = (list, at) => {
  const sum = list.reduce((s, c) => s + c[3], 0), last = list[list.length - 1];
  return { coat: at + list.length, role: last[0], far: list.reduce((s, c) => s + c[1] * c[3], 0) / sum, loose: last[2], opacity: 1 - list.reduce((p, c) => p * (1 - c[3]), 1) };
};
const FAR = merged(PROJECTION.slice(0, 2), 0), NEAR = merged(PROJECTION.slice(2), 2), EDGE = merged(RIM, 4);

/**
 * A field for a box of `width` by `height` points: the coats, bottom first, in a drawing `bleed` points larger on every side.
 * The body covers the box (except the worn corners); rim and projection lie outside it. At tier 1 (a slow machine) the same body on three coats in place of eight, and no scumble.
 */
export function rothkoGround(content, width, height, { identity, tier = 2 } = {}) {
  const w = Math.max(8, width);
  const h = Math.max(8, height);
  const seed = fieldSeed(content, identity);
  const { amp, reach } = fieldBrush(w, h);
  const bleed = Math.ceil(reach + amp * 4.4);
  const step = clamp((w + h) / 200, 3.5, 9);
  const around = (grow) => [bleed - grow, bleed - grow, bleed + w + grow, bleed + h + grow];
  const coats = [];
  const lay = (role, opacity, box, opts) => coats.push({ role, opacity, d: contourPath(rothkoContour(seed, box, { coat: coats.length + 1, amp, ...opts })) });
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

/** The mask of a picture: the field's rim and body in white, drawn just inside the picture's own box. */
export function rothkoMask(content, width, height) {
  const { amp, reach } = fieldBrush(width, height);
  const inset = Math.ceil(reach * 0.28 + amp * 3);
  const seed = fieldSeed(content);
  const paths = [...RIM, ['body', 0, 1, 1]].map(([, far, loose, opacity], i) => {
    const grow = reach * far;
    const box = [inset - grow, inset - grow, width - inset + grow, height - inset + grow];
    return `<path fill="#fff" fill-opacity="${opacity}" d="${contourPath(rothkoContour(seed, box, { coat: i + 1, amp, loose }))}"/>`;
  });
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}" preserveAspectRatio="none">${paths.join('')}</svg>`;
  return `url("data:image/svg+xml,${encodeURIComponent(svg)}")`;
}

/** A field is painted for its box rounded up to 4 points, as in the app: rounding down would leave the box partly bare. */
export function quantizeFieldDimension(value) {
  return Math.max(4, Math.ceil(value / 4) * 4);
}

/** Stable cache key for (digestHex, quantizedW, quantizedH, gamutKey). */
export function makeFieldCacheKey(digestHex, width, height, gamutKey = '') {
  const qw = quantizeFieldDimension(width);
  const qh = quantizeFieldDimension(height);
  const gk = typeof gamutKey === 'string' ? gamutKey : JSON.stringify(gamutKey ?? '');
  return `${digestHex}:${qw}x${qh}:${gk}`;
}

/** Bounded LRU cache with simple hit/miss/eviction stats. */
export function createFieldCache({ maxEntries = 128 } = {}) {
  const limit = Math.max(1, Math.floor(maxEntries) || 1);
  const map = new Map();
  const stats = { hits: 0, misses: 0, evictions: 0, sets: 0 };

  const cache = {
    maxEntries: limit,
    get(key) {
      if (!map.has(key)) {
        stats.misses += 1;
        return undefined;
      }
      const value = map.get(key);
      map.delete(key);
      map.set(key, value);
      stats.hits += 1;
      return value;
    },
    peek(key) {
      return map.get(key);
    },
    has(key) {
      return map.has(key);
    },
    set(key, value) {
      if (map.has(key)) map.delete(key);
      map.set(key, value);
      stats.sets += 1;
      while (map.size > limit) {
        const oldest = map.keys().next().value;
        map.delete(oldest);
        stats.evictions += 1;
      }
      return cache;
    },
    getOrCompute(key, compute) {
      if (map.has(key)) {
        const value = map.get(key);
        map.delete(key);
        map.set(key, value);
        stats.hits += 1;
        return value;
      }
      stats.misses += 1;
      const value = compute(key);
      if (map.has(key)) map.delete(key);
      map.set(key, value);
      stats.sets += 1;
      while (map.size > limit) {
        const oldest = map.keys().next().value;
        map.delete(oldest);
        stats.evictions += 1;
      }
      return value;
    },
    delete(key) {
      return map.delete(key);
    },
    clear() {
      map.clear();
    },
    keys() {
      return [...map.keys()];
    },
    resetStats() {
      stats.hits = 0;
      stats.misses = 0;
      stats.evictions = 0;
      stats.sets = 0;
    },
    get size() {
      return map.size;
    },
    get stats() {
      return { ...stats, size: map.size, maxEntries: limit };
    },
  };
  return cache;
}
