// The brushwork inside a field. The failure list B1 to B11 is at the head of rothko-brush.ts.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { inflateSync } from 'node:zlib';
import { BRUSH_LARGER, BRUSH_LEAST, brushClip, brushPaint, brushTiles, brushTones, GROUND_APART, groundWash } from './rothko-brush.ts';
import { isSlowHost } from './slow-host.ts';
import { contrastRatio, fieldBrush, fieldPaint, groundPaint, groundTones, hexToRgb01, linearRgbToOklab, srgbToLinearRgb, type Rgb01 } from './rothko-field.ts';
import { BUNDLED } from './themes-bundled.ts';
import { decode, resolve, type Theme } from './themes.ts';
// @ts-ignore a plain module of the landing page
import * as web from '../../frontend/src/lib/surface/brush.js';
// @ts-ignore a plain module of the skill
import { LEVELS, levels, NAMES, png, SIDE } from '../../skills/rothko-surfaces/brush.mjs';
// @ts-ignore a plain module of the landing page
import { BRUSH } from '../../frontend/src/lib/surface/brush-pictures.js';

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

/** What a picture shows, whatever packed it (Bun and Node pack the same pixels differently). */
const pixels = (f: Buffer): string => {
  const parts: Buffer[] = [], keep: Buffer[] = [];
  for (let o = 8; o < f.length; o += f.readUInt32BE(o) + 12) { const type = f.toString('latin1', o + 4, o + 8), d = f.subarray(o + 8, o + 8 + f.readUInt32BE(o)); (type === 'IDAT' ? parts : keep).push(d); }
  return Buffer.concat([...keep, inflateSync(Buffer.concat(parts))]).toString('base64');
};

describe('the brushwork inside a field', () => {
  test('B1 every field from 40 points up has strokes that show, in every theme and for every source', () => {
    for (const b of bodies) {
      const { name, t } = b, p = strokes(ask(b), t), span = far(p.light, p.dark);
      expect([name, span >= 0.012 && span <= 0.08]).toEqual([name, true]);
    }
    for (const [w, h] of SIZES) expect(groundPaint(`story|${w}x${h}`).tiles.length).toBeGreaterThan(0);
    expect(groundPaint(`story|300x${BRUSH_LEAST - 4}`).tiles).toEqual([]);
    const g = readFileSync(here('ground.contract'), 'utf8');
    for (const n of NAMES) expect(g).toContain(`"assets/brush/${n}.png"`);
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

  test('B4 each picture lies once over the box and its solid-contour margin, from any seed, on whole points; two contents show other parts', () => {
    const vertices = (d: string): [number, number][] => {
      const n = (d.match(/-?[\d.]+/g) ?? []).map(Number), pts: [number, number][] = [];
      let x = 0, y = 0;
      for (let i = 0; i + 1 < n.length; i += 2) { x += n[i]; y += n[i + 1]; pts.push([x, y]); }
      return pts;
    };
    for (const [w, h] of [...SIZES, [1976, 280]]) for (const seed of [0, 1, 0xffffffff, 0x12345678, 0x80007fff]) {
      const g = groundPaint(`x|${w}x${h}`), margin = Math.ceil(2.9 * fieldBrush(w, h).amp), tiles = brushTiles(seed, w, h, margin);
      expect(tiles.map((t) => t.id)).toEqual([0, 1, 2]);
      for (const t of tiles) {
        expect([t.x, t.y, t.w, t.h].every(Number.isInteger)).toBe(true);
        expect(t.x <= -margin && t.y <= -margin && t.x + t.w >= w + margin && t.y + t.h >= h + margin).toBe(true);
      }
      expect(tiles[0]).toEqual({ id: 0, x: -margin, y: -margin, w: w + 2 * margin, h: h + 2 * margin });
      const solid = g.coats.filter((c) => c.opacity === 1).at(-1)!;
      for (const [vx, vy] of vertices(solid.d)) for (const t of g.tiles) {
        const covered = vx >= g.bleed + t.x && vx <= g.bleed + t.x + t.w && vy >= g.bleed + t.y && vy <= g.bleed + t.y + t.h;
        expect([`${w}x${h}`, vx, vy, covered]).toEqual([`${w}x${h}`, vx, vy, true]);
      }
      expect(g.coats).toHaveLength(Math.min(w, h) < 60 ? 4 : 9);
    }
    expect(BRUSH_LARGER).toBeGreaterThan(1.3);
    expect(new Set(['a', 'b', 'c', 'd', 'e'].map((k) => { const t = groundPaint(`${k}|600x300`).tiles[1]; return `${t.x},${t.y}`; })).size).toBe(5);
  });

  test('B4 no picture holds a stroke: from point to point its opacity hardly changes, it repeats nowhere, and the light and the dark never lie on one place', () => {
    const planes = levels() as Record<string, Uint8Array>;
    for (const n of NAMES as string[]) {
      const a = planes[n];
      let most = 0;
      for (let y = 0; y < SIDE; y += 1) for (let x = 1; x < SIDE; x += 1) most = Math.max(most, Math.abs(a[y * SIDE + x] - a[y * SIDE + x - 1]), Math.abs(a[x * SIDE + y] - a[(x - 1) * SIDE + y]));
      expect([n, most / (LEVELS - 1) <= 0.2]).toEqual([n, true]);
      expect(Math.max(...a)).toBeGreaterThan((LEVELS - 1) * 0.8);
    }
    for (let i = 0; i < SIDE * SIDE; i += 1) expect(planes.light[i] * planes.dark[i]).toBe(0);
    // no shift of the haze lies on itself
    const v = Array.from(planes.light, (x, i) => x - planes.dark[i]), m = v.reduce((p, x) => p + x, 0) / v.length;
    for (const [dx, dy] of [[64, 0], [96, 0], [0, 48], [0, 96], [64, 64]]) {
      let c = 0, e = 0;
      for (let y = 0; y + dy < SIDE; y += 1) for (let x = 0; x + dx < SIDE; x += 1) { const p = v[y * SIDE + x] - m, q = v[(y + dy) * SIDE + x + dx] - m; c += p * q; e += (p * p + q * q) / 2; }
      expect([dx, dy, c / e < 0.6]).toEqual([dx, dy, true]);
    }
  });

  test('B9 the ground is a painting too: deeper at its margin, two blocks that stay clear of a card, and every ink keeps its gate on it', () => {
    for (const id of Object.keys(BUNDLED)) for (const scheme of ['light', 'dark'] as const) {
      const t = resolve(decode((BUNDLED as Record<string, never>)[id]), scheme, false) as unknown as Record<string, string>;
      if (t.fieldMode !== 'color-field') continue;
      const inks = ['fg', 'muted', 'accent', 'accent2', 'onAccent', 'success', 'danger'].map((k) => t[k]).filter((k) => /^#[0-9a-f]{6}$/i.test(k ?? '')), g = groundWash(t.paper, t.paper2, inks), name = `${id}/${scheme}`;
      expect([name, far(g.base, g.block) >= 0.02]).toEqual([name, true]);
      expect([name, far(g.block, t.paper2) >= Math.min(GROUND_APART, far(t.paper, t.paper2)) - 0.002]).toEqual([name, true]);
      inks.forEach((ink, n) => {
        const r = contrastRatio(ink, t.paper), gate = n === 0 && r >= 8.24 ? 7 : r >= 4.5 ? 4.5 : r >= 3 ? 3 : 0;
        for (const p of [g.base, g.block]) for (const q of [g.light, g.dark]) for (let i = 0; i <= 10; i += 1) expect([name, ink, contrastRatio(over(hexToRgb01(q), hexToRgb01(p), i / 10), ink) >= gate]).toEqual([name, ink, true]);
      });
      expect(brushPaint(`${t.paper}|${t.paper2}|ground`, t).coats.map((c) => c.tint)).toEqual([g.base, g.block, g.light, g.dark]);
    }
    // painted once, behind the whole app: a page or the desk with a ground of its own shows its edge when it steps back for the menu
    const uses = (f: string): number => (readFileSync(here(f), 'utf8').match(/^\s+PageField\(\)/gm) ?? []).length;
    expect(uses('app.contract')).toBe(2);
    for (const f of ['pages.contract', 'desk-stage.contract', 'paper.contract', 'radio.contract', 'reader.contract']) { expect(uses(f)).toBe(0); expect(readFileSync(here(f), 'utf8')).not.toContain('th.fieldGround'); }
  });

  test('B10 the seam stays inside the solid paint of its veil, each coat ends before the one beneath, and no edge of it is straight', () => {
    const c = readFileSync(here('ground.contract'), 'utf8'), seam = c.slice(c.indexOf('component FieldSeam'));
    expect([...seam.matchAll(/svg position="absolute" left=\(([^)]+)\) top=-22 width=`calc\(100% - \$\{\(([^)]+)\) \* 2\}px\)`/g)].map((m) => [m[1], m[2]])).toEqual([['inset - 10', 'inset - 10'], ['inset', 'inset']]);
    // only thin paint may lie on the margin
    expect([...seam.slice(0, seam.lastIndexOf('svg position')).matchAll(/opacity=([\d.]+)$/gm)].map((m) => Number(m[1]))).toEqual([0.14, 0.2, 0.3]);
    // the sheet's veil is solid from 20 points less 1.6 amplitudes
    expect(readFileSync(here('ui.contract'), 'utf8')).toContain('room="~20x');
    const inset = Number(/FieldSeam\(body=th\.paper, inset=(\d+)\)/.exec(readFileSync(here('launcher.contract'), 'utf8'))![1]);
    for (const [w, h] of [[390, 500], [2000, 680]]) expect(inset).toBeGreaterThanOrEqual(20 - 1.6 * fieldBrush(w, h).amp);
    // each coat under its own condition: a slow machine draws the 0.3 and the solid one, a person who asked for less transparency the solid one alone
    const under: [string, number][] = [];
    let when = '';
    for (const line of seam.split('\n')) {
      const cond = /^        if (\w+)$/.exec(line), coat = /^( +)path .* opacity=([\d.]+)$/.exec(line);
      if (cond) when = cond[1]; else if (coat) under.push([coat[1].length === 10 ? when : 'always', Number(coat[2])]);
    }
    expect(under).toEqual([['brushed', 0.14], ['brushed', 0.2], ['veiled', 0.3], ['brushed', 0.45], ['brushed', 0.7], ['always', 1]]);
    const coats = [...seam.matchAll(/path d="M([^"]+)z"/g)].map((m) => m[1].split('L').map((q) => q.split(' ').map(Number)));
    expect(coats).toHaveLength(6);
    const left = coats.map((k) => Math.min(...k.map((q) => q[0]))), right = coats.map((k) => Math.max(...k.map((q) => q[0])));
    left.forEach((v, i) => { expect(v).toBeGreaterThan(i % 3 ? left[i - 1] : 0); expect(right[i]).toBeLessThan(i % 3 ? right[i - 1] : 1000); });
    for (const k of coats) {
      const top = k.slice(3, k.length / 2 - 3).map((q) => q[1]), ends = k.filter((q) => q[0] < 20).map((q) => q[1]);
      expect(Math.max(...top) - Math.min(...top)).toBeGreaterThan(1);
      expect(Math.max(...ends) - Math.min(...ends)).toBeLessThan(30);
      for (const q of k) expect(q[1] >= 0 && q[1] <= 44).toBe(true);
    }
  });
  test('B11 a field with a short side under 60 points has the four coats of tier 1, and one of 60 its nine', () => {
    expect(groundPaint('a|300x56').coats).toHaveLength(4);
    expect(groundPaint('a|300x56').tiles).toHaveLength(3);
    expect(groundPaint('a|300x36').tiles).toHaveLength(0);
    expect(groundPaint('a|300x60').coats).toHaveLength(9);
    // a veil keeps as many coats as the theme gives opacities, at any size
    const veils = groundTones(resolve(decode((BUNDLED as Record<string, never>).rothko), 'dark', false) as never, 2).veil;
    for (const size of ['350x56', '350x64']) expect(groundPaint(`bar|${size}~14x8`, 2).coats).toHaveLength(veils.length);
    const surface = readFileSync(join(import.meta.dir, '../../frontend/src/lib/surface/field-surface.js'), 'utf8');
    expect(surface).toContain('tier: Math.min(bucket.width, bucket.height) < SMALL ? Math.min(tier, 1) : tier');
    expect(surface).toContain('const SMALL = 60;');
  });
  test('B5 the landing page has the same strokes, places, cuts and pictures', () => {
    for (const { body, under, inks } of bodies.slice(0, 60)) expect(web.brushTones(body, under, inks)).toEqual(brushTones(body, under, inks));
    for (const [w, h] of SIZES) { const g = groundPaint(`x|${w}x${h}`), d = g.coats.filter((c) => c.opacity === 1).at(-1)!.d, margin = Math.ceil(2.9 * fieldBrush(w, h).amp); expect(web.brushTiles(0x80007fff, w, h, margin)).toEqual(brushTiles(0x80007fff, w, h, margin)); expect(web.brushClip(d, g.fullWidth, g.fullHeight)).toBe(g.clip); }
    const planes = levels() as Record<string, Uint8Array>;
    for (const n of NAMES as string[]) {
      const a = readFileSync(here(`assets/brush/${n}.png`));
      expect(pixels(a)).toEqual(pixels(png(planes[n]))); expect(a.length).toBeLessThan(12 * 1024);
      expect((BRUSH as Record<string, string>)[n]).toBe(`data:image/png;base64,${a.toString('base64')}`);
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
    for (const key of ['s|340x260', 's|108x60', 'bar|360x64', 'menu|340x560~20x20']) {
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
    expect(far(mono[1]!, mono[2]!)).toBeGreaterThanOrEqual(0.012);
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
