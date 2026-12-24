// The reference solver of the Rothko design system (docs/design/rothko-design-system-2026-12-24.md, C1 to C12). Pure, no DOM.
// It is what the document's rules mean where words could be read two ways. The contour itself is the repo's own generator; nothing here redraws it.
import { createPrng, sha256Bytes, digestWord } from '../../frontend/src/lib/surface/digest.js';
import { rothkoContour, contourPath, fieldBrush } from '../../frontend/src/lib/surface/geometry.js';
import { contrastRatio, gamutMapOklch, hexToRgb01, linearRgbToOklab, oklabToOklch, rgb01ToHex, srgbToLinearRgb } from '../../frontend/src/lib/surface/color.js';

export const JND = 0.02;                                   // one just noticeable difference in OKLab (CSS Color 4, section 14.2)
export const FLOOR = 2 * JND;                              // C4: two fields that must read as two
export const BAND = 0.03;                                  // C7: how far paint inside the box may stray from the body, at any tier
export const TARGET = { read: 7, quiet: 4.5, press: 4.5, danger: 4.5, success: 4.5, onAct: 4.5, mark: 3 };
const L_STEP = 0.005;
const NEIGHBOUR = 0.17;                                    // a neighbour's two outer projection coats, lying over this body's margin

// ---- colour
export const lab = (hex) => linearRgbToOklab(srgbToLinearRgb(hexToRgb01(hex)));
export const lch = (hex) => oklabToOklch(lab(hex));
export const dist = (a, b) => { const x = lab(a), y = lab(b); return Math.hypot(x.l - y.l, x.a - y.a, x.b - y.b); };
const withL = (hex, l) => gamutMapOklch({ ...lch(hex), l }).hex;
/** A tone moved in lightness keeps its warmth: a coloured one gains 0.15 of chroma for each 1 of lightness, a grey one (chroma under 0.01) stays grey. */
const deepen = (hex, l) => { const o = lch(hex); return gamutMapOklch({ l, c: o.c < 0.01 ? o.c : o.c + 0.15 * Math.abs(l - o.l), h: o.h }).hex; };
/** `top` at `alpha` over `under`, in sRGB as every host composites it. */
export const over = (top, under, alpha) => {
  const a = hexToRgb01(top), b = hexToRgb01(under), m = (k) => a[k] * alpha + b[k] * (1 - alpha);
  return rgb01ToHex({ r: m('r'), g: m('g'), b: m('b') });
};
export const mix = (a, b, t) => {
  const x = lab(a), y = lab(b), m = (k) => x[k] + (y[k] - x[k]) * t;
  return gamutMapOklch(oklabToOklch({ l: m('l'), a: m('a'), b: m('b') })).hex;
};
const worst = (ink, backs) => Math.min(...backs.map((b) => contrastRatio(ink, b)));
/** The nearest colour to `hex`, moving lightness only by whole steps, for which `ok` holds; both ways are tried, the shorter wins, darker on a tie. */
function nearest(hex, ok) {
  if (ok(hex)) return { hex, moved: 0, ok: true };
  const l0 = lch(hex).l;
  for (let i = 1; i <= 200; i += 1) for (const s of [-1, 1]) {
    const l = l0 + s * i * L_STEP;
    if (l < 0 || l > 1) continue;
    const c = withL(hex, l);
    if (ok(c)) return { hex: c, moved: s * i * L_STEP, ok: true };
  }
  return { hex, moved: 0, ok: false };
}
/** An ink moved as little as possible to clear `target` on every backdrop; failing that, the lightness with the best worst case. */
function solveInk(hex, backs, target) {
  const n = nearest(hex, (c) => worst(c, backs) >= target);
  if (n.ok) return { hex: n.hex, moved: n.moved, worst: worst(n.hex, backs), ok: true };
  let best = hex;
  for (let l = 0; l <= 1.0001; l += L_STEP) { const c = withL(hex, Math.min(1, l)); if (worst(c, backs) > worst(best, backs)) best = c; }
  return { hex: best, moved: lch(best).l - lch(hex).l, worst: worst(best, backs), ok: false };
}
/** `hex` moved in lightness along `dir` until it stands FLOOR from every colour in `from`; null when it leaves the range. */
function push(hex, dir, from) {
  const l0 = lch(hex).l;
  for (let i = 0; i <= 200; i += 1) {
    const l = l0 + dir * i * L_STEP;
    if (l < 0 || l > 1) return null;
    const c = i === 0 ? hex : deepen(hex, l);
    if (from.every((f) => dist(c, f) >= FLOOR)) return c;
  }
  return null;
}

// ---- C4 to C10: a theme's eight colours (opaque hex) to the whole system. `t`: { paper, paper2, fg, muted, accent, accent2, onAccent, danger, success, elevated? }
export function solveTheme(t) {
  const s = solve(t, 1);
  if (s.ink.read.worst >= 4.5) return s;
  const other = solve(t, -1);                              // mid-tone themes: a float on the card's side runs into the ink, so it is laid on the ground's other side
  return other.ink.read.worst > s.ink.read.worst ? other : s;
}
function solve(t, side) {
  let ground = t.paper;
  const gap = lch(t.paper2 ?? t.paper).l - lch(ground).l;
  const dir = Math.abs(gap) >= L_STEP ? Math.sign(gap) : (lch(ground).l < 0.5 ? 1 : -1);
  let card = push(t.paper2 ?? t.paper, dir, [ground]);
  // A card already at white or black cannot go further, and turning it round would invert the theme: the ground gives way instead.
  if (!card) { card = t.paper2 ?? t.paper; ground = push(ground, -dir, [card]); }
  const float = side < 0 ? push(ground, -dir, [ground, card]) ?? push(card, dir, [ground, card]) : (t.elevated && [ground, card].every((f) => dist(t.elevated, f) >= FLOOR) ? t.elevated : null) ?? push(card, dir, [ground, card]) ?? push(ground, -dir, [ground, card]);
  // The desk is the ground that planes lie on: a tone further back, so a plane is a tone and never a ring drawn on its own colour. No words lie bare on it.
  const desk = push(ground, -dir, [ground, card, float]) ?? push(float, dir, [ground, card, float]) ?? push(float, -dir, [ground, card, float]);
  const bodies = { ground, card, float }, tones = [ground, card, float, desk];
  const pigment = { cool: t.accent, warm: t.accent2 ?? t.accent };
  // C6: the projection. Its colour is the ground's with the pigment ground into it; kappa rises until the glaze is seen on every tone it can lie on.
  const glaze = (pig) => {
    for (let i = 20; ; i += 1) {
      const kappa = Math.min(1, i / 50), hex = mix(ground, pig, kappa);
      const seen = Math.min(...tones.map((b) => dist(over(hex, b, MERGED.projection.alpha), b)));
      if (seen >= FLOOR || kappa === 1) return { hex, kappa, seen, ok: seen >= FLOOR };
    }
  };
  const under = { cool: glaze(pigment.cool), warm: glaze(pigment.warm) };
  // C8: hover and press are washes of the reading ink, strong enough to see; the inks below are solved over the pressed body, so a state never costs legibility.
  const wash = {};
  for (const [name, start, need] of [['hover', 0.06, JND], ['press', 0.12, FLOOR]]) {
    let a = start;
    while (a < 0.3 && Object.values(bodies).some((b) => dist(over(t.fg, b, a), b) < need)) a += 0.01;
    wash[name] = Math.round(a * 100) / 100;
  }
  // C7: everything text can lie on: each body, the band either way, the pressed body, and a neighbour's outer glaze.
  const backs = Object.values(bodies).flatMap((b) => {
    const l = lch(b).l;
    return [b, withL(b, Math.min(1, l + BAND)), withL(b, Math.max(0, l - BAND)), over(t.fg, b, wash.press), over(under.cool.hex, b, NEIGHBOUR), over(under.warm.hex, b, NEIGHBOUR)];
  });
  const ink = {
    read: solveInk(t.fg, backs, TARGET.read), quiet: solveInk(t.muted, backs, TARGET.quiet), press: solveInk(t.accent, backs, TARGET.press),
    danger: solveInk(t.danger ?? t.fg, backs, TARGET.danger), success: solveInk(t.success ?? t.fg, backs, TARGET.success),
  };
  // C9: the act. Its body is the accent, moved only if it does not stand 3:1 on every tone; its label is solved on it and on its pressed self.
  // The label keeps the theme's own side (light or dark) when the accent can meet it by moving a little; else it takes the other side.
  const label = t.onAccent ?? ground;
  const actBacks = (hex) => { const l = lch(hex).l; return [hex, withL(hex, Math.min(1, l + BAND)), withL(hex, Math.max(0, l - BAND)), over(ink.read.hex, hex, wash.press)]; };
  const labelled = (max) => (c) => { const i = solveInk(label, actBacks(c), TARGET.onAct); return worst(c, tones) >= TARGET.mark && i.ok && Math.abs(i.moved) <= max; };
  let act = nearest(t.accent, labelled(0.1));
  if (!act.ok || Math.abs(act.moved) > 0.1) act = nearest(t.accent, labelled(1));
  ink.onAct = solveInk(label, actBacks(act.hex), TARGET.onAct);
  // C10: focus is an underpainting that takes the projection's place: the act's pigment at 3:1 on every tone; around the act itself, the reading ink.
  const focus = { hex: act.hex, worst: worst(act.hex, tones) };
  // C7: the scumble inside a body, a pigment laid thin enough that all four of its coats together stay within the band.
  const scumble = {};
  for (const [role, b] of Object.entries({ ...bodies, act: act.hex })) {
    scumble[role] = {};
    for (const [name, pig] of Object.entries(pigment)) scumble[role][name] = scumbleOf(b, role === 'act' ? ground : pig);
  }
  return { bodies: { ...bodies, desk, act: act.hex }, act, under, wash, ink, focus, scumble };
}
/** { hex, alpha }: the greatest hundredth of opacity at which four overlapped coats stay within BAND of the body. */
function scumbleOf(body, pig) {
  const hex = mix(body, pig, 0.5);
  let alpha = 0;
  for (let a = 0.01; a <= 0.12; a += 0.01) { let c = body; for (let i = 0; i < 4; i += 1) c = over(hex, c, a); if (dist(c, body) > BAND) break; alpha = Math.round(a * 100) / 100; }
  return { hex, alpha };
}

/**
 * C9b: a source field. `body` is what its identity and content chose (the repo's fieldPaint); it is moved in lightness only if it does not stand FLOOR from its
 * parent, and its inks are the theme's, solved again on it. `parent` is the body it lies on.
 */
export function solveSource(t, body, parent, scumbled = []) {
  const n = nearest(body, (c) => dist(c, parent) >= FLOOR);
  const l = lch(n.hex).l;
  const backs = [n.hex, withL(n.hex, Math.min(1, l + BAND)), withL(n.hex, Math.max(0, l - BAND)), over(t.fg, n.hex, 0.12), ...(n.moved ? [] : scumbled)];
  return { body: n.hex, moved: n.moved, ink: { read: solveInk(t.fg, backs, TARGET.read), quiet: solveInk(t.muted, backs, TARGET.quiet), press: solveInk(t.accent, backs, TARGET.press) } };
}

/** C5: the body of `role` lying on a surface whose body is `parent` ('ground' | 'desk' | 'plane' | 'card' | 'well' | 'float'). */
export function bodyOf(s, role, parent = 'ground') {
  if (role === 'well') return parent === 'ground' || parent === 'plane' ? s.bodies.card : s.bodies.ground;
  return role === 'plane' ? s.bodies.ground : s.bodies[role];
}

// ---- C1, C2: address and seed
/** The canonical text: NFC, white space runs to one space, trimmed. */
export const canonical = (text) => String(text).normalize('NFC').replace(/\s+/gu, ' ').trim();
/** C2: first 32 bits of SHA-256 of the canonical content. Never of a role, theme, state, size, tier, index or testId. */
export const seedOf = (content) => digestWord(sha256Bytes(canonical(content)), 0);
/** C3: the size a contour is drawn at, in points. */
export const bucket = (n) => Math.max(8, Math.ceil(n / 4) * 4);

// ---- C11: the coats of each tier. T1 merges T2's coats and keeps the contour of the innermost of each group; T0 is T1 made opaque.
const PROJECTION = [[1, 0.95, 1.9, 0.08], [2, 0.72, 1.7, 0.1], [3, 0.52, 1.5, 0.13], [4, 0.38, 1.4, 0.16]];
const RIM = [[5, 0.28, 1.7, 0.16], [6, 0.19, 1.5, 0.26], [7, 0.11, 1.3, 0.38], [8, 0.05, 1.15, 0.55]];
const merge = (list) => {
  const sum = list.reduce((s, c) => s + c[3], 0);
  const last = list[list.length - 1];
  return { coat: last[0], far: list.reduce((s, c) => s + c[1] * c[3], 0) / sum, loose: last[2], alpha: 1 - list.reduce((p, c) => p * (1 - c[3]), 1) };
};
const MERGED = { far: merge(PROJECTION.slice(0, 2)), near: merge(PROJECTION.slice(2)), projection: merge(PROJECTION), rim: merge(RIM) };
export const mergedCoats = MERGED;
/** Below this short side, in points, a brush's coats lie closer than its own raggedness, so T2 and T3 lay T1's. */
export const SMALL = 60;
/** How far each role's projection carries, as a multiple of the brush's reach. A well has none: it is a place left bare. */
export const CARRY = { well: 0, card: 1, act: 1, plane: 1.5, float: 1.5 };

/** The coats of one field, bottom first: { role: 'under' | 'focus' | 'body' | 'scumble', opacity, points } (a scumble's opacity is the theme's, solveTheme().scumble). `tier` 0 to 3 (3 has T2's coats; the medium is added by the renderer). */
export function fieldCoats(content, width, height, { role = 'card', tier = 2, focus = false } = {}) {
  const w = bucket(width), h = bucket(height), seed = seedOf(content);
  const { amp, reach } = fieldBrush(w, h), carry = CARRY[role], step = Math.min(9, Math.max(3.5, (w + h) / 200));
  const lay = (coat, grow, o) => rothkoContour(seed, [-grow, -grow, w + grow, h + grow], { coat, amp, step, ...o });
  const out = [];
  const add = (kind, opacity, points) => out.push({ role: kind, opacity, points });
  const fine = tier >= 2 && Math.min(w, h) >= SMALL;
  if (carry > 0 && !focus) {
    // At T0 a card, a well and an act are told by tone alone; a plane and a float, which can lie over their own colour, keep one opaque coat of the glaze.
    const thin = tier > 0 ? [MERGED.far, MERGED.near] : role === 'plane' || role === 'float' ? [{ ...MERGED.near, alpha: 1 }] : [];
    for (const [coat, far, loose, alpha] of fine ? PROJECTION : thin.map((m) => [m.coat, m.far, m.loose, m.alpha])) {
      add('under', alpha, lay(coat, reach * far * carry, { loose, step: step * 1.6 }));
    }
  }
  if (focus) {
    if (tier > 0) add('focus', 0.35, lay(15, 3 * amp + 2 + reach * 0.4, { loose: 1.7 }));
    add('focus', 1, lay(10, 3 * amp + 2, { loose: 1.3, keep: true }));
  }
  if (tier > 0) for (const [coat, far, loose, alpha] of fine ? RIM : [[MERGED.rim.coat, MERGED.rim.far, MERGED.rim.loose, MERGED.rim.alpha]]) add('body', alpha, lay(coat, reach * far, { loose }));
  add('body', 1, lay(9, 0, { keep: true }));
  if (fine) for (const [i, band] of scumbleBands(seed, w, h).entries()) add('scumble', 1, rothkoContour(seed, band, { coat: 11 + i, amp, loose: 1.5, step: step * 1.6 }));
  return { seed, w, h, amp, reach, bleed: Math.ceil(reach * 0.95 * Math.max(1, carry) + amp * 4.4), coats: out };
}
/** Two bands of two coats, placed by the seed (the canonical design's scumble, its placement stream kept). */
function scumbleBands(seed, w, h) {
  const rng = createPrng((seed ^ Math.imul(5 * 8 + 1, 0x9e3779b1)) >>> 0), out = [];
  for (let i = 0; i < 2; i += 1) {
    const top = h * (i === 0 ? 0.06 + rng() * 0.2 : 0.5 + rng() * 0.2), tall = h * (0.16 + rng() * 0.2), l = w * (0.03 + rng() * 0.12), r = w * (0.03 + rng() * 0.12);
    for (const inset of [0, Math.min(4, tall * 0.2)]) out.push([l + inset, top + inset, w - r - inset, top + tall - inset]);
  }
  return out;
}
export const warmOf = (seed) => (seed & 1) === 1;
/** The under colour a field is glazed with. At T0 it is opaque: the colour the glaze would have made on its parent. */
export function underOf(s, seed, parentHex, tier) {
  const g = s.under[warmOf(seed) ? 'warm' : 'cool'].hex;
  return tier === 0 ? over(g, parentHex, MERGED.projection.alpha) : g;
}
export const pathOf = contourPath;

/**
 * T0 for a page drawn on a server, where no size is known: the body's contour as a CSS clip-path for a layer that reaches `out` points past the box on every side
 * and is filled with the body colour. Each side is laid in points from its first corner and cut off by min() or max() at the next, so the hand keeps its size
 * whatever the box turns out to be. `likely` is a guess of the size; it only picks the brush. The browser may replace it once it has measured.
 */
export function serverClip(content, likely = [340, 260], longest = [760, 1200], out = 16) {
  const { amp } = fieldBrush(bucket(likely[0]), bucket(likely[1])), [w, h] = longest;
  const pts = rothkoContour(seedOf(content), [0, 0, w, h], { coat: 9, amp, step: 8, keep: true });
  const n = (v) => +v.toFixed(1), far = (v) => `calc(100% - ${n(v)}px)`, lo = out + 6;
  const css = pts.map(([x, y]) => {
    const near = [[-y, 0], [x - w, 1], [y - h, 2], [-x, 3]].sort((a, b) => b[0] - a[0])[0][1];
    if (near === 0) return `min(${n(out + x)}px,${far(lo)}) ${n(out + y)}px`;
    if (near === 1) return `${far(out - (x - w))} min(${n(out + y)}px,${far(lo)})`;
    if (near === 2) return `max(${far(out + (w - x))},${lo}px) ${far(out - (y - h))}`;
    return `${n(out + x)}px max(${far(out + (h - y))},${lo}px)`;
  });
  return { out, clipPath: `polygon(${css.join(',')})` };
}

// ---- C12: the tier and the motion a page may use
export function tierOf({ svg = true, alpha = true, forcedColors = false, update = 'fast', greys = 256, reducedTransparency = false, saveData = false, gpu = false } = {}) {
  if (!svg || !alpha || forcedColors || update !== 'fast' || greys <= 16 || reducedTransparency) return 0;
  return saveData ? 1 : gpu ? 3 : 2;
}
export const motionOf = (tier, { reducedMotion = false } = {}) => (tier === 0 || reducedMotion ? 0 : tier === 3 ? 2 : 1);
/** T0 on a greyscale panel: one palette for every theme, every tone two of sixteen greys from the next. */
export const INK_PANEL = { ground: '#ffffff', card: '#dddddd', float: '#bbbbbb', desk: '#999999', act: '#000000', under: '#555555', focus: '#000000', focusOnAct: '#777777', read: '#000000', quiet: '#333333', press: '#000000', onAct: '#ffffff' };
