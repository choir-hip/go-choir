// The landing page over the Exact app: one same-origin frame of /exact/, an Autoradio section on the landing page, Play and
// Pause through the app's own web-bridge hook, the frame growing to the window and shrinking back, joint history, a slow
// machine, and /exact/ answering 404. Rerunnable against a LOCAL build:
//   npx vite build in frontend/ and scripts/build-exact-web, served from one origin with public API reads (GET only, no
//   sign-in) and the voice files under /mesm-tts/ passed through from choir.news.
//
//   node scripts/proofs/exact-landing-embed.mjs [--shots DIR] [--skip-build]
//
// Sound is asserted by the frame's AudioContext state and clock and a started AudioBufferSourceNode. That proves the browser
// started and advanced the audio source; it does not prove that anyone heard it (no output device is inspected).
import { createRequire } from 'node:module';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:https';
import { tmpdir } from 'node:os';
import { dirname, extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';

const { chromium, webkit } = createRequire(new URL('../../frontend/package.json', import.meta.url))('@playwright/test');
const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '../..');
const UPSTREAM = 'https://choir.news';
const arguments_ = process.argv.slice(2);
const arg = (name, fallback = '') => { const i = arguments_.indexOf(name); return i >= 0 && arguments_[i + 1] ? arguments_[i + 1] : fallback; };
const SHOTS = resolve(arg('--shots', join(tmpdir(), 'exact-landing-embed-shots')));
const SKIP_BUILD = arguments_.includes('--skip-build');
const ONLY = arg('--only', '').split(',').filter(Boolean);
const failures = [];
const check = (condition, message) => {
  if (condition) console.log(`ok   ${message}`);
  else { failures.push(message); console.log(`FAIL ${message}`); }
};
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
mkdirSync(SHOTS, { recursive: true });

// ---- builds ---------------------------------------------------------------------------------------------------------

const work = mkdtempSync(join(tmpdir(), 'exact-landing-embed-proof.'));
const exactOut = resolve(arg('--exact', join(work, 'exact')));
const frontendDist = join(ROOT, 'frontend', 'dist');

// ---- one local origin: the landing, /exact/, public reads and voice files ------------------------------------------

const PUBLIC_PATHS = new Set([
  '/api/platform/publications/front', '/api/platform/publications/ask', '/api/platform/publications/resolve',
  '/api/platform/publications/related', '/api/platform/podcast-clips', '/api/platform/podcast-feeds', '/api/platform/podcast-popular',
  '/api/platform/takes',
]);
const PUBLIC_PREFIXES = ['/api/platform/images/', '/api/platform/distribution/cards/'];
const isPublic = (path) => PUBLIC_PATHS.has(path) || PUBLIC_PREFIXES.some((prefix) => path.startsWith(prefix));
const MIME = {
  '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8', '.json': 'application/json; charset=utf-8', '.wasm': 'application/wasm',
  '.png': 'image/png', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg', '.webp': 'image/webp', '.svg': 'image/svg+xml',
  '.ico': 'image/x-icon', '.woff2': 'font/woff2', '.txt': 'text/plain; charset=utf-8', '.md': 'text/markdown; charset=utf-8',
  '.map': 'application/json; charset=utf-8', '.pdf': 'application/pdf',
};
const GZIP_EXT = new Set(['.html', '.js', '.mjs', '.css', '.json', '.svg', '.txt', '.md']);
const voiceCache = new Map();
const apiCache = new Map();

function send(res, status, headers, body) {
  res.writeHead(status, headers);
  res.end(body);
}

async function upstreamGet(pathWithQuery, cache, kind) {
  if (cache && cache.has(pathWithQuery)) return cache.get(pathWithQuery);
  const response = await fetch(UPSTREAM + pathWithQuery, { method: 'GET', headers: { accept: '*/*', 'user-agent': 'exact-landing-embed-proof' }, redirect: 'manual' });
  const body = Buffer.from(await response.arrayBuffer());
  const entry = { status: response.status, type: response.headers.get('content-type') || 'application/octet-stream', body };
  if (cache) cache.set(pathWithQuery, entry);
  return entry;
}

// The Exact app's compiled grants allow `net.fetch https:` only; a local origin is served over TLS with a
// one-day self-signed certificate, accepted by the test browser (ignoreHTTPSErrors), so the same /exact/ build runs.
const keyPath = join(work, 'localhost.key');
const certPath = join(work, 'localhost.crt');
const openssl = spawnSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', keyPath, '-out', certPath, '-days', '1', '-subj', '/CN=127.0.0.1', '-addext', 'subjectAltName=IP:127.0.0.1'], { encoding: 'utf8' });
if (openssl.status !== 0) { console.error(openssl.stdout, openssl.stderr); throw new Error('openssl could not make the local proof certificate'); }
const server = createServer({ key: readFileSync(keyPath), cert: readFileSync(certPath) }, async (req, res) => {
  try {
    const url = new URL(req.url, 'https://127.0.0.1');
    const path = decodeURIComponent(url.pathname);
    if (req.method !== 'GET' && req.method !== 'HEAD') return send(res, 405, { allow: 'GET', 'content-type': 'text/plain' }, 'only GET');
    if (path === '/auth/session') return send(res, 401, { 'content-type': 'application/json', 'cache-control': 'no-store' }, '{"authenticated":false}');
    if (path.startsWith('/auth/')) return send(res, 404, { 'content-type': 'application/json' }, '{"error":"not signed in"}');
    if (path.startsWith('/api/')) {
      if (!isPublic(path)) return send(res, 403, { 'content-type': 'text/plain' }, 'not a public read');
      const entry = await upstreamGet(path + url.search, apiCache, 'api');
      return send(res, entry.status, { 'content-type': entry.type, 'cache-control': 'no-store' }, entry.body);
    }
    if (path.startsWith('/mesm-tts/')) {
      if (path.includes('..')) return send(res, 400, { 'content-type': 'text/plain' }, 'bad path');
      const entry = await upstreamGet(path, voiceCache, 'voice');
      const headers = { 'content-type': entry.type, 'cache-control': 'no-store' };
      return send(res, entry.status, headers, entry.body);
    }
    let file;
    if (path === '/exact' || path.startsWith('/exact/')) {
      const rel = path.slice('/exact'.length).replace(/^\/+/, '');
      const candidate = resolve(exactOut, rel || 'index.html');
      if (candidate === exactOut || candidate.startsWith(exactOut + '/')) {
        if (existsSync(candidate) && statSync(candidate).isFile()) file = candidate;
        else if (!extname(rel)) file = join(exactOut, 'index.html');
      }
      if (!file) return send(res, 404, { 'content-type': 'text/plain; charset=utf-8' }, 'not found');
    } else {
      const rel = path.replace(/^\/+/, '');
      const candidate = resolve(frontendDist, rel || 'index.html');
      if (candidate === frontendDist || candidate.startsWith(frontendDist + '/')) {
        if (existsSync(candidate) && statSync(candidate).isFile()) file = candidate;
        else if (!extname(rel)) file = join(frontendDist, 'index.html');
      }
      if (!file) return send(res, 404, { 'content-type': 'text/plain; charset=utf-8' }, 'not found');
    }
    const ext = extname(file).toLowerCase();
    let body = readFileSync(file);
    const contentType = MIME[ext] || 'application/octet-stream';
    const headers = { 'content-type': contentType, 'cache-control': 'no-store' };
    if (GZIP_EXT.has(ext) && /gzip/.test(String(req.headers['accept-encoding'] || ''))) {
      body = gzipSync(body);
      headers['content-encoding'] = 'gzip';
      headers['vary'] = 'Accept-Encoding';
    }
    headers['content-length'] = String(body.length);
    res.writeHead(200, headers);
    if (req.method !== 'HEAD') res.end(body); else res.end();
  } catch (error) {
    send(res, 502, { 'content-type': 'text/plain; charset=utf-8' }, `proof server: ${error.message}`);
  }
});
await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
const ORIGIN = `https://127.0.0.1:${server.address().port}`;
if (!SKIP_BUILD) {
  console.log(`proof: building the landing (vite) and /exact/ (scripts/build-exact-web --local ${ORIGIN} --base /exact/)`);
  const vite = spawnSync('npx', ['vite', 'build'], { cwd: join(ROOT, 'frontend'), encoding: 'utf8', env: { ...process.env } });
  if (vite.status !== 0) { console.error(vite.stdout, vite.stderr); throw new Error('vite build failed'); }
  const exact = spawnSync(join(ROOT, 'scripts', 'build-exact-web'), ['--out', exactOut, '--local', ORIGIN, '--base', '/exact/'], { encoding: 'utf8', env: { ...process.env } });
  if (exact.status !== 0) { console.error(exact.stdout, exact.stderr); throw new Error('build-exact-web failed'); }
}
if (!existsSync(join(frontendDist, 'index.html'))) throw new Error('frontend/dist has no index.html (run without --skip-build)');
if (!existsSync(join(exactOut, 'index.html'))) throw new Error('no /exact/ build (run without --skip-build)');
console.log(`proof: serving ${ORIGIN} (landing dist + /exact/ + public choir.news GETs + /mesm-tts/)`);

// ---- browser helpers -------------------------------------------------------------------------------------------------

const spy = () => {
  window.__audio = { contexts: [], starts: 0 };
  for (const name of ['AudioContext', 'webkitAudioContext']) {
    const Orig = window[name];
    if (typeof Orig !== 'function') continue;
    const Wrapped = class extends Orig {
      constructor(...args) {
        super(...args);
        window.__audio.contexts.push(this);
      }
    };
    window[name] = Wrapped;
  }
  if (typeof AudioBufferSourceNode === 'function') {
    const start = AudioBufferSourceNode.prototype.start;
    AudioBufferSourceNode.prototype.start = function (...args) {
      window.__audio.starts += 1;
      return start.apply(this, args);
    };
  }
};

async function newContext(browser, width, height, { slow = false } = {}) {
  const context = await browser.newContext({ viewport: { width, height }, ignoreHTTPSErrors: true });
  await context.addInitScript(spy);
  if (slow) {
    await context.addInitScript(() => {
      try { Object.defineProperty(Navigator.prototype, 'deviceMemory', { configurable: true, get: () => 4 }); } catch {}
    });
  }
  return context;
}

async function waitFront(page, timeout = 30000) {
  await page.waitForSelector('[data-landing-masthead]', { timeout });
  await page.waitForFunction(() => !!document.querySelector('[data-landing-lead]') || !!document.querySelector('[data-landing-empty]'), { timeout });
}

async function waitFrontStories(page, timeout = 30000) {
  await page.waitForSelector('[data-landing-lead]', { timeout });
  const text = await page.locator('[data-landing-edition]').innerText();
  if (/Nothing on the front page yet/i.test(text)) throw new Error('front stories did not load');
}

async function exactFrame(page, timeout = 30000) {
  const handle = await page.waitForSelector('[data-landing-exact-frame]', { timeout });
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const frame = await handle.contentFrame();
    if (frame) {
      try { if (new URL(frame.url()).pathname.startsWith('/exact')) return frame; } catch {}
    }
    await sleep(100);
  }
  throw new Error('no /exact/ frame document');
}

async function waitAppReady(page, timeout = 45000) {
  const frame = await exactFrame(page, timeout);
  await frame.waitForSelector('[data-testid="bar-play"]', { timeout });
  return frame;
}

async function audioState(frame) {
  return frame.evaluate(() => {
    const a = window.__audio || { contexts: [], starts: 0 };
    const contexts = (a.contexts || []).map((c) => ({ state: c.state, time: c.currentTime }));
    return { contexts, starts: a.starts || 0, maxTime: Math.max(0, ...contexts.map((c) => c.time)) };
  });
}

async function soundStarted(page, frame, timeout = 40000) {
  const deadline = Date.now() + timeout;
  let first = null;
  while (Date.now() < deadline) {
    const state = await audioState(frame);
    if (state.starts > 0 && state.maxTime > 0.05) {
      if (!first) first = state;
      else if (state.maxTime > first.maxTime + 0.25) return state;
    }
    await sleep(400);
  }
  throw new Error(`sound did not start (last ${JSON.stringify(await audioState(frame))})`);
}

async function soundClockRunsOn(page, frame, label) {
  const a = await audioState(frame);
  await sleep(900);
  const b = await audioState(frame);
  check(b.starts >= 1, `${label}: a source was started (${b.starts})`);
  check(b.maxTime > a.maxTime + 0.25, `${label}: AudioContext clock ran ${a.maxTime.toFixed(2)} -> ${b.maxTime.toFixed(2)} (does not prove anyone heard it)`);
}

async function firstLoadBytes(page) {
  return page.evaluate(() => {
    const nav = performance.getEntriesByType('navigation')[0];
    const resources = performance.getEntriesByType('resource');
    const sum = (list) => list.reduce((total, entry) => total + (entry.transferSize || entry.encodedBodySize || 0), 0);
    return {
      nav: nav ? (nav.transferSize || nav.encodedBodySize || 0) : 0,
      resources: sum(resources),
      total: (nav ? (nav.transferSize || nav.encodedBodySize || 0) : 0) + sum(resources),
      count: resources.length + 1,
      bytes: resources.map((entry) => ({ name: entry.name, transfer: entry.transferSize || 0, encoded: entry.encodedBodySize || 0 })),
    };
  });
}

async function scrollAutoradioJustIntoView(page) {
  await page.evaluate(() => {
    const scroller = document.querySelector('[data-public-landing]');
    const section = document.querySelector('[data-landing-autoradio]');
    if (!scroller || !section) return;
    const box = section.getBoundingClientRect();
    const root = scroller.getBoundingClientRect();
    scroller.scrollTop += box.bottom - root.bottom + 12;
  });
}

async function shot(page, name, locator) {
  const path = join(SHOTS, name);
  if (locator) await locator.screenshot({ path });
  else await page.screenshot({ path });
  return path;
}

// ---- live page before (the deployed landing, for the byte comparison and a visual reference) ----------------------

let liveBytes = null;
try {
  const browser = await chromium.launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  await page.goto('https://choir.news/', { waitUntil: 'domcontentloaded', timeout: 45000 });
  await page.waitForSelector('[data-landing-masthead]', { timeout: 30000 });
  await page.waitForFunction(() => !!document.querySelector('[data-landing-lead]') || !!document.querySelector('[data-landing-empty]'), { timeout: 30000 });
  await sleep(1200);
  liveBytes = await firstLoadBytes(page);
  await shot(page, 'live-choir-news-1440.png');
  console.log(`proof: live choir.news first load before: ${liveBytes.total} transfer bytes, ${liveBytes.count} requests; screenshot ${join(SHOTS, 'live-choir-news-1440.png')}`);
  await browser.close();
} catch (error) {
  console.log(`proof: live choir.news before-run skipped (${String(error).slice(0, 160)})`);
}

// ---- scenarios -------------------------------------------------------------------------------------------------------

const CONFIGS = [
  ['chromium', chromium, 1440, 900],
  ['webkit', webkit, 1440, 900],
  ['chromium-phone', chromium, 390, 844],
  ['webkit-phone', webkit, 390, 844],
];
const afterBytes = {};

for (const [name, type, width, height] of CONFIGS.filter(([n]) => !ONLY.length || ONLY.includes(n))) {
  console.log(`\n=== ${name} (${width}x${height}) ===`);
  const browser = await type.launch(name.startsWith('chromium') ? { args: ['--autoplay-policy=document-user-activation-required'] } : {});
  try {
    // 1. First load: nothing under /exact/, bytes, screenshot.
    {
      const context = await newContext(browser, width, height);
      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', (error) => errors.push(error.message));
      const exactRequests = [];
      page.on('request', (request) => {
        try {
          const u = new URL(request.url());
          if (u.pathname === '/exact' || u.pathname.startsWith('/exact/')) exactRequests.push(request.url());
        } catch {}
      });
      await page.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' });
      await waitFrontStories(page);
      await sleep(1200);
      const bytes = await firstLoadBytes(page);
      afterBytes[name] = bytes;
      const frames = await page.locator('[data-landing-exact-frame]').count();
      const waitText = (await page.locator('.pl-frame-wait').innerText().catch(() => '')).trim();
      const editionText = await page.locator('[data-landing-edition]').innerText();
      check(exactRequests.length === 0, `${name}: first load requested nothing under /exact/ (${exactRequests.length})`);
      check(frames === 0, `${name}: no frame was created on first load (${frames})`);
      check(waitText === 'The interactive desktop loads here.', `${name}: unrequested desktop placeholder is honest (${JSON.stringify(waitText)})`);
      check(!/Nothing on the front page yet/i.test(editionText), `${name}: front stories loaded before desktop screenshot`);
      check(errors.length === 0, `${name}: no page errors on first load (${errors.join('; ')})`);
      console.log(`     first load after: ${bytes.total} transfer bytes, ${bytes.count} requests`);
      const play = await page.locator('[data-landing-autoradio-play]').boundingBox();
      const edition = await page.locator('[data-landing-edition]').boundingBox();
      check(play && edition && play.y >= 0 && play.y + play.height <= Math.min(height, edition.y),
        name + ': Play is visible above the edition');
      check(await page.locator('[data-landing-hero]').count() === 0, name + ': no department explainer');
      await page.locator('[data-landing-autoradio]').scrollIntoViewIfNeeded();
      await sleep(200);
      await shot(page, `${name}-landing-autoradio.png`, page.locator('[data-landing-autoradio]'));
      await page.locator('[data-landing-desktop]').scrollIntoViewIfNeeded();
      await exactFrame(page).then((f) => f.waitForSelector('[data-testid^="paper-story-"]', { timeout: 10000 })).catch(() => {});
      await sleep(300);
      await shot(page, `${name}-landing-desktop.png`);
      await context.close();
    }

    // 2. Play by one press after the app is ready; Pause; grow with Open Autoradio; audio runs on; Back restores; only one frame.
    {
      const context = await newContext(browser, width, height);
      let proofContext = context;
      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', (error) => errors.push(error.message));
      await page.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' });
      await waitFront(page);
      // Bring the frame near the view first (capable machine), so the app is ready before the press.
      await page.locator('[data-landing-desktop]').scrollIntoViewIfNeeded();
      const frame = await waitAppReady(page);
      check((await page.locator('[data-landing-exact-frame]').count()) === 1, `${name}: one /exact/ frame after nearing the desktop`);
      const story = await page.locator('[data-landing-autoradio-story]').innerText().catch(() => '');
      check(/Up first/i.test(story) && story.trim().length > 10, `${name}: the Autoradio section names the story it would play first (${JSON.stringify(story.trim().slice(0, 80))})`);
      await page.locator('[data-landing-autoradio-play]').click();
      const started = await soundStarted(page, frame);
      check(started.starts >= 1, `${name}: Play by one press after ready started a source (${started.starts})`);
      await page.waitForFunction(() => {
        const status = document.querySelector('[data-landing-autoradio-status]')?.textContent || '';
        const state = document.querySelector('[data-landing-autoradio-play]')?.getAttribute('data-state') || '';
        return /Playing · .+/.test(status) && state === 'playing';
      }, { timeout: 30000 });
      const playingStatus = (await page.locator('[data-landing-autoradio-status]').innerText()).trim();
      check(/Playing · .+/.test(playingStatus), `${name}: status shows playing with the title (${JSON.stringify(playingStatus)})`);
      check((await page.locator('[data-landing-autoradio-play]').textContent()).trim().toLowerCase() === 'pause', `${name}: the button says Pause while playing`);
      // Pause from the page.
      await page.locator('[data-landing-autoradio-play]').click();
      await page.waitForFunction(() => document.querySelector('[data-landing-autoradio-play]')?.getAttribute('data-state') === 'paused', { timeout: 10000 }).catch(() => {});
      const pausedText = (await page.locator('[data-landing-autoradio-status]').innerText()).trim();
      check(pausedText === 'Paused', `${name}: Pause from the page leaves the status Paused (${JSON.stringify(pausedText)})`);
      // Play again to test the audio clock through growing and shrinking.
      await page.locator('[data-landing-autoradio-play]').click();
      await soundStarted(page, frame);
      await soundClockRunsOn(page, frame, `${name} before grow`);
      await page.evaluate(() => { window.__landingFrame = document.querySelector('[data-landing-exact-frame]'); });
      // Grow with Open Autoradio.
      const opener = page.locator('[data-landing-open-autoradio]');
      await opener.scrollIntoViewIfNeeded();
      const beforeGrow = await page.locator('[data-landing-exact-frame]').boundingBox();
      await page.evaluate(() => {
        window.__scrollAtOpen = null;
        document.querySelector('[data-landing-open-autoradio]')?.addEventListener('click', () => {
          window.__scrollAtOpen = document.querySelector('[data-public-landing]')?.scrollTop ?? null;
        }, { capture: true, once: true });
      });
      await opener.click();
      await page.waitForFunction(() => {
        const frameEl = document.querySelector('[data-landing-frame]');
        const pl = document.querySelector('[data-public-landing]');
        const back = document.querySelector('[data-landing-exit-app]');
        return !!frameEl?.classList.contains('is-grown') && !!pl?.classList.contains('pl-app-open') && !!back;
      }, { timeout: 10000 });
      const openUrl = new URL(page.url());
      check(openUrl.pathname === '/exact/' && openUrl.search === '', `${name}: Open Autoradio pushed /exact/ (${page.url()})`);
      await frame.waitForSelector('[data-testid="radio-page"]', { timeout: 10000 }).catch(() => {});
      await sleep(450);
      const radioInFront = await frame.evaluate(() => {
        const title = document.querySelector('[data-testid="radio-title"]');
        if (!title) return false;
        const r = title.getBoundingClientRect();
        if (r.width < 10 || r.height < 10) return false;
        const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
        return !!hit && (hit === title || title.contains(hit));
      });
      const phonePaperGone = width >= 700 || (await frame.locator('[data-testid="paper-content"]').count()) === 0;
      check(radioInFront && phonePaperGone, `${name}: Open Autoradio shows Autoradio in front, not Autopaper (inFront=${radioInFront}, phonePaperGone=${phonePaperGone})`);
      const containerBox = await page.locator('[data-landing-frame]').boundingBox();
      const barBox = await page.locator('[data-landing-app-bar]').boundingBox();
      const grownBox = await page.locator('[data-landing-exact-frame]').boundingBox();
      check(!!containerBox && Math.abs(containerBox.width - width) <= 2 && Math.abs(containerBox.height - height) <= 2, `${name}: the grown container fills the window (${JSON.stringify(containerBox)})`);
      const barBottom = barBox ? barBox.y + barBox.height : undefined;
      check(!!barBox && !!grownBox && barBottom <= grownBox.y + 1, `${name}: the Back strip sits above the frame without overlap (bar.bottom=${barBottom?.toFixed(1)}, iframe.top=${grownBox?.y?.toFixed(1)})`);
      check(!!barBox && !!grownBox && Math.abs(grownBox.width - width) <= 2 && Math.abs(grownBox.height - (height - barBox.height)) <= 2, `${name}: the frame fills the window below the Back strip (${JSON.stringify(grownBox)})`);
      check(await page.evaluate(() => {
        const now = document.querySelector('[data-landing-exact-frame]');
        return now === window.__landingFrame && document.querySelectorAll('[data-landing-exact-frame]').length === 1;
      }), `${name}: the same single frame node grew (never moved/reloaded)`);
      check(await page.evaluate(() => {
        const sheet = document.querySelector('[data-public-landing] .pl-sheet');
        return !!sheet && sheet.hasAttribute('inert');
      }), `${name}: the page behind is inert`);
      const focusInFrame = await page.evaluate(() => {
        const frameEl = document.querySelector('[data-landing-exact-frame]');
        if (!frameEl) return false;
        if (document.activeElement === frameEl) return true;
        try { return document.activeElement === frameEl.contentWindow || frameEl.contentDocument?.hasFocus?.() === true; } catch { return false; }
      });
      check(focusInFrame, `${name}: focus moved into the frame`);
      const backButton = page.locator('[data-landing-exit-app]');
      const backBox = await backButton.boundingBox();
      const backOnTop = await page.evaluate(() => {
        const button = document.querySelector('[data-landing-exit-app]');
        if (!button) return false;
        const r = button.getBoundingClientRect();
        if (r.width < 40 || r.height < 20 || r.left < 0 || r.top < 0 || r.right > innerWidth || r.bottom > innerHeight) return false;
        const hit = document.elementFromPoint(r.left + Math.min(r.width / 2, 40), r.top + r.height / 2);
        return hit === button || button.contains(hit);
      });
      check(!!backBox && backOnTop, `${name}: the Back to front page control is visible over the frame (${JSON.stringify(backBox)})`);
      await shot(page, `${name}-landing-grown.png`);
      await soundClockRunsOn(page, frame, `${name} across grow`);
      // Back to front page control.
      await page.locator('[data-landing-exit-app]').click();
      await page.waitForFunction(() => !document.querySelector('[data-public-landing]')?.classList.contains('pl-app-open'), { timeout: 10000 });
      check(new URL(page.url()).pathname === '/', `${name}: Back to front page returned to / (${page.url()})`);
      check(await page.locator('[data-landing-frame-shield]').count() === 1, `${name}: shrinking re-armed the wheel shield (frameActivated reset)`);
      await sleep(300);
      const shrunkBox = await page.locator('[data-landing-exact-frame]').boundingBox();
      check(!!shrunkBox && beforeGrow && Math.abs(shrunkBox.width - beforeGrow.width) <= 4 && Math.abs(shrunkBox.height - beforeGrow.height) <= 4, `${name}: shrinking restored the frame's place (${JSON.stringify(shrunkBox)} vs ${JSON.stringify(beforeGrow)})`);
      const afterShrinkScroll = await page.evaluate(() => document.querySelector('[data-public-landing]').scrollTop);
      const expectedScroll = await page.evaluate(() => window.__scrollAtOpen);
      check(typeof expectedScroll === 'number' && Math.abs(afterShrinkScroll - expectedScroll) <= 2, `${name}: shrinking restored the scroll (${expectedScroll} -> ${afterShrinkScroll})`);
      check(await page.evaluate(() => document.activeElement === document.querySelector('[data-landing-open-autoradio]')), `${name}: shrinking restored focus to the opener`);
      check(await page.evaluate(() => !document.querySelector('[data-public-landing] .pl-sheet')?.hasAttribute('inert')), `${name}: the page behind is no longer inert`);
      await soundClockRunsOn(page, frame, `${name} across shrink`);
      // Open the desktop grows the same frame too, navigated to Autopaper.
      await page.locator('[data-landing-desktop]').scrollIntoViewIfNeeded();
      await page.locator('[data-landing-open-desktop]').click();
      await page.waitForFunction(() => !!document.querySelector('[data-landing-frame]')?.classList.contains('is-grown'), { timeout: 10000 });
      check(new URL(page.url()).search === '?page=paper/front', `${name}: Open the desktop pushed Autopaper address (${page.url()})`);
      await frame.waitForSelector('[data-testid="paper-content"]', { timeout: 15000 });
      check(true, `${name}: Open the desktop shows Autopaper`);
      check(await page.evaluate(() => document.querySelector('[data-landing-exact-frame]') === window.__landingFrame && document.querySelectorAll('[data-landing-exact-frame]').length === 1), `${name}: Open the desktop grew the same one frame`);
      await page.locator('[data-landing-exit-app]').click();
      await page.waitForFunction(() => !document.querySelector('[data-landing-frame]')?.classList.contains('is-grown'), { timeout: 10000 });
      // Browser Back and Forward over the grow entry.
      await page.locator('[data-landing-open-autoradio]').click();
      await page.waitForFunction(() => !!document.querySelector('[data-landing-frame]')?.classList.contains('is-grown'), { timeout: 10000 });
      await page.evaluate(() => history.back());
      await page.waitForFunction(() => !document.querySelector('[data-landing-frame]')?.classList.contains('is-grown'), { timeout: 10000 });
      check(new URL(page.url()).pathname === '/', `${name}: browser Back shrank the frame and returned to /`);
      await page.evaluate(() => history.forward());
      await page.waitForFunction(() => !!document.querySelector('[data-landing-frame]')?.classList.contains('is-grown'), { timeout: 10000 });
      check(new URL(page.url()).pathname.startsWith('/exact/'), `${name}: browser Forward grew it again at the app's address (${page.url()})`);
      // The app inside writes its own history entries; the two histories meet in joint session history.
      await frame.evaluate(() => { window.choirWeb.push('/exact/?page=settings'); });
      await sleep(200);
      await page.evaluate(() => history.back());
      await sleep(300);
      check(await page.evaluate(() => !!document.querySelector('[data-landing-frame]')?.classList.contains('is-grown')), `${name}: Back through an app-written entry stays grown`);
      await page.evaluate(() => history.back());
      await page.waitForFunction(() => !document.querySelector('[data-landing-frame]')?.classList.contains('is-grown'), { timeout: 10000 });
      check(new URL(page.url()).pathname === '/', `${name}: the next Back leaves the app to the front page`);
      // Back to front page button steps via popstate through app-written entries without overshooting off origin.
      await page.locator('[data-landing-open-autoradio]').click();
      await page.waitForFunction(() => !!document.querySelector('[data-landing-frame]')?.classList.contains('is-grown'), { timeout: 10000 });
      await frame.evaluate(() => { window.choirWeb.push('/exact/?page=settings'); });
      await sleep(150);
      await page.locator('[data-landing-exit-app]').click();
      await page.waitForFunction(() => !document.querySelector('[data-landing-frame]')?.classList.contains('is-grown'), { timeout: 10000 });
      check(new URL(page.url()).origin === ORIGIN && new URL(page.url()).pathname === '/', `${name}: Back strip stepped through app entry cleanly to / (${page.url()})`);
      // Reload at the app's address opens /exact/ alone.
      await page.locator('[data-landing-open-autoradio]').click();
      await page.waitForFunction(() => new URL(location.href).pathname.startsWith('/exact/'), { timeout: 10000 });
      await sleep(200);
      const appUrl = page.url();
      check(new URL(appUrl).pathname.startsWith('/exact/'), `${name}: at the app's address before reload (${appUrl})`);
      await page.reload({ waitUntil: 'domcontentloaded', timeout: 45000 });
      await page.waitForSelector('[data-testid="bar-play"]', { timeout: 45000 });
      check((await page.locator('[data-public-landing]').count()) === 0, `${name}: a reload at the app's address opens /exact/ alone`);
      check(errors.length === 0, `${name}: no page errors in the main journey (${errors.join('; ')})`);
      await context.close();
    }

    // 3. Play by one press before the app is ready: the wish is kept and run once; if sound is refused, the button says press once more.
    {
      const context = await newContext(browser, width, height);
      const page = await context.newPage();
      // Hold /exact/'s document past the browser's transient activation window so the kept wish is an old press.
      let held = false;
      await page.route((url) => { const p = new URL(url).pathname; return p === '/exact' || p === '/exact/'; }, async (route) => {
        if (!held) { held = true; await sleep(6000); }
        await route.continue();
      });
      await page.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' });
      await waitFront(page);
      const exactRequests = [];
      let watching = false;
      page.on('request', (request) => { if (watching && request.url().includes('/exact')) exactRequests.push(request.url()); });
      watching = true;
      // Press Play before the frame exists.
      await page.locator('[data-landing-autoradio-play]').click();
      const frame = await waitAppReady(page);
      check((await page.locator('[data-landing-exact-frame]').count()) === 1, `${name}: Play before ready created one frame`);
      // The wish runs once ready; either sound starts, or the button plainly says to press once more.
      let promptShown = false;
      try {
        await page.waitForFunction(() => /Press once more/.test(document.querySelector('[data-landing-autoradio-play]')?.textContent || ''), { timeout: 10000 });
        promptShown = true;
      } catch {}
      const label = (await page.locator('[data-landing-autoradio-play]').textContent()).trim();
      if (promptShown) {
        const status = (await page.locator('[data-landing-autoradio-status]').textContent()).trim();
        check(label === 'Press once more to play', `${name}: a too-old press says in the button to press once more (${JSON.stringify(label)})`);
        check(/Press once more to start sound/.test(status), `${name}: the line says why to press once more (${JSON.stringify(status)})`);
        await page.locator('[data-landing-autoradio-play]').click();
        await soundStarted(page, frame);
        check(true, `${name}: the second press started the sound`);
        console.log('     late press: prompted to press once more, then the second press started sound');
      } else {
        // Some browsers kept the activation: the kept wish started sound by one press.
        await soundStarted(page, frame, 20000);
        check(true, `${name}: the kept wish started sound by one press before ready (${JSON.stringify(label)})`);
        console.log('     late press: the kept wish started sound on one press (browser kept the activation)');
      }
      await context.close();
    }

    // 4. Slow machine: near Autoradio loads nothing; a press or reaching the desktop section itself creates the frame.
    {
      const context = await newContext(browser, width, height, { slow: true });
      const page = await context.newPage();
      await page.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' });
      await waitFront(page);
      check(await page.evaluate(() => document.documentElement.hasAttribute('data-slow')), `${name}: slow machine is marked data-slow`);
      await scrollAutoradioJustIntoView(page);
      await sleep(900);
      check((await page.locator('[data-landing-exact-frame]').count()) === 0, `${name}: slow machine does not create the frame near Autoradio`);
      await page.locator('[data-landing-autoradio-play]').click();
      await page.waitForSelector('[data-landing-exact-frame]', { timeout: 10000 });
      check((await page.locator('[data-landing-exact-frame]').count()) === 1, `${name}: slow machine creates the frame on Play`);
      await context.close();
      const context2 = await newContext(browser, width, height, { slow: true });
      const page2 = await context2.newPage();
      await page2.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' });
      await waitFront(page2);
      await scrollAutoradioJustIntoView(page2);
      await sleep(400);
      check((await page2.locator('[data-landing-exact-frame]').count()) === 0, `${name}: slow machine still has no frame before reaching the desktop`);
      await page2.locator('[data-landing-desktop]').scrollIntoViewIfNeeded();
      await page2.waitForSelector('[data-landing-exact-frame]', { timeout: 10000 });
      check((await page2.locator('[data-landing-exact-frame]').count()) === 1, `${name}: slow machine creates the frame when the desktop section itself is reached`);
      await context2.close();
    }

    // 5. /exact/ answering 404: one line with a link, the landing page unharmed.
    {
      const context = await newContext(browser, width, height);
      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', (error) => errors.push(error.message));
      await page.route((url) => new URL(url).pathname === '/exact' || new URL(url).pathname.startsWith('/exact/'), (route) =>
        route.fulfill({ status: 404, contentType: 'text/html; charset=utf-8', body: '<!doctype html><title>Not found</title><h1>Not found</h1>' }));
      await page.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' });
      await waitFront(page);
      await page.locator('[data-landing-autoradio-play]').click();
      await page.waitForFunction(() => /could not open here/.test(document.querySelector('[data-landing-autoradio-status]')?.textContent || ''), { timeout: 15000 });
      const errorText = (await page.locator('[data-landing-autoradio-status]').innerText()).trim();
      const link = await page.locator('[data-landing-autoradio-status] a').getAttribute('href');
      check(/could not open here/i.test(errorText) && link === '/exact/', `${name}: 404 says so in one line with a link (${JSON.stringify(errorText)}, ${link})`);
      await page.waitForFunction(() => /could not open here/.test(document.querySelector('[data-landing-frame-error]')?.textContent || ''), { timeout: 10000 }).catch(() => {});
      check(await page.locator('[data-landing-frame-error] a').count() === 1, `${name}: the desktop frame also says so with a link`);
      check(await page.locator('[data-landing-frame-error] [data-landing-frame-retry]').count() === 1, `${name}: the desktop frame error offers Retry`);
      await shot(page, `${name}-landing-404.png`, page.locator('[data-landing-autoradio]'));
      check(await page.locator('[data-landing-edition]').count() === 1 && await page.locator('[data-landing-lead]').count() === 1, `${name}: the landing edition is unharmed by the 404`);
      check(errors.length === 0, `${name}: no page errors on the 404 (${errors.join('; ')})`);
      await context.close();
    }

    // 6. Grown 404 keeps the Back strip reachable; older /exact/ without choirWeb.press stays openable.
    {
      const context = await newContext(browser, width, height);
      const page = await context.newPage();
      await page.route((url) => new URL(url).pathname === '/exact' || new URL(url).pathname.startsWith('/exact/'), async (route) => {
        await sleep(300);
        await route.fulfill({ status: 404, contentType: 'text/html; charset=utf-8', body: '<!doctype html><title>Not found</title><h1>Not found</h1>' });
      });
      await page.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' });
      await waitFront(page);
      await page.locator('[data-landing-open-autoradio]').click();
      await page.waitForFunction(() => !!document.querySelector('[data-landing-frame-error]'), { timeout: 10000 });
      check(await page.locator('[data-landing-app-bar]').isVisible() && await page.locator('[data-landing-exit-app]').isVisible(), `${name}: grown failed frame keeps Back strip visible`);
      await page.locator('[data-landing-exit-app]').click();
      await page.waitForFunction(() => !document.querySelector('[data-public-landing]')?.classList.contains('pl-app-open'), { timeout: 10000 });
      check(new URL(page.url()).pathname === '/', `${name}: Back strip exits a grown failed frame to /`);
      await context.close();

      const oldContext = await newContext(browser, width, height);
      const oldPage = await oldContext.newPage();
      await oldPage.route((url) => { const p = new URL(url).pathname; return p === '/exact' || p === '/exact/'; }, async (route) => {
        const response = await route.fetch();
        const orig = await response.text();
        const html = orig.replace(/press:\(id\)=>\{.*?\},embed:null/, 'embed:null');
        if (html === orig) throw new Error('could not strip press hook from /exact/ html');
        const headers = { ...response.headers() };
        delete headers['content-encoding'];
        delete headers['content-length'];
        await route.fulfill({ status: response.status(), headers, body: html });
      });
      await oldPage.goto(ORIGIN + '/', { waitUntil: 'domcontentloaded' });
      await waitFront(oldPage);
      await oldPage.locator('[data-landing-desktop]').scrollIntoViewIfNeeded();
      await waitAppReady(oldPage);
      await oldPage.locator('[data-landing-autoradio-play]').click();
      await oldPage.waitForSelector('[data-landing-autoradio-no-hook]', { timeout: 5000 });
      const noHook = (await oldPage.locator('[data-landing-autoradio-no-hook]').innerText()).trim();
      check(noHook === 'Open Autoradio to listen.', `${name}: older /exact/ without press says to open Autoradio (${JSON.stringify(noHook)})`);
      check(!(await oldPage.locator('[data-landing-open-autoradio]').isDisabled()), `${name}: older /exact/ without press keeps Open Autoradio enabled`);
      check(await oldPage.locator('[data-landing-frame-error]').count() === 0, `${name}: older /exact/ without press is not treated as failed`);
      await oldContext.close();
    }
  } catch (error) {
    check(false, `${name}: scenario threw: ${String(error && error.stack || error).slice(0, 500)}`);
  } finally {
    await browser.close();
  }
}

server.close();
if (liveBytes) console.log(`\nbytes before (live choir.news, Chromium 1440): ${liveBytes.total}`);
for (const [key, bytes] of Object.entries(afterBytes)) console.log(`bytes after (${key}): ${bytes.total} (${bytes.count} requests)`);
console.log(`screenshots: ${SHOTS}`);
if (failures.length) {
  console.error(`\nproof FAILED: ${failures.length} check(s)`);
  for (const failure of failures) console.error(` - ${failure}`);
  process.exitCode = 1;
} else {
  console.log('\nproof: all checks passed (sound asserted by AudioContext clock and a started source; not proof of audible sound)');
}
try { rmSync(work, { recursive: true, force: true }); } catch {}
