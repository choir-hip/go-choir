// The three controls of a window as dabs of paint (docs/design/rothko-design-system-2026-12-24.md, C18). Owner, 2026-12-24: "blended layered dots of paint rather than
// plain circles". Each dab is thin at the rim and full at the heart, every coat with an edge and a place of its own. The shape and the pigments are Gemini Neon's.
//
// Failure list (rothko-dab.test.ts names each):
//  D1 a dab is a plain circle, or its coats share one edge, or the three are one shape in three colours.
//  D2 the full coat of a dab does not stand 3:1 on the window's paper in some theme (the raw red, yellow and green did not on Daylight).
//  D3 the three are told apart by colour alone, or red, yellow and green cannot be named from their hue.
//  D4 an unfocused window's dabs are as loud as the focused one's, or a dab reaches past its 20 by 20 drawing.
//  D5 a slow machine draws as many coats as a fast one.
//  D6 the coats round the full one cannot be seen on a dark window, so the dab reads as a blurred circle; or a page that cannot be closed has a dab dimmed twice.
import { contrastRatio, gamutMapOklch, hexToRgb01, linearRgbToOklab, oklabToOklch, rgb01ToHex, srgbToLinearRgb, type Rgb01 } from './rothko-field.ts';

export type DabCoat = { id: number; d: string; fill: string; opacity: number };
export type Dab = { kind: string; coats: DabCoat[]; rest: DabCoat[] };
export const DAB_KINDS = ['close', 'minimize', 'maximize'] as const;
// cinnabar, ochre, viridian: [hue, chroma, lightness] on a dark window and on a light one
const PIGMENT = { close: [[26, 0.155, 0.58], [26, 0.145, 0.47]], minimize: [[82, 0.135, 0.74], [74, 0.115, 0.52]], maximize: [[152, 0.125, 0.65], [152, 0.115, 0.49]] } as const;
/** Radius, unevenness, opacity and place of each coat, from the rim in. */
const COATS = [[8.8, 0.24, 0.22, 0, 0], [7.2, 0.2, 0.44, 0.35, 0.25], [5.3, 0.18, 0.88, 0, 0], [3.2, 0.18, 0.3, -0.6, -0.4]] as const;
const REST = [0.08, 0.16, 0.42] as const;

const random = (seed: number) => { let s = seed | 0; return (): number => { s = (s + 0x6d2b79f5) | 0; let t = Math.imul(s ^ (s >>> 15), 1 | s); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return ((t ^ (t >>> 14)) >>> 0) / 4294967296; }; };
/** The outline a brush tip leaves: a softened square, a little turned, no two alike. */
function outline(seed: number, r: number, uneven: number, x: number, y: number): string {
  const next = random(seed), power = 2.25 + next() * 0.25, turn = (next() - 0.5) * 0.35, wide = 1.03 + (next() - 0.5) * 0.12, tall = 0.97 + (next() - 0.5) * 0.12;
  const waves = [2, 3, 4, 5].map((k) => [k, next() * Math.PI * 2, (next() * 0.5 + 0.5) / k]);
  const at = Array.from({ length: 24 }, (_, i) => {
    const a = (i / 24) * Math.PI * 2, c = Math.cos(a), s = Math.sin(a);
    const far = Math.min(9.4, (r / (Math.abs(c) ** power + Math.abs(s) ** power) ** (1 / power)) * (1 + uneven * waves.reduce((p, [k, f, w]) => p + Math.sin(k * a + f) * w, 0)));
    const u = c * far * wide, v = s * far * tall, px = 10 + x + u * Math.cos(turn) - v * Math.sin(turn), py = 10 + y + u * Math.sin(turn) + v * Math.cos(turn);
    return `${Math.max(0.2, Math.min(19.8, px)).toFixed(1)} ${Math.max(0.2, Math.min(19.8, py)).toFixed(1)}`;
  });
  return `M${at.join('L')}z`;
}

const over = (a: Rgb01, b: Rgb01, o: number): Rgb01 => ({ r: a.r * o + b.r * (1 - o), g: a.g * o + b.g * (1 - o), b: a.b * o + b.b * (1 - o) });
/** The dabs of a window whose paper is `paper`; `quiet` is the ink of a window at rest. At tier 1 the two coats that carry the shape. */
export function windowDabs(paper: string, quiet: string, tier = 2): Dab[] {
  const p = hexToRgb01(paper), dark = oklabToOklch(linearRgbToOklab(srgbToLinearRgb(p))).l < 0.5, clear = (h: string): boolean => contrastRatio(rgb01ToHex(over(hexToRgb01(h), p, COATS[2][2])), paper) >= 3.05;
  return DAB_KINDS.map((kind, n) => {
    const colors = kind === 'close' ? PIGMENT.close : kind === 'minimize' ? PIGMENT.minimize : PIGMENT.maximize;
    const [h, c, l0] = dark ? colors[0] : colors[1];
    const tone = (l: number): string => gamutMapOklch({ l: Math.max(0.04, Math.min(0.97, l)), c, h }).hex;
    let l: number = l0;
    while (!clear(tone(l)) && l > 0.05 && l < 0.96) l += dark ? 0.005 : -0.005;
    const heart = tone(l + (dark ? 0.09 : -0.07));
    const drawn = COATS.map(([r, uneven, opacity, x, y], id) => ({ id, d: outline(n * 97 + id * 31 + 5, r, uneven, x, y), fill: id === 3 ? heart : tone(l), opacity }));
    const coats = tier < 2 ? [{ ...drawn[1], opacity: 0.42 }, drawn[2]] : drawn;
    return { kind, coats, rest: coats.filter((k) => k.id < 3).map((k) => ({ ...k, fill: quiet, opacity: REST[+k.id] })) };
  });
}
