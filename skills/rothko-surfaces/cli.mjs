#!/usr/bin/env bun
// The Rothko design system at a prompt. Run from the repo root with bun:
//   bun skills/rothko-surfaces/cli.mjs surface --theme rothko --scheme dark --role card --on ground --content "Grid storage" --size 320x120 [--tier 2]
//   bun skills/rothko-surfaces/cli.mjs theme rothko dark        every token of one theme
//   bun skills/rothko-surfaces/cli.mjs check [fuzz-count]       every bundled theme, then random valid themes; exit 1 when a rule is broken
import { readdirSync, readFileSync } from 'node:fs';
import * as S from './solver.mjs';
import { contrastRatio, gamutMapOklch, rgb01ToHex } from '../../frontend/src/lib/surface/color.js';

const root = new URL('../../', import.meta.url).pathname;
const hex = (v) => {
  const s = String(v).trim();
  if (s.startsWith('#')) return (s.length === 4 ? `#${[...s.slice(1)].map((c) => c + c).join('')}` : s.slice(0, 7)).toLowerCase();
  const n = s.match(/[\d.]+/g).map(Number);
  return rgb01ToHex({ r: n[0] / 255, g: n[1] / 255, b: n[2] / 255 });
};
/** Every bundled phone theme, and every web preset (its panel is the card), as { name, colors }. */
export async function bundled() {
  const out = [];
  for (const f of readdirSync(`${root}mobile/themes`).sort()) {
    const d = JSON.parse(readFileSync(`${root}mobile/themes/${f}`, 'utf8'));
    for (const scheme of d.schemes ?? ['light', 'dark']) {
      const side = (v) => (v === undefined ? undefined : hex(typeof v === 'string' ? v : v[scheme]));
      const c = Object.fromEntries(Object.entries(d.colors).filter(([k]) => !['rule', 'scrim', 'onScrim'].includes(k)).map(([k, v]) => [k, side(v)]));
      out.push({ name: `${d.id}/${scheme}`, label: d.name, colors: { ...c, elevated: side(d.field?.fieldElevated) } });
    }
  }
  const { THEME_PRESETS } = await import('../../frontend/src/lib/theme.ts');
  for (const p of THEME_PRESETS) {
    const c = p.colors;
    out.push({ name: `web:${p.id}`, label: p.name, web: true, colors: { paper: hex(c.bg), paper2: hex(c.panel), fg: hex(c.fg), muted: hex(c.muted), accent: hex(c.accent), accent2: hex(c.accent2), onAccent: hex(c.onAccent), danger: hex(c.danger), success: hex(c.success) } });
  }
  return out;
}
/** What a solved theme breaks, as text. */
export function broken(s) {
  const b = s.bodies, out = [];
  for (const [x, y] of [['ground', 'card'], ['ground', 'float'], ['card', 'float'], ['desk', 'ground'], ['desk', 'card'], ['desk', 'float']]) if (!b[y] || S.dist(b[x], b[y]) < S.FLOOR) out.push(`${x} and ${y} are not two tones`);
  for (const [k, i] of Object.entries(s.ink)) if (i.worst < (k === 'read' ? 4.5 : S.TARGET[k])) out.push(`${k} ink reaches ${i.worst.toFixed(2)}`);
  if (!s.act.ok) out.push('the act does not stand 3:1');
  for (const [p, g] of Object.entries(s.under)) if (!g.ok) out.push(`the ${p} projection shows ${g.seen.toFixed(3)}`);
  return out;
}
/** A random theme that passes the gate themes.ts holds user themes to. */
function randomTheme(rng) {
  const c = (l, ch) => gamutMapOklch({ l, c: ch, h: rng() * 360 }).hex;
  for (;;) {
    const dark = rng() < 0.5, l = dark ? rng() * 0.45 : 0.75 + rng() * 0.25;
    const paper = c(l, rng() * 0.12), paper2 = c(Math.min(1, Math.max(0, l + (rng() - 0.5) * 0.2)), rng() * 0.12), far = () => c(dark ? 0.6 + rng() * 0.4 : rng() * 0.55, rng() * 0.2);
    const t = { paper, paper2, fg: far(), muted: far(), accent: far(), accent2: far(), onAccent: c(dark ? rng() * 0.3 : 0.9 + rng() * 0.1, 0.02), danger: far(), success: far() };
    const r = contrastRatio;
    if (Math.min(r(t.fg, paper), r(t.muted, paper), r(t.fg, paper2), r(t.muted, paper2)) >= 4.5 && r(t.onAccent, t.accent) >= 3 && r(t.accent, paper) >= 3) return t;
  }
}
const PAGE = (code, themes) => `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Rothko surfaces: every role, theme and tier</title>
<!-- Written by: bun skills/rothko-surfaces/cli.mjs page. Do not edit by hand. The design: rothko-design-system-2026-12-24.md -->
<style>
body{margin:0;background:var(--ground);color:var(--read);font:16px/1.5 ui-serif,Georgia,serif}
main,header{padding:40px clamp(20px,4vw,64px)}main{padding-top:0}
h1{font-size:34px;line-height:1.15;margin:0 0 12px;text-wrap:balance}h2{font-size:22px;margin:56px 0 2px}
p{margin:0 0 18px;max-width:68ch;color:var(--quiet)}figcaption{font:400 13px system-ui;color:var(--quiet);margin:0 0 8px}
button{all:unset;cursor:pointer;font:600 15px system-ui;color:var(--press);padding:12px 0;min-height:20px}button:focus-visible{text-decoration:underline;text-underline-offset:4px}
.pair{display:flex;flex-wrap:wrap;gap:18px}figure{margin:0;max-width:100%;overflow:hidden}
</style></head><body><header><h1>One surface, four depths of paint</h1>
<p>Every shape is drawn from the words on it, and every colour is solved from the theme. Read a row from left to right: the paint thins, and the edge, the tones and the words stay.</p>
<div class="pair"><figure><figcaption>The highest tier this browser has</figcaption><div id="live"></div><button id="say" type="button">Change the story</button></figure>
<figure><figcaption>T0 on a sixteen-grey panel, whatever the theme</figcaption><div id="panel"></div></figure><figure><figcaption>The same panel, a desk</figcaption><div id="panel-desk"></div></figure></div></header><main></main>
<script type="module">${code.replaceAll('</script', '<\\/script')}
start(${themes});</script></body></html>
`;
const flag = (args, k, d) => { const i = args.indexOf(`--${k}`); return i < 0 ? d : args[i + 1]; };
const f2 = (n) => n.toFixed(2);

async function main([cmd, ...args]) {
  const all = await bundled();
  const find = (id, scheme) => all.find((t) => t.name === `${id}/${scheme}`) ?? all.find((t) => t.name === id || t.name.startsWith(`${id}/`));
  if (cmd === 'theme') { console.log(JSON.stringify(S.solveTheme(find(args[0], args[1]).colors), null, 1)); return 0; }
  if (cmd === 'surface') {
    const s = S.solveTheme(find(flag(args, 'theme', 'rothko'), flag(args, 'scheme', 'dark')).colors), role = flag(args, 'role', 'card'), on = flag(args, 'on', 'ground');
    const content = flag(args, 'content', ''), [w, h] = flag(args, 'size', '320x120').split('x').map(Number), tier = Number(flag(args, 'tier', 2));
    const f = S.fieldCoats(content, w, h, { role, tier }), body = S.bodyOf(s, role, on), path = S.pathOf(f.coats.filter((c) => c.role === 'body').at(-1).points);
    console.log(JSON.stringify({ canonical: S.canonical(content), seed: f.seed, warm: S.warmOf(f.seed), size: `${f.w}x${f.h}`, amp: +f.amp.toFixed(3), reach: +f.reach.toFixed(3), bleed: f.bleed, body, under: S.CARRY[role] ? S.underOf(s, f.seed, S.bodyOf(s, on), tier) : 'none',
      read: role === 'act' ? s.ink.onAct.hex : s.ink.read.hex, coats: f.coats.length, bodyPathStarts: path.slice(0, 60), bodyPathDigest: Buffer.from(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(path))).toString('hex').slice(0, 16) }, null, 1));
    return 0;
  }
  if (cmd === 'page') {
    const built = await Bun.build({ entrypoints: [`${root}skills/rothko-surfaces/prototype.mjs`], minify: { whitespace: true, syntax: true, identifiers: false }, target: 'browser', format: 'esm' });
    const code = (await built.outputs[0].text()).replace(/export\s*\{([^}]*)\};?\s*$/, '');
    await Bun.write(args[0] ?? `${root}docs/design/rothko-design-system-prototype-2026-12-24.html`, PAGE(code, JSON.stringify(all.filter((t) => !t.web))));
    return 0;
  }
  if (cmd !== 'check') { console.error('commands: surface, theme, check, page (see the top of this file)'); return 2; }
  let bad = 0;
  console.log('theme | card moved | float desk | ground and act moved | worst read quiet press danger success onAct | act on tones | least projection seen | hover press');
  for (const t of all) {
    const s = S.solveTheme(t.colors), i = s.ink, b = broken(s);
    bad += b.length;
    const moved = (k) => (i[k].moved ? `(${i[k].moved > 0 ? '+' : ''}${i[k].moved.toFixed(3)})` : '');
    console.log(`${t.name} | ${s.bodies.card === t.colors.paper2 ? 'no' : `${t.colors.paper2}>${s.bodies.card}`} | ${s.bodies.float} ${s.bodies.desk} | ${s.bodies.ground === t.colors.paper ? '' : `ground ${t.colors.paper}>${s.bodies.ground} `}act ${s.act.moved ? s.act.moved.toFixed(3) : '='} | ${['read', 'quiet', 'press', 'danger', 'success', 'onAct'].map((k) => f2(i[k].worst) + moved(k)).join(' ')} | ${f2(s.focus.worst)} | ${Math.min(...Object.values(s.under).map((g) => g.seen)).toFixed(3)} | ${s.wash.hover} ${s.wash.press}${b.length ? `  BROKEN: ${b.join('; ')}` : ''}`);
  }
  const n = Number(args[0] ?? 500);
  let state = 20261224;
  const rng = () => { state = (state + 0x6d2b79f5) >>> 0; let x = Math.imul(state ^ (state >>> 15), state | 1); x ^= x + Math.imul(x ^ (x >>> 7), x | 61); return ((x ^ (x >>> 14)) >>> 0) / 4294967296; };
  const why = {}; let failed = 0, aa = 0;
  for (let k = 0; k < n; k += 1) { const t = randomTheme(rng), s = S.solveTheme(t), b = broken(s); if (!s.ink.read.ok) aa += 1; if (b.length) { failed += 1; if (failed <= 3) console.log('random theme broken', JSON.stringify(t), b.join('; ')); for (const x of b) { const key = x.replace(/[\d.]+$/, ''); why[key] = (why[key] ?? 0) + 1; } } }
  console.log(`random valid themes: ${n - failed} of ${n} solved; ${aa} of them reach 4.5 but not 7 for the reading ink`, why);
  return bad ? 1 : 0;
}
if (import.meta.main) process.exit(await main(process.argv.slice(2)));
