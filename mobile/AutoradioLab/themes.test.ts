// The themes in shared code under bun test (themes.ts). Ported from the Swift tests this replaces: ThemeDefaultsTests (D1-D12), the ThemeLoaderTests of SettingsDataTests (F1-F7), ThemeLensTests (L1-L3),
// the two theme tests of SpineTests, DesignRulesTests R1 (radii) and TypographyRulesTests T8 (role faces). Then what the move adds:
// Failure list (written before the code; each line has a test):
//  D1-D12 the default pair (Rothko in light and in dark: Cinnabar, Verdigris, Chardonnay), an explicit mode, a chosen theme that survives a relaunch, the default never stored as a choice, removing the chosen theme,
//         nothing shadows a bundled theme, a single-scheme theme locks the mode, the Default card previews the pair and is first.
//  F1-F7  the contrast gate, faces, CSS in a value, a missing role or wrong version, the type scale, reduced motion, a dark-only theme never shown light, an install that survives a relaunch and writes nothing when refused, problems not duplicated.
//  L1-L3  the lens.   S1 S2 the bundled six load in both schemes; an unreadable theme is refused.   R1 the radius rule.   T8 the role faces.
//  M1  every file in mobile/themes is imported by themes-bundled.ts (a new theme file is not silently left out).
//  H1  the host facts decide: the system scheme and Reduce Motion come in as arguments; Android (no native handle) gets the same themes.
//  K1  the choice is kept in app:/data (a relaunch finds it); the default writes no theme; a removed theme clears it; a file dropped in the folder is read.
//  G1  the migration: a phone with the old choice and old themes keeps both; once; nothing is asked again; a failed write leaves the old copy and tries again; a choice made here wins; no native, nothing happens.
//  X1  the Texture fetch: the words for 404, 422, refused, locked; the demo document; nothing written for a theme that is refused; a bundled id is refused.
//  Z1  the sources answer the shapes the contracts bind (every field of Theme, ThemeExtras and ThemeCard).
import { beforeEach, describe, expect, test } from 'bun:test';
import { readdirSync, readFileSync } from 'node:fs';
import * as T from './themes.ts';
import { BUNDLED } from './themes-bundled.ts';
import { resetSeam, bindNative, HTTPError, SignedOutError, type Reply } from './api.ts';
import { WORDS } from './words.ts';
import demoJSON from './fixtures/texture/theme-ember.json';

const ALL = ['chrome-pastel', 'depth', 'gzhel', 'lantern', 'liquid-metal', 'newsprint', 'rothko', 'rothko-daylight', 'signal'];
const light: T.Host = { scheme: 'light', reduceMotion: false };
const dark: T.Host = { scheme: 'dark', reduceMotion: false };
const doc = (id: string, extra: Record<string, unknown> = {}): Record<string, unknown> => ({ schema_version: 3, id, name: id.toUpperCase(), colors: { paper: '#FFFFFF', fg: '#111111', muted: '#444444', accent: '#0000CC', onAccent: '#FFFFFF' }, ...extra });
const colors = (c: Record<string, unknown>): Record<string, unknown> => ({ colors: { paper: '#FFFFFF', fg: '#000000', muted: '#444444', accent: '#0000AA', onAccent: '#FFFFFF', ...c } });

/** A real in-memory file system: files and folders, rm removes a folder's children, readdir lists them. */
function memFs(failWrites = false) {
  const files = new Map<string, Uint8Array>();
  const kids = (p: string) => [...files.keys()].filter((k) => k.startsWith(p + '/'));
  const fs = {
    atomicWriteFile: async (p: string, b: Uint8Array) => { if (failWrites) throw new Error('disk full'); files.set(p, b); },
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b; },
    rm: async (p: string) => { files.delete(p); for (const k of kids(p)) files.delete(k); },
    mkdir: async () => undefined,
    readdir: async (p: string) => { const k = kids(p); if (!k.length) throw new Error('ENOENT'); return [...new Set(k.map((x) => x.slice(p.length + 1).split('/')[0]))]; },
  };
  const put = (p: string, text: string) => files.set(p, new TextEncoder().encode(text));
  const text = (p: string) => (files.has(p) ? new TextDecoder().decode(files.get(p)!) : null);
  return { files, put, text, storage: { fs, sqlite: {} } as never };
}
const demo = (): Record<string, unknown> => JSON.parse(JSON.stringify(demoJSON));
const reply = (body: unknown): Reply => ({ body, serverTime: 0, raw: '' });
const kept = (m: ReturnType<typeof memFs>) => JSON.parse(m.text(T.CHOICE_FILE) ?? 'null');
beforeEach(() => { resetSeam(); T.resetThemes(); });
const store = (bundled?: Record<string, unknown>) => new T.ThemeStore(bundled);

describe('the default pair (ThemeDefaultsTests)', () => {
  test('D1 a light scheme shows Rothko Triad (dark-only) as the default', () => {
    const s = store();
    expect(s.themeID(light)).toBe('rothko');
    expect(s.current(light).id).toBe('rothko'); expect(s.current(light).scheme).toBe('dark'); expect(s.current(light).paper).toBe('#3A070B');
    expect(s.list(light).find((t) => t.current)?.id).toBe('rothko');
  });
  test('D2 a dark scheme shows Rothko Triad; the Default card is the one in use and comes first', () => {
    const s = store();
    expect(s.themeID(dark)).toBe('rothko');
    expect(s.current(dark).scheme).toBe('dark'); expect(s.current(dark).paper).toBe('#3A070B');
    expect(s.cards(dark).find((c) => c.current)?.id).toBe('default');
    expect(s.cards(dark)[0].id).toBe('default'); expect(s.cards(dark)[0].paper).toBe('#3A070B');
  });
  test('D3 an explicit mode keeps the default pair on Rothko Triad (limited to its dark scheme)', () => {
    const a = store(); a.setMode('dark');
    expect(a.themeID(light)).toBe('rothko'); expect(a.effectiveScheme(light)).toBe('dark'); expect(a.current(light).paper).toBe('#3A070B');
    const b = store(); b.setMode('light');
    expect(b.themeID(dark)).toBe('rothko'); expect(b.effectiveScheme(dark)).toBe('dark'); expect(b.current(dark).paper).toBe('#3A070B');
  });
  test('D4 a chosen theme wins in either scheme and after a relaunch', async () => {
    const m = memFs();
    let s = await T.themeStore(m.storage);
    await T.themeSet('depth', m.storage);
    expect(s.themeID(dark)).toBe('depth'); expect(s.current(dark).scheme).toBe('dark');
    T.resetThemes();                                                              // a relaunch
    s = await T.themeStore(m.storage);
    expect(s.themeID(light)).toBe('depth');
    await T.schemeSet('dark', m.storage); expect(s.themeID(light)).toBe('depth');
  });
  test('D5 the default is not stored as a choice, and it follows the mode', async () => {
    const m = memFs();
    const s = await T.themeStore(m.storage);
    s.current(dark); s.cards(dark); s.themeID(dark); await T.schemeSet('light', m.storage); s.current(dark);
    expect(kept(m).theme).toBeNull();
    expect(s.themeID(dark)).toBe('rothko'); expect(s.current(dark).scheme).toBe('dark');
  });
  test('D6 both defaults pass the gate and carry every token', () => {
    const s = store(); expect(s.problems).toEqual([]);
    for (const [mode, id] of [['light', 'rothko'], ['dark', 'rothko']] as const) {
      s.setMode(mode);
      expect(s.themeID(light)).toBe(id);
      const t = s.current(light);
      expect(t.scheme).toBe('dark');
      expect(t.scrim).not.toBe(''); expect(t.scrim).not.toBe('rgba(0,0,0,.7)'); expect(t.onScrim).not.toBe('');
      expect(t.barBacking).toBe(0.96); expect(t.layerBacking).toBe(0.96); expect(t.material2).toBe('solid'); expect(t.material3).toBe('solid'); expect(t.lensStyle).toBe('B'); expect(t.lensWash).toBe(0.96);
      expect(T.ratio(T.rgb(t.fg)!, T.rgb(t.paper)!)).toBeGreaterThanOrEqual(4.5);
      expect(T.ratio(T.rgb(t.muted)!, T.rgb(t.paper2)!)).toBeGreaterThanOrEqual(4.5);
      expect(T.ratio(T.rgb(t.onScrim)!, T.rgb('#000000')!)).toBeGreaterThanOrEqual(4.5);
    }
  });
  test('D7 the body reads in the serif and the labels in the sans (editorial type)', () => {
    for (const mode of ['light', 'dark']) { const s = store(); s.setMode(mode); expect(s.current(light).fontRead).toBe('ui-serif'); expect(s.current(light).fontUi).toBe('system-ui'); expect(s.current(light).scale).toBe('editorial'); }
  });
  test('D8 removing the chosen theme returns to the default and clears the kept choice', async () => {
    const m = memFs();
    const s = await T.themeStore(m.storage);
    await T.themeFromTexture('t1', m.storage, { net: async () => reply({ doc_id: 't1', theme: doc('ember') }) });
    await T.themeSet('ember', m.storage); expect(s.themeID(dark)).toBe('ember');
    await T.themeRemove('ember', m.storage);
    expect(kept(m).theme).toBeNull(); expect(s.themeID(dark)).toBe('rothko');
    expect(m.files.has(`${T.THEMES_DIR}/texture-ember.json`)).toBe(false);
  });
  test('D9 nothing replaces a bundled theme (an install, a file, the reserved id), and removing it does nothing', async () => {
    const m = memFs();
    m.put(`${T.THEMES_DIR}/chrome-pastel.json`, JSON.stringify(doc('chrome-pastel', { name: 'Fake' })));
    const s = await T.themeStore(m.storage);
    const paper = s.current(light).paper;
    expect(() => s.installFromTexture(doc('chrome-pastel', { name: 'Fake' }))).toThrow();
    expect(s.cards(light).find((c) => c.id === 'chrome-pastel')?.name).toBe('Chrome Pastel'); expect(s.current(light).paper).toBe(paper);
    expect(s.problems.some((p) => p.includes('bundled'))).toBe(true);
    const ack = await T.themeFromTexture('x', m.storage, { net: async () => reply({ theme: doc('chrome-pastel') }) });
    expect(ack.ok).toBe(false); expect(m.files.has(`${T.THEMES_DIR}/texture-chrome-pastel.json`)).toBe(false);
    await T.themeRemove('chrome-pastel', m.storage);
    expect(s.themeID(light)).toBe('rothko'); expect(s.current(light).paper).toBe(paper);
    expect(() => s.installFromTexture(doc('default'))).toThrow();
  });
  test('D10 a chosen single-scheme theme locks the mode honestly; a two-scheme theme or the Default gives it back', () => {
    const s = store(); s.setMode('dark');
    s.setTheme('chrome-pastel');
    expect(s.lockedScheme).toBe('light'); expect(s.schemeMode).toBe('light');
    s.setMode('dark');
    expect(s.schemeMode).toBe('light'); expect(s.effectiveScheme(dark)).toBe('light');
    expect(s.current(dark).scheme).toBe('light'); expect(s.current(dark).id).toBe('chrome-pastel');
    s.setTheme('depth');
    expect(s.lockedScheme).toBeNull(); expect(s.schemeMode).toBe('dark'); expect(s.current(light).scheme).toBe('dark');
    s.setTheme('chrome-pastel'); s.setTheme('default');
    expect(s.lockedScheme).toBeNull(); expect(s.schemeMode).toBe('dark');
    expect(s.themeID(light)).toBe('rothko'); expect(s.current(light).scheme).toBe('dark');
  });
  test('D12 the Default card previews the default, not the chosen theme', () => {
    const l = store(); l.setTheme('lantern');
    expect(l.cards(light)[0].id).toBe('default'); expect(l.cards(light)[0].paper).toBe('#3A070B');
    expect(l.cards(light)[0].name).toBe('Default');
    const d = store(); d.setTheme('depth');
    expect(d.cards(dark)[0].paper).toBe('#3A070B');
    const k = store(); k.setTheme('chrome-pastel');                               // light-locked, the phone asks dark: every card shows the scheme in force (light)
    expect(k.cards(dark)[0].paper).toBe('#3A070B');                                 // the default pair is Rothko Triad, limited to its own dark scheme
  });
  test('D11 the Default entry is first, clears the choice, and is in use only without one; it survives a relaunch', async () => {
    const m = memFs();
    let s = await T.themeStore(m.storage);
    expect(s.cards(light)[0].id).toBe('default'); expect(s.cards(light)[0].name).toBe('Default');
    expect(s.cards(light).filter((c) => c.current).map((c) => c.id)).toEqual(['default']);
    await T.themeSet('lantern', m.storage);
    expect(s.cards(light).filter((c) => c.current).map((c) => c.id)).toEqual(['lantern']); expect(kept(m).theme).toBe('lantern');
    await T.themeSet('default', m.storage);
    expect(kept(m).theme).toBeNull(); expect(s.cards(light).filter((c) => c.current).map((c) => c.id)).toEqual(['default']); expect(s.themeID(light)).toBe('rothko');
    T.resetThemes(); s = await T.themeStore(m.storage); expect(s.themeID(light)).toBe('rothko');
  });
});

describe('the loader (ThemeLoaderTests)', () => {
  test('F1 the bundled themes all load and pass the gate', () => { const s = store(); expect(s.problems).toEqual([]); expect(s.list(light).map((t) => t.id).sort()).toEqual(ALL); });
  test('F1 newsprint dark passes onAccent on accent', () => {
    const s = store(); s.setTheme('newsprint'); s.setMode('dark');
    const t = s.current(light); expect(t.scheme).toBe('dark');
    expect(T.ratio(T.rgb(t.onAccent)!, T.rgb(t.accent)!)).toBeGreaterThanOrEqual(3);
  });
  test('F1 signal, gzhel and rothko are high contrast (AAA) and lantern AA', () => {
    const by = Object.fromEntries(store().cards(light).map((c) => [c.id, c]));
    expect(by.signal.contrast).toBe('AAA'); expect(by.gzhel.contrast).toBe('AAA'); expect(by.rothko.contrast).toBe('AAA'); expect(by['rothko-daylight'].contrast).toBe('AAA'); expect(by.lantern.contrast).toBe('AA');
  });
  test('Gzhel loads in light (porcelain & cobalt) and dark (kiln night) with AAA contrast, reduced motion and bundled immutability', () => {
    const s = store();
    s.setTheme('gzhel');
    expect(s.lockedScheme).toBeNull();
    // Light scheme: warm porcelain ground and fired cobalt accent
    const gl = s.current(light);
    expect(gl.id).toBe('gzhel'); expect(gl.name).toBe('Gzhel'); expect(gl.scheme).toBe('light'); expect(gl.schemes).toBe('light,dark');
    expect(gl.paper).toBe('#F9FAFD'); expect(gl.paper2).toBe('#ECF2FA'); expect(gl.accent).toBe('#1440A6');
    expect(gl.fontHead).toBe('ui-serif'); expect(gl.fontText).toBe('ui-serif'); expect(gl.fontLabel).toBe('system-ui');
    expect(gl.material2).toBe('glass'); expect(gl.material3).toBe('glass');
    expect(T.contrastProblem(gl)).toBeNull();
    expect(T.ratio(T.rgb(gl.fg)!, T.rgb(gl.paper)!)).toBeGreaterThanOrEqual(7);
    expect(T.ratio(T.rgb(gl.muted)!, T.rgb(gl.paper2)!)).toBeGreaterThanOrEqual(7);
    expect(T.ratio(T.rgb(gl.onAccent)!, T.rgb(gl.accent)!)).toBeGreaterThanOrEqual(4.5);
    expect(T.ratio(T.rgb(gl.accent)!, T.rgb(gl.paper)!)).toBeGreaterThanOrEqual(4.5);
    // Dark scheme: midnight cobalt porcelain
    const gd = s.current(dark);
    expect(gd.id).toBe('gzhel'); expect(gd.scheme).toBe('dark');
    expect(gd.paper).toBe('#0A1324'); expect(gd.paper2).toBe('#12203B'); expect(gd.accent).toBe('#74B0FF');
    expect(T.contrastProblem(gd)).toBeNull();
    expect(T.ratio(T.rgb(gd.fg)!, T.rgb(gd.paper)!)).toBeGreaterThanOrEqual(7);
    expect(T.ratio(T.rgb(gd.muted)!, T.rgb(gd.paper2)!)).toBeGreaterThanOrEqual(7);
    expect(T.ratio(T.rgb(gd.onAccent)!, T.rgb(gd.accent)!)).toBeGreaterThanOrEqual(4.5);
    expect(T.ratio(T.rgb(gd.accent)!, T.rgb(gd.paper)!)).toBeGreaterThanOrEqual(4.5);
    // Reduced motion zeroes entrance, stagger, and mark drift
    const gr = s.current({ scheme: 'light', reduceMotion: true });
    expect(gr.reducedMotion).toBe(true); expect(gr.motionEnterMs).toBe(0); expect(gr.staggerMs).toBe(0); expect(gr.markDriftS).toBe(0); expect(gr.behindScale3).toBe(1);
    // Bundled immutability: cannot be shadowed or removed
    expect(() => s.installFromTexture(doc('gzhel', { name: 'Fake Gzhel' }))).toThrow();
    expect(s.remove('gzhel')).toBe(false);
  });
  test('Rothko Triad is the default in both hosts, passes AAA, is dark-only Color Field with a deep oxblood lens and cannot be shadowed or removed', () => {
    const s = store();
    expect(s.lockedScheme).toBeNull(); expect(s.choice.theme).toBeNull();
    const rl = s.current(light); const rd = s.current(dark);
    expect(rl.id).toBe('rothko'); expect(rl.name).toBe('Rothko Triad'); expect(rl.scheme).toBe('dark'); expect(rl.schemes).toBe('dark');
    expect(rd.id).toBe('rothko'); expect(rd.scheme).toBe('dark'); expect(rd.paper).toBe('#3A070B');
    expect([rd.paper, rd.paper2, rd.fg, rd.muted, rd.accent, rd.accent2]).toEqual(['#3A070B', '#560D13', '#F4ECE2', '#D6BEA6', '#27B2AA', '#E8C67D']);
    expect([rd.success, rd.danger, rd.onAccent, rd.rule, rd.scrim, rd.onScrim]).toEqual(['#35BCB4', '#FF8577', '#072221', 'rgba(223,172,84,0.18)', 'rgba(26,4,6,0.88)', '#F4ECE2']);
    expect([rd.fieldMode, rd.fieldElevated, rd.signalLuminous, rd.underpaintingGlow, rd.fieldStateBloom]).toEqual(['color-field', '#6B131A', '#35BCB4', '#DFAC54', 0.15]);
    for (const t of [rl, rd]) {
      expect(T.contrastProblem(t)).toBeNull(); expect(T.contrastLevel(T.decode(BUNDLED.rothko))).toBe('AAA');
      expect(T.ratio(T.rgb(t.fg)!, T.rgb(t.paper)!)).toBeGreaterThanOrEqual(7); expect(T.ratio(T.rgb(t.fg)!, T.rgb(t.paper2)!)).toBeGreaterThanOrEqual(7);
      expect(T.ratio(T.rgb(t.muted)!, T.rgb(t.paper)!)).toBeGreaterThanOrEqual(7); expect(T.ratio(T.rgb(t.muted)!, T.rgb(t.paper2)!)).toBeGreaterThanOrEqual(7);
      expect(T.ratio(T.rgb(t.onAccent)!, T.rgb(t.accent)!)).toBeGreaterThanOrEqual(4.5); expect(T.ratio(T.rgb(t.accent)!, T.rgb(t.paper)!)).toBeGreaterThanOrEqual(4.5);
      expect(T.ratio(T.rgb(t.accent2)!, T.rgb(t.paper)!)).toBeGreaterThanOrEqual(4.5); expect(T.ratio(T.rgb(t.onScrim)!, T.rgb('#000000')!)).toBeGreaterThanOrEqual(4.5);
      expect(t.fontRead).toBe('ui-serif'); expect(t.fontUi).toBe('system-ui'); expect(t.fontMono).toBe('ui-monospace'); expect(t.scale).toBe('editorial');
      expect(t.radiusCard).toBe(12); expect(t.radiusPill).toBeLessThanOrEqual(6); expect(t.radiusRules).toBe(0);
      expect([t.edge1, t.edge2, t.edge3]).toEqual(['none', 'none', 'none']);
      expect(t.shadow1).toContain('rgba(43,7,9'); expect(t.shadow1).not.toContain('#000000');
      expect(t.material2).toBe('solid'); expect(t.material3).toBe('solid'); expect(t.lensStyle).toBe('B'); expect(t.lensWash).toBe(0.96);
      expect(t.barBacking).toBe(0.96); expect(t.layerBacking).toBe(0.96);
      for (const g of [t.fieldGround, t.fieldCard, t.fieldCardElevated, t.fieldWashRule, t.fieldQuoteBar, t.fieldSheetCrown, t.fieldDockGlow]) {
        expect(g).not.toBe('none'); expect(g).not.toMatch(/url\(|calc\(|var\(|;/); expect((g.match(/gradient\(/g) ?? []).length).toBeGreaterThanOrEqual(1); expect((g.match(/gradient\(/g) ?? []).length).toBeLessThanOrEqual(4);
      }
    }
    // switching: a chosen theme wins, and clearing it returns to Rothko Triad
    s.setTheme('rothko-daylight'); expect(s.current(dark).id).toBe('rothko-daylight'); expect(s.current(dark).scheme).toBe('light');
    s.setTheme('default'); expect(s.choice.theme).toBeNull(); expect(s.cards(light)[0].paper).toBe('#3A070B'); expect(s.cards(light).find((c) => c.id === 'rothko')?.name).toBe('Rothko Triad');
    expect(s.list(light).map((t) => t.id)).toContain('rothko');
    expect(() => s.installFromTexture(doc('rothko', { name: 'Fake Rothko' }))).toThrow(); expect(s.remove('rothko')).toBe(false); expect(s.originOf('rothko')).toBe('bundled');
    const rr = s.current({ scheme: 'dark', reduceMotion: true }); expect(rr.motionEnterMs).toBe(0); expect(rr.markDriftS).toBe(0); expect(rr.fieldStateBloom).toBe(0);
  });
  test('Rothko Daylight is bundled, light-only and passes AAA with Color Field tokens', () => {
    expect(Object.keys(BUNDLED)).toContain('rothko-daylight');
    const s = store(); s.setTheme('rothko-daylight');
    expect(s.lockedScheme).toBe('light'); expect(s.schemeMode).toBe('light');
    const dl = s.current(light); const dd = s.current(dark);
    expect(dl.id).toBe('rothko-daylight'); expect(dl.name).toBe('Rothko Daylight'); expect(dl.scheme).toBe('light'); expect(dl.schemes).toBe('light');
    expect(dd.scheme).toBe('light'); expect(dd.paper).toBe('#ECD5A4');
    expect([dl.paper, dl.paper2, dl.fg, dl.muted, dl.accent, dl.accent2]).toEqual(['#ECD5A4', '#FBF1DC', '#2B0709', '#63221B', '#076362', '#9C1D15']);
    expect([dl.onAccent, dl.fieldMode, dl.fieldElevated, dl.signalLuminous, dl.underpaintingGlow, dl.fieldStateBloom]).toEqual(['#FBF1DC', 'color-field', '#FFF7E8', '#128280', '#C94B2B', 0.15]);
    expect(T.contrastProblem(dl)).toBeNull(); expect(T.contrastLevel(T.decode(BUNDLED['rothko-daylight']))).toBe('AAA');
    expect(T.ratio(T.rgb(dl.fg)!, T.rgb(dl.paper)!)).toBeGreaterThanOrEqual(7); expect(T.ratio(T.rgb(dl.fg)!, T.rgb(dl.paper2)!)).toBeGreaterThanOrEqual(7);
    expect(T.ratio(T.rgb(dl.muted)!, T.rgb(dl.paper)!)).toBeGreaterThanOrEqual(7); expect(T.ratio(T.rgb(dl.muted)!, T.rgb(dl.paper2)!)).toBeGreaterThanOrEqual(7);
    expect(T.ratio(T.rgb(dl.onAccent)!, T.rgb(dl.accent)!)).toBeGreaterThanOrEqual(4.5); expect(T.ratio(T.rgb(dl.accent)!, T.rgb(dl.paper)!)).toBeGreaterThanOrEqual(4.5);
    expect([dl.edge1, dl.edge2, dl.edge3]).toEqual(['none', 'none', 'none']); expect(dl.lensStyle).toBe('B'); expect(dl.lensWash).toBe(0.96);
    expect(dl.barBacking).toBe(0.96); expect(dl.layerBacking).toBe(0.96); expect(dl.material3).toBe('solid');
    expect(dl.fieldGround).not.toBe('none'); expect(dl.fieldCard).toContain('radial-gradient'); expect(dl.fieldQuoteBar).toContain('linear-gradient(180deg');
    const red = s.current({ scheme: 'light', reduceMotion: true }); expect(red.fieldStateBloom).toBe(0); expect(red.fieldGround).not.toBe('none');
  });
  test('Color Field schema: field colours and bounds are validated, non-Color-Field themes fall back cleanly', () => {
    const base = (): Record<string, unknown> => JSON.parse(JSON.stringify(BUNDLED.depth));
    const withField = (field: unknown): Record<string, unknown> => { const o = base(); o.id = 'field-test'; o.name = 'Field test'; o.field = field; return o; };
    const okField = () => ({ underpaintingGlow: '#DFAC54', underpaintingMid: '#B9782C', fieldElevated: '#6B131A', signalLuminous: '#35BCB4', featherSpread: 0.85, toothOpacity: 0.032, stateBloom: 0.15 });
    const s = store();
    expect(s.installFromTexture(withField(okField()))).toBe('field-test');
    s.setTheme('field-test'); const ft = s.current(light);
    expect(ft.fieldMode).toBe('color-field'); expect(ft.fieldElevated).toBe('#6B131A'); expect(ft.signalLuminous).toBe('#35BCB4'); expect(ft.underpaintingGlow).toBe('#DFAC54'); expect(ft.fieldStateBloom).toBe(0.15);
    s.installFromTexture(withField(okField()));
    // a partial field falls back to the theme's tokens and defaults
    s.installFromTexture(withField({})); s.setTheme('field-test'); const pf = s.current(light);
    expect(pf.fieldMode).toBe('color-field'); expect(pf.fieldElevated).toBe(pf.paper2); expect(pf.signalLuminous).toBe(pf.accent); expect(pf.underpaintingGlow).toBe(pf.accent2); expect(pf.fieldStateBloom).toBe(0.15);
    // non-Color-Field theme: every field surface is none and bloom is 0
    const d = store(); d.setTheme('depth'); const dt = d.current(light);
    expect(dt.fieldMode).toBe(''); expect(dt.fieldElevated).toBe(dt.paper2); expect(dt.signalLuminous).toBe(dt.accent); expect(dt.underpaintingGlow).toBe(dt.accent2);
    for (const g of [dt.fieldGround, dt.fieldCard, dt.fieldCardElevated, dt.fieldWashRule, dt.fieldQuoteBar, dt.fieldSheetCrown, dt.fieldDockGlow]) expect(g).toBe('none');
    expect(dt.fieldStateBloom).toBe(0);
    // unsafe, transparent or invalid field colours are refused
    for (const bad of ['rgba(223,172,84,0.5)', '#FFFFFF80', 'url(x)', 'red', '#GGGGGG', '#12345', 'rgb(1;2;3)', 'transparent']) {
      const b = store(); expect(() => b.installFromTexture(withField({ ...okField(), underpaintingGlow: bad }))).toThrow();
      expect(b.add(withField({ ...okField(), underpaintingGlow: bad }), 'bad.json', 'file')).toBeNull();
      expect(b.problems.some((x) => /field\.|not hex|transparent|not a colour/.test(x))).toBe(true);
    }
    // numeric bounds: featherSpread [0,1], toothOpacity [0,0.08], stateBloom [0,0.35]
    for (const [k, v] of [['featherSpread', -0.01], ['featherSpread', 1.01], ['toothOpacity', -0.001], ['toothOpacity', 0.081], ['stateBloom', -0.01], ['stateBloom', 0.351]] as const) {
      const b = store(); expect(() => b.installFromTexture(withField({ ...okField(), [k]: v }))).toThrow();
      expect(b.add(withField({ ...okField(), [k]: v }), 'bad.json', 'file')).toBeNull(); expect(b.problems.some((x) => x.includes(`field.${k}`))).toBe(true);
    }
    const wrong = store(); expect(() => wrong.installFromTexture(withField({ ...okField(), featherSpread: 'wide' }))).toThrow();
    const notObj = store(); expect(() => notObj.installFromTexture(withField('color-field'))).toThrow();
    // multiple layers are within Exact's four-gradient ceiling
    for (const g of [ft.fieldGround, ft.fieldCard, ft.fieldCardElevated, ft.fieldWashRule, ft.fieldQuoteBar, ft.fieldSheetCrown, ft.fieldDockGlow]) expect((g.match(/gradient\(/g) ?? []).length).toBeLessThanOrEqual(4);
  });
  test('F2 stacks reduce to the faces Exact resolves', () => {
    expect(T.face("ui-serif, 'Iowan Old Style', Charter, Georgia, serif")).toBe('ui-serif');
    expect(T.face('Inter, Helvetica, sans-serif')).toBe('system-ui');
    expect(T.face("'SF Mono', monospace")).toBe('ui-monospace');
    expect(T.face('ui-rounded')).toBe('ui-rounded');
    expect(T.face('Papyrus, Comic Sans MS')).toBeNull();
    const s = store(); s.setTheme('depth');
    expect(s.current(light).fontRead).toBe('ui-serif'); expect(s.current(light).fontUi).toBe('system-ui');
    s.setTheme('lantern'); expect(s.current(light).fontUi).toBe('ui-rounded');
    s.setTheme('signal'); expect(s.current(light).fontRead).toBe('system-ui');
  });
  test('F2 a theme naming no face is refused', () => {
    const s = store({ odd: doc('odd', { type: { read: 'Papyrus' } }) });
    expect(s.list(light)).toEqual([]); expect(s.problems[0]).toContain('names no face');
  });
  test('F3 CSS in a value is refused', () => {
    expect(store({ inj: doc('inj', { elevation: { '1': { shadow: '0 0 0 url(x)' } } }) }).list(light)).toEqual([]);
    expect(store({ semi: doc('semi', colors({ paper: '#FFFFFF;x' })) }).list(light)).toEqual([]);
    for (const v of ['var(--x)', 'calc(1px)', '@import x', 'javascript:x', 'expression(x)', '{', '<', '\\']) expect(T.safe(v)).toBe(false);
    expect(T.safe('0 1px 2px rgba(0,0,0,.2)')).toBe(true); expect(T.safe('x'.repeat(241))).toBe(false);
  });
  test('F1 a missing role and a wrong version are refused', () => {
    const noMuted = { schema_version: 3, id: 'nm', name: 'NM', colors: { paper: '#FFFFFF', fg: '#000000', accent: '#0000AA', onAccent: '#FFFFFF' } };
    const s = store({ nm: noMuted, v2: { ...doc('v2'), schema_version: 2 } });
    expect(s.list(light)).toEqual([]); expect(s.problems.length).toBe(2);
  });
  test('F1 a theme with unreadable text is refused with the reason (the gate)', () => {
    const s = store({ bad: doc('bad', colors({ fg: '#EEEEEE', muted: '#EEEEEE', accent: '#0000FF' })) });
    expect(s.list(light)).toEqual([]); expect(s.problems[0]).toMatch(/below 4\.5 in light/);
  });
  test('F8 a partial theme falls back to the base (paper2 to paper, accent2 to accent)', () => {
    const t = store({ p: doc('p') }).current(light);
    expect(t.paper2).toBe(t.paper); expect(t.accent2).toBe(t.accent);
  });
  test('the type scale resolves per theme', () => {
    const s = store();
    s.setTheme('depth'); expect(s.extras(light).sizeBody).toBe(18);
    s.setTheme('lantern'); expect(s.extras(light).sizeBody).toBe(20); expect(s.current(light).scale).toBe('large');
    s.setTheme('signal'); expect(s.extras(light).pressTint).toBe(true);
  });
  test('F6 reduced motion stops the mark and the entrance', () => {
    const s = store(); s.setTheme('depth');
    const on: T.Host = { scheme: 'light', reduceMotion: true };
    const t = s.current(on);
    expect(t.reducedMotion).toBe(true); expect(t.motionEnterMs).toBe(0); expect(t.markDriftS).toBe(0); expect(t.behindScale3).toBe(1); expect(s.extras(on).markStatic).toBe(true);
    expect(t.springDamping).toBeCloseTo(2 * Math.sqrt(t.springStiffness * t.springMass), 2);       // critically damped
    expect(s.current(light).reducedMotion).toBe(false); expect(s.current(light).markDriftS).toBe(60);
  });
  test('F4 a dark-only theme is never shown light', () => {
    const s = store();
    expect(s.installFromTexture(T.parseTextureTheme(demo()).theme)).toBe('ember');
    s.setTheme('ember'); s.setMode('light');
    expect(s.effectiveScheme(light)).toBe('dark'); expect(s.current(light).scheme).toBe('dark');
  });
  test('F7 an install survives a relaunch, shows its origin, and can be removed; a bundled theme stays', async () => {
    const m = memFs();
    await T.themeStore(m.storage);
    const ack = await T.themeFromTexture('demo-theme', m.storage, { net: async () => reply(demo()) });
    expect(ack).toEqual({ ok: true, message: 'Added Ember from the Texture.' });
    T.resetThemes();
    const again = await T.themeStore(m.storage);
    const card = again.cards(light).find((c) => c.id === 'ember');
    expect(card?.origin).toBe('texture'); expect(card?.schemes).toBe('dark');
    await T.themeRemove('ember', m.storage); await T.themeRemove('depth', m.storage);
    expect(again.cards(light).find((c) => c.id === 'ember')).toBeUndefined(); expect(again.cards(light).find((c) => c.id === 'depth')).toBeDefined();
    T.resetThemes();
    expect((await T.themeStore(m.storage)).cards(light).find((c) => c.id === 'ember')).toBeUndefined();
  });
  test('F7 an unreadable theme is refused and nothing is written', async () => {
    const m = memFs();
    const ack = await T.themeFromTexture('d', m.storage, { net: async () => reply({ theme: doc('faint', colors({ fg: '#EEEEEE', muted: '#EEEEEE', accent: '#0000FF' })) }) });
    expect(ack.ok).toBe(false); expect([...m.files.keys()]).toEqual([]);
    expect((await T.themeStore(m.storage)).cards(light).find((c) => c.id === 'faint')).toBeUndefined();
  });
  test('F5 a re-read does not duplicate problems', () => {
    const s = store(); s.add('not json', 'broken.json', 'file'); s.add('not json', 'broken.json', 'file'); s.add('not json', 'broken.json', 'file');
    expect(s.problems.length).toBe(1);
  });
  test('the Texture answer: the route\'s object or a bare theme; nothing else', () => {
    const a = T.parseTextureTheme({ doc_id: 'd1', revision_id: 'r9', theme: { schema_version: 3, id: 'x', name: 'X' }, ignored: ['layout'] });
    expect(a.docID).toBe('d1'); expect(a.revisionID).toBe('r9'); expect(a.ignored).toEqual(['layout']);
    expect(T.parseTextureTheme({ schema_version: 3, id: 'y', name: 'Y' }).docID).toBe('');
    expect(() => T.parseTextureTheme({ error: 'nope' })).toThrow(); expect(() => T.parseTextureTheme([])).toThrow();
    const d = T.parseTextureTheme(demo()); expect(d.docID).toBe('demo-theme'); expect(d.revisionID).toBe('demo-theme-r3');
  });
});

describe('the lens (ThemeLensTests)', () => {
  const withLens = (lens: unknown): Record<string, unknown> => { const o = JSON.parse(JSON.stringify(BUNDLED.depth)); o.id = 'lens-test'; o.name = 'Lens test'; if (lens === undefined) delete o.lens; else o.lens = lens; return o; };
  test('L1 glass themes say native glass and no wash, Color Field themes use the opaque oxblood lens B with a 0.96 wash; one without a lens key defaults to native glass', () => {
    for (const [name, o] of Object.entries(BUNDLED)) {
      const l = (o as { lens?: { style?: string; wash?: number } }).lens;
      const field = (o as { field?: unknown }).field !== undefined;
      expect(l?.style).toBe(field ? 'B' : 'A'); expect(l?.wash).toBe(field ? 0.96 : 0); void name;
    }
    const s = store(); expect(s.current(light).lensStyle).toBe('B'); expect(s.current(light).lensWash).toBe(0.96);
    s.installFromTexture(withLens(undefined)); s.setTheme('lens-test');
    expect(s.current(light).lensStyle).toBe('A'); expect(s.current(light).lensWash).toBe(0);
  });
  test('L2 a lens style and wash reach the theme', () => {
    const s = store(); s.installFromTexture(withLens({ style: 'B', wash: 0.55 })); s.setTheme('lens-test');
    expect(s.current(light).lensStyle).toBe('B'); expect(s.current(light).lensWash).toBe(0.55);
  });
  test('L3 a bad lens is refused with a reason', () => {
    const s = store();
    expect(() => s.installFromTexture(withLens({ style: 'Z', wash: 0 }))).toThrow(/lens\.style/);
    expect(() => s.installFromTexture(withLens({ style: 'A', wash: 2 }))).toThrow(/lens\.wash/);
    expect(s.list(light).some((t) => t.id === 'lens-test')).toBe(false);
  });
});

describe('the spine, the radius rule, the role faces', () => {
  test('S1 the themes resolve in both schemes', () => {
    const s = store(); s.setMode('dark'); s.setTheme('newsprint');
    const t = s.current(light);
    expect(t.scheme).toBe('dark'); expect(t.paper).toBe('#0E0E0E'); expect(t.material2).toBe('solid');
    s.setMode('light'); s.setTheme('depth');
    expect(s.current(light).material2).toBe('glass'); expect(s.current(light).paper).toBe('#FFF7FE');
  });
  test('R1 themes are clamped to the radius rule; the defaults too', () => {
    for (const id of ALL) {
      const s = store(); s.setTheme(id); const t = s.current(light);
      expect(t.radiusCard).toBeGreaterThanOrEqual(8); expect(t.radiusCard).toBeLessThanOrEqual(12);
      expect(t.radiusControl).toBeGreaterThanOrEqual(4); expect(t.radiusControl).toBeLessThanOrEqual(6); expect(t.radiusPill).toBeLessThanOrEqual(6);
    }
    expect(T.defaultTheme().radiusPill).toBeLessThanOrEqual(6); expect(T.defaultTheme().radiusCard).toBeLessThanOrEqual(12);
  });
  test('T8 the role faces: the defaults, and a theme\'s own faces do not move the roles', () => {
    const t = T.defaultTheme();
    expect([t.fontHead, t.fontText, t.fontLabel, t.fontAction, t.fontMono]).toEqual(['ui-serif', 'ui-serif', 'system-ui', 'system-ui', 'ui-monospace']);
    for (const id of ALL) {
      const s = store(); s.setTheme(id); const c = s.current(light);
      expect(c.fontHead).toBe('ui-serif'); expect(c.fontText).toBe('ui-serif');
      expect(['system-ui', 'ui-rounded']).toContain(c.fontLabel); expect(c.fontLabel).toBe(c.fontAction);
    }
  });
  test('M1 every file in mobile/themes is imported by themes-bundled.ts', () => {
    const files = readdirSync(new URL('../themes/', import.meta.url).pathname).filter((f) => f.endsWith('.json')).map((f) => f.replace(/\.json$/, '')).sort();
    expect(Object.keys(BUNDLED).sort()).toEqual(files); expect(files).toEqual(ALL);
  });
});

describe('the gate refuses see-through colours (E1)', () => {
  test('E1 alpha below 1 on paper, paper2, fg, muted, accent or onAccent is refused; rule, scrim and success may be see-through', () => {
    for (const role of ['paper', 'paper2', 'fg', 'muted', 'accent', 'onAccent']) {
      for (const v of ['rgba(255,255,255,.05)', 'rgb(255 255 255 / 50%)', '#FFFFFF80']) {
        const c = { paper: '#FFFFFF', fg: '#111111', muted: '#444444', accent: '#0000CC', onAccent: '#FFFFFF', [role]: role === 'paper' || role === 'paper2' || role === 'onAccent' ? v : role === 'fg' ? v.replace('255,255,255', '0,0,0') : v };
        const s = store({ x: { schema_version: 3, id: 'x', name: 'X', colors: c } });
        expect(s.list(light)).toEqual([]); expect(s.problems[0]).toMatch(/transparent|below|not hex/);
      }
    }
    expect(store({ ok: doc('ok', { colors: { paper: '#FFFFFF', fg: '#111111', muted: '#444444', accent: '#0000CC', onAccent: '#FFFFFF', rule: 'rgba(0,0,0,.1)', scrim: 'rgba(0,0,0,.8)' } }) }).list(light).length).toBe(1);
    expect(T.alphaOf('#FFFFFF')).toBe(1); expect(T.alphaOf('rgb(1,2,3)')).toBe(1); expect(T.alphaOf('rgba(1,2,3,0.5)')).toBe(0.5); expect(T.alphaOf('rgb(1 2 3 / 25%)')).toBe(0.25);
  });
  test('E1 a Texture theme with a see-through paper is refused and nothing is written', async () => {
    const m = memFs();
    const a = await T.themeFromTexture('d', m.storage, { net: async () => reply({ theme: doc('glass', { colors: { paper: 'rgba(255,255,255,.05)', fg: '#000000', muted: '#222222', accent: '#0000CC', onAccent: '#FFFFFF' } }) }) });
    expect(a.ok).toBe(false); expect(a.message).toMatch(/transparent/); expect(m.files.size).toBe(0);
  });
});

describe('a user theme the new gate refuses is told, not replaced (E2)', () => {
  test('E2 an old user file with a see-through paper stays out of the list and shows its reason under its own file name, in the cards the Settings page lists', async () => {
    const m = memFs();
    m.put(`${T.THEMES_DIR}/old-glass.json`, JSON.stringify(doc('old-glass', { colors: { paper: '#FFFFFF80', fg: '#000000', muted: '#222222', accent: '#0000CC', onAccent: '#FFFFFF' } })));
    const cards = await T.themeCardsShared('light', false, m.storage);
    expect(cards.rows.find((c) => c.id === 'old-glass')).toBeUndefined();
    expect(cards.problems).toEqual(['old-glass.json: paper is transparent in light']);
    expect(cards.themeID).toBe('rothko');                                               // a person who had chosen it sees the default, and the line saying why
  });
  test('E2 an unknown mode in a kept choice is the system\'s, and the list says when a theme locks the mode', async () => {
    const m = memFs(); m.put(T.CHOICE_FILE, JSON.stringify({ theme: 'chrome-pastel', mode: 'purple' }));
    const l = await T.themeListShared('dark', false, m.storage);
    expect(l.locked).toBe('light'); expect(l.mode).toBe('light');
    await T.themeSet('default', m.storage);
    expect((await T.themeListShared('dark', false, m.storage)).locked).toBe('');
  });
});

describe('colours are exactly colours (E3)', () => {
  const asPaper = (v: string) => store({ x: { schema_version: 3, id: 'x', name: 'X', colors: { paper: v, fg: '#000000', muted: '#222222', accent: '#0000CC', onAccent: '#FFFFFF' } } }).list(light).length;
  test('E3 every accepted shape loads and every other shape is refused', () => {
    for (const ok of ['#FFF', '#ffffff', '#FFFFFF', '#fff', 'rgb(255,255,255)', 'rgb(255 255 255)', 'RGB(255, 255, 255)', 'rgba(255,255,255,1)', 'rgb(255 255 255 / 100%)', 'rgb(100%,100%,100%)', ' #FFFFFF ']) expect(asPaper(ok)).toBe(1);
    for (const bad of ['rgbx(255,255,255)', '#FFFFFF000', '#FFFFF', '#GGGGGG', '#FF', 'rgb(255,255)', 'rgb(255,255,255,2)', 'rgb(256,255,255)', 'rgb(-1,255,255)', 'rgb(255,255,255', 'rgb 255 255 255', 'rgb(255,255,255) x', 'rgb(255;255;255)', 'rgb(255,255,255,0.5,1)', 'rgb(101%,0%,0%)', 'rgba(255 255 255 255)', 'white', 'hsl(0,0%,100%)', 'transparent', '']) expect([bad, asPaper(bad)]).toEqual([bad, 0]);
    expect(T.rgb('#FFFFFF000')).toBeNull(); expect(T.rgb('rgbx(0,0,0)')).toBeNull(); expect(T.rgb('rgb(10,20,30)')).toEqual([10, 20, 30]); expect(T.rgb('#abc')).toEqual([170, 187, 204]);
  });
  test('E3 the bundled themes still load whole (every colour they name is a colour)', () => { expect(store().problems).toEqual([]); });
});

describe('the first frame (P1)', () => {
  // The contracts' placeholder is the whole default theme (the bundled light default, resolved), written out by hand in two contract files: this keeps it in step.
  const empty = (o: Record<string, unknown>): string => `empty(${Object.entries(o).map(([k, v]) => `${k}=${typeof v === 'string' ? JSON.stringify(v) : String(v)}`).join(', ')})`;
  const read = (f: string): string => readFileSync(new URL(`./${f}`, import.meta.url).pathname, 'utf8');
  test('P1 spine.contract and members-settings.contract carry the full default theme and extras as their placeholders', () => {
    const light0 = new T.ThemeStore().current({ scheme: 'light', reduceMotion: false });
    const still = new T.ThemeStore().current({ scheme: 'light', reduceMotion: true });
    const first = Object.entries(light0).map(([k, v]) => {
      const w = (still as Record<string, unknown>)[k], lit = (x: unknown): string => (typeof x === 'string' ? JSON.stringify(x) : String(x));
      return `${k}=${k === 'reducedMotion' ? 'reduced' : v === w ? lit(v) : `(reduced ? ${lit(w)} : ${lit(v)})`}`;
    }).join(', ');
    expect(read('spine.contract')).toContain(`fn firstTheme(reduced: bool): Theme = Theme(${first})`);
    expect(read('members-settings.contract')).toContain(`as shape ThemeExtras else ${empty({ ...T.defaultExtras() })}`);
  });
  test('P1b the first-frame theme respects vp.prefersReducedMotion so launch and page animations do not start under Reduce Motion', () => {
    const spine = read('spine.contract');
    expect(spine).toContain('resource thLoaded = theme(vp.prefersColorScheme, vp.prefersReducedMotion) as shape Theme else empty()');
    // Not `pending(thLoaded)`: a refresh sets that too, and every theme change would flash the default theme.
    expect(spine).toContain('derive th = thLoaded.id == "" ? firstTheme(vp.prefersReducedMotion) : thLoaded');
    expect(spine).toContain('fn firstTheme(reduced: bool): Theme = Theme(');
    expect(spine).toContain('reducedMotion=reduced');
    expect(spine).toContain('motionEnterMs=(reduced ? 0 : 320)');
    expect(spine).toContain('mutation thm as shape SettingsAck refreshes thLoaded, thl, tc, tx');
  });
});

describe('the host facts (H1)', () => {
  test('H1 the scheme and Reduce Motion are the arguments; the mode wins over the system; a locked theme limits the scheme', async () => {
    const m = memFs();
    expect((await T.themeShared('dark', false, m.storage)).id).toBe('rothko');
    expect((await T.themeShared('light', false, m.storage)).id).toBe('rothko');
    expect((await T.themeShared('', false, m.storage)).scheme).toBe('dark');                     // no fact yet: light, limited to Rothko Triad's dark scheme
    expect((await T.themeShared('dark', true, m.storage)).reducedMotion).toBe(true);
    expect((await T.themeExtrasShared('dark', true, m.storage)).reduceMotion).toBe(true);
    await T.schemeSet('light', m.storage);
    expect((await T.themeShared('dark', false, m.storage)).scheme).toBe('dark');
    await T.schemeSet('system', m.storage); await T.themeSet('chrome-pastel', m.storage);
    expect((await T.themeShared('dark', false, m.storage)).scheme).toBe('light');                // a light-only theme in a dark phone
  });
  test('H1 Android: no native handle, no storage trouble: the same themes, no migration', async () => {
    const m = memFs();                                                                          // resetSeam: no native reader bound
    const l = await T.themeListShared('light', false, m.storage);
    expect(l.rows.map((r) => r.id).sort()).toEqual(ALL); expect(l.themeID).toBe('rothko'); expect(l.problems).toEqual([]);
    expect(m.files.size).toBe(0);                                                               // nothing was written by looking
  });
  test('Z1 the sources answer every field the contracts bind', async () => {
    const m = memFs();
    const th = await T.themeShared('light', false, m.storage);
    expect(Object.keys(th).sort()).toEqual(Object.keys(T.defaultTheme()).sort());
    expect(Object.keys(await T.themeExtrasShared('light', false, m.storage)).sort()).toEqual(Object.keys(T.defaultExtras()).sort());
    const cards = await T.themeCardsShared('light', false, m.storage);
    expect(Object.keys(cards).sort()).toEqual(['mode', 'problems', 'rows', 'scheme', 'status', 'themeID']);
    expect(Object.keys(cards.rows[0]).sort()).toEqual(['accent', 'accent2', 'contrast', 'current', 'fg', 'fontRead', 'fontUi', 'id', 'material', 'muted', 'name', 'onAccent', 'origin', 'paper', 'paper2', 'radiusCard', 'radiusControl', 'rule', 'scale', 'schemes', 'shadow']);
    expect(cards.rows[0].id).toBe('default'); expect(cards.mode).toBe('system');
    const list = await T.themeListShared('light', false, m.storage);
    expect(Object.keys(list).sort()).toEqual(['locked', 'mode', 'problems', 'rows', 'scheme', 'themeID']);
  });
});

describe('what is kept (K1)', () => {
  test('K1 a mode and a theme are kept in app:/data and found by a relaunch; a file dropped in the folder is read', async () => {
    const m = memFs();
    m.put(`${T.THEMES_DIR}/mine.json`, JSON.stringify(doc('mine')));
    await T.themeSet('mine', m.storage); await T.schemeSet('dark', m.storage);
    expect(kept(m)).toMatchObject({ theme: 'mine', mode: 'dark' });
    T.resetThemes();
    const s = await T.themeStore(m.storage);
    expect(s.choice).toEqual({ theme: 'mine', mode: 'dark' }); expect(s.originOf('mine')).toBe('file');
  });
  test('K1 an unknown theme id or a mode that is not one changes and writes nothing', async () => {
    const m = memFs();
    await T.themeSet('nothing-here', m.storage); await T.schemeSet('purple', m.storage);
    expect(m.files.size).toBe(0);
  });
  test('K1 a damaged choice file is the defaults', async () => {
    const m = memFs(); m.put(T.CHOICE_FILE, '{not json');
    const s = await T.themeStore(m.storage); expect(s.choice).toEqual({ theme: null, mode: 'system' });
  });
});

describe('nothing is carried over from the Swift storage (G1)', () => {
  test('G1 the old choice and the old themes are never asked for: the store starts fresh and the module has no carry-over', async () => {
    const m = memFs(); const log: string[] = [];
    bindNative({ available: true, later: async (r: { op: string }) => { log.push(r.op); return { found: true, theme: 'mine', mode: 'dark', files: { 'mine.json': '{}' } }; } } as never);
    const s = await T.themeStore(m.storage);
    expect(s.choice).toEqual({ theme: null, mode: 'system' });
    expect(log.filter((o) => o !== 'generation')).toEqual([]);
    expect('themeMigrate' in T).toBe(false);
    expect(m.files.size).toBe(0);
  });
});

describe('what the previous shared build carried over is let go (G2)', () => {
  const doc = (id: string): string => JSON.stringify({ schema_version: 3, id, name: id, schemes: ['light'], colors: { paper: '#FFFFFF', fg: '#111111' } });
  test('G2 a choice file the migration wrote (migrated: true) and the files it copied are dropped once: the default shows, the marker goes', async () => {
    const m = memFs(); m.put(T.CHOICE_FILE, JSON.stringify({ theme: 'depth', mode: 'dark', migrated: true })); m.put(`${T.THEMES_DIR}/drill-user.json`, doc('drill-user'));
    const s = await T.themeStore(m.storage);
    expect(s.choice).toEqual({ theme: null, mode: 'system' }); expect(m.files.has(`${T.THEMES_DIR}/drill-user.json`)).toBe(false);
    expect(kept(m)).toEqual({ theme: null, mode: 'system' });
    T.resetThemes(); const again = await T.themeStore(m.storage); expect(again.choice).toEqual({ theme: null, mode: 'system' });          // once: the second launch is the same
  });
  test('G2 a choice made in this build (no marker) and its themes are untouched', async () => {
    const m = memFs(); m.put(T.CHOICE_FILE, JSON.stringify({ theme: 'depth', mode: 'dark' })); m.put(`${T.THEMES_DIR}/mine.json`, doc('mine'));
    const s = await T.themeStore(m.storage);
    expect(s.choice).toEqual({ theme: 'depth', mode: 'dark' }); expect(m.files.has(`${T.THEMES_DIR}/mine.json`)).toBe(true);
  });
  test('K1 a failed save is tried again by the next tap on the same theme', async () => {
    const m = memFs(true);
    await T.themeSet('depth', m.storage); expect(m.files.size).toBe(0);
    const s = await T.themeStore(m.storage); expect(s.choice.theme).toBe('depth');
    (m.storage as never as { fs: { atomicWriteFile: (p: string, b: Uint8Array) => Promise<void> } }).fs.atomicWriteFile = async (p, b) => { m.files.set(p, b); };
    await T.themeSet('depth', m.storage); expect(kept(m).theme).toBe('depth');
  });
});

describe('a theme from a Texture (X1)', () => {
  const seam = (f: () => Promise<Reply>) => ({ net: f });
  test('X1 the words for each failure', async () => {
    const m = memFs();
    const say = async (e: unknown) => (await T.themeFromTexture('d', m.storage, seam(async () => { throw e; }))).message;
    expect(await say(new HTTPError(404, 'HTTP 404'))).toBe('No theme Texture with that id.');
    expect(await say(new HTTPError(422, 'HTTP 422: no choir-theme block'))).toBe('That Texture is not a usable theme: no choir-theme block');
    expect(await say(new HTTPError(503, 'HTTP 503'))).toBe('The server refused (503).');
    expect(await say(new SignedOutError('x', 'refused'))).toBe(WORDS.rejected);
    expect(await say(new SignedOutError('x', 'locked'))).toBe(WORDS.locked);
    expect(await say(new SignedOutError())).toBe('Sign in to add a theme from a Texture.');
    expect((await T.themeFromTexture('  ', m.storage, seam(async () => reply(null)))).message).toBe('Enter the id of a theme Texture.');
    expect((await T.themeCardsShared('light', false, m.storage)).status).toBe('Enter the id of a theme Texture.');
  });
  test('X1 the ignored parts are said; the status shows on the cards; removing clears it', async () => {
    const m = memFs();
    const a = await T.themeFromTexture('d', m.storage, seam(async () => reply({ doc_id: 'd', theme: doc('ember'), ignored: ['layout', 'sounds'] })));
    expect(a.message).toBe('Added EMBER from the Texture (the phone ignored: layout, sounds).');
    expect((await T.themeCardsShared('light', false, m.storage)).status).toBe(a.message);
    await T.themeRemove('ember', m.storage);
    expect((await T.themeCardsShared('light', false, m.storage)).status).toBe('');
  });
  test('X1 a bundled id from a Texture is refused and the bundled theme is unchanged', async () => {
    const m = memFs();
    const a = await T.themeFromTexture('d', m.storage, seam(async () => reply({ theme: doc('signal', { name: 'Fake' }) })));
    expect(a.ok).toBe(false); expect(a.message).toContain('bundled');
    expect((await T.themeStore(m.storage)).cards(light).find((c) => c.id === 'signal')?.name).toBe('Signal');
  });
});
