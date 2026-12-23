// The Rothko design system (owner, 2026-12-19): Cinnabar, Verdigris, Chardonnay as the default theme, and no line anywhere that structures a page: type, negative space and tonal fields do it.
// Failure list (written before the code; each line has a test):
//  RT1 rothko is bundled, is the default in both schemes, and passes the contrast gate (AAA) in light and in dark.
//  RT2 a page contract draws a structural line: MastheadRule, CeramicDivider, RowRule or Hairline, a 1px border, a border style or colour, or a 1 point box in the rule colour.
//  RT3 th.rule paints something other than a progress track, a level meter or the sheet's grabber (a bar 3 to 10 points thick).
//  RT4 the dividers' components are still defined (ornament.contract, ui.contract, settings.contract), so a page could use them again.
//  RT5 the page keeps its structure by type and space: Breath exists, the section eyebrow is tracked caps in the muted colour, a field is a tonal field (th.paper2), not a stroke.
//  RT7 the Gzhel ornaments are back, theme-coloured and line-free: MastheadOrnament and CeramicOrnament exist in ornament.contract using only th.accent / th.accent2 SVG paths and circles (no box, no th.rule, no horizontal line),
//      the AUTORADIO and AUTOPAPER mastheads hold MastheadOrnament, and the launcher and the page breaks hold CeramicOrnament.
//  RT8 Red Rothko is a smooth, deep field: no repeating cross-hatch in fieldGround (it read as a plaid mesh on a desktop monitor), the warm glow stays a whisper
//      (cards and the sheet's crown read crimson, not tan), and muted text stays AAA over the strongest point of each wash.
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
  test('RT1 Rothko Triad is bundled and is the default in both hosts (AAA dark oxblood Color Field), and Rothko Daylight is the light Color Field theme (AAA)', () => {
    expect(Object.keys(BUNDLED)).toContain('rothko'); expect(Object.keys(BUNDLED)).toContain('rothko-daylight');
    const s = new T.ThemeStore();
    expect(s.problems).toEqual([]);
    expect(s.themeID(light)).toBe('rothko'); expect(s.themeID(dark)).toBe('rothko');
    expect(T.DEFAULT_LIGHT_ID).toBe('rothko'); expect(T.DEFAULT_DARK_ID).toBe('rothko');
    expect(s.cards(light).find((c) => c.id === 'rothko')?.contrast).toBe('AAA');
    expect(s.cards(light).find((c) => c.id === 'rothko-daylight')?.contrast).toBe('AAA');
    for (const h of [light, dark]) {
      const t = s.current(h);
      expect(t.scheme).toBe('dark'); expect(t.fieldMode).toBe('color-field'); expect(t.fieldStateBloom).toBe(0.15);
      expect(T.contrastProblem(t)).toBeNull();
      for (const [a, b] of [[t.fg, t.paper], [t.fg, t.paper2], [t.muted, t.paper], [t.muted, t.paper2]]) expect(T.ratio(T.rgb(a)!, T.rgb(b)!)).toBeGreaterThanOrEqual(7);
      expect(T.ratio(T.rgb(t.onAccent)!, T.rgb(t.accent)!)).toBeGreaterThanOrEqual(4.5);
    }
    expect(s.current(light).accent).toBe('#27B2AA'); expect(s.current(light).accent2).toBe('#E8C67D'); expect(s.current(dark).paper).toBe('#3A070B');
    expect(T.defaultTheme().paper).toBe(s.current(light).paper);                        // the fallback in a store with no theme is the same paper
    const on = s.current({ scheme: 'light', reduceMotion: true });
    expect(on.fieldMode).toBe('color-field'); expect(on.fieldStateBloom).toBe(0); expect(on.fieldGround).not.toBe('none');
    s.setTheme('rothko-daylight'); const d = s.current(light);
    expect(d.id).toBe('rothko-daylight'); expect(d.scheme).toBe('light'); expect(d.paper).toBe('#ECD5A4'); expect(d.fieldMode).toBe('color-field');
    expect(T.contrastProblem(d)).toBeNull(); expect(T.ratio(T.rgb(d.fg)!, T.rgb(d.paper)!)).toBeGreaterThanOrEqual(7);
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
      // The owner asked for streetlight window controls (2026-12-23): an unfocused 12pt close/minimize/maximize dot is th.rule in desk-stage.contract.
      if (f.endsWith('desk-stage.contract') && l.includes('border-radius=999')) continue;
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

describe('Red Rothko is a deep field, not a plaid or a tan smudge', () => {
  const layers = (css: string): { c: [number, number, number]; a: number }[] => css.split('radial-gradient(').slice(1).map((l) => {
    const m = l.match(/rgba\((\d+),(\d+),(\d+),([\d.]+)\)/)!;            // the first stop of a layer is its strongest
    return { c: [Number(m[1]), Number(m[2]), Number(m[3])], a: Number(m[4]) };
  });
  // the washes are centred in different places, so each is checked alone, at its own centre
  const over = (base: [number, number, number], l: { c: [number, number, number]; a: number }): [number, number, number] => base.map((v, i) => v * (1 - l.a) + l.c[i]! * l.a) as [number, number, number];
  for (const id of ['rothko', 'rothko-daylight']) test(`RT8 ${id} under both system schemes`, () => {
    const s = new T.ThemeStore(); s.setTheme(id);
    for (const host of [light, dark]) {
      const t = s.current(host);
      expect(t.id).toBe(id); expect(t.scheme).toBe(id === 'rothko' ? 'dark' : 'light');
      expect(t.fieldGround).not.toContain('repeating-');
      const gold = T.rgb(t.underpaintingGlow)!.join(',');
      for (const g of [t.fieldCard, t.fieldSheetCrown]) for (const l of layers(g)) if (l.c.join(',') === gold) expect(l.a).toBeLessThanOrEqual(0.10);
      for (const [g, base] of [[t.fieldGround, t.paper], [t.fieldCard, t.paper2], [t.fieldSheetCrown, t.paper]] as const) {
        for (const l of layers(g)) {
          const at = over(T.rgb(base)!, l);
          expect([g.slice(0, 40), T.ratio(T.rgb(t.muted)!, at) >= 7]).toEqual([g.slice(0, 40), true]);
          expect(T.ratio(T.rgb(t.fg)!, at)).toBeGreaterThanOrEqual(7);
        }
      }
    }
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
    expect(launcher.indexOf('CeramicOrnament()')).toBeLessThan(launcher.indexOf('SectionHeader(label="Open pages, recent first")'));
  });
  test('RT7 the GzhelAxis seam is pure-SVG paths and circles in th.accent/th.accent2 only: no box, rule, border, line or stroke spanning the row, and reduced motion disables animation', () => {
    const axis = read('axis.contract');
    const ls = code('axis.contract').map((l) => l.replace(/(^|\s)\/\/.*$/, ''));
    const start = ls.findIndex((l) => l.startsWith('component GzhelAxis'));
    const end = ls.findIndex((l, i) => i > start && l.startsWith('component AxisView'));
    expect(start).toBeGreaterThanOrEqual(0); expect(end).toBeGreaterThan(start);
    const body = ls.slice(start, end).join('\n');
    expect(body).toContain('svg viewBox="0 0 72 20" width=72 height=20');
    expect(ls.slice(start, end).some((l) => /^\s+box\b/.test(l))).toBe(false);
    expect(body).not.toMatch(/\bth\.rule\b/);
    expect(body).not.toMatch(/\bheight=1(\s|$)/);
    expect(body).not.toMatch(/\bborder-(width|style|color|top|bottom|left|right)\b|\bborder=|\boutline/);
    const svgStart = body.indexOf('svg viewBox="0 0 72 20"');
    const svgEnd = body.indexOf('\n      button', svgStart);
    const svg = body.slice(svgStart, svgEnd < 0 ? undefined : svgEnd);
    expect(svg).not.toMatch(/<line\b|\bstroke=|\bstroke-/);
    const shapes = svg.split('\n').filter((l) => /^\s+(path|circle)\b/.test(l));
    expect(shapes.length).toBeGreaterThanOrEqual(10);
    for (const l of shapes) expect(l).toMatch(/(fill|stroke)=[^\s]*th\.accent2?|th\.accent2?/);
    for (const l of shapes) expect(l).not.toMatch(/th\.(fg|rule|muted|paper|danger)/);
    expect(axis).toContain('derive still = th.reducedMotion');
    expect(axis).toContain('(still or dragging) ? "none"');
    expect(axis).toContain('(th.reducedMotion or panning) ? "none"');
  });
});

describe('Color Field surfaces in the Exact contracts', () => {
  test('C1 viewport ground, masthead wash, player bloom, quote bars, sheet crown and dock glow are wired for Color Field only', () => {
    for (const f of ['app.contract', 'radio.contract', 'paper.contract', 'reader.contract', 'pages.contract']) expect(read(f)).toContain('th.fieldGround');
    expect(read('app.contract')).toContain('background-image=(th.fieldMode == "color-field" ? th.fieldGround : "none")');
    expect(read('ornament.contract')).not.toContain('component FieldWash');
    for (const f of ['radio.contract', 'paper.contract']) {
      const c = read(f);
      expect(c).toContain('MastheadOrnament()');
      expect(c).not.toContain('FieldWash');
    }
    const radio = read('radio.contract');
    expect(radio).toContain('th.fieldCardElevated'); expect(radio).toContain('opacity=(rp.playing ? th.fieldStateBloom : 0)');
    expect(radio).toContain('transition=(th.reducedMotion ? "none" : `opacity ${th.motionFastMs}ms ease`)');
    // Segment text has no vertical bar (owner, 2026-12-19); Play/Pause is a borderless accent editorial control, never a flat colored box; no opaque statusbar-band clips the page or canvas at the top safe area.
    expect(radio).not.toContain('th.fieldQuoteBar');
    const playBlock = radio.slice(radio.indexOf('testId="radio-play"'), radio.indexOf('testId="radio-fwd15"'));
    expect(playBlock).not.toContain('background-color=th.accent');
    expect(playBlock).toContain('background-color="transparent"');
    expect(playBlock).toContain('color=th.accent');
    expect(radio).not.toContain('testId="radio-statusbar-band"');
    expect(read('reader.contract')).toContain('background-image=th.fieldQuoteBar');
    const ui = read('ui.contract');
    for (const c of ['Card', 'CardFill', 'PaperCard', 'ListGroup']) {
      const start = ui.indexOf(`component ${c}`); const end = ui.indexOf('component ', start + 8);
      const body = ui.slice(start, end === -1 ? undefined : end);
      expect(body).toContain('background-image=(th.fieldMode == "color-field" ? th.fieldCard : "none")');
    }
    const layer = ui.slice(ui.indexOf('component Layer'), ui.indexOf('component PaperCard'));
    expect(layer).toContain('background-image=(th.fieldMode == "color-field" ? th.fieldSheetCrown : "none")');
    expect(layer).toContain('box-shadow=(th.fieldMode == "color-field" ? th.shadow3 :');
    const bar = read('bar.contract');
    expect(bar).toContain('box-shadow=(th.fieldMode == "color-field" ? th.shadow2 :');
    expect(bar).toContain('background-image=(th.fieldMode == "color-field" ? th.fieldSheetCrown : "none")');
    expect(bar).toContain('background-image=(th.fieldMode == "color-field" ? th.fieldDockGlow : "none")');
    expect(bar).toContain('micOn or heardNow or st == "listening" or st == "talking" ? "listening"');
    expect(bar).toContain('simplexMode == "listening" or simplexMode == "thinking") and th.fieldStateBloom > 0');
    expect(bar).toContain('min(1, th.fieldStateBloom * 4.5)');
    expect(bar).toContain('transition=(still ? "none" : `opacity ${th.motionFastMs}ms ease`)');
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
