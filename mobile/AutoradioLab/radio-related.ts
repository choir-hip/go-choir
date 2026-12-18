// Related stories & segments for the Autoradio page: the pure derivation from data the phone already holds (the
// Autopaper front list and the clip rows loaded for the page). No clock, no network, no layout: the caller hands in the
// on-air entry's title/address/built-on list and the raw `pfront`/`hearClips` values.
//
// Failure list (radio-related.test.ts):
//  R1 canonical `pub:` addresses: leading slash and `/pub/` vs `pub/` vs bare `texture/` normalize to one key; versions strip.
//  R2 the entry on air and every story it was built on are excluded from related rows (including leading-slash duplicates).
//  R3 up to four deduplicated rows, ranked by same section/topic, shared entities and strong title/dek token overlap.
//  R4 a podcast clip held for a related story annotates that row as Podcast with its show and length; an unmatched clip adds none.
//  R5 every row carries the address to open and the story route/queue kind that adds it to `Up next`.

export type RadioRelatedRow = {
  id: string;
  kind: string;
  kindLabel: string;
  title: string;
  meta: string;
  address: string;
  route: string;
  playable: boolean;
  queueKind: string;
};

/** The parts of the shapes the derivation reads (paper-types.contract PaperFront, podcast-types.contract ClipRows). */
export type RelatedFrontData = {
  bands?: { items?: { route?: string; title?: string; dek?: string; section?: string; entityLabels?: string }[] }[];
  sections?: { id?: string; label?: string }[];
  routes?: string[];
  titles?: string[];
};
export type RelatedClipsData = {
  rows?: { clipID?: string; show?: string; episode?: string; length?: string; quote?: string; story?: string; episodeOnly?: boolean }[];
};

export type RelatedInput = {
  title: string;
  address: string;
  source?: string;
  builtOn?: { title?: string; address?: string }[];
  excludeAddresses?: string[];
  sentence?: string;
  front?: unknown;
  clips?: unknown;
  limit?: number;
};

const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);

/** A `pub:` address in one form: no version suffix, no leading `/`, and a bare `texture/...` route under `pub/`.
 *  `openPage` then opens `/pub/texture/<slug>` (the server normalizes the leading slash in any case). */
export function canonicalPub(ref: string): string {
  const s = ref.trim();
  if (!s.startsWith('pub:')) return s;
  let body = s.slice(4).trim();
  body = body.replace(/@[^/]*$/, '').replace(/\/v\d+$/, '');
  body = body.replace(/^\/+/, '');
  if (body.startsWith('texture/')) body = 'pub/' + body;
  return body === '' ? '' : 'pub:' + body;
}

// Hoisted: a regex literal with a \p{...} class is compiled at each evaluation by Hermes, and this runs on every page ask.
const WORD = /[\p{L}\p{N}]+/gu;
const NON_WORD = /[^\p{L}\p{N}]+/gu;
const STOP = new Set(['the', 'and', 'for', 'with', 'that', 'this', 'from', 'into', 'about', 'after', 'before', 'over', 'under', 'again', 'against', 'between', 'during', 'through', 'above', 'below', 'its', 'are', 'was', 'were', 'been', 'being', 'has', 'have', 'had', 'does', 'did', 'will', 'would', 'can', 'could', 'should', 'not', 'but', 'out', 'off', 'all', 'any', 'more', 'most', 'some', 'such', 'only', 'own', 'same', 'too', 'very', 'just', 'also', 'new', 'says', 'said']);

/** Lower-case content words (letters/digits, at least three letters, stop words dropped). */
export function wordsOf(s: string): string[] {
  const out: string[] = [];
  for (const w of s.toLowerCase().match(WORD) ?? []) {
    if (w.length >= 3 && !STOP.has(w)) out.push(w);
  }
  return out;
}
const titleKey = (s: string): string => s.toLowerCase().replace(NON_WORD, ' ').trim();

type Item = { route: string; title: string; dek: string; section: string; sectionLabel: string; entityLabels: string[]; rank: number };
type ClipNote = { show: string; episode: string; length: string; quote: string };

function frontItems(front: unknown): Item[] {
  const f = obj(front);
  const labels = new Map<string, string>();
  for (const s of arr(f.sections)) { const o = obj(s); const id = str(o.id).trim(), label = str(o.label).trim(); if (id !== '' && label !== '') labels.set(id, label); }
  const out: Item[] = [];
  const seen = new Set<string>();
  const add = (routeRaw: string, titleRaw: string, dek: string, section: string, entityLabels: string): void => {
    const route = routeRaw.trim(), title = titleRaw.trim();
    if (route === '' || title === '') return;
    const address = canonicalPub('pub:' + route);
    if (address === '' || seen.has(address)) return;
    seen.add(address);
    const sec = section.trim();
    out.push({
      route, title, dek: dek.trim(), section: sec, sectionLabel: labels.get(sec) ?? sec,
      entityLabels: entityLabels.split(/[,;|·]/).map((x) => x.trim()).filter((x) => x !== ''), rank: out.length,
    });
  };
  for (const b of arr(f.bands)) {
    const bo = obj(b);
    for (const it of arr(bo.items)) {
      const o = obj(it);
      add(str(o.route), str(o.title), str(o.dek), str(o.section), str(o.entityLabels));
    }
  }
  const routes = arr(f.routes), titles = arr(f.titles);
  const n = Math.min(routes.length, titles.length);
  for (let i = 0; i < n; i++) add(str(routes[i]), str(titles[i]), '', '', '');
  return out;
}

function clipsByStory(clips: unknown): Map<string, ClipNote> {
  const out = new Map<string, ClipNote>();
  for (const r of arr(obj(clips).rows)) {
    const o = obj(r);
    const key = titleKey(str(o.story));
    if (key === '' || out.has(key)) continue;
    out.set(key, { show: str(o.show).trim(), episode: str(o.episode).trim(), length: str(o.length).trim(), quote: str(o.quote).trim() });
  }
  return out;
}

let relatedMemo: { front: unknown; clips: unknown; key: string; rows: RadioRelatedRow[] } | undefined;

/** Up to four related stories (with a podcast clip annotation when the phone holds one for that story), ranked for the entry on air. */
export function relatedFor(input: RelatedInput): RadioRelatedRow[] {
  const limit = Math.max(0, Math.min(8, input.limit ?? 4));
  if (limit === 0) return [];
  const builtOn = input.builtOn ?? [];
  const excludeAddresses = input.excludeAddresses ?? [];
  const memoKey = `${limit}|${(input.title ?? '').trim()}|${(input.address ?? '').trim()}|${builtOn.map((b) => `${b.address ?? ''}:${b.title ?? ''}`).join(',')}|${excludeAddresses.join(',')}`;
  if (relatedMemo && relatedMemo.front === input.front && relatedMemo.clips === input.clips && relatedMemo.key === memoKey) return relatedMemo.rows;
  const items = frontItems(input.front);
  if (items.length === 0) { relatedMemo = { front: input.front, clips: input.clips, key: memoKey, rows: [] }; return []; }
  const clips = clipsByStory(input.clips);

  const currentTitle = (input.title ?? '').trim();
  const excludedAddrs = new Set<string>();
  const excludedTitles = new Set<string>();
  const addExcluded = (address: string | undefined): void => {
    const c = canonicalPub((address ?? '').trim());
    if (c.startsWith('pub:')) excludedAddrs.add(c);
  };
  addExcluded(input.address);
  for (const b of builtOn) addExcluded(b.address);
  const queuedAddrs = new Set<string>();
  for (const a of excludeAddresses) { const c = canonicalPub(a.trim()); if (c.startsWith('pub:')) queuedAddrs.add(c); }
  for (const t of [currentTitle, ...builtOn.map((b) => (b.title ?? '').trim())]) {
    const k = titleKey(t);
    if (k !== '') excludedTitles.add(k);
  }

  // The current story's section and entities (and its built-on stories') give topical context even when the desk's
  // entry carries no section itself.
  const currentSections = new Set<string>();
  const currentEntities = new Set<string>();
  for (const it of items) {
    const address = canonicalPub('pub:' + it.route);
    if (!excludedAddrs.has(address) && !excludedTitles.has(titleKey(it.title))) continue;
    if (it.section !== '') currentSections.add(it.section);
    for (const l of it.entityLabels) { const k = l.toLowerCase(); if (k !== '') currentEntities.add(k); }
  }
  const currentTokens = new Set<string>();
  for (const t of [currentTitle, ...builtOn.map((b) => (b.title ?? '').trim())]) for (const w of wordsOf(t)) currentTokens.add(w);

  const scored: { item: Item; score: number }[] = [];
  for (const item of items) {
    const address = canonicalPub('pub:' + item.route);
    if (excludedAddrs.has(address) || queuedAddrs.has(address) || excludedTitles.has(titleKey(item.title))) continue;
    const sameSection = item.section !== '' && currentSections.has(item.section);
    const sharedEntities = item.entityLabels.filter((l) => currentEntities.has(l.toLowerCase())).length;
    const itemTokens = new Set<string>([...wordsOf(item.title), ...wordsOf(item.dek)]);
    const shared = [...currentTokens].filter((w) => itemTokens.has(w));
    const strong = sameSection || sharedEntities > 0 || shared.length >= 2 || (shared.length === 1 && shared[0].length >= 6);
    if (!strong) continue;
    scored.push({ item, score: (sameSection ? 10 : 0) + sharedEntities * 6 + shared.length * 3 });
  }
  scored.sort((a, b) => b.score - a.score || a.item.rank - b.item.rank);

  const rows: RadioRelatedRow[] = [];
  const seen = new Set<string>();
  for (const { item } of scored) {
    if (rows.length >= limit) break;
    const address = canonicalPub('pub:' + item.route);
    if (seen.has(address)) continue;
    seen.add(address);
    const clip = clips.get(titleKey(item.title));
    const section = item.sectionLabel || item.section;
    const meta = clip
      ? [clip.show, clip.length, section].filter((x) => x !== '').join(' · ')
      : [section, item.dek].filter((x) => x !== '').join(' · ');
    rows.push({
      id: address,
      kind: clip ? 'clip' : 'story',
      kindLabel: clip ? 'Podcast' : 'Story',
      title: item.title,
      meta,
      address,
      route: item.route,
      playable: true,
      queueKind: 'story',
    });
  }
  relatedMemo = { front: input.front, clips: input.clips, key: memoKey, rows };
  return rows;
}
