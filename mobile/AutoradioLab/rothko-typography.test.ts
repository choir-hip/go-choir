// The Rothko design system (owner, 2026-12-19): Cinnabar, Verdigris, Chardonnay as the default theme, and no line anywhere that structures a page: type, negative space and tonal fields do it.
// Failure list (written before the code; each line has a test):
//  RT1 rothko is bundled, is the default in both schemes, and passes the contrast gate (AAA) in light and in dark.
//  RT2 a page contract draws a structural line: MastheadRule, CeramicDivider, RowRule or Hairline, a 1px border, a border style or colour, or a 1 point box in the rule colour.
//  RT3 th.rule paints something other than a progress track, a level meter or the sheet's grabber (a bar 3 to 10 points thick).
//  RT4 the dividers' components are still defined (ornament.contract, ui.contract, settings.contract), so a page could use them again.
//  RT5 the page keeps its structure by type and space: Breath exists, the section eyebrow is tracked caps in the muted colour, a field is a tonal field (th.paper2), not a stroke.
//  RT7 the Gzhel ornaments are back, theme-coloured and line-free: MastheadOrnament and CeramicOrnament exist in ornament.contract using only th.accent / th.accent2 SVG paths and circles (no box, no th.rule, no horizontal line),
//      the AUTORADIO and AUTOPAPER mastheads hold MastheadOrnament, and the launcher and the page breaks hold CeramicOrnament.
//  RT6 the app icon files are three opaque 1024 RGB PNGs, none the same as another.
import { describe, expect, test } from 'bun:test';
import { readdirSync, readFileSync } from 'node:fs';
import * as T from './themes.ts';
import { BUNDLED } from './themes-bundled.ts';

const dir = new URL('./', import.meta.url).pathname;
const contracts = readdirSync(dir).filter((f) => f.endsWith('.contract') && !f.includes('.test.')).sort();
const read = (f: string): string => readFileSync(dir + f, 'utf8');
/** The code lines of a contract: comments are not code. */
const code = (f: string): string[] => read(f).split('\n').map((l) => l.replace(/(^|\s)\/\/.*$/, '')).filter((l) => l.trim() !== '');
const light: T.Host = { scheme: 'light', reduceMotion: false };
const dark: T.Host = { scheme: 'dark', reduceMotion: false };

describe('Rothko, the default theme', () => {
  test('RT1 rothko is bundled and is the default in light and in dark, AAA in both', () => {
    expect(Object.keys(BUNDLED)).toContain('rothko');
    const s = new T.ThemeStore();
    expect(s.problems).toEqual([]);
    expect(s.themeID(light)).toBe('rothko'); expect(s.themeID(dark)).toBe('rothko');
    expect(T.DEFAULT_LIGHT_ID).toBe('rothko'); expect(T.DEFAULT_DARK_ID).toBe('rothko');
    expect(s.cards(light).find((c) => c.id === 'rothko')?.contrast).toBe('AAA');
    for (const h of [light, dark]) {
      const t = s.current(h);
      expect(T.contrastProblem(t)).toBeNull();
      for (const [a, b] of [[t.fg, t.paper], [t.fg, t.paper2], [t.muted, t.paper], [t.muted, t.paper2]]) expect(T.ratio(T.rgb(a)!, T.rgb(b)!)).toBeGreaterThanOrEqual(7);
      expect(T.ratio(T.rgb(t.onAccent)!, T.rgb(t.accent)!)).toBeGreaterThanOrEqual(4.5);
    }
    expect(s.current(light).accent).toBe('#0B6B6B'); expect(s.current(light).accent2).toBe('#9E2119'); expect(s.current(dark).paper).toBe('#1A0908');
    expect(T.defaultTheme().paper).toBe(s.current(light).paper);                        // the fallback in a store with no theme is the same paper
  });
});

describe('no line structures a page', () => {
  const DIVIDERS = /\b(MastheadRule|CeramicDivider|RowRule|Hairline)\b/;
  test('RT2 no page uses a divider component, a border width of 1, a border style or colour, or a 1 point rule box', () => {
    const bad: string[] = [];
    for (const f of contracts) for (const [i, l] of code(f).entries()) {
      const hit = DIVIDERS.test(l) || /border(-(top|bottom|left|right))?-width=1\b/.test(l) || /border-(top|bottom|left|right)-style=/.test(l) || l.includes('border-style=') || /border(-(top|bottom|left|right))?-color=/.test(l)
        || (/\b(height|width)=1(\s|$)/.test(l) && /\b(th|t)\.rule\b/.test(l)) || /\boutline(-width)?=/.test(l);
      if (hit) bad.push(`${f}:${i + 1}: ${l.trim().slice(0, 110)}`);
    }
    expect(bad).toEqual([]);
  });
  test('RT3 the rule colour paints only a progress track, a level meter or the sheet grabber (3 to 10 points thick)', () => {
    const bad: string[] = [];
    for (const f of contracts) for (const l of code(f)) {
      if (!/\b(th|t)\.rule\b/.test(l)) continue;
      if (!/\bheight=(3|4|6|10)\b/.test(l)) bad.push(`${f}: ${l.trim().slice(0, 120)}`);
    }
    expect(bad).toEqual([]);
  });
  test('RT4 the divider components are gone from every file that defined them', () => {
    for (const f of contracts) for (const l of code(f)) expect(/^component (MastheadRule|CeramicDivider|RowRule|Hairline)\b/.test(l)).toBe(false);
  });
  test('RT5 type, space and tonal fields do the structuring', () => {
    const ui = read('ui.contract');
    expect(ui).toContain('component Breath');
    expect(ui).toMatch(/text label role="heading" aria-level=2 font-family=th\.fontLabel[^\n]*letter-spacing=1\.3 text-transform="uppercase" color=th\.muted/);
    expect(ui).toContain('border-radius=th.radiusCard background-color=th.paper2');          // ListGroup: a tonal field
    expect(ui).not.toMatch(/box-shadow=[^\n]*inset/);                                        // no inset edge
    for (const f of ['paper.contract', 'settings.contract']) expect(read(f)).toContain('Breath(size=');
    for (const f of ['paper.contract', 'radio.contract', 'launcher.contract']) expect(read(f)).toContain('CeramicOrnament()');
    for (const f of ['files', 'mail', 'content', 'podcasts', 'textures']) expect(read(`${f}.contract`)).toContain('border-radius=th.radiusControl border-width=0 background-color=th.paper2');
  });
});

describe('the Gzhel ornaments, theme-coloured and without a single line', () => {
  /** The lines of one component of ornament.contract, comments removed. */
  const component = (name: string): string[] => {
    const ls = code('ornament.contract');
    const start = ls.findIndex((l) => l.startsWith(`component ${name}`));
    expect(start).toBeGreaterThanOrEqual(0);
    const end = ls.findIndex((l, i) => i > start && /^component /.test(l));
    return ls.slice(start, end === -1 ? undefined : end);
  };
  for (const name of ['MastheadOrnament', 'CeramicOrnament']) {
    test(`RT7 ${name} is centered SVG painted only in th.accent and th.accent2, with no box, rule, border or horizontal line`, () => {
      const body = component(name);
      const text = body.join('\n');
      expect(text).toMatch(/row justify-content="center" width="100%"/);
      expect(text).toContain('svg viewBox=');
      expect(body.some((l) => /^\s+box\s/.test(l))).toBe(false); expect(text).not.toMatch(/\bheight=1(\s|$)/);
      expect(text).not.toMatch(/\b(th|t)\.rule\b/); expect(text).not.toMatch(/\bborder-(width|style|color|top|bottom|left|right)\b|\bborder=|\boutline|background-color=/);
      const shapes = body.filter((l) => /^\s+(path|circle)\b/.test(l));
      expect(shapes.length).toBeGreaterThanOrEqual(5);
      for (const l of shapes) {
        expect(l).toMatch(/(fill|stroke)=th\.accent2?(\s|$)/);
        expect(l).not.toMatch(/th\.(fg|rule|muted|paper|danger)/);
        // never a straight horizontal line: a path is a closed petal or a curve, never "M x y L x2 y" at the same y
        const d = /d="([^"]*)"/.exec(l)?.[1] ?? '';
        if (/^M[\d. ]+L/.test(d) && !/C/.test(d)) expect(/ Z$/.test(d)).toBe(true);
      }
    });
  }
  test('RT7 the rosette is 96x16 and the section ornament 48x12, and the old line components stay gone', () => {
    expect(component('MastheadOrnament').join('\n')).toContain('svg viewBox="0 0 96 16" width=96 height=16');
    expect(component('CeramicOrnament').join('\n')).toContain('svg viewBox="0 0 48 12" width=48 height=12');
    expect(read('ornament.contract')).not.toMatch(/component (MastheadRule|CeramicDivider)/);
  });
  test('RT7 the mastheads and the section breaks hold the ornaments', () => {
    for (const f of ['radio.contract', 'paper.contract']) {
      const c = read(f);
      expect(c).toMatch(/use [^\n]*MastheadOrnament[^\n]* from "\.\/ornament\.contract"/);
      expect((c.match(/^\s+MastheadOrnament\(\)$/gm) ?? []).length).toBe(1);
    }
    for (const f of ['radio.contract', 'paper.contract', 'launcher.contract']) expect(read(f)).toMatch(/^\s+CeramicOrnament\(\)$/m);
    const launcher = read('launcher.contract');
    expect(launcher.indexOf('CeramicOrnament()')).toBeGreaterThan(launcher.indexOf('KeyGlyph(slug="settings"'));
    expect(launcher.indexOf('CeramicOrnament()')).toBeLessThan(launcher.indexOf('SectionHeader(label="In the deck, top first")'));
  });
});

describe('the app icon files', () => {
  const png = (n: string): Buffer => readFileSync(dir + `assets/appicon/${n}.png`);
  test('RT6 three opaque 1024 RGB PNGs, each different', () => {
    for (const n of ['default', 'dark', 'tinted']) {
      const b = png(n);
      expect(b.subarray(1, 4).toString()).toBe('PNG'); expect(b.readUInt32BE(16)).toBe(1024); expect(b.readUInt32BE(20)).toBe(1024);
      expect(b[24]).toBe(8); expect(b[25]).toBe(2);                                      // 8-bit, colour type 2: RGB, no alpha
    }
    expect(png('default').equals(png('dark'))).toBe(false); expect(png('default').equals(png('tinted'))).toBe(false);
  });
});
