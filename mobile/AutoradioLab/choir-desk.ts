// The Choir Desk's data: `choir.desk.snapshot.v0` (choir-desk-types.contract, docs/design/choir-desk-rlm-api-v0-2026-12-22.md).
// The shipped snapshot (written by scripts/choir-desk-snapshot.py) answers on open, offline included. A refresh asks the desk route a
// future RLM would serve (it does not exist yet) and keeps the shipped data when the answer fails or is another shape. The front page is
// the public route, read live. No sign-in, no key, no clock, no randomness. Failure list: choir-desk.test.ts.
import shipped from './choir-desk-snapshot.json';
import { getJSON } from './api.ts';
import { localPageWithoutAPI } from './origin.ts';
import { layoutChoirGraph, pipelineGraphFromSnapshot, type ChoirGraphLayout } from './choir-desk-graph.ts';

export const SCHEMA_VERSION = 'choir.desk.snapshot.v0';
const SNAPSHOT_PATH = '/api/desk/choir/snapshot';
const FRONT_PATH = '/api/platform/publications/front';
const DEADLINE_MS = 8000;

// ---- validation: every declared field with its type, nothing else (an answer must have exactly its declared shape) ----

type Check<T> = (v: unknown) => T;
const fail = (): never => { throw new Error('choir desk: not the declared shape'); };
const s: Check<string> = (v) => (typeof v === 'string' ? v : fail());
const n: Check<number> = (v) => (typeof v === 'number' && Number.isFinite(v) ? v : fail());
const b: Check<boolean> = (v) => (typeof v === 'boolean' ? v : fail());
const list = <T>(c: Check<T>): Check<T[]> => (v) => (Array.isArray(v) ? v.map(c) : fail());
type Shaped<F extends Record<string, Check<unknown>>> = { [K in keyof F]: ReturnType<F[K]> };
const shape = <F extends Record<string, Check<unknown>>>(fields: F): Check<Shaped<F>> => (v) => {
  if (typeof v !== 'object' || v === null || Array.isArray(v)) return fail();
  const out: Record<string, unknown> = {};
  for (const key of Object.keys(fields)) out[key] = fields[key]((v as Record<string, unknown>)[key]);
  return out as Shaped<F>;
};

const story = shape({ title: s, dek: s, section: s, updatedAt: s, sources: n, route: s });
const claim = shape({ id: s, p: n, status: s, outcome: s, brier: n, summary: s });
const snapshotShape = shape({
  schemaVersion: s,
  meta: shape({ generatedAt: s, repoHead: s, deploySha: s, paperSha: s, appStoreVersion: s, nativeCeiling: s }),
  paper: shape({
    measured: b, healthStatus: s, httpStatus: n, oomKills: n, rssGiB: n, memAvailGiB: n, newestStoryMin: n, readPoolWaitMs: n,
    openAlerts: list(s), reasons: list(s), bottlenecks: list(shape({ title: s, status: s, slice: s, detail: s })),
  }),
  campaign: shape({
    focus: s,
    stations: list(shape({ id: s, level: s, category: s, status: s, tone: s, name: s, summary: s, done: s, inflight: s, next: s })),
    releases: list(shape({ version: s, title: s, client: s, platform: s, status: s })),
  }),
  learning: shape({
    strokes: list(shape({ name: s, rule: s, wiring: s, invariant: s })),
    worldMachineLaws: list(shape({ id: s, name: s, rule: s, status: s })),
    calibration: shape({ settledCount: n, openCount: n, meanBrier: n, recentClaims: list(claim) }),
  }),
  architecture: shape({
    pipelineStages: list(shape({ phase: s, name: s, detail: s })),
    slices: list(shape({ id: s, title: s, status: s, detail: s })),
    deletions: list(shape({ path: s, replacement: s, status: s })),
  }),
  docs: shape({ items: list(shape({ path: s, title: s, standing: s, role: s, summary: s })) }),
  bigPicture: shape({
    ontology: list(shape({ word: s, today: s, wanted: s })),
    sequence: list(shape({ name: s, detail: s })),
    levels: list(shape({ level: s, name: s, detail: s })),
  }),
  liveFront: shape({ source: s, status: s, stories: list(story) }),
});

// The answers' types, from the checks above: the build holds `sources` in app.ts to the Contract shapes, so a drift fails there.
export type ChoirDeskSnapshot = ReturnType<typeof snapshotShape>;
export type ChoirPaper = ChoirDeskSnapshot['paper'];
export type ChoirStation = ChoirDeskSnapshot['campaign']['stations'][number];
export type ChoirClaim = ChoirDeskSnapshot['learning']['calibration']['recentClaims'][number];
export type ChoirStory = ReturnType<typeof story>;
export type ChoirFront = { source: string; status: string; stories: ChoirStory[] };
export type ChoirKpi = { id: string; label: string; value: string; tone: string };
export type ChoirDoc = ChoirDeskSnapshot['docs']['items'][number];
export type ChoirDocSection = { label: string; body: string };
export type ChoirDocPreview = {
  path: string;
  title: string;
  standing: string;
  role: string;
  summary: string;
  sections: ChoirDocSection[];
  notice: string;
};
export type ChoirDeskView = { origin: string; note: string; kpis: ChoirKpi[]; recentBrier: number; snapshot: ChoirDeskSnapshot; pipelineGraph: ChoirGraphLayout };

/** The document as a `choir.desk.snapshot.v0`, or null: another version or any wrong field rejects the whole of it. */
export function normalizeSnapshot(raw: unknown): ChoirDeskSnapshot | null {
  try {
    const doc = snapshotShape(raw);
    return doc.schemaVersion === SCHEMA_VERSION ? doc : null;
  } catch { return null; }
}

// ---- derived facts ----

const CATEGORIES = ['core', 'surfaces', 'media'];

export function filterStations(stations: readonly ChoirStation[], filter: string): ChoirStation[] {
  return CATEGORIES.includes(filter) ? stations.filter((x) => x.category === filter) : stations.slice();
}

/** (p - outcome)^2 for a claim settled true or false; -1 otherwise (scripts/check-entries: partial and lapsed carry none). */
export function claimBrier(p: number, outcome: string): number {
  if (outcome !== 'true' && outcome !== 'false') return -1;
  return (p - (outcome === 'true' ? 1 : 0)) ** 2;
}

export function meanBrier(claims: readonly ChoirClaim[]): number {
  const scored = claims.filter((c) => c.status === 'settled' && c.brier >= 0);
  return scored.length === 0 ? -1 : scored.reduce((sum, c) => sum + c.brier, 0) / scored.length;
}

const figure = (v: number, unit = ''): string => (v < 0 ? 'n/a' : `${v}${unit}`);
const HEALTH_TONE: Record<string, string> = { ok: 'ok', degraded: 'warn', broken: 'bad' };

// ---- the Docs tab's read-only document preview ----

/** The one notice every doc preview carries: previewing never writes the source file. */
export const DOC_PREVIEW_NOTICE = 'Read-only preview — source file unchanged';

/** Split a document summary into formatted sections: Markdown-like `#` headings start sections, plain lines stay Summary paragraphs. */
export function docSections(summary: string): ChoirDocSection[] {
  const text = typeof summary === 'string' ? summary : '';
  if (text.trim() === '') return [{ label: 'Summary', body: 'No summary in this snapshot.' }];
  const out: ChoirDocSection[] = [];
  let label = 'Summary';
  let lines: string[] = [];
  const push = (): void => {
    const body = lines.join('\n').trim();
    if (body !== '') out.push({ label, body });
    lines = [];
  };
  for (const raw of text.split('\n')) {
    const heading = /^\s{0,3}#{1,6}\s+(.+?)\s*#*\s*$/.exec(raw);
    if (heading) {
      push();
      label = heading[1].trim() || 'Section';
    } else {
      lines.push(raw);
    }
  }
  push();
  return out.length > 0 ? out : [{ label: 'Summary', body: text.trim() }];
}

/** A read-only preview of one governing doc from the snapshot's docs list, or null when the path is not listed. Never mutates input. */
export function docPreview(items: readonly ChoirDoc[], path: string): ChoirDocPreview | null {
  if (typeof path !== 'string' || path === '' || !Array.isArray(items)) return null;
  const doc = items.find((x) => x && x.path === path);
  if (!doc) return null;
  const summary = typeof doc.summary === 'string' ? doc.summary : '';
  return {
    path: doc.path,
    title: doc.title,
    standing: doc.standing !== '' ? doc.standing : 'not recorded',
    role: doc.role !== '' ? doc.role : 'document',
    summary,
    sections: docSections(summary),
    notice: DOC_PREVIEW_NOTICE,
  };
}

export type DocPreviewSelection = { path: string; preview: ChoirDocPreview | null };

/** Select a doc (or toggle it closed when it is already selected) for the Docs tab's read-only preview. */
export function selectDocPreview(items: readonly ChoirDoc[], currentPath: string, path: string): DocPreviewSelection {
  const next = currentPath === path ? '' : path;
  return { path: next, preview: docPreview(items, next) };
}

/** Close the Docs tab's read-only preview. */
export function closeDocPreview(): DocPreviewSelection {
  return { path: '', preview: null };
}

export function deskKpis(p: ChoirPaper): ChoirKpi[] {
  const health = p.measured ? p.healthStatus : 'not measured';
  const kpi = (id: string, label: string, value: string, tone = 'neutral'): ChoirKpi => ({ id, label, value, tone });
  // An unmeasured figure is left out: the public tier carries none of the exact operations figures.
  return [
    kpi('health', 'Paper health', health, p.measured ? HEALTH_TONE[p.healthStatus] ?? 'neutral' : 'neutral'),
    kpi('http', 'Paper HTTP', figure(p.httpStatus)),
    kpi('story', 'Newest story', figure(p.newestStoryMin, ' min')),
    kpi('oom', 'OOM kills this boot', figure(p.oomKills), p.oomKills > 0 ? 'bad' : 'neutral'),
    kpi('rss', 'Computer memory', figure(p.rssGiB, ' GiB')),
    kpi('avail', 'Memory available', figure(p.memAvailGiB, ' GiB')),
  ].filter((k) => k.value !== 'n/a');
}

// ---- the front page, live ----

export function parseFront(body: unknown): ChoirStory[] {
  const rows = (body as { stories?: unknown } | null)?.stories;
  if (!Array.isArray(rows)) return [];
  const out: ChoirStory[] = [];
  for (const row of rows) {
    const r = (row ?? {}) as { title?: unknown; dek?: unknown; section?: unknown; updated_at?: unknown; source_count?: unknown; route?: { bare?: unknown } };
    const route = typeof r.route?.bare === 'string' ? r.route.bare : '';
    if (typeof r.title !== 'string' || r.title === '' || !route.startsWith('/pub/')) continue;
    const text = (v: unknown): string => (typeof v === 'string' ? v : '');
    out.push({ title: r.title, dek: text(r.dek), section: text(r.section), updatedAt: text(r.updated_at), sources: typeof r.source_count === 'number' ? r.source_count : 0, route });
    if (out.length >= 8) break;
  }
  return out;
}

const shippedDoc = (): ChoirDeskSnapshot => normalizeSnapshot(shipped) ?? fail();

let lastLive: ChoirStory[] = [];
let server: ChoirDeskSnapshot | null = null;

/** Tests, and nothing else: forget what was read from the network. */
export function forgetChoirDesk(): void { lastLive = []; server = null; }

/** Why the front page is not live: said plainly on a local web page, which choir.news does not let read it. */
const unread = (): string => (localPageWithoutAPI()
  ? 'choir.news does not let a page on this machine read it, so these are the shipped snapshot\u2019s stories.'
  : 'The front page could not be read just now.');

export async function choirFront(_tick: number): Promise<ChoirFront> {
  try {
    const stories = parseFront((await getJSON(FRONT_PATH, { limit: 8 }, DEADLINE_MS)).body);
    if (stories.length > 0) {
      lastLive = stories;
      return { source: 'live', status: '', stories };
    }
  } catch { /* offline, refused or not JSON: the fallbacks below */ }
  if (lastLive.length > 0) return { source: 'cached', status: unread(), stories: lastLive };
  const stories = shippedDoc().liveFront.stories;
  return { source: stories.length > 0 ? 'snapshot' : 'empty', status: unread(), stories };
}

export async function choirDesk(filter: string, tick: number): Promise<ChoirDeskView> {
  let note = '';
  if (tick > 0) {
    let next: ChoirDeskSnapshot | null = null;
    try { next = normalizeSnapshot((await getJSON(SNAPSHOT_PATH, {}, DEADLINE_MS)).body); } catch { /* no such route yet, or offline */ }
    if (next) server = next;
    else note = 'No newer desk data from the server.';
  }
  const doc = server ?? shippedDoc();
  return {
    origin: server ? 'server' : 'snapshot',
    note,
    kpis: deskKpis(doc.paper),
    recentBrier: Math.round(meanBrier(doc.learning.calibration.recentClaims) * 10000) / 10000,
    snapshot: { ...doc, campaign: { ...doc.campaign, stations: filterStations(doc.campaign.stations, filter) } },
    pipelineGraph: layoutChoirGraph(pipelineGraphFromSnapshot(doc)),
  };
}
