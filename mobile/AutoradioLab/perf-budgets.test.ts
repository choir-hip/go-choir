// Bundle and fast-mode budgets for Exact Web on a slow phone (owner, 2026-12-25; docs/changes/2026-12-25-exact-bundle-halving-and-fast-mode-budgets.md).
// Failure list, written before the fix:
//  P1 the page host is compiled more than once: desk and phone each instantiate PageFrame (and so every page kind), doubling the plan.
//  P2 a quiet (non-primary) button carries the painted-field machinery of the filled one at every call site.
//  P3 making room for a ground ask filters all keys once per key (O(n^2)).
//  P4 a field's washes are built by a loop over tiles that filters the coats inside it, inlined at every FieldGround instance.
//  P5 a slow machine is not recognised, or it is still given washes, tiles, a full stack of coats or the brush.
//  P6 a component's `seed=` prop steps through a list (re-evaluated per element when FieldGround filters `grounds`).
import { describe, expect, test } from 'bun:test';
import { readdirSync, readFileSync } from 'node:fs';
// @ts-ignore plain JavaScript module
import { slowHost } from '../../frontend/src/lib/slow-host.js';
import { brushPaint } from './rothko-brush.ts';
import { groundPaint, groundTones } from './rothko-field.ts';
import { BUNDLED } from './themes-bundled.ts';
import { decode, resolve } from './themes.ts';

const read = (name: string): string => readFileSync(new URL(name, import.meta.url), 'utf8');
const code = (name: string): string => read(name).replace(/^\s*\/\/.*$/gm, '');
const count = (text: string, part: string): number => text.split(part).length - 1;

describe('P1 one page host', () => {
  test('PageHost and PageFrame are each instantiated once', () => {
    const pages = code('./pages.contract');
    expect(count(pages, 'PageHost(')).toBe(1);
    expect(count(pages.slice(pages.indexOf('component PageStage')), 'PageFrame(')).toBe(1);
  });
});

describe('P2 quiet buttons are TextBtn', () => {
  test('no Btn(primary=false) outside choir-desk.contract', () => {
    const bad = readdirSync(new URL('.', import.meta.url))
      .filter((f) => f.endsWith('.contract') && f !== 'choir-desk.contract')
      .filter((f) => /(?<![A-Za-z])Btn\([^)]*primary=false/s.test(code(`./${f}`)));
    expect(bad).toEqual([]);
  });
  test('TextBtn draws no field', () => {
    const ui = code('./ui.contract');
    const at = ui.indexOf('component TextBtn');
    expect(at).toBeGreaterThan(-1);
    const body = ui.slice(at, ui.indexOf('\ncomponent ', at + 1) > 0 ? ui.indexOf('\ncomponent ', at + 1) : undefined);
    expect(body).not.toContain('Ground(');
    expect(body).toContain('color=th.accent');
  });
});

describe('P3 room for a ground ask is linear', () => {
  test('keys are not filtered inside a filter over keys', () => {
    const fns = code('./members-ground.contract').split('\n').filter((l) => l.includes('.filter(')).join('\n');
    expect(fns).not.toMatch(/\.filter\([^\n]*keys\.filter\(/);
    expect(code('./members-ground.contract')).not.toMatch(/\.filter\(k =>[^\n]*\n?[^\n]*keys\.filter\(/);
  });
});

describe('P4 three flat washes per field', () => {
  test('FieldGround loops over no tiles and filters no coats', () => {
    const ground = code('./ground.contract');
    const field = ground.slice(ground.indexOf('component FieldGround'), ground.indexOf('component PageField'));
    expect(field).not.toContain('for t in g.tiles');
    expect(field).not.toContain('b.coats');
    for (const pic of ['pigment', 'light', 'dark']) expect(field).toContain(`"assets/brush/${pic}.png"`);
  });
  test('the flat fields agree with the tiles and coats they replace', () => {
    const g = groundPaint('radio:|300x200', 2);
    expect(g.hasTiles).toBe(true);
    const [p, l, d] = g.tiles;
    expect([g.px, g.py, g.pw, g.ph]).toEqual([p!.x, p!.y, p!.w, p!.h]);
    expect([g.wx, g.wy, g.ww, g.wh]).toEqual([l!.x, l!.y, l!.w, l!.h]);
    expect([d!.x, d!.y, d!.w, d!.h]).toEqual([l!.x, l!.y, l!.w, l!.h]);
    const b = brushPaint('#560D13|#27B2AA|', { fg: '#FFFFF0' });
    expect([b.pigment, b.light, b.dark]).toEqual(b.coats.map((c) => c.tint));
    expect(brushPaint('nonsense', {})).toMatchObject({ coats: [], pigment: '', light: '', dark: '' });
  });
});

describe('P5 fast mode', () => {
  test('tier 1 paints no washes and few coats', () => {
    for (const key of ['radio:|300x200', 'bar|390x60', 'paper:front|1200x800']) {
      const g = groundPaint(key, 1);
      expect(g.hasTiles).toBe(false);
      expect(g.tiles).toEqual([]);
      expect(g.coats.length).toBeLessThanOrEqual(4);
    }
    const veil = groundPaint('menu|390x600~20x20', 1);
    expect(veil.tiles).toEqual([]);
    expect(veil.coats.length).toBeLessThanOrEqual(5);
    const theme = resolve(decode((BUNDLED as Record<string, never>).rothko), 'dark', false);
    expect(groundTones(theme as never, 1).brushed).toBe(false);
  });

  test('what makes a machine slow, in the module and in app.json', () => {
    const marked = (nav: object, stored: string | null = null): { slow: boolean; scroll: () => void } => {
      let slow = false, now = 1000;
      const on = new Map<string, () => void>(), frames: ((t: number) => void)[] = [];
      slowHost({
        navigator: nav, document: { documentElement: { setAttribute: (k: string) => { if (k === 'data-slow') slow = true; } } }, performance: { now: () => now },
        localStorage: { getItem: () => stored, setItem: () => {} }, requestAnimationFrame: (f: (t: number) => void) => { frames.push(f); },
        addEventListener: (type: string, f: () => void) => { on.set(type, f); }, removeEventListener: (type: string) => { on.delete(type); },
      });
      const scroll = (): void => {
        now += 2000; on.get('wheel')?.();
        for (let i = 0; i < 30; i += 1) { on.get('scroll')?.(); now += 60; frames.splice(0).forEach((f) => f(now)); }
        now += 500; for (let i = 0; i < 3; i += 1) { now += 16; frames.splice(0).forEach((f) => f(now)); }
      };
      return { get slow() { return slow; }, scroll };
    };
    expect(marked({ deviceMemory: 4 }).slow).toBe(true);
    expect(marked({ connection: { saveData: true } }).slow).toBe(true);
    expect(marked({ connection: { effectiveType: '2g' } }).slow).toBe(true);
    const late = marked({ deviceMemory: 8 });
    late.scroll(); late.scroll(); expect(late.slow).toBe(false);
    late.scroll(); expect(late.slow).toBe(true);
    const head = (JSON.parse(read('./app.json')).host.web.head as { script?: { text?: string } }[]).map((h) => h.script?.text ?? '').join('\n');
    for (const part of ['(nav.deviceMemory || 8) <= 4', 'net.saveData === true', '/2g/', 'late === 3', "'data-slow'"]) expect(head).toContain(part);
  });
});

describe('P6 no list-stepping seed expressions and strict FieldGround lookup', () => {
  test('no contract passes a list operation in seed=', () => {
    const hits: string[] = [];
    for (const f of readdirSync(new URL('.', import.meta.url)).filter((n) => n.endsWith('.contract'))) {
      const lines = code(`./${f}`).split('\n');
      for (let i = 0; i < lines.length; i += 1) {
        const line = lines[i]!;
        if (/\bseed=/.test(line) && /\.(map|join|filter|slice|concat)\(/.test(line)) {
          hits.push(`${f}:${i + 1}: ${line.trim()}`);
        }
      }
    }
    expect(hits).toEqual([]);
  });
  test('FieldGround evaluates seed strictly through by-value helpers', () => {
    const ground = code('./ground.contract');
    const field = ground.slice(ground.indexOf('component FieldGround'), ground.indexOf('component PageField'));
    expect(field).toContain('fieldHasSeed(');
    expect(field).toContain('fieldExact(');
    expect(field).toContain('fieldFallback(');
    expect(field).not.toContain('grounds.filter(');
  });
});
