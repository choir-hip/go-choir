// The living Simplex mark, ported from Autoradio's
// mobile/AutoradioKit/Sources/AutoradioKit/SimplexPhysics.swift to pure,
// deterministic TypeScript: continuous n-simplex geometry (d in [1, 5]),
// dimension-gated Givens rotations, staged N-D perspective, two gently bowed
// arms per vertex (an outer tail -> corner stroke with the open 21% gap and
// an inner corner -> apex/nozzle ray), and the three web modes.
//
// No colour literals live here: the SVG takes its colours from the theme
// tokens in TetraMark.svelte, and the favicon takes them as arguments.

export const SIMPLEX_VIEWBOX = '0 0 512 512';

export type SimplexMode = 'idle' | 'thinking' | 'listening';

export type SimplexVec5 = { x: number; y: number; z: number; w: number; v: number };

export type SimplexSpineSegment = { d: string; energy: number; t0: number; t1: number };

export type SimplexStroke = {
  kind: 'outer' | 'inner' | 'chord' | 'line';
  vertex: number;
  weight: number;
  depth: number;
  halfWidth: number;
  alpha: number;
  d: string;
  bow: number;
  orient: number;
  phase: number;
  seed: number;
  samples: number[];
  spine: SimplexSpineSegment[];
};

export type SimplexFrame = {
  dimension: number;
  energy: number;
  time: number;
  mode: SimplexMode;
  strokes: SimplexStroke[];
};

const TAU = Math.PI * 2;
const PULSE_SIGMA2 = 0.042;
const CENTER_X = 256;
const CENTER_Y = 256;
const MARK_RADIUS = 186;
const IDLE_DIMENSION = 2.8;

const clamp = (value: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, value));

function smoothstep(a: number, b: number, x: number): number {
  if (!(b > a)) return x >= b ? 1 : 0;
  const t = clamp((x - a) / (b - a), 0, 1);
  return t * t * (3 - 2 * t);
}

function gate(x: number): number {
  const c = clamp(x, 0, 1);
  return c * c * (3 - 2 * c);
}

function smootherstep(x: number): number {
  const c = clamp(x, 0, 1);
  return c * c * c * (c * (c * 6 - 15) + 10);
}

const vzero = (): SimplexVec5 => ({ x: 0, y: 0, z: 0, w: 0, v: 0 });
const vadd = (a: SimplexVec5, b: SimplexVec5): SimplexVec5 => ({ x: a.x + b.x, y: a.y + b.y, z: a.z + b.z, w: a.w + b.w, v: a.v + b.v });
const vsub = (a: SimplexVec5, b: SimplexVec5): SimplexVec5 => ({ x: a.x - b.x, y: a.y - b.y, z: a.z - b.z, w: a.w - b.w, v: a.v - b.v });
const vscale = (a: SimplexVec5, k: number): SimplexVec5 => ({ x: a.x * k, y: a.y * k, z: a.z * k, w: a.w * k, v: a.v * k });
const vlerp = (a: SimplexVec5, b: SimplexVec5, t: number): SimplexVec5 => {
  const k = clamp(t, 0, 1);
  return {
    x: a.x + (b.x - a.x) * k,
    y: a.y + (b.y - a.y) * k,
    z: a.z + (b.z - a.z) * k,
    w: a.w + (b.w - a.w) * k,
    v: a.v + (b.v - a.v) * k,
  };
};
const vlength = (a: SimplexVec5): number => Math.hypot(a.x, a.y, a.z, a.w, a.v);

/** Regular n-simplex with circumradius 1 in the first n coordinates, recursively from the 1-simplex. */
export function regularVertices(dimension: number): SimplexVec5[] {
  const clamped = Math.min(5, Math.max(1, Math.trunc(dimension)));
  let verts: number[][] = [[-1], [1]];
  if (clamped >= 2) {
    for (let m = 2; m <= clamped; m += 1) {
      const scale = Math.sqrt(1 - 1 / (m * m));
      const next: number[][] = [];
      for (const old of verts) {
        const row = old.map((value) => value * scale);
        row.push(-1 / m);
        next.push(row);
      }
      const newest = new Array<number>(m).fill(0);
      newest[m - 1] = 1;
      next.push(newest);
      verts = next;
    }
  }
  return verts.map((row) => ({
    x: row.length > 0 ? row[0] : 0,
    y: row.length > 1 ? row[1] : 0,
    z: row.length > 2 ? row[2] : 0,
    w: row.length > 3 ? row[3] : 0,
    v: row.length > 4 ? row[4] : 0,
  }));
}

/** Active vertex count for continuous dimension d in [1, 5] (d = 1 is the 2-vertex line segment). */
export function activeVertexCount(dimension: number): number {
  const clamped = Math.min(5, Math.max(1, dimension));
  const lo = Math.floor(clamped);
  const frac = clamped - lo;
  return frac < 1e-4 ? lo + 1 : Math.min(6, lo + 2);
}

/** Interpolate adjacent integer simplex embeddings with smoothstep; the extra vertex grows out of the centroid. */
export function vertices(dimension: number): SimplexVec5[] {
  const clamped = Math.min(5, Math.max(1, dimension));
  const lo = Math.floor(clamped);
  const frac = clamped - lo;
  const a = regularVertices(lo);
  if (lo >= 5 || frac < 1e-5) return a;
  const b = regularVertices(lo + 1);
  const s = frac * frac * (3 - 2 * frac);
  let centroid = vzero();
  for (const vertex of a) centroid = vadd(centroid, vertex);
  centroid = vscale(centroid, 1 / a.length);
  const out: SimplexVec5[] = [];
  for (let i = 0; i < a.length && i < b.length; i += 1) out.push(vlerp(a[i], b[i], s));
  for (let i = a.length; i < b.length; i += 1) out.push(vlerp(centroid, b[i], s));
  return out;
}

/** Per-vertex weight for fractional d: the grown vertex fades in with the same smoothstep as its position. */
export function vertexWeights(dimension: number, count: number): number[] {
  const clamped = Math.min(5, Math.max(1, dimension));
  const lo = Math.floor(clamped);
  const frac = clamped - lo;
  const grown = frac * frac * (3 - 2 * frac);
  const out = new Array<number>(count).fill(1);
  if (lo < 5 && frac >= 1e-5 && count > lo + 1) {
    for (let i = lo + 1; i < count; i += 1) out[i] = grown;
  }
  return out;
}

export function baseVertexCount(dimension: number, total: number): number {
  if (dimension < 3.5) return Math.min(3, total);
  return dimension < 5 ? Math.min(5, total) : total;
}

export function nextVertex(index: number, base: number): number {
  return index < base ? (index + base - 1) % Math.max(1, base) : 0;
}

export function centroid(verts: SimplexVec5[]): SimplexVec5 {
  if (verts.length === 0) return vzero();
  let sum = vzero();
  for (const vertex of verts) sum = vadd(sum, vertex);
  return vscale(sum, 1 / verts.length);
}

/** The outer arm's lifted tail: 79% along the edge at d = 2 (a 21% open gap), lifting off outside the face. */
export function tailPoint(verts: SimplexVec5[], index: number, base: number): SimplexVec5 {
  const a = verts[index];
  if (verts.length === 6) {
    const poly5 = vlerp(a, verts[nextVertex(index, 5)], 0.79);
    const poly6 = vlerp(a, verts[nextVertex(index, 6)], 0.79);
    return vlerp(poly5, poly6, clamp(verts[5].v, 0, 1));
  }
  const cycle = verts.length === 5 ? 5 : base;
  const polygon = vlerp(a, verts[nextVertex(index, cycle)], 0.79);
  if (!(index < 3 && verts.length >= 3 && verts.length <= 5)) return polygon;
  const b = verts[nextVertex(index, 3)];
  const opposite = verts[(index + 1) % 3];
  const outward = vscale(vsub(vscale(vadd(a, b), 0.5), opposite), 1 / 1.5);
  const face = vadd(vlerp(a, b, 0.75), vscale(outward, 0.145));
  return vlerp(face, polygon, verts.length === 5 ? verts[4].w : 0);
}

export function nozzleReach(vertexCount: number): number {
  return vertexCount <= 4 ? 1 : 0.68;
}

export function nozzle(verts: SimplexVec5[], index: number): SimplexVec5 {
  if (verts.length < 4) return centroid(verts);
  if (verts.length === 4) return verts[3];
  const corner = verts[index % verts.length];
  const diagonal = vlerp(corner, verts[(index + 2) % verts.length], nozzleReach(verts.length));
  if (verts.length === 5 && index < 3) return vlerp(verts[3], diagonal, verts[4].w);
  if (verts.length === 6 && index < 5) {
    const prior = vlerp(corner, verts[(index + 2) % 5], nozzleReach(5));
    return vlerp(prior, diagonal, verts[5].v);
  }
  return diagonal;
}

export function screenFlip(p: SimplexVec5): SimplexVec5 {
  return { x: p.x, y: -p.y, z: p.z, w: p.w, v: p.v };
}

/** Dimension-gated rotation: XY always, XZ/YZ past d = 2, XW/ZW past d = 3, XV past d = 4. */
export function rotateGated(
  p: SimplexVec5,
  angles: number[],
  menu: number,
  dimension: number,
  lift: { xz: number; yz: number } = { xz: 0, yz: 0 },
): SimplexVec5 {
  const a = (index: number) => (index < angles.length ? angles[index] : 0);
  const d3 = gate(dimension - 2.02);
  const d4 = gate(dimension - 3.02);
  const d5 = gate(dimension - 4.02);
  let x = p.x;
  let y = p.y;
  let z = p.z;
  let w = p.w;
  let v = p.v;
  const pair = (u: number, t: number, angle: number): [number, number] => {
    if (Math.abs(angle) <= 1e-6) return [u, t];
    const c = Math.cos(angle);
    const s = Math.sin(angle);
    return [u * c - t * s, u * s + t * c];
  };
  if (d4 > 0) {
    [z, w] = pair(z, w, -0.7762795 * d4);
    [y, z] = pair(y, z, -0.6154797 * d4);
    [y, w] = pair(y, w, (Math.PI / 4) * d4);
    [x, w] = pair(x, w, 1.017222 * d4);
  }
  [x, y] = pair(x, y, a(0) + menu);
  if (d3 > 0.001) {
    [x, z] = pair(x, z, a(1) * d3);
    [y, z] = pair(y, z, a(2) * d3);
  }
  if (d4 > 0.001) {
    [x, w] = pair(x, w, a(3) * d4);
    [z, w] = pair(z, w, a(4) * d4);
  }
  if (d5 > 0.001) {
    [x, v] = pair(x, v, a(5) * d5);
  }
  [x, z] = pair(x, z, lift.xz);
  [y, z] = pair(y, z, lift.yz);
  return { x, y, z, w, v };
}

/** Staged N-D perspective projection: the x4, x3, x2 perspectives only open past their dimension gates. */
export function projectStaged(p: SimplexVec5, dimension: number): { x: number; y: number; depth: number } {
  let x0 = p.x;
  let x1 = p.y;
  let x2 = p.z;
  let x3 = p.w;
  const x4 = p.v;
  let depth = 0;
  if (dimension > 3.95) {
    const c = x4 * gate(dimension - 3.95);
    depth += c * 0.42;
    const f = 3.8 / Math.max(1.3, 3.8 - c);
    x0 *= f;
    x1 *= f;
    x2 *= f;
    x3 *= f;
  }
  if (dimension > 2.95) {
    const c = x3 * gate(dimension - 2.95);
    depth += c * 0.48;
    const f = 3.45 / Math.max(1.25, 3.45 - c);
    x0 *= f;
    x1 *= f;
    x2 *= f;
  }
  if (dimension > 1.95) {
    const c = x2 * gate(dimension - 1.95);
    depth += c * 0.65;
    const f = 3.1 / Math.max(1.25, 3.1 - c);
    x0 *= f;
    x1 *= f;
  }
  return { x: x0, y: x1, depth };
}

function modeEnergy(mode: SimplexMode): number {
  if (mode === 'thinking') return 1.55;
  if (mode === 'listening') return 1.0;
  return 0.62;
}

/** Target dimension for a mode at time t: idle breathes around 2.6-3.0, thinking is the 5-cell (4), listening the line (1). */
export function simplexDimensionTarget(mode: SimplexMode, time = 0): number {
  if (mode === 'listening') return 1;
  if (mode === 'thinking') return 4;
  return IDLE_DIMENSION + 0.2 * Math.sin(time * 0.35);
}

function idleAngles(time: number, dimension: number, rest: boolean): { angles: number[]; lift: { xz: number; yz: number } } {
  const cycle = 7.5;
  const hingeDuration = 1.7;
  const cycles = Math.floor(time / cycle);
  const inCycle = time - cycles * cycle;
  const h = !rest && inCycle < hingeDuration ? inCycle / hingeDuration : 0;
  const turn = cycles * (TAU / 3) + (h > 0 ? smootherstep(h) * (TAU / 3) : 0);
  const drift = (t: number) => 0.18 * Math.sin(t * 0.23) + 0.08 * Math.sin(t * 0.11 + 1);
  const angle0 = turn + drift(time);
  const d3 = gate(dimension - 2.02);
  const d4 = gate(dimension - 3.02);
  const d5 = gate(dimension - 4.02);
  const angles = [
    angle0,
    d3 * (0.38 + 0.1 * Math.sin(0.52 * time + 0.4)),
    d3 * (0.34 + 0.1 * Math.cos(0.41 * time + 1.3)),
    d4 * (0.4 + 0.22 * Math.sin(0.43 * time + 0.7)),
    d4 * (0.34 + 0.2 * Math.cos(0.37 * time + 2.0)),
    d5 * (0.1 * Math.sin(0.31 * time)),
  ];
  if (h > 0) {
    const liftAmp = 0.75 * Math.sin(Math.PI * h);
    const startTime = cycles * cycle;
    const hingeAxis = cycles * (TAU / 3) + drift(startTime);
    return {
      angles,
      lift: { xz: -liftAmp * Math.sin(hingeAxis), yz: liftAmp * Math.cos(hingeAxis) },
    };
  }
  return { angles, lift: { xz: 0, yz: 0 } };
}

function thinkingAngles(time: number, dimension: number): number[] {
  const d3 = gate(dimension - 2.02);
  const d4 = gate(dimension - 3.02);
  const d5 = gate(dimension - 4.02);
  return [
    0.22 * Math.sin(time * 0.27) + 0.08 * Math.sin(time * 0.13 + 0.6),
    d3 * (0.38 + 0.1 * Math.sin(0.52 * time + 0.4)),
    d3 * (0.34 + 0.1 * Math.cos(0.41 * time + 1.3)),
    d4 * (0.4 + 0.22 * Math.sin(0.43 * time + 0.7)),
    d4 * (0.34 + 0.2 * Math.cos(0.37 * time + 2.0)),
    d5 * (0.12 + 0.08 * Math.sin(0.31 * time + 0.5)),
  ];
}

export function armSamples(hits: Array<{ u: number; e: number }>): number[] {
  const samples = new Array<number>(8).fill(0);
  for (let k = 0; k < 8; k += 1) {
    const u = k / 7;
    let value = 0;
    for (const hit of hits) {
      const du = u - hit.u;
      value += 2.2 * hit.e * Math.exp(-(du * du) / PULSE_SIGMA2);
    }
    samples[k] = clamp(value, 0, 4.2);
  }
  return samples;
}

type Cubic = { p0: [number, number]; p1: [number, number]; p2: [number, number]; p3: [number, number] };

function cubicPath(cubic: Cubic): string {
  const [x0, y0] = cubic.p0;
  const [x1, y1] = cubic.p1;
  const [x2, y2] = cubic.p2;
  const [x3, y3] = cubic.p3;
  return `M ${x0.toFixed(2)} ${y0.toFixed(2)} C ${x1.toFixed(2)} ${y1.toFixed(2)} ${x2.toFixed(2)} ${y2.toFixed(2)} ${x3.toFixed(2)} ${y3.toFixed(2)}`;
}

function splitCubicAt(cubic: Cubic, t: number): { left: Cubic; right: Cubic } {
  const mix = (a: [number, number], b: [number, number]): [number, number] => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t];
  const p01 = mix(cubic.p0, cubic.p1);
  const p12 = mix(cubic.p1, cubic.p2);
  const p23 = mix(cubic.p2, cubic.p3);
  const p012 = mix(p01, p12);
  const p123 = mix(p12, p23);
  const p0123 = mix(p012, p123);
  return {
    left: { p0: cubic.p0, p1: p01, p2: p012, p3: p0123 },
    right: { p0: p0123, p1: p123, p2: p23, p3: cubic.p3 },
  };
}

function subCubic(cubic: Cubic, t0: number, t1: number): Cubic {
  if (t0 <= 1e-6 && t1 >= 1 - 1e-6) return cubic;
  const a = splitCubicAt(cubic, clamp(t0, 0, 1));
  const u = (t1 - t0) / Math.max(1e-6, 1 - t0);
  const b = splitCubicAt(a.right, clamp(u, 0, 1));
  return b.left;
}

function spineSegments(cubic: Cubic, samples: number[], count: number): SimplexSpineSegment[] {
  const segments: SimplexSpineSegment[] = [];
  for (let i = 0; i < count; i += 1) {
    const t0 = i / count;
    const t1 = (i + 1) / count;
    let energy = 0;
    for (let k = 0; k < samples.length; k += 1) {
      const u = samples.length > 1 ? k / (samples.length - 1) : 0;
      if (u >= t0 - 0.03 && u <= t1 + 0.03) energy = Math.max(energy, samples[k]);
    }
    segments.push({ d: cubicPath(subCubic(cubic, t0, t1)), energy, t0, t1 });
  }
  return segments;
}

function project(
  p: SimplexVec5,
  dimension: number,
  angles: number[],
  lift: { xz: number; yz: number },
  cell: number,
  relief: number,
): { x: number; y: number; depth: number } {
  const view = screenFlip(p);
  view.z = -view.z;
  const rotated = rotateGated(view, angles, 0, dimension, lift);
  const pr = projectStaged(rotated, dimension);
  const scaleFactor = MARK_RADIUS * (1 + 0.1 * cell);
  const drop = 0.135 * relief;
  return {
    x: CENTER_X + pr.x * scaleFactor,
    y: CENTER_Y + (pr.y * (1 + 0.11 * relief) + drop) * scaleFactor,
    depth: pr.depth,
  };
}

type Arm = {
  a: { x: number; y: number };
  b: { x: number; y: number };
  depth: number;
  weight: number;
  kind: 'outer' | 'inner' | 'chord';
  vertex: number;
  hits: Array<{ u: number; e: number }>;
};

function frac(value: number): number {
  return value - Math.floor(value);
}

/** Compute one deterministic frame of the living Simplex. */
export function simplexFrame(
  time: number,
  options: { mode?: SimplexMode; dimension?: number; energy?: number; rest?: boolean } = {},
): SimplexFrame {
  const mode = options.mode || 'idle';
  const rest = Boolean(options.rest);
  const safeTime = Number.isFinite(time) ? time : 0;
  const rawDim = options.dimension !== undefined && Number.isFinite(options.dimension)
    ? options.dimension
    : simplexDimensionTarget(mode, safeTime);
  const dimension = clamp(rawDim, 1, 5);
  const rawEnergy = options.energy !== undefined && Number.isFinite(options.energy)
    ? options.energy
    : modeEnergy(mode);
  const energy = Math.max(0, rawEnergy);
  const cell = smoothstep(3, 4, dimension);
  const relief = smoothstep(2, 2.45, dimension) * (1 - cell);
  let rawAngles: number[];
  let hinge = { xz: 0, yz: 0 };
  if (mode === 'thinking') {
    rawAngles = thinkingAngles(safeTime, dimension);
  } else if (mode === 'listening') {
    rawAngles = [0, 0, 0, 0, 0, 0];
  } else {
    const idle = idleAngles(safeTime, dimension, rest);
    rawAngles = idle.angles;
    hinge = idle.lift;
  }
  const finalAngles = [...rawAngles];
  finalAngles[1] *= 1 - 0.79 * relief - 0.7 * cell;
  finalAngles[2] *= 1 - 0.6 * relief - 0.65 * cell;
  finalAngles[3] *= 1 - 0.65 * cell;
  const lift = { xz: hinge.xz - 0.1 * relief, yz: hinge.yz + 0.045 * relief };
  const allVertices = vertices(dimension);
  const activeCount = Math.max(2, Math.min(allVertices.length, activeVertexCount(dimension)));
  const vs = allVertices.slice(0, activeCount);
  const weights = vertexWeights(dimension, vs.length);
  const baseCount = baseVertexCount(dimension, vs.length);
  const n = vs.length;
  const projectPoint = (p: SimplexVec5) => project(p, dimension, finalAngles, lift, cell, relief);
  const strokePhase = (vertex: number) => safeTime * (0.35 + 0.14 * (vertex % 6)) + vertex * 0.7;

  const arms: Arm[] = [];
  const sixth = n === 6 ? weights[5] : 0;
  const chordCount = sixth > 0.02 ? 2 : 1;
  const triangleGate = n >= 3 ? (dimension < 2 ? weights[2] : 1) : 0;
  const lineWeight = dimension < 2 ? (n >= 3 ? 1 - weights[2] : 1) : 0;

  for (let i = 0; i < n && n >= 3; i += 1) {
    const corner = projectPoint(vs[i]);
    const wi = weights[i] * triangleGate;
    const wOut = i < 3 ? triangleGate : wi * cell;
    if (wOut > 0.02) {
      const tail = projectPoint(tailPoint(vs, i, baseCount));
      const hits: Array<{ u: number; e: number }> = [];
      if (!rest && energy > 0.01) {
        const offset = i * 0.173;
        const progress = frac(safeTime * 0.72 + offset);
        hits.push({ u: progress, e: energy * (0.85 + 0.15 * Math.sin(safeTime * 1.3 + offset * 6.28)) });
        if (mode === 'thinking') hits.push({ u: frac(progress + 0.5), e: energy * 0.55 });
      }
      arms.push({
        a: { x: tail.x, y: tail.y },
        b: { x: corner.x, y: corner.y },
        depth: (tail.depth + corner.depth) * 0.5,
        weight: wOut,
        kind: 'outer',
        vertex: i,
        hits,
      });
    }
    for (let cIdx = 0; cIdx < chordCount; cIdx += 1) {
      const wCh = cIdx > 0 ? wi * sixth : (i < 3 ? wi : wi * cell);
      if (wCh < 0.02) continue;
      const tipPoint = cIdx === 0
        ? nozzle(vs, i)
        : vlerp(vs[i], vs[(i + 2 + cIdx) % n], 0.48);
      const tip = projectPoint(tipPoint);
      const hits: Array<{ u: number; e: number }> = [];
      if (!rest && energy > 0.01) {
        const offset = i * 0.211 + 0.37 + cIdx * 0.29;
        const progress = frac(safeTime * 0.88 + offset);
        hits.push({ u: progress, e: energy * (0.85 + 0.15 * Math.sin(safeTime * 1.15 + offset * 5.7)) });
        if (mode === 'thinking') hits.push({ u: frac(progress + 0.5), e: energy * 0.5 });
      }
      arms.push({
        a: { x: corner.x, y: corner.y },
        b: { x: tip.x, y: tip.y },
        depth: (corner.depth + tip.depth) * 0.5,
        weight: wCh,
        kind: n >= 4 ? 'chord' : 'inner',
        vertex: i,
        hits,
      });
    }
  }
  arms.sort((left, right) => left.depth - right.depth);

  const baseHalf = MARK_RADIUS * 0.134;
  const dimThin = Math.max(0.6, 1 - Math.max(0, dimension - 2) * 0.085);
  const seedBase = 0.37;
  const strokes: SimplexStroke[] = [];
  for (const arm of arms.slice(0, 24)) {
    const depthScale = clamp(0.98 + (0.16 - 0.08 * cell) * arm.depth, 0.56, 1.24);
    const chord = arm.kind === 'chord';
    const chordWidth = 1 - 0.04 * relief + cell * -0.28;
    const chordAlpha = 1 - 0.02 * relief + cell * -0.16;
    const halfWidth = baseHalf * depthScale * dimThin * (chord ? chordWidth : 1) * (0.4 + 0.6 * arm.weight);
    const richness = clamp(0.94 + 0.1 * arm.depth, 0.88, 1);
    const dx = arm.b.x - arm.a.x;
    const dy = arm.b.y - arm.a.y;
    const len = Math.max(1, Math.hypot(dx, dy));
    const stubFade = smoothstep(halfWidth, 3 * halfWidth, len);
    const coverage = arm.kind === 'outer' ? arm.weight * arm.weight : Math.pow(arm.weight, 1.4);
    const baseAlpha = clamp(richness * coverage * (chord ? chordAlpha : 1) * stubFade, 0, 1);
    if (baseAlpha < 0.12) continue;
    let nx = -dy / len;
    let ny = dx / len;
    if (arm.kind === 'outer') {
      const mx = (arm.a.x + arm.b.x) * 0.5 - CENTER_X;
      const my = (arm.a.y + arm.b.y) * 0.5 - CENTER_Y;
      if (nx * mx + ny * my < 0) {
        nx = -nx;
        ny = -ny;
      }
    }
    const sp = strokePhase(arm.vertex);
    const bow = (0.025 + 0.02 * (0.5 + 0.5 * Math.sin(sp * 1.3 + arm.vertex * 1.7 + seedBase * 6.28))) * len;
    const p0: [number, number] = [arm.a.x, arm.a.y];
    const p3: [number, number] = [arm.b.x, arm.b.y];
    const p1: [number, number] = [arm.a.x + dx / 3 + nx * bow, arm.a.y + dy / 3 + ny * bow];
    const p2: [number, number] = [arm.a.x + (dx * 2) / 3 + nx * bow, arm.a.y + (dy * 2) / 3 + ny * bow];
    const cubic: Cubic = { p0, p1, p2, p3 };
    const samples = armSamples(arm.hits);
    strokes.push({
      kind: arm.kind,
      vertex: arm.vertex,
      weight: arm.weight,
      depth: arm.depth,
      halfWidth,
      alpha: baseAlpha,
      d: cubicPath(cubic),
      bow,
      orient: arm.kind === 'outer' ? 1 : -1,
      phase: sp,
      seed: seedBase + arm.vertex * 0.173 + (chord ? 0.071 : 0),
      samples,
      spine: spineSegments(cubic, samples, 4),
    });
  }

  // The 1-simplex: one continuous horizontal standing-wave line segment.
  if (lineWeight > 0.02 && vs.length >= 2) {
    const a = projectPoint(vlerp(vs[0], vs[1], 0.06));
    const b = projectPoint(vlerp(vs[0], vs[1], 0.94));
    const spanX = b.x - a.x;
    const spanY = b.y - a.y;
    const len = Math.max(1, Math.hypot(spanX, spanY));
    const nx = -spanY / len;
    const ny = spanX / len;
    const drive = clamp(0.25 + 0.5 * energy, 0, 1);
    const amp = MARK_RADIUS * (0.075 + 0.3 * drive) * lineWeight;
    const wave = rest ? 0 : Math.sin(safeTime * 3.2);
    const wave2 = rest ? 0 : Math.sin(safeTime * 3.2 + 0.8);
    const p0: [number, number] = [a.x, a.y];
    const p3: [number, number] = [b.x, b.y];
    const p1: [number, number] = [a.x + spanX / 3 + nx * amp * wave, a.y + spanY / 3 + ny * amp * wave];
    const p2: [number, number] = [a.x + (spanX * 2) / 3 - nx * amp * wave2, a.y + (spanY * 2) / 3 - ny * amp * wave2];
    const cubic: Cubic = { p0, p1, p2, p3 };
    const sp = strokePhase(0);
    const samples = new Array<number>(8).fill(0);
    for (let k = 0; k < 8; k += 1) {
      const u = k / 7;
      if (rest) {
        samples[k] = 0;
      } else {
        const swell = 0.5 + 0.5 * Math.sin(3 * Math.PI * u - safeTime * 6 + sp);
        samples[k] = Math.min(4.2, drive * 3.2 * swell * swell * swell * (0.55 + 0.45 * Math.sin(Math.PI * u)));
      }
    }
    const halfWidth = baseHalf * 0.86 * (0.4 + 0.6 * lineWeight) * 1.1;
    strokes.push({
      kind: 'line',
      vertex: 0,
      weight: lineWeight,
      depth: 0,
      halfWidth,
      alpha: clamp(0.94 * lineWeight, 0, 1),
      d: cubicPath(cubic),
      bow: 0,
      orient: 1,
      phase: sp,
      seed: seedBase + 0.31,
      samples,
      spine: spineSegments(cubic, samples, 8),
    });
  }

  return { dimension, energy, time: safeTime, mode, strokes };
}

/** The deterministic static canonical Simplex pose: SSR, prefers-reduced-motion and the favicon. */
export function simplexRestStrokes(): SimplexStroke[] {
  return simplexFrame(0, { mode: 'idle', dimension: IDLE_DIMENSION, energy: 0, rest: true }).strokes;
}

function escapeAttr(value: string): string {
  return String(value).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

/** The favicon: rounded field, dark Pine-Teal feathered halo, Verdigris Simplex strokes and a centre glow/cap. */
export function simplexFaviconSvg(background: string, fill: string): string {
  const bg = escapeAttr(background);
  const fg = escapeAttr(fill);
  const strokes = simplexRestStrokes();
  const halo = strokes
    .map((s) => `<path d="${s.d}" fill="none" stroke="${fg}" stroke-opacity="0.16" stroke-width="${(s.halfWidth * 3.4).toFixed(1)}" stroke-linecap="round" stroke-linejoin="round"/>`)
    .join('');
  const rim = strokes
    .map((s) => `<path d="${s.d}" fill="none" stroke="black" stroke-opacity="0.48" stroke-width="${(s.halfWidth * 2.45).toFixed(1)}" stroke-linecap="round" stroke-linejoin="round"/>`)
    .join('');
  const body = strokes
    .map((s) => `<path d="${s.d}" fill="none" stroke="${fg}" stroke-width="${(s.halfWidth * 1.7).toFixed(1)}" stroke-linecap="round" stroke-linejoin="round"/>`)
    .join('');
  const spine = strokes
    .map((s) => s.spine.map((segment) => {
      const lift = clamp(segment.energy / 4.2, 0, 1);
      return `<path d="${segment.d}" fill="none" stroke="${fg}" stroke-opacity="${(0.3 + 0.6 * lift).toFixed(2)}" stroke-width="${(s.halfWidth * (0.42 + 0.24 * lift)).toFixed(1)}" stroke-linecap="round"/>`;
    }).join(''))
    .join('');
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${SIMPLEX_VIEWBOX}"><rect width="512" height="512" rx="112" fill="${bg}"/><circle cx="256" cy="256" r="150" fill="${fg}" fill-opacity="0.10"/><g class="simplex-halo">${halo}</g><g class="simplex-rim">${rim}</g><g class="simplex-body">${body}</g><g class="simplex-spine">${spine}</g><circle cx="256" cy="256" r="14" fill="${fg}" fill-opacity="0.92"/></svg>`;
}
