// Playwright E2E verification for M3.5 Exact 3 Public Landing Page & clean root URLs.
// Usage: STATIC_WEB=/path/to/dist FRONTEND=/path/to/frontend node mobile/Autoradio3/landing-check.mjs
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

const repoFrontend = process.env.FRONTEND || path.resolve(import.meta.dirname, '../../frontend');
const pnpm = path.join(repoFrontend, 'node_modules/.pnpm');
const playwrightDir = fs.readdirSync(pnpm).find((name) => name.startsWith('playwright@'));
const { chromium } = await import(path.join(pnpm, playwrightDir, 'node_modules/playwright/index.mjs'));

const staticRoot = process.env.STATIC_WEB && path.resolve(process.env.STATIC_WEB);
const base = (process.env.BASE || 'https://choir.news').replace(/\/+$/, '');
if (!staticRoot) throw new Error('STATIC_WEB is required for landing-check.mjs');

function check(ok, msg) {
  if (!ok) throw new Error(`landing-check failed: ${msg}`);
  console.log(`ok: ${msg}`);
}

const frontStories = Array.from({ length: 14 }, (_, i) => {
  const slug = `front-story-${i}`;
  const bare = `/pub/texture/${slug}`;
  return {
    publication_id: `pub-front-${i}`,
    title: i === 0 ? 'Lead front story on global energy grids' : `Front story headline ${i}`,
    dek: `Summary deck for front story ${i} with primary reporting.`,
    updated_at: '2026-12-31T10:00:00Z',
    latest_revision: i + 1,
    section: i % 2 === 0 ? 'world' : 'science',
    route: { bare, permalink: `${bare}/v${i + 1}` },
  };
});

const aiStories = [
  {
    publication_id: 'pub-ai-1',
    title: 'Autonomous agent desks ship verified specs',
    dek: 'New research traces self-verifying tool chains across frontier models.',
    updated_at: '2026-12-31T09:00:00Z',
    latest_revision: 3,
    keyword_rank: 1,
    vector_rank: 1,
    section: 'ai',
    route: { bare: '/pub/texture/agent-desks-specs', permalink: '/pub/texture/agent-desks-specs/v3' },
  },
  {
    publication_id: 'pub-ai-2',
    title: 'Open weights benchmark shifts toward long-horizon reasoning',
    dek: 'Labs release reproducible evaluation suites for agent safety.',
    updated_at: '2026-12-31T08:00:00Z',
    latest_revision: 2,
    keyword_rank: 2,
    vector_rank: 2,
    section: 'ai',
    route: { bare: '/pub/texture/open-weights-eval', permalink: '/pub/texture/open-weights-eval/v2' },
  },
];

const allStoriesByRoute = new Map();
for (const s of [...frontStories, ...aiStories]) {
  allStoriesByRoute.set(s.route.bare, s);
  allStoriesByRoute.set(s.route.permalink, s);
}

// Real verifiable MP3 cut (same fixture as regressions.mjs) so cut.ts verifies and plays real audio.
const { mp3, fingerprint } = JSON.parse(
  execFileSync('bun', [path.join(import.meta.dirname, 'shifted-fixture.ts')], { maxBuffer: 3 << 20 }),
);
const mp3Bytes = Buffer.from(mp3, 'base64');
const clipAudioUrl = 'https://media.example/landing-clip.mp3';
const clipRecord = {
  fingerprint: { ...fingerprint, first_frame_offset: undefined },
  clip_id: 'clip-front-0',
  story: { route: frontStories[0].route.bare, version: 1, title: frontStories[0].title },
  show: 'Morning Dispatch',
  episode_title: 'Grid edition',
  audio_url: clipAudioUrl,
  duration_seconds: 120,
  start: 10,
  end: 40,
  quote: 'Live audio excerpt for the lead front story.',
};

async function createFixturePage(browser, { signedIn = false, viewport = { width: 1280, height: 840 } } = {}) {
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  const askQueries = [];
  const exact3Requests = [];

  page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(`console.error: ${msg.text()}`);
  });

  await page.route('**/*', (route) => {
    const url = new URL(route.request().url());
    if (url.href === clipAudioUrl) {
      return route.fulfill({
        status: 206,
        body: mp3Bytes,
        headers: {
          'Access-Control-Allow-Origin': '*',
          'Content-Type': 'audio/mpeg',
          'Content-Range': `bytes 0-${mp3Bytes.length - 1}/${mp3Bytes.length}`,
        },
      });
    }
    if (url.origin !== new URL(base).origin) return route.abort();
    if (url.pathname.startsWith('/exact3')) exact3Requests.push(url.pathname);
    if (url.pathname === '/auth/session' || url.pathname === '/auth/whoami') {
      return route.fulfill({
        json: signedIn
          ? { authenticated: true, user: { id: 'owner-1', email: 'owner@example.invalid' } }
          : { authenticated: false },
      });
    }
    if (url.pathname === '/api/platform/publications/front') {
      return route.fulfill({
        json: {
          edition_id: 'ed-landing-1',
          sections: [{ id: 'world', label: 'World' }, { id: 'science', label: 'Science' }],
          stories: frontStories,
        },
      });
    }
    if (url.pathname === '/api/platform/podcast-clips') {
      return route.fulfill({ json: { generated_at: '2026-12-31T10:00:00Z', clips: [clipRecord] } });
    }
    if (url.pathname === '/api/platform/publications/ask') {
      const q = url.searchParams.get('q') || '';
      askQueries.push(q);
      return route.fulfill({ json: { query: q, stories: aiStories } });
    }
    if (url.pathname === '/api/platform/publications/resolve') {
      const requested = url.searchParams.get('route') || '';
      const story = allStoriesByRoute.get(requested);
      if (!story) return route.fulfill({ status: 404, json: {} });
      return route.fulfill({
        json: {
          route: { path: story.route.bare, state: 'active', bare: story.route.bare, permalink: story.route.permalink },
          publication: {
            id: story.publication_id,
            title: story.title,
            slug: story.route.bare.split('/').pop(),
            state: 'published',
            kind: 'story',
          },
          version: {
            id: `ver-${story.publication_id}-${story.latest_revision}`,
            revision: story.latest_revision,
            content_hash: 'ch',
            source_revision_hash: 'srh',
            projection_hash: 'ph',
            manifest_hash: 'mh',
            published_at: story.updated_at,
          },
          artifact: {
            manifest_id: 'man-1',
            media_type: 'text/plain; charset=utf-8',
            content: `${story.title}\n\n${story.dek}`,
            body_doc: { schema: 'choir.texture_doc.v1' },
            render_model: [
              { id: 'b1', kind: 'paragraph', text: story.dek, start: 0, end: story.dek.length, span_id: 's1', text_hash: 'h1' },
            ],
          },
          citations: [],
          references: [],
        },
      });
    }
    if (url.pathname.startsWith('/api/')) return route.fulfill({ json: {} });

    const local = url.pathname === '/' ? '/index.html' : url.pathname;
    const file = path.resolve(staticRoot, '.' + local);
    if (file.startsWith(staticRoot + path.sep) && fs.existsSync(file) && fs.statSync(file).isFile()) {
      return route.fulfill({ path: file });
    }
    return route.fulfill({ path: path.join(staticRoot, 'shell.html') });
  });

  return { context, page, errors, askQueries, exact3Requests };
}

const browser = await chromium.launch({ headless: true });
try {
  // 1-3 & 5: Signed-out GET / renders public-landing, ask chips/prompt, Play, Open Autoradio, Open full screen, and story click -> clean /pub/texture/ URL
  {
    const { context, page, errors, askQueries, exact3Requests } = await createFixturePage(browser, { signedIn: false });
    const id = (name) => page.getByTestId(name);
    await page.goto(`${base}/`);

    await id('public-landing').waitFor();
    assert.equal(new URL(page.url()).pathname, '/');
    assert.ok(!page.url().includes('/exact3'), 'URL must never include /exact3');

    // Verify authentic 3-piece rough Tetramark SVG in both bar and masthead (3 <path> elements, viewBox 0 0 512 512)
    for (const markId of ['landing-bar-mark', 'landing-masthead-mark']) {
      const info = await id(markId).evaluate((el) => ({
        viewBox: el.getAttribute('viewBox'),
        paths: el.querySelectorAll('path').length,
      }));
      assert.deepEqual(info, { viewBox: '0 0 512 512', paths: 3 });
    }

    // Verify all 6 example chips & embedded desktop section + live Exact 3 app inside
    for (const chipId of ['front', 'ai', 'chips-energy', 'diplomacy', 'markets', 'science']) {
      await id(`landing-chip-${chipId}`).waitFor();
    }
    await id('landing-desktop').waitFor();
    await id('landing-embedded-app').waitFor();
    await id('landing-embedded-app').getByTestId('app-main').waitFor();
    await id('landing-embedded-app').getByTestId('bottom-overlay').waitFor();
    await id('landing-story-0').filter({ hasText: frontStories[0].title }).waitFor();

    // 1a. Every front-page button, chip, and embedded desktop mat is a soft Rothko field with zero sharp borders
    const rothkoTargets = [
      'landing-autoradio-play',
      'landing-open-autoradio',
      'landing-submit',
      'landing-chip-front',
      'landing-chip-ai',
      'landing-chip-chips-energy',
      'landing-chip-diplomacy',
      'landing-chip-markets',
      'landing-chip-science',
      'landing-back',
      'landing-open-desktop',
      'landing-signin-desktop',
      'landing-embedded-app',
    ];
    await page.waitForFunction(
      (targets) =>
        targets.every((t) => {
          const el = document.querySelector(`[data-testid="${t}"]`);
          if (!el || !el.hasAttribute('data-rothko')) return false;
          const s = getComputedStyle(el);
          return s.borderImageSource !== 'none' && s.borderTopWidth === '0px' && s.boxShadow === 'none';
        }),
      rothkoTargets,
    );
    const frontChipRuleBefore = await id('landing-chip-front').getAttribute('data-rothko');
    const aiChipRuleBefore = await id('landing-chip-ai').getAttribute('data-rothko');
    check(true, '1. Signed-out GET / renders public-landing with Tetramark, Rothko-painted controls/chips/mat, and embedded Exact 3 desktop');

    // 1b. Explore Desktop ↓ and Back to front page ↑ actually scroll #landing-scroll
    assert.equal(await page.evaluate(() => document.getElementById('landing-scroll')?.scrollTop ?? -1), 0);
    await id('landing-explore').click();
    await page.waitForFunction(() => (document.getElementById('landing-scroll')?.scrollTop ?? 0) > 100);
    await id('landing-back').click();
    await page.waitForFunction(() => (document.getElementById('landing-scroll')?.scrollTop ?? -1) === 0);
    check(true, '1b. Explore Desktop ↓ and Back to front page ↑ scroll #landing-scroll down and back to top');

    // 2. Clicking AI & agents chip calls /api/platform/publications/ask and updates broadsheet; Reset restores front page
    await id('landing-chip-ai').click();
    await id('landing-story-0').filter({ hasText: aiStories[0].title }).waitFor();
    assert.equal(askQueries.length, 1);
    assert.ok(askQueries[0].toLowerCase().includes('ai and agents'));
    assert.equal(await id('landing-chip-ai').getAttribute('aria-pressed'), 'true');
    await page.waitForFunction(
      ([prevFront, prevAi]) =>
        document.querySelector('[data-testid="landing-chip-front"]')?.getAttribute('data-rothko') !== prevFront &&
        document.querySelector('[data-testid="landing-chip-ai"]')?.getAttribute('data-rothko') !== prevAi,
      [frontChipRuleBefore, aiChipRuleBefore],
    );
    await id('landing-reset').click();
    await id('landing-story-0').filter({ hasText: frontStories[0].title }).waitFor();
    assert.equal(await id('landing-chip-front').getAttribute('aria-pressed'), 'true');

    // Submitting a custom prompt via input + Compose button
    await id('landing-prompt').fill('Autonomous agent desks');
    await id('landing-submit').click();
    await id('landing-story-0').filter({ hasText: aiStories[0].title }).waitFor();
    assert.equal(askQueries.length, 2);
    assert.equal(askQueries[1], 'Autonomous agent desks');
    check(true, '2. Example chip and custom Compose prompt query /api/platform/publications/ask and Reset restores front page');

    // 5a. Clicking Play on landing Autoradio card plays real audio directly on landing page and repaints Play -> Pause Rothko tone
    const playRuleBefore = await id('landing-autoradio-play').getAttribute('data-rothko');
    await id('landing-autoradio-play').click();
    await id('landing-autoradio-play').filter({ hasText: 'Pause' }).waitFor();
    await page.waitForFunction(
      (prev) => {
        const el = document.querySelector('[data-testid="landing-autoradio-play"]');
        return el?.getAttribute('aria-pressed') === 'true' && el.getAttribute('data-rothko') !== prev;
      },
      playRuleBefore,
    );
    await id('landing-autoradio-status').filter({ hasText: 'Playing' }).waitFor();
    await page.waitForFunction(() => {
      const a = document.getElementById('radio-audio');
      return a && !a.paused && a.readyState >= 2;
    });
    // Landing page stays visible while playing
    assert.equal(await id('public-landing').isVisible(), true);
    check(true, '5a. Landing Autoradio Play button starts real Exact 3 audio directly in-place');

    // 3. Clicking a composed broadsheet story opens Exact 3 Story Viewer with clean /pub/texture/<slug>/v<n> URL (no /exact3, no /read?page=)
    await id('landing-story-link-0').click();
    await id('reader-title').filter({ hasText: aiStories[0].title }).waitFor();
    await id('public-landing').waitFor({ state: 'detached' });
    await page.waitForFunction(() => {
      const vp = document.querySelector('[data-testid="app-viewport"]');
      return Boolean(vp) && !vp.hasAttribute('data-rothko');
    });
    const storyUrl = new URL(page.url());
    assert.equal(storyUrl.pathname, aiStories[0].route.permalink);
    assert.equal(storyUrl.search, '');
    assert.ok(!page.url().includes('/exact3'));
    check(true, `3. Clicking broadsheet story opens Story Viewer at clean ${storyUrl.pathname}`);

    assert.deepEqual(exact3Requests, [], 'zero /exact3 requests');
    assert.deepEqual(errors, [], `zero console/page errors: ${errors.join('; ')}`);
    await context.close();
  }

  // 4. Direct load of /pub/texture/<slug>/v<n> skips landing page and preserves clean URL
  {
    const { context, page, errors, exact3Requests } = await createFixturePage(browser, { signedIn: false });
    const id = (name) => page.getByTestId(name);
    const target = frontStories[2].route.permalink;
    await page.goto(`${base}${target}`);
    await id('reader-title').filter({ hasText: frontStories[2].title }).waitFor();
    assert.equal(await id('public-landing').count(), 0);
    assert.equal(new URL(page.url()).pathname, target);
    assert.equal(new URL(page.url()).search, '');
    assert.deepEqual(exact3Requests, []);
    assert.deepEqual(errors, [], `zero console/page errors: ${errors.join('; ')}`);
    check(true, `4. Direct load of ${target} opens Story Viewer directly without landing page`);
    await context.close();
  }

  // 5b. Open Autoradio & Open full screen seamlessly transition to full-screen Exact 3
  for (const [buttonId, label] of [['landing-open-autoradio', 'Open Autoradio'], ['landing-open-desktop', 'Open full screen']]) {
    const { context, page, errors } = await createFixturePage(browser, { signedIn: false });
    const id = (name) => page.getByTestId(name);
    await page.goto(`${base}/`);
    await id('public-landing').waitFor();
    await id(buttonId).click();
    await id('public-landing').waitFor({ state: 'detached' });
    await id('app-viewport').waitFor();
    await id('radio-onair-title').waitFor();
    assert.equal(new URL(page.url()).pathname, '/');
    assert.deepEqual(errors, [], `zero console/page errors: ${errors.join('; ')}`);
    check(true, `5b. ${label} transitions seamlessly to full-screen Exact 3`);
    await context.close();
  }

  // 5c. /radio bypasses landing page directly into full-screen Autoradio
  {
    const { context, page, errors } = await createFixturePage(browser, { signedIn: false });
    const id = (name) => page.getByTestId(name);
    await page.goto(`${base}/radio`);
    await id('app-viewport').waitFor();
    await id('radio-onair-title').waitFor();
    assert.equal(await id('public-landing').count(), 0);
    assert.deepEqual(errors, [], `zero console/page errors: ${errors.join('; ')}`);
    check(true, '5c. /radio bypasses signed-out landing page directly into full-screen Autoradio');
    await context.close();
  }

  // 6. Signed-in GET / skips landing page completely and opens straight into full-screen Exact 3 at /
  {
    const { context, page, errors, exact3Requests } = await createFixturePage(browser, { signedIn: true });
    const id = (name) => page.getByTestId(name);
    await page.addInitScript(() => {
      window.__sawPublicLanding = false;
      const obs = new MutationObserver(() => {
        if (document.querySelector('[data-testid="public-landing"]')) window.__sawPublicLanding = true;
      });
      obs.observe(document, { childList: true, subtree: true });
    });
    await page.goto(`${base}/`);
    await id('app-viewport').waitFor();
    await id('radio-onair-title').waitFor();
    assert.equal(await id('public-landing').count(), 0);
    assert.equal(await page.evaluate(() => window.__sawPublicLanding), false);
    assert.equal(new URL(page.url()).pathname, '/');
    assert.ok(!page.url().includes('/exact3'));
    assert.deepEqual(exact3Requests, []);
    assert.deepEqual(errors, [], `zero console/page errors: ${errors.join('; ')}`);
    check(true, '6. Signed-in GET / skips landing page with zero flash and opens full-screen Exact 3 at /');
    await context.close();
  }

  // 7. Public /contact route and landing footer Contact link render entity contact info without landing page
  {
    const { context, page, errors, exact3Requests } = await createFixturePage(browser, { signedIn: false });
    const id = (name) => page.getByTestId(name);
    await page.goto(`${base}/`);
    await id('public-landing').waitFor();
    await id('landing-contact').click();
    await id('policy-page').waitFor();
    await id('policy-body').getByRole('heading').first().filter({ hasText: 'Contact Choir' }).waitFor();
    assert.equal(new URL(page.url()).pathname, '/contact');
    const bodyText = await id('policy-body').innerText();
    for (const expected of [
      'Choir Harmonic Intelligence Platform, Inc.',
      'Yusef Nathanson',
      '000@choir.news',
      '+1 617 710 3740',
      '1414 Andover St, Tewksbury, MA 01876',
    ]) {
      assert.ok(bodyText.includes(expected), `contact page missing ${expected}`);
    }
    await page.goto(`${base}/contact`);
    await id('policy-page').waitFor();
    await id('policy-body').getByRole('heading').first().filter({ hasText: 'Contact Choir' }).waitFor();
    assert.equal(await id('public-landing').count(), 0);
    assert.deepEqual(exact3Requests, []);
    assert.deepEqual(errors, [], `zero console/page errors: ${errors.join('; ')}`);
    check(true, '7. Landing Contact footer button and direct GET /contact render entity contact details');
    await context.close();
  }

  // 8. Compact multi-home stack: opening Reader then returning to Autoradio via bar-title / Simplex / close never leaves Radio blank
  {
    const { context, page, errors, exact3Requests } = await createFixturePage(browser, {
      signedIn: true,
      viewport: { width: 390, height: 844 },
    });
    const id = (name) => page.getByTestId(name);
    await page.goto(`${base}/`);
    await id('radio-title').waitFor();
    await id('radio-onair-cta').click();
    await id('reader-title').filter({ hasText: frontStories[0].title }).waitFor();
    // Pushes a second home visit above reader (home -> reader -> home)
    await id('bar-title').click();
    await id('radio-title').waitFor();
    assert.equal(await page.locator('[data-testid="radio-page"]').count(), 1);
    assert.equal(await page.locator('#radio-scroll').count(), 1);
    assert.equal(await id('radio-page').evaluate((el) => getComputedStyle(el).opacity), '1');
    assert.equal(await id('radio-page').isVisible(), true);
    // Reopen Reader from Simplex dock, then return via Simplex Autoradio, then reopen and Close Reader
    await id('bar-mark').click();
    await id('dock-open-reader').click();
    await id('reader-title').waitFor();
    await id('bar-mark').click();
    await id('menu-radio').click();
    await id('radio-title').waitFor();
    assert.equal(await id('radio-page').evaluate((el) => getComputedStyle(el).opacity), '1');
    await id('bar-mark').click();
    await id('dock-open-reader').click();
    await id('reader-close').click();
    await id('radio-title').waitFor();
    assert.equal(await id('radio-page').evaluate((el) => getComputedStyle(el).opacity), '1');
    assert.deepEqual(exact3Requests, []);
    assert.deepEqual(errors, [], `zero console/page errors: ${errors.join('; ')}`);
    check(true, '8. Compact multi-home stack (Reader -> bar-title / Simplex / close) keeps Radio visible with single active scroll');
    await context.close();
  }
} finally {
  await browser.close();
}
console.log('ALL LANDING CHECKS PASSED');
