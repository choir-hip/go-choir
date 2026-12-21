import assert from 'node:assert/strict';
import test from 'node:test';
import {
  AUTORADIO_APP_STORE_URL,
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
} from '../src/lib/landing-edition.js';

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
  const rows = mapAskStories(payload);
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

test('mapAskStories fills a missing permalink from the bare route and revision, and ties go to the newer story', () => {
  const rows = mapAskStories({
    stories: [
      story('old', { keyword_rank: 1, updated_at: '2026-12-01T00:00:00Z' }),
      story('new', { keyword_rank: 1, updated_at: '2026-12-20T00:00:00Z', route: { bare: '/pub/texture/new' }, latest_revision: 4, version_count: 0 }),
      story('permalink-only', { keyword_rank: 5, route: { permalink: '/pub/texture/permalink-only/v3' } }),
    ],
  });
  assert.deepEqual(rows.map((r) => r.publication_id), ['new', 'old', 'permalink-only']);
  assert.deepEqual(rows[0].route, { bare: '/pub/texture/new', permalink: '/pub/texture/new/v4' });
  assert.equal(rows[0].version_count, 4);
  assert.equal(rows[2].route.bare, '/pub/texture/permalink-only');
});

test('mapAskStories honours the limit and falls back to an empty list on any other payload', () => {
  const many = { stories: Array.from({ length: 30 }, (_, i) => story(`s${i}`, { keyword_rank: i + 1 })) };
  assert.equal(mapAskStories(many).length, 18);
  assert.equal(mapAskStories(many, 5).length, 5);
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
  for (const path of ['/pub/texture/x', '/privacy', '/terms', '/support', '/auth/login', '/read/x', '/recover', '/device', '/signin/email', '/autopaper', '/account/delete']) {
    assert.equal(isLandingAddress(path), false, path);
  }
});

test('the App Store link is the Autoradio 1 page', () => {
  assert.equal(AUTORADIO_APP_STORE_URL, 'https://apps.apple.com/app/autoradio-1/id6838500877');
});
