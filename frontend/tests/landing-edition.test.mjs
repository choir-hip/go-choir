import assert from 'node:assert/strict';
import test from 'node:test';
import {
  AUTORADIO_APP_STORE_URL,
  EDITION_MAX_AGE_DAYS,
  DEFAULT_PROMPT,
  EXAMPLE_CHIPS,
  PROMPT_MAX_BYTES,
  askPaper,
  askPath,
  chipForPrompt,
  clampPrompt,
  editionStatusText,
  isDefaultPrompt,
  isLandingAddress,
  mapAskStories,
  recencyWeight,
  storyAgeDays,
} from '../src/lib/landing-edition.js';
import {
  MIN_WINDOW_WIDTH,
  fitRectInside,
  freeAreaFor,
  measureDesktopBox,
  promptOffsetsForContainer,
  publicWindowGeometry,
} from '../src/lib/window-area.js';

// A fixed clock, so freshness does not depend on the day the test runs.
const NOW = Date.parse('2026-12-21T12:00:00Z');
const isoAgo = (days) => new Date(NOW - days * 24 * 60 * 60 * 1000).toISOString();

const story = (id, extra = {}) => ({
  publication_id: id,
  title: `Story ${id}`,
  dek: `Dek ${id}`,
  updated_at: '2026-12-20T10:00:00Z',
  version_count: 2,
  latest_revision: 2,
  route: { bare: `/pub/texture/${id}`, permalink: `/pub/texture/${id}/v2` },
  ...extra,
});

test('the default prompt is detected loosely, and empty words are the default', () => {
  assert.equal(isDefaultPrompt(DEFAULT_PROMPT), true);
  assert.equal(isDefaultPrompt(`  ${DEFAULT_PROMPT.toUpperCase()}.  `), true);
  assert.equal(isDefaultPrompt(DEFAULT_PROMPT.replace(/ /g, '   ')), true);
  assert.equal(isDefaultPrompt(''), true);
  assert.equal(isDefaultPrompt('   '), true);
  assert.equal(isDefaultPrompt(null), true);
  assert.equal(isDefaultPrompt('Taiwan semiconductors'), false);
});

test('example chips: several, the first is the front page, ids and prompts are unique and askable', () => {
  assert.ok(EXAMPLE_CHIPS.length >= 5);
  assert.equal(EXAMPLE_CHIPS[0].label, 'Front page');
  assert.equal(isDefaultPrompt(EXAMPLE_CHIPS[0].prompt), true);
  assert.equal(new Set(EXAMPLE_CHIPS.map((c) => c.id)).size, EXAMPLE_CHIPS.length);
  assert.equal(new Set(EXAMPLE_CHIPS.map((c) => c.prompt)).size, EXAMPLE_CHIPS.length);
  for (const chip of EXAMPLE_CHIPS.slice(1)) {
    assert.equal(isDefaultPrompt(chip.prompt), false, chip.label);
    assert.ok(new TextEncoder().encode(chip.prompt).length <= PROMPT_MAX_BYTES, chip.label);
    assert.ok(askPath(chip.prompt).startsWith('/api/platform/publications/ask?q='), chip.label);
    assert.equal(chipForPrompt(chip.prompt), chip);
  }
  assert.equal(chipForPrompt('something the visitor typed'), null);
});

test('askPath encodes the words and bounds the limit; nothing to ask gives no path', () => {
  const path = askPath('  chips & power  ');
  const url = new URL(path, 'https://choir.news');
  assert.equal(url.pathname, '/api/platform/publications/ask');
  assert.equal(url.searchParams.get('q'), 'chips & power');
  assert.equal(url.searchParams.get('limit'), '18');
  assert.equal(new URL(askPath('x', 500), 'https://choir.news').searchParams.get('limit'), '24');
  assert.equal(new URL(askPath('x', -2), 'https://choir.news').searchParams.get('limit'), '1');
  assert.equal(new URL(askPath('x', 'many'), 'https://choir.news').searchParams.get('limit'), '18');
  assert.equal(askPath('   '), '');
  assert.equal(askPath(undefined), '');
});

test('clampPrompt cuts to 300 bytes on a character boundary', () => {
  const long = 'é'.repeat(400);
  const cut = clampPrompt(long);
  assert.equal(new TextEncoder().encode(cut).length <= PROMPT_MAX_BYTES, true);
  assert.equal(cut, 'é'.repeat(150));
  assert.equal(clampPrompt('  a \n b  '), 'a b');
});

test('mapAskStories gives Autopaper rows: deduplicated, with real /pub/texture routes, best rank first', () => {
  const payload = {
    query: 'q',
    vector: 'answered',
    stories: [
      story('c', { keyword_rank: 0, vector_rank: 3 }),
      story('a', { keyword_rank: 1, vector_rank: 1, kind: 'opinion', author: 'someone' }),
      story('a', { keyword_rank: 2 }), // a duplicate publication
      story('d', { keyword_rank: 2, vector_rank: 0, route: { bare: '/pub/texture/a', permalink: '/pub/texture/a/v2' } }), // same route as a
      story('b', { keyword_rank: 2, vector_rank: 2 }),
      { publication_id: 'x', title: 'No route', route: { bare: '/elsewhere/x' } },
      { publication_id: 'y', title: '', route: { bare: '/pub/texture/y' } },
      null,
      'nope',
    ],
  };
  const rows = mapAskStories(payload, undefined, { now: NOW });
  assert.deepEqual(rows.map((r) => r.publication_id), ['a', 'b', 'c']);
  assert.deepEqual(rows[0].route, { bare: '/pub/texture/a', permalink: '/pub/texture/a/v2' });
  assert.equal(rows[0].kind, 'opinion');
  assert.equal(rows[0].author, 'someone');
  assert.equal(rows[1].kind, undefined);
  for (const row of rows) {
    assert.ok(row.route.bare.startsWith('/pub/texture/'));
    assert.ok(row.version_count >= 1 && row.latest_revision >= 1);
  }
});

test('mapAskStories fills a missing permalink from the bare route and revision, and the newer story leads', () => {
  const rows = mapAskStories({
    stories: [
      story('old', { keyword_rank: 1, updated_at: '2026-12-15T00:00:00Z' }),
      story('new', { keyword_rank: 1, updated_at: '2026-12-20T00:00:00Z', route: { bare: '/pub/texture/new' }, latest_revision: 4, version_count: 0 }),
      story('permalink-only', { keyword_rank: 5, updated_at: '2026-12-12T00:00:00Z', route: { permalink: '/pub/texture/permalink-only/v3' } }),
    ],
  }, undefined, { now: NOW });
  assert.deepEqual(rows.map((r) => r.publication_id), ['new', 'old', 'permalink-only']);
  assert.deepEqual(rows[0].route, { bare: '/pub/texture/new', permalink: '/pub/texture/new/v4' });
  assert.equal(rows[0].version_count, 4);
  assert.equal(rows[2].route.bare, '/pub/texture/permalink-only');
});

test('mapAskStories honours the limit and falls back to an empty list on any other payload', () => {
  const many = { stories: Array.from({ length: 30 }, (_, i) => story(`s${i}`, { keyword_rank: i + 1 })) };
  assert.equal(mapAskStories(many, undefined, { now: NOW }).length, 18);
  assert.equal(mapAskStories(many, 5, { now: NOW }).length, 5);
  for (const bad of [null, undefined, 7, 'x', {}, { stories: null }, { stories: {} }, []]) {
    assert.deepEqual(mapAskStories(bad), []);
  }
});

test('askPaper reads the ask route without credentials, maps the rows, and rejects a refusal', async () => {
  let seen;
  const ok = async (path, init) => {
    seen = { path, init };
    return { ok: true, status: 200, json: async () => ({ stories: [story('a', { keyword_rank: 1 })] }) };
  };
  const rows = await askPaper('ai and agents', { fetchImpl: ok });
  assert.equal(rows.length, 1);
  assert.equal(new URL(seen.path, 'https://choir.news').searchParams.get('q'), 'ai and agents');
  assert.equal(seen.init.credentials, 'omit');
  const refused = async () => ({ ok: false, status: 502, json: async () => ({}) });
  await assert.rejects(() => askPaper('ai', { fetchImpl: refused }), /502/);
  const never = async () => assert.fail('nothing to ask must not fetch');
  assert.deepEqual(await askPaper('   ', { fetchImpl: never }), []);
});

test('editionStatusText names the words and the count', () => {
  assert.equal(editionStatusText('chips', 7), 'Custom edition for “chips” · 7 cited stories');
  assert.equal(editionStatusText('chips', 1), 'Custom edition for “chips” · 1 cited story');
  assert.equal(editionStatusText('chips', 0), 'No published stories match “chips” yet');
});

test('the landing is the site root only: never a deep link, an app launch or another route', () => {
  assert.equal(isLandingAddress('/'), true);
  assert.equal(isLandingAddress(''), true);
  assert.equal(isLandingAddress('/', '?utm_source=x'), true);
  assert.equal(isLandingAddress('/', '?app=email&draft=1'), false);
  for (const path of ['/pub/texture/x', '/privacy', '/terms', '/support', '/contact', '/auth/login', '/read/x', '/recover', '/device', '/signin/email', '/autopaper', '/account/delete']) {
    assert.equal(isLandingAddress(path), false, path);
  }
});

test('the App Store link is the Autoradio 1 page', () => {
  assert.equal(AUTORADIO_APP_STORE_URL, 'https://apps.apple.com/app/autoradio-1/id6838500877');
});

test('a fresh story outranks a much older one the halves ranked higher', () => {
  const rows = mapAskStories({
    stories: [
      story('stale-top', { keyword_rank: 1, vector_rank: 1, updated_at: isoAgo(45) }),
      story('fresh-third', { keyword_rank: 3, vector_rank: 3, updated_at: isoAgo(0.25) }),
      story('week-old-second', { keyword_rank: 2, vector_rank: 2, updated_at: isoAgo(9) }),
    ],
  }, undefined, { now: NOW });
  // The 45-day-old story is outside the 14-day window; freshness beats rank.
  assert.deepEqual(rows.map((r) => r.publication_id), ['fresh-third', 'week-old-second']);
});

test('recency decays by half every three days and ranks within the window', () => {
  assert.equal(recencyWeight(0), 1);
  assert.ok(Math.abs(recencyWeight(3) - 0.5) < 1e-9);
  const rows = mapAskStories({
    stories: [
      story('ten-days', { keyword_rank: 1, vector_rank: 1, updated_at: isoAgo(10) }),
      story('yesterday', { keyword_rank: 4, vector_rank: 4, updated_at: isoAgo(1) }),
    ],
  }, undefined, { now: NOW });
  assert.deepEqual(rows.map((r) => r.publication_id), ['yesterday', 'ten-days']);
});

test('stories older than the window are excluded while recent stories exist', () => {
  assert.equal(EDITION_MAX_AGE_DAYS, 14);
  const payload = {
    stories: [
      story('old-a', { keyword_rank: 1, updated_at: isoAgo(15) }),
      story('fresh', { keyword_rank: 9, updated_at: isoAgo(2) }),
      story('old-b', { keyword_rank: 2, updated_at: isoAgo(90) }),
      story('edge', { keyword_rank: 5, updated_at: isoAgo(13.9) }),
    ],
  };
  assert.deepEqual(mapAskStories(payload, undefined, { now: NOW }).map((r) => r.publication_id), ['fresh', 'edge']);
  // The window is the caller's to widen.
  assert.equal(mapAskStories(payload, undefined, { now: NOW, maxAgeDays: 120 }).length, 4);
});

test('a niche prompt with only older stories still gets them, freshest first', () => {
  const rows = mapAskStories({
    stories: [
      story('ancient', { keyword_rank: 1, updated_at: isoAgo(200) }),
      story('older', { keyword_rank: 2, updated_at: isoAgo(30) }),
      story('no-date', { keyword_rank: 1, updated_at: '' }),
    ],
  }, undefined, { now: NOW });
  assert.deepEqual(rows.map((r) => r.publication_id), ['older', 'ancient', 'no-date']);
});

test('a missing or invalid updated_at is old, never NaN, and never crashes', () => {
  for (const bad of ['', 'not a date', undefined, null, 12, {}]) {
    assert.equal(storyAgeDays(bad, NOW), Infinity);
  }
  assert.equal(recencyWeight(Infinity), 0);
  assert.equal(storyAgeDays(isoAgo(-2), NOW), 0); // clock skew: a future stamp is today
  const rows = mapAskStories({
    stories: [
      story('undated', { keyword_rank: 1, updated_at: undefined }),
      story('garbled', { keyword_rank: 2, updated_at: 'yesterday-ish' }),
      story('fresh', { keyword_rank: 8, updated_at: isoAgo(1) }),
    ],
  }, undefined, { now: NOW });
  assert.deepEqual(rows.map((r) => r.publication_id), ['fresh']);
  for (const row of rows) assert.equal(Number.isNaN(Date.parse(row.updated_at)), false);
});

test('askPaper maps with the given clock', async () => {
  const fetchImpl = async () => ({
    ok: true,
    json: async () => ({ stories: [story('a', { keyword_rank: 1, updated_at: isoAgo(60) }), story('b', { keyword_rank: 2, updated_at: isoAgo(1) })] }),
  });
  const rows = await askPaper('anything', { fetchImpl, now: NOW });
  assert.deepEqual(rows.map((r) => r.publication_id), ['b']);
});

// ---- the framed desktop: every window stays inside the box it lives in ----

function assertInside(rect, box, promptBottom = 0) {
  assert.ok(rect.x >= 0, `x ${rect.x} >= 0`);
  assert.ok(rect.y >= 0, `y ${rect.y} >= 0`);
  assert.ok(rect.x + rect.width <= box.width, `right ${rect.x + rect.width} <= ${box.width}`);
  assert.ok(rect.y + rect.height <= box.height - promptBottom, `bottom ${rect.y + rect.height} <= ${box.height - promptBottom}`);
}

test('the public window fits every framed desktop box above the prompt dock', () => {
  const boxes = [
    { width: 340, height: 560 },
    { width: 360, height: 620 },
    { width: 359, height: 560 },
    { width: 767, height: 640 },
    { width: 1100, height: 720 },
    { width: 1280, height: 800 },
  ];
  for (const box of boxes) {
    for (const promptBottom of [56, 72]) {
      const win = publicWindowGeometry({ ...box, promptBottom });
      assertInside(win, box, promptBottom);
      assert.ok(win.width >= Math.min(MIN_WINDOW_WIDTH, box.width));
    }
  }
});

test('on a compact frame the public window fills it edge to edge above the dock', () => {
  const win = publicWindowGeometry({ width: 360, height: 620, promptBottom: 56 });
  assert.deepEqual(win, { x: 8, y: 8, width: 344, height: 548 });
  const wide = publicWindowGeometry({ width: 1100, height: 720, promptBottom: 56 });
  assert.ok(wide.width > 800 && wide.x >= 32);
});

test('the desktop measures its own container and falls back to the viewport', () => {
  assert.deepEqual(measureDesktopBox({ clientWidth: 359, clientHeight: 560 }, { width: 393, height: 852 }), { width: 359, height: 560 });
  assert.deepEqual(measureDesktopBox({ clientWidth: 0, clientHeight: 0 }, { width: 393, height: 852 }), { width: 393, height: 852 });
  assert.deepEqual(measureDesktopBox(null, {}), { width: 1280, height: 800 });
});

test('the prompt dock offset is the dock inside the container, not the page', () => {
  // A frame sitting mid-page: its dock is 56px tall at the frame's bottom.
  const bottom = promptOffsetsForContainer({
    placement: 'bottom', themeBottom: 56,
    promptRect: { top: 1110, bottom: 1166 }, containerRect: { top: 600, bottom: 1170 }, containerHeight: 570,
  });
  assert.deepEqual(bottom, { top: 0, bottom: 60 });
  // A stale rect far above the frame cannot take more than the frame.
  const stale = promptOffsetsForContainer({
    placement: 'bottom', themeBottom: 56,
    promptRect: { top: -4000, bottom: -3944 }, containerRect: { top: 600, bottom: 1170 }, containerHeight: 570,
  });
  assert.equal(stale.bottom, 570);
  const top = promptOffsetsForContainer({
    placement: 'top', themeTop: 56,
    promptRect: { top: 610, bottom: 666 }, containerRect: { top: 600, bottom: 1170 }, containerHeight: 570,
  });
  assert.deepEqual(top, { top: 66, bottom: 0 });
  // Stale top rect far below the frame is symmetrically clamped to containerHeight.
  const staleTop = promptOffsetsForContainer({
    placement: 'top', themeTop: 56,
    promptRect: { top: 3000, bottom: 3056 }, containerRect: { top: 600, bottom: 1170 }, containerHeight: 570,
  });
  assert.equal(staleTop.top, 570);
  // Real iPhone safe-area bottom gap (56px bar + 34px safe-area = 90px dock) keeps Autopaper strictly above the dock.
  const iphoneDock = promptOffsetsForContainer({
    placement: 'bottom', themeBottom: 56,
    promptRect: { top: 1430, bottom: 1486 }, containerRect: { top: 900, bottom: 1520 }, containerHeight: 620,
  });
  assert.deepEqual(iphoneDock, { top: 0, bottom: 90 });
  const iphoneWin = publicWindowGeometry({ width: 360, height: 620, promptBottom: iphoneDock.bottom, insets: { top: 0, left: 12, right: 12 } });
  assert.ok(iphoneWin.x >= 12 && iphoneWin.x + iphoneWin.width <= 348);
  assert.ok(iphoneWin.y >= 0 && iphoneWin.y + iphoneWin.height <= 620 - 90);
});

test('free area and fit keep a rectangle inside the container', () => {
  const area = freeAreaFor({ width: 360, height: 620, insets: { top: 0, left: 0, right: 0 }, promptOffsets: { top: 0, bottom: 56 } });
  assert.deepEqual(area, { x: 0, y: 0, width: 360, height: 564 });
  assert.deepEqual(fitRectInside({ x: 300, y: 500, width: 600, height: 900 }, area), { x: 0, y: 0, width: 360, height: 564 });
  assert.deepEqual(fitRectInside({ x: -20, y: -5, width: 200, height: 100 }, area), { x: 0, y: 0, width: 200, height: 100 });
});
