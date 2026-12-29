// Rerunnable Web journey proof for the clean Exact 3 Autoradio client.
// Usage: BASE=http://127.0.0.1:8788 OUT=/path/to/artifacts node journey.mjs
// Optional: AUTO=1 waits for one public clip to end and checks queue continuity.
// The page must be served from the built site with /api proxy to https://choir.news;
// the harness records every API response and never mutates server data.

import fs from 'node:fs';
import path from 'node:path';

const repoFrontend = path.resolve(import.meta.dirname, '../../frontend');
const pnpm = path.join(repoFrontend, 'node_modules/.pnpm');
const playwrightDir = fs.readdirSync(pnpm).find((name) => name.startsWith('playwright@'));
if (!playwrightDir) throw new Error('Playwright is not installed in frontend/node_modules/.pnpm');
const { chromium } = await import(path.join(pnpm, playwrightDir, 'node_modules/playwright/index.mjs'));

const base = process.env.BASE || 'http://127.0.0.1:8788';
const out = process.env.OUT || '';
if (out) fs.mkdirSync(out, { recursive: true });
const auto = process.env.AUTO === '1';

function check(ok, message) {
  if (!ok) throw new Error(`journey failed: ${message}`);
  console.log(`ok: ${message}`);
}

async function openPage(browser, viewport, label, video) {
  const context = await browser.newContext({
    viewport,
    recordVideo: out && video ? { dir: out, size: viewport } : undefined,
  });
  const page = await context.newPage();
  const api = [];
  const errors = [];
  page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`));
  page.on('console', (m) => { if (m.type() === 'error') errors.push(`console: ${m.text()}`); });
  page.on('response', (r) => {
    const url = r.url();
    if (url.includes('/api/platform/')) api.push({ url: url.replace(base, ''), status: r.status() });
  });
  await page.goto(base + '/', { waitUntil: 'domcontentloaded' });
  await page.waitForSelector('[data-testid="radio-onair-title"]', { timeout: 25000 });
  check(api.some((r) => r.url.startsWith('/api/platform/publications/front') && r.status === 200), `${label}: live public front read 200`);
  check(api.some((r) => r.url.startsWith('/api/platform/podcast-clips') && r.status === 200), `${label}: live public podcast clips read 200`);
  check(!(await page.locator('body').innerText()).includes('Play the public paper'), `${label}: no duplicate public-paper panel`);
  return { context, page, api, errors, label, video: undefined };
}

async function stopVideo(entry) {
  const video = entry.page.video();
  const name = entry.label;
  await entry.context.close();
  if (video) {
    const file = await video.path();
    if (out) {
      const target = path.join(out, `${name}.webm`);
      fs.copyFileSync(file, target);
      entry.video = target;
    }
  }
}

async function narrowJourney(browser) {
  const entry = await openPage(browser, { width: 430, height: 932 }, 'web-phone', true);
  const { page } = entry;
  const initialTitle = await page.locator('[data-testid="radio-onair-title"]').innerText();
  check((await page.locator('[data-testid="radio-up-next"]').innerText()).includes('UP NEXT'), 'phone: one Playing Next queue');
  await page.getByTestId('signedout-dismiss').waitFor()
  check(await page.locator('[data-testid="signedout-dismiss"]').count() === 1, 'phone: signed-out banner has dismiss');
  if (out) await page.screenshot({ path: path.join(out, 'web-phone-initial.png') });

  await page.locator('[data-testid="signedout-dismiss"]').click();
  check(await page.locator('[data-testid="signedout-banner"]').count() === 0, 'phone: banner dismiss hides it');
  check(await page.locator('[data-testid="radio-play"]').count() === 1, 'phone: public listening remains after dismiss');

  await page.locator('[data-testid="radio-play"]').click();
  await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air', null, { timeout: 15000 });
  await page.waitForTimeout(1600);
  const audio1 = await page.evaluate(() => { const a = document.querySelector('audio'); return a ? { paused: a.paused, t: a.currentTime } : null; });
  check(audio1 && !audio1.paused && audio1.t > 0, 'phone: real public clip audio is playing');
  check(await page.locator('[data-testid="radio-elapsed"]').innerText() !== '0:00', 'phone: elapsed advances');
  if (out) await page.screenshot({ path: path.join(out, 'web-phone-playing.png') });

  await page.locator('[data-testid="radio-play"]').click();
  await page.waitForTimeout(250);
  check((await page.locator('[data-testid="radio-status"]').innerText()) === 'Paused', 'phone: Pause updates status');
  const pausedAt = await page.evaluate(() => document.querySelector('audio')?.currentTime ?? 0);
  await page.waitForTimeout(500);
  const pausedStill = await page.evaluate(() => document.querySelector('audio')?.currentTime ?? 0);
  check(Math.abs(pausedStill - pausedAt) < 0.25, 'phone: Pause stops position');
  await page.locator('[data-testid="radio-play"]').click();
  await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air', null, { timeout: 15000 });
  await page.waitForTimeout(700);
  const resumed = await page.evaluate(() => document.querySelector('audio')?.currentTime ?? 0);
  check(resumed > pausedAt, 'phone: Play resumes without restart');

  const upNextBefore = await page.locator('[data-testid="radio-up-next"]').innerText();
  const heardBefore = Number(await page.locator('[data-testid="radio-heard-count"]').innerText());
  await page.locator('[data-testid="radio-next"]').click();
  await page.waitForFunction((old) => document.querySelector('[data-testid="radio-onair-title"]')?.textContent?.trim() !== old, initialTitle, { timeout: 15000 });
  await page.waitForTimeout(1200);
  const secondTitle = await page.locator('[data-testid="radio-onair-title"]').innerText();
  check(secondTitle !== initialTitle, 'phone: Next changes the on-air story');
  check((await page.locator('[data-testid="radio-up-next"]').innerText()) !== upNextBefore, 'phone: Up next count changes');
  check(Number(await page.locator('[data-testid="radio-heard-count"]').innerText()) === heardBefore + 1, 'phone: Heard gains the finished/advanced segment');
  check((await page.locator('[data-testid="radio-status"]').innerText()) === 'On air', 'phone: new segment is on air');
  if (out) await page.screenshot({ path: path.join(out, 'web-phone-next.png') });

  await page.evaluate(() => { document.querySelector('[data-testid="radio-page"]').scrollTop = 160; });
  await page.waitForTimeout(250);
  const homeTop = await page.evaluate(() => document.querySelector('[data-testid="radio-page"]').scrollTop);
  check(homeTop > 100, 'phone: radio page scrolled before opening story');

  await page.locator('[data-testid="radio-onair-cta"]').click();
  await page.waitForSelector('[data-testid="reader-title"]', { timeout: 25000 });
  await page.waitForTimeout(700);
  const readerTitle = await page.locator('[data-testid="reader-title"]').innerText();
  check(readerTitle === secondTitle, 'phone: reader opened the current public story');
  check(entry.api.some((r) => r.url.startsWith('/api/platform/publications/resolve') && r.status === 200), 'phone: live resolve read 200');
  check(await page.locator('[data-testid="reader-version"]').innerText().then((t) => t.includes('choir.texture_doc.v1')), 'phone: canonical Texture version shown');
  const clipLabel = await page.locator('[data-testid="radio-clip-version"]').innerText();
  const clipMatch = /CLIP v(\d+) · FRONT v(\d+)/.exec(clipLabel);
  check(!!clipMatch, `phone: clip and front revisions are separate (${clipLabel})`);
  const readerVersion = await page.locator('[data-testid="reader-version"]').innerText();
  const articleMatch = /ARTICLE v(\d+)/.exec(readerVersion);
  check(!!articleMatch && Number(articleMatch[1]) >= Number(clipMatch[1]), `phone: resolved article version is real (${readerVersion})`);
  check(await page.locator('[data-testid="reader-failed"]').count() === 0, 'phone: resolved identity matches the requested source route');
  const sourceLine = await page.locator('[data-testid="reader-source"]').innerText();
  check(sourceLine.includes(`/v${articleMatch[1]}`), 'phone: source line names the resolved version permalink');
  if (Number(articleMatch[1]) > Number(clipMatch[1])) {
    check(await page.locator('[data-testid="reader-newer"]').count() === 1, `phone: newer than clip is explicit (clip v${clipMatch[1]} -> resolved v${articleMatch[1]})`);
    check((await page.locator('[data-testid="reader-newer"]').innerText()).includes(`v${clipMatch[1]}`), 'phone: newer note names the clip source version');
  } else {
    check(await page.locator('[data-testid="reader-newer"]').count() === 0, 'phone: equal versions show no newer-article note');
  }
  check(await page.locator('[data-testid^="reader-block-"]').count() > 0, 'phone: canonical render blocks drawn');
  check(await page.locator('[data-testid="bar-title"]').innerText() === secondTitle, 'phone: player bar names the playing segment');
  check(await page.locator('[data-testid="bar-play"]').count() === 1, 'phone: player bar has Pause/Play while reader open');
  const readerAudio1 = await page.evaluate(() => { const a = document.querySelector('audio'); return a ? { paused: a.paused, t: a.currentTime } : null; });
  await page.waitForTimeout(900);
  const readerAudio2 = await page.evaluate(() => { const a = document.querySelector('audio'); return a ? { paused: a.paused, t: a.currentTime } : null; });
  check(readerAudio1 && readerAudio2 && !readerAudio2.paused && readerAudio2.t > readerAudio1.t, 'phone: playback advances while reading');
  const focusReader = await page.evaluate(() => document.activeElement?.getAttribute('data-testid'));
  check(focusReader === 'reader-close', 'phone: reader receives focus on its Close control');
  await page.evaluate(() => { const e = document.querySelector('[data-testid="reader-page"]'); e.scrollTop = 260; e.dispatchEvent(new Event('scroll')); });
  await page.waitForTimeout(250);
  const readerTop = await page.evaluate(() => document.querySelector('[data-testid="reader-page"]').scrollTop);
  check(readerTop === 260, 'phone: article scrolls');
  check(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')) === 'reader-close', 'phone: scrolling does not steal focus');
  if (out) await page.screenshot({ path: path.join(out, 'web-phone-reader.png') });

  await page.goBack();
  await page.waitForTimeout(750);
  check(page.url() === base + '/', 'phone: browser Back returns to radio URL');
  check(await page.locator('[data-testid="reader-page"]').count() === 0, 'phone: browser Back closes reader');
  check(await page.evaluate(() => document.querySelector('[data-testid="radio-page"]').scrollTop) === homeTop, 'phone: browser Back restores radio scroll anchor');
  check(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')) === 'radio-onair-cta', 'phone: browser Back restores focus to Read story');
  check(await page.evaluate(() => { const a = document.querySelector('audio'); return a && !a.paused; }), 'phone: playback continues after browser Back');
  if (out) await page.screenshot({ path: path.join(out, 'web-phone-back.png') });

  await page.locator('[data-testid="radio-onair-cta"]').click();
  await page.waitForSelector('[data-testid="reader-title"]', { timeout: 25000 });
  await page.waitForTimeout(800);
  check(await page.evaluate(() => document.querySelector('[data-testid="reader-page"]').scrollTop) === readerTop, 'phone: reopening restores article reading position');
  await page.locator('[data-testid="reader-close"]').click();
  await page.waitForTimeout(650);
  check(page.url() === base + '/', 'phone: window Close returns to radio');
  check(await page.evaluate(() => document.querySelector('[data-testid="radio-page"]').scrollTop) === homeTop, 'phone: window Close keeps radio scroll anchor');
  check(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')) === 'radio-onair-cta', 'phone: window Close restores focus');

  await page.locator('[data-testid="radio-onair-cta"]').click();
  await page.waitForSelector('[data-testid="reader-title"]', { timeout: 25000 });
  await page.locator('[data-testid="reader-back"]').click();
  await page.waitForTimeout(650);
  check(page.url() === base + '/', 'phone: visible Back returns to radio');
  check(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')) === 'radio-onair-cta', 'phone: visible Back restores focus');
  check(await page.evaluate(() => { const a = document.querySelector('audio'); return a && !a.paused; }), 'phone: playback continues after all returns');

  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.locator('[data-testid="radio-onair-cta"]').click();
  await page.waitForSelector('[data-testid="reader-window"]', { timeout: 25000 });
  await page.waitForTimeout(150);
  check(await page.evaluate(() => getComputedStyle(document.querySelector('[data-testid="reader-window"]')).animationName) === 'none', 'phone: reduced motion removes reader entrance animation');
  await page.locator('[data-testid="reader-close"]').click();
  await page.waitForTimeout(300);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.locator('[data-testid="radio-onair-cta"]').click();
  await page.waitForSelector('[data-testid="reader-window"]', { timeout: 25000 });
  await page.waitForTimeout(150);
  check(await page.evaluate(() => getComputedStyle(document.querySelector('[data-testid="reader-window"]')).animationName) === 'readerIn', 'phone: normal motion keeps reader entrance');
  check(entry.errors.length === 0, `phone: no page errors (${entry.errors.join('; ')})`);


  await stopVideo(entry);
  console.log('video:', entry.video || '(not recorded)');
  return entry;
}

async function autoJourney(browser) {
  const entry = await openPage(browser, { width: 430, height: 932 }, 'web-auto', false);
  const { page } = entry;
  const before = await page.locator('[data-testid="radio-onair-title"]').innerText();
  const clipLabel = await page.locator('[data-testid="radio-clip-version"]').innerText();
  await page.locator('[data-testid="radio-play"]').click();
  await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air', null, { timeout: 15000 });
  await page.locator('[data-testid="radio-onair-cta"]').click();
  await page.waitForSelector('[data-testid="reader-title"]', { timeout: 25000 });
  await page.waitForTimeout(500);
  const readerBefore = await page.locator('[data-testid="reader-title"]').innerText();
  const heard0 = Number(await page.locator('[data-testid="radio-heard-count"]').innerText().catch(() => '0'));
  const t0 = Date.now();
  let advanced = false;
  while (Date.now() - t0 < 80000) {
    const now = await page.locator('[data-testid="bar-title"]').innerText().catch(() => '');
    if (now !== before) { advanced = true; break; }
    await page.waitForTimeout(500);
  }
  check(advanced, `auto: a segment advances to the next at its public clip end (${clipLabel})`);
  await page.waitForTimeout(800);
  check(await page.locator('[data-testid="reader-title"]').innerText() === readerBefore, 'auto: reader keeps its story while the queue advances');
  check(await page.locator('[data-testid="bar-title"]').innerText() === await page.locator('[data-testid="radio-onair-title"]').innerText(), 'auto: player bar follows the new segment');
  check((await page.locator('[data-testid="radio-status"]').innerText()) === 'On air', 'auto: new segment reports On air');
  check(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')) === 'reader-close', 'auto: automatic advance does not steal reader focus');
  await page.locator('[data-testid="reader-close"]').click();
  await page.waitForTimeout(600);
  check(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')) === 'radio-onair-cta', 'auto: return focuses Read story for the new segment');
  check((await page.locator('[data-testid="radio-onair-title"]').innerText()) !== before, 'auto: home shows the new current segment');
  console.log('auto: advanced in ms', Date.now() - t0, 'from', before, 'clip label', clipLabel);
  await stopVideo(entry);
}

async function wideJourney(browser) {
  const entry = await openPage(browser, { width: 1440, height: 1000 }, 'web-wide', true);
  const { page } = entry;
  if (out) await page.screenshot({ path: path.join(out, 'web-wide-initial.png') });
  await page.getByTestId('signedout-banner').waitFor()
  check(await page.locator('[data-testid="signedout-banner"]').count() === 1, 'wide: signed-out banner visible');
  await page.locator('[data-testid="signedout-dismiss"]').click();
  await page.locator('[data-testid="radio-play"]').click();
  await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air', null, { timeout: 15000 });
  await page.waitForTimeout(1200);
  if (out) await page.screenshot({ path: path.join(out, 'web-wide-playing.png') });
  const title = await page.locator('[data-testid="radio-onair-title"]').innerText();
  await page.locator('[data-testid="radio-onair-cta"]').click();
  await page.waitForSelector('[data-testid="reader-title"]', { timeout: 25000 });
  await page.waitForTimeout(700);
  check(await page.locator('[data-testid="reader-title"]').innerText() === title, 'wide: reader shows the current story');
  check(await page.evaluate(() => { const w = document.querySelector('[data-testid="reader-window"]').getBoundingClientRect(); return w.width > 600 && w.width < 800 && w.x > 200; }), 'wide: reader window stays a centered window');
  if (out) await page.screenshot({ path: path.join(out, 'web-wide-reader.png') });
  await page.locator('[data-testid="reader-close"]').click();
  await page.waitForTimeout(600);
  check(page.url() === base + '/', 'wide: window Close returns to radio');
  check(await page.evaluate(() => { const a = document.querySelector('audio'); return a && !a.paused; }), 'wide: playback continues after close');
  check(entry.errors.length === 0, `wide: no page errors (${entry.errors.join('; ')})`);
  await stopVideo(entry);
  console.log('video:', entry.video || '(not recorded)');
  return entry;
}

const browser = await chromium.launch({ headless: true });
try {
  const phone = await narrowJourney(browser);
  const wide = await wideJourney(browser);
  if (auto) await autoJourney(browser);
  if (out) {
    fs.writeFileSync(path.join(out, 'journey-api.json'), JSON.stringify({ base, phone: phone.api, wide: wide.api, auto }, null, 2));
  }
} finally {
  await browser.close();
}
console.log('journey: PASS');
