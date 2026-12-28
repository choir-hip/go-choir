// The washes inside a Rothko field and on the page's ground (docs/design/rothko-design-system-2026-12-24.md, C14 and C16). Owner, 2026-12-24: first "not a flat fill",
// then, on seeing strokes in a repeating tile: "Rothko-like again, with LESS visible brush strokes". Three pictures of haze (assets/brush/*.png, painted by
// skills/rothko-surfaces/brush.mjs), each laid once over the whole field in one colour: the pigment beneath, then the paint where it lies thick and where it lies thin.
// The flat interior stays for machines with little room. A picture that has not come yet, or never comes, leaves the flat body.
// frontend/src/lib/surface/brush.js is the same for the landing page; the test holds the two equal.
//
// Failure list (rothko-brush.test.ts names each):
//  B1 a field large enough to show a wash is a flat fill, or the wash cannot be seen in some theme; or it is loud enough to compete with the words.
//  B2 a wash leaves the solid paint: past the ragged edge, or on the thin margin of a veil.
//  B3 an ink that clears its contrast gate on the flat body loses it on some part of the wash.
//  B4 a motif repeats inside one field, or can be picked out as a stroke; a picture leaves part of the box bare, or shows its own edge inside it.
//  B5 one content is painted differently on the landing page and in the app, or the two carry different pictures, or the landing page is built without them.
//  B6 a machine with little room, or a person who asked for less transparency, still gets the washes.
//  B7 after a change of theme a field keeps the old theme's washes.
//  B9 the page's ground is flat; or its blocks come so near the tone of a card that cards sink into them; or an ink on the ground loses its gate.
//  B10 the seam over the App Dock (C17) reaches the thin margin of the sheet's veil, or ends in a straight cut, or its edges are straight lines.
//  B11 a small field lays thirteen coats closer together than the brush is ragged, in the app or on the landing page.
import { contrastRatio, gamutMapOklch, hexToRgb01, linearRgbToOklab, oklabToOklch, relativeLuminance, rgb01ToHex, srgbToLinearRgb, type Rgb01 } from './rothko-field.ts';
import { rgb } from './theme-color.ts';

/** A field whose short side is less than this shows too few strokes to read as brushwork, and stays flat. */
export const BRUSH_LEAST = 40;
/** How far the paint goes from the body in OKLCH lightness where it lies thickest or thinnest, and how much of the pigment shows at most. */
export const BRUSH_DEPTH = 0.024;
export const BRUSH_PIGMENT = 0.15;

/** One wash: which picture (0 the pigment beneath, 1 lighter paint, 2 darker paint) and where it lies. */
export type BrushTile = { id: number; x: number; y: number; w: number; h: number };
/** How much larger than the field the light and dark washes are laid, so that each content shows another part of them. */
export const BRUSH_LARGER = 1.5;
/**
 * Where the three pictures lie in a box and its solid-contour margin: each once, stretched, so that nothing repeats however wide the field is. The pigment lies on the
 * box itself, for it carries the worn margin; the other two are larger and shifted by the content's seed. Whole points.
 */
export function brushTiles(seed: number, width: number, height: number, margin = 0): BrushTile[] {
  if (Math.min(width, height) < BRUSH_LEAST) return [];
  const w = Math.ceil(width) + 2 * margin, h = Math.ceil(height) + 2 * margin, W = Math.ceil(w * BRUSH_LARGER), H = Math.ceil(h * BRUSH_LARGER);
  const shift = (word: number, room: number): number => -margin - Math.round(((word & 1023) / 1023) * room);
  const x = shift(seed, W - w), y = shift(seed >>> 12, H - h);
  return [{ id: 0, x: -margin, y: -margin, w, h }, { id: 1, x, y, w: W, h: H }, { id: 2, x, y, w: W, h: H }];
}

/** A closed contour (contourPath's own form) as a CSS polygon in shares of its drawing, so that it follows the box as the drawing does. */
export function brushClip(d: string, fullWidth: number, fullHeight: number): string {
  const n = (d.match(/-?[\d.]+/g) ?? []).map(Number);
  let x = 0, y = 0;
  const at: string[] = [];
  for (let i = 0; i + 1 < n.length; i += 2) {
    x += n[i]; y += n[i + 1];
    at.push(`${Math.round((x / fullWidth) * 10000) / 100}% ${Math.round((y / fullHeight) * 10000) / 100}%`);
  }
  return `polygon(${at.join(', ')})`;
}

export type BrushTones = { light: string; dark: string; pigment: string };
const over = (a: Rgb01, b: Rgb01, o: number): Rgb01 => ({ r: a.r * o + b.r * (1 - o), g: a.g * o + b.g * (1 - o), b: a.b * o + b.b * (1 - o) });
const SHARES = [0, 0.25, 0.5, 0.75, 1];
/**
 * What an ink must still have on every stroke, from what it has on the flat body. The reading ink (the first) loses at most 15% of it, never needs more than 7, and
 * keeps at least 4.5; other text keeps 4.5 and a mark 3. An ink under 3 on the flat body is not used there.
 */
const gateOf = (ratio: number, reading: boolean): number => (reading && ratio >= 4.5 ? Math.min(7, Math.max(4.5, ratio * 0.85)) : ratio >= 4.5 ? 4.5 : ratio >= 3 ? 3 : 0);

/** The three colours of a body's strokes: as far as BRUSH_DEPTH and BRUSH_PIGMENT where every ink keeps its gate on every mixture of them, else as far as it does. */
export function brushTones(body: string, under: string, inks: readonly string[]): BrushTones {
  const flat = hexToRgb01(body);
  const lch = (c: Rgb01) => oklabToOklch(linearRgbToOklab(srgbToLinearRgb(c)));
  const b = lch(flat), u = lch(hexToRgb01(under)), rad = (h: number): number => (h * Math.PI) / 180;
  const bx = b.c * Math.cos(rad(b.h)), by = b.c * Math.sin(rad(b.h)), ux = u.c * Math.cos(rad(u.h)), uy = u.c * Math.sin(rad(u.h));
  const tone = (l: number, x: number, y: number): Rgb01 => hexToRgb01(gamutMapOklch({ l, c: Math.hypot(x, y), h: (Math.atan2(y, x) / Math.PI) * 180 }).hex);
  const stroke = (d: number): Rgb01 => (d === 0 ? flat : tone(b.l + d, bx * (1 + (d / BRUSH_DEPTH) * 0.12), by * (1 + (d / BRUSH_DEPTH) * 0.12)));
  const ground = (k: number): Rgb01 => (k === 0 ? flat : tone(b.l + (u.l - b.l) * k * 0.4, bx + (ux - bx) * k, by + (uy - by) * k));
  const held = inks.map((ink, n) => { const c = hexToRgb01(ink); return { c, y: relativeLuminance(c), gate: gateOf(contrastRatio(c, flat), n === 0) }; }).filter((i) => i.gate > 0);
  const clears = (pigment: Rgb01, strokes: Rgb01[]): boolean => strokes.every((s) => SHARES.every((p) => SHARES.every((q) => {
    const y = relativeLuminance(over(s, over(pigment, flat, p), q));
    // 0.02 for the mixtures between these and for rounding
    return held.every((i) => (Math.max(y, i.y) + 0.05) / (Math.min(y, i.y) + 0.05) >= i.gate + (p + q > 0 ? 0.02 : 0));
  })));
  const most = (steps: number, ok: (share: number) => boolean): number => { for (let i = steps; i > 0; i -= 1) if (ok(i / steps)) return i / steps; return 0; };
  // A step of 0.024 from black rounds to black: paint near black is lifted further, or it is dead flat (the Chapel's canvases are not).
  const lift = b.l < 0.06 ? 0.075 : BRUSH_DEPTH;
  const up = stroke(lift * most(11, (s) => clears(flat, [stroke(lift * s)])));
  // Paint near white has no room above it: it goes a little further down instead.
  const sink = b.l > 0.9 ? 0.03 : BRUSH_DEPTH;
  const down = stroke(-sink * most(11, (s) => clears(flat, [stroke(-sink * s)])));
  const pigment = ground(BRUSH_PIGMENT * most(11, (s) => clears(ground(BRUSH_PIGMENT * s), [up, down])));
  return { light: rgb01ToHex(up), dark: rgb01ToHex(down), pigment: rgb01ToHex(pigment) };
}

/** The ground's margin lies this much darker than the theme's paper, and its blocks go at most this share of the way to the card's tone, always `GROUND_APART` short of it (OKLab). */
export const GROUND_DEEP = 0.03;
export const GROUND_BLOCK = 0.5;
export const GROUND_APART = 0.04;
export type GroundWash = { base: string; block: string; light: string; dark: string };
/** The four colours of a page's ground (C16): the canvas, the two blocks hung on it, and the paint on both where it lies thick and thin. */
export function groundWash(paper: string, card: string, inks: readonly string[]): GroundWash {
  const lab = (h: string) => linearRgbToOklab(srgbToLinearRgb(hexToRgb01(h)));
  const p = lab(paper), c = lab(card), flat = hexToRgb01(paper), far = Math.hypot(c.l - p.l, c.a - p.a, c.b - p.b);
  const tone = (l: number, a: number, b: number): Rgb01 => hexToRgb01(gamutMapOklch(oklabToOklch({ l, a, b })).hex);
  const held = inks.map((ink, n) => { const i = hexToRgb01(ink); return { y: relativeLuminance(i), gate: gateOf(contrastRatio(i, flat), n === 0) }; }).filter((i) => i.gate > 0);
  const clears = (r: Rgb01): boolean => { const y = relativeLuminance(r); return held.every((i) => (Math.max(y, i.y) + 0.05) / (Math.min(y, i.y) + 0.05) >= i.gate + 0.02); };
  const most = (f: (share: number) => Rgb01): Rgb01 => { for (let i = 12; i > 0; i -= 1) { const r = f(i / 12); if (clears(r)) return r; } return flat; };
  const share = Math.max(0, Math.min(GROUND_BLOCK, far > 0 ? 1 - (GROUND_APART + 0.004) / far : 0));
  const base = most((k) => tone(p.l - GROUND_DEEP * k, p.a, p.b));
  const block = most((k) => tone(p.l + (c.l - p.l) * share * k, p.a + (c.a - p.a) * share * k, p.b + (c.b - p.b) * share * k));
  // the ends of every mixture clear the gates, and luminance between two ends lies between theirs
  const m = linearRgbToOklab(srgbToLinearRgb({ r: (base.r + block.r) / 2, g: (base.g + block.g) / 2, b: (base.b + block.b) / 2 }));
  const wash = (d: number): Rgb01 => most((k) => tone(m.l + d * k, m.a, m.b));
  return { base: rgb01ToHex(base), block: rgb01ToHex(block), light: rgb01ToHex(wash(BRUSH_DEPTH)), dark: rgb01ToHex(wash(-BRUSH_DEPTH)) };
}

/** The strokes of one body in a theme, asked by "<body>|<under>|<inks>"; `inks`, parted by ";" with the reading ink first, only where they are not the theme's own (a theme's sample in Settings). "<paper>|<card>|ground" asks for the page's ground. */
export type BrushPaint = { key: string; pigment: string; light: string; dark: string; coats: { id: number; tint: string }[] };
export function brushPaint(key: string, theme: object): BrushPaint {
  const t = theme as Record<string, string | undefined>;
  const hex = (v: string | undefined): string => { const c = rgb(v ?? ''); return c ? rgb01ToHex({ r: c[0] / 255, g: c[1] / 255, b: c[2] / 255 }) : ''; };
  const [b, u, own] = key.split('|'), body = hex(b), under = hex(u);
  const none = { pigment: '', light: '', dark: '' };
  if (!body || !under) return { key, ...none, coats: [] };
  const inks = (own && own !== 'ground' ? own.split(';') : ['fg', 'muted', 'accent', 'accent2', 'onAccent', 'success', 'danger'].map((k) => t[k])).map(hex).filter((c) => c !== '');
  if (own === 'ground') {
    const g = groundWash(body, under, inks);
    return { key, ...none, coats: [g.base, g.block, g.light, g.dark].map((tint, id) => ({ id, tint })) };
  }
  const { pigment, light, dark } = brushTones(body, under, inks);
  return { key, pigment, light, dark, coats: [pigment, light, dark].map((tint, id) => ({ id, tint })) };
}
