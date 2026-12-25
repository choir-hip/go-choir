// Expanding Rothko transclusion fields (T1a + single-tone painterly organic extension):
// the canonical OKLCH engine, six single-tone families per Rothko preset, the canonical
// content-addressed organic boundary, fieldPaint and the contrast/geometry gates.
// Failure list (written before the code):
//  F3 the same host gets different families, boundaries or colours on two stories, or on web and iPhone: the digest,
//     OKLCH engine and geometry are pure deterministic ports of frontend/src/lib/surface/, identity picks the family,
//     content + identity pick the organic boundary.
//  F4 a field falls below the contrast gates: on dark Rothko every one of the four coats clears ivory 7:1 and sand
//     4.5:1 under the worst-case grain endpoints; on Daylight and other color-field themes every coat clears fg 4.5:1;
//     a theme without a field block paints the organic field in one tonal family from its own paper2, accent and accent2,
//     stands out from paper and paper2 (body >= 1.45:1) and keeps fg >= 4.5:1 on every coat in light and dark.
//  F4b an installed theme that writes a colour in any form themes.ts accepts (rgb(), 3, 4 or 8 digit hex) throws, or paints as if the colour were another.
//  F4c text in a saturated colour (red on black) counts as dark ink, so the field moves toward it and the text is lost; or a fit that failed is painted anyway.
//  F5 one rectangle carries a second contrasting hue: every coat stays within +-range.h of its single family base hue,
//     neighbouring identities span all six tonal families, and the contract has no FieldBand or stripe bands.
//  F6 one content byte does not change the contour, a glaze reads as a shadow, or the scumble costs the text its contrast.
//  F6b a long session drops the contour of a surface still on screen, and it stays a plain rectangle (review, 2026-12-24).
//  F7 two contents or two identities share a seed, or one citation is a different field in two stories.
//  F8 a field is drawn with a filter, a gradient, a radius or a shadow, or its text stands nearer than 20 points to its edge.
//  F9 a theme without a field block gives all neighbours the same tone, or
//     ignores its own paper2/accent/accent2 tokens.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import {
  FIELD_MIN_CONTRAST, IVORY, ROTHKO_NEIGHBOR_FAMILIES, ROTHKO_FIELD_THEMES, SAND,
  contrast, contrastRatio, digestWord, fieldIdentity, fieldPaint, fieldPaintForCite,
  fitGamutToInks, groundPaint, groundTones, VEIL_CAP, hexToRgb01,
  linearRgbToOklab, oklabToOklch, relativeLuminance, rgb01ToHex,
  selectIdentityGamut, sha256Hex, srgbToLinearRgb, worstInkContrast,
  type FieldPaint, type GamutSpec, type Rgb01,
} from './rothko-field.ts';
import { BUNDLED } from './themes-bundled.ts';
import { decode, resolve } from './themes.ts';

const redTheme = { id: 'rothko', paper2: '#560D13', fieldElevated: '#6B131A', accent2: '#E8C67D', accent: '#27B2AA', fieldMode: 'color-field', fg: IVORY };
const daylightTheme = { id: 'rothko-daylight', paper2: '#FBF1DC', fieldElevated: '#FFF7E8', accent2: '#9C1D15', accent: '#076362', fieldMode: 'color-field', fg: '#2B0709' };
const ivory: Rgb01 = hexToRgb01(IVORY);
const sand: Rgb01 = hexToRgb01(SAND);
const daylightInk: Rgb01 = hexToRgb01('#2B0709');
const hueDelta = (a: number, b: number): number => Math.abs((((a - b) % 360) + 540) % 360 - 180);
const paintColors = (p: FieldPaint): Rgb01[] => [p.undercoat, p.body, p.halo, p.band].map(hexToRgb01);

function familyIdentity(preset: string, familyName: string): string {
  for (let i = 0; i < 1000; i++) {
    const id = `host-${i}.example`;
    if (selectIdentityGamut(id, preset).name === familyName) return id;
  }
  throw new Error(`no identity found for ${preset}/${familyName}`);
}

describe('F3 the canonical digest engine and stable single-tone families', () => {
  test('SHA-256 matches known vectors and digestWord reads big-endian words that wrap', () => {
    expect(sha256Hex('')).toBe('e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855');
    expect(sha256Hex('abc')).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
    const bytes = new Uint8Array([0x12, 0x34, 0x56, 0x78, 0x9a]);
    expect(digestWord(bytes, 0)).toBe(0x12345678);
    expect(digestWord(bytes, 4)).toBe(0x9a123456);
    expect(digestWord(new Uint8Array(0))).toBe(0);
  });

  test('the same identity always keeps the same tonal family, boundary and paint', () => {
    const a = fieldPaint('politico.com', 'First quote.', redTheme);
    const b = fieldPaint('politico.com', 'A different quote entirely.', redTheme);
    expect(fieldPaint('politico.com', 'First quote.', redTheme)).toEqual(a);
    expect(selectIdentityGamut('politico.com', 'rothko-triad-cinnabar').name)
      .toBe(selectIdentityGamut('politico.com', 'rothko-triad-cinnabar').name);
    // Different quotes change the content-addressed contour and colours but keep the same family hue envelope.
    expect(a.seed).not.toBe(b.seed);
    const fam = selectIdentityGamut('politico.com', 'rothko-triad-cinnabar');
    for (const p of [a, b]) {
      for (const hex of [p.undercoat, p.body, p.halo, p.band]) {
        const hue = oklabToOklch(linearRgbToOklab(srgbToLinearRgb(hexToRgb01(hex)))).h;
        expect(hueDelta(hue, fam.base.h)).toBeLessThanOrEqual(fam.range.h! + 0.5);
      }
    }
    expect(ROTHKO_NEIGHBOR_FAMILIES['rothko-triad-cinnabar']).toContain(fam);
    // Every identity picks one of the six tonal families deterministically.
    for (let i = 0; i < 60; i++) {
      const p = fieldPaint(`host-${i}.example`, 'q', redTheme);
      expect(fieldPaint(`host-${i}.example`, 'q', redTheme)).toEqual(p);
    }
  });

  test('a Texture identity is its document id, not its revision', () => {
    expect(fieldIdentity('texture:doc-9@rev-2')).toBe('doc-9');
    expect(fieldIdentity('texture:doc-9')).toBe('doc-9');
    expect(fieldPaint('texture:doc-9@rev-2', 'quote', redTheme)).toEqual(fieldPaint('doc-9', 'quote', redTheme));
    expect(selectIdentityGamut('texture:doc-9@rev-2', 'rothko-triad-cinnabar')).toEqual(selectIdentityGamut('doc-9', 'rothko-triad-cinnabar'));
  });

  test('each Rothko preset has six single-tone tonal families (hue spread <= 12 degrees) spanning different tones', () => {
    const dark = ROTHKO_NEIGHBOR_FAMILIES['rothko-triad-cinnabar'];
    const light = ROTHKO_NEIGHBOR_FAMILIES['rothko-daylight-ochre'];
    expect(dark.map((f) => f.name)).toEqual(['Vermilion', 'Venetian', 'Maroon', 'Umber', 'Ochre', 'Cerulean']);
    expect(light.length).toBe(6);
    for (const list of [dark, light]) {
      for (const f of list) {
        expect(f.mode).toBe('tonal');
        expect(f.range.h).toBeGreaterThan(0);
        expect(f.range.h).toBeLessThanOrEqual(12);
      }
      const hues = new Set(list.map((f) => f.base.h));
      expect(hues.size).toBe(6);
    }
    // Neighbouring identities across both presets reach all six families.
    for (const preset of ['rothko-triad-cinnabar', 'rothko-daylight-ochre']) {
      const seen = new Set<string>();
      for (let i = 0; i < 600; i++) seen.add(selectIdentityGamut(`neighbour-${i}.example`, preset).name!);
      expect(seen.size).toBe(6);
    }
    expect(ROTHKO_FIELD_THEMES).toEqual({ rothko: 'rothko-triad-cinnabar', 'rothko-daylight': 'rothko-daylight-ochre' });
  });
});

describe('F5 one rectangle is one colour tone: same-tone painterly coats, no stripes or seam', () => {
  test('every coat of every family stays inside its single family hue envelope and neighbours differ in hue', () => {
    const cases: { preset: string; theme: typeof redTheme; inks: [number, number, number][]; gates: number | number[] }[] = [
      { preset: 'rothko-triad-cinnabar', theme: redTheme, inks: [ivory, sand], gates: [7.0, 4.5] },
      { preset: 'rothko-daylight-ochre', theme: daylightTheme, inks: [daylightInk], gates: 4.5 },
    ];
    for (const { preset, theme, inks, gates } of cases) {
      const families = ROTHKO_NEIGHBOR_FAMILIES[preset];
      const baseHues: number[] = [];
      for (const family of families as readonly GamutSpec[]) {
        const id = familyIdentity(preset, family.name!);
        baseHues.push(family.base.h);
        for (let n = 0; n < 8; n++) {
          const content = `quote-${n}`;
          const spec = { digest: sha256Hex(content) };
          const fit = fitGamutToInks(spec.digest, family, inks, gates);
          expect(fit.passed).toBe(true);
          const hues: number[] = [];
          for (const coat of fit.gamut.coats) {
            expect(hueDelta(coat.oklch.h, family.base.h)).toBeLessThanOrEqual(family.range.h! + 1e-6);
            hues.push(coat.oklch.h);
          }
          for (let i = 0; i < hues.length; i++) for (let j = i + 1; j < hues.length; j++) {
            expect(hueDelta(hues[i], hues[j])).toBeLessThanOrEqual(2 * family.range.h! + 1e-6);
          }
          const paint = fieldPaint(id, content, theme);
          expect([paint.undercoat, paint.body, paint.halo, paint.band])
            .toEqual(fit.gamut.coats.map((c) => c.hex));
        }
      }
      // The six family base hues are spread apart, so neighbouring fields carry different tones.
      const spread = Math.max(...baseHues.map((a) => Math.max(...baseHues.map((b) => hueDelta(a, b)))));
      expect(spread).toBeGreaterThan(120);
    }
  });
});

describe('F4 every single-tone family clears its contrast gates', () => {
  test('dark Rothko clears ivory 7:1 and sand 4.5:1 across all four coats for all six families and many quotes', () => {
    const preset = 'rothko-triad-cinnabar';
    for (const family of ROTHKO_NEIGHBOR_FAMILIES[preset]) {
      const id = familyIdentity(preset, family.name!);
      for (let n = 0; n < 12; n++) {
        const content = `quote-${n}`;
        const spec = { digest: sha256Hex(content) };
        const fit = fitGamutToInks(spec.digest, family, [ivory, sand], [7.0, 4.5]);
        expect(fit.passed).toBe(true);
        expect(worstInkContrast(fit.gamut, ivory)).toBeGreaterThanOrEqual(7.0);
        expect(worstInkContrast(fit.gamut, sand)).toBeGreaterThanOrEqual(4.5);
        const p = fieldPaint(id, content, redTheme);
        for (const c of paintColors(p)) {
          expect(contrastRatio(c, ivory)).toBeGreaterThanOrEqual(7.0);
          expect(contrastRatio(c, sand)).toBeGreaterThanOrEqual(4.5);
        }
      }
    }
  });

  test('Daylight and other color-field themes clear fg 4.5:1 across all four coats', () => {
    for (const [theme, preset, fg] of [
      [daylightTheme, 'rothko-daylight-ochre', daylightInk],
      [{ id: 'custom-light', paper2: '#FBF1DC', fg: '#2B0709', fieldMode: 'color-field' }, 'rothko-daylight-ochre', daylightInk],
      [{ id: 'midnight', paper2: '#101418', fg: '#F2EEE6', fieldMode: 'color-field' }, 'rothko-triad-cinnabar', hexToRgb01('#F2EEE6')],
    ] as const) {
      for (const family of ROTHKO_NEIGHBOR_FAMILIES[preset]) {
        const id = familyIdentity(preset, family.name!);
        for (let n = 0; n < 4; n++) {
          const content = `q-${n}`;
          const spec = { digest: sha256Hex(content) };
          const fit = fitGamutToInks(spec.digest, family, [fg], FIELD_MIN_CONTRAST);
          expect(fit.passed).toBe(true);
          expect(worstInkContrast(fit.gamut, fg)).toBeGreaterThanOrEqual(4.5);
          const p = fieldPaint(id, content, theme as never);
          for (const c of paintColors(p)) expect(contrastRatio(c, fg)).toBeGreaterThanOrEqual(4.5);
        }
      }
    }
  });

  test('a theme without a field block paints the same organic geometry in one tonal family from its own tokens', () => {
    // The old design gave a theme without `field` one flat paper2 square. The owner's report (dock tiles as plain sharp
    // rectangles on Chrome Pastel) replaces it: every theme paints the content-addressed organic field.
    const t = { id: 'newsprint', scheme: 'light', paper: '#F7F5F0', paper2: '#EDEAE2', fg: '#111111', accent: '#B3261E', accent2: '#7F1A15', fieldMode: '' };
    const p = fieldPaint('politico.com', 'quote', t);
    const g = fieldPaint('politico.com', 'quote', redTheme);
    expect(p.seed).toBe(g.seed);                                    // the contour is the content's, whatever the theme
    // One tonal family: all four coats stay within the field's hue envelope.
    const hues = paintColors(p).map((c) => oklabToOklch(linearRgbToOklab(srgbToLinearRgb(c))).h);
    const baseHue = hues[1];
    for (const hue of hues) expect(hueDelta(hue, baseHue)).toBeLessThanOrEqual(6);
    // The shape stands out from both the page (paper) and a card (paper2), and fg is readable on every coat.
    expect(contrastRatio(p.body, hexToRgb01(t.paper))).toBeGreaterThanOrEqual(1.45);
    expect(contrastRatio(p.body, hexToRgb01(t.paper2))).toBeGreaterThanOrEqual(1.45);
    for (const c of paintColors(p)) expect(contrastRatio(c, hexToRgb01(t.fg))).toBeGreaterThanOrEqual(4.5);
    // Deterministic per identity, and neighbours differ in tone.
    expect(fieldPaint('politico.com', 'quote', t)).toEqual(p);
    expect(fieldPaint('reuters.com', 'quote', t).body).not.toBe(p.body);
    // Its family comes from its own tokens: a different accent hue moves the coats.
    const blue = fieldPaint('politico.com', 'quote', { ...t, accent: '#1440A6', accent2: '#0C2A73' });
    expect(paintColors(blue).some((c, i) => rgb01ToHex(c) !== rgb01ToHex(paintColors(p)[i]))).toBe(true);
    // A theme without `fieldMode: color-field` still keeps its page ground (fieldMode is not set to color-field).
    expect(t.fieldMode).toBe('');
    // fieldPaintForCite forwards the same full theme tokens.
    expect(fieldPaintForCite('pub:/story-b|c1', [], t)).toEqual(fieldPaint('pub:/story-b', '', t, 'pub:/story-b|c1'));
  });

  test('every bundled theme keeps fg >= 4.5:1 on every painted coat (>= 7:1 on dark Rothko)', () => {
    for (const raw of Object.values(BUNDLED)) {
      const doc = decode(raw);
      for (const scheme of ['light', 'dark']) {
        const theme = resolve(doc, scheme, false);
        const fg = hexToRgb01(theme.fg);
        for (const id of ['politico.com', 'reuters.com', 'apnews.com', 'texture:doc-1']) {
          for (let i = 0; i < 6; i++) {
            const p = fieldPaint(id, `quote-${i}`, theme);
            const gate = theme.id === 'rothko' ? 7.0 : 4.5;
            for (const c of paintColors(p)) expect(contrastRatio(c, fg)).toBeGreaterThanOrEqual(gate);
            if (theme.fieldMode !== 'color-field') {
              expect(contrastRatio(p.body, hexToRgb01(theme.paper))).toBeGreaterThanOrEqual(1.45);
              expect(contrastRatio(p.body, hexToRgb01(theme.paper2))).toBeGreaterThanOrEqual(1.45);
            }
          }
        }
      }
    }
  });

  test('F4b every colour form a theme may use paints the same field as its six-digit hex', () => {
    const base = { id: 'x', paper: '#F0F0F0', paper2: '#EEEEEE', fg: '#111111', accent: '#AA2211', accent2: '#771100', fieldMode: '' };
    const want = fieldPaint('politico.com', 'q', base);
    for (const t of [
      { ...base, paper2: 'rgb(238,238,238)', fg: 'rgb(17 17 17)' }, { ...base, paper2: '#EEEEEEFF', fg: '#111F' },
      { ...base, paper2: '#EEE', accent: 'rgba(170, 34, 17, 1)', accent2: '#771100FF' },
    ]) {
      expect(fieldPaint('politico.com', 'q', t)).toEqual(want);
      expect(() => fieldPaint('politico.com', 'q', { ...t, fieldMode: 'color-field' })).not.toThrow();
    }
  });

  test('F4c text a theme may use stays readable on every coat, whatever its hue', () => {
    for (const fieldMode of ['', 'color-field']) for (const [paper, paper2, fg] of [
      ['#000000', '#0A0A0A', '#FF5050'], ['#000000', '#0A0A0A', '#00A0A0'], ['#000000', '#000000', '#8080FF'], ['#FFFFFF', '#F4F4F4', '#C00000'],
      ['#FFFFFF', '#FFFFFF', '#007A00'], ['#6A6A6A', '#707070', '#FFFFFF'], ['#808080', '#858585', '#000000'],
    ]) for (const accent of ['#FF5050', '#27B2AA', '#FFFF00', '#2020FF']) for (const id of ['politico.com', 'reuters.com', 'apnews.com']) {
      const p = fieldPaint(id, 'q', { id: 'x', paper, paper2, fg, accent, accent2: accent, fieldMode });
      for (const c of paintColors(p)) expect(contrastRatio(c, hexToRgb01(fg))).toBeGreaterThanOrEqual(4.5);
    }
  });

  test('the contrast helper agrees with WCAG contrastRatio', () => {
    expect(contrast(ivory, sand)).toBeCloseTo(contrastRatio(ivory, sand), 12);
  });
});

describe('F6 the ground every surface stands on', () => {
  test('one content byte, or the size, changes the drawing; the same key gives the same one', () => {
    const a = groundPaint('Rothko field content|320x200'), b = groundPaint('Rothko field contenT|320x200');
    expect(groundPaint('Rothko field content|320x200')).toEqual(a);
    expect(a.coats[8].role).toBe('body'); expect(a.coats[8].opacity).toBe(1);
    expect(a.coats[8].d).not.toBe(b.coats[8].d);
    expect(new Set(a.coats.map((c) => c.d)).size).toBe(a.coats.length);        // every coat has an edge of its own
    expect(groundPaint('a|b|c|100x52').seed).toBe('a|b|c');                    // a seed may hold the separator
    expect(groundPaint('x|8x8').coats.every((c) => !/NaN|undefined/.test(c.d))).toBe(true);
  });
  test('a surface whose contour was dropped asks for it again, and the loss makes room', () => {
    const read = (f: string): string => readFileSync(join(import.meta.dir, f), 'utf8');
    const ground = read('ground.contract'), members = read('members-ground.contract');
    expect(ground).toMatch(/if mine\.length == 0 and w > 0 and h > 0\n\s+box resize=lost /);
    expect(ground).toMatch(/action lost\([^)]*\)\n\s+groundAgain\(seed, /);
    expect(members).toMatch(/action groundAgain[^\n]*\n[^\n]*== false and groundRoom < 1200\n\s+groundKeys = groundRoomed\(groundKeys, seed, size, groundRoom \+ 1\)/);
  });
  test('an ordinary surface keeps its theme\'s own body, and its scumble leaves the text readable, in every bundled theme', () => {
    for (const raw of Object.values(BUNDLED)) for (const scheme of ['light', 'dark']) {
      const t = resolve(decode(raw), scheme, false);
      const tones = groundTones(t);
      const { veil: _veil, brushed: _brushed, dabs: _dabs, ...hexes } = tones;
      for (const hex of Object.values(hexes)) expect(hex).toMatch(/^#[0-9a-f]{6}$/);
      // The halo is laid inside the body at 0.1 and 0.12: text on it loses almost nothing.
      const over = (body: string): Rgb01 => { const b = hexToRgb01(rgb01ToHex(hexToRgb01(body))), h = hexToRgb01(tones.halo), a = 0.21; return { r: b.r * (1 - a) + h.r * a, g: b.g * (1 - a) + h.g * a, b: b.b * (1 - a) + h.b * a }; };
      const fg = hexToRgb01(t.fg);
      for (const body of [t.paper, t.paper2]) expect(contrastRatio(over(body), fg)).toBeGreaterThanOrEqual(Math.min(7, contrastRatio(hexToRgb01(body), fg) * 0.9));
    }
  });
  test('an undercoat keeps the hue of its pigment: crimson and teal make a dark teal, not a grey mud', () => {
    const hue = (hex: string): { c: number; h: number } => oklabToOklch(linearRgbToOklab(srgbToLinearRgb(hexToRgb01(hex))));
    for (const raw of Object.values(BUNDLED)) for (const scheme of ['light', 'dark']) {
      const t = resolve(decode(raw), scheme, false);
      const tones = groundTones(t);
      for (const [glow, pigment] of [[tones.glow, t.accent], [tones.glowWarm, t.accent2], [tones.deep, t.accent], [tones.deepWarm, t.accent2]]) {
        const g = hue(glow), p = hue(pigment);
        if (p.c < 0.03 || g.c < 0.02) continue;                                  // a grey has no hue to keep
        expect(Math.abs(((g.h - p.h + 540) % 360) - 180)).toBeLessThan(12);
      }
    }
    const rothko = resolve(decode(BUNDLED.rothko), 'dark', false);
    expect(hue(groundTones(rothko).glow).c).toBeGreaterThan(0.04);
  });
  test('an undercoat is between the page and the accent, never darker than both: a glaze, not a shadow', () => {
    for (const raw of Object.values(BUNDLED)) for (const scheme of ['light', 'dark']) {
      const t = resolve(decode(raw), scheme, false);
      const tones = groundTones(t);
      const y = (c: string): number => relativeLuminance(hexToRgb01(c));
      for (const [glow, accent] of [[tones.glow, t.accent], [tones.glowWarm, t.accent2], [tones.deep, t.accent], [tones.deepWarm, t.accent2]]) {
        expect(y(glow)).toBeGreaterThanOrEqual(Math.min(y(t.paper), y(accent)) - 0.02);
      }
    }
  });
});

// A veil, the field of the menu sheet and the bar (docs/design/rothko-design-system-2026-12-24.md, C13). Written before the code:
//  V1 words lie on the page's words: the solid coat is missing, is not the last, or starts inside the padding.
//  V2 the margin shows something as strong as a mark, or shows next to nothing, in some theme.
//  V3 the veil has another outline than the field, or a hue of its own, or more than thirteen coats.
//  V5 a sheet smaller than its margins has a coat with no points, and the page fails.
//  V4 a person who asked for less transparency gets it anyway; before the theme answers the page shows through the middle.
describe('V a veil is solid under its words and lets the page through its margin', () => {
  test('V1 V3 the last coat is solid and covers the box inside the padding; the outline is the field\'s own', () => {
    for (const [w, h, x, y] of [[372, 64, 14, 8], [372, 120, 14, 8], [1160, 138, 14, 8], [372, 528, 20, 12], [900, 480, 20, 12]]) for (let n = 0; n < 30; n += 1) {
      const v = groundPaint(`menu ${n}|${w}x${h}~${x}x${y}`), g = groundPaint(`menu ${n}|${w}x${h}`), last = v.coats.at(-1)!;
      expect(v.coats.length).toBe(11); expect([last.role, last.opacity]).toEqual(['body', 1]);
      expect(v.coats.slice(0, 9)).toEqual(g.coats.slice(0, 9)); expect(v.seed).toBe(`menu ${n}`);
      // every point of the solid coat's edge lies outside the box the words may use
      let px = 0, py = 0;
      last.d.slice(1, -1).split('l').flatMap((s) => s.trim().split(' ').map(Number)).forEach((c, i, all) => {
        if (i % 2) return;
        px += c; py += all[i + 1];
        const cx = px - v.bleed, cy = py - v.bleed;
        if (cx > x && cx < w - x && cy > y && cy < h - y) throw new Error(`${w}x${h} menu ${n}: the edge comes in to ${cx},${cy}`);
      });
    }
  });
  test('V5 a sheet smaller than its own margins, as it opens, still has a drawing', () => {
    for (const size of ['8x8', '8x528', '372x8', '24x24', '40x20']) for (let n = 0; n < 50; n += 1) for (const c of groundPaint(`menu ${n}|${size}~20x12`).coats) expect(c.d).toMatch(/^M[-\d.]+ [-\d.]+l[-\d. ]+z$/);
  });
  test('V2 in every bundled theme the margin shows a sixth of the page or more, and nothing in it is as strong as a mark', () => {
    // the last one is a theme a person could install, whose halo is far from its undercoats
    const installed = { paper: '#1c75ae', paper2: '#652135', fg: '#ffffff', muted: '#ffffff', accent: '#8adc8e', accent2: '#e4f045', onAccent: '#000000', success: '#ffffff', danger: '#ffffff' };
    for (const t of [...Object.values(BUNDLED).flatMap((raw) => ['light', 'dark'].map((scheme) => resolve(decode(raw), scheme, false))), installed]) {
      const tones = groundTones(t), o = tones.veil;
      expect(o.length).toBe(11); expect(o.at(-1)).toBe(1); expect(o.every((v) => v > 0 && v <= 1)).toBe(true);
      expect(o.slice(0, 9).reduce((p, v) => p * (1 - v), 1)).toBeGreaterThan(1 / 6);
      const mix = (a: Rgb01, b: Rgb01, k: number): Rgb01 => ({ r: a.r * k + b.r * (1 - k), g: a.g * k + b.g * (1 - k), b: a.b * k + b.b * (1 - k) });
      for (const under of [tones.deep, tones.deepWarm]) {
        const seen = [t.paper, t.paper2, t.fg, t.muted, t.accent, t.accent2, t.onAccent, t.success, t.danger].map((c) => o.slice(0, 9).reduce((bg, k, i) => mix(hexToRgb01(i < 3 ? under : i === 3 ? tones.halo : t.paper), bg, k), hexToRgb01(c)));
        for (const a of seen) for (const b of seen) expect(contrastRatio(a, b)).toBeLessThan(VEIL_CAP + 0.01);
      }
    }
  });
  test('V4 opaque for a person who asked for less transparency, and only the sheet and the bar are veils', () => {
    const read = (f: string): string => readFileSync(join(import.meta.dir, f), 'utf8');
    expect(read('members-ground.contract')).toContain('derive veiled = vp.prefersReducedTransparency == false');
    expect(read('ground.contract')).toMatch(/if veiled\n +FieldGround\([^\n]*room=room, inks="", brush=\(tones\.deep != ""\)\)\n +else\n +FieldGround\([^\n]*room="", inks="", brush=\(tones\.deep != ""\)\)/);
    expect(read('app-dock.contract')).toContain('box-sizing="border-box"'); expect(read('app-dock.contract')).toMatch(/testId="launcher-deck-card"[^\n]*padding="2px 20px 0px 20px"/);
    expect(read('ui.contract').match(/\bVeil\(/g)?.length).toBe(1); expect(read('ui.contract')).toContain('Veil(seed=testId, room="~20x12")');
    expect(read('bar.contract').match(/\bVeil\(/g)?.length).toBe(1);
    // the padding each one names is the padding it has
    expect(read('ui.contract')).toMatch(/padding="12px 0px" box-sizing="border-box"\n      Veil/); expect(read('bar.contract')).toContain('padding="8px 14px 8px 14px"');
    expect(groundPaint('menu|372x528~20x12').coats.slice(4, 9).map((c) => c.opacity)).toEqual(groundPaint('menu|372x528').coats.slice(4, 9).map((c) => c.opacity));
  });
});

describe('F7 one seed per content and identity', () => {
  test('the seed is of the identity and the content, and a citation in two stories is the same field', () => {
    const seeds = [['politico.com', 'A'], ['politico.com', 'B'], ['reuters.com', 'A']].map(([id, c]) => fieldPaint(id, c, redTheme).seed);
    expect(new Set(seeds).size).toBe(3);
    const docs = [
      { address: 'pub:/story-a', cites: [{ anchor: 'b1-c1', kind: 'web', host: 'politico.com', quote: 'Same quote' }] },
      { address: 'pub:/story-c', cites: [{ anchor: 'b1-c1', kind: 'texture', target: 'texture:doc-1@r2', quote: 'Same quote' }] },
    ];
    expect(fieldPaintForCite('pub:/story-a|b1-c1', docs, redTheme)).toEqual(fieldPaint('politico.com', 'Same quote', redTheme));
    expect(fieldPaintForCite('pub:/story-c|b1-c1', docs, redTheme).seed).not.toBe(fieldPaint('politico.com', 'Same quote', redTheme).seed);
    expect(fieldPaintForCite('pub:/missing|b2-c1', docs, redTheme).seed).toMatch(/^[0-9a-f]{16}$/);
  });
});

describe('F8 the RothkoField contract: organic single-tone inline SVG, no FieldBand, no lines', () => {
  const read = (f: string): string => require('node:fs').readFileSync(new URL(f, import.meta.url), 'utf8') as string;
  const sourceField = read('./source-field.contract');
  const types = read('./source-field-types.contract');
  const reader = read('./reader.contract');

  test('RothkoField stands on the same ground as every surface: no filter, gradient, radius, shadow or line', () => {
    const ground = read('./ground.contract');
    const body = sourceField.slice(sourceField.indexOf('component RothkoField'), sourceField.indexOf('// State 1:'));
    const draw = (t: string): string => t.split('\n').filter((l) => !l.trim().startsWith('//')).join('\n');
    for (const t of [body, draw(ground)]) for (const bad of ['border-radius', 'box-shadow', 'outline', 'border-width', 'border-style', 'filter=', 'feTurbulence', 'gradient', 'mask-image', 'FieldBand']) expect(t).not.toContain(bad);
    expect(body).toContain('break-inside="avoid"');
    expect(body).toContain('padding=pad');
    expect(body).toContain('FieldGround(seed=paint.seed, body=paint.body');
    for (const f of ['seed: string', 'undercoat: string', 'body: string', 'halo: string', 'band: string']) expect(types).toContain(f);
    for (const bad of ['path: string', 'filterId', 'blur', 'viewBox']) expect(types).not.toContain(bad);
  });

  test('a field\'s text stands at least 20 points inside its body', () => {
    const pads = [...sourceField.matchAll(/pad=\(wide \? "(\d+)px (\d+)px" : "(\d+)px (\d+)px"\)/g)].map((m) => m.slice(1).map(Number));
    expect(pads.length).toBe(2);
    for (const p of pads) expect(Math.min(...p)).toBeGreaterThanOrEqual(20);
  });

  test('before a citation\'s paint answers, the reader draws an empty field, never a rectangle', () => {
    expect(reader).toContain('FieldPaint(seed="", undercoat=');
    expect(sourceField).toContain('if paint.seed != ""');
  });

  test('SourcePreview is one button, SourceExpanded holds before/hit/after in readable th.fg and the Texture transclusion', () => {
    expect(sourceField).toContain('button press=expandCite(address, c.anchor)');
    expect(sourceField).toContain('aria-label=label');
    expect(sourceField).toContain('Expand source ${c.number}, ${c.host}');
    expect(sourceField).toContain('line-clamp=4');
    expect(sourceField).toContain('text c.before font-family=th.fontText font-size="-exact-subheadline" line-height=1.5 font-weight=400 color=th.fg');
    expect(sourceField).toContain('text c.hit font-family=th.fontText font-size="-exact-subheadline" line-height=1.5 font-weight=700 color=th.fg');
    expect(sourceField).toContain('text c.after font-family=th.fontText font-size="-exact-subheadline" line-height=1.5 font-weight=400 color=th.fg');
    expect(sourceField).not.toContain('color=th.accent');
    expect(sourceField).not.toContain('color=th.muted');
    expect(sourceField).toContain('Quote found');
    expect(sourceField).toContain('Not checked');
    expect(sourceField).toContain('Newer version');
    expect(sourceField).not.toContain('Btn');
    expect(sourceField).not.toContain('use Btn');
    expect(sourceField).not.toContain('th.accent');
    expect(sourceField).toContain('text "Open source" font-family=th.fontAction font-size="-exact-footnote" font-weight=600 color=th.fg text-decoration="underline"');
    expect(sourceField).toContain('text "Fold" font-family=th.fontAction font-size="-exact-footnote" font-weight=600 color=th.fg text-decoration="underline"');
    expect(sourceField).toContain('min-height=44');
    expect(sourceField).toContain('press=unfoldOpen(c.target, c.title)');
    expect(sourceField).toContain('th.reducedMotion');
  });

  test('reader.contract has no old rectangles, centers 80%-width State 1 Rothko fields below prose on wide panes, and drops tabular prose', () => {
    for (const bad of ['component SideNote', 'component CiteCard', 'font-variant-numeric="tabular-nums"', 'wrap-flow="both"']) expect(reader).not.toContain(bad);
    expect(sourceField).toContain('width=(wide ? "80%" : "100%")');
    expect(sourceField).toContain('align-items="center"');
    expect(reader).toContain('derive wideField = paneW >= 520');
    expect(reader).toContain('component BlockView');
    expect(reader).toMatch(/component BlockView[\s\S]*?\n  view\n    view width="100%" position="relative"/);
  });
});
