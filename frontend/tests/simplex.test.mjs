import assert from 'node:assert/strict';
import test from 'node:test';
import {
  activeVertexCount,
  baseVertexCount,
  nextVertex,
  regularVertices,
  simplexDimensionTarget,
  simplexFaviconSvg,
  simplexFrame,
  simplexRestStrokes,
  tailPoint,
  vertexWeights,
  vertices,
} from '../src/lib/simplex.ts';

const finite = (value) => typeof value === 'number' && Number.isFinite(value);
const distance = (a, b) => Math.hypot(a.x - b.x, a.y - b.y, a.z - b.z, a.w - b.w, a.v - b.v);

test('continuous simplex vertices: dimensions 1..5, finite, regular at integers, continuous across fractions', () => {
  for (let d = 1; d <= 5.0001; d += 0.05) {
    const clamped = Math.min(5, d);
    const verts = vertices(clamped);
    assert.ok(verts.length >= 2 && verts.length <= 6, `d=${clamped} count=${verts.length}`);
    assert.equal(verts.length, activeVertexCount(clamped), `d=${clamped} active count`);
    for (const v of verts) {
      for (const c of [v.x, v.y, v.z, v.w, v.v]) assert.ok(finite(c), `d=${clamped} coordinate`);
    }
  }
  assert.equal(vertices(1).length, 2);
  assert.equal(vertices(2).length, 3);
  assert.equal(vertices(3).length, 4);
  assert.equal(vertices(4).length, 5);
  assert.equal(vertices(5).length, 6);
  for (const d of [1, 2, 3, 4, 5]) {
    const reg = regularVertices(d);
    assert.equal(reg.length, d + 1);
    for (const v of reg) {
      const len = Math.hypot(v.x, v.y, v.z, v.w, v.v);
      assert.ok(Math.abs(len - 1) < 1e-4, `d=${d} circumradius=${len}`);
    }
  }
  for (let d = 1; d < 5; d += 0.25) {
    const a = vertices(d);
    const b = vertices(d + 0.01);
    const n = Math.min(a.length, b.length);
    for (let i = 0; i < n; i += 1) {
      assert.ok(distance(a[i], b[i]) < 0.08, `continuity d=${d} i=${i}`);
    }
  }
  for (let d = 1; d <= 5; d += 0.1) {
    const verts = vertices(Math.min(5, d));
    const weights = vertexWeights(Math.min(5, d), verts.length);
    assert.equal(weights.length, verts.length);
    for (const w of weights) assert.ok(finite(w) && w >= 0 && w <= 1, `weight d=${d}`);
  }
});

test('open gap: the 21% outer tail gap on the 5-cell and open gaps on the triangle', () => {
  const verts4 = vertices(4);
  const base4 = baseVertexCount(4, verts4.length);
  assert.equal(base4, 5);
  for (let i = 0; i < verts4.length; i += 1) {
    const a = verts4[i];
    const b = verts4[nextVertex(i, base4)];
    const tail = tailPoint(verts4, i, base4);
    const edge = distance(a, b);
    const tailToNext = distance(tail, b);
    assert.ok(Math.abs(tailToNext - 0.21 * edge) < 1e-4, `i=${i} gap=${tailToNext / edge}`);
  }
  const verts = vertices(2);
  const base = baseVertexCount(2, verts.length);
  assert.equal(base, 3);
  for (let i = 0; i < 3; i += 1) {
    const a = verts[i];
    const b = verts[nextVertex(i, base)];
    const tail = tailPoint(verts, i, base);
    const edge = distance(a, b);
    const tailToNext = distance(tail, b);
    assert.ok(tailToNext > 0.2 * edge && tailToNext < 0.3 * edge, `i=${i} gap=${tailToNext / edge}`);
  }
  const frame = simplexFrame(0, { mode: 'idle', dimension: 2 });
  assert.equal(frame.strokes.filter((s) => s.kind === 'outer').length, 3);
  assert.equal(frame.strokes.filter((s) => s.kind === 'inner').length, 3);
  for (const stroke of frame.strokes) {
    assert.ok(stroke.d.startsWith('M '));
    assert.ok(stroke.d.includes(' C '));
    assert.ok(!/NaN|Infinity/.test(stroke.d));
  }
});

test('simplexRestStrokes is deterministic and canonical', () => {
  const first = simplexRestStrokes();
  const second = simplexRestStrokes();
  assert.deepEqual(first, second);
  assert.ok(first.length > 0);
  for (const stroke of first) {
    assert.ok(finite(stroke.halfWidth) && stroke.halfWidth > 0);
    assert.ok(finite(stroke.alpha) && stroke.alpha > 0);
    assert.ok(!/NaN|Infinity/.test(stroke.d));
    assert.ok(stroke.spine.length > 0);
    for (const segment of stroke.spine) {
      assert.ok(finite(segment.energy));
      assert.ok(!/NaN|Infinity/.test(segment.d));
    }
  }
});

test('simplexFaviconSvg draws the field, halo, Verdigris strokes and centre glow/cap', () => {
  const svg = simplexFaviconSvg('#3A070B', '#27B2AA');
  assert.ok(svg.startsWith('<svg '));
  assert.ok(svg.includes('viewBox="0 0 512 512"'));
  assert.ok(svg.includes('rx="112"'));
  assert.ok(svg.includes('fill="#3A070B"'));
  assert.ok(svg.includes('fill="#27B2AA"'));
  assert.ok(svg.includes('stroke="#27B2AA"'));
  assert.ok(svg.includes('simplex-halo'));
  assert.ok(svg.includes('simplex-body'));
  assert.ok(!svg.includes('style='), 'favicon SVG must not embed inline style attributes');
  assert.ok(!/NaN|Infinity/.test(svg));
});

test('simplexFrame handles non-finite time, dimension and energy cleanly', () => {
  const nanTime = simplexFrame(Number.NaN);
  assert.ok(finite(nanTime.time) && finite(nanTime.dimension) && finite(nanTime.energy));
  assert.ok(nanTime.strokes.length > 0);
  const nanOpts = simplexFrame(Number.POSITIVE_INFINITY, { dimension: Number.NaN, energy: Number.NaN });
  assert.ok(finite(nanOpts.time) && finite(nanOpts.dimension) && finite(nanOpts.energy));
  assert.ok(nanOpts.strokes.length > 0);
  for (const stroke of [...nanTime.strokes, ...nanOpts.strokes]) {
    assert.ok(!/NaN|Infinity/.test(stroke.d));
  }
});

test('simplexFrame stays finite across modes and timestamps, with mode-faithful dimensions', () => {
  assert.equal(simplexDimensionTarget('listening', 12), 1);
  assert.equal(simplexDimensionTarget('thinking', 12), 4);
  for (const t of [0, 0.4, 1.7, 3.3, 7.5, 15, 120]) {
    const idle = simplexDimensionTarget('idle', t);
    assert.ok(idle >= 2.6 - 1e-9 && idle <= 3.0 + 1e-9, `idle dimension ${idle}`);
  }
  for (const mode of ['idle', 'thinking', 'listening']) {
    for (const t of [0, 0.016, 0.5, 1.7, 3.3, 7.5, 15, 120, 3600]) {
      const frame = simplexFrame(t, { mode });
      assert.ok(frame.strokes.length > 0, `${mode} t=${t}`);
      assert.ok(finite(frame.dimension) && finite(frame.energy));
      for (const stroke of frame.strokes) {
        for (const value of [stroke.halfWidth, stroke.alpha, stroke.depth, stroke.weight]) {
          assert.ok(finite(value), `${mode} t=${t} value=${value}`);
        }
        assert.ok(!/NaN|Infinity/.test(stroke.d), `${mode} t=${t} path`);
        assert.ok(stroke.spine.length > 0);
        for (const segment of stroke.spine) {
          assert.ok(finite(segment.energy), `${mode} t=${t} energy`);
          assert.ok(!/NaN|Infinity/.test(segment.d), `${mode} t=${t} spine`);
        }
      }
      if (mode === 'listening') {
        assert.equal(frame.dimension, 1);
        assert.ok(frame.strokes.some((s) => s.kind === 'line'), `listening t=${t} line`);
      }
      if (mode === 'thinking') {
        assert.equal(frame.dimension, 4);
        assert.ok(frame.strokes.some((s) => s.kind === 'outer'));
        assert.ok(frame.strokes.some((s) => s.kind === 'inner' || s.kind === 'chord'));
      }
    }
  }
});
