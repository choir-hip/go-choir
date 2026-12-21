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
  const featherPx = clamp(
    Number.isFinite(spec.featherPx) ? spec.featherPx : clamp(minDim * 0.06, 1.25, 24),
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
  const insetPx = Math.min(featherMaxPx + ampMax + 0.5, Math.max(0, minDim * 0.42));
  const innerHalfW = Math.max(0.5, width / 2 - insetPx);
  const innerHalfH = Math.max(0.5, height / 2 - insetPx);
  const cornerRadiiNorm = Array.isArray(spec.cornerRadiiNorm) && spec.cornerRadiiNorm.length === 4
    ? spec.cornerRadiiNorm
    : [0.2, 0.2, 0.2, 0.2];
  const cornerRadiiPx = cornerRadiiNorm.map((v) => clamp(Number(v) || 0, 0, 0.95) * Math.min(innerHalfW, innerHalfH));
  return {
    ...spec,
    width,
    height,
    minDim,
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
  const hx = g.innerHalfW;
  const hy = g.innerHalfH;
  const radii = g.cornerRadiiPx;
  const raw = [];

  if (g.shape === 'seal') {
    const count = Math.max(16, samplesPerEdge * 4);
    for (let i = 0; i < count; i += 1) {
      const a = (i / count) * TAU - Math.PI / 2;
      const ca = Math.cos(a);
      const sa = Math.sin(a);
      const x = cx + hx * ca;
      const y = cy + hy * sa;
      let nx = ca / hx;
      let ny = sa / hy;
      const len = Math.hypot(nx, ny) || 1;
      nx /= len;
      ny /= len;
      raw.push({ x, y, nx, ny });
    }
  } else {
    const [rTL, rTR, rBR, rBL] = radii;
    const arcCount = Math.max(3, Math.round(samplesPerEdge / 2));
    const addLine = (x0, y0, x1, y1, nx, ny, count) => {
      for (let i = 0; i < count; i += 1) {
        const t = count === 1 ? 0.5 : i / count;
        raw.push({ x: x0 + (x1 - x0) * t, y: y0 + (y1 - y0) * t, nx, ny });
      }
    };
    const addArc = (ox, oy, r, a0, a1) => {
      if (r <= 0.01) {
        raw.push({ x: ox, y: oy, nx: Math.cos((a0 + a1) / 2), ny: Math.sin((a0 + a1) / 2) });
        return;
      }
      for (let i = 0; i < arcCount; i += 1) {
        const t = i / arcCount;
        const a = a0 + (a1 - a0) * t;
        const nx = Math.cos(a);
        const ny = Math.sin(a);
        raw.push({ x: ox + r * nx, y: oy + r * ny, nx, ny });
      }
    };
    // Top edge (left -> right)
    addLine(cx - hx + rTL, cy - hy, cx + hx - rTR, cy - hy, 0, -1, samplesPerEdge);
    addArc(cx + hx - rTR, cy - hy + rTR, rTR, -Math.PI / 2, 0);
    // Right edge (top -> bottom)
    addLine(cx + hx, cy - hy + rTR, cx + hx, cy + hy - rBR, 1, 0, samplesPerEdge);
    addArc(cx + hx - rBR, cy + hy - rBR, rBR, 0, Math.PI / 2);
    // Bottom edge (right -> left)
    addLine(cx + hx - rBR, cy + hy, cx - hx + rBL, cy + hy, 0, 1, samplesPerEdge);
    addArc(cx - hx + rBL, cy + hy - rBL, rBL, Math.PI / 2, Math.PI);
    // Left edge (bottom -> top)
    addLine(cx - hx, cy + hy - rBL, cx - hx, cy - hy + rTL, -1, 0, samplesPerEdge);
    addArc(cx - hx + rTL, cy - hy + rTL, rTL, Math.PI, (3 * Math.PI) / 2);
  }

  const points = [];
  for (let i = 0; i < raw.length; i += 1) {
    const p = raw[i];
    const u = (p.x - cx) / hx;
    const v = (p.y - cy) / hy;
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
  const samplesPerEdge = Math.max(4, Math.round(options.samplesPerEdge ?? 12));
  const precision = options.precision ?? 2;
  const points = traceBoundaryPoints(g, samplesPerEdge);
  const path = closedCatmullRomPath(points, precision);
  const blur = Math.max(0.3, g.featherPx * (options.blurScale ?? 0.24));
  const dispScale = clamp(g.featherPx * 0.85, 1.4, 9.5);
  const digest = typeof g.digest === 'string' && g.digest ? g.digest.slice(0, 8) : 'field';
  const seedNum = Number.isFinite(g.seed) ? (g.seed % 997) + 1 : 17;
  const filterId = `${FEATHER_FILTER_PREFIX}${digest}`;
  // Anisotropic horizontal bristle-drag turbulence + displacement + dry-brush veil blur
  // breaks up the straight spine into fine Rothko brush fibers instead of smooth waves.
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
