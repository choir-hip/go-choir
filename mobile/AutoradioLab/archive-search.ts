export const CORPUS_PATH = '/api/platform/retrieval/search';
/** One space between words, no edges ("nvidia " and "nvidia" are the same query). */
export const normalizeQuery = (q: string): string => q.split(/\s+/).filter((x) => x !== '').join(' ');
const oneLine = (s: string): string => s.split(/\s+/).filter((x) => x !== '').join(' ');

export type CorpusHit = { route: string; title: string; snippet: string; address: string };

/** The answer of the route: hits in the server's order, without a hit that has no route or title or repeats a route. */
export function decodeCorpus(body: unknown): CorpusHit[] {
  if (body === null || typeof body !== 'object' || Array.isArray(body)) throw new Error('not a JSON object');
  const results = (body as { results?: unknown }).results;
  if (results === undefined || results === null) return [];
  if (!Array.isArray(results)) throw new Error('results is not a list');
  const seen = new Set<string>(), out: CorpusHit[] = [];
  for (const r of results) {
    if (r === null || typeof r !== 'object') continue;
    const o = r as { route_path?: unknown; title?: unknown; snippet?: unknown };
    const route = typeof o.route_path === 'string' ? o.route_path : '';
    const title = oneLine(typeof o.title === 'string' ? o.title : '');
    if (!route.startsWith('/') || title === '' || seen.has(route)) continue;
    seen.add(route);
    out.push({ route, title, snippet: corpusSnippet(typeof o.snippet === 'string' ? o.snippet : '', title), address: `pub:${route}` });
  }
  return out;
}

/** A few words of the story around the match: one line, markdown marks dropped, 140 characters; the story's own heading is not repeated. */
export function corpusSnippet(s: string, title: string): string {
  let t = oneLine(s.replace(/#/g, '').replace(/\*/g, ''));
  while (t.startsWith('.')) t = t.slice(1);
  t = t.trim();
  if (t.toLowerCase().startsWith(title.toLowerCase())) t = t.slice(title.length).trim();
  return t.length > 140 ? t.slice(0, 139) + '…' : t;
}

export type Row = { address: string; title: string; kind: string; detail: string };
/** The hits as launcher rows: a story each, after `local` rows, none repeated by address. */
export function corpusRows(hits: CorpusHit[], local: Row[]): Row[] {
  const seen = new Set(local.map((r) => r.address));
  const out = [...local];
  for (const h of hits) if (!seen.has(h.address)) { seen.add(h.address); out.push({ address: h.address, title: h.title, kind: 'story', detail: h.snippet }); }
  return out;
}

export type CorpusStatus = { state: 'idle' | 'done' | 'failed'; hits: CorpusHit[] };
/** The paper-wide search: one public GET (no sign-in), never throws; a failure is `failed`, and the local hits stay. */
export async function searchPaper(query: string, get: (path: string, query: Record<string, string>) => Promise<unknown>): Promise<CorpusStatus> {
  const q = normalizeQuery(query);
  if (q === '') return { state: 'idle', hits: [] };
  try { return { state: 'done', hits: decodeCorpus(await get(CORPUS_PATH, { q })) }; } catch { return { state: 'failed', hits: [] }; }
}
/** The note under the hits: empty when there is nothing to say. */
export function corpusNote(s: CorpusStatus, hasHits: boolean): string {
  if (s.state === 'failed') return 'Could not search the paper right now. Check your connection and try again.';
  if (s.state === 'done') return s.hits.length === 0 && !hasHits ? 'Nothing found in the paper.' : '';
  return '';
}
