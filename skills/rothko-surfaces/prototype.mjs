// The prototype page of the Rothko design system, written by `cli.mjs page out.html`. One static file: no script, no server, no network.
// Two scenes, every role, at every tier, in every theme asked for. Shapes and colours come only from solver.mjs.
import * as S from './solver.mjs';

const FACE = { head: '700 22px ui-serif,Georgia,serif', row: '600 16px ui-serif,Georgia,serif', text: '400 15px ui-serif,Georgia,serif', label: '400 12px system-ui,sans-serif', action: '600 15px system-ui,sans-serif' };
const W = 372, H = 520;
const story = 'paper/2026-12-24/river-town@7';
/** Boxes and words, in paint order. The boxes keep padOf and gapOf. */
const SCENES = {
  page: { ground: {}, fields: [
    { role: 'well', content: 'Search the paper', box: [24, 22, 220, 44], words: [['Search the paper', 14, 27, 'quiet', 'text']] },
    { role: 'card', content: story, box: [24, 100, 324, 268], words: [['The river town votes', 22, 40, 'read', 'head'], ['Four councils count by hand tonight.', 22, 68, 'read', 'text'], ['12 sources, 35 minutes ago', 22, 92, 'quiet', 'label'], ['Queue', 126, 237, 'press', 'action']] },
    { role: 'card', on: 'card', identity: 'reuters.com', content: 'Turnout passed sixty percent by noon.', box: [46, 212, 128, 72], words: [['Turnout at 60%', 16, 28, 'read', 'text'], ['reuters.com', 16, 52, 'quiet', 'label']] },
    { role: 'card', on: 'card', identity: 'texture:river-notes@3', content: 'The bridge ward reports last.', box: [202, 212, 124, 72], words: [['Bridge ward', 16, 28, 'read', 'text'], ['River notes', 16, 52, 'quiet', 'label']] },
    { role: 'act', on: 'card', content: 'Play', box: [46, 312, 72, 40], words: [['Play', 21, 25, 'onAct', 'action']] },
    { role: 'card', identity: 'app:mail', content: 'Mail', box: [24, 408, 84, 60], words: [['Mail', 26, 35, 'read', 'action']] },
    { role: 'card', identity: 'app:podcasts', content: 'Podcasts', state: 'focus', box: [142, 408, 96, 60], words: [['Podcasts', 16, 35, 'read', 'action']] },
    { role: 'card', identity: 'app:files', content: 'Files', state: 'press', box: [272, 408, 76, 60], words: [['Files', 22, 35, 'read', 'action']] },
  ] },
  desk: { ground: { windows: true }, fields: [
    { role: 'plane', on: 'ground', content: 'texture:letters@2', box: [26, 28, 236, 270], words: [['Letters', 20, 36, 'read', 'row'], ['Two windows share one tone.', 20, 62, 'quiet', 'label']] },
    { role: 'card', on: 'plane', content: 'From the river town', box: [46, 112, 180, 64], words: [['From the river town', 16, 38, 'read', 'row']] },
    { role: 'well', on: 'plane', content: 'Write a line', box: [46, 206, 110, 40], words: [['Write a line', 14, 25, 'quiet', 'text']] },
    { role: 'plane', on: 'ground', content: 'texture:notes@9', box: [112, 232, 232, 220], words: [['Notes', 20, 36, 'read', 'row'], ['This one is in front.', 20, 62, 'quiet', 'label']] },
    { role: 'act', on: 'plane', content: 'Publish', state: 'focus', box: [136, 384, 92, 40], words: [['Publish', 20, 25, 'onAct', 'action']] },
    { role: 'float', on: 'plane', content: 'Share Rename Remove', box: [206, 88, 140, 132], words: [['Share', 20, 36, 'press', 'action'], ['Rename', 20, 72, 'press', 'action'], ['Remove', 20, 108, 'danger', 'action']] },
    { role: 'float', on: 'float', content: 'Copied', box: [262, 194, 92, 44], words: [['Copied', 20, 27, 'read', 'action']] },
  ] },
};
const esc = (t) => t.replace(/&/g, '&amp;').replace(/</g, '&lt;');
/** One scene as SVG. Every coat takes `opacity` on its path, never `fill-opacity` (T2's renderer rule). */
export function scene(s, name, tier, families) {
  const { ground, fields } = SCENES[name];
  let out = '';
  for (const f of fields) {
    const [x, y, width, height] = f.box, on = f.on ?? 'ground';
    const g = S.surface(s, { ...f, on, width, height, tier, families });
    out += `<g transform="translate(${x} ${y})">${g.coats.map((c) => `<path fill="${c.fill}"${c.opacity < 1 ? ` opacity="${+c.opacity.toFixed(3)}"` : ''} d="${S.pathOf(c.points)}"/>`).join('')}`;
    out += `${f.words.map(([t, dx, dy, ink, face]) => `<text x="${dx}" y="${dy}" fill="${g.ink[ink].hex}" style="font:${FACE[face]}">${esc(t)}</text>`).join('')}</g>`;
  }
  return `<svg role="img" aria-label="${name} at T${tier}" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}" style="background:${S.toneOf(s, 'ground', 'ground', !!ground.windows)}">${out}</svg>`;
}
const TIERS = [[2, 'T2 Coats'], [1, 'T1 Glaze'], [0, 'T0 Print']];
export function page(themes) {
  const row = (title, note, cells) => `<section><h2>${esc(title)}</h2><p>${esc(note)}</p><div class="row">${cells.map(([cap, svg]) => `<figure><figcaption>${cap}</figcaption>${svg}</figure>`).join('')}</div></section>`;
  const rows = themes.map((t) => {
    const s = S.solveTheme(t.colors), k = s.tones;
    return row(t.label, `ground ${k.ground}, card ${k.card}, float ${k.float}, recess ${k.recess}, act ${k.act}. Reading ink at worst ${s.ink.read.worst.toFixed(2)}:1.`, ['page', 'desk'].flatMap((n) => TIERS.map(([tier, cap]) => [cap, scene(s, n, tier, t.families)])));
  });
  rows.push(row('A panel of sixteen greys, whatever the theme', 'T0 with the fixed palette.', ['page', 'desk'].map((n) => ['T0 Print', scene(S.PANEL, n, 0)])));
  return `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Rothko surfaces</title><style>
body{margin:0;padding:32px clamp(16px,3vw,48px);background:#777;color:#fff;font:15px/1.5 system-ui,sans-serif}h1,h2{font-family:ui-serif,Georgia,serif;margin:0}h2{margin-top:48px}p{margin:4px 0 12px;max-width:80ch}
.row{display:grid;grid-template-columns:repeat(auto-fill,${W}px);gap:16px}figure{margin:0}figcaption{font-size:13px}svg{display:block;max-width:100%}
</style></head><body><h1>Every role, tier and theme</h1><p>Generated by skills/rothko-surfaces/cli.mjs page. From T2 to T0 the paint thins; the edge, the tones, the words and the boxes stay.</p>${rows.join('')}</body></html>`;
}
