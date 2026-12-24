// The rules the solver enforces. Run from the repo root: node --test skills/rothko-surfaces/solver.test.mjs
//
// Failure list, written before the tests:
//  F1  two texts a reader sees as one get two edges, or a role, identity, theme, state, size step or tier changes the edge.
//  F2  content and identity are mixed into one number by XOR again: equal strings cancel, swapped strings collide.
//  F3  the skill's coats drift from the ones the product draws.
//  F4  two tones of one theme cannot be told apart; a sub-threshold paper2 decides which way a theme steps (liquid-metal).
//  F5  an ink fails its gate on the band, the pressed body or under a neighbour's glaze; an unreadable theme is accepted, or refused without a reason.
//  F6  a projection turns to grey mud, or cannot be seen.
//  F7  a scumble shows a second hue or leaves the band.
//  F8  hover or press cannot be seen; a state moves the edge; focus is a stroke, is thin, or goes missing.
//  F9  words stand on a worn corner; two bodies touch.
//  F10 a lower tier moves the body, its tone or an ink; T0 draws a frame round a window on a desk, or loses which window is on top.
//  F11 two sources in one theme look the same, or their words cannot be read.
//  F12 the document prints values the solver no longer gives.
//  F13 a veil adds a hue, passes 13 coats, moves the body's edge, or applies to a card, well, act, ground or desktop window.
//  F14 a word on a veil stands where the page shows through, so its contrast depends on the page.
//  F15 the margin is too solid to look translucent, or lets something through as strong as a mark; T0, disabled or the grey panel is translucent; T1's edge is not T2's.
//  F16 T2 fields >= 40 pt carry mottled brushwork that keeps every ink's gate; T1, T0, tiny fields, grounds, disabled fields, lowMemory and saveData stay flat.
import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import * as S from './solver.mjs';
import { answer, bundled, measure, randomThemes } from './cli.mjs';
import { rothkoGround, fieldBrush } from '../../frontend/src/lib/surface/geometry.js';
import { contrastRatio } from '../../frontend/src/lib/surface/color.js';

const themes = (await bundled()).map((t) => ({ ...t, s: S.solveTheme(t.colors) }));
const named = (n) => themes.find((t) => t.name === n);
const SIZES = [[72, 40], [116, 44], [60, 60], [340, 160], [560, 180], [688, 700], [900, 480]];
const BODIES = ['ground', 'card', 'float'], TONES = [...BODIES, 'recess'];
const bodyPath = (o) => S.pathOf(S.fieldCoats(o.content ?? 'Grid storage', o.w ?? 320, o.h ?? 120, o).coats.filter((c) => c.kind === 'body').at(-1).points);
const inside = (poly, x, y) => { let c = false; for (let i = 0, j = poly.length - 1; i < poly.length; j = i, i += 1) { const [a, b] = poly[i], [d, e] = poly[j]; if ((b > y) !== (e > y) && x < ((d - a) * (y - b)) / (e - b) + a) c = !c; } return c; };
const hueGap = (a, b) => Math.abs(((S.lch(a).h - S.lch(b).h + 540) % 360) - 180);

test('F1 the edge is the content and nothing else', () => {
  assert.equal(S.seedOf('  Cafe\u0301 \n news'), S.seedOf('Caf\u00e9 news'));
  assert.notEqual(S.seedOf('Grid storage'), S.seedOf('Grid storage.'));
  const edge = bodyPath({});
  for (const role of ['plane', 'card', 'well', 'float', 'act']) for (const tier of [0, 1, 2]) for (const focus of [false, true]) assert.equal(bodyPath({ role, tier, focus }), edge);
  assert.equal(bodyPath({ w: 317, h: 118 }), edge);
  const a = S.surface(named('rothko/dark').s, { role: 'card', content: 'x', identity: 'a.com', width: 320, height: 120 }), b = S.surface(named('signal/light').s, { role: 'card', content: 'x', identity: 'b.com', width: 320, height: 120, state: 'press' });
  assert.equal(a.seed, b.seed);
  assert.deepEqual([1, 8, 9, 318, 320].map(S.bucket), [8, 8, 12, 320, 320]);
});
test('F2 identity alone picks the pigment, and never cancels or swaps with the content', () => {
  assert.notEqual(S.seedOf('reuters.com'), 0);
  for (const id of ['reuters.com', 'app:mail', 'b']) assert.equal(new Set(['x', 'y', id, 'z z'].map((c) => S.warmOf(c, id))).size, 1);
  assert.equal(S.warmOf('x', 'texture:doc@1'), S.warmOf('y', 'texture:doc@2'));
  assert.equal(S.warmOf('Grid storage'), true);
});
test('F3 T2 is the generator of the governing design, coat for coat', () => {
  for (const [w, h] of [[340, 160], [688, 700], [116, 64]]) {
    const g = rothkoGround('Grid storage', w, h), f = S.fieldCoats('Grid storage', w, h);
    assert.equal(f.bleed, g.bleed);
    assert.deepEqual(f.coats.map((c) => S.pathOf(c.points.map(([x, y]) => [x + g.bleed, y + g.bleed]))), g.coats.map((c) => c.d));
  }
});
test('F4 four tones, each 0.04 from the others, in every bundled theme', () => {
  for (const { name, s } of themes) TONES.forEach((a, i) => TONES.slice(i + 1).forEach((b) => assert.ok(S.dist(s.tones[a], s.tones[b]) >= S.FLOOR, `${name} ${a} ${b}`)));
});
test('F4 a paper2 less than one JND from paper does not choose the direction', () => {
  const l = (h) => S.lch(h).l, { tones } = named('liquid-metal/dark').s;
  assert.ok(l(tones.recess) < l(tones.ground) && l(tones.ground) < l(tones.card) && l(tones.card) < l(tones.float));
});
test('F4 a role has one tone on each parent, and an unknown role is refused', () => {
  const { s } = named('signal/light'), at = (...a) => S.toneOf(s, ...a);
  assert.deepEqual([at('ground'), at('ground', 'ground', true), at('plane'), at('well', 'ground'), at('well', 'plane'), at('well', 'card'), at('well', 'float')], ['ground', 'recess', 'ground', 'card', 'card', 'ground', 'ground'].map((k) => s.tones[k]));
  assert.throws(() => at('desk'), /no such role/);
  assert.throws(() => S.surface(s, { role: 'act', identity: 'a.com' }), /only a card/);
});
test('F5 every ink clears its gate on every backdrop of every bundled theme', () => {
  for (const { name, s, colors } of themes) {
    assert.deepEqual(S.broken(s), [], name);
    for (const b of BODIES.map((k) => s.tones[k])) {
      const backs = [b, S.over(colors.fg, b, s.wash.press), S.over(s.under.cool.hex, b, 0.17), S.over(s.under.warm.hex, b, 0.17)];
      for (const k of ['read', 'quiet', 'press', 'danger', 'success']) for (const x of backs) assert.ok(contrastRatio(s.ink[k].hex, x) >= (k === 'read' ? 7 : 4.5), `${name} ${k}`);
    }
    assert.ok(contrastRatio(s.ink.onAct.hex, s.tones.act) >= 4.5, name);
    for (const k of TONES) assert.ok(contrastRatio(s.tones.act, s.tones[k]) >= 3, `${name} act on ${k}`);
    if (S.lch(s.tones.ground).l < 0.5) for (const k of ['quiet', 'press', 'danger', 'success']) assert.ok(s.ink[k].worst >= 5.5, `${name} ${k} misses the dark aim`);
  }
});
test('F5 300 themes a user could install solve; one that cannot is refused with a reason', () => {
  const next = randomThemes();
  for (let i = 0; i < 300; i += 1) {
    const t = next(), s = S.solveTheme(t);
    assert.deepEqual(S.broken(s), [], JSON.stringify(t));
    // Inks must hold over the actual pressed body painted with solved reading ink (not only raw fg).
    for (const role of BODIES) {
      const pressed = S.over(s.ink.read.hex, s.tones[role], s.wash.press);
      for (const k of ['read', 'quiet', 'press', 'danger', 'success']) assert.ok(contrastRatio(s.ink[k].hex, pressed) >= 4.5, `random#${i} ${role} ${k}`);
    }
    const idPress = S.surface(s, { role: 'card', on: 'card', identity: 'reuters.com', content: 'q', width: 200, height: 80, state: 'press' });
    for (const k of ['read', 'quiet', 'press', 'danger', 'success']) assert.ok(contrastRatio(idPress.ink[k].hex, idPress.body) >= 4.5, `random#${i} id press ${k}`);
  }
  // Two reading inks that each ask for the other (one theme in 4,000): the small inks must be solved over the wash that is painted.
  const swap = S.solveTheme({ paper: '#f1a6be', paper2: '#84c591', fg: '#004140', muted: '#003762', accent: '#3e2f3a', accent2: '#4e000c', onAccent: '#fffaf9', danger: '#65756e', success: '#010400' });
  for (const role of BODIES) for (const k of ['read', 'quiet', 'press', 'danger', 'success']) assert.ok(contrastRatio(swap.ink[k].hex, S.over(swap.ink.read.hex, swap.tones[role], swap.wash.press)) >= 4.5, `swap ${role} ${k}`);
  const g = '#777777', why = S.broken(S.solveTheme({ paper: g, paper2: g, fg: g, muted: g, accent: g, onAccent: g }));
  assert.ok(why.length > 0 && why.every((x) => x.length > 8), String(why));
});
test('F6 a projection keeps its pigment\'s hue and is seen on every tone', () => {
  for (const { name, s, colors } of themes) for (const [k, pig] of [['cool', colors.accent], ['warm', colors.glow ?? colors.accent2]]) {
    assert.ok(s.under[k].seen >= S.FLOOR, `${name} ${k}`);
    if (S.lch(pig).c >= 0.03) assert.ok(hueGap(s.under[k].hex, pig) <= 3, `${name} ${k} hue`);
  }
  assert.equal(named('rothko/dark').s.under.cool.hex, '#005854');
});
test('F7 a scumble stays in the band and in the body\'s own hue', () => {
  for (const { name, s } of themes) for (const k of [...BODIES, 'act']) {
    const b = s.tones[k], { hex, opacity } = S.scumbleOf(b, s.tones.ground);
    let c = b; for (let i = 0; i < 4; i += 1) c = S.over(hex, c, opacity);
    assert.ok(opacity > 0 && S.dist(c, b) <= S.BAND, `${name} ${k}`);
    if (S.lch(b).c > 0.03 && S.lch(hex).c > 0.03) assert.ok(hueGap(hex, b) <= 12, `${name} ${k} hue`);
  }
});
test('F8 a state is a wash that shows, and focus is an opaque coat under the body', () => {
  for (const { name, s, colors } of themes) for (const k of BODIES) {
    assert.ok(S.dist(S.over(colors.fg, s.tones[k], s.wash.hover), s.tones[k]) >= S.JND, `${name} hover ${k}`);
    assert.ok(S.dist(S.over(colors.fg, s.tones[k], s.wash.press), s.tones[k]) >= S.FLOOR, `${name} press ${k}`);
  }
  for (const { s } of themes) for (const tier of [0, 1, 2]) for (const role of ['card', 'well', 'act']) {
    const f = S.surface(s, { role, content: 'Sign in', width: 104, height: 44, tier, state: 'focus' }), i = f.coats.findIndex((c) => c.kind === 'focus' && c.opacity === 1);
    assert.ok(i >= 0 && i < f.coats.findIndex((c) => c.kind === 'body'));
    assert.equal(f.coats[i].fill, role === 'act' ? s.ink.read.hex : s.tones.act);
    const m = 3 * f.amp + 2 - 0.01, xs = f.coats[i].points.map((p) => p[0]);
    assert.ok(-Math.min(...xs) >= m && Math.max(...xs) - f.w >= m);
    assert.ok(f.coats.every((c) => c.kind !== 'under'));
  }
});
test('F9 words at the padding stand on the body, and bodies at the gap do not touch', () => {
  assert.deepEqual([[72, 40], [340, 160], [560, 180], [688, 700]].map((b) => [S.padOf(...b), S.gapOf(...b)]), [[12, 10], [20, 26], [20, 28], [16, 14]]);
  for (const [w, h] of SIZES) {
    const pad = S.padOf(w, h), { amp } = fieldBrush(w, h);
    for (let i = 0; i < 60; i += 1) {
      const p = S.fieldCoats(`content ${i}`, w, h, { tier: 0 }).coats.at(-1).points;
      for (const [x, y] of [[pad, pad], [w - pad, pad], [w - pad, h - pad], [pad, h - pad]]) for (const [dx, dy] of [[0, 0], [-8, 0], [8, 0], [0, -8], [0, 8]]) assert.ok(inside(p, x + dx, y + dy), `${w}x${h} content ${i}`);
      assert.ok(Math.max(...p.flatMap(([x, y]) => [-x, -y, x - w, y - h])) <= S.gapOf(w, h) / 2);
      assert.ok(inside(p, 2 * amp, 2 * amp));
    }
  }
});
test('F10 T0 keeps body, tone and ink, and a window\'s one coat is the desk showing through', () => {
  for (const { s } of themes) for (const role of ['plane', 'card', 'well', 'float', 'act']) {
    const o = { role, content: 'Letters', width: 340, height: 260 }, [t0, t1, t2] = [0, 1, 2].map((tier) => S.surface(s, { ...o, tier }));
    assert.ok(t0.body === t2.body && t1.body === t2.body && t0.ink.read.hex === t2.ink.read.hex);
    assert.ok(t0.coats.every((c) => c.opacity === 1));
    assert.equal(t0.coats.length, role === 'plane' ? 2 : 1);
    const veiled = role === 'float';
    assert.deepEqual([t1.coats.length, t2.coats.length], role === 'well' ? [2, 9] : veiled ? [5, 11] : [4, 13]);
    if (role === 'plane') assert.equal(t0.coats[0].fill, S.toneOf(s, 'ground', 'ground', true));
  }
  const menu = (on) => S.surface(named('signal/light').s, { role: 'float', on, content: 'Copy', width: 160, height: 120, tier: 0 }).coats.length;
  assert.deepEqual([menu('plane'), menu('float')], [1, 2]);
});
test('F10 the tier follows what the host says, not what it is', () => {
  assert.deepEqual([{}, { late: true }, { forcedColors: true }, { update: 'slow' }, { greys: 16 }, { reducedTransparency: true }, { paths: false }].map(S.tierOf), [2, 1, 0, 0, 0, 0, 0]);
  assert.deepEqual([S.fadeOf(2), S.fadeOf(2, { reducedMotion: true }), S.fadeOf(0)], [120, 0, 0]);
  const p = S.PANEL.tones, levels = TONES.map((k) => parseInt(p[k].slice(1, 3), 16) / 17).sort((a, b) => a - b);
  levels.slice(1).forEach((v, i) => assert.ok(v - levels[i] >= 2));
  assert.match(S.serverClip('Letters').clipPath, /^polygon\(min\(/);
});
test('F11 six neighbours can be told apart and read, on every parent', () => {
  const ids = [];
  for (let i = 0; ids.filter(Boolean).length < 6; i += 1) ids[S.seedOf(`h${i}`) % 6] ??= `h${i}`;
  for (const { name, s, families } of themes) for (const [on, windows] of [['ground', false], ['ground', true], ['plane', false], ['card', false], ['float', false]]) {
    const f = ids.map((identity) => S.surface(s, { role: 'card', on, windows, content: 'q', identity, width: 300, height: 100, families }));
    for (const x of f) { assert.ok(S.dist(x.body, S.toneOf(s, on, 'ground', windows)) >= S.FLOOR, `${name} on ${on}${windows ? ' (desk)' : ''}`); for (const k of ['read', 'quiet', 'press', 'danger', 'success']) assert.ok(x.ink[k].worst >= 4.5, `${name} ${k}`); }
    f.forEach((a, i) => f.slice(i + 1).forEach((b) => assert.ok(S.dist(a.body, b.body) >= (families ? S.JND : 0.035), `${name} on ${on}: ${a.body} ${b.body}`)));
  }
});
test('F12 the document prints what the solver gives', () => {
  const doc = readFileSync(new URL('../../docs/design/rothko-design-system-2026-12-24.md', import.meta.url), 'utf8');
  const E = [
    ['rothko/dark', { role: 'card', content: 'Grid storage', width: 320, height: 120 }],
    ['rothko/dark', { role: 'float', on: 'plane', content: 'Grid storage', width: 320, height: 120 }],
    ['liquid-metal/dark', { role: 'well', on: 'card', content: 'Search this story', width: 160, height: 40 }],
    ['lantern/light', { role: 'act', on: 'card', content: 'Read', width: 70, height: 40 }],
    ['signal/light', { role: 'plane', content: '  Letters\n', width: 688, height: 700 }],
    ['signal/light', { role: 'plane', content: 'Letters', width: 688, height: 700, tier: 0 }],
    ['gzhel/light', { role: 'card', on: 'card', content: 'Turnout passed sixty percent by noon.', identity: 'reuters.com', width: 340, height: 120 }],
    ['rothko/dark', { role: 'plane', over: true, content: 'Prompt bar', width: 352, height: 72 }],
    ['lantern/light', { role: 'float', content: 'Simplex menu', width: 340, height: 300 }],
  ];
  for (const [n, o] of E) {
    const a = answer(named(n), o), line = `| ${a.seed} | ${a.pigment} | ${a.body} | ${a.under} | ${a.ink} | ${a.pad} | ${a.coats} | ${a.edge} |`;
    assert.ok(doc.includes(line), `${n} ${o.role}: ${line}`);
  }
  for (const t of themes) { const m = measure(t), line = `| ${t.name} | ${m.read.toFixed(2)} | ${m.small[0].toFixed(2)} ${m.small[1]} | ${m.act.toFixed(2)} | ${m.least.toFixed(3)} (${m.raw.toFixed(3)}) |`; assert.ok(doc.includes(line), line); }
  for (const { name, s } of themes) { const f = (v) => `${v.edge.toFixed(3)} (${v.shows.toFixed(2)})`, line = `| ${name} | ${f(s.veil.float)} | ${f(s.veil.plane)} |`; assert.ok(doc.includes(line), line); }
});
test('F13 a veil uses only existing hues, stays <= 13 coats, keeps the outer edge, and never applies to forbidden roles', () => {
  const { s } = named('rothko/dark');
  for (const role of ['ground', 'card', 'well', 'act']) {
    assert.throws(() => S.surface(s, { role, over: true, content: 'x', width: 200, height: 100 }), /only a float or plane/);
    assert.equal(S.surface(s, { role, content: 'x', width: 200, height: 100 }).veil, null);
  }
  // A desktop plane (without over) is opaque; a bar plane (with over) is a veil; both keep the exact same body contour.
  const win = S.surface(s, { role: 'plane', content: 'Prompt bar', width: 352, height: 72 });
  const bar = S.surface(s, { role: 'plane', over: true, content: 'Prompt bar', width: 352, height: 72 });
  assert.equal(win.veil, null);
  assert.ok(bar.veil && bar.coats.length === 11 && bar.coats.length <= 13);
  assert.equal(S.pathOf(win.coats.filter((c) => c.kind === 'body').at(-1).points), S.pathOf(bar.coats.filter((c) => c.kind === 'body').at(-1).points));
  // No second hue: every coat in a veil uses either `under` or `body` (or `focus` when focused).
  for (const c of bar.coats) assert.ok(c.fill === bar.under || c.fill === bar.body, `unexpected fill ${c.fill}`);
  const focused = S.surface(s, { role: 'float', content: 'Simplex menu', width: 340, height: 240, state: 'focus' });
  assert.equal(focused.veil, null);
  assert.ok(focused.coats.length <= 13);
  assert.equal(focused.coats.filter((c) => c.kind === 'body').at(-1).opacity, 1);
  assert.equal(S.pathOf(focused.coats.filter((c) => c.kind === 'body').at(-1).points), S.pathOf(S.surface(s, { role: 'float', content: 'Simplex menu', width: 340, height: 240 }).coats.filter((c) => c.kind === 'body').at(-1).points));
});
const behind = (s) => [...Object.values(s.tones), ...Object.values(s.ink).map((i) => i.hex)];
const seen = (coats, bg) => coats.reduce((acc, c) => S.over(c.fill, acc, c.opacity), bg);
const VEILS = [[28, 28], [92, 44], [160, 60], [320, 120], [340, 244], [352, 72], [900, 700], [1200, 32]];
test('F14 every word on a veil stands on solid paint, whatever the content; tiny fields stay opaque without crashing', () => {
  const { s } = named('rothko/dark');
  for (const [w, h] of VEILS) for (const tier of [2, 1]) for (let n = 0; n < 40; n += 1) {
    const f = S.surface(s, { role: 'float', content: `Menu ${n}`, width: w, height: h, tier }), solid = f.coats.filter((c) => c.kind === 'veil' && c.opacity === 1);
    assert.equal(solid.length, 1); assert.equal(f.coats.at(-1), solid[0]);
    for (let k = 0; k <= 12; k += 1) for (const [x, y] of [[f.pad + (w - 2 * f.pad) * k / 12, f.pad], [f.pad + (w - 2 * f.pad) * k / 12, h - f.pad], [f.pad, f.pad + (h - 2 * f.pad) * k / 12], [w - f.pad, f.pad + (h - 2 * f.pad) * k / 12]])
      assert.ok(inside(solid[0].points, x, y), `${w}x${h} T${tier} content ${n} at ${x},${y}`);
  }
  for (const [w, h] of [[8, 8], [16, 16], [20, 20], [24, 24], [300, 16], [16, 300]]) for (let n = 0; n < 20; n += 1) {
    const f = S.surface(s, { role: 'float', content: `Tiny ${n}`, width: w, height: h, tier: 2 });
    assert.equal(f.veil, null);
    assert.equal(f.coats.filter((c) => c.kind === 'body').at(-1).opacity, 1);
    for (const c of f.coats) { assert.ok(c.points.length >= 4); assert.match(S.pathOf(c.points), /^M/); }
  }
});
test('F15 the margin shows the page, never as strongly as a mark, and the same at T1 and T2', () => {
  const verify = (label, s) => {
    for (const role of ['float', 'plane']) for (const state of ['rest', 'hover', 'press']) {
      const [t2, t1] = [2, 1].map((tier) => S.surface(s, { role, over: role === 'plane', content: 'Menu', width: 320, height: 200, tier, state }).coats.filter((c) => c.kind !== 'veil'));
      const through = (coats) => coats.reduce((p, c) => p * (1 - c.opacity), 1);
      assert.ok(through(t2) >= 0.15 && Math.abs(through(t2) - through(t1)) < 1e-9, `${label} ${role} shows ${through(t2)}`);
      assert.ok(Math.abs(1 - through(t2) - s.veil[role].edge) < 0.001);
      const all = behind(s).map((x) => seen(t2, x));
      for (const a of all) for (const b of all) assert.ok(contrastRatio(a, b) < S.VEIL_CAP + 0.1, `${label} ${role} ${state} ${contrastRatio(a, b)}`);   // 0.1: each coat is rounded to 8 bits here
    }
  };
  for (const { name, s } of themes) verify(name, s);
  const next = randomThemes(20261224);
  for (let i = 0; i < 200; i += 1) { const s = S.solveTheme(next()); if (!S.broken(s).length) verify(`random#${i}`, s); }
  const { s } = named('rothko/dark');
  for (const [t, o] of [[s, { tier: 0 }], [s, { state: 'disabled' }], [s, { state: 'focus' }], [S.PANEL, { tier: 0 }]]) {
    const f = S.surface(t, { role: 'float', content: 'Menu', width: 320, height: 200, ...o });
    assert.equal(f.veil, null); assert.ok(f.coats.every((c) => c.kind !== 'veil'));
  }
});
test('F16 T2 fields from 40 pt carry brushwork that keeps every ink gate; T1, T0, small, ground, disabled, lowMemory and saveData stay flat', () => {
  const { s } = named('rothko/dark');
  const mix = (a, b, o) => S.over(a, b, o);
  for (const { name, s: st } of themes) for (const role of ['card', 'plane', 'float', 'well', 'act']) {
    const f = S.surface(st, { role, over: role === 'plane', content: 'Grid storage', width: 320, height: 120, tier: 2 });
    assert.ok(f.brush && f.brush.tiles.length >= 1 && f.brush.clip.startsWith('polygon('), `${name} ${role} missing brush`);
    const inks = role === 'act' ? [f.ink.onAct.hex] : [f.ink.read.hex, f.ink.quiet.hex, f.ink.press.hex, f.ink.danger.hex, f.ink.success.hex];
    for (const ink of inks) {
      const base = contrastRatio(ink, f.body), gate = ink === f.ink.read.hex && base >= 4.5 ? Math.min(7, Math.max(4.5, base * 0.85)) : base >= 4.5 ? 4.5 : base >= 3 ? 3 : 0;
      for (const stroke of [f.brush.light, f.brush.dark]) for (let i = 0; i <= 10; i += 1) for (let j = 0; j <= 10; j += 1) {
        const bg = mix(stroke, mix(f.brush.pigment, f.body, i / 10), j / 10);
        if (gate > 0) assert.ok(contrastRatio(ink, bg) >= gate, `${name} ${role} ${ink} ${contrastRatio(ink, bg).toFixed(2)} < ${gate.toFixed(2)}`);
      }
    }
  }
  assert.equal(S.surface(s, { role: 'card', content: 'Grid storage', width: 320, height: 120, tier: 1 }).brush, null);
  assert.equal(S.surface(s, { role: 'card', content: 'Grid storage', width: 320, height: 120, tier: 0 }).brush, null);
  assert.equal(S.surface(s, { role: 'card', content: 'Tiny', width: 300, height: 36, tier: 2 }).brush, null);
  assert.equal(S.surface(s, { role: 'ground', content: '', width: 390, height: 844, tier: 2 }).brush, null);
  assert.equal(S.surface(s, { role: 'card', content: 'Disabled', width: 320, height: 120, tier: 2, state: 'disabled' }).brush, null);
  assert.equal(S.tierOf({ lowMemory: true }), 1);
  assert.equal(S.tierOf({ saveData: true }), 1);
  assert.equal(S.tierOf({ lowMemory: true, reducedTransparency: true }), 0);
});
