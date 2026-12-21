#!/usr/bin/env node
// Rothko field compute-bounds benchmark.
// Measures cold & warm latency (p50/p95/p99 microseconds per field) and heap delta for
// 1, 20, 60 and 200 simultaneous fields. Each field does: digest + params + OKLCH gamut
// + SVG mask + 64x64 SDF grid sample. Run: node frontend/scripts/bench-rothko-field.mjs
import { performance } from 'node:perf_hooks';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import {
  rothkoFieldParams,
  sampleRothkoGamut,
  generateRothkoMaskSVG,
  sampleRothkoFieldGrid,
  makeFieldCacheKey,
  createFieldCache,
  ROTHKO_GAMUT_PRESETS,
} from '../src/lib/surface/index.js';

// Re-run once under --expose-gc so retained heap deltas are measured after a full GC.
if (typeof global.gc !== 'function') {
  const child = spawnSync(process.execPath, ['--expose-gc', fileURLToPath(import.meta.url), ...process.argv.slice(2)], {
    stdio: 'inherit',
  });
  process.exit(child.status ?? 1);
}

const COUNTS = [1, 20, 60, 200];
const GRID = { cols: 64, rows: 64 };
const DIMENSIONS = [
  { width: 320, height: 180 }, // 16:9 hero
  { width: 200, height: 200 }, // 1:1 tile
  { width: 180, height: 240 }, // 3:4 article card
  { width: 150, height: 267 }, // 9:16 phone
  { width: 384, height: 24 }, // 18:1 pill
];
const PRESETS = Object.values(ROTHKO_GAMUT_PRESETS);

function fieldIdentity(index) {
  const dim = DIMENSIONS[index % DIMENSIONS.length];
  const preset = PRESETS[index % PRESETS.length];
  const content = `rothko-field-bench-${index}: authored story digest sample ${index * 7919}`;
  return { index, dim, preset, content };
}

function computeCold(identity) {
  const params = rothkoFieldParams(identity.content, {
    width: identity.dim.width,
    height: identity.dim.height,
    irregularity: 0.5,
  });
  const gamut = sampleRothkoGamut(params.digest, identity.preset);
  const mask = generateRothkoMaskSVG(params, { samplesPerEdge: 8 });
  const grid = sampleRothkoFieldGrid(params, GRID);
  return { params, gamut, mask, grid };
}

function sampleWarm(entry) {
  // On a warm hit the geometry/pigment/mask are reused; the SDF grid still costs evaluation.
  const grid = sampleRothkoFieldGrid(entry.params, GRID);
  return { params: entry.params, gamut: entry.gamut, mask: entry.mask, grid };
}

function percentile(sorted, p) {
  if (!sorted.length) return 0;
  const idx = Math.min(sorted.length - 1, Math.max(0, Math.ceil((p / 100) * sorted.length) - 1));
  return sorted[idx];
}

function stats(samples) {
  const sorted = [...samples].sort((a, b) => a - b);
  return {
    p50: percentile(sorted, 50),
    p95: percentile(sorted, 95),
    p99: percentile(sorted, 99),
    mean: samples.reduce((s, v) => s + v, 0) / Math.max(1, samples.length),
  };
}

function timeOnce(fn) {
  const t0 = performance.now();
  fn();
  return (performance.now() - t0) * 1000; // microseconds
}

function measureCount(n) {
  const identities = Array.from({ length: n }, (_, i) => fieldIdentity(i));

  // Cold: compute everything from scratch for every field, no cache reuse.
  const coldIters = n <= 20 ? 21 : n <= 60 ? 11 : 7;
  const coldPerField = [];
  let lastCold = null;
  for (let iter = 0; iter < coldIters; iter += 1) {
    const totalUs = timeOnce(() => {
      lastCold = identities.map((id) => computeCold(id));
    });
    coldPerField.push(totalUs / n);
  }

  // Build a warm cache holding one entry per field, then measure cache-hit + grid sample.
  const cache = createFieldCache({ maxEntries: Math.max(256, n + 16) });
  for (let i = 0; i < n; i += 1) {
    const id = identities[i];
    const key = makeFieldCacheKey(
      // digest key is filled by computing the params once for the key
      computeColdKeyDigest(id),
      id.dim.width,
      id.dim.height,
      id.preset.mode + ':' + id.preset.base.l + ':' + id.preset.base.h,
    );
    cache.getOrCompute(key, () => computeCold(id));
  }
  cache.resetStats();

  const warmIters = n <= 20 ? 41 : n <= 60 ? 21 : 11;
  const warmPerField = [];
  for (let iter = 0; iter < warmIters; iter += 1) {
    const totalUs = timeOnce(() => {
      for (let i = 0; i < n; i += 1) {
        const id = identities[i];
        const key = makeFieldCacheKey(
          computeColdKeyDigest(id),
          id.dim.width,
          id.dim.height,
          id.preset.mode + ':' + id.preset.base.l + ':' + id.preset.base.h,
        );
        const entry = cache.getOrCompute(key, () => computeCold(id));
        sampleWarm(entry);
      }
    });
    warmPerField.push(totalUs / n);
  }
  const cacheStats = cache.stats;

  // Heap delta for retaining N cached fields (params + gamut + SVG mask).
  // Amplify with multiple independent copies so per-field bytes are above heap noise.
  const copies = Math.max(1, Math.ceil(256 / n));
  global.gc();
  const heapBefore = process.memoryUsage().heapUsed;
  const retained = [];
  for (let c = 0; c < copies; c += 1) {
    const copy = createFieldCache({ maxEntries: n + 16 });
    for (let i = 0; i < n; i += 1) {
      const id = identities[i];
      const entry = computeCold(id);
      // Sheet-surface cache holds params + gamut + SVG mask; the SDF grid is transient.
      const cached = { params: entry.params, gamut: entry.gamut, mask: entry.mask };
      const key = makeFieldCacheKey(entry.params.digest, id.dim.width, id.dim.height, id.preset.mode) + ':c' + c;
      copy.set(key, cached);
    }
    retained.push(copy);
  }
  global.gc();
  const heapAfter = process.memoryUsage().heapUsed;
  const heapDeltaKiB = (heapAfter - heapBefore) / 1024;
  // Keep references alive until after the heap measurement.
  if (retained.reduce((sum, c) => sum + c.size, 0) !== n * copies) throw new Error('unreachable');

  return {
    n,
    cold: stats(coldPerField),
    warm: stats(warmPerField),
    coldBatchMs: (stats(coldPerField).p50 * n) / 1000,
    warmBatchMs: (stats(warmPerField).p50 * n) / 1000,
    heapDeltaKiB,
    heapPerFieldBytes: (heapDeltaKiB * 1024) / (n * copies),
    heapCopies: copies,
    cacheHits: cacheStats.hits,
    cacheMisses: cacheStats.misses,
    firstColdMaskBytes: lastCold?.[0]?.mask?.svg?.length ?? 0,
  };
}

const digestCache = new Map();
function computeColdKeyDigest(identity) {
  let d = digestCache.get(identity.index);
  if (!d) {
    d = rothkoFieldParams(identity.content, {
      width: identity.dim.width,
      height: identity.dim.height,
    }).digest;
    digestCache.set(identity.index, d);
  }
  return d;
}

// Warm up the JIT/caches so cold percentiles measure the library rather than compilation.
for (let i = 0; i < 12; i += 1) {
  const id = fieldIdentity(i);
  computeCold(id);
  computeColdKeyDigest(id);
}

const results = COUNTS.map((n) => measureCount(n));

const fmt = (v, digits = 1) => Number(v).toFixed(digits);
console.log('Rothko field compute-bounds benchmark (Node ' + process.version + ')');
console.log('Work per field: SHA-256 digest + params + OKLCH gamut + SVG mask + 64x64 SDF grid');
console.log('');
const header = [
  'fields',
  'cold p50 µs',
  'cold p95 µs',
  'cold p99 µs',
  'cold batch ms',
  'warm p50 µs',
  'warm p95 µs',
  'warm p99 µs',
  'warm batch ms',
  'heap Δ KiB',
  'heap/field B',
  'warm hit%',
];
console.log(header.join(' | '));
console.log(header.map(() => '---').join(' | '));
for (const r of results) {
  const hitPct = (100 * r.cacheHits) / Math.max(1, r.cacheHits + r.cacheMisses);
  console.log(
    [
      r.n,
      fmt(r.cold.p50, 1),
      fmt(r.cold.p95, 1),
      fmt(r.cold.p99, 1),
      fmt(r.coldBatchMs, 2),
      fmt(r.warm.p50, 2),
      fmt(r.warm.p95, 2),
      fmt(r.warm.p99, 2),
      fmt(r.warmBatchMs, 2),
      fmt(r.heapDeltaKiB, 1),
      fmt(r.heapPerFieldBytes, 0),
      fmt(hitPct, 1),
    ].join(' | '),
  );
}

if (process.argv.includes('--json')) {
  console.log('');
  console.log(JSON.stringify({ node: process.version, grid: GRID, results }, null, 2));
}
