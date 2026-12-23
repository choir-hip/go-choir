// Pure 2D aspect-aware Rothko field SDF, SVG organic path / mask generator and bounded LRU cache.

import { clamp } from './digest.js';

const TAU = Math.PI * 2;

export const FEATHER_FILTER_PREFIX = 'rothko-feather-';

/** Compute the canonical derived geometry for a raw or prepared field spec. */
export function resolveFieldGeometry(spec = {}) {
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
  const ampMax = harmonics.reduce((sum, h) => sum + Math.abs(Number(h.amp) || 0), 0);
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
  const cornerRadiiPx = cornerRadiiNorm.map((v) => clamp(Number(v) || 0, 0, 0.95) * Math.min(innerHalfW, innerHalfH));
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

function harmonicDisplacement(u, v, harmonics) {
  let disp = 0;
  for (let i = 0; i < harmonics.length; i += 1) {
    const h = harmonics[i];
    if (!h) continue;
    disp += (Number(h.amp) || 0) * Math.sin(TAU * ((Number(h.fx) || 0) * u + (Number(h.fy) || 0) * v) + (Number(h.phase) || 0));
  }
  return disp;
}

function boxPartSDF(qx, qy, g, radii) {
  let r;
  if (qx < 0) r = qy < 0 ? radii[0] : radii[3];
  else r = qy < 0 ? radii[1] : radii[2];
  const ax = Math.abs(qx);
  const ay = Math.abs(qy);
  const bx = g.innerHalfW - r;
  const by = g.innerHalfH - r;
  const ddx = ax - bx;
  const ddy = ay - by;
  const ox = Math.max(ddx, 0);
  const oy = Math.max(ddy, 0);
  const outside = Math.sqrt(ox * ox + oy * oy);
  const inside = Math.min(Math.max(ddx, ddy), 0);
  return outside === 0 && inside === 0 ? -r : outside + inside - r;
}

/**
 * Signed distance (pixels, negative inside, positive outside) to the Rothko field.
 * Aspect-ratio aware: harmonics live in normalized inner coordinates so wide, square
 * and tall fields keep the same feather margin inside their bounds.
 */
export function evalRothkoFieldSDF(px, py, fieldSpec) {
  const g = resolveFieldGeometry(fieldSpec);
  const qx = px - g.width / 2;
  const qy = py - g.height / 2;
  const u = qx / g.innerHalfW;
  const v = qy / g.innerHalfH;
  const disp = harmonicDisplacement(u, v, g.harmonics);
  if (g.shape === 'seal') {
    const k = Math.sqrt(u * u + v * v);
    return (k - 1) * Math.min(g.innerHalfW, g.innerHalfH) - disp;
  }
  return boxPartSDF(qx, qy, g, g.cornerRadiiPx) - disp;
}

/** Feathered coverage alpha in [0, 1] (1 inside, 0 outside / at the bounding box edge). */
export function evalRothkoFieldAlpha(px, py, fieldSpec) {
  const g = resolveFieldGeometry(fieldSpec);
  const qx = px - g.width / 2;
  const qy = py - g.height / 2;
  const u = qx / g.innerHalfW;
  const v = qy / g.innerHalfH;
  const sdf = evalRothkoFieldSDF(px, py, g);
  const bleed = g.bleed || {};
  const bx = u >= 0 ? (bleed.right ?? 0) : (bleed.left ?? 0);
  const by = v >= 0 ? (bleed.bottom ?? 0) : (bleed.top ?? 0);
  const featherLocal = g.featherPx * Math.max(0.25, 1 + 0.5 * bx * Math.abs(u) + 0.2 * by * Math.abs(v));
  const t = clamp((sdf + featherLocal) / (2 * featherLocal), 0, 1);
  return 1 - t * t * (3 - 2 * t);
}

/**
 * Sample a regular grid of alphas (used by benchmarks/tests).
 * step is a pixel step number or { cols, rows } for an exact grid shape.
 */
export function sampleRothkoFieldGrid(fieldSpec, step = 4) {
  const g = resolveFieldGeometry(fieldSpec);
  const exact = step && typeof step === 'object';
  const cols = exact ? Math.max(1, Math.round(step.cols)) : Math.max(1, Math.round(g.width / step));
  const rows = exact ? Math.max(1, Math.round(step.rows)) : Math.max(1, Math.round(g.height / step));
  const alphas = new Float32Array(cols * rows);
  let sum = 0;
  let covered = 0;
  for (let row = 0; row < rows; row += 1) {
    const py = (row + 0.5) * (g.height / rows);
    for (let col = 0; col < cols; col += 1) {
      const px = (col + 0.5) * (g.width / cols);
      const a = evalRothkoFieldAlpha(px, py, g);
      alphas[row * cols + col] = a;
      sum += a;
      if (a > 0.5) covered += 1;
    }
  }
  return { cols, rows, alphas, coverage: covered / (cols * rows), meanAlpha: sum / (cols * rows) };
}

function fmt(n, precision = 2) {
  const s = Number(n).toFixed(precision);
  return s.replace(/\.?0+$/, '') || '0';
}

/** Trace organic boundary points in pixel space (outward normals included). */
function traceBoundaryPoints(g, samplesPerEdge) {
  const cx = g.width / 2;
  const cy = g.height / 2;
  const W = g.width;
  const H = g.height;
  const s = g.insetPx;
  const co = Array.isArray(g.cornerOffsets) && g.cornerOffsets.length === 4
    ? g.cornerOffsets
    : [{ dx: 0, dy: 0 }, { dx: 0, dy: 0 }, { dx: 0, dy: 0 }, { dx: 0, dy: 0 }];
  const radii = g.cornerRadiiPx;
  const raw = [];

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

  const points = [];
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

function closedCatmullRomPath(points, precision = 2) {
  const n = points.length;
  if (n < 3) return '';
  let d = `M${fmt(points[0].x, precision)} ${fmt(points[0].y, precision)}`;
  for (let i = 0; i < n; i += 1) {
    const p0 = points[(i - 1 + n) % n];
    const p1 = points[i];
    const p2 = points[(i + 1) % n];
    const p3 = points[(i + 2) % n];
    const c1x = p1.x + (p2.x - p0.x) / 6;
    const c1y = p1.y + (p2.y - p0.y) / 6;
    const c2x = p2.x - (p3.x - p1.x) / 6;
    const c2y = p2.y - (p3.y - p1.y) / 6;
    d += `C${fmt(c1x, precision)} ${fmt(c1y, precision)} ${fmt(c2x, precision)} ${fmt(c2y, precision)} ${fmt(p2.x, precision)} ${fmt(p2.y, precision)}`;
  }
  return `${d}Z`;
}

/**
 * Generate an organic closed SVG path + feather filter definition for the field.
 * Returns { path, d, filterId, filterDef, width, height, svg }.
 */
export function generateRothkoFieldPath(fieldSpec, options = {}) {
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
  // Anisotropic horizontal bristle-drag turbulence + displacement + crisp edge blur breaks the
  // spine into fine painterly brush fibers instead of a soft featureless blur.
  const filterDef =
    `<filter id="${filterId}" x="-22%" y="-22%" width="144%" height="144%" color-interpolation-filters="sRGB">` +
    `<feTurbulence type="fractalNoise" baseFrequency="0.022 0.26" numOctaves="3" seed="${seedNum}" result="bristle"/>` +
    `<feDisplacementMap in="SourceGraphic" in2="bristle" scale="${fmt(dispScale, 2)}" xChannelSelector="R" yChannelSelector="G" result="dragged"/>` +
    `<feGaussianBlur in="dragged" stdDeviation="${fmt(blur, 2)}"/></filter>`;
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" width="${fmt(g.width, 2)}" height="${fmt(g.height, 2)}" ` +
    `viewBox="0 0 ${fmt(g.width, 2)} ${fmt(g.height, 2)}"><defs>${filterDef}</defs>` +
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
export function generateRothkoUndercoatPath(fieldSpec, options = {}) {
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

/**
 * Generate a lightweight SVG data-URI mask for CSS mask-image (images, video, containers).
 * Returns { svg, dataUri, cssMaskImage, cssMask, width, height, path, filterId }.
 */
export function generateRothkoMaskSVG(fieldSpec, options = {}) {
  const g = resolveFieldGeometry(fieldSpec);
  const precision = options.precision ?? 1;
  const samplesPerEdge = Math.max(4, Math.round(options.samplesPerEdge ?? 10));
  const traced = generateRothkoFieldPath(g, { samplesPerEdge, precision, blurScale: options.blurScale });
  const svg = traced.svg;
  const dataUri = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
  const cssMaskImage = `url("${dataUri}")`;
  return {
    svg,
    dataUri,
    cssMaskImage,
    cssMask: cssMaskImage,
    width: g.width,
    height: g.height,
    path: traced.path,
    filterId: traced.filterId,
  };
}

/** Quantize a dimension into stable cache buckets. */
export function quantizeFieldDimension(value, step = 8) {
  const s = Math.max(1, step);
  return Math.max(1, Math.round(value / s) * s);
}

/** Stable cache key for (digestHex, quantizedW, quantizedH, gamutKey). */
export function makeFieldCacheKey(digestHex, width, height, gamutKey = '', step = 8) {
  const qw = quantizeFieldDimension(width, step);
  const qh = quantizeFieldDimension(height, step);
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
