// The public landing page's prompt-edition helper (choir.news, signed out).
//
// The landing's prompt bar is prefilled with the front-page prompt and shows
// the live front list at once. A visitor's own words, or an example chip,
// ask the paper: GET /api/platform/publications/ask (keyword and vector over
// published stories, no model call, internal/proxy/platform_public.go). This
// file is the pure half: which prompt is the default, the example chips, the
// ask URL, and the mapping of the ask's answer into the story rows the
// Autopaper layout reads (every row links to its real /pub/texture/ route).
// It imports nothing, so node --test runs it (frontend/tests/landing-edition.test.mjs).

/** The prompt the bar starts with: the front page, as the paper has it. */
export const DEFAULT_PROMPT = "Today's front page: global news, AI, science, markets, and primary sources";

/** The words one ask may carry, in bytes (corpusd's own bound, internal/platform/published_ask.go). */
export const PROMPT_MAX_BYTES = 300;

/** How many stories an edition holds; the proxy's default for an ask. */
export const EDITION_STORY_LIMIT = 18;

/** The App Store page of Autoradio 1. */
export const AUTORADIO_APP_STORE_URL = 'https://apps.apple.com/app/autoradio-1/id6838500877';

/**
 * The example chips under the prompt bar. The first is the front page itself
 * (its prompt is the default, so it shows the live front list and asks
 * nothing); the others fill the bar with their prompt and ask the paper.
 */
export const EXAMPLE_CHIPS = [
  { id: 'front', label: 'Front page', prompt: DEFAULT_PROMPT },
  { id: 'ai', label: 'AI & agents', prompt: 'AI and agents: frontier models, labs, tooling, safety and policy' },
  { id: 'chips-energy', label: 'Semiconductors & energy', prompt: 'Semiconductors and energy: chips, fabs, power grids, data centers and supply chains' },
  { id: 'diplomacy', label: 'World diplomacy', prompt: 'World diplomacy: talks, treaties, sanctions, alliances and conflicts' },
  { id: 'markets', label: 'Markets & macro', prompt: 'Markets and macro: rates, inflation, currencies, earnings and central banks' },
  { id: 'science', label: 'Science & hardware', prompt: 'Science and hardware: research results, space, biotech, robotics and devices' },
];

const PUBLICATION_PREFIX = '/pub/texture/';

/** A prompt compared loosely: case, runs of space and trailing punctuation do not matter. */
function looseKey(text) {
  return String(text ?? '')
    .normalize('NFKC')
    .toLowerCase()
    .replace(/[‘’]/g, "'")
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/[\s.!?:;,]+$/, '');
}

/**
 * Whether the words are the default front-page prompt (or empty): they show
 * the live front list, and nothing is asked.
 */
export function isDefaultPrompt(text) {
  const key = looseKey(text);
  return key === '' || key === looseKey(DEFAULT_PROMPT);
}

/** The chip whose prompt these words are, or null. */
export function chipForPrompt(text) {
  const key = looseKey(text);
  if (!key) return null;
  return EXAMPLE_CHIPS.find((chip) => looseKey(chip.prompt) === key) || null;
}

function utf8Length(text) {
  return new TextEncoder().encode(text).length;
}

/**
 * The words trimmed, runs of space made one, and cut to PROMPT_MAX_BYTES on a
 * character boundary, so the ask is never refused for length.
 */
export function clampPrompt(text) {
  const words = String(text ?? '').replace(/\s+/g, ' ').trim();
  if (utf8Length(words) <= PROMPT_MAX_BYTES) return words;
  let out = '';
  for (const ch of words) {
    if (utf8Length(out + ch) > PROMPT_MAX_BYTES) break;
    out += ch;
  }
  return out.trim();
}

/** The ask URL for these words ('' when there is nothing to ask). */
export function askPath(text, limit = EDITION_STORY_LIMIT) {
  const q = clampPrompt(text);
  if (!q) return '';
  const n = Math.min(Math.max(Math.floor(Number(limit)) || EDITION_STORY_LIMIT, 1), 24);
  const params = new URLSearchParams();
  params.set('q', q);
  params.set('limit', String(n));
  return `/api/platform/publications/ask?${params}`;
}

function bareRouteOf(route) {
  const bare = typeof route?.bare === 'string' ? route.bare : '';
  if (bare.startsWith(PUBLICATION_PREFIX) && bare.length > PUBLICATION_PREFIX.length) return bare;
  // A route that only names a version still names the story.
  const permalink = typeof route?.permalink === 'string' ? route.permalink : '';
  if (permalink.startsWith(PUBLICATION_PREFIX)) {
    const slug = permalink.slice(PUBLICATION_PREFIX.length).split('/')[0];
    if (slug) return `${PUBLICATION_PREFIX}${slug}`;
  }
  return '';
}

function fusedScore(story) {
  // Reciprocal rank fusion of the two halves' ranks (1 is best, 0 is "not found").
  const k = 60;
  let score = 0;
  if (Number(story.keyword_rank) > 0) score += 1 / (k + Number(story.keyword_rank));
  if (Number(story.vector_rank) > 0) score += 1 / (k + Number(story.vector_rank));
  return score;
}

function updatedMs(story) {
  const ms = Date.parse(story.updated_at || '');
  return Number.isFinite(ms) ? ms : 0;
}

/**
 * The ask's answer as Autopaper story rows, best first: the stories the two
 * halves found, deduplicated by publication and by route, each with a real
 * /pub/texture/<slug> route (a row without one is dropped), in the order the
 * halves' ranks fuse to (ties to the newer story). Anything else, including
 * a null or malformed answer, is an empty list.
 * @param {unknown} payload the JSON of GET /api/platform/publications/ask
 * @param {number} [limit] the most rows to return
 * @returns {Array<{publication_id:string,title:string,dek:string,updated_at:string,version_count:number,latest_revision:number,route:{bare:string,permalink:string},kind?:string,author?:string,section?:string,sections?:string[],source_count?:number}>}
 */
export function mapAskStories(payload, limit = EDITION_STORY_LIMIT) {
  const raw = payload && typeof payload === 'object' && Array.isArray(payload.stories) ? payload.stories : [];
  const seenIds = new Set();
  const seenRoutes = new Set();
  const rows = [];
  raw.forEach((story, index) => {
    if (!story || typeof story !== 'object') return;
    const id = typeof story.publication_id === 'string' ? story.publication_id.trim() : '';
    const title = typeof story.title === 'string' ? story.title.replace(/\s+/g, ' ').trim() : '';
    const bare = bareRouteOf(story.route);
    if (!id || !title || !bare) return;
    if (seenIds.has(id) || seenRoutes.has(bare)) return;
    seenIds.add(id);
    seenRoutes.add(bare);
    const latest = Math.max(1, Math.floor(Number(story.latest_revision)) || 1);
    const versions = Math.max(1, Math.floor(Number(story.version_count)) || latest);
    const permalink = typeof story.route?.permalink === 'string' && story.route.permalink.startsWith(`${bare}/v`)
      ? story.route.permalink
      : `${bare}/v${latest}`;
    const row = {
      publication_id: id,
      title,
      dek: typeof story.dek === 'string' ? story.dek.replace(/\s+/g, ' ').trim() : '',
      updated_at: typeof story.updated_at === 'string' ? story.updated_at : '',
      version_count: versions,
      latest_revision: latest,
      route: { bare, permalink },
    };
    if (story.kind === 'opinion') {
      row.kind = 'opinion';
      if (typeof story.author === 'string' && story.author) row.author = story.author;
    }
    if (typeof story.section === 'string' && story.section) row.section = story.section;
    if (Number.isFinite(Number(story.source_count)) && Number(story.source_count) > 0) row.source_count = Number(story.source_count);
    rows.push({ row, score: fusedScore(story), index });
  });
  rows.sort((a, b) => b.score - a.score || updatedMs(b.row) - updatedMs(a.row) || a.index - b.index);
  const n = Math.max(0, Math.floor(Number(limit)) || EDITION_STORY_LIMIT);
  return rows.slice(0, n).map((r) => r.row);
}

/**
 * Ask the paper. Resolves to the rows (possibly none); rejects on a refused or
 * failed ask, so the page can say so instead of showing an empty edition as
 * if nothing were published on the subject.
 * @param {string} text the visitor's words
 * @param {{fetchImpl?: typeof fetch, signal?: AbortSignal, limit?: number}} [options]
 */
export async function askPaper(text, options = {}) {
  const path = askPath(text, options.limit);
  if (!path) return [];
  const doFetch = options.fetchImpl || fetch;
  const res = await doFetch(path, { credentials: 'omit', signal: options.signal });
  if (!res.ok) throw new Error(`ask returned ${res.status}`);
  return mapAskStories(await res.json(), options.limit);
}

/** The status line's words for a custom edition. */
export function editionStatusText(query, count) {
  const n = Math.max(0, Math.floor(Number(count)) || 0);
  const quoted = `“${clampPrompt(query)}”`;
  if (n === 0) return `No published stories match ${quoted} yet`;
  return `Custom edition for ${quoted} · ${n} cited ${n === 1 ? 'story' : 'stories'}`;
}

/**
 * Whether the public landing page is the page for this address: the site root
 * only, and not a launch of an app (?app=...). A deep link, a legal page, a
 * publication or an auth route is never the landing.
 */
export function isLandingAddress(pathname, search = '') {
  const path = String(pathname || '').replace(/\/+$/, '');
  if (path !== '') return false;
  const params = new URLSearchParams(search || '');
  return !params.has('app');
}
