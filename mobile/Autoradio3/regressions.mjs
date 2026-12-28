// Fixture/interception regressions for the clean Exact 3 Autoradio Web client.
// Usage: BASE=http://127.0.0.1:8788 node regressions.mjs
// The empty-overlap and stale-response fixtures are test doubles only, kept in
// this harness; they are never shipped in the app or served by Choir.

import fs from 'node:fs';
import path from 'node:path';

// STATIC_WEB=/path/to/static-build runs only intercepted fixtures, offline.
const repoFrontend = process.env.FRONTEND || path.resolve(import.meta.dirname, '../../frontend');
const pnpm = path.join(repoFrontend, 'node_modules/.pnpm');
const playwrightDir = fs.readdirSync(pnpm).find((name) => name.startsWith('playwright@'));
const { chromium } = await import(path.join(pnpm, playwrightDir, 'node_modules/playwright/index.mjs'));
const base = process.env.BASE || 'http://127.0.0.1:8788';

function check(ok, message) {
  if (!ok) throw new Error(`regression failed: ${message}`);
  console.log(`ok: ${message}`);
}

const staticRoot = process.env.STATIC_WEB && path.resolve(process.env.STATIC_WEB);
async function fixturePage(context) {
  const page = await context.newPage();
  if (staticRoot) await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== new URL(base).origin) return route.abort();
    const file = path.resolve(staticRoot, '.' + (url.pathname === '/' ? '/index.html' : url.pathname));
    return file.startsWith(staticRoot + path.sep) && fs.existsSync(file) && fs.statSync(file).isFile()
      ? route.fulfill({ path: file }) : route.abort();
  });
  return page;
}

const browser = await chromium.launch({ headless: true });
try {
  // 1. Empty overlap: both public reads succeed, but no story has a clip and no clip has a front story.
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    await page.route('**/api/platform/publications/front**', (route) => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ stories: [{ title: 'Front only', dek: '', latest_revision: 1, route: { bare: '/pub/texture/front-only', permalink: '/pub/texture/front-only/v1' } }] }),
    }));
    await page.route('**/api/platform/podcast-clips**', (route) => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ generated_at: '2026-12-27T20:09:00Z', clips: [] }),
    }));
    await page.goto(base + '/', { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('[data-testid="radio-no-overlap"]', { timeout: 15000 });
    check((await page.locator('[data-testid="radio-no-overlap"]').innerText()).includes('No public clips'), 'empty overlap: UI states no overlap instead of loading forever');
    check(await page.locator('[data-testid="radio-onair-title"]').count() === 0, 'empty overlap: no invented track');
    check(await page.locator('[data-testid="radio-next-empty"]').count() === 1, 'empty overlap: empty Playing Next is explicit');
    await context.close();
  }

  // Simulate playback events without loading a remote episode.
  {
    const context = await browser.newContext();
    const page = await fixturePage(context);
    const bare = '/pub/texture/single';
    const story = { title: 'Single', dek: '', latest_revision: 1, route: { bare, permalink: bare + '/v1' } };
    const clip = { clip_id: 'one', story: { route: bare, version: 1, title: story.title }, show: 'Show', episode_title: 'Episode', audio_url: 'https://media.example/audio.mp3', duration_seconds: 120, start: 10, end: 40, quote: 'Quote' };
    await page.addInitScript(() => {
      // Only the synthetic events below drive the player in this fixture.
      document.addEventListener('error', event => {
        if (event.target instanceof HTMLMediaElement) event.stopImmediatePropagation();
      }, true);
      HTMLMediaElement.prototype.play = async function () {};
      HTMLMediaElement.prototype.load = function () {};
    });
    await page.route('https://media.example/**', r => r.abort());
    const frontRows = [story];
    const clipRows = [clip];
    await page.route('**/api/platform/publications/front**', r => r.fulfill({ json: { stories: frontRows } }));
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({ json: { generated_at: '', clips: clipRows } }));
    await page.route('**/api/platform/publications/resolve*', r => r.fulfill({ json: { route: { bare: '/other', permalink: '/other/v1' }, publication: { title: 'Wrong story', kind: 'story', slug: 'other' }, version: { revision: 1 }, artifact: { render_model: [], body_doc: { schema: 'v1' } }, citations: [] } }));
    await page.goto(base + '/');
    for (let i = 0; i < 2; i++) {
      await page.locator('[data-testid="radio-play"]').click();
      await page.locator('audio').dispatchEvent('play');
      if (i === 1) {
        const route = '/pub/texture/later';
        frontRows.push({ ...story, title: 'Later', route: { bare: route, permalink: route + '/v1' } });
        clipRows.push({ ...clip, clip_id: 'two', story: { ...clip.story, route } });
      }
      await page.locator('audio').dispatchEvent('ended');
      await page.waitForTimeout(600);
    }
    check(await page.locator('[data-testid="radio-heard-count"]').innerText() === '1', 'replay keeps one Heard row');
    await page.waitForSelector('[data-testid="radio-next-0"]', {timeout: 3000});
    check((await page.locator('[data-testid="radio-next-0"]').innerText()).includes('Later'), 'terminal advance discovers new supply');
    await page.locator('[data-testid="radio-play"]').click();
    await page.locator('audio').dispatchEvent('play');
    check(await page.locator('[data-testid="radio-onair-title"]').innerText() === 'Later', 'Play selects the newly available row');
    check(await page.locator('[data-testid="radio-heard-count"]').innerText() === '1', 'selecting the new row preserves Heard');
    await page.locator('[data-testid="radio-onair-cta"]').click();
    await page.waitForSelector('[data-testid="reader-failed"]', { timeout: 5000 });
    check(await page.locator('[data-testid="reader-title"]').count() === 0, 'mismatched story is refused');
    await context.close();
  }

  // More than a sample page, including a repeated front row.
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const stories = Array.from({ length: 10 }, (_, i) => {
      const bare = '/pub/texture/sample-' + i;
      return { title: 'Sample ' + i, dek: '', latest_revision: 1, route: { bare, permalink: bare + '/v1' } };
    });
    const clips = stories.map(({ route, title }, i) => ({
      clip_id: 'cut-' + i, story: { route: route.bare, version: 1, title },
      show: 'Show', episode_title: 'Episode', audio_url: 'https://media.example/audio.mp3',
      duration_seconds: 120, start: 10, end: 40, quote: 'Sample quote.',
    }));
    let reads = 0;
    await page.route('**/api/platform/publications/front**', r => {
      reads++;
      return r.fulfill({ json: { stories: [stories[0], ...stories] } });
    });
    await page.route('**/api/platform/podcast-clips**', r => r.fulfill({ json: { generated_at: '2026-12-27T20:09:00Z', clips } }));
    await page.route('https://media.example/**', r => r.abort());
    await page.goto(base + '/', { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('[data-testid="radio-next-8"]', { timeout: 15000 });
    check((await page.locator('[data-testid="radio-up-next"]').innerText()).includes(' · 9'), 'ten distinct tracks leave nine upcoming');
    check((await page.locator('[data-testid="radio-next-8"]').innerText()).includes('Sample 9'), 'last match remains in front order');
    const bare = '/pub/texture/new';
    stories.push({ ...stories[0], title: 'Fresh report', route: { bare, permalink: bare + '/v1' } });
    clips.unshift({ ...clips[0], clip_id: 'replacement' });
    clips.push({ ...clips[0], clip_id: 'fresh', story: { route: bare, title: 'Fresh report', version: 1 } });
    const next = page.locator('[data-testid="radio-next"]');
    for (let n = 0; n < 3; n++) await next.click();
    await page.getByText('Fresh report', { exact: true }).first().waitFor({ timeout: 5000 });
    check((await page.locator('[data-testid="radio-up-next"]').innerText()).includes(' · 7'), 'refresh appends only unseen stories');
    check((await page.locator('[data-testid="radio-next-6"]').innerText()).includes('Fresh report'), 'refresh preserves upcoming order');
    await next.click();
    await page.waitForTimeout(500);
    check(reads === 3, 'each low-queue advance refreshes once, including unchanged results');
    await context.close();
  }

  // 2. Stale response after Next/Back: hold the first resolve, return to radio, Next, then release it.
  if (!staticRoot) {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    let heldRoute = null;
    let release;
    const gate = new Promise((resolve) => { release = resolve; });
    let firstResolve = true;
    await page.route('**/api/platform/publications/resolve*', async (route) => {
      if (firstResolve) {
        firstResolve = false;
        heldRoute = new URL(route.request().url()).searchParams.get('route') || '';
        await gate;
      }
      try { await route.continue(); } catch { /* the browser may have cancelled it */ }
    });
    await page.goto(base + '/', { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('[data-testid="radio-onair-title"]', { timeout: 20000 });
    const titleA = await page.locator('[data-testid="radio-onair-title"]').innerText();
    const clipA = await page.locator('[data-testid="radio-clip-version"]').innerText();
    await page.locator('[data-testid="radio-play"]').click();
    await page.waitForFunction(() => document.querySelector('[data-testid="radio-status"]')?.textContent?.trim() === 'On air', null, { timeout: 15000 });
    await page.locator('[data-testid="radio-onair-cta"]').click();
    await page.waitForSelector('[data-testid="reader-loading"]', { timeout: 10000 });
    check(heldRoute && heldRoute.length > 0, 'stale: first resolve request is held');
    check(await page.locator('[data-testid="reader-title"]').count() === 0, 'stale: no stale title while first resolve is pending');
    await page.locator('[data-testid="reader-back"]').click();
    await page.waitForTimeout(450);
    await page.locator('[data-testid="radio-next"]').click();
    await page.waitForFunction((old) => document.querySelector('[data-testid="radio-onair-title"]')?.textContent?.trim() !== old, titleA, { timeout: 15000 });
    await page.waitForTimeout(500);
    const titleB = await page.locator('[data-testid="radio-onair-title"]').innerText();
    const clipB = await page.locator('[data-testid="radio-clip-version"]').innerText();
    release();
    await page.waitForTimeout(1200);
    check(await page.locator('[data-testid="radio-onair-title"]').innerText() === titleB, 'stale: late A response does not replace current B');
    check(await page.locator('[data-testid="radio-clip-version"]').innerText() === clipB, 'stale: late A response does not replace B version label');
    check(await page.locator('[data-testid="reader-page"]').count() === 0, 'stale: late A response does not reopen the reader');
    check(await page.evaluate(() => { const a = document.querySelector('audio'); return a && !a.paused; }), 'stale: playback of B continues');
    await page.locator('[data-testid="radio-onair-cta"]').click();
    await page.waitForSelector('[data-testid="reader-title"]', { timeout: 20000 });
    await page.waitForTimeout(500);
    check(await page.locator('[data-testid="reader-title"]').innerText() === titleB, 'stale: opening B resolves and shows B only');
    check(await page.locator('[data-testid="reader-failed"]').count() === 0, 'stale: B resolved identity matches requested B');
    console.log('stale: A clip label', clipA, 'B clip label', clipB);
    await context.close();
  }

  // 3. Older clip version vs newer front/resolved article: version identities stay separate and the newer article is explicit.
  {
    const context = await browser.newContext({ viewport: { width: 430, height: 932 } });
    const page = await fixturePage(context);
    const route = '/pub/texture/fixture-version';
    const frontFixture = { stories: [{ title: 'Fixture story', dek: 'Fixture dek', latest_revision: 4, route: { bare: route, permalink: `${route}/v4` } }] };
    const clipFixture = { generated_at: '2026-12-27T20:09:00Z', clips: [{
      clip_id: 'clip-fixture-old-version',
      story: { route, version: 3, title: 'Fixture story' },
      show: 'Fixture Show', episode_title: 'Fixture episode',
      audio_url: 'https://media.example/fixture.mp3', duration_seconds: 60, start: 5, end: 20,
      quote: 'Fixture quote for the version regression.',
    }] };
    const resolvedFixture = {
      route: { path: route, state: 'active', bare: route, permalink: `${route}/v4` },
      publication: { id: 'pub-fixture', title: 'Fixture story', slug: 'fixture-version', state: 'published', kind: 'story' },
      version: { id: 'pub-fixture-v4', revision: 4, content_hash: 'a', source_revision_hash: 'b', projection_hash: 'c', manifest_hash: 'd', published_at: '2026-12-27T20:00:00Z' },
      artifact: {
        manifest_id: 'artman-fixture', media_type: 'text/plain; charset=utf-8', content: '# Fixture story',
        body_doc: { schema: 'choir.texture_doc.v1' },
        render_model: [{ id: 'block-1', kind: 'heading', text: '# Fixture story', start: 0, end: 15, span_id: 'obj:choir.retrieval_span:fixture', text_hash: 'sha256:fixture' }],
      },
      citations: [],
    };
    await page.route('**/api/platform/publications/front**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(frontFixture) }));
    await page.route('**/api/platform/podcast-clips**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(clipFixture) }));
    await page.route('**/api/platform/publications/resolve**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(resolvedFixture) }));
    await page.goto(base + '/', { waitUntil: 'domcontentloaded' });
    await page.waitForSelector('[data-testid="radio-onair-title"]', { timeout: 15000 });
    check(await page.locator('[data-testid="radio-clip-version"]').innerText() === 'CLIP v3 · FRONT v4', 'version: clip v3 and front v4 stay separate on home');
    await page.locator('[data-testid="radio-onair-cta"]').click();
    await page.waitForSelector('[data-testid="reader-title"]', { timeout: 15000 });
    const v = await page.locator('[data-testid="reader-version"]').innerText();
    check(v.includes('ARTICLE v4') && v.includes('CLIP v3'), 'version: reader shows resolved article v4 and clip source v3');
    check(await page.locator('[data-testid="reader-newer"]').count() === 1, 'version: newer-than-clip note is explicit');
    check((await page.locator('[data-testid="reader-newer"]').innerText()).includes('clip source v3 → resolved v4'), 'version: newer note names both versions');
    check(await page.locator('[data-testid="reader-failed"]').count() === 0, 'version: resolved route identity matches');
    await context.close();
  }
} finally {
  await browser.close();
}
console.log(staticRoot ? 'offline fixtures: PASS (live stale-response test excluded)' : 'regressions: PASS');
