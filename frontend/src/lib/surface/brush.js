// The brushwork inside a Rothko field, on the landing page: the same as mobile/AutoradioLab/rothko-brush.ts, which says why and carries the failure list;
// rothko-brush.test.ts holds the two equal. The pictures are painted by skills/rothko-surfaces/brush.mjs.
import { contrastRatio, gamutMapOklch, hexToRgb01, linearRgbToOklab, oklabToOklch, relativeLuminance, rgb01ToHex, srgbToLinearRgb } from './color.js';

/** A field whose short side is less than this shows too few strokes to read as brushwork, and stays flat. */
export const BRUSH_LEAST = 40;
/** How far the paint goes from the body in OKLCH lightness where it lies thickest or thinnest, and how much of the pigment shows at most. */
export const BRUSH_DEPTH = 0.055;
export const BRUSH_PIGMENT = 0.275;

/** Where the pictures lie in a box and its solid-contour margin: squares of `cell` points, one where the full surface fits in it, else in a row. Whole points, so that no seam shows. */
export function brushTiles(seed, width, height, margin = 0) {
  if (Math.min(width, height) < BRUSH_LEAST) return { cell: 0, tiles: [] };
  const fullW = width + 2 * margin, fullH = height + 2 * margin;
  const cell = Math.ceil(Math.max(420, 1.15 * Math.min(fullW, fullH), Math.max(fullW, fullH) / 6));
  const along = (side, word) => {
    const span = side + 2 * margin;
    const from = span <= cell ? word % (cell - span + 1) : word % cell;
    const out = [];
    for (let x = -margin - from; x < side + margin; x += cell) out.push(x);
    return out;
  };
  const tiles = [];
  for (const y of along(height, seed >>> 16)) for (const x of along(width, seed & 0xffff)) tiles.push({ id: tiles.length, x, y });
  return { cell, tiles };
}

/** A closed contour (contourPath's own form) as a CSS polygon in shares of its drawing, so that it follows the box as the drawing does. */
export function brushClip(d, fullWidth, fullHeight) {
  const n = (d.match(/-?[\d.]+/g) ?? []).map(Number);
  let x = 0, y = 0;
  const at = [];
  for (let i = 0; i + 1 < n.length; i += 2) {
    x += n[i]; y += n[i + 1];
    at.push(`${Math.round((x / fullWidth) * 10000) / 100}% ${Math.round((y / fullHeight) * 10000) / 100}%`);
  }
  return `polygon(${at.join(', ')})`;
}

const over = (a, b, o) => ({ r: a.r * o + b.r * (1 - o), g: a.g * o + b.g * (1 - o), b: a.b * o + b.b * (1 - o) });
const SHARES = [0, 0.25, 0.5, 0.75, 1];
/**
 * What an ink must still have on every stroke, from what it has on the flat body. The reading ink (the first) loses at most 15% of it, never needs more than 7, and
 * keeps at least 4.5; other text keeps 4.5 and a mark 3. An ink under 3 on the flat body is not used there.
 */
const gateOf = (ratio, reading) => (reading && ratio >= 4.5 ? Math.min(7, Math.max(4.5, ratio * 0.85)) : ratio >= 4.5 ? 4.5 : ratio >= 3 ? 3 : 0);

/** The three colours of a body's strokes: as far as BRUSH_DEPTH and BRUSH_PIGMENT where every ink keeps its gate on every mixture of them, else as far as it does. */
export function brushTones(body, under, inks) {
  const flat = hexToRgb01(body);
  const lch = (c) => oklabToOklch(linearRgbToOklab(srgbToLinearRgb(c)));
  const b = lch(flat), u = lch(hexToRgb01(under)), rad = (h) => (h * Math.PI) / 180;
  const bx = b.c * Math.cos(rad(b.h)), by = b.c * Math.sin(rad(b.h)), ux = u.c * Math.cos(rad(u.h)), uy = u.c * Math.sin(rad(u.h));
  const tone = (l, x, y) => hexToRgb01(gamutMapOklch({ l, c: Math.hypot(x, y), h: (Math.atan2(y, x) / Math.PI) * 180 }).hex);
  const stroke = (d) => (d === 0 ? flat : tone(b.l + d, bx * (1 + (d / BRUSH_DEPTH) * 0.12), by * (1 + (d / BRUSH_DEPTH) * 0.12)));
  const ground = (k) => (k === 0 ? flat : tone(b.l + (u.l - b.l) * k * 0.4, bx + (ux - bx) * k, by + (uy - by) * k));
  const held = inks.map((ink, n) => { const c = hexToRgb01(ink); return { c, y: relativeLuminance(c), gate: gateOf(contrastRatio(c, flat), n === 0) }; }).filter((i) => i.gate > 0);
  const clears = (pigment, strokes) => strokes.every((s) => SHARES.every((p) => SHARES.every((q) => {
    const y = relativeLuminance(over(s, over(pigment, flat, p), q));
    // 0.02 for the mixtures between these and for rounding
    return held.every((i) => (Math.max(y, i.y) + 0.05) / (Math.min(y, i.y) + 0.05) >= i.gate + (p + q > 0 ? 0.02 : 0));
  })));
  const most = (steps, ok) => { for (let i = steps; i > 0; i -= 1) if (ok(i / steps)) return i / steps; return 0; };
  const up = stroke(BRUSH_DEPTH * most(11, (s) => clears(flat, [stroke(BRUSH_DEPTH * s)])));
  const down = stroke(-BRUSH_DEPTH * most(11, (s) => clears(flat, [stroke(-BRUSH_DEPTH * s)])));
  const pigment = ground(BRUSH_PIGMENT * most(11, (s) => clears(ground(BRUSH_PIGMENT * s), [up, down])));
  return { light: rgb01ToHex(up), dark: rgb01ToHex(down), pigment: rgb01ToHex(pigment) };
}

/** Whether this machine has room for the strokes: not when it says it has little memory or that the person is saving data. A host that says nothing has room. */
export function brushRoom(nav = globalThis.navigator) {
  return !((nav?.deviceMemory ?? 8) <= 2 || nav?.connection?.saveData === true);
}

