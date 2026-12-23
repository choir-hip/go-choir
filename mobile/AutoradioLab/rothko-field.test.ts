// Expanding Rothko transclusion fields (T1a): the digest port, the six red families, fieldPaint and the contrast gates.
// Failure list (written before the code):
//  F3 the same host gets different families on two stories, or on web and iPhone: the digest is pure, deterministic SHA-256
//     and slices only the identity for the family and only the content for the split/seam.
//  F4 a text and block pair falls below section 4.4's gates, with its glow applied at full strength:
//     body and quote ivory >= 7:1, muted >= 4.5:1, upper block ivory >= 4.5:1.
import { describe, expect, test } from 'bun:test';
import {
  IVORY, ROTHKO_FAMILIES, ROTHKO_GLOW, SAND,
  contrast, digestWord, familyFor, fieldIdentity, fieldPaint, fieldPaintForCite, glowOver, parseRgba, sha256Hex,
} from './rothko-field.ts';
import { BUNDLED } from './themes-bundled.ts';
import { decode, resolve, rgb } from './themes.ts';

const redTheme = { id: 'rothko', paper2: '#560D13', fieldElevated: '#6B131A', accent2: '#E8C67D', accent: '#27B2AA', fieldMode: 'color-field' };
const ivory = rgb(IVORY)!;
const sand = rgb(SAND)!;
const hexOf = (c: [number, number, number]): string => '#' + c.map((v) => v.toString(16).padStart(2, '0')).join('').toUpperCase();

describe('F3 the digest port and stable families', () => {
  test('SHA-256 matches known vectors and digestWord reads big-endian words that wrap', () => {
    expect(sha256Hex('')).toBe('e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855');
    expect(sha256Hex('abc')).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
    const bytes = new Uint8Array([0x12, 0x34, 0x56, 0x78, 0x9a]);
    expect(digestWord(bytes, 0)).toBe(0x12345678);
    expect(digestWord(bytes, 4)).toBe(0x9a123456);
    expect(digestWord(new Uint8Array(0))).toBe(0);
  });

  test('the same identity always keeps the same family and paint, and two stories on one host share it', () => {
    const a = fieldPaint('politico.com', 'First quote.', redTheme);
    const b = fieldPaint('politico.com', 'A different quote entirely.', redTheme);
    expect(a.top).toBe(b.top); expect(a.body).toBe(b.body); expect(a.seam).toBe(b.seam);
    expect(familyFor('politico.com').name).toBe(familyFor('politico.com').name);
    // Every identity picks one of the six families deterministically.
    for (let i = 0; i < 40; i++) {
      const p = fieldPaint(`host-${i}.example`, 'q', redTheme);
      expect(ROTHKO_FAMILIES.some((f) => f.top === p.top && f.body === p.body && f.seam === p.seam)).toBe(true);
      expect(fieldPaint(`host-${i}.example`, 'q', redTheme)).toEqual(p);
    }
  });

  test('a Texture identity is its document id, not its revision', () => {
    expect(fieldIdentity('texture:doc-9@rev-2')).toBe('doc-9');
    expect(fieldIdentity('texture:doc-9')).toBe('doc-9');
    expect(fieldPaint('texture:doc-9@rev-2', 'quote', redTheme)).toEqual(fieldPaint('doc-9', 'quote', redTheme));
  });

  test('the six families are exactly section 4.4 with unequal heights and a 2-4% seam', () => {
    expect(ROTHKO_FAMILIES.map((f) => [f.name, f.top, f.body, f.seam])).toEqual([
      ['Vermilion', '#A8321F', '#241A1B', '#27475A'],
      ['Venetian', '#7A1518', '#5A0F13', '#1C3240'],
      ['Maroon', '#5A0F13', '#241A1B', '#7A1518'],
      ['Umber', '#7A1518', '#33201A', '#27475A'],
      ['Ochre', '#6B4414', '#4A2E12', '#5A1613'],
      ['Cerulean', '#27475A', '#1C3240', '#7A1518'],
    ]);
    for (const f of ROTHKO_FAMILIES) {
      for (let n = 0; n < 12; n++) {
        const p = fieldPaint(`host-${f.name}`, `quote ${n}`, redTheme);
        expect(p.topPct).not.toBe(50);
        expect(p.topPct).toBeGreaterThanOrEqual(22); expect(p.topPct).toBeLessThanOrEqual(48);
        expect(p.seamPct === 0 || (p.seamPct >= 2 && p.seamPct <= 4)).toBe(true);
      }
    }
    // content moves the split by up to 8% and turns the seam on/off across quotes
    const seen = new Set<number>();
    const seams = new Set<number>();
    for (let i = 0; i < 40; i++) {
      const p = fieldPaint('politico.com', `quote ${i}`, redTheme);
      seen.add(p.topPct); seams.add(p.seamPct);
    }
    expect(seen.size).toBeGreaterThan(4);
    expect([...seams].sort()).toEqual([0, 3]);
  });
});

describe('F4 every red family clears the contrast gates under its full glow', () => {
  test('the glow is 0.22 warm and Vermilion upper block keeps 4.9:1 for ivory (section 4.4)', () => {
    const g = parseRgba(ROTHKO_GLOW)!;
    expect(g.a).toBe(0.22);
    const vermilion = ROTHKO_FAMILIES[0];
    expect(contrast(ivory, rgb(vermilion.top)!).toFixed(1)).toBe('5.7');
    expect(contrast(ivory, glowOver(vermilion.top, ROTHKO_GLOW)).toFixed(1)).toBe('4.9');
    // muted on the upper block is not allowed (3.7 flat)
    expect(contrast(sand, rgb(vermilion.top)!).toFixed(1)).toBe('3.7');
  });

  for (const f of ROTHKO_FAMILIES) {
    test(`${f.name}: body and quote ivory >= 7, muted >= 4.5, upper-block ivory >= 4.5 with glow`, () => {
      const bodyGlow = glowOver(f.body, ROTHKO_GLOW);
      const topGlow = glowOver(f.top, ROTHKO_GLOW);
      expect(contrast(ivory, rgb(f.body)!)).toBeGreaterThanOrEqual(7);
      expect(contrast(ivory, bodyGlow)).toBeGreaterThanOrEqual(7);
      expect(contrast(sand, bodyGlow)).toBeGreaterThanOrEqual(4.5);
      expect(contrast(ivory, rgb(f.top)!)).toBeGreaterThanOrEqual(4.5);
      expect(contrast(ivory, topGlow)).toBeGreaterThanOrEqual(4.5);
      // the flat text-block ratios of the section 4.4 table (one decimal)
      const flat = contrast(ivory, rgb(f.body)!);
      const want: Record<string, string> = { Vermilion: '14.5', Venetian: '11.9', Maroon: '14.5', Umber: '13.2', Ochre: '10.6', Cerulean: '11.4' };
      expect(flat.toFixed(1)).toBe(want[f.name]);
      // every identity that picks this family produces the same gated paint
      const p = fieldPaint(`host-${f.name}-${f.top}`, 'quote', redTheme);
      if (p.top === f.top && p.body === f.body) {
        expect(contrast(ivory, glowOver(p.body, p.glow))).toBeGreaterThanOrEqual(7);
        expect(contrast(ivory, glowOver(p.top, p.glow))).toBeGreaterThanOrEqual(4.5);
      }
    });
  }

  test('the glow helper composites in sRGB', () => {
    expect(hexOf(glowOver('#000000', 'rgba(255,255,255,0.5)'))).toBe('#808080');
    expect(glowOver('#A8321F', 'transparent')).toEqual(rgb('#A8321F')!);
  });
});

describe('non-Rothko themes fall back cleanly with readable contrast on every bundled theme', () => {
  test('a theme with field uses paper2 and fieldElevated with seamPct=0 so accent2 never cuts behind text', () => {
    const t = { id: 'rothko-daylight', paper2: '#FBF1DC', fieldElevated: '#FFF7E8', accent2: '#9C1D15', fieldMode: 'color-field' };
    const p = fieldPaint('politico.com', 'quote', t);
    expect([p.top, p.body, p.seam, p.seamPct, p.flat]).toEqual(['#FFF7E8', '#FBF1DC', '#FBF1DC', 0, false]);
    expect(p.topPct).toBeGreaterThanOrEqual(22); expect(p.topPct).toBeLessThanOrEqual(48);
  });
  test('a theme without field gets flat square blocks with seamPct=0', () => {
    const t = { id: 'newsprint', paper2: '#EDEAE2', accent2: '#7F1A15', fieldMode: '' };
    const p = fieldPaint('politico.com', 'quote', t);
    expect(p.flat).toBe(true);
    expect([p.top, p.body, p.seam, p.seamPct]).toEqual(['#EDEAE2', '#EDEAE2', '#EDEAE2', 0]);
    expect([p.glow, p.shade]).toEqual(['transparent', 'transparent']);
  });
  test('every bundled theme keeps fg >= 4.5:1 on top, body, and any active seam', () => {
    for (const raw of Object.values(BUNDLED)) {
      const doc = decode(raw);
      for (const scheme of ['light', 'dark']) {
        const theme = resolve(doc, scheme, false);
        const fg = rgb(theme.fg)!;
        for (const id of ['politico.com', 'reuters.com', 'apnews.com', 'texture:doc-1']) {
          for (let i = 0; i < 6; i++) {
            const p = fieldPaint(id, `quote-${i}`, theme);
            const topBg = p.glow === 'transparent' ? rgb(p.top)! : glowOver(p.top, p.glow);
            const bodyBg = p.glow === 'transparent' ? rgb(p.body)! : glowOver(p.body, p.glow);
            expect(contrast(fg, topBg)).toBeGreaterThanOrEqual(4.5);
            expect(contrast(fg, bodyBg)).toBeGreaterThanOrEqual(4.5);
            if (p.seamPct > 0) {
              expect(contrast(fg, rgb(p.seam)!)).toBeGreaterThanOrEqual(4.5);
            }
          }
        }
      }
    }
  });
  test('fieldPaintForCite resolves each desk window independently even when anchors collide (b1-c1)', () => {
    const docs = [
      { address: 'pub:/story-a', cites: [{ anchor: 'b1-c1', kind: 'web', host: 'politico.com', quote: 'A' }] },
      { address: 'pub:/story-b', cites: [{ anchor: 'b1-c1', kind: 'web', host: 'reuters.com', quote: 'B' }] },
    ];
    expect(fieldPaintForCite('pub:/story-a|b1-c1', docs, redTheme)).toEqual(fieldPaint('politico.com', 'A', redTheme));
    expect(fieldPaintForCite('pub:/story-b|b1-c1', docs, redTheme)).toEqual(fieldPaint('reuters.com', 'B', redTheme));
  });
});

describe('the RothkoField contract keeps the owner no-line rule and opaque text padding', () => {
  const read = (f: string): string => require('node:fs').readFileSync(new URL(f, import.meta.url), 'utf8') as string;
  const sourceField = read('./source-field.contract');
  const types = read('./source-field-types.contract');
  test('FieldPaint has every paint field and the shape stays in the shared contract', () => {
    for (const f of ['top: string', 'body: string', 'seam: string', 'glow: string', 'shade: string', 'topPct: number', 'seamPct: number', 'flat: bool']) expect(types).toContain(f);
  });
  test('RothkoField and FieldBand have no radius, outline, border or shadow, and keep the section 4.5 mask and bands', () => {
    const start = sourceField.indexOf('component RothkoField');
    const end = sourceField.indexOf('// State 1:');
    const body = sourceField.slice(start, end);
    for (const bad of ['border-radius', 'box-shadow', 'outline', 'border-width', 'border-style', 'border-color']) expect(body).not.toContain(bad);
    expect(body).toContain('break-inside="avoid"');
    expect(body).toContain('mask-image="linear-gradient(90deg, transparent 0%, #000 5%, #000 95%, transparent 100%)"');
    expect(body).toContain('mask-image="linear-gradient(180deg, transparent 0%, #000 9%, #000 91%, transparent 100%)"');
    expect(body).toContain('radial-gradient(110% 80% at 36% 28%, ${glow} 0%, transparent 72%), radial-gradient(90% 90% at 82% 84%, ${shade} 0%, transparent 70%)');
    expect(body).toContain('padding="26px 30px"');
  });
  test('padding keeps text inside the fully opaque part of the mask at the narrowest 15rem x 10.5rem field', () => {
    const rem = 16;
    const w = 15 * rem, h = 10.5 * rem;
    const innerX = w * 0.05, innerY = h * 0.09;          // horizontal mask fade 5%, band vertical fade 9%
    expect(innerX).toBeLessThan(30); expect(innerY).toBeLessThan(26);
    expect(sourceField).toContain('padding="26px 30px"');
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
    expect(sourceField).toContain('Btn(label="Open source"');
    expect(sourceField).toContain('Btn(label="Fold"');
    expect(sourceField).toContain('press=unfoldOpen(c.target, c.title)');
    expect(sourceField).toContain('th.reducedMotion');
  });
  test('reader.contract has no old rectangles, centers 80%-width State 1 Rothko fields below prose on wide panes, and drops tabular prose', () => {
    const reader = read('./reader.contract');
    for (const bad of ['component SideNote', 'component CiteCard', 'font-variant-numeric="tabular-nums"', 'wrap-flow="both"']) expect(reader).not.toContain(bad);
    expect(sourceField).toContain('width=(wide ? "80%" : "100%")');
    expect(sourceField).toContain('align-items="center"');
    expect(reader).toContain('derive wideField = paneW >= 520');
    expect(reader).toContain('component BlockView');
    expect(reader).toMatch(/component BlockView[\s\S]*?\n  view\n    view width="100%" position="relative"/);
  });
});
