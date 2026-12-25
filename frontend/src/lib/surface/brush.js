// The brushwork inside a Rothko field, on the landing page: the same as mobile/AutoradioLab/rothko-brush.ts, which says why and carries the failure list;
// rothko-brush.test.ts holds the two equal. The pictures are painted by skills/rothko-surfaces/brush.mjs.
import { contrastRatio, gamutMapOklch, hexToRgb01, linearRgbToOklab, oklabToOklch, relativeLuminance, rgb01ToHex, srgbToLinearRgb } from './color.js';

/** A field whose short side is less than this shows too few strokes to read as brushwork, and stays flat. */
export const BRUSH_LEAST = 40;
/** How far the paint goes from the body in OKLCH lightness where it lies thickest or thinnest, and how much of the pigment shows at most. */
export const BRUSH_DEPTH = 0.024;
export const BRUSH_PIGMENT = 0.15;

/** How much larger than the field the light and dark washes are laid, so that each content shows another part of them. */
export const BRUSH_LARGER = 1.5;
/** Where the three pictures lie in a box and its solid-contour margin: each once, stretched, so that nothing repeats; the light and dark ones larger and shifted by the seed. */
export function brushTiles(seed, width, height, margin = 0) {
  if (Math.min(width, height) < BRUSH_LEAST) return [];
  const w = Math.ceil(width) + 2 * margin, h = Math.ceil(height) + 2 * margin, W = Math.ceil(w * BRUSH_LARGER), H = Math.ceil(h * BRUSH_LARGER);
  const shift = (word, room) => -margin - Math.round(((word & 1023) / 1023) * room);
  const x = shift(seed, W - w), y = shift(seed >>> 12, H - h);
  return [{ id: 0, x: -margin, y: -margin, w, h }, { id: 1, x, y, w: W, h: H }, { id: 2, x, y, w: W, h: H }];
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
  // A step of 0.024 from black rounds to black: paint near black is lifted further, or it is dead flat (the Chapel's canvases are not).
  const lift = b.l < 0.06 ? 0.075 : BRUSH_DEPTH;
  const up = stroke(lift * most(11, (s) => clears(flat, [stroke(lift * s)])));
  const sink = b.l > 0.9 ? 0.03 : BRUSH_DEPTH;
  const down = stroke(-sink * most(11, (s) => clears(flat, [stroke(-sink * s)])));
  const pigment = ground(BRUSH_PIGMENT * most(11, (s) => clears(ground(BRUSH_PIGMENT * s), [up, down])));
  return { light: rgb01ToHex(up), dark: rgb01ToHex(down), pigment: rgb01ToHex(pigment) };
}

