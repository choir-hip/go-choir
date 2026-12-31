// Pure landing-edition helper for the Exact 3 Public Landing Page on choir.news.
// Ports frontend/src/lib/landing-edition.js and maps ask results directly into
// Exact 3's Track shape so any composed story opens straight in the Story Viewer.
import { storyImage } from '../AutoradioLab/artwork.ts';
import { publicationRoute } from './publication-route.ts';

export const DEFAULT_PROMPT = "Today's front page: global news, AI, science, markets, and primary sources";
export const PROMPT_MAX_BYTES = 300;
export const EDITION_STORY_LIMIT = 18;
export const EDITION_MAX_AGE_DAYS = 14;
export const EDITION_RECENCY_HALF_LIFE_DAYS = 3;
export const AUTORADIO_APP_STORE_URL = 'https://apps.apple.com/app/autoradio-1/id6838500877';

export type LandingChip = {
  id: string;
  label: string;
  prompt: string;
};

export type LandingTrack = {
  imageUrl: string;
  imageAlt: string;
  imageCredit: string;
  id: string;
  title: string;
  dek: string;
  route: string;
  clipVersion: number;
  articleRevision: number;
  show: string;
  episodeTitle: string;
  quote: string;
  record: string;
  start: number;
  end: number;
  durationSeconds: number;
};

export type LandingEditionResult = {
  query: string;
  tick: number;
  rows: LandingTrack[];
  statusText: string;
  chipId: string;
};

export type LandingMeta = {
  defaultPrompt: string;
  appStoreUrl: string;
  todayLabel: string;
  chips: LandingChip[];
};

export const EXAMPLE_CHIPS: LandingChip[] = [
  { id: 'front', label: 'Front page', prompt: DEFAULT_PROMPT },
  { id: 'ai', label: 'AI & agents', prompt: 'AI and agents: frontier models, labs, tooling, safety and policy' },
  { id: 'chips-energy', label: 'Semiconductors & energy', prompt: 'Semiconductors and energy: chips, fabs, power grids, data centers and supply chains' },
  { id: 'diplomacy', label: 'World diplomacy', prompt: 'World diplomacy: talks, treaties, sanctions, alliances and conflicts' },
  { id: 'markets', label: 'Markets & macro', prompt: 'Markets and macro: rates, inflation, currencies, earnings and central banks' },
  { id: 'science', label: 'Science & hardware', prompt: 'Science and hardware: research results, space, biotech, robotics and devices' },
];

const PUBLICATION_PREFIX = '/pub/texture/';
const DAY_MS = 24 * 60 * 60 * 1000;

function looseKey(text: string): string {
  return String(text ?? '')
    .normalize('NFKC')
    .toLowerCase()
    .replace(/[‘’]/g, "'")
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/[\s.!?:;,]+$/, '');
}

function utf8Length(text: string): number {
  return new TextEncoder().encode(text).length;
}

export function clampPrompt(text: string): string {
  const words = String(text ?? '').replace(/\s+/g, ' ').trim();
  if (utf8Length(words) <= PROMPT_MAX_BYTES) return words;
  let out = '';
  for (const ch of words) {
    if (utf8Length(out + ch) > PROMPT_MAX_BYTES) break;
    out += ch;
  }
  return out.trim();
}

export function isDefaultPrompt(text: string): boolean {
  const key = looseKey(text);
  return key === '' || key === looseKey(DEFAULT_PROMPT);
}

export function chipForPrompt(text: string): LandingChip | null {
  const key = looseKey(text);
  if (!key) return null;
  return EXAMPLE_CHIPS.find((chip) => looseKey(chip.prompt) === key) ?? null;
}

export function askPath(text: string, limit = EDITION_STORY_LIMIT): string {
  const q = clampPrompt(text);
  if (!q) return '';
  const n = Math.min(Math.max(Math.floor(Number(limit)) || EDITION_STORY_LIMIT, 1), 24);
  const params = new URLSearchParams();
  params.set('q', q);
  params.set('limit', String(n));
  return `/api/platform/publications/ask?${params}`;
}

export function storyAgeDays(updatedAt: string, now: number): number {
  const ms = Date.parse(typeof updatedAt === 'string' ? updatedAt : '');
  if (!Number.isFinite(ms) || !Number.isFinite(now)) return Infinity;
  return Math.max(0, (now - ms) / DAY_MS);
}

export function recencyWeight(ageDays: number, halfLifeDays = EDITION_RECENCY_HALF_LIFE_DAYS): number {
  if (!Number.isFinite(ageDays)) return 0;
  return Math.pow(0.5, Math.max(0, ageDays) / halfLifeDays);
}

function bareRouteOf(route: unknown): string {
  const r = route as { bare?: unknown; permalink?: unknown } | null | undefined;
  const bare = typeof r?.bare === 'string' ? r.bare : '';
  if (bare.startsWith(PUBLICATION_PREFIX) && publicationRoute.test(bare)) return bare;
  const permalink = typeof r?.permalink === 'string' ? r.permalink : '';
  if (permalink.startsWith(PUBLICATION_PREFIX)) {
    const slug = permalink.slice(PUBLICATION_PREFIX.length).split('/')[0];
    const candidate = slug ? `${PUBLICATION_PREFIX}${slug}` : '';
    if (candidate && publicationRoute.test(candidate)) return candidate;
  }
  return '';
}

function fusedScore(story: { keyword_rank?: unknown; vector_rank?: unknown }): number {
  const k = 60;
  let score = 0;
  if (Number(story.keyword_rank) > 0) score += 1 / (k + Number(story.keyword_rank));
  if (Number(story.vector_rank) > 0) score += 1 / (k + Number(story.vector_rank));
  return score;
}

function updatedMs(updatedAt: string): number {
  const ms = Date.parse(updatedAt || '');
  return Number.isFinite(ms) ? ms : 0;
}

export function mapAskStoriesToTracks(
  payload: unknown,
  limit = EDITION_STORY_LIMIT,
  options: { now?: number; maxAgeDays?: number } = {},
): LandingTrack[] {
  const now = Number.isFinite(options?.now) ? options.now! : Date.now();
  const maxAgeDays =
    Number.isFinite(options?.maxAgeDays) && options.maxAgeDays! > 0
      ? options.maxAgeDays!
      : EDITION_MAX_AGE_DAYS;
  const raw =
    payload && typeof payload === 'object' && Array.isArray((payload as { stories?: unknown }).stories)
      ? ((payload as { stories: unknown[] }).stories)
      : [];
  const seenIds = new Set<string>();
  const seenRoutes = new Set<string>();
  const rows: { track: LandingTrack; updatedAt: string; age: number; score: number; relevance: number; index: number }[] = [];

  raw.forEach((item, index) => {
    if (!item || typeof item !== 'object') return;
    const story = item as Record<string, unknown>;
    const id = typeof story.publication_id === 'string' ? story.publication_id.trim() : '';
    const title = typeof story.title === 'string' ? story.title.replace(/\s+/g, ' ').trim() : '';
    const bare = bareRouteOf(story.route);
    if (!id || !title || !bare) return;
    if (seenIds.has(id) || seenRoutes.has(bare)) return;
    seenIds.add(id);
    seenRoutes.add(bare);

    const latest = Math.max(1, Math.floor(Number(story.latest_revision)) || 1);
    const dek = typeof story.dek === 'string' ? story.dek.replace(/\s+/g, ' ').trim() : '';
    const updatedAt = typeof story.updated_at === 'string' ? story.updated_at : '';
    const section = typeof story.section === 'string' && story.section.trim() ? story.section.trim() : 'Autopaper';
    const art = storyImage(
      typeof story.image_url === 'string' ? story.image_url : null,
      typeof story.image_alt === 'string' ? story.image_alt : null,
      story.image_provenance,
    );

    const track: LandingTrack = {
      imageUrl: art?.url ?? '',
      imageAlt: art?.alt ?? '',
      imageCredit: art?.credit ?? '',
      id: `ask:${bare}`,
      title,
      dek,
      route: bare,
      clipVersion: 0,
      articleRevision: latest,
      show: section,
      episodeTitle: dek ? 'Story summary' : 'Headline',
      quote: dek,
      record: '',
      start: 0,
      end: 0,
      durationSeconds: 0,
    };

    const age = storyAgeDays(updatedAt, now);
    const relevance = fusedScore(story);
    rows.push({ track, updatedAt, age, score: relevance * recencyWeight(age), relevance, index });
  });

  const fresh = rows.filter((r) => r.age <= maxAgeDays);
  const pool = fresh.length > 0 ? fresh : rows;
  pool.sort((a, b) =>
    fresh.length > 0
      ? b.score - a.score || updatedMs(b.updatedAt) - updatedMs(a.updatedAt) || a.index - b.index
      : a.age - b.age || b.relevance - a.relevance || a.index - b.index,
  );
  const n = Math.max(0, Math.floor(Number(limit)) || EDITION_STORY_LIMIT);
  return pool.slice(0, n).map((r) => r.track);
}

export function editionStatusText(query: string, count: number): string {
  const n = Math.max(0, Math.floor(Number(count)) || 0);
  const quoted = `“${clampPrompt(query)}”`;
  if (n === 0) return `No published stories match ${quoted} yet`;
  return `Custom edition for ${quoted} · ${n} cited ${n === 1 ? 'story' : 'stories'}`;
}

const WEEKDAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const MONTHS = [
  'January', 'February', 'March', 'April', 'May', 'June',
  'July', 'August', 'September', 'October', 'November', 'December',
];

export function formatLandingDate(nowMs = Date.now()): string {
  const d = new Date(Number.isFinite(nowMs) ? nowMs : Date.now());
  if (Number.isNaN(d.getTime())) return '';
  return `${WEEKDAYS[+d.getDay()]}, ${MONTHS[+d.getMonth()]} ${d.getDate()}, ${d.getFullYear()}`;
}

export function landingInfo(nowMs = Date.now()): LandingMeta {
  return {
    defaultPrompt: DEFAULT_PROMPT,
    appStoreUrl: AUTORADIO_APP_STORE_URL,
    todayLabel: formatLandingDate(nowMs),
    chips: EXAMPLE_CHIPS.map((c) => ({ ...c })),
  };
}

export type AskPaperOptions = {
  origin?: string;
  fetchImpl?: typeof fetch;
  signal?: AbortSignal;
  limit?: number;
  now?: number;
};

export async function askPaperEdition(
  query: string,
  signalOrOptions?: AbortSignal | AskPaperOptions,
): Promise<LandingTrack[]> {
  const options: AskPaperOptions =
    signalOrOptions && typeof (signalOrOptions as AbortSignal).aborted === 'boolean'
      ? { signal: signalOrOptions as AbortSignal }
      : (signalOrOptions as AskPaperOptions | undefined) ?? {};
  const rel = askPath(query, options.limit);
  if (!rel) return [];
  const origin = (options.origin ?? '').replace(/\/+$/, '');
  const url = origin ? `${origin}${rel}` : rel;
  const doFetch = options.fetchImpl ?? fetch;
  const res = await doFetch(url, { credentials: 'omit', signal: options.signal });
  if (!res.ok) throw new Error(`ask returned ${res.status}`);
  return mapAskStoriesToTracks(await res.json(), options.limit, { now: options.now });
}

let activeAsk: AbortController | null = null;

export function cancelLandingAsk(): boolean {
  if (!activeAsk) return false;
  activeAsk.abort();
  activeAsk = null;
  return true;
}

export async function composeLandingEdition(
  query: string,
  tick: number,
  options: { origin?: string; fetchImpl?: typeof fetch; now?: number } = {},
): Promise<LandingEditionResult> {
  cancelLandingAsk();
  const clamped = clampPrompt(query);
  if (isDefaultPrompt(clamped)) {
    return { query: '', tick, rows: [], statusText: '', chipId: 'front' };
  }
  const controller = new AbortController();
  activeAsk = controller;
  try {
    const rows = await askPaperEdition(clamped, {
      origin: options.origin,
      fetchImpl: options.fetchImpl,
      signal: controller.signal,
      now: options.now,
    });
    return {
      query: clamped,
      tick,
      rows,
      statusText: editionStatusText(clamped, rows.length),
      chipId: chipForPrompt(clamped)?.id ?? '',
    };
  } finally {
    if (activeAsk === controller) activeAsk = null;
  }
}
