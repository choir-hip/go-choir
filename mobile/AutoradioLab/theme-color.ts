const NUMBER = /^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$/;
export const double = (s: string): number | null => (NUMBER.test(s) ? Number(s) : null);
// A colour is exactly one of: #RGB, #RGBA, #RRGGBB, #RRGGBBAA, or rgb()/rgba() with three numbers 0-255 (or percentages 0-100%) and an optional alpha 0-1 (or 0-100%), written with commas or
// with spaces and a "/". Anything else (a longer hex, an unknown function name, a missing or extra part, a number out of range) is not a colour and the theme is refused: the browser drops an
// invalid colour, and a theme must not make text or the sign-in banner vanish that way.
const NUM = '[+-]?(?:\\d+\\.?\\d*|\\.\\d+)';
const CHAN = `(${NUM}%?)`;
const RGB_COMMA = new RegExp(`^rgba?\\(\\s*${CHAN}\\s*,\\s*${CHAN}\\s*,\\s*${CHAN}\\s*(?:,\\s*(${NUM}%?)\\s*)?\\)$`, 'i');
const RGB_SPACE = new RegExp(`^rgba?\\(\\s*${CHAN}\\s+${CHAN}\\s+${CHAN}\\s*(?:/\\s*(${NUM}%?)\\s*)?\\)$`, 'i');
export function parseColor(input: string): { rgb: [number, number, number]; a: number } | null {
  const v = input.trim();
  const hex = /^#([0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/.exec(v);
  if (hex) {
    let h = hex[1];
    if (h.length <= 4) h = [...h].map((c) => c + c).join('');
    const n = parseInt(h.slice(0, 6), 16);
    return { rgb: [(n >> 16) & 255, (n >> 8) & 255, n & 255], a: h.length === 8 ? parseInt(h.slice(6), 16) / 255 : 1 };
  }
  const m = RGB_COMMA.exec(v) ?? RGB_SPACE.exec(v);
  if (!m) return null;
  const chan = (t: string): number | null => { const pct = t.endsWith('%'); const n = double(pct ? t.slice(0, -1) : t); return n === null ? null : pct ? (n < 0 || n > 100 ? null : n * 2.55) : n < 0 || n > 255 ? null : n; };
  const c = [chan(m[1]), chan(m[2]), chan(m[3])];
  if (c.some((x) => x === null)) return null;
  let a = 1;
  if (m[4] !== undefined) { const pct = m[4].endsWith('%'); const n = double(pct ? m[4].slice(0, -1) : m[4]); if (n === null) return null; a = pct ? n / 100 : n; if (a < 0 || a > 1) return null; }
  return { rgb: [c[0] as number, c[1] as number, c[2] as number], a };
}
export function rgb(s: string): [number, number, number] | null { return parseColor(s)?.rgb ?? null; }
/** The opacity a colour asks for (1 when it names none); 1 too for a string that is not a colour (rgb() refuses it before the gate looks at alpha). */
export function alphaOf(s: string): number { return parseColor(s)?.a ?? 1; }
/** Pre-bake an opacity into a #rgb or #rrggbb color as rgba(r, g, b, a) rounded to 4 decimals for cross-engine determinism. */
export function withAlpha(color: string, alpha: number): string {
  const a = Number.isFinite(alpha) ? Math.min(1, Math.max(0, alpha)) : 1;
  if (a >= 1 || !color) return color;
  const rounded = Math.round(a * 10000) / 10000;
  if (rounded >= 1) return color;
  const trimmed = color.trim();
  const hex6 = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(trimmed);
  if (hex6) {
    return `rgba(${parseInt(hex6[1], 16)}, ${parseInt(hex6[2], 16)}, ${parseInt(hex6[3], 16)}, ${rounded})`;
  }
  const hex3 = /^#([0-9a-f])([0-9a-f])([0-9a-f])$/i.exec(trimmed);
  if (hex3) {
    return `rgba(${parseInt(hex3[1] + hex3[1], 16)}, ${parseInt(hex3[2] + hex3[2], 16)}, ${parseInt(hex3[3] + hex3[3], 16)}, ${rounded})`;
  }
  return color;
}
