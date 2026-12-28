// Pure-Node smoke test for the store media pipeline: no Chromium, no ffmpeg, no network, nothing written inside the repository.
//   node mobile/store/media/test-panels.mjs
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { PANELS, THEME_CLASS, writePanels, fontsCss, defaultOutDir } from './panels.mjs';
import { SIMPLEX_STROKES, SIMPLEX_VIEWBOX, simplexSvg } from './simplex.mjs';
import { SIZES } from './sizes.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'store-media-test-'));
let n = 0;
const test = (name, fn) => { try { fn(); n++; console.log('ok   ' + name); } catch (e) { console.error('FAIL ' + name + '\n' + (e && e.stack || e)); process.exitCode = 1; } };

try {
  const capDir = path.join(tmp, 'cap'), outDir = path.join(tmp, 'out');
  const made = writePanels({ capDir, outDir, version: '9.9' });
  const html = Object.fromEntries(made.map((m) => [m.name, fs.readFileSync(m.file, 'utf8')]));

  test('eight panels with the planned names, in order', () => {
    assert.deepEqual(made.map((m) => path.basename(m.file)), [
      '01-play.html', '02-paper-sources.html', '03-themes.html', '04-shows.html', '05-chat-voice.html', '06-pip-reading.html', '07-imports.html', '08-simplex-computer.html']);
  });

  test('each panel is balanced, valid-looking HTML', () => {
    for (const [name, h] of Object.entries(html)) {
      assert.match(h, /^<!doctype html>/i, name);
      assert.match(h, /<html lang="en">/, name);
      assert.match(h, /<\/html>\s*$/, name);
      assert.equal((h.match(/<div\b/g) || []).length, (h.match(/<\/div>/g) || []).length, `${name}: div balance`);
      assert.equal((h.match(/<svg\b/g) || []).length, (h.match(/<\/svg>/g) || []).length, `${name}: svg balance`);
      assert.equal((h.match(/<h1\b/g) || []).length, 1, `${name}: one headline`);
      assert.ok(!/undefined|\[object Object\]|NaN/.test(h), `${name}: stray value`);
    }
  });

  test('each panel carries its Rothko or Gzhel class, and the planned look', () => {
    const want = { play: 'triad', 'paper-sources': 'daylight', themes: 'triad', shows: 'triad', 'chat-voice': 'daylight', 'pip-reading': 'gzhel', imports: 'triad', 'simplex-computer': 'daylight' };
    for (const [name, theme] of Object.entries(want)) {
      assert.match(html[name], new RegExp(`class="panel ${THEME_CLASS[theme]}"`), name);
      assert.match(html[name], new RegExp(`data-theme="${theme}"`), name);
    }
    assert.deepEqual(Object.values(THEME_CLASS).sort(), ['gzhel', 'rothko-daylight', 'rothko-triad']);
    const css = fs.readFileSync(path.join(HERE, 'base.css'), 'utf8');
    for (const c of ['.rothko-triad', '.rothko-daylight', '.gzhel']) assert.ok(css.includes(c), c);
    for (const hex of ['#5a1818', '#380e0e', '#57b8ad', '#e8c97a']) assert.ok(css.toLowerCase().includes(hex), hex);
  });

  test('store panels keep text intact and avoid universal entitlement or file claims', () => {
    for (const page of Object.values(html)) assert.doesNotMatch(page, /class="frag"|Import anything|of your own\./);
  });

  test('the Simplex mark is in every panel', () => {
    for (const [name, h] of Object.entries(html)) {
      assert.match(h, /<svg class="simplex" viewBox="0 0 512 512"/, name);
      assert.ok((h.match(/class="simplex-body"/g) || []).length >= 1, name);
    }
    assert.equal(SIMPLEX_STROKES.length, 6);
    assert.equal(SIMPLEX_VIEWBOX, '0 0 512 512');
    assert.equal((simplexSvg().match(/<path /g) || []).length, 12); // halo + body, six strokes each
  });

  test('every capture a panel names is referenced from that panel, under the cap dir', () => {
    for (const m of made) {
      assert.ok(m.panel.captures.length >= 1, m.name);
      for (const c of m.panel.captures) assert.ok(html[m.name].includes(`${path.join(capDir, c)}`.replace(/ /g, '%20')) || html[m.name].includes(encodeURI(path.join(capDir, c))), `${m.name} -> ${c}`);
    }
    const all = new Set(PANELS.flatMap((p) => p.captures));
    assert.ok(!all.has('pip.png'), 'reader capture must stand alone');
    for (const c of ['radio-stage.png', 'story-sources.png', 'theme-rothko-triad.png', 'theme-rothko-daylight.png', 'theme-gzhel.png', 'shows.png', 'chat-voice.png', 'reader-blocks.png', 'imports.png', 'launcher.png']) assert.ok(all.has(c), c);
  });

  test('capture names match what capture-sim.sh writes', () => {
    const sh = fs.readFileSync(path.join(HERE, 'capture-sim.sh'), 'utf8');
    for (const p of PANELS) for (const c of p.captures) assert.ok(sh.includes(c.replace(/\.png$/, '')), `capture-sim.sh never mentions ${c}`);
  });

  test('stylesheets and a fonts.css are written beside the panels; the system fonts are the default', () => {
    for (const f of ['base.css', 'panels.css', 'fonts.css']) assert.ok(fs.existsSync(path.join(outDir, 'html', f)), f);
    assert.match(fs.readFileSync(path.join(outDir, 'html', 'fonts.css'), 'utf8'), /system serif and sans/);
  });

  test('fonts load from --fonts-dir when present, and only the faces that exist', () => {
    const fonts = path.join(tmp, 'fonts');
    fs.mkdirSync(fonts);
    fs.writeFileSync(path.join(fonts, 'Newsreader.ttf'), '');
    const css = fontsCss(fonts);
    assert.match(css, /font-family: "Newsreader"/);
    assert.ok(!css.includes('Geist'));
  });

  test('no panel hard-codes a user path, and none embeds a binary', () => {
    for (const f of ['panels.mjs', 'render.mjs', 'render-film.mjs', 'film.html', 'base.css', 'panels.css', 'compose-video.sh', 'capture-sim.sh']) {
      const s = fs.readFileSync(path.join(HERE, f), 'utf8');
      assert.ok(!/\/Users\//.test(s), `${f} names /Users/`);
    }
    const big = fs.readdirSync(HERE, { recursive: true }).filter((f) => /\.(png|jpe?g|mp4|mov|wav|ttf|otf|woff2?)$/i.test(f));
    assert.deepEqual(big, []);
  });

  test('sizes are the five App Store sizes asc-release.py takes', () => {
    assert.deepEqual(Object.keys(SIZES), ['6.9in', '6.5in', '6.3in', '6.1in', '4.7in']);
    assert.deepEqual(SIZES['6.9in'], [1320, 2868]);
    const py = fs.readFileSync(path.join(HERE, '..', '..', 'scripts', 'asc-release.py'), 'utf8');
    for (const [k, [w, h]] of Object.entries(SIZES)) assert.ok(py.includes(`"${k}": {`) && py.includes(`(${w}, ${h})`), k);
  });

  test('the default output is under $HOME/.cache, never the repository', () => {
    const d = defaultOutDir('1.1');
    assert.ok(d.startsWith(path.join(process.env.HOME || os.homedir(), '.cache', 'autoradio-store-media')));
    assert.ok(!d.startsWith(path.resolve(HERE, '..', '..', '..')));
  });

  test('film timelines meet the video specs (preview 15-30 s, film 35-42 s) and use the planned clips', () => {
    const f = fs.readFileSync(path.join(HERE, 'film.html'), 'utf8');
    const dur = (name) => +new RegExp(`const ${name} = \\{\\s*w: \\d+, h: \\d+, dur: ([\\d.]+)`).exec(f)[1];
    assert.ok(dur('PREVIEW') >= 25 && dur('PREVIEW') <= 29.5, 'preview ' + dur('PREVIEW'));
    assert.ok(dur('FILM') >= 35 && dur('FILM') <= 42, 'film ' + dur('FILM'));
    for (const c of ['live', 'reader', 'shows', 'chat', 'imports', 'launcher']) assert.ok(f.includes(`clip: '${c}'`), c);
    for (const t of ['theme-rothko-triad', 'theme-rothko-daylight', 'theme-gzhel']) assert.ok(f.includes(t), t);
    const sh = fs.readFileSync(path.join(HERE, 'compose-video.sh'), 'utf8');
    assert.ok(sh.includes('autoradio-app-preview-886x1920.mp4') && sh.includes('autoradio-film-1080x1920.mp4'));
    assert.match(sh, /-c:a aac -b:a 256k -ac 2/);
    assert.match(sh, /-profile:v high/);
  });

  test('capture-sim.sh refuses to run without AR_SIM_NAME', () => {
    const r = spawnSync('sh', [path.join(HERE, 'capture-sim.sh')], { env: { PATH: process.env.PATH, HOME: tmp }, encoding: 'utf8' });
    assert.equal(r.status, 1);
    assert.match(r.stderr, /AR_SIM_NAME/);
  });
} finally {
  fs.rmSync(tmp, { recursive: true, force: true });
}
console.log(`${n} checks passed${process.exitCode ? ', with failures' : ''}`);
