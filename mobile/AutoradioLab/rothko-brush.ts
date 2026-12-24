// The brushwork inside a Rothko field (docs/design/rothko-design-system-2026-12-24.md, C14). Owner, 2026-12-24: "The whole rectangle should be mottled brushes,
// Rothko-esque ... not a flat fill"; the flat interior stays for machines with little room. Three translucent coats over the body, each one picture of brushstrokes
// (assets/brush/*.png, painted by skills/rothko-surfaces/brush.mjs) in one colour: the pigment beneath, then the paint where it lies thick and where it lies thin.
// A picture that has not come yet, or never comes, leaves the flat body. frontend/src/lib/surface/brush.js is the same for the landing page; the test holds the two equal.
//
// Failure list (written before the code; rothko-brush.test.ts names each):
//  B1 a field large enough to show brushstrokes is a flat fill, or its strokes cannot be seen in some theme.
//  B2 a stroke leaves the solid paint: past the ragged edge, or on the thin margin of a veil.
//  B3 an ink that clears its contrast gate on the flat body loses it on some stroke.
//  B4 the strokes leave part of the box bare at some size, show a seam, or take many pictures.
//  B5 one content is painted differently on the landing page and in the app, or the two carry different pictures.
//  B6 a machine with little room, or a person who asked for less transparency, still gets the strokes.
//  B7 after a change of theme a field keeps the old theme's strokes.
import { contrastRatio, gamutMapOklch, hexToRgb01, linearRgbToOklab, oklabToOklch, relativeLuminance, rgb01ToHex, srgbToLinearRgb, type Rgb01 } from './rothko-field.ts';
import { rgb } from './themes.ts';

/** A field whose short side is less than this shows too few strokes to read as brushwork, and stays flat. */
export const BRUSH_LEAST = 40;
/** How far the paint goes from the body in OKLCH lightness where it lies thickest or thinnest, and how much of the pigment shows at most. */
export const BRUSH_DEPTH = 0.055;
export const BRUSH_PIGMENT = 0.275;

export type BrushTile = { id: number; x: number; y: number };
/** Where the pictures lie in a box and its solid-contour margin: squares of `cell` points, one where the full surface fits in it, else in a row. Whole points, so that no seam shows. */
export function brushTiles(seed: number, width: number, height: number, margin = 0): { cell: number; tiles: BrushTile[] } {
  if (Math.min(width, height) < BRUSH_LEAST) return { cell: 0, tiles: [] };
  const fullW = width + 2 * margin, fullH = height + 2 * margin;
  const cell = Math.ceil(Math.max(420, 1.15 * Math.min(fullW, fullH), Math.max(fullW, fullH) / 6));
  const along = (side: number, word: number): number[] => {
    const span = side + 2 * margin;
    const from = span <= cell ? word % (cell - span + 1) : word % cell;
    const out: number[] = [];
    for (let x = -margin - from; x < side + margin; x += cell) out.push(x);
    return out;
  };
  const tiles: BrushTile[] = [];
  for (const y of along(height, seed >>> 16)) for (const x of along(width, seed & 0xffff)) tiles.push({ id: tiles.length, x, y });
  return { cell, tiles };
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
  const up = stroke(BRUSH_DEPTH * most(11, (s) => clears(flat, [stroke(BRUSH_DEPTH * s)])));
  const down = stroke(-BRUSH_DEPTH * most(11, (s) => clears(flat, [stroke(-BRUSH_DEPTH * s)])));
  const pigment = ground(BRUSH_PIGMENT * most(11, (s) => clears(ground(BRUSH_PIGMENT * s), [up, down])));
  return { light: rgb01ToHex(up), dark: rgb01ToHex(down), pigment: rgb01ToHex(pigment) };
}

type BrushNav = { deviceMemory?: number; connection?: { saveData?: boolean } };
/** Exact Web hides `navigator` from data modules, so app.json's `window.choirWeb.nav()` carries only deviceMemory and saveData. */
function hostNav(): BrushNav | undefined {
  try {
    const bridged = (globalThis as { choirWeb?: { nav?: () => BrushNav } }).choirWeb?.nav?.();
    if (bridged && typeof bridged === 'object') return bridged;
  } catch { /* fall back to global navigator */ }
  return (globalThis as { navigator?: BrushNav }).navigator;
}
/** Whether this machine has room for the strokes: not when it says it has little memory or that the person is saving data. A host that says nothing has room. */
export function brushRoom(nav: BrushNav | undefined = hostNav()): boolean {
  return !((nav?.deviceMemory ?? 8) <= 2 || nav?.connection?.saveData === true);
}

/** The strokes of one body in a theme, asked by "<body>|<under>|<inks>"; `inks`, parted by ";" with the reading ink first, only where they are not the theme's own (a theme's sample in Settings). */
export type BrushPaint = { key: string; coats: { id: number; tint: string }[] };
export function brushPaint(key: string, theme: object): BrushPaint {
  const t = theme as Record<string, string | undefined>;
  const hex = (v: string | undefined): string => { const c = rgb(v ?? ''); return c ? rgb01ToHex({ r: c[0] / 255, g: c[1] / 255, b: c[2] / 255 }) : ''; };
  const [b, u, own] = key.split('|'), body = hex(b), under = hex(u);
  if (!body || !under) return { key, coats: [] };
  const inks = (own ? own.split(';') : ['fg', 'muted', 'accent', 'accent2', 'onAccent', 'success', 'danger'].map((k) => t[k])).map(hex).filter((c) => c !== '');
  const { pigment, light, dark } = brushTones(body, under, inks);
  return { key, coats: [pigment, light, dark].map((tint, id) => ({ id, tint })) };
}
