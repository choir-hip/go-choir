// The reference solver of the Rothko design system (docs/design/rothko-design-system-2026-12-24.md; the C and T numbers are its).
// Pure, no DOM. Where the document's words could be read two ways, this is what they mean. The contour is the repo's own generator.
import { createPrng, sha256Bytes, digestWord } from '../../frontend/src/lib/surface/digest.js';
import { rothkoContour, contourPath, fieldBrush } from '../../frontend/src/lib/surface/geometry.js';
import { contrastRatio, fieldIdentity, gamutMapOklch, hexToRgb01, linearRgbToOklab, oklabToOklch, rgb01ToHex, selectIdentityGamut, srgbToLinearRgb } from '../../frontend/src/lib/surface/color.js';

export const ROLES = ['ground', 'plane', 'card', 'well', 'float', 'act'];
export const JND = 0.02;                                   // one just noticeable difference in OKLab (CSS Color 4, section 14.2)
export const FLOOR = 2 * JND;                              // C4: two tones that must read as two
export const BAND = 0.03;                                  // C6: how far paint inside a body may stray from it
export const GATE = { read: 4.5, quiet: 4.5, press: 4.5, danger: 4.5, success: 4.5, onAct: 4.5, mark: 3 };
export const AIM = { read: 7, darkSmall: 5.5 };            // C7: what the solver tries for before it settles for the gate
export const VEIL_BG_CAP = 1.12;                           // C13: max background contrast through the middle of a veil (~5.7% Michelson)
export const VEIL_EDGE_SHOW = 0.10;                        // C13: at least 10% of what lies behind shows at the box edge, else opaque
const L_STEP = 0.005;
const NEIGHBOUR = 0.17;                                    // a neighbour's two outer projection coats, lying over this body's margin

// ---- colour
export const lab = (hex) => linearRgbToOklab(srgbToLinearRgb(hexToRgb01(hex)));
export const lch = (hex) => oklabToOklch(lab(hex));
export const dist = (a, b) => { const x = lab(a), y = lab(b); return Math.hypot(x.l - y.l, x.a - y.a, x.b - y.b); };
const clamp01 = (v) => Math.min(1, Math.max(0, v));
const withL = (hex, l) => gamutMapOklch({ ...lch(hex), l: clamp01(l) }).hex;
const isDark = (hex) => lch(hex).l < 0.5;
/** A tone moved in lightness keeps its warmth: a coloured one gains 0.15 of chroma for each 1 of lightness, a grey one (chroma under 0.01) stays grey. */
const deepen = (hex, l) => { const o = lch(hex); return gamutMapOklch({ l, c: o.c < 0.01 ? o.c : o.c + 0.15 * Math.abs(l - o.l), h: o.h }).hex; };
/** `top` at `alpha` over `under`, in sRGB as every host composites it. */
export const over = (top, under, alpha) => {
  const a = hexToRgb01(top), b = hexToRgb01(under), m = (k) => a[k] * alpha + b[k] * (1 - alpha);
  return rgb01ToHex({ r: m('r'), g: m('g'), b: m('b') });
};
/** C5: a pigment ground into a paper, in cylindrical OKLCH: lightness and chroma move by `t`, the hue is the pigment's (a grey pigment takes the paper's). */
export const grind = (paper, pigment, t) => {
  const x = lch(paper), y = lch(pigment);
  return gamutMapOklch({ l: x.l + (y.l - x.l) * t, c: x.c + (y.c - x.c) * t, h: y.c < 0.01 ? x.h : y.h }).hex;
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
/** An ink moved as little as possible to clear `aim` on every backdrop; where no lightness does, the one with the best worst case. `ok` is the gate. */
function solveInk(hex, backs, aim, gate = aim) {
  const n = nearest(hex, (c) => worst(c, backs) >= aim);
  let best = n.hex;
  if (!n.ok) for (let l = 0; l <= 1.0001; l += L_STEP) { const c = withL(hex, l); if (worst(c, backs) > worst(best, backs)) best = c; }
  const w = worst(best, backs);
  return { hex: best, moved: n.ok ? n.moved : lch(best).l - lch(hex).l, worst: w, ok: w >= gate };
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
/** Everything words can lie on where a body is `b`: itself, the band either way, itself pressed, and under a neighbour's outer glaze. */
const backsOf = (b, fg, press, glazes) => [b, withL(b, lch(b).l + BAND), withL(b, lch(b).l - BAND), over(fg, b, press), ...glazes.map((g) => over(g, b, NEIGHBOUR))];

// ---- C4 to C9: a theme's colours (opaque hex) to the whole system.
// `t`: { paper, paper2, fg, muted, accent, accent2, onAccent, danger, success, and two optional hints: elevated, glow }
export function solveTheme(t) {
  const s = solve(t, 1);
  if (s.ink.read.ok) return s;
  const other = solve(t, -1);                              // mid-tone themes: a float on the card's side runs into the ink, so it is laid on the ground's other side
  return other.ink.read.worst > s.ink.read.worst ? other : s;
}
function solve(t, side) {
  const paper2 = t.paper2 ?? t.paper;
  let ground = t.paper;
  const gap = lch(paper2).l - lch(ground).l;
  const dir = Math.abs(gap) >= JND ? Math.sign(gap) : isDark(ground) ? 1 : -1;
  let card = push(paper2, dir, [ground]);
  // A card already at white or black cannot go further, and turning it round would invert the theme: the ground gives way instead.
  if (!card) { card = paper2; ground = push(ground, -dir, [card]); }
  const clear = [ground, card];
  const hinted = t.elevated && clear.every((f) => dist(t.elevated, f) >= FLOOR) ? t.elevated : null;
  const float = side < 0 ? push(ground, -dir, clear) ?? push(card, dir, clear) : hinted ?? push(card, dir, clear) ?? push(ground, -dir, clear);
  const recess = push(ground, -dir, [...clear, float]) ?? push(float, dir, [...clear, float]) ?? push(float, -dir, [...clear, float]);
  const tones = { ground, card, float, recess }, all = Object.values(tones), bodies = [ground, card, float];
  const pigment = { cool: t.accent, warm: t.glow ?? t.accent2 ?? t.accent };
  // C5: the projection's colour. Its share of pigment rises until the glaze is seen on every tone it can lie on.
  const glaze = (pig) => {
    for (let i = 20; ; i += 1) {
      const share = i / 50, hex = grind(ground, pig, share), seen = Math.min(...all.map((b) => dist(over(hex, b, MERGED.projection.alpha), b)));
      if (seen >= FLOOR || share >= 1) return { hex, share, seen, ok: seen >= FLOOR };
    }
  };
  const under = { cool: glaze(pigment.cool), warm: glaze(pigment.warm) };
  // C8: hover and press are washes of reading ink, just strong enough to see. The inks below are solved over the pressed body.
  const glazes = [under.cool.hex, under.warm.hex], painted = (read, press) => bodies.flatMap((b) => backsOf(b, read, press, glazes));
  let washInk = t.fg, wash = {}, ink;
  for (let pass = 0; pass < 4; pass += 1) {
    wash = {};
    for (const [name, start, need] of [['hover', 0.06, JND], ['press', 0.12, FLOOR]]) {
      let a = start;
      while (a < 0.3 && bodies.some((b) => dist(over(washInk, b, a), b) < need)) a += 0.01;
      wash[name] = Math.round(a * 100) / 100;
    }
    ink = solveInks(t, painted(washInk, wash.press), isDark(ground));
    if (ink.read.hex === washInk) break;
    washInk = ink.read.hex;
  }
  // Two reading inks can each ask for the other. Then the last one stays, and it and the small inks are measured over the wash it paints.
  const on = painted(washInk, wash.press), read = worst(washInk, on);
  ink = { ...solveInks(t, on, isDark(ground)), read: { ...ink.read, worst: read, ok: read >= GATE.read } };
  // C7: the act. Its body is the accent, moved only if it does not stand 3:1 on every tone with a label at 4.5:1. The label keeps the
  // theme's own side (light or dark) when the accent can meet it by moving 0.1 or less; else it takes the other side.
  const label = t.onAccent ?? ground, actBacks = (hex) => backsOf(hex, ink.read.hex, wash.press, []);
  const labelled = (max) => (c) => { const i = solveInk(label, actBacks(c), GATE.onAct); return worst(c, all) >= GATE.mark && i.ok && Math.abs(i.moved) <= max; };
  let act = nearest(t.accent, labelled(0.1));
  if (!act.ok || Math.abs(act.moved) > 0.1) act = nearest(t.accent, labelled(1));
  ink.onAct = solveInk(label, actBacks(act.hex), GATE.onAct);
  const fullTones = { ...tones, act: act.hex };
  const veil = { float: solveVeil(fullTones, under, wash, ink, 'float'), plane: solveVeil(fullTones, under, wash, ink, 'plane') };
  return { tones: fullTones, act: { ...act, worst: worst(act.hex, all) }, under, wash, ink, glazes, veil, theme: t };
}
/** C13: the thinnest body paint for a veil (`float`, or a `plane` over scrolling content) at which every ink keeps its 4.5:1 gate over ANY theme tone or ink behind it (rest, pressed, focused) and background pairs stay <= VEIL_BG_CAP in the middle. Falls back to opaque when less than VEIL_EDGE_SHOW shows at the edge. */
function solveVeil(tones, under, wash, ink, role) {
  const behinds = [...Object.values(tones), ...Object.values(ink).map((i) => i.hex)];
  const unders = [under.warm.hex, under.cool.hex], rest = role === 'plane' ? tones.ground : tones[role];
  const pressed = over(ink.read.hex, rest, wash.press), pAlpha = MERGED.projection.alpha, tProj = 1 - pAlpha;
  const inks = ['read', 'quiet', 'press', 'danger', 'success'];
  const evalAt = (aBody) => {
    let minInk = Infinity, worstInk = '', maxBgCR = 1;
    for (const u of unders) {
      const after = behinds.map((bg) => over(u, bg, pAlpha));
      for (const a of after) for (const b of [rest, pressed]) {
        const comp = over(b, a, aBody);
        for (const k of inks) { const c = contrastRatio(ink[k].hex, comp); if (c < minInk) { minInk = c; worstInk = k; } }
      }
      const comps = after.map((a) => over(rest, a, aBody));
      for (let i = 0; i < comps.length; i += 1) for (let j = i + 1; j < comps.length; j += 1) {
        const c = contrastRatio(comps[i], comps[j]);
        if (c > maxBgCR) maxBgCR = c;
      }
    }
    for (const b of [rest, pressed]) {
      const comp = over(b, tones.act, aBody);
      for (const k of inks) { const c = contrastRatio(ink[k].hex, comp); if (c < minInk) { minInk = c; worstInk = k; } }
    }
    return { minInk, worstInk, maxBgCR };
  };
  let best = 1;
  for (let a = 99; a >= 30; a -= 1) {
    const r = evalAt(a / 100);
    if (r.minInk >= GATE.read && r.maxBgCR <= VEIL_BG_CAP) best = a / 100;
    else break;
  }
  const r1 = evalAt(1), edge = 1 - tProj * Math.sqrt(1 - best);
  if (best >= 1 || 1 - edge < VEIL_EDGE_SHOW) return { opaque: true, aBody: 1, mid: 1, edge: 1, worst: r1.minInk, worstInk: r1.worstInk, bgCRMid: 1, bgCREdge: 1 };
  const rMid = evalAt(best), rEdge = evalAt(1 - Math.sqrt(1 - best));
  return { opaque: false, aBody: best, mid: +(1 - tProj * (1 - best)).toFixed(3), edge: +edge.toFixed(3), worst: rMid.minInk, worstInk: rMid.worstInk, bgCRMid: rMid.maxBgCR, bgCREdge: rEdge.maxBgCR };
}
function solveInks(t, backs, dark) {
  const small = dark ? AIM.darkSmall : GATE.quiet, one = (hex) => solveInk(hex, backs, small, GATE.quiet);
  return { read: solveInk(t.fg, backs, AIM.read, GATE.read), quiet: one(t.muted), press: one(t.accent), danger: one(t.danger ?? t.fg), success: one(t.success ?? t.fg) };
}
/** C10: what a solved theme still breaks, as text. Anything here refuses the theme, with these words as the reason. */
export function broken(s) {
  const out = [], names = ['ground', 'card', 'float', 'recess'];
  names.forEach((x, i) => names.slice(i + 1).forEach((y) => { if (!s.tones[y] || dist(s.tones[x], s.tones[y]) < FLOOR) out.push(`${x} and ${y} are not two tones`); }));
  for (const [k, i] of Object.entries(s.ink)) if (!i.ok) out.push(`${k} ink reaches ${i.worst.toFixed(2)}`);
  if (!s.act.ok) out.push('the act does not stand 3:1');
  for (const [p, g] of Object.entries(s.under)) if (!g.ok) out.push(`the ${p} projection shows ${g.seen.toFixed(3)}`);
  return out;
}
/** C6: the scumble in a body, in the body's own hue: 0.08 lighter or darker, toward the ground, at the greatest hundredth of opacity at which four overlapped coats stay in the band. */
export function scumbleOf(body, ground) {
  const l = lch(body).l, d = lch(ground).l - l || (l < 0.5 ? 1 : -1), hex = withL(body, l + Math.sign(d) * 0.08);
  let opacity = 0;
  for (let n = 1; n <= 12; n += 1) { const a = n / 100; let c = body; for (let i = 0; i < 4; i += 1) c = over(hex, c, a); if (dist(c, body) > BAND) break; opacity = a; }
  return { hex, opacity };
}

// ---- C1, C2: what a field is made from
/** The canonical text: NFC, white space runs to one space, trimmed. */
export const canonical = (text) => String(text).normalize('NFC').replace(/\s+/gu, ' ').trim();
const word = (text) => digestWord(sha256Bytes(text), 0);
/** The contour's seed: the content alone. Never a role, identity, theme, state, size, tier, index or test id. */
export const seedOf = (content) => word(canonical(content));
/** The pigment: the identity alone when there is one, else the content. An odd word is warm. */
export const warmOf = (content, identity) => (word(identity ? fieldIdentity(canonical(identity)) : canonical(content)) & 1) === 1;

const RING = [-80, -40, 0, 40, 80, 180];
/** C9: the tone of a card that speaks for someone else, from the identity alone: the theme's curated families, or six neighbours in an arc about its accent, every
 *  second one 0.03 further from the ground, so any two differ by FLOOR, and by 0.035 at least once a parent has moved one. Moved in lightness only if it does not stand FLOOR from its parent. */
export function identityTone(s, identity, parent, families) {
  const id = fieldIdentity(canonical(identity));
  let base = families && selectIdentityGamut(id, families).base;
  if (!base) {
    const slot = word(id) % 6, a = lch(s.theme.accent), card = lch(s.tones.card).l, dark = isDark(s.tones.ground), far = slot % 2 ? 0.03 : 0;
    base = {
      l: dark ? Math.min(0.33, Math.max(0.2, card + 0.04)) + far : Math.min(0.91, Math.max(0.84, card - 0.03)) - far,
      c: Math.min(dark ? 0.09 : 0.07, Math.max(0.06, a.c * 0.5)), h: (a.h + RING[slot] + 360) % 360,
    };
  }
  return nearest(gamutMapOklch(base).hex, (c) => dist(c, parent) >= FLOOR).hex;
}

/** C4: the tone of a role on its parent. `windows`: planes lie on this ground (a desk). */
export function toneOf(s, role, on = 'ground', windows = false) {
  if (!ROLES.includes(role)) throw new Error(`no such role: ${role} (one of ${ROLES.join(', ')})`);
  if (role === 'ground') return windows ? s.tones.recess : s.tones.ground;
  if (role === 'plane') return s.tones.ground;
  if (role === 'well') return on === 'card' || on === 'float' ? s.tones.ground : s.tones.card;
  return s.tones[role];
}

// ---- C3, C11: box, brush and room
export const bucket = (n) => Math.max(8, Math.ceil(n / 4) * 4);
/** The least padding between the box and its words: twice the brush's amplitude (corners wear in by at most 1.6) and 8 points of clear paint, to a multiple of 4. */
export const padOf = (w, h) => Math.ceil((2 * fieldBrush(bucket(w), bucket(h)).amp + 8) / 4) * 4;
/** The least gap between two bodies: each can stand 2.9 amplitudes outside its box. */
export const gapOf = (w, h) => 2 * Math.ceil(2.9 * fieldBrush(bucket(w), bucket(h)).amp);

// ---- T2 to T0: the coats. [coat number, reach, looseness, opacity], the generator's own.
const PROJECTION = [[1, 0.95, 1.9, 0.08], [2, 0.72, 1.7, 0.1], [3, 0.52, 1.5, 0.13], [4, 0.38, 1.4, 0.16]];
const RIM = [[5, 0.28, 1.7, 0.16], [6, 0.19, 1.5, 0.26], [7, 0.11, 1.3, 0.38], [8, 0.05, 1.15, 0.55]];
/** Coats that lay together become one, at their mean reach and joint opacity, with the contour of the innermost. */
const merge = (list) => {
  const sum = list.reduce((s, c) => s + c[3], 0), last = list[list.length - 1];
  const coat = [last[0], list.reduce((s, c) => s + c[1] * c[3], 0) / sum, last[2], 1 - list.reduce((p, c) => p * (1 - c[3]), 1)];
  return Object.assign(coat, { alpha: coat[3] });
};
const MERGED = { far: merge(PROJECTION.slice(0, 2)), near: merge(PROJECTION.slice(2)), projection: merge(PROJECTION), rim: merge(RIM) };
/** Under this short side, in points, coats lie closer together than the brush is ragged, so T2 lays T1's. */
export const SMALL = 60;

/** The coats of one field, bottom first: { kind: 'under' | 'gap' | 'focus' | 'body' | 'veil' | 'scumble', opacity, points }, in the box's own points. */
export function fieldCoats(content, width, height, { role = 'card', on = 'ground', tier = 2, focus = false, veil = null } = {}) {
  const w = bucket(width), h = bucket(height), seed = seedOf(content), { amp, reach } = fieldBrush(w, h), step = Math.min(9, Math.max(3.5, (w + h) / 200));
  const lay = (coat, grow, o) => rothkoContour(seed, [-grow, -grow, w + grow, h + grow], { coat, amp, step, ...o });
  const coats = [], add = (kind, opacity, points) => coats.push({ kind, opacity, points });
  const out = () => ({ seed, w, h, amp, reach, bleed: Math.ceil(reach + amp * 4.4), coats });
  if (role === 'ground') return out();
  const full = tier === 2 && Math.min(w, h) >= SMALL, thin = !!(veil && !veil.opaque && tier > 0);
  if (focus) {
    if (tier > 0) add('focus', 0.35, lay(15, 3 * amp + 2 + reach * 0.4, { loose: 1.7 }));
    add('focus', 1, lay(10, 3 * amp + 2, { loose: 1.3, keep: true }));
  } else if (role !== 'well' && tier > 0) {
    for (const [coat, far, loose, alpha] of full ? PROJECTION : [MERGED.far, MERGED.near]) add('under', alpha, lay(coat, reach * far, { loose, step: step * 1.6 }));
  } else if (tier === 0 && (role === 'plane' || (role === 'float' && on === 'float'))) {
    add('gap', 1, lay(MERGED.near[0], reach * MERGED.near[1], { loose: MERGED.near[2], step: step * 1.6 }));
  }
  if (thin) {
    const tauMid = -Math.log(1 - veil.aBody), tauEdge = 0.5 * tauMid, rimScale = (tauEdge * (2 / 3)) / -Math.log(1 - MERGED.rim.alpha);
    const aOuter = 1 - Math.exp(-tauEdge / 3), mInner = Math.max(0, Math.min(padOf(w, h) - 2 * amp, (Math.min(w, h) - 8) / 2));
    for (const [coat, far, loose, alpha] of full ? RIM : [MERGED.rim]) add('body', 1 - (1 - alpha) ** rimScale, lay(coat, reach * far, { loose }));
    add('body', aOuter, lay(9, 0, { keep: true }));
    if (full) {
      const aStep = 1 - Math.exp(-tauMid / 4);
      add('veil', aStep, lay(11, -mInner / 2, { keep: true }));
      add('veil', aStep, lay(12, -mInner, { keep: true }));
    } else add('veil', 1 - Math.exp(-tauMid / 2), lay(12, -mInner, { keep: true }));
    return out();
  }
  if (tier > 0) for (const [coat, far, loose, alpha] of full ? RIM : [MERGED.rim]) add('body', alpha, lay(coat, reach * far, { loose }));
  add('body', 1, lay(9, 0, { keep: true }));
  if (full) scumbleBands(seed, w, h).forEach((band, i) => add('scumble', 1, rothkoContour(seed, band, { coat: 10 + i, amp, loose: 1.5, step: step * 1.6 })));
  return out();
}
/** Two bands of two coats, where the generator puts them. */
function scumbleBands(seed, w, h) {
  const rng = createPrng((seed ^ Math.imul(5 * 8 + 1, 0x9e3779b1)) >>> 0), out = [];
  for (let i = 0; i < 2; i += 1) {
    const top = h * (i === 0 ? 0.06 + rng() * 0.2 : 0.5 + rng() * 0.2), tall = h * (0.16 + rng() * 0.2), l = w * (0.03 + rng() * 0.12), r = w * (0.03 + rng() * 0.12);
    for (const inset of [0, Math.min(4, tall * 0.2)]) out.push([l + inset, top + inset, w - r - inset, top + tall - inset]);
  }
  return out;
}
export const pathOf = contourPath;

/** P2: the whole function. Everything a renderer needs for one field; equal arguments, equal drawing. `over`: content scrolls behind this plane (such as the bar). */
export function surface(s, { role, on = 'ground', content = '', identity, width = 0, height = 0, state = 'rest', tier = 2, windows = false, over: scrolls = false, families, parent }) {
  if (identity && role !== 'card') throw new Error('only a card has an identity');
  if (scrolls && role !== 'plane' && role !== 'float') throw new Error('only a float or plane can lie over scrolling content');
  const rest = !identity ? toneOf(s, role, on, windows) : s.theme ? identityTone(s, identity, parent ?? toneOf(s, on, 'ground', windows), families) : toneOf(s, 'well', on);
  const wantsVeil = tier > 0 && state !== 'disabled' && (role === 'float' || (role === 'plane' && scrolls));
  const veil = wantsVeil && s.veil?.[role] && !s.veil[role].opaque ? s.veil[role] : null;
  const g = fieldCoats(content, width, height, { role, on, tier, focus: state === 'focus', veil });
  const ink = identity && s.theme ? solveInks(s.theme, backsOf(rest, s.ink.read.hex, s.wash.press, s.glazes), isDark(rest)) : s.ink;
  const body = s.wash[state] ? over(s.ink.read.hex, rest, s.wash[state]) : rest;
  const under = role === 'ground' || role === 'well' || state === 'disabled' ? null : s.under[warmOf(content, identity) ? 'warm' : 'cool'].hex;
  const scumble = scumbleOf(rest, s.tones.ground), fill = { under, gap: s.tones.recess, focus: role === 'act' ? s.focusOnAct ?? ink.read.hex : s.tones.act, body, veil: body, scumble: scumble.hex };
  const coats = g.coats.filter((c) => (c.kind !== 'under' || under) && (c.kind !== 'scumble' || scumble.opacity > 0))
    .map((c) => ({ ...c, fill: fill[c.kind], opacity: c.kind === 'scumble' ? scumble.opacity : c.opacity }));
  return { ...g, body, under: tier === 0 ? null : under, ink, coats, veil: veil ? { mid: veil.mid, edge: veil.edge, worst: veil.worst } : null, pad: padOf(width, height), gap: gapOf(width, height) };
}

/**
 * T0 for a page drawn on a server, where no size is known: the body's contour as a CSS clip-path for a layer that reaches `out` points past the box on every
 * side. Each side is laid from its first corner and cut off by min() or max() at the next, so the hand keeps its size whatever the box turns out to be.
 * `likely` is a guess of the size; it only picks the brush.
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

// ---- C12: the tier a page uses, chosen once from what the host says of itself, and how long a change of state may take
export function tierOf({ paths = true, alpha = true, forcedColors = false, update = 'fast', greys = 256, reducedTransparency = false, late = false } = {}) {
  if (!paths || !alpha || forcedColors || update !== 'fast' || greys <= 16 || reducedTransparency) return 0;
  return late ? 1 : 2;
}
export const fadeOf = (tier, { reducedMotion = false } = {}) => (tier === 0 || reducedMotion ? 0 : 120);
/** T0 on a panel of 16 greys: one palette for every theme, each tone two greys from the next. Used in place of solveTheme's colours. */
const grey = (hex) => ({ hex, ok: true, moved: 0 });
export const PANEL = {
  tones: { ground: '#ffffff', card: '#dddddd', float: '#bbbbbb', recess: '#999999', act: '#000000' }, under: { cool: grey('#555555'), warm: grey('#555555') }, wash: {}, glazes: [], focusOnAct: '#777777',
  ink: { read: grey('#000000'), quiet: grey('#333333'), press: grey('#000000'), danger: grey('#000000'), success: grey('#000000'), onAct: grey('#ffffff') },
};
