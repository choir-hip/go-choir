// The brushwork inside a field. The failure list B1 to B7 is at the head of rothko-brush.ts.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { BRUSH_LEAST, brushClip, brushPaint, brushTiles, brushTones } from './rothko-brush.ts';
import { isSlowHost } from './slow-host.ts';
import { contrastRatio, fieldBrush, fieldPaint, groundPaint, groundTones, hexToRgb01, linearRgbToOklab, srgbToLinearRgb, type Rgb01 } from './rothko-field.ts';
import { BUNDLED } from './themes-bundled.ts';
import { decode, resolve, type Theme } from './themes.ts';
// @ts-ignore a plain module of the landing page
import * as web from '../../frontend/src/lib/surface/brush.js';
// @ts-ignore a plain module of the skill
import { LEVELS, levels, SIDE } from '../../skills/rothko-surfaces/brush.mjs';

const here = (f: string): string => join(import.meta.dir, f);
const lab = (h: string) => linearRgbToOklab(srgbToLinearRgb(hexToRgb01(h)));
const far = (a: string, b: string): number => { const x = lab(a), y = lab(b); return Math.hypot(x.l - y.l, x.a - y.a, x.b - y.b); };
const over = (a: Rgb01, b: Rgb01, o: number): Rgb01 => ({ r: a.r * o + b.r * (1 - o), g: a.g * o + b.g * (1 - o), b: a.b * o + b.b * (1 - o) });
const strokes = (key: string, t: object) => { const [pigment, light, dark] = brushPaint(key, t).coats.map((c) => c.tint); return { pigment, light, dark }; };
const SIZES: [number, number][] = [[40, 40], [160, 44], [372, 64], [340, 130], [340, 380], [900, 130], [1160, 700], [360, 2000], [390, 9000]];

const bodies: { name: string; t: Theme; body: string; under: string; inks: string[] }[] = [];
const ask = (b: { body: string; under: string; inks: string[] }): string => `${b.body}|${b.under}|${b.inks.length === 1 ? b.inks[0] : ''}`;
for (const id of Object.keys(BUNDLED)) for (const s of ['light', 'dark'] as const) {
  const t = resolve(decode((BUNDLED as Record<string, never>)[id]), s, false), g = groundTones(t as never), c = t as unknown as Record<string, string>;
  const inks = ['fg', 'muted', 'accent', 'accent2', 'onAccent', 'success', 'danger'].map((k) => c[k]).filter((k) => /^#[0-9a-f]{6}$/i.test(k ?? ''));
  for (const [k, body, unders] of [['card', t.paper2, [g.glow, g.glowWarm]], ['paper', t.paper, [g.deep, g.deepWarm]], ['act', t.accent, [g.glow, g.deep]]] as const) for (const under of unders) bodies.push({ name: `${id}/${s} ${k}`, t, body, under, inks });
  for (let n = 0; n < 12; n += 1) { const p = fieldPaint(`host-${n}.example`, `Quote ${n}`, t as never); bodies.push({ name: `${id}/${s} source ${n}`, t, body: p.body, under: p.undercoat, inks: [t.fg] }); }
}

describe('the brushwork inside a field', () => {
  test('B1 every field from 40 points up has strokes that show, in every theme and for every source', () => {
    for (const b of bodies) {
      const { name, t } = b, p = strokes(ask(b), t), span = far(p.light, p.dark);
      expect([name, span >= 0.03]).toEqual([name, true]);
    }
    for (const [w, h] of SIZES) expect(groundPaint(`story|${w}x${h}`).tiles.length).toBeGreaterThan(0);
    expect(groundPaint(`story|300x${BRUSH_LEAST - 4}`).tiles).toEqual([]);
    const g = readFileSync(here('ground.contract'), 'utf8');
    for (const n of ['pigment', 'light', 'dark']) expect(g).toContain(`"assets/brush/${n}.png"`);
  });

  test('B2 the strokes are cut along the solid paint: the body, and the innermost coat of a veil', () => {
    for (const key of ['story|340x130', 'menu|372x528~20x12']) {
      const g = groundPaint(key), solid = g.coats.filter((c) => c.opacity === 1).at(-1)!;
      expect(g.clip).toBe(brushClip(solid.d, g.fullWidth, g.fullHeight));
      const at = g.clip.slice(8, -1).split(', ').map((p) => p.split(' ').map((v) => Number(v.replace('%', ''))));
      const [x, y] = solid.d.slice(1).split('l')[0].split(' ').map(Number);
      expect(Math.abs((at[0][0] * g.fullWidth) / 100 - x) + Math.abs((at[0][1] * g.fullHeight) / 100 - y)).toBeLessThan(0.1);
      expect(at.length).toBe(solid.d.split('l')[1].split(/ /).length / 2 + 1); expect(at.flat().every((v) => v > 0 && v < 100)).toBe(true);
    }
    expect(groundPaint('menu|372x528').clip).not.toBe(groundPaint('menu|372x528~20x12').clip);
  });

  test('B3 every ink keeps the gate it clears on the flat body, on every mixture of the strokes', () => {
    for (const b of bodies) {
      const { name, t, body, inks } = b, p = strokes(ask(b), t), flat = hexToRgb01(body);
      inks.forEach((ink, n) => {
        const r = contrastRatio(ink, flat), gate = n === 0 && r >= (name.startsWith('rothko') ? 7 : 8.24) ? 7 : r >= 4.5 ? 4.5 : r >= 3 ? 3 : 0;
        let worst = 99;
        for (const s of [p.light, p.dark]) for (let i = 0; i <= 10; i += 1) for (let j = 0; j <= 10; j += 1) worst = Math.min(worst, contrastRatio(over(hexToRgb01(s), over(hexToRgb01(p.pigment), flat, i / 10), j / 10), ink));
        expect([name, ink, worst >= gate]).toEqual([name, ink, true]);
      });
    }
    // a theme's sample in Settings is read in the sample's ink
    const p = strokes('#ffffff|#0f5c58|#767676', { fg: '#ffffff' });
    for (const s of [p.light, p.dark, p.pigment]) expect(contrastRatio(s, '#767676')).toBeGreaterThanOrEqual(4.5);
  });

  test('B4 the pictures cover the box and its solid-contour margin from any seed, on whole points, edge to edge and few', () => {
    const vertices = (d: string): [number, number][] => {
      const n = (d.match(/-?[\d.]+/g) ?? []).map(Number), pts: [number, number][] = [];
      let x = 0, y = 0;
      for (let i = 0; i + 1 < n.length; i += 2) { x += n[i]; y += n[i + 1]; pts.push([x, y]); }
      return pts;
    };
    for (const [w, h] of SIZES) for (const seed of [0, 1, 0xffffffff, 0x12345678, 0x80007fff]) {
      const g = groundPaint(`x|${w}x${h}`), margin = Math.ceil(2.9 * fieldBrush(w, h).amp);
      const { cell, tiles } = brushTiles(seed, w, h, margin), xs = [...new Set(tiles.map((t) => t.x))], ys = [...new Set(tiles.map((t) => t.y))];
      for (const [at, side] of [[xs, w], [ys, h]] as const) {
        expect(at[0]).toBeLessThanOrEqual(-margin); expect(at.at(-1)! + cell).toBeGreaterThanOrEqual(side + margin);
        expect(at.every((v, i) => Number.isInteger(v) && (i === 0 || v - at[i - 1] === cell))).toBe(true);
      }
      expect(Number.isInteger(cell)).toBe(true); expect(tiles.length).toBe(xs.length * ys.length); expect(tiles.length).toBeLessThanOrEqual(7);
      // Every vertex of the solid body contour (in fullWidth x fullHeight coordinates) must sit inside a brush tile.
      const solid = g.coats.filter((c) => c.opacity === 1).at(-1)!;
      for (const [vx, vy] of vertices(solid.d)) {
        const covered = g.tiles.some((t) => vx >= g.bleed + t.x && vx <= g.bleed + t.x + g.cell && vy >= g.bleed + t.y && vy <= g.bleed + t.y + g.cell);
        expect([`${w}x${h}`, vx, vy, covered]).toEqual([`${w}x${h}`, vx, vy, true]);
      }
    }
    // Typical phone cards and the fixed bottom bar stay single-tiled so scroll cost does not double.
    for (const [w, h] of [[340, 130], [372, 64], [360, 254]] as const) {
      expect(groundPaint(`single|${w}x${h}`).tiles.length).toBe(1);
    }
  });

  test('B4 the pictures close on themselves: no step across an edge is larger than the steps inside', () => {
    const planes = levels() as Record<string, Uint8Array>;
    for (const n of ['light', 'dark', 'pigment']) {
      const a = planes[n], step = (o: number, p: number): number => Math.abs(a[o] - a[p]);
      const mean = (f: (i: number) => number): number => Array.from({ length: SIDE }, (_, i) => f(i)).reduce((s, v) => s + v, 0) / SIDE;
      const across = mean((i) => step(i * SIDE, i * SIDE + SIDE - 1)), down = mean((i) => step(i, (SIDE - 1) * SIDE + i));
      const inside = Array.from({ length: SIDE - 1 }, (_, x) => mean((i) => step(i * SIDE + x, i * SIDE + x + 1))), below = Array.from({ length: SIDE - 1 }, (_, y) => mean((i) => step(y * SIDE + i, (y + 1) * SIDE + i)));
      expect(across).toBeLessThanOrEqual(Math.max(...inside)); expect(down).toBeLessThanOrEqual(Math.max(...below)); expect(Math.max(...a)).toBe(LEVELS - 1);
    }
  });

  test('B5 the landing page has the same strokes, places, cuts and pictures', () => {
    for (const { body, under, inks } of bodies.slice(0, 60)) expect(web.brushTones(body, under, inks)).toEqual(brushTones(body, under, inks));
    for (const [w, h] of SIZES) { const g = groundPaint(`x|${w}x${h}`), d = g.coats[8].d, margin = Math.ceil(2.9 * fieldBrush(w, h).amp); expect(web.brushTiles(0x80007fff, w, h, margin)).toEqual(brushTiles(0x80007fff, w, h, margin)); expect(web.brushClip(d, g.fullWidth, g.fullHeight)).toBe(g.clip); }
    for (const n of ['light', 'dark', 'pigment']) {
      const a = readFileSync(here(`assets/brush/${n}.png`));
      expect(a.equals(readFileSync(here(`../../frontend/src/lib/surface/brush/${n}.png`)))).toBe(true); expect(a.length).toBeLessThan(48 * 1024);
    }
  });

  test('B6 a slow machine, or less transparency asked for: the flat body; the machine is asked once, so a page keeps its tier', () => {
    const g = globalThis as { choirWeb?: unknown }, before = g.choirWeb;
    const theme = resolve(decode((BUNDLED as Record<string, never>).rothko), 'dark', false);
    try {
      for (const [web, slow] of [[undefined, false], [{}, false], [{ slow: () => false }, false], [{ slow: () => { throw new Error('blocked'); } }, false], [{ slow: () => true }, true]] as const) {
        g.choirWeb = web;
        expect(isSlowHost(true)).toBe(slow); expect(groundTones(theme).brushed).toBe(!slow); expect(groundPaint('a|340x260').tiles.length > 0).toBe(!slow);
      }
      g.choirWeb = { slow: () => false };
      expect([isSlowHost(), groundTones(theme).brushed]).toEqual([true, false]);
      expect(resolve(decode((BUNDLED as Record<string, never>).rothko), 'dark', false).reducedMotion).toBe(true);
    } finally {
      if (before === undefined) delete g.choirWeb; else g.choirWeb = before;
      isSlowHost(true);
    }
    expect(readFileSync(here('members-ground.contract'), 'utf8')).toContain('derive brushed = tones.brushed and vp.prefersReducedTransparency == false');
  });

  test('B8 tier 1 is the same body on fewer coats: the contour, the size and the solid part of a veil do not change, and each coat has its opacity', () => {
    const theme = resolve(decode((BUNDLED as Record<string, never>).rothko), 'dark', false);
    for (const key of ['s|340x260', 's|108x52', 'bar|360x64', 'menu|340x560~20x20']) {
      const full = groundPaint(key, 2), few = groundPaint(key, 1), body = (g: typeof few) => g.coats.filter((c) => c.opacity === 1).at(-1)!.d;
      expect(few.coats).toHaveLength(key.includes('~') ? 5 : 4); expect(few.tiles).toEqual([]);
      expect(body(few)).toBe(body(full)); expect([few.bleed, few.fullWidth, few.fullHeight, few.warm, few.veil]).toEqual([full.bleed, full.fullWidth, full.fullHeight, full.warm, full.veil]);
      expect(JSON.stringify(few.coats).length).toBeLessThan(JSON.stringify(full.coats).length * 0.55);
    }
    const veil = groundTones(theme, 1).veil;
    expect(veil).toHaveLength(5); expect(veil[4]).toBe(1); for (const o of veil.slice(0, 4)) { expect(o).toBeGreaterThan(0); expect(o).toBeLessThan(1); }
    expect(1 - (1 - veil[2]) * (1 - veil[3])).toBeCloseTo(1 - groundTones(theme, 2).veil.slice(4, 9).reduce((p, o) => p * (1 - o), 1), 6);
  });

  test('B7 after a change of theme, brushPaint recomputes strokes (including body == under), and ground.contract guards empty tiles and churn', () => {
    const dark = resolve(decode((BUNDLED as Record<string, never>).rothko), 'dark', false);
    const day = resolve(decode((BUNDLED as Record<string, never>)['rothko-daylight']), 'light', false);
    const dg = groundTones(dark as never), lg = groundTones(day as never);
    const a = brushPaint(`${dark.paper2}|${dg.glow}|`, dark);
    const b = brushPaint(`${day.paper2}|${lg.glow}|`, day);
    expect(b.coats).not.toEqual(a.coats);
    // Even for the same body|under key, a different theme ink set changes brushPaint's solved tones.
    const sameKey1 = brushPaint('#777777|#555555|', { fg: '#ffffff' });
    const sameKey2 = brushPaint('#777777|#555555|', { fg: '#000000' });
    expect(sameKey2.coats).not.toEqual(sameKey1.coats);
    // Monochrome body == under still paints visible contrast-safe brushwork.
    const mono = brushPaint('#ffffff|#ffffff|', { fg: '#000000' }).coats.map((c) => c.tint);
    expect(mono.length).toBe(3);
    expect(far(mono[1]!, mono[2]!)).toBeGreaterThanOrEqual(0.03);
    for (const c of mono) expect(contrastRatio(c, '#000000')).toBeGreaterThanOrEqual(4.5);
    const groundC = readFileSync(here('ground.contract'), 'utf8');
    expect(groundC).not.toContain('body !=');
    expect(groundC).toContain('if g.tiles.length > 0\n          for b in strokes key=b.key');
    expect(groundC).toContain('if brushTried != brushKey');
    // Overlay state washes and transient resize ghosts never paint a second brushwork stack.
    for (const f of ['bar.contract', 'onboarding.contract', 'desk-stage.contract', 'radio.contract']) {
      const calls = readFileSync(here(f), 'utf8').match(/FieldGround\([^\n]+/g) ?? [];
      expect([f, calls.length > 0, calls.every((c) => c.includes('brush=false'))]).toEqual([f, true, true]);
    }
    expect(readFileSync(here('members-ground.contract'), 'utf8')).toContain('resource brushes = brushPaint(k, th) for k in brushKeys key=k as shape BrushPaint');
  });
});
