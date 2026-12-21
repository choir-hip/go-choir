// Autoradio 1.1 store panels: one spec, eight panels.
//   node panels.mjs                        write HTML for the eight panels to <out-dir>/html/
//   node panels.mjs render [6.9in ...]     also render PNGs to <out-dir>/screenshots/<size>/ (needs Chromium through Playwright; see render.mjs)
// Options: --cap-dir D (the captures capture-sim.sh wrote; default <out-dir>/cap), --out-dir D, --fonts-dir D (Newsreader*.ttf, Geist*.ttf; none are in the repo),
//   --version X.Y (default: mobile/AutoradioLab/app.json), --only name,name.
// Default out-dir: $HOME/.cache/autoradio-store-media/<version>. Nothing binary is written inside the repository.
//
// The look: Rothko Triad (cinnabar, verdigris, chardonnay), Rothko Daylight (linen, ochre, terracotta) and Gzhel (porcelain and cobalt), each a Color
// Field of soft blocks behind a phone, with the living Simplex mark as the brand and as a watermark. Every enlarged piece is a crop of the same capture.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { simplexSvg } from './simplex.mjs';
import { SIZES } from './sizes.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const u = (n) => `calc(var(--u) * ${n})`;
const esc = (s) => String(s).replace(/&/g, '&amp;').replace(/"/g, '&quot;');

export const THEME_CLASS = { triad: 'rothko-triad', daylight: 'rothko-daylight', gzhel: 'gzhel' };

// Color Field layouts: block a (the big ground), b (a thin band, the sliver of a second colour), c (a glow). Units of the 1320 x 2868 canvas.
const FIELDS = [
  { a: [-80, -60, 1480, 1180], b: [-80, 1500, 1480, 150], c: [-120, 1900, 900, 700] },
  { a: [-80, -60, 1480, 900], b: [-80, 1180, 1480, 260], c: [500, 2000, 900, 800] },
  { a: [-80, -60, 1480, 1300], b: [-80, 1700, 1480, 120], c: [-200, 2100, 1000, 700] },
];
function field(i) {
  const f = FIELDS[i % FIELDS.length];
  const blk = (cls, [x, y, w, h]) => `<i class="${cls}" style="left:${u(x)}; top:${u(y)}; width:${u(w)}; height:${u(h)};"></i>`;
  return `<div class="field">${blk('a', f.a)}${blk('b', f.b)}${blk('c', f.c)}</div>`;
}

// A six-petal Gzhel flower in cobalt, drawn as paths (no image).
function gzhelFlower(size, left, top, rot = 0) {
  const petals = [0, 60, 120, 180, 240, 300].map((a) => `<path transform="rotate(${a} 100 100)" d="M100 100 C 70 70 70 20 100 4 C 130 20 130 70 100 100 Z" fill="none" stroke="currentColor" stroke-width="5" stroke-linejoin="round"/><path transform="rotate(${a} 100 100)" d="M100 88 C 90 70 92 44 100 30 C 108 44 110 70 100 88 Z" fill="currentColor" opacity=".55"/>`).join('');
  return `<svg class="gzhel-ornament" viewBox="0 0 200 200" style="left:${u(left)}; top:${u(top)}; width:${u(size)}; height:${u(size)}; transform:rotate(${rot}deg);" aria-hidden="true">${petals}<circle cx="100" cy="100" r="9" fill="currentColor"/></svg>`;
}

export function capUrl(capDir, name) {
  return pathToFileURL(path.join(capDir, name)).href;
}

// A phone showing one real capture. x, y: top-left in units; sw: screen width in units; rot: degrees.
function phone(ctx, { img, x = 122, y = 1010, sw = 1008, rot = 0, island = true, z = 2, pos = 'top', extra = '' }) {
  return `<div class="phone" style="left:${u(x)}; top:${u(y)}; --sw:${sw}; z-index:${z}; ${rot ? `transform: rotate(${rot}deg);` : ''} ${extra}">
    <div class="rim"><div class="bezel"><div class="screen"><img src="${esc(capUrl(ctx.capDir, img))}" style="object-position:${pos}">${island ? '<div class="island"></div>' : ''}<div class="sheen"></div></div></div></div></div>`;
}

// An enlarged crop of a capture, lifted off the phone it came from and centred over where it sits on that phone, moved by dx, dy.
// src rect in capture pixels (1320 x 2868); k: units per capture pixel. Tune the rects here when the app's layout moves.
function frag(ctx, { img, sx, sy, sw, sh, k = 0.93, ph = { x: 122, y: 1010, sw: 1008 }, dx = 0, dy = 0, rot = 0, z = 3, radius = 34, capW = 1320, capH = 2868 }) {
  const s = ph.sw / capW, ox = ph.x + 4 + ph.sw * 0.03, oy = ph.y + 4 + ph.sw * 0.03;
  const cx = ox + (sx + sw / 2) * s, cy = oy + (sy + sh / 2) * s;
  const x = cx - (sw * k) / 2 + dx, y = cy - (sh * k) / 2 + dy;
  return `<div class="frag" style="left:${u(x)}; top:${u(y)}; width:${u(sw * k)}; height:${u(sh * k)}; z-index:${z}; border-radius:${u(radius)}; ${rot ? `transform: rotate(${rot}deg);` : ''}">
    <img src="${esc(capUrl(ctx.capDir, img))}" style="left:${u(-sx * k)}; top:${u(-sy * k)}; width:${u(capW * k)}; height:${u(capH * k)};"></div>`;
}

// One phone, one screen, cut into slanted bands: each band is the same screen in another look (the captures share a layout).
function sliced(ctx, imgs, { x = 122, y = 1010, sw = 1008, slant = 0.17 } = {}) {
  const n = imgs.length;
  const bands = imgs.map((img, i) => {
    const a = i === 0 ? -60 : (i / n) * 100, b = i === n - 1 ? 160 : ((i + 1) / n) * 100, sl = slant * 100;
    return `<img class="band band-${i}" src="${esc(capUrl(ctx.capDir, img))}" style="position:absolute; inset:0; clip-path: polygon(${a + sl}% 0, ${b + sl}% 0, ${b - sl}% 100%, ${a - sl}% 100%);">`;
  }).join('');
  return `<div class="phone" style="left:${u(x)}; top:${u(y)}; --sw:${sw}; z-index:2;">
    <div class="rim"><div class="bezel"><div class="screen">${bands}<div class="island"></div><div class="sheen"></div></div></div></div></div>`;
}

const watermark = (theme, left, top) => `<div class="watermark" style="left:${u(left)}; top:${u(top)};">${simplexSvg({ fill: 'currentColor', halo: false })}</div>`;

// name: file stem (NN-name.png); theme: triad | daylight | gzhel; captures: every capture the panel names (capture-sim.sh writes them).
export const PANELS = [
  {
    name: 'play', theme: 'triad', label: 'On air', headline: ['The news,', '<em>read to you.</em>'], hsize: 204,
    sub: 'Press play on the public front page. No account needed.', captures: ['radio-stage.png'],
    body: (c) => watermark('triad', -760, 1180) + phone(c, { img: 'radio-stage.png' }) + frag(c, { img: 'radio-stage.png', sx: 48, sy: 610, sw: 1224, sh: 960, dy: 0 }),
  },
  {
    name: 'paper-sources', theme: 'daylight', label: 'Sources', headline: ['Every story', '<em>shows its sources.</em>'], hsize: 150,
    sub: 'Written by AI from cited reporting. Expand Sources and check any of them.', captures: ['story-sources.png'],
    body: (c) => phone(c, { img: 'story-sources.png' }) + frag(c, { img: 'story-sources.png', sx: 36, sy: 760, sw: 1248, sh: 920, dy: 20 }),
  },
  {
    name: 'themes', theme: 'triad', label: 'Looks', headline: ['Three looks,', '<em>one radio.</em>'], hsize: 176,
    sub: 'Rothko Triad, Rothko Daylight and Gzhel. Choose yours in Settings.',
    captures: ['theme-rothko-triad.png', 'theme-rothko-daylight.png', 'theme-gzhel.png'],
    body: (c) => sliced(c, ['theme-rothko-triad.png', 'theme-rothko-daylight.png', 'theme-gzhel.png']),
  },
  {
    name: 'shows', theme: 'triad', label: 'Shows', headline: ['Podcasts and YouTube,', '<em>in one place.</em>'], hsize: 132,
    sub: 'Follow shows, play playlists, and save podcast clips to the radio deck.', captures: ['shows.png'],
    body: (c) => phone(c, { img: 'shows.png' }) + frag(c, { img: 'shows.png', sx: 30, sy: 400, sw: 1260, sh: 440, dy: 60 }),
  },
  {
    name: 'chat-voice', theme: 'daylight', label: 'Chat and Voice', headline: ['Ask.', '<em>Or just talk.</em>'], hsize: 220,
    sub: 'Expand upward in place for dictation, live voice, and full-screen chat.', captures: ['chat-voice.png'],
    body: (c) => phone(c, { img: 'chat-voice.png' }) + frag(c, { img: 'chat-voice.png', sx: 48, sy: 890, sw: 1224, sh: 900, dy: 10 }),
  },
  {
    name: 'pip-reading', theme: 'gzhel', label: 'Reading', headline: ['Read full screen,', '<em>listen anywhere.</em>'], hsize: 140,
    sub: 'Distraction-free full-screen reading with inline podcast clips and Picture-in-Picture.', captures: ['reader-blocks.png', 'pip.png'],
    body: (c) => gzhelFlower(760, 640, -90, 12) + phone(c, { img: 'reader-blocks.png', x: 90 }) +
      `<div class="pip" style="left:${u(760)}; top:${u(1980)}; width:${u(470)}; height:${u(300)};"><img src="${esc(capUrl(c.capDir, 'pip.png'))}" style="left:0; top:0; width:100%; height:100%; object-fit:cover;"><span class="tag">Picture in Picture</span></div>`,
  },
  {
    name: 'imports', theme: 'triad', label: 'Imported', headline: ['Import anything,', '<em>hear it read.</em>'], hsize: 150,
    sub: 'Files, web addresses and pasted text, kept on your computer.', captures: ['imports.png'],
    body: (c) => phone(c, { img: 'imports.png' }) + frag(c, { img: 'imports.png', sx: 36, sy: 840, sw: 1248, sh: 560, dy: 40 }),
  },
  {
    name: 'simplex-computer', theme: 'daylight', label: 'Your computer', headline: ['A computer', '<em>of your own.</em>'], hsize: 196,
    sub: 'The living Simplex opens your Choir computer: mail, files, notes and documents.', captures: ['launcher.png'],
    body: (c) => watermark('daylight', 560, 980) + phone(c, { img: 'launcher.png' }),
  },
];

export function panelHtml(p, i, n, ctx) {
  const cls = THEME_CLASS[p.theme];
  const dark = p.theme === 'triad';
  const hl = p.headline.join('<br>');
  const css = ['base.css', 'panels.css', 'fonts.css'].map((f) => `<link rel="stylesheet" href="${f}">`).join('');
  return `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Autoradio 1 ${esc(ctx.version)} panel ${i + 1}: ${esc(p.name)}</title>${css}</head>
<body><div class="panel ${cls}" data-panel="${esc(p.name)}" data-theme="${esc(p.theme)}">
  ${field(i)}
  <div class="top"><div class="brand kicker">${simplexSvg({ fill: 'currentColor', halo: true, rim: dark })}Autoradio 1</div><div class="kicker idx">${esc(p.label)} <span>${String(i + 1).padStart(2, '0')}</span></div></div>
  <div class="head"><h1 class="headline" style="--hs:${p.hsize};">${hl}</h1><p class="sub">${p.sub}</p></div>
  <div class="body">${p.body(ctx)}</div>
  <div class="grain"></div>
</div></body></html>
`;
}

export function defaultVersion() {
  try { return JSON.parse(fs.readFileSync(path.join(HERE, '..', '..', 'AutoradioLab', 'app.json'), 'utf8')).version || '1.1'; } catch { return '1.1'; }
}
export const defaultOutDir = (version) => path.join(process.env.HOME || os.homedir(), '.cache', 'autoradio-store-media', version);

// font-face rules for whichever of the faces are in --fonts-dir; the empty string (the system fallbacks) when there is none
export function fontsCss(fontsDir) {
  if (!fontsDir || !fs.existsSync(fontsDir)) return '/* no fonts dir: system serif and sans */\n';
  const faces = [['Newsreader', 'Newsreader.ttf', 'normal', '200 800'], ['Newsreader', 'Newsreader-Italic.ttf', 'italic', '200 800'],
    ['Geist', 'Geist.ttf', 'normal', '100 900'], ['Geist Mono', 'GeistMono.ttf', 'normal', '100 900']];
  return faces.filter(([, f]) => fs.existsSync(path.join(fontsDir, f)))
    .map(([fam, f, style, w]) => `@font-face { font-family: "${fam}"; src: url("${pathToFileURL(path.join(fontsDir, f)).href}"); font-style: ${style}; font-weight: ${w}; }`).join('\n') + '\n';
}

// Write the panels' HTML (and the css they link) under <outDir>/html/. Returns [{name, file, panel}].
export function writePanels({ capDir, outDir, fontsDir, version, only } = {}) {
  version = version || defaultVersion();
  outDir = outDir || defaultOutDir(version);
  capDir = capDir || path.join(outDir, 'cap');
  const dir = path.join(outDir, 'html');
  fs.mkdirSync(dir, { recursive: true });
  for (const f of ['base.css', 'panels.css']) fs.copyFileSync(path.join(HERE, f), path.join(dir, f));
  fs.writeFileSync(path.join(dir, 'fonts.css'), fontsCss(fontsDir));
  const ctx = { capDir: path.resolve(capDir), version };
  const out = [];
  PANELS.forEach((p, i) => {
    if (only && only.length && !only.includes(p.name)) return;
    const file = path.join(dir, `${String(i + 1).padStart(2, '0')}-${p.name}.html`);
    fs.writeFileSync(file, panelHtml(p, i, PANELS.length, ctx));
    out.push({ name: p.name, file, panel: p });
  });
  return out;
}

function parseArgs(argv) {
  const o = { sizes: [], render: false, only: [] };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === 'render') o.render = true;
    else if (SIZES[a]) o.sizes.push(a);
    else if (['--cap-dir', '--out-dir', '--fonts-dir', '--version', '--only'].includes(a)) o[a.slice(2).replace(/-(\w)/g, (_, c) => c.toUpperCase())] = argv[++i];
    else { console.error(`panels.mjs: unknown argument ${a}`); process.exit(2); }
  }
  if (o.only && typeof o.only === 'string') o.only = o.only.split(',');
  return o;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const o = parseArgs(process.argv.slice(2));
  const version = o.version || defaultVersion();
  const outDir = path.resolve(o.outDir || defaultOutDir(version));
  const made = writePanels({ capDir: o.capDir, outDir, fontsDir: o.fontsDir, version, only: o.only });
  console.log(`${made.length} panels written to ${path.join(outDir, 'html')}`);
  if (o.render) {
    const { renderPanels } = await import('./render.mjs');
    const capDir = path.resolve(o.capDir || path.join(outDir, 'cap'));
    const missing = [...new Set(made.flatMap((m) => m.panel.captures))].filter((c) => !fs.existsSync(path.join(capDir, c)));
    if (missing.length) { console.error(`panels.mjs: captures missing from ${capDir}: ${missing.join(', ')} (run capture-sim.sh)`); process.exit(1); }
    for (const size of o.sizes.length ? o.sizes : ['6.9in', '6.5in', '6.3in', '6.1in', '4.7in']) {
      await renderPanels(made.map((m) => m.file), size, path.join(outDir, 'screenshots', size));
    }
  }
}
