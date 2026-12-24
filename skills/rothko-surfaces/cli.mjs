#!/usr/bin/env node
// The Rothko design system at a prompt. From the repo root, with node 22.18 or later, or bun:
//   cli.mjs surface --theme rothko/dark --role card [--on ground] --content "Grid storage" [--identity reuters.com] --size 320x120 [--tier 2] [--state focus] [--windows] [--over]
//   cli.mjs theme rothko/dark            every solved colour of one theme
//   cli.mjs check [random-count] [seed]  every bundled theme, then random themes that pass today's install gate; exit 1 when a bundled one is refused
//   cli.mjs table                        the document's table of themes
//   cli.mjs veil                         the document's table of veil opacities
//   cli.mjs page out.html [theme ...]    the prototype, one file that opens from disk with no script
import { readdirSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { fileURLToPath } from 'node:url';
import * as module from 'node:module';
import * as S from './solver.mjs';
import { contrastRatio, gamutMapOklch, rgb01ToHex } from '../../frontend/src/lib/surface/color.js';

const root = fileURLToPath(new URL('../../', import.meta.url));
const hex = (v) => {
  const s = String(v).trim();
  if (s.startsWith('#')) return (s.length < 6 ? `#${[...s.slice(1, 4)].map((c) => c + c).join('')}` : s.slice(0, 7)).toLowerCase();
  const n = s.match(/[\d.]+/g).map(Number);
  return rgb01ToHex({ r: n[0] / 255, g: n[1] / 255, b: n[2] / 255 });
};
const FAMILIES = { rothko: 'rothko-triad-cinnabar', 'rothko-daylight': 'rothko-daylight-ochre' };
/** Every bundled phone theme side, and every web preset (its panel is the card), as { name, label, families, colors }. */
export async function bundled() {
  const out = [];
  for (const f of readdirSync(`${root}mobile/themes`).filter((n) => n.endsWith('.json')).sort()) {
    const d = JSON.parse(readFileSync(`${root}mobile/themes/${f}`, 'utf8'));
    for (const scheme of d.schemes ?? ['light', 'dark']) {
      const side = (v) => (v === undefined ? undefined : hex(typeof v === 'string' ? v : v[scheme]));
      const c = Object.fromEntries(['paper', 'paper2', 'fg', 'muted', 'accent', 'accent2', 'onAccent', 'danger', 'success'].map((k) => [k, side(d.colors[k])]));
      out.push({ name: `${d.id}/${scheme}`, label: `${d.name}, ${scheme}`, families: FAMILIES[d.id], colors: { ...c, elevated: side(d.field?.fieldElevated), glow: side(d.field?.underpaintingGlow) } });
    }
  }
  // theme.ts imports a JSON file the way a bundler allows and node does not.
  if (!process.versions.bun) module.registerHooks({ load: (url, ctx, next) => (url.endsWith('.json') ? { format: 'module', shortCircuit: true, source: `export default ${readFileSync(fileURLToPath(url), 'utf8')}` } : next(url, ctx)) });
  const { THEME_PRESETS } = await import('../../frontend/src/lib/theme.ts');
  for (const p of THEME_PRESETS) {
    const c = p.colors;
    out.push({ name: `web:${p.id}`, label: `${p.name}, web`, families: FAMILIES[p.id], colors: { paper: hex(c.bg), paper2: hex(c.panel), fg: hex(c.fg), muted: hex(c.muted), accent: hex(c.accent), accent2: hex(c.accent2), onAccent: hex(c.onAccent), danger: hex(c.danger), success: hex(c.success) } });
  }
  return out;
}
/** A random theme that passes the gate themes.ts holds user themes to. */
export function randomThemes(seed = 20261224) {
  let state = seed >>> 0;
  const rng = () => { state = (state + 0x6d2b79f5) >>> 0; let x = Math.imul(state ^ (state >>> 15), state | 1); x ^= x + Math.imul(x ^ (x >>> 7), x | 61); return ((x ^ (x >>> 14)) >>> 0) / 4294967296; };
  const c = (l, ch) => gamutMapOklch({ l, c: ch, h: rng() * 360 }).hex, r = contrastRatio;
  return () => {
    for (;;) {
      const dark = rng() < 0.5, l = dark ? rng() * 0.45 : 0.75 + rng() * 0.25, far = () => c(dark ? 0.6 + rng() * 0.4 : rng() * 0.55, rng() * 0.2);
      const paper = c(l, rng() * 0.12), paper2 = c(Math.min(1, Math.max(0, l + (rng() - 0.5) * 0.2)), rng() * 0.12);
      const t = { paper, paper2, fg: far(), muted: far(), accent: far(), accent2: far(), onAccent: c(dark ? rng() * 0.3 : 0.9 + rng() * 0.1, 0.02), danger: far(), success: far() };
      if (Math.min(r(t.fg, paper), r(t.muted, paper), r(t.fg, paper2), r(t.muted, paper2)) >= 4.5 && r(t.onAccent, t.accent) >= 3 && r(t.accent, paper) >= 3) return t;
    }
  };
}
const TONES = ['ground', 'card', 'float', 'recess'];
/** The numbers the document reports for one solved theme. */
export function measure(t) {
  const s = S.solveTheme(t.colors), pairs = TONES.flatMap((a, i) => TONES.slice(i + 1).map((b) => S.dist(s.tones[a], s.tones[b])));
  const small = Object.entries(s.ink).filter(([k]) => k !== 'read').map(([k, i]) => [i.worst, k]).sort((a, b) => a[0] - b[0])[0];
  const nudged = [];
  if (s.tones.ground !== t.colors.paper) nudged.push('ground');
  if (s.tones.card !== t.colors.paper2) nudged.push('card');
  if (s.act.moved) nudged.push('act');
  for (const [k, i] of Object.entries(s.ink)) if (i.moved) nudged.push(k);
  return { s, small, nudged, read: s.ink.read.worst, act: s.act.worst, raw: S.dist(t.colors.paper, t.colors.paper2), least: Math.min(...pairs), seen: Math.min(...Object.values(s.under).map((g) => g.seen)), broken: S.broken(s) };
}
/** One field as its printed answer. */
export function answer(t, o) {
  const s = S.solveTheme(t.colors);
  if (o.role === 'ground') return { body: S.toneOf(s, 'ground', 'ground', o.windows), ink: s.ink.read.hex, quiet: s.ink.quiet.hex, coats: 0, edge: 'none' };
  const f = S.surface(s, { ...o, families: t.families }), body = f.coats.filter((c) => c.kind === 'body').at(-1);
  return {
    canonical: S.canonical(o.content ?? ''), seed: f.seed, pigment: S.warmOf(o.content ?? '', o.identity) ? 'warm' : 'cool', size: `${f.w}x${f.h}`, pad: f.pad, gap: f.gap, body: f.body, under: f.under ?? 'none',
    veil: f.veil ? `${f.veil.mid.toFixed(3)} / ${f.veil.edge.toFixed(3)}` : 'opaque',
    ink: (o.role === 'act' ? f.ink.onAct : f.ink.read).hex, quiet: f.ink.quiet.hex, coats: f.coats.length, edge: createHash('sha256').update(S.pathOf(body.points)).digest('hex').slice(0, 16),
  };
}

async function main([cmd, ...args]) {
  const all = await bundled(), flag = (k, d) => { const i = args.indexOf(`--${k}`); return i < 0 ? d : args[i + 1]; };
  const find = (id) => { const t = all.find((x) => x.name === id) ?? all.find((x) => x.name.startsWith(`${id}/`)); if (!t) throw new Error(`no theme ${id}; there are: ${all.map((x) => x.name).join(' ')}`); return t; };
  if (cmd === 'theme') { const { glazes, theme, ...s } = S.solveTheme(find(args[0]).colors); console.log(JSON.stringify(s, null, 1)); return 0; }
  if (cmd === 'surface') {
    const [width, height] = flag('size', '320x120').split('x').map(Number);
    console.log(JSON.stringify(answer(find(flag('theme', 'rothko/dark')), { role: flag('role', 'card'), on: flag('on', 'ground'), content: flag('content', ''), identity: flag('identity'), width, height, tier: Number(flag('tier', 2)), state: flag('state', 'rest'), windows: args.includes('--windows'), over: args.includes('--over') }), null, 1));
    return 0;
  }
  if (cmd === 'veil') {
    const fmt = (v) => (v.opaque ? `opaque (${v.worst.toFixed(2)} ${v.worstInk})` : `${v.mid.toFixed(3)} / ${v.edge.toFixed(3)} (${v.worst.toFixed(2)} ${v.worstInk})`);
    console.log('| Theme | Float veil (mid / edge, worst ink) | Bar plane veil (mid / edge, worst ink) |\n| --- | --- | --- |');
    for (const t of all) {
      const s = S.solveTheme(t.colors);
      console.log(`| ${t.name} | ${fmt(s.veil.float)} | ${fmt(s.veil.plane)} |`);
    }
    return 0;
  }
  if (cmd === 'page') {
    const { page } = await import('./prototype.mjs'), names = args.slice(1);
    writeFileSync(args[0], page(names.length ? names.map(find) : all.filter((t) => !t.name.startsWith('web:'))));
    return 0;
  }
  if (cmd === 'table' || cmd === 'check') {
    let refused = 0;
    if (cmd === 'table') console.log('| Theme | Reading ink | Worst other ink | Act, focus | Least tone distance (raw paper to paper2) | Nudged | Refused |\n| --- | --- | --- | --- | --- | --- | --- |');
    for (const t of all) {
      const m = measure(t); refused += m.broken.length ? 1 : 0;
      if (cmd === 'table') console.log(`| ${t.name} | ${m.read.toFixed(2)} | ${m.small[0].toFixed(2)} ${m.small[1]} | ${m.act.toFixed(2)} | ${m.least.toFixed(3)} (${m.raw.toFixed(3)}) | ${m.nudged.join(', ') || 'none'} | ${m.broken.join('; ') || 'no'} |`);
      else if (m.broken.length) console.log(`REFUSED ${t.name}: ${m.broken.join('; ')}`);
    }
    if (cmd === 'table') return 0;
    const n = Number(args[0] ?? 200), next = randomThemes(Number(args[1] ?? 20261224)), why = {};
    let bad = 0, under7 = 0;
    for (let k = 0; k < n; k += 1) { const s = S.solveTheme(next()), b = S.broken(s); if (s.ink.read.worst < 7) under7 += 1; if (b.length) { bad += 1; for (const x of b) { const key = x.replace(/ [\d.]+$/, ''); why[key] = (why[key] ?? 0) + 1; } } }
    console.log(`bundled: ${all.length - refused} of ${all.length} solved. random themes: ${n - bad} of ${n} solved, reading ink under 7:1 in ${under7}`, why);
    return refused ? 1 : 0;
  }
  console.error('commands: surface, theme, check, table, veil, page (see the top of this file)');
  return 2;
}
if (process.argv[1] && realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) process.exitCode = await main(process.argv.slice(2));
