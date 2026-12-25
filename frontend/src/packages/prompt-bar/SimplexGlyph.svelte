<!--
  SimplexGlyph — the living Simplex mark for the prompt bar's desk button.

  Self-contained inside the prompt-bar package (a package may import only
  its own files, svelte and ../../lib/app-sdk): the same continuous n-simplex
  geometry, open-gap bowed arms, staged projection and bound peristaltic
  pulses as lib/simplex.ts, sized for the 20px desk glyph. Reduced motion
  freezes at the deterministic canonical pose; unmount cancels the RAF.
-->
<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { onDocumentEvent } from '../../lib/app-sdk';

  export let mode: 'idle' | 'thinking' | 'listening' = 'idle';

  type V5 = { x: number; y: number; z: number; w: number; v: number };
  type Stroke = {
    kind: string;
    vertex: number;
    half: number;
    alpha: number;
    d: string;
    spine: Array<{ d: string; energy: number }>;
  };

  const TAU = Math.PI * 2;
  const CENTER = 256;
  const RADIUS = 186;

  const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));
  function smoothstep(a: number, b: number, x: number): number {
    if (!(b > a)) return x >= b ? 1 : 0;
    const t = clamp((x - a) / (b - a), 0, 1);
    return t * t * (3 - 2 * t);
  }
  const gate = (x: number) => { const c = clamp(x, 0, 1); return c * c * (3 - 2 * c); };
  const vlerp = (a: V5, b: V5, t: number): V5 => {
    const k = clamp(t, 0, 1);
    return { x: a.x + (b.x - a.x) * k, y: a.y + (b.y - a.y) * k, z: a.z + (b.z - a.z) * k, w: a.w + (b.w - a.w) * k, v: a.v + (b.v - a.v) * k };
  };
  const vadd = (a: V5, b: V5): V5 => ({ x: a.x + b.x, y: a.y + b.y, z: a.z + b.z, w: a.w + b.w, v: a.v + b.v });
  const vsub = (a: V5, b: V5): V5 => ({ x: a.x - b.x, y: a.y - b.y, z: a.z - b.z, w: a.w - b.w, v: a.v - b.v });
  const vscale = (a: V5, k: number): V5 => ({ x: a.x * k, y: a.y * k, z: a.z * k, w: a.w * k, v: a.v * k });
  const vzero = (): V5 => ({ x: 0, y: 0, z: 0, w: 0, v: 0 });

  function regularVertices(dimension: number): V5[] {
    const clamped = Math.min(5, Math.max(1, Math.trunc(dimension)));
    let verts: number[][] = [[-1], [1]];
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
    return verts.map((row) => ({
      x: row.length > 0 ? row[0] : 0,
      y: row.length > 1 ? row[1] : 0,
      z: row.length > 2 ? row[2] : 0,
      w: row.length > 3 ? row[3] : 0,
      v: row.length > 4 ? row[4] : 0,
    }));
  }

  function activeVertexCount(dimension: number): number {
    const clamped = Math.min(5, Math.max(1, dimension));
    const lo = Math.floor(clamped);
    const frac = clamped - lo;
    return frac < 1e-4 ? lo + 1 : Math.min(6, lo + 2);
  }

  function vertices(dimension: number): V5[] {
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
    const out: V5[] = [];
    for (let i = 0; i < a.length && i < b.length; i += 1) out.push(vlerp(a[i], b[i], s));
    for (let i = a.length; i < b.length; i += 1) out.push(vlerp(centroid, b[i], s));
    return out;
  }

  function vertexWeights(dimension: number, count: number): number[] {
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

  const baseVertexCount = (d: number, total: number) => (d < 3.5 ? Math.min(3, total) : d < 5 ? Math.min(5, total) : total);
  const nextVertex = (i: number, base: number) => (i < base ? (i + base - 1) % Math.max(1, base) : 0);
  function centroid(verts: V5[]): V5 {
    if (verts.length === 0) return vzero();
    let sum = vzero();
    for (const vertex of verts) sum = vadd(sum, vertex);
    return vscale(sum, 1 / verts.length);
  }

  function tailPoint(verts: V5[], index: number, base: number): V5 {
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

  function nozzle(verts: V5[], index: number): V5 {
    if (verts.length < 4) return centroid(verts);
    if (verts.length === 4) return verts[3];
    const corner = verts[index % verts.length];
    const reach = verts.length <= 4 ? 1 : 0.68;
    const diagonal = vlerp(corner, verts[(index + 2) % verts.length], reach);
    if (verts.length === 5 && index < 3) return vlerp(verts[3], diagonal, verts[4].w);
    if (verts.length === 6 && index < 5) {
      const prior = vlerp(corner, verts[(index + 2) % 5], 0.68);
      return vlerp(prior, diagonal, verts[5].v);
    }
    return diagonal;
  }

  function rotateGated(p: V5, angles: number[], dimension: number, lift: { xz: number; yz: number }): V5 {
    const a = (i: number) => angles[i] || 0;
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
    [x, y] = pair(x, y, a(0));
    if (d3 > 0.001) {
      [x, z] = pair(x, z, a(1) * d3);
      [y, z] = pair(y, z, a(2) * d3);
    }
    if (d4 > 0.001) {
      [x, w] = pair(x, w, a(3) * d4);
      [z, w] = pair(z, w, a(4) * d4);
    }
    if (d5 > 0.001) [x, v] = pair(x, v, a(5) * d5);
    [x, z] = pair(x, z, lift.xz);
    [y, z] = pair(y, z, lift.yz);
    return { x, y, z, w, v };
  }

  function projectStaged(p: V5, dimension: number): { x: number; y: number; depth: number } {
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
      x0 *= f; x1 *= f; x2 *= f; x3 *= f;
    }
    if (dimension > 2.95) {
      const c = x3 * gate(dimension - 2.95);
      depth += c * 0.48;
      const f = 3.45 / Math.max(1.25, 3.45 - c);
      x0 *= f; x1 *= f; x2 *= f;
    }
    if (dimension > 1.95) {
      const c = x2 * gate(dimension - 1.95);
      depth += c * 0.65;
      const f = 3.1 / Math.max(1.25, 3.1 - c);
      x0 *= f; x1 *= f;
    }
    return { x: x0, y: x1, depth };
  }

  type Cubic = { p0: [number, number]; p1: [number, number]; p2: [number, number]; p3: [number, number] };
  const cubicPath = (c: Cubic) => `M ${c.p0[0].toFixed(2)} ${c.p0[1].toFixed(2)} C ${c.p1[0].toFixed(2)} ${c.p1[1].toFixed(2)} ${c.p2[0].toFixed(2)} ${c.p2[1].toFixed(2)} ${c.p3[0].toFixed(2)} ${c.p3[1].toFixed(2)}`;
  function splitCubicAt(c: Cubic, t: number): { left: Cubic; right: Cubic } {
    const mix = (a: [number, number], b: [number, number]): [number, number] => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t];
    const p01 = mix(c.p0, c.p1);
    const p12 = mix(c.p1, c.p2);
    const p23 = mix(c.p2, c.p3);
    const p012 = mix(p01, p12);
    const p123 = mix(p12, p23);
    const p0123 = mix(p012, p123);
    return { left: { p0: c.p0, p1: p01, p2: p012, p3: p0123 }, right: { p0: p0123, p1: p123, p2: p23, p3: c.p3 } };
  }
  function subCubic(c: Cubic, t0: number, t1: number): Cubic {
    if (t0 <= 1e-6 && t1 >= 1 - 1e-6) return c;
    const a = splitCubicAt(c, clamp(t0, 0, 1));
    const u = (t1 - t0) / Math.max(1e-6, 1 - t0);
    return splitCubicAt(a.right, clamp(u, 0, 1)).left;
  }

  function armSamples(hits: Array<{ u: number; e: number }>): number[] {
    const samples = new Array<number>(8).fill(0);
    for (let k = 0; k < 8; k += 1) {
      const u = k / 7;
      let value = 0;
      for (const hit of hits) {
        const du = u - hit.u;
        value += 2.2 * hit.e * Math.exp(-(du * du) / 0.042);
      }
      samples[k] = clamp(value, 0, 4.2);
    }
    return samples;
  }

  function spineSegments(c: Cubic, samples: number[], count: number): Array<{ d: string; energy: number }> {
    const out: Array<{ d: string; energy: number }> = [];
    for (let i = 0; i < count; i += 1) {
      const t0 = i / count;
      const t1 = (i + 1) / count;
      let energy = 0;
      for (let k = 0; k < samples.length; k += 1) {
        const u = k / (samples.length - 1);
        if (u >= t0 - 0.03 && u <= t1 + 0.03) energy = Math.max(energy, samples[k]);
      }
      out.push({ d: cubicPath(subCubic(c, t0, t1)), energy });
    }
    return out;
  }

  const frac = (v: number) => v - Math.floor(v);

  function frame(time: number, dim: number, energy: number, modeName: string, rest: boolean): Stroke[] {
    const cell = smoothstep(3, 4, dim);
    const relief = smoothstep(2, 2.45, dim) * (1 - cell);
    const d3 = gate(dim - 2.02);
    const d4 = gate(dim - 3.02);
    const d5 = gate(dim - 4.02);
    let angles: number[];
    let lift = { xz: 0, yz: 0 };
    if (modeName === 'thinking') {
      angles = [
        0.22 * Math.sin(time * 0.27) + 0.08 * Math.sin(time * 0.13 + 0.6),
        d3 * (0.38 + 0.1 * Math.sin(0.52 * time + 0.4)),
        d3 * (0.34 + 0.1 * Math.cos(0.41 * time + 1.3)),
        d4 * (0.4 + 0.22 * Math.sin(0.43 * time + 0.7)),
        d4 * (0.34 + 0.2 * Math.cos(0.37 * time + 2.0)),
        d5 * (0.12 + 0.08 * Math.sin(0.31 * time + 0.5)),
      ];
    } else if (modeName === 'listening') {
      angles = [0, 0, 0, 0, 0, 0];
    } else {
      const cycle = 7.5;
      const cycles = Math.floor(time / cycle);
      const inCycle = time - cycles * cycle;
      const h = !rest && inCycle < 1.7 ? inCycle / 1.7 : 0;
      const turn = cycles * (TAU / 3) + (h > 0 ? (h * h * h * (h * (h * 6 - 15) + 10)) * (TAU / 3) : 0);
      const drift = (t: number) => 0.18 * Math.sin(t * 0.23) + 0.08 * Math.sin(t * 0.11 + 1);
      angles = [
        turn + drift(time),
        d3 * (0.38 + 0.1 * Math.sin(0.52 * time + 0.4)),
        d3 * (0.34 + 0.1 * Math.cos(0.41 * time + 1.3)),
        d4 * (0.4 + 0.22 * Math.sin(0.43 * time + 0.7)),
        d4 * (0.34 + 0.2 * Math.cos(0.37 * time + 2.0)),
        d5 * (0.1 * Math.sin(0.31 * time)),
      ];
      if (h > 0) {
        const liftAmp = 0.75 * Math.sin(Math.PI * h);
        const axis = cycles * (TAU / 3) + drift(cycles * cycle);
        lift = { xz: -liftAmp * Math.sin(axis), yz: liftAmp * Math.cos(axis) };
      }
    }
    angles[1] *= 1 - 0.79 * relief - 0.7 * cell;
    angles[2] *= 1 - 0.6 * relief - 0.65 * cell;
    angles[3] *= 1 - 0.65 * cell;
    lift = { xz: lift.xz - 0.1 * relief, yz: lift.yz + 0.045 * relief };
    const all = vertices(dim);
    const active = Math.max(2, Math.min(all.length, activeVertexCount(dim)));
    const vs = all.slice(0, active);
    const weights = vertexWeights(dim, vs.length);
    const base = baseVertexCount(dim, vs.length);
    const n = vs.length;
    const project = (p: V5) => {
      const view = { x: p.x, y: -p.y, z: -p.z, w: p.w, v: p.v };
      const rotated = rotateGated(view, angles, dim, lift);
      const pr = projectStaged(rotated, dim);
      const sf = RADIUS * (1 + 0.1 * cell);
      const drop = 0.135 * relief;
      return { x: CENTER + pr.x * sf, y: CENTER + (pr.y * (1 + 0.11 * relief) + drop) * sf, depth: pr.depth };
    };
    const triangleGate = n >= 3 ? (dim < 2 ? weights[2] : 1) : 0;
    const lineWeight = dim < 2 ? (n >= 3 ? 1 - weights[2] : 1) : 0;
    const arms: Array<{ a: { x: number; y: number }; b: { x: number; y: number }; depth: number; weight: number; kind: string; vertex: number; hits: Array<{ u: number; e: number }> }> = [];
    for (let i = 0; i < n && n >= 3; i += 1) {
      const corner = project(vs[i]);
      const wi = weights[i] * triangleGate;
      const wOut = i < 3 ? triangleGate : wi * cell;
      if (wOut > 0.02) {
        const tail = project(tailPoint(vs, i, base));
        const hits: Array<{ u: number; e: number }> = [];
        if (!rest && energy > 0.01) {
          const offset = i * 0.173;
          const progress = frac(time * 0.72 + offset);
          hits.push({ u: progress, e: energy * (0.85 + 0.15 * Math.sin(time * 1.3 + offset * 6.28)) });
          if (modeName === 'thinking') hits.push({ u: frac(progress + 0.5), e: energy * 0.55 });
        }
        arms.push({ a: tail, b: corner, depth: (tail.depth + corner.depth) * 0.5, weight: wOut, kind: 'outer', vertex: i, hits });
      }
      const wCh = i < 3 ? wi : wi * cell;
      if (wCh < 0.02) continue;
      const tip = project(nozzle(vs, i));
      const hits: Array<{ u: number; e: number }> = [];
      if (!rest && energy > 0.01) {
        const offset = i * 0.211 + 0.37;
        const progress = frac(time * 0.88 + offset);
        hits.push({ u: progress, e: energy * (0.85 + 0.15 * Math.sin(time * 1.15 + offset * 5.7)) });
        if (modeName === 'thinking') hits.push({ u: frac(progress + 0.5), e: energy * 0.5 });
      }
      arms.push({ a: corner, b: tip, depth: (corner.depth + tip.depth) * 0.5, weight: wCh, kind: n >= 4 ? 'chord' : 'inner', vertex: i, hits });
    }
    arms.sort((left, right) => left.depth - right.depth);
    const baseHalf = RADIUS * 0.134;
    const dimThin = Math.max(0.6, 1 - Math.max(0, dim - 2) * 0.085);
    const strokes: Stroke[] = [];
    for (const arm of arms.slice(0, 24)) {
      const depthScale = clamp(0.98 + (0.16 - 0.08 * cell) * arm.depth, 0.56, 1.24);
      const chord = arm.kind === 'chord';
      const chordWidth = 1 - 0.04 * relief + cell * -0.28;
      const chordAlpha = 1 - 0.02 * relief + cell * -0.16;
      const half = baseHalf * depthScale * dimThin * (chord ? chordWidth : 1) * (0.4 + 0.6 * arm.weight);
      const richness = clamp(0.94 + 0.1 * arm.depth, 0.88, 1);
      const dx = arm.b.x - arm.a.x;
      const dy = arm.b.y - arm.a.y;
      const len = Math.max(1, Math.hypot(dx, dy));
      const stubFade = smoothstep(half, 3 * half, len);
      const coverage = arm.kind === 'outer' ? arm.weight * arm.weight : Math.pow(arm.weight, 1.4);
      const alpha = clamp(richness * coverage * (chord ? chordAlpha : 1) * stubFade, 0, 1);
      if (alpha < 0.12) continue;
      let nx = -dy / len;
      let ny = dx / len;
      if (arm.kind === 'outer') {
        const mx = (arm.a.x + arm.b.x) * 0.5 - CENTER;
        const my = (arm.a.y + arm.b.y) * 0.5 - CENTER;
        if (nx * mx + ny * my < 0) { nx = -nx; ny = -ny; }
      }
      const sp = time * (0.35 + 0.14 * (arm.vertex % 6)) + arm.vertex * 0.7;
      const bow = (0.025 + 0.02 * (0.5 + 0.5 * Math.sin(sp * 1.3 + arm.vertex * 1.7 + 0.37 * 6.28))) * len;
      const cubic: Cubic = {
        p0: [arm.a.x, arm.a.y],
        p1: [arm.a.x + dx / 3 + nx * bow, arm.a.y + dy / 3 + ny * bow],
        p2: [arm.a.x + (dx * 2) / 3 + nx * bow, arm.a.y + (dy * 2) / 3 + ny * bow],
        p3: [arm.b.x, arm.b.y],
      };
      const samples = armSamples(arm.hits);
      strokes.push({ kind: arm.kind, vertex: arm.vertex, half, alpha, d: cubicPath(cubic), spine: spineSegments(cubic, samples, 4) });
    }
    if (lineWeight > 0.02 && vs.length >= 2) {
      const a = project(vlerp(vs[0], vs[1], 0.06));
      const b = project(vlerp(vs[0], vs[1], 0.94));
      const sx = b.x - a.x;
      const sy = b.y - a.y;
      const len = Math.max(1, Math.hypot(sx, sy));
      const nx = -sy / len;
      const ny = sx / len;
      const drive = clamp(0.25 + 0.5 * energy, 0, 1);
      const amp = RADIUS * (0.075 + 0.3 * drive) * lineWeight;
      const wave = rest ? 0 : Math.sin(time * 3.2);
      const wave2 = rest ? 0 : Math.sin(time * 3.2 + 0.8);
      const cubic: Cubic = {
        p0: [a.x, a.y],
        p1: [a.x + sx / 3 + nx * amp * wave, a.y + sy / 3 + ny * amp * wave],
        p2: [a.x + (sx * 2) / 3 - nx * amp * wave2, a.y + (sy * 2) / 3 - ny * amp * wave2],
        p3: [b.x, b.y],
      };
      const sp = time * 0.35;
      const samples = new Array<number>(8).fill(0);
      for (let k = 0; k < 8; k += 1) {
        const u = k / 7;
        if (!rest) {
          const swell = 0.5 + 0.5 * Math.sin(3 * Math.PI * u - time * 6 + sp);
          samples[k] = Math.min(4.2, drive * 3.2 * swell * swell * swell * (0.55 + 0.45 * Math.sin(Math.PI * u)));
        }
      }
      strokes.push({
        kind: 'line',
        vertex: 0,
        half: baseHalf * 0.86 * (0.4 + 0.6 * lineWeight) * 1.1,
        alpha: clamp(0.94 * lineWeight, 0, 1),
        d: cubicPath(cubic),
        spine: spineSegments(cubic, samples, 8),
      });
    }
    return strokes;
  }

  function restStrokes(): Stroke[] {
    return frame(0, 2.8, 0, 'idle', true);
  }

  function targetDimension(nextMode: string, time: number): number {
    if (nextMode === 'listening') return 1;
    if (nextMode === 'thinking') return 4;
    return 2.8 + 0.2 * Math.sin(time * 0.35);
  }
  const targetEnergy = (nextMode: string) => (nextMode === 'thinking' ? 1.55 : nextMode === 'listening' ? 1 : 0.62);

  let strokes: Stroke[] = restStrokes();
  let raf = 0;
  let lastNow = 0;
  let elapsed = 0;
  let dimension = 2.8;
  let energy = 0.62;
  let reducedMotion = false;
  let pageIdle = false;
  let pageHidden = false;
  let media: MediaQueryList | null = null;
  let onMediaChange: (() => void) | null = null;
  let offVisibilityChange: (() => void) | null = null;
  let idleObserver: MutationObserver | null = null;

  function stopLoop() {
    if (raf) {
      window.cancelAnimationFrame(raf);
      raf = 0;
    }
    lastNow = 0;
  }

  function tick(now: number) {
    if (reducedMotion || pageIdle || pageHidden) {
      stopLoop();
      return;
    }
    const dt = lastNow > 0 ? Math.min(0.05, Math.max(0, (now - lastNow) / 1000)) : 0;
    lastNow = now;
    elapsed += dt;
    const k = dt > 0 ? 1 - Math.exp(-dt / 0.16) : 0;
    dimension += (targetDimension(mode, elapsed) - dimension) * k;
    energy += (targetEnergy(mode) - energy) * k;
    strokes = frame(elapsed, dimension, energy, mode, false);
    raf = window.requestAnimationFrame(tick);
  }

  function syncLoop() {
    if (reducedMotion) {
      stopLoop();
      strokes = restStrokes();
      return;
    }
    if (pageIdle || pageHidden) {
      stopLoop();
      return;
    }
    if (!raf) {
      lastNow = 0;
      raf = window.requestAnimationFrame(tick);
    }
  }

  onMount(() => {
    media = window.matchMedia?.('(prefers-reduced-motion: reduce)') || null;
    reducedMotion = Boolean(media?.matches) || document.documentElement.hasAttribute('data-slow');   // a slow machine (lib/slow-host.js)
    pageIdle = typeof document !== 'undefined' && document.documentElement.hasAttribute('data-idle');
    pageHidden = typeof document !== 'undefined' && document.visibilityState === 'hidden';
    const applyMedia = () => {
      reducedMotion = Boolean(media?.matches) || document.documentElement.hasAttribute('data-slow');   // a slow machine (lib/slow-host.js)
      syncLoop();
    };
    const applyVisibility = () => {
      pageHidden = document.visibilityState === 'hidden';
      syncLoop();
    };
    onMediaChange = applyMedia;
    media?.addEventListener?.('change', applyMedia);
    offVisibilityChange = onDocumentEvent('visibilitychange', applyVisibility);
    if (typeof MutationObserver !== 'undefined') {
      idleObserver = new MutationObserver(() => {
        pageIdle = document.documentElement.hasAttribute('data-idle');
        applyMedia();
        syncLoop();
      });
      idleObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-idle', 'data-slow'] });
    }
    syncLoop();
  });

  onDestroy(() => {
    stopLoop();
    if (media && onMediaChange) media.removeEventListener?.('change', onMediaChange);
    offVisibilityChange?.();
    idleObserver?.disconnect();
  });
</script>

<svg class="tetra-mark simplex-glyph" viewBox="0 0 512 512" aria-hidden="true" focusable="false">
  {#each strokes as stroke, index (index)}
    <g class="simplex-arm" data-simplex-arm={stroke.kind} data-simplex-vertex={stroke.vertex}>
      <path class="simplex-glow" d={stroke.d} stroke-width={(stroke.half * 3.4).toFixed(2)} opacity={(0.2 * stroke.alpha).toFixed(3)} />
      <path class="simplex-rim" d={stroke.d} stroke-width={(stroke.half * 2.45).toFixed(2)} opacity={(0.72 * stroke.alpha).toFixed(3)} />
      <path class="simplex-body" d={stroke.d} stroke-width={(stroke.half * 1.7).toFixed(2)} opacity={stroke.alpha.toFixed(3)} />
      {#each stroke.spine as segment}
        {@const lift = Math.min(1, Math.max(0, segment.energy / 4.2))}
        <path
          class="simplex-spine"
          d={segment.d}
          stroke-width={(stroke.half * (0.38 + 0.3 * lift)).toFixed(2)}
          opacity={((0.28 + 0.68 * lift) * stroke.alpha).toFixed(3)}
        />
      {/each}
    </g>
  {/each}
</svg>

<style>
  .tetra-mark {
    display: block;
    flex-shrink: 0;
    overflow: visible;
  }
  .simplex-glyph path {
    fill: none;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
  .simplex-glow {
    stroke: var(--choir-accent-2, var(--choir-accent));
  }
  .simplex-rim {
    stroke: color-mix(in srgb, currentColor 32%, black);
  }
  .simplex-body {
    stroke: currentColor;
  }
  .simplex-spine {
    stroke: color-mix(in srgb, currentColor 46%, white);
  }
</style>
