// The window controls as dabs of paint. The failure list D1 to D5 is at the head of rothko-dab.ts.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { DAB_KINDS, windowDabs } from './rothko-dab.ts';
import { contrastRatio, groundTones, hexToRgb01, linearRgbToOklab, oklabToOklch, rgb01ToHex, srgbToLinearRgb } from './rothko-field.ts';
import { BUNDLED } from './themes-bundled.ts';
import { decode, resolve } from './themes.ts';

const points = (d: string): [number, number][] => d.slice(1, -1).split('L').map((p) => p.split(' ').map(Number) as [number, number]);
const radii = (d: string): number[] => { const p = points(d), x = p.reduce((s, q) => s + q[0], 0) / p.length, y = p.reduce((s, q) => s + q[1], 0) / p.length; return p.map((q) => Math.hypot(q[0] - x, q[1] - y)); };
const over = (a: string, b: string, o: number): string => { const x = hexToRgb01(a), y = hexToRgb01(b); return rgb01ToHex({ r: x.r * o + y.r * (1 - o), g: x.g * o + y.g * (1 - o), b: x.b * o + y.b * (1 - o) }); };
const hue = (h: string): number => (oklabToOklch(linearRgbToOklab(srgbToLinearRgb(hexToRgb01(h)))).h + 360) % 360;

describe('the window controls as dabs of paint', () => {
  test('D1 four coats, each uneven and unlike the others, and three shapes', () => {
    const dabs = windowDabs('#3a070b', '#c9b08f');
    expect(dabs.map((d) => d.kind)).toEqual([...DAB_KINDS]);
    for (const d of dabs) {
      expect(d.coats).toHaveLength(4);
      for (const c of d.coats) { const r = radii(c.d); expect(Math.max(...r) / Math.min(...r)).toBeGreaterThan(1.08); }
      const size = d.coats.map((c) => Math.max(...radii(c.d)));
      expect(size[0] > size[1] && size[1] > size[2] && size[2] > size[3]).toBe(true);
    }
    expect(new Set(dabs.flatMap((d) => d.coats.map((c) => c.d))).size).toBe(12);
  });
  test('D2 D3 in every theme the full coat stands 3:1 on the window, and stays red, yellow and green', () => {
    for (const id of Object.keys(BUNDLED)) for (const s of ['light', 'dark'] as const) {
      const t = resolve(decode((BUNDLED as Record<string, never>)[id]), s, false) as unknown as Record<string, string>;
      groundTones(t as never, 2).dabs.forEach((d, n) => {
        const full = d.coats[2];
        expect([id, s, d.kind, contrastRatio(over(full.fill, t.paper, full.opacity), t.paper) >= 3]).toEqual([id, s, d.kind, true]);
        const [from, to] = [[10, 45], [60, 105], [135, 170]][n];
        expect([id, s, d.kind, hue(full.fill) > from && hue(full.fill) < to]).toEqual([id, s, d.kind, true]);
      });
    }
    // not by colour alone: each has a name, and its place never changes
    const c = readFileSync(join(import.meta.dir, 'desk-stage.contract'), 'utf8');
    const at = ['aria-label=`Close ${title}`', 'aria-label=`Minimize ${title}`', 'aria-label=(maximized ? `Restore ${title}` : `Maximize ${title}`)'].map((l) => c.indexOf(l));
    expect(at.every((i, n) => i > 0 && (n === 0 || i > at[n - 1]))).toBe(true);
  });
  test('D4 at rest the dabs are quiet, in one ink; no dab leaves its drawing', () => {
    for (const d of windowDabs('#ecd5a4', '#6b2a2a')) {
      expect(d.rest.every((c) => c.fill === '#6b2a2a')).toBe(true);
      expect(Math.max(...d.rest.map((c) => c.opacity))).toBeLessThan(0.5);
      for (const c of [...d.coats, ...d.rest]) for (const v of points(c.d).flat()) expect(v >= 0 && v <= 20).toBe(true);
    }
  });
  test('D6 the outer coats show on a dark window and on a light one, and no dab is dimmed twice', () => {
    for (const [paper, ink] of [['#3a070b', '#c9b08f'], ['#ecd5a4', '#6b2a2a']]) for (const d of windowDabs(paper, ink)) {
      const rim = over(d.coats[0].fill, paper, d.coats[0].opacity), next = over(d.coats[1].fill, rim, d.coats[1].opacity);
      expect(contrastRatio(rim, paper)).toBeGreaterThan(1.12);
      expect(contrastRatio(next, rim)).toBeGreaterThan(1.12);
    }
    const c = readFileSync(join(import.meta.dir, 'desk-stage.contract'), 'utf8');
    for (const at of c.matchAll(/^.*\n.*PaintDab\(kind=/gm)) expect(at[0]).not.toContain('opacity=');
  });
  test('D5 two coats on a slow machine', () => {
    for (const d of windowDabs('#3a070b', '#c9b08f', 1)) { expect(d.coats).toHaveLength(2); expect(d.rest).toHaveLength(2); }
  });
});
