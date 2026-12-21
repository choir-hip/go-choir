// Render the film or the app preview frame by frame.
//   node render-film.mjs --mode film|preview [--cap-dir D] [--out-dir D] [--fonts-dir D] [--version X.Y] [--from N] [--to N] [--workers N]
// Reads clips as <cap-dir>/clips/<name>/f00001.jpg ... (capture-sim.sh extracts them from its recordings) and the theme stills
// <cap-dir>/theme-*.png. Writes <out-dir>/frames-<mode>/fNNNNN.jpg; compose-video.sh encodes them. The page (film.html) exposes
// window.FILM = { fps, frames, width, height } and async window.seek(frame). Chromium resolution is render.mjs's (PLAYWRIGHT_MODULE, CHROMIUM_PATH).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { loadChromium } from './render.mjs';
import { simplexSvg } from './simplex.mjs';
import { fontsCss, defaultVersion, defaultOutDir } from './panels.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));

export function clipCounts(capDir) {
  const root = path.join(capDir, 'clips'), out = {};
  if (!fs.existsSync(root)) return out;
  for (const n of fs.readdirSync(root)) {
    const d = path.join(root, n);
    if (fs.statSync(d).isDirectory()) out[n] = fs.readdirSync(d).filter((f) => /^f\d{5}\.jpg$/.test(f)).length;
  }
  return out;
}

export function prepareFilmPage(outDir, fontsDir) {
  const dir = path.join(outDir, 'html');
  fs.mkdirSync(dir, { recursive: true });
  for (const f of ['base.css', 'panels.css', 'film.html']) fs.copyFileSync(path.join(HERE, f), path.join(dir, f));
  fs.writeFileSync(path.join(dir, 'fonts.css'), fontsCss(fontsDir));
  return path.join(dir, 'film.html');
}

function parse(argv) {
  const o = { mode: 'film', workers: '4' };
  for (let i = 0; i < argv.length; i += 2) {
    const k = argv[i];
    if (!/^--(mode|cap-dir|out-dir|fonts-dir|version|from|to|workers)$/.test(k) || argv[i + 1] === undefined) { console.error(`render-film.mjs: bad argument ${k}`); process.exit(2); }
    o[k.slice(2).replace(/-(\w)/g, (_, c) => c.toUpperCase())] = argv[i + 1];
  }
  if (!['film', 'preview'].includes(o.mode)) { console.error('render-film.mjs: --mode is film or preview'); process.exit(2); }
  return o;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const o = parse(process.argv.slice(2));
  const version = o.version || defaultVersion();
  const outDir = path.resolve(o.outDir || defaultOutDir(version));
  const capDir = path.resolve(o.capDir || path.join(outDir, 'cap'));
  const clips = clipCounts(capDir);
  const need = ['live', 'reader', 'shows', 'chat', 'imports', 'launcher'];
  const missing = need.filter((n) => !clips[n]);
  if (missing.length) { console.error(`render-film.mjs: no frames for clips ${missing.join(', ')} under ${capDir}/clips (run capture-sim.sh)`); process.exit(1); }
  const page = prepareFilmPage(outDir, o.fontsDir);
  const manifest = { capUrl: pathToFileURL(capDir).href, clips, simplex: simplexSvg({ fill: 'currentColor', halo: true, rim: true }) };
  const framesDir = path.join(outDir, `frames-${o.mode}`);
  fs.mkdirSync(framesDir, { recursive: true });
  const url = pathToFileURL(page).href + `?mode=${o.mode}`;
  const chromium = await loadChromium();
  const browser = await chromium.launch({ headless: true, args: ['--allow-file-access-from-files'], ...(process.env.CHROMIUM_PATH ? { executablePath: process.env.CHROMIUM_PATH } : {}) });
  const open = async (viewport) => {
    const ctx = await browser.newContext({ viewport, deviceScaleFactor: 1 });
    await ctx.addInitScript((m) => { window.__MANIFEST = m; }, manifest);
    const p = await ctx.newPage();
    p.on('pageerror', (e) => console.log('pageerror', e.message));
    await p.goto(url);
    await p.waitForFunction(() => window.FILM && window.seek);
    return { ctx, p };
  };
  const probe = await open({ width: 1080, height: 1920 });
  const film = await probe.p.evaluate(() => window.FILM);
  await probe.ctx.close();
  const from = o.from ? +o.from : 0, to = o.to ? +o.to : film.frames, workers = +o.workers;
  console.log(`${o.mode} ${film.width}x${film.height} @${film.fps} frames ${from}..${to} workers ${workers}`);
  let next = from, done = 0;
  const t0 = Date.now();
  const worker = async () => {
    const { ctx, p } = await open({ width: film.width, height: film.height });
    await p.evaluate(() => document.fonts.ready);
    for (;;) {
      const f = next++;
      if (f >= to) break;
      await p.evaluate((n) => window.seek(n), f);
      await p.screenshot({ path: path.join(framesDir, `f${String(f).padStart(5, '0')}.jpg`), type: 'jpeg', quality: 95 });
      if (++done % 100 === 0) console.log(`${done}/${to - from} ${((Date.now() - t0) / 1000).toFixed(0)}s`);
    }
    await ctx.close();
  };
  await Promise.all(Array.from({ length: workers }, worker));
  await browser.close();
  console.log(`done ${done} frames in ${((Date.now() - t0) / 1000).toFixed(0)}s -> ${framesDir}`);
}
