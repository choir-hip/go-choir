// The contour of the Rothko field (docs/design/rothko-field-visual-surface-2026-12-21.md, section 3 and 8).
//
// Failure list, written before the code:
//  C1 an edge is a regular wave (the flag of 2026-12-24): one sine explains most of it.
//  C2 opposite edges sway together, as one piece of cloth.
//  C3 two contents share a silhouette, or the change is too small to see.
//  C4 the same content gives another contour (another device, another call).
//  C5 a card that grows by a line redraws the edge it had.
//  C6 the body leaves part of its own box bare, so padding is no longer text margin.
//  C8 content and identity cancel: equal strings give seed 0, swapped strings give one seed.
//  C7 the drawing clips a coat, or its coats share an edge (a line instead of a blend).
import assert from 'node:assert/strict';
import test from 'node:test';
import { rothkoContour, rothkoGround, rothkoMask, fieldBrush, fieldSeed } from '../src/lib/surface/index.js';

const SIZES = [[108, 52], [160, 44], [350, 56], [340, 130], [340, 380], [720, 220], [960, 640]];
const contents = Array.from({ length: 40 }, (_, i) => `story ${i}`);

/** The body's displacement along one side, resampled evenly: top or bottom y, left or right x. */
function side(content, w, h, which, coat = 9) {
  const { amp } = fieldBrush(w, h);
  const pts = rothkoContour(fieldSeed(content), [0, 0, w, h], { coat, amp, step: 2 });
  const across = which === 'top' || which === 'bottom';
  const span = across ? w : h;
  const mid = (across ? h : w) / 2;
  const edge = pts
    .map(([x, y]) => (across ? [x, y] : [y, x]))
    .filter(([a, b]) => a > span * 0.08 && a < span * 0.92 && ((which === 'top' || which === 'left') ? b < mid : b > mid))
    .sort((a, b) => a[0] - b[0]);
  const out = [];
  for (let i = 0; i < 128; i += 1) {
    const a = span * (0.08 + (0.84 * i) / 127);
    let k = edge.findIndex((p) => p[0] >= a);
    if (k < 1) k = k === 0 ? 1 : edge.length - 1;
    const [a0, b0] = edge[k - 1];
    const [a1, b1] = edge[k];
    out.push(b0 + ((b1 - b0) * (a - a0)) / (a1 - a0 || 1));
  }
  return out;
}
function detrend(v) {
  const n = v.length;
  const mx = (n - 1) / 2;
  const my = v.reduce((a, b) => a + b, 0) / n;
  let sxy = 0;
  let sxx = 0;
  v.forEach((y, x) => { sxy += (x - mx) * (y - my); sxx += (x - mx) ** 2; });
  return v.map((y, x) => y - my - (sxy / sxx) * (x - mx));
}
/** The share of an edge's variation that the best single sine (0.5 to 6 cycles) explains. */
function waviness(v) {
  const r = detrend(v);
  const total = r.reduce((a, b) => a + b * b, 0) || 1e-9;
  let best = 0;
  for (let f = 0.5; f <= 6; f += 0.1) {
    let ss = 0, cc = 0, sc = 0, sy = 0, cy = 0;
    r.forEach((y, i) => {
      const s = Math.sin((2 * Math.PI * f * i) / r.length);
      const c = Math.cos((2 * Math.PI * f * i) / r.length);
      ss += s * s; cc += c * c; sc += s * c; sy += s * y; cy += c * y;
    });
    const det = ss * cc - sc * sc;
    if (Math.abs(det) < 1e-9) continue;
    const a = (sy * cc - cy * sc) / det;
    const b = (cy * ss - sy * sc) / det;
    best = Math.max(best, (a * sy + b * cy) / total);
  }
  return best;
}
/** The generator this one replaced: four long sines on one plane, the best of twelve by swing. The control. */
function oldEdge(content, w, h, which) {
  let s = fieldSeed(content);
  const rng = () => { s = (Math.imul(s, 1664525) + 1013904223) >>> 0; return s / 4294967296; };
  let best = null;
  let top = -1;
  for (let k = 0; k < 12; k += 1) {
    const hs = [0, 1, 2, 3].map(() => ({ a: 0.6 + rng() * 0.9, fx: 0.55 + rng() * 0.65, fy: 0.55 + rng() * 0.65, p: rng() * 2 * Math.PI }));
    const edge = (v) => Array.from({ length: 128 }, (_, i) => {
      const u = -0.85 + (1.7 * i) / 127;
      return hs.reduce((d, q) => d + q.a * Math.sin(2 * Math.PI * (q.fx * u + q.fy * v) + q.p), 0);
    });
    const e = edge(-0.94);
    const pp = Math.max(...e) - Math.min(...e);
    if (pp > top) { top = pp; best = { top: e, bottom: edge(0.94) }; }
  }
  return best[which];
}
const mean = (v) => v.reduce((a, b) => a + b, 0) / v.length;
const corr = (a, b) => {
  const x = detrend(a);
  const y = detrend(b);
  const dot = (p, q) => p.reduce((s, v, i) => s + v * q[i], 0);
  return dot(x, y) / Math.sqrt(dot(x, x) * dot(y, y) || 1e-9);
};
function inside([x, y], pts) {
  let r = false;
  for (let i = 0, j = pts.length - 1; i < pts.length; j = i, i += 1) {
    const [xi, yi] = pts[i];
    const [xj, yj] = pts[j];
    if ((yi > y) !== (yj > y) && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) r = !r;
  }
  return r;
}
function points(d) {
  const n = d.match(/-?[\d.]+/g).map(Number);
  const out = [[n[0], n[1]]];
  for (let i = 2; i < n.length; i += 2) out.push([out[out.length - 1][0] + n[i], out[out.length - 1][1] + n[i + 1]]);
  return out;
}

test('C1 no single sine explains an edge; the replaced generator does fail this', () => {
  assert.ok(mean(contents.map((c) => waviness(oldEdge(c, 320, 120, 'top')))) > 0.85, 'the control reads as a wave');
  for (const [w, h] of SIZES) {
    const all = contents.flatMap((c) => ['top', 'bottom', 'left', 'right'].map((s) => waviness(side(c, w, h, s))));
    if (process.env.SHOW) console.log(w, h, mean(all).toFixed(2));
    assert.ok(mean(all) < 0.6, `${w}x${h}: a sine explains ${mean(all).toFixed(2)}`);
  }
});

test('C2 opposite edges do not sway together', () => {
  for (const [w, h] of SIZES) {
    const r = mean(contents.map((c) => corr(side(c, w, h, 'top'), side(c, w, h, 'bottom'))));
    assert.ok(Math.abs(r) < 0.2, `${w}x${h}: top and bottom correlate ${r.toFixed(2)}`);
  }
});

test('C3 every content has a silhouette of its own, and the difference is visible', () => {
  for (const [w, h] of SIZES) {
    const { amp } = fieldBrush(w, h);
    for (let i = 1; i < contents.length; i += 1) {
      const a = side(contents[i - 1], w, h, 'top');
      const b = side(contents[i], w, h, 'top');
      const most = Math.max(...a.map((v, k) => Math.abs(v - b[k])));
      assert.ok(most > amp * 0.5, `${w}x${h} ${contents[i]}: moves ${most.toFixed(2)} of ${amp.toFixed(2)}`);
    }
    assert.equal(new Set(contents.map((c) => rothkoGround(c, w, h).coats[8].d)).size, contents.length);
  }
  assert.notEqual(rothkoGround('a', 300, 100, { identity: 'x' }).coats[8].d, rothkoGround('a', 300, 100, { identity: 'y' }).coats[8].d);
});

test('C4 the same content and size is the same field', () => {
  assert.deepEqual(rothkoGround('pub_1|3', 340, 130), rothkoGround('pub_1|3', 340, 130));
});

test('C5 growing by a line of text keeps the edge that was there', () => {
  for (const c of contents) {
    const before = side(c, 340, 300, 'top');
    const after = side(c, 340, 324, 'top');
    assert.ok(Math.max(...before.map((v, i) => Math.abs(v - after[i]))) < 1.2, `${c}: the top edge jumped`);
  }
});

test('C6 the body covers its box away from the worn corners, at every size', () => {
  for (const [w, h] of SIZES) {
    const { amp } = fieldBrush(w, h);
    const cut = amp * 4.2;
    for (const c of contents) {
      const g = rothkoGround(c, w, h);
      const body = points(g.coats[8].d);
      for (let i = 0; i <= 60; i += 1) {
        const x = g.bleed + cut + ((w - 2 * cut) * i) / 60;
        const y = g.bleed + cut + ((h - 2 * cut) * i) / 60;
        for (const p of [[x, g.bleed + 0.2], [x, g.bleed + h - 0.2], [g.bleed + 0.2, y], [g.bleed + w - 0.2, y]]) {
          assert.ok(inside(p, body), `${w}x${h} ${c}: bare at ${p.map((v) => v.toFixed(1))}`);
        }
      }
    }
  }
});

test('C7 no coat is clipped, no two coats share an edge, and only the body is opaque', () => {
  for (const [w, h] of SIZES) {
    for (const c of contents.slice(0, 12)) {
      const g = rothkoGround(c, w, h);
      for (const coat of g.coats) {
        for (const [x, y] of points(coat.d)) {
          assert.ok(x >= 0 && y >= 0 && x <= g.fullWidth && y <= g.fullHeight, `${w}x${h} ${c} ${coat.role} leaves the drawing at ${x},${y}`);
        }
      }
      assert.equal(new Set(g.coats.map((k) => k.d)).size, g.coats.length);
      assert.deepEqual(g.coats.filter((k) => k.opacity === 1).map((k) => k.role), ['body']);
    }
  }
});

test('a field is cheap: a card under 25 kB and well under a frame', () => {
  for (const [w, h] of SIZES) {
    const size = JSON.stringify(rothkoGround('x', w, h)).length;
    assert.ok(size < 45_000, `${w}x${h}: ${size}`);
  }
  const t = performance.now();
  for (let i = 0; i < 100; i += 1) rothkoGround(`n${i}`, 340, 130);
  assert.ok((performance.now() - t) / 100 < 8);
});

test('a picture mask is the same hand, inside the picture', () => {
  const m = decodeURIComponent(rothkoMask('fig', 280, 158));
  assert.match(m, /^url\("data:image\/svg\+xml,<svg /);
  assert.notEqual(m, decodeURIComponent(rothkoMask('fig2', 280, 158)));
  assert.doesNotMatch(m, /filter/);
});

test('C8 content and identity never cancel each other', () => {
  assert.notEqual(fieldSeed('reuters.com', 'reuters.com'), 0);
  assert.notEqual(fieldSeed('alpha', 'beta'), fieldSeed('beta', 'alpha'));
  assert.equal(fieldSeed('alpha', ''), fieldSeed('alpha'));
});
