// The default theme follows the system colour scheme for an owner who has not
// chosen one: light is Rothko Daylight, dark is Rothko Triad. Pure theme logic,
// loaded through vite like theme-packs.spec.js; no browser.
//
// Failure list, written before the code:
//  D1 the dark scheme still shows the light default (a white desktop at night);
//  D2 Chrome Pastel differs from the published release's values (a look-alike);
//  D3 the default is read where matchMedia is absent (Node, a worker) and
//     throws or answers dark by accident: it must answer light, always;
//  D4 a saved choice is overridden by the default (aero-chrome-heart in dark);
//  D5 a theme that cannot be applied (unknown id) falls to the light default
//     in dark mode instead of the scheme's default;
//  D6 the favicon colours stay the old default's when the scheme is dark;
//  D7 either default fails the contrast gate the shell enforces on selection;
//  D8 Aero Chrome Heart stops being selectable once it is no longer default.
import { test, expect } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
let vite; let T; let M;
test.beforeAll(async () => {
  vite = await createServer({ root, server: { middlewareMode: true, hmr: false, watch: null }, appType: 'custom', logLevel: 'silent' });
  T = await vite.ssrLoadModule('/src/lib/theme.ts');
  M = await vite.ssrLoadModule('/src/lib/tetramark.ts');
});
test.afterAll(async () => { await vite?.close(); });

const scheme = (dark) => ({ matchMedia: (q) => ({ matches: dark && q === '(prefers-color-scheme: dark)' }) });
const published = JSON.parse(fs.readFileSync(path.join(root, 'tests/fixtures/chrome-pastel.theme.json'), 'utf8'));

test('D1: light shows Rothko Daylight, dark shows Rothko Triad', () => {
  expect(T.systemDefaultTheme(scheme(false)).id).toBe('rothko-daylight');
  expect(T.systemDefaultTheme(scheme(false)).name).toBe('Rothko Daylight');
  expect(T.systemDefaultTheme(scheme(true)).id).toBe('rothko');
  expect(T.systemDefaultTheme(scheme(true)).name).toBe('Rothko Triad');
  expect(T.defaultThemeForScheme('dark')).toBe(T.ROTHKO_TRIAD);
  expect(T.defaultThemeForScheme('light')).toBe(T.ROTHKO_DAYLIGHT);
});

test('D2: Chrome Pastel carries the published release values verbatim', () => {
  for (const group of ['colors', 'radii', 'motion', 'fonts', 'effects', 'layout']) {
    expect(T.CHROME_PASTEL[group], group).toEqual(published[group]);
  }
  expect(T.CHROME_PASTEL.schema_version).toBe(published.schema_version);
});

test('D3: where the scheme cannot be read the default is light, deterministically', () => {
  expect(T.systemDefaultTheme({})).toBe(T.ROTHKO_DAYLIGHT);
  expect(T.systemDefaultTheme({ matchMedia: () => { throw new Error('no'); } })).toBe(T.ROTHKO_DAYLIGHT);
  expect(T.DEFAULT_THEME).toBe(T.ROTHKO_DAYLIGHT);
});

test('D4: a saved choice wins in either scheme', () => {
  const saved = JSON.parse(JSON.stringify(T.AERO_CHROME_HEART));
  const was = globalThis.matchMedia;
  try {
    for (const dark of [false, true]) {
      globalThis.matchMedia = scheme(dark).matchMedia;
      expect(T.normalizeThemeConfig(saved).id, `dark=${dark}`).toBe('aero-chrome-heart');
      expect(T.normalizeThemeConfig(T.LIQUID_METAL).id, `dark=${dark}`).toBe('liquid-metal');
      expect(T.normalizeThemeConfig(T.CHROME_PASTEL).id, `dark=${dark}`).toBe('chrome-pastel.hybrid');
    }
  } finally { globalThis.matchMedia = was; }
});

test('D5: an unusable theme falls to the scheme default', () => {
  const was = globalThis.matchMedia;
  try {
    globalThis.matchMedia = scheme(true).matchMedia;
    expect(T.normalizeThemeConfig({ schema_version: 2, id: 'no-such-theme' }).id).toBe('rothko');
    expect(T.normalizeThemeConfig(null).id).toBe('rothko');
    globalThis.matchMedia = scheme(false).matchMedia;
    expect(T.normalizeThemeConfig({ schema_version: 2, id: 'no-such-theme' }).id).toBe('rothko-daylight');
  } finally { globalThis.matchMedia = was; }
});

test('D6: the favicon takes the scheme default colours', () => {
  const was = globalThis.matchMedia;
  try {
    globalThis.matchMedia = scheme(true).matchMedia;
    const dark = M.tetraMarkFaviconSvg();
    expect(dark).toContain(`fill="${T.ROTHKO_TRIAD.colors.bg}"`);
    expect(dark).toContain(`fill="${T.ROTHKO_TRIAD.colors.tetramarkColor}"`);
    expect(dark).toContain(`stroke="${T.ROTHKO_TRIAD.colors.tetramarkColor}"`);
    globalThis.matchMedia = scheme(false).matchMedia;
    const light = M.tetraMarkFaviconSvg();
    expect(light).toContain(`fill="${T.ROTHKO_DAYLIGHT.colors.bg}"`);
    expect(light).toContain(`fill="${T.ROTHKO_DAYLIGHT.colors.tetramarkColor}"`);
    expect(light).toContain(`stroke="${T.ROTHKO_DAYLIGHT.colors.tetramarkColor}"`);
  } finally { globalThis.matchMedia = was; }
});

test('D7: both defaults pass the contrast gate and the contributed-theme gate', () => {
  for (const theme of [T.ROTHKO_DAYLIGHT, T.ROTHKO_TRIAD]) {
    expect(T.contrastErrors(theme.colors), theme.id).toEqual([]);
    expect(T.contributedThemeErrors(theme), theme.id).toEqual([]);
    expect(T.validateThemeConfig(theme).ok, theme.id).toBe(true);
  }
});

test('D8: Aero Chrome Heart and the other presets stay selectable', () => {
  const ids = T.listThemes().map((t) => t.id);
  for (const id of ['rothko', 'rothko-daylight', 'aero-chrome-heart', 'liquid-metal', 'chrome-pastel.hybrid', 'frutiger-aero', 'vector-heart']) expect(ids).toContain(id);
  expect(T.THEME_PRESETS.slice(0, 2).map((t) => t.id)).toEqual(['rothko', 'rothko-daylight']);
  expect(new Set(ids).size).toBe(ids.length);
});

test('D9: an installed copy of the pack is refused by id, so Settings lists Chrome Pastel once', () => {
  const copy = JSON.parse(JSON.stringify(published));
  expect(() => T.registerTheme(copy)).toThrow(/already taken/);
  expect(T.listThemes().filter((t) => t.name === 'Chrome Pastel')).toHaveLength(1);
});

test('D10: before the shell mounts, the theme service reports the scheme default, not the static one', async () => {
  const was = globalThis.matchMedia;
  try {
    globalThis.matchMedia = scheme(true).matchMedia;
    vite.moduleGraph.invalidateAll();
    const S = await vite.ssrLoadModule('/src/lib/services/theme.ts');
    expect(S.getTheme().id).toBe('rothko');
  } finally { globalThis.matchMedia = was; }
});
