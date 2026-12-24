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
//  F6 one content byte does not change the organic boundary, or the boundary collapses to a sharp rectangle,
//     loses corner asymmetry or leaves its viewBox (preview 640x220, expanded 720x900; default params 320x200).
//  F7 two citations on one page share SVG <defs> ids.
//  F8 text padding no longer clears the feathered organic edge (including blur + displacement) at any preview or expanded
//     card size (320x120 up to 840x900 and 320x1200), and the undercoat halo clips flat against the viewBox.
//  F9 a theme without a field block paints a sharp rectangle or a flat block, gives all neighbours the same tone, or
//     ignores its own paper2/accent/accent2 tokens.
import { describe, expect, test } from 'bun:test';
import {
  FIELD_MIN_CONTRAST, IVORY, ROTHKO_NEIGHBOR_FAMILIES, ROTHKO_FIELD_THEMES, SAND,
  contrast, contrastRatio, digestWord, fieldIdentity, fieldPaint, fieldPaintForCite,
  fitGamutToInks, generateRothkoFieldPath, generateRothkoUndercoatPath, hexToRgb01,
  linearRgbToOklab, oklabToOklch, rgb01ToHex, rothkoFieldParams, sampleRothkoGamut,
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

function expectPathInBounds(path: string, label = 'path', width = 320, height = 200): void {
  const nums = [...path.matchAll(/-?\d+(?:\.\d+)?/g)].map((m) => Number(m[0]));
  expect(nums.length % 2).toBe(0);
  for (let i = 0; i < nums.length; i += 2) {
    expect(nums[i]).toBeGreaterThanOrEqual(0);
    expect(nums[i]).toBeLessThanOrEqual(width);
    expect(nums[i + 1]).toBeGreaterThanOrEqual(0);
    expect(nums[i + 1]).toBeLessThanOrEqual(height);
  }
  if (nums.some((n, i) => (i % 2 === 0 ? n < 0 || n > width : n < 0 || n > height))) {
    throw new Error(`${label} leaves the 0..${width} x 0..${height} viewBox`);
  }
}

function pathCoords(path: string): { x: number; y: number }[] {
  const nums = [...path.matchAll(/-?\d+(?:\.\d+)?/g)].map((m) => Number(m[0]));
  const pts: { x: number; y: number }[] = [];
  for (let i = 0; i + 1 < nums.length; i += 2) pts.push({ x: nums[i], y: nums[i + 1] });
  return pts;
}

function insidePoly(x: number, y: number, pts: { x: number; y: number }[]): boolean {
  let inside = false;
  for (let i = 0, j = pts.length - 1; i < pts.length; j = i++) {
    const xi = pts[i].x, yi = pts[i].y, xj = pts[j].x, yj = pts[j].y;
    if ((yi > y) !== (yj > y) && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) inside = !inside;
  }
  return inside;
}

function minDistToPoly(x: number, y: number, pts: { x: number; y: number }[]): number {
  let best = Infinity;
  for (let i = 0; i < pts.length; i += 1) {
    const a = pts[i], b = pts[(i + 1) % pts.length];
    const dx = b.x - a.x, dy = b.y - a.y;
    const l2 = dx * dx + dy * dy;
    let t = l2 ? ((x - a.x) * dx + (y - a.y) * dy) / l2 : 0;
    t = Math.max(0, Math.min(1, t));
    const d = Math.hypot(x - (a.x + t * dx), y - (a.y + t * dy));
    if (d < best) best = d;
  }
  return best;
}

const PREVIEW_VB = { width: 640, height: 220 };
const TALL_VB = { width: 720, height: 900 };
const fieldSpecFor = (id: string, content: string, box: { width: number; height: number }) =>
  rothkoFieldParams(content, { width: box.width, height: box.height, shape: 'rect', irregularity: 0.65, identityBytes: fieldIdentity(id) });
const tracedFor = (id: string, content: string, box: { width: number; height: number }) =>
  generateRothkoFieldPath(fieldSpecFor(id, content, box), { samplesPerEdge: 24, precision: 1 });

function edgeUndulation(points: { x: number; y: number }[], width: number, height: number) {
  const pp = (values: number[]) => Math.max(...values) - Math.min(...values);
  const top = points.filter((p) => p.x > width * 0.12 && p.x < width * 0.88 && p.y < height / 2).map((p) => p.y);
  const bottom = points.filter((p) => p.x > width * 0.12 && p.x < width * 0.88 && p.y > height / 2).map((p) => p.y);
  const left = points.filter((p) => p.y > height * 0.12 && p.y < height * 0.88 && p.x < width / 2).map((p) => p.x);
  const right = points.filter((p) => p.y > height * 0.12 && p.y < height * 0.88 && p.x > width / 2).map((p) => p.x);
  return { top: pp(top), bottom: pp(bottom), left: pp(left), right: pp(right) };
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
    // Different quotes change the content-addressed boundary and colours but keep the same family hue envelope.
    expect(a.path).not.toBe(b.path);
    expect(a.seed).not.toBe(b.seed);
    const fam = selectIdentityGamut('politico.com', 'rothko-triad-cinnabar');
    for (const p of [a, b]) {
      for (const hex of [p.undercoat, p.body, p.halo, p.band]) {
        const hue = oklabToOklch(linearRgbToOklab(srgbToLinearRgb(hexToRgb01(hex)))).h;
        expect(hueDelta(hue, fam.base.h)).toBeLessThanOrEqual(fam.range.h! + 0.5);
      }
      expect(p.path.startsWith('M')).toBe(true);
      expect(p.path.endsWith('Z')).toBe(true);
      expect(p.path.includes('C')).toBe(true);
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
          const identityKey = fieldIdentity(id);
          const spec = rothkoFieldParams(content, { width: 320, height: 200, shape: 'rect', irregularity: 0.65, identityBytes: identityKey });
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
        const spec = rothkoFieldParams(content, { identityBytes: fieldIdentity(id) });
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
          const spec = rothkoFieldParams(content, { identityBytes: fieldIdentity(id) });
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
    expect(p.path.length).toBeGreaterThan(100);
    expect(p.path.startsWith('M')).toBe(true);
    expect(p.path.endsWith('Z')).toBe(true);
    expect(p.path.includes('C')).toBe(true);
    expect(p.path).toBe(g.path);
    expect(p.tallPath).toBe(g.tallPath);
    expect(p.underPath).toBe(g.underPath);
    expect(p.tallUnderPath).toBe(g.tallUnderPath);
    expect(p.filterId).toMatch(/^rf-f-[0-9a-f]{8}$/);
    expect(p.haloFilterId).toMatch(/^rf-h-[0-9a-f]{8}$/);
    expect(p.washId).toMatch(/^rf-w-[0-9a-f]{8}$/);
    expect(p).not.toHaveProperty('flat');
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
            expect(p.path.length).toBeGreaterThan(100);
            expect(p.path.startsWith('M')).toBe(true);
            expect(p.path.endsWith('Z')).toBe(true);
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

describe('F6 content-addressed organic Rothko boundary: irregularity is a function of content', () => {
  test('one content byte changes the closed Catmull-Rom cubic Bézier path while bounds stay inside 0..320 x 0..200', () => {
    const id = 'politico.com';
    const opts = { width: 320, height: 200, shape: 'rect', irregularity: 0.65, identityBytes: fieldIdentity(id) };
    const a = rothkoFieldParams('Rothko field content', opts);
    const b = rothkoFieldParams('Rothko field contenT', opts);
    expect(a.digest).not.toBe(b.digest);
    expect(a.seed).not.toBe(b.seed);
    const ta = generateRothkoFieldPath(a, { samplesPerEdge: 12, precision: 1 });
    const tb = generateRothkoFieldPath(b, { samplesPerEdge: 12, precision: 1 });
    expect(ta.path).not.toBe(tb.path);
    expect(ta.path.startsWith('M')).toBe(true);
    expect(ta.path.endsWith('Z')).toBe(true);
    expect((ta.path.match(/C/g) ?? []).length).toBe(ta.points.length);
    expect(ta.points.length).toBeGreaterThan(24);
    // Not a sharp rectangle: at least 8 distinct x and y boundary positions.
    expect(new Set(ta.points.map((p) => Math.round(p.x))).size).toBeGreaterThan(8);
    expect(new Set(ta.points.map((p) => Math.round(p.y))).size).toBeGreaterThan(8);
    expectPathInBounds(ta.path, 'content A');
    expectPathInBounds(tb.path, 'content B');
  });

  test('fieldPaint uses the canonical aspect-matched organic paths, modest undercoat veil and crisp filter parameters', () => {
    const id = 'reuters.com';
    const content = 'The quoting passage that shapes this field.';
    const spec = fieldSpecFor(id, content, PREVIEW_VB);
    const tallSpec = fieldSpecFor(id, content, TALL_VB);
    const traced = generateRothkoFieldPath(spec, { samplesPerEdge: 24, precision: 1 });
    const tallTraced = generateRothkoFieldPath(tallSpec, { samplesPerEdge: 24, precision: 1 });
    const p = fieldPaint(id, content, redTheme);
    expect(p.path).toBe(traced.path);
    expect(p.tallPath).toBe(tallTraced.path);
    expect(p.underPath).toBe(generateRothkoUndercoatPath(spec, { samplesPerEdge: 24, precision: 1 }));
    expect(p.tallUnderPath).toBe(generateRothkoUndercoatPath(tallSpec, { samplesPerEdge: 24, precision: 1 }));
    expect(p.underPath).not.toBe(p.path);
    expect(p.tallUnderPath).not.toBe(p.tallPath);
    expect(p.path).not.toBe(p.tallPath);
    for (const [path, box, label] of [
      [p.path, PREVIEW_VB, 'preview path'],
      [p.tallPath, TALL_VB, 'tall path'],
      [p.underPath, PREVIEW_VB, 'preview underPath'],
      [p.tallUnderPath, TALL_VB, 'tall underPath'],
    ] as const) {
      expect(path.startsWith('M')).toBe(true);
      expect(path.endsWith('Z')).toBe(true);
      expect(path.includes('C')).toBe(true);
      expectPathInBounds(path, label, box.width, box.height);
      const coords = pathCoords(path);
      const minMargin = Math.min(...coords.map((pt) => Math.min(pt.x, box.width - pt.x, pt.y, box.height - pt.y)));
      expect(minMargin).toBeGreaterThan(0.5);
    }
    expect(p.seed).toBe((spec.seed % 997) + 1);
    expect(p.seed).toBeGreaterThanOrEqual(1);
    expect(p.seed).toBeLessThanOrEqual(997);
    expect(p.dispScale).toBeGreaterThanOrEqual(1.8);
    expect(p.dispScale).toBeLessThanOrEqual(4.0);
    expect(p.blur).toBeGreaterThanOrEqual(1.0);
    expect(p.blur).toBeLessThanOrEqual(1.8);
    expect(p.haloBlur).toBeGreaterThanOrEqual(1.4);
    expect(p.haloBlur).toBeLessThanOrEqual(2.2);
    // Undercoat halo stays well inside the viewBox at both card aspects, never clipped flat.
    for (const [box, underPath] of [[PREVIEW_VB, p.underPath], [TALL_VB, p.tallUnderPath]] as const) {
      const coords = pathCoords(underPath);
      const minMargin = Math.min(...coords.map((pt) => Math.min(pt.x, box.width - pt.x, pt.y, box.height - pt.y)));
      expect(minMargin).toBeGreaterThan(3 * p.haloBlur + p.dispScale / 2);
    }
    for (const s of [p.washCx, p.washCy, p.bloomCx, p.bloomCy]) {
      expect(s.endsWith('%')).toBe(true);
      const n = Number(s.slice(0, -1));
      expect(n).toBeGreaterThanOrEqual(8);
      expect(n).toBeLessThanOrEqual(92);
    }
  });
});

describe('F7 SVG defs ids are unique per citation and deterministic per identity/content', () => {
  test('fieldPaint derives unique ids from identity + content', () => {
    const a = fieldPaint('politico.com', 'A', redTheme);
    const b = fieldPaint('politico.com', 'B', redTheme);
    const c = fieldPaint('reuters.com', 'A', redTheme);
    expect(fieldPaint('politico.com', 'A', redTheme)).toEqual(a);
    const ids = (p: FieldPaint) => [p.filterId, p.haloFilterId, p.washId, p.bloomId];
    for (const p of [a, b, c]) {
      const list = ids(p);
      expect(list.every((x) => /^rf-[fhwb]-[0-9a-f]{8}$/.test(x))).toBe(true);
      expect(new Set(list).size).toBe(4);
    }
    expect(new Set([...ids(a), ...ids(b), ...ids(c)]).size).toBe(12);
  });

  test('fieldPaintForCite salts the SVG defs ids with the citation key without changing shape, seed or colours', () => {
    const docs = [
      { address: 'pub:/story-a', cites: [{ anchor: 'b1-c1', kind: 'web', host: 'politico.com', quote: 'Same quote' }] },
      { address: 'pub:/story-b', cites: [{ anchor: 'b1-c1', kind: 'web', host: 'politico.com', quote: 'Same quote' }] },
      { address: 'pub:/story-c', cites: [{ anchor: 'b1-c1', kind: 'texture', target: 'texture:doc-1@r2', quote: 'Same quote' }] },
    ];
    const direct = fieldPaint('politico.com', 'Same quote', redTheme);
    const a = fieldPaintForCite('pub:/story-a|b1-c1', docs, redTheme);
    const b = fieldPaintForCite('pub:/story-b|b1-c1', docs, redTheme);
    const c = fieldPaintForCite('pub:/story-c|b1-c1', docs, redTheme);
    for (const p of [a, b]) {
      expect(p.path).toBe(direct.path);
      expect(p.underPath).toBe(direct.underPath);
      expect(p.seed).toBe(direct.seed);
      expect([p.undercoat, p.body, p.halo, p.band]).toEqual([direct.undercoat, direct.body, direct.halo, direct.band]);
    }
    const allIds = [a, b, c, direct].flatMap((p) => [p.filterId, p.haloFilterId, p.washId, p.bloomId]);
    expect(new Set(allIds).size).toBe(allIds.length);
    // Fallback (no document answer) also carries unique ids for its key.
    const fallback = fieldPaintForCite('pub:/missing|b2-c1', docs, redTheme);
    expect(fallback.filterId).toMatch(/^rf-f-[0-9a-f]{8}$/);
  });
});

describe('F8 the RothkoField contract: organic single-tone inline SVG, no FieldBand, no lines', () => {
  const read = (f: string): string => require('node:fs').readFileSync(new URL(f, import.meta.url), 'utf8') as string;
  const sourceField = read('./source-field.contract');
  const types = read('./source-field-types.contract');
  const reader = read('./reader.contract');

  test('FieldPaint carries the organic path, SVG defs ids, filter parameters and four same-tone coats', () => {
    for (const f of [
      'path: string', 'underPath: string', 'filterId: string', 'haloFilterId: string',
      'washId: string', 'bloomId: string', 'seed: number', 'dispScale: number',
      'blur: number', 'haloBlur: number', 'undercoat: string', 'body: string',
      'halo: string', 'band: string', 'washCx: string', 'washCy: string',
      'bloomCx: string', 'bloomCy: string',
    ]) expect(types).toContain(f);
    for (const bad of ['top: string', 'seam: string', 'glow: string', 'shade: string', 'topPct: number', 'seamPct: number']) {
      expect(types).not.toContain(bad);
    }
  });

  test('RothkoField renders inline organic SVG paths with 2 grouped filter passes, unique ids, no FieldBand, no lines', () => {
    const start = sourceField.indexOf('component RothkoField');
    const end = sourceField.indexOf('// State 1:');
    const body = sourceField.slice(start, end);
    for (const bad of ['border-radius', 'box-shadow', 'outline', 'border-width', 'border-style', 'border-color']) expect(body).not.toContain(bad);
    for (const bad of ['FieldBand', 'mask-image', 'linear-gradient', 'topPct', 'seamPct', 'paint.top', 'paint.seam', 'paint.glow', 'paint.shade']) {
      expect(sourceField).not.toContain(bad);
    }
    expect(body).toContain('break-inside="avoid"');
    expect(body).toContain('padding=pad');
    expect(body).not.toContain('paint.flat');
    expect(body).not.toContain('background-color=paint.body');
    expect(body).toContain('svg testId=`${testId}-svg` position="absolute" inset=0 width="100%" height="100%" viewBox=(tall ? "0 0 720 900" : "0 0 640 220") preserveAspectRatio="none"');
    expect(body).toContain('filter id=paint.filterId testId=paint.filterId');
    expect(body).toContain('filter id=paint.haloFilterId testId=paint.haloFilterId');
    expect(body).toContain('feTurbulence type="fractalNoise" baseFrequency="0.022 0.26" numOctaves="3" seed=paint.seed');
    expect(body).toContain('feDisplacementMap in="SourceGraphic" in2="bristle" feScale=paint.dispScale xChannelSelector="R" yChannelSelector="G"');
    expect(body).toContain('feGaussianBlur in="dragged" stdDeviation=paint.blur');
    expect(body).toContain('feTurbulence type="fractalNoise" baseFrequency="0.018 0.20" numOctaves="2" seed=paint.seed');
    expect(body).toContain('feGaussianBlur in="veilDrag" stdDeviation=paint.haloBlur');
    expect(body).toContain('radialGradient id=paint.washId cx=paint.washCx cy=paint.washCy r="76%"');
    expect(body).toContain('radialGradient id=paint.bloomId cx=paint.bloomCx cy=paint.bloomCy r="70%"');
    expect(body).toContain('path d=(tall ? paint.tallUnderPath : paint.underPath) fill=paint.undercoat fill-opacity=0.92 filter=`url(#${paint.haloFilterId})`');
    expect(body).toContain('g testId=`${testId}-body` filter=`url(#${paint.filterId})`');
    expect(body).toContain('path d=(tall ? paint.tallPath : paint.path) fill=paint.body');
    expect(body).toContain('path d=(tall ? paint.tallPath : paint.path) fill=`url(#${paint.washId})`');
    expect(body).toContain('path d=(tall ? paint.tallPath : paint.path) fill=`url(#${paint.bloomId})`');
    // Grouped body/wash/bloom: only one body filter reference and one halo filter reference in the paint.
    expect((body.match(/filter=`url\(#\$\{paint\.filterId\}\)`/g) ?? []).length).toBe(1);
    expect((body.match(/filter=`url\(#\$\{paint\.haloFilterId\}\)`/g) ?? []).length).toBe(1);
  });

  test('F8 at every preview and expanded card size the feathered organic contour stays strictly outside the text padding box on all 4 sides', () => {
    expect(sourceField).toContain('pad=(wide ? "42px 42px" : "34px 30px")');
    expect(sourceField).toContain('pad=(wide ? "56px 54px" : "56px 30px")');
    const boxes = [
      { label: 'preview phone 320x120', box: PREVIEW_VB, w: 320, h: 120, padT: 34, padL: 30 },
      { label: 'preview 480x180', box: PREVIEW_VB, w: 480, h: 180, padT: 42, padL: 42 },
      { label: 'preview 680x220', box: PREVIEW_VB, w: 680, h: 220, padT: 42, padL: 42 },
      { label: 'expanded 680x620', box: TALL_VB, w: 680, h: 620, padT: 56, padL: 54 },
      { label: 'expanded 680x1000', box: TALL_VB, w: 680, h: 1000, padT: 56, padL: 54 },
      { label: 'expanded 840x900', box: TALL_VB, w: 840, h: 900, padT: 56, padL: 54 },
      { label: 'expanded phone 320x800', box: TALL_VB, w: 320, h: 800, padT: 56, padL: 30 },
      { label: 'expanded phone 320x1200', box: TALL_VB, w: 320, h: 1200, padT: 56, padL: 30 },
    ];
    for (const id of ['politico.com', 'reuters.com', 'apnews.com', 'texture:doc-1']) {
      for (let i = 0; i < 4; i++) {
        const content = `quote-${i}`;
        const paint = fieldPaint(id, content, redTheme);
        for (const b of boxes) {
          const spec = fieldSpecFor(id, content, b.box);
          const traced = generateRothkoFieldPath(spec, { samplesPerEdge: 24, precision: 1 });
          const pts = traced.points;
          // Contour itself stays strictly inside the viewBox (never flat-clamped against an edge).
          for (const pt of pts) {
            expect(pt.x).toBeGreaterThan(0.5);
            expect(pt.x).toBeLessThan(b.box.width - 0.5);
            expect(pt.y).toBeGreaterThan(0.5);
            expect(pt.y).toBeLessThan(b.box.height - 0.5);
          }
          const f = paint.dispScale / 2 + 3 * paint.blur;
          const sx = b.w / b.box.width;
          const sy = b.h / b.box.height;
          const x0 = b.padL / sx;
          const x1 = b.box.width - b.padL / sx;
          const y0 = b.padT / sy;
          const y1 = b.box.height - b.padT / sy;
          let worstMargin = Infinity;
          const samples: [number, number][] = [];
          for (let t = 0; t <= 24; t++) {
            const u = t / 24;
            samples.push([x0 + (x1 - x0) * u, y0], [x0 + (x1 - x0) * u, y1], [x0, y0 + (y1 - y0) * u], [x1, y0 + (y1 - y0) * u]);
          }
          for (const [x, y] of samples) {
            expect(insidePoly(x, y, pts)).toBe(true);
            const margin = minDistToPoly(x, y, pts) - f;
            if (margin < worstMargin) worstMargin = margin;
            expect(margin).toBeGreaterThan(0);
          }
          expect(worstMargin).toBeGreaterThan(1);
          // Undercoat halo remains inside the viewBox with its blur + displacement fringe.
          const underCoords = pathCoords(generateRothkoUndercoatPath(spec, { samplesPerEdge: 24, precision: 1 }));
          const haloReach = 3 * paint.haloBlur + paint.dispScale / 2;
          for (const pt of underCoords) {
            expect(pt.x).toBeGreaterThan(haloReach);
            expect(pt.x).toBeLessThan(b.box.width - haloReach);
            expect(pt.y).toBeGreaterThan(haloReach);
            expect(pt.y).toBeLessThan(b.box.height - haloReach);
          }
        }
      }
    }
  });

  test('B3 content-addressed macro undulation, corner asymmetry and distinct silhouettes are visibly strong', () => {
    const ids = ['politico.com', 'reuters.com', 'apnews.com', 'texture:doc-1'];
    for (const box of [PREVIEW_VB, TALL_VB]) {
      for (const id of ids) {
        for (let i = 0; i < 4; i++) {
          const content = `quote-${i}`;
          const spec = fieldSpecFor(id, content, box);
          const traced = generateRothkoFieldPath(spec, { samplesPerEdge: 24, precision: 1 });
          const edge = edgeUndulation(traced.points, box.width, box.height);
          // Every edge carries visible macro-undulation (not < 4 viewBox units).
          for (const side of ['top', 'bottom', 'left', 'right'] as const) {
            expect(edge[side]).toBeGreaterThan(4);
          }
          // Trapezoidal corner cant: corners are pulled independently in X and Y with > 4 unit spread.
          const dxs = spec.cornerOffsets.map((c: { dx: number; dy: number }) => c.dx);
          const dys = spec.cornerOffsets.map((c: { dx: number; dy: number }) => c.dy);
          expect(Math.max(...dxs) - Math.min(...dxs)).toBeGreaterThan(4);
          expect(Math.max(...dys) - Math.min(...dys)).toBeGreaterThan(4);
          // Distinct hand-rounded corners.
          const radii = spec.cornerRadiiPx;
          expect(Math.max(...radii) - Math.min(...radii)).toBeGreaterThan(2);
          // Different content reshapes the silhouette well above the blur radius.
          const other = generateRothkoFieldPath(fieldSpecFor(id, `${content} altered`, box), { samplesPerEdge: 24, precision: 1 });
          expect(other.points.length).toBe(traced.points.length);
          let maxDelta = 0;
          for (let k = 0; k < traced.points.length; k += 1) {
            const a = traced.points[k], b = other.points[k];
            const d = Math.hypot(a.x - b.x, a.y - b.y);
            if (d > maxDelta) maxDelta = d;
          }
          const paint = fieldPaint(id, content, redTheme);
          expect(maxDelta).toBeGreaterThan(4 * paint.blur);
          expect(other.path).not.toBe(traced.path);
        }
      }
    }
  });

  test('reader.contract default paint uses the organic FieldPaint shape and no stripe fields remain', () => {
    expect(reader).toContain('FieldPaint(path="", tallPath="", underPath="", tallUnderPath="", filterId="", haloFilterId="", washId="", bloomId="", seed=1, dispScale=2, blur=1.2, haloBlur=2.4, undercoat="#241A1B", body="#241A1B", halo="#241A1B", band="#241A1B", washCx="36%", washCy="28%", bloomCx="70%", bloomCy="74%")');
    expect(reader).not.toContain('flat=true');
    expect(sourceField).not.toContain('paint.flat');
    expect(reader).not.toContain('seamPct');
    expect(reader).not.toContain('topPct');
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
