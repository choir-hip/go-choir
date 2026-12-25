// The reader's one list of "Sources & related stories", in shared code for both platforms. It joins what a story cites (Slice A's `PublicationBundle.references`, or for an older bundle the
// `sources` the reader builds from the citations) with the stories the related route answers, so a story that is both cited and related is ONE row (kind "both"). Every row has a headline and a short
// excerpt, never just a host: a title that is empty or only the host takes its headline from the excerpt, a quote or the URL's slug. The page shows the first COLLAPSED_REFS rows and the rest on a tap;
// `orderRefs` puts a balanced mix of cited and related rows first so both are in the first view. Failure list: reader-unified-refs.test.ts.
import { artworkAddress, storyImage } from './artwork.ts';

export const COLLAPSED_REFS = 6;
/** The most cited rows the collapsed view prefers when both kinds exist; related rows get at least the rest (2 when there are 2). */
const CITED_FIRST = 4;
const HEADLINE_MAX = 90;
const EXCERPT_MAX = 240;

export type Ref = {
  key: string; kind: string; targetKind: string; title: string; excerpt: string; url: string; host: string; route: string;
  address: string; publicationId: string; citationLabel: string; firstNumber: number; metaLabel: string; reason: string;
  imageUrl: string; imageAlt: string; imageCredit: string;
};
type Source = { number: number; entityId: string; title: string; host: string; url: string; kind: string; target: string; quotes: string[]; anchor: string };
type Related = { address: string; title: string; dek: string; imageUrl: string; imageAlt: string; imageCredit: string };
type Obj = Record<string, unknown>;
const obj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const clean = (s: string): string => s.replace(/[\s ]+/g, ' ').trim();

/** An http(s) URL, or '' (a reference's URL comes from the server and is opened in the page's web layer). */
export const safeUrl = (u: string): string => (/^https?:\/\/[^\s]+$/i.test(u.trim()) ? u.trim() : '');
const hostKey = (h: string): string => h.trim().toLowerCase().replace(/^www\./, '');
function hostOfUrl(u: string): string { const m = /^https?:\/\/([^/?#:]+)/i.exec(u); return m ? hostKey(m[1]) : ''; }
/** scheme, `www.`, fragment and a trailing slash do not tell two pages apart. */
export function urlKey(u: string): string {
  const s = safeUrl(u); if (s === '') return '';
  return s.replace(/^https?:\/\//i, '').replace(/#.*$/, '').replace(/\/+$/, '').replace(/^www\./i, '').toLowerCase();
}
/** The slug of a story's route: no leading slash, no `/vN`, the last segment. */
export function routeKey(route: string): string {
  const r = route.trim().replace(/^\/+/, '').replace(/\/+$/, '').replace(/\/v[1-9][0-9]*$/, '');
  const i = r.lastIndexOf('/');
  return (i < 0 ? r : r.slice(i + 1)).toLowerCase();
}
/** A story on choir.news given as a URL: its route (`pub/texture/<slug>`), else ''. */
function storyRouteOfUrl(u: string): string {
  const m = /^https?:\/\/(?:www\.)?choir\.news\/(pub\/[^?#]*)/i.exec(u.trim());
  return m ? m[1].replace(/\/+$/, '').replace(/\/v[1-9][0-9]*$/, '') : '';
}
const addressOfRoute = (route: string): string => { const r = route.trim().replace(/^\/+/, ''); return r === '' ? '' : `pub:${r}`; };

function cutWord(s: string, max: number): { head: string; used: number } {
  if (s.length <= max) return { head: s, used: s.length };
  let i = s.lastIndexOf(' ', max);
  if (i < max / 2) i = max;
  return { head: s.slice(0, i).replace(/[\s,;:–—-]+$/, ''), used: i };
}
/** The excerpt as the page shows it: one line of text, at most EXCERPT_MAX characters, cut at a word with an ellipsis. */
export function cleanExcerpt(s: string): string {
  const t = clean(s);
  if (t.length <= EXCERPT_MAX) return t;
  return `${cutWord(t, EXCERPT_MAX).head}…`;
}
/** The first sentence or clause of a text, at most HEADLINE_MAX characters, and how much of the text it consumed. */
function firstClause(text: string): { head: string; used: number } {
  const m = /^(.+?[.!?…]["'”’)]*)(?:\s|$)/.exec(text);
  const sentence = m ? m[1] : text;
  if (sentence.length <= HEADLINE_MAX) return { head: sentence, used: sentence.length };
  const window = sentence.slice(0, HEADLINE_MAX + 1);
  const at = Math.max(window.lastIndexOf(', '), window.lastIndexOf('; '), window.lastIndexOf(': '), window.lastIndexOf(' – '), window.lastIndexOf(' — '));
  if (at >= 30) return { head: window.slice(0, at), used: at + 1 };
  const cut = cutWord(sentence, HEADLINE_MAX);
  return { head: `${cut.head}…`, used: cut.used };
}
function slugHeadline(url: string): string {
  const path = safeUrl(url).replace(/^https?:\/\/[^/]+/i, '').replace(/[?#].*$/, '');
  const segs = path.split('/').filter((x) => x !== '');
  for (let i = segs.length - 1; i >= 0; i--) {
    let seg = segs[i]; try { seg = decodeURIComponent(seg); } catch { /* keep */ }
    const words = seg.replace(/\.[a-z0-9]{2,5}$/i, '').split(/[-_+]+/).filter((w) => w !== '');
    if (words.length >= 2 && words.some((w) => /[a-z]{3,}/i.test(w))) { const t = words.join(' '); return t.charAt(0).toUpperCase() + t.slice(1); }
  }
  return '';
}
const bareHost = (title: string, host: string): boolean => { const t = hostKey(title); return t === '' || t === 'source' || (host !== '' && t === hostKey(host)) || /^[a-z0-9.-]+\.[a-z]{2,}$/i.test(t); };

/** The headline and the rest of the excerpt: a real title stays; an empty one, or a bare host, is taken from the excerpt (or the first quote), then the URL's slug, then the host. */
function headlineAndRest(title: string, host: string, excerpt: string, quotes: string[], url: string): { title: string; excerpt: string } {
  const t = clean(title);
  const text = clean(excerpt) !== '' ? clean(excerpt) : clean(quotes[0] ?? '');
  if (!bareHost(t, host)) return { title: t, excerpt: cleanExcerpt(text) };
  if (text !== '') { const c = firstClause(text); return { title: c.head, excerpt: cleanExcerpt(text.slice(c.used)) }; }
  const slug = slugHeadline(url);
  if (slug !== '') return { title: slug, excerpt: '' };
  return { title: t !== '' && t !== 'Source' ? t : host !== '' ? host : 'Source', excerpt: '' };
}
export function headlineOf(title: string, host: string, excerpt: string, quotes: string[], url: string): string { return headlineAndRest(title, host, excerpt, quotes, url).title; }

function formatPodcastTime(sec: number): string {
  const total = Math.floor(sec);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (n: number): string => (n < 10 ? `0${n}` : String(n));
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`;
}
function podcastRangeLabel(start: unknown, end: unknown): string {
  if (typeof start !== 'number' || typeof end !== 'number' || !Number.isFinite(start) || !Number.isFinite(end) || start < 0 || end < start) return '';
  return `${formatPodcastTime(start)}–${formatPodcastTime(end)}`;
}
function isPodcastTarget(tk: string): boolean { return tk === 'podcast_clip' || tk === 'podcast_transcript'; }
function numbersLabel(nums: number[]): string { return Array.from(new Set(nums)).sort((a, b) => a - b).join(', '); }
function labelOf(r: { kind: string; targetKind: string; host: string; title: string; podcastMeta?: string }): string {
  if (isPodcastTarget(r.targetKind)) {
    const base = r.kind === 'related' ? 'RELATED PODCAST' : r.kind === 'both' ? 'CITED PODCAST · RELATED' : 'PODCAST';
    return r.podcastMeta && r.podcastMeta !== '' ? `${base} · ${r.podcastMeta}` : base;
  }
  const story = r.targetKind === 'story';
  if (r.kind === 'related') return story ? 'RELATED STORY' : r.host !== '' && !bareHost(r.title, r.host) ? `RELATED · ${r.host}` : 'RELATED';
  if (story) return r.kind === 'both' ? 'CITED STORY · RELATED' : 'CITED STORY';
  return r.host !== '' && hostKey(r.title) !== hostKey(r.host) ? `SOURCE · ${r.host}` : 'SOURCE';
}

type Entry = Ref & { nums: number[]; podcastKey?: string; podcastMeta?: string };
function entryKeys(e: Entry): string[] {
  if (isPodcastTarget(e.targetKind)) {
    return [`pod:${e.podcastKey && e.podcastKey !== '' ? e.podcastKey : e.key}`];
  }
  const k: string[] = [];
  if (e.route !== '' && routeKey(e.route) !== '') k.push(`r:${routeKey(e.route)}`);
  if (e.publicationId !== '') k.push(`p:${e.publicationId}`);
  const u = urlKey(e.url); if (u !== '') k.push(`u:${u}`);
  return k;
}
/** Adds `x` to `list`; a row already there (same route, publication id or URL) takes what `x` knows and the kinds join. */
function put(list: Entry[], index: Map<string, Entry>, x: Entry): void {
  const have = entryKeys(x).map((k) => index.get(k)).find((e) => e !== undefined);
  if (!have) { list.push(x); for (const k of entryKeys(x)) index.set(k, x); return; }
  have.nums = have.nums.concat(x.nums);
  if (have.kind !== x.kind) have.kind = 'both';
  if (have.route === '' && x.route !== '' && !isPodcastTarget(have.targetKind)) { have.route = x.route; have.address = x.address; have.targetKind = 'story'; }
  if (have.publicationId === '') have.publicationId = x.publicationId;
  if (have.url === '') { have.url = x.url; if (have.host === '') have.host = x.host; }
  if (have.title === '' || (bareHost(have.title, have.host) && !bareHost(x.title, x.host))) have.title = x.title;
  if (have.excerpt === '') have.excerpt = x.excerpt;
  if (have.reason === '') have.reason = x.reason;
  // the picture travels whole (address, alt, credit) to a row that has none; a row with one only takes what it lacks
  if (have.imageUrl === '' && x.imageUrl !== '') { have.imageUrl = x.imageUrl; have.imageAlt = x.imageAlt; have.imageCredit = x.imageCredit; }
  else if (have.imageUrl !== '') {
    if (have.imageAlt === '') have.imageAlt = x.imageAlt;
    if (have.imageCredit === '') have.imageCredit = x.imageCredit;
  }
  if ((!have.podcastMeta || have.podcastMeta === '') && x.podcastMeta && x.podcastMeta !== '') have.podcastMeta = x.podcastMeta;
  for (const k of entryKeys(have)) if (!index.has(k)) index.set(k, have);
}
function finish(list: Entry[]): Ref[] {
  const used = new Set<string>();
  return list.map((e) => {
    const { nums, podcastKey: _pk, podcastMeta, ...r } = e;
    let key = r.key; for (let n = 2; used.has(key); n++) key = `${r.key}~${n}`; used.add(key);
    const kind = r.kind;
    const cited = kind !== 'related';
    return { ...r, key, firstNumber: nums.length > 0 ? Math.min(...nums) : 0, citationLabel: cited ? numbersLabel(nums) : 'Related', metaLabel: labelOf({ kind, targetKind: r.targetKind, host: r.host, title: r.title, podcastMeta }) };
  });
}
function entry(o: Partial<Entry> & { kind: string; title: string }): Entry {
  return { key: '', targetKind: 'external', excerpt: '', url: '', host: '', route: '', address: '', publicationId: '', citationLabel: '', firstNumber: 0, metaLabel: '', reason: '', imageUrl: '', imageAlt: '', imageCredit: '', nums: [], ...o };
}

/** Slice A's `references`, falling back to `sources` for the excerpt and title a reference lacks; duplicates (a story twice, a page twice) become one row. */
export function refsFromReferences(list: unknown, sources: Source[]): Ref[] {
  const out: Entry[] = []; const index = new Map<string, Entry>();
  if (!Array.isArray(list)) return [];
  let i = 0;
  for (const raw of list) {
    if (!obj(raw)) continue; i++;
    const nums = (Array.isArray(raw.citation_numbers) ? raw.citation_numbers : []).filter((n): n is number => typeof n === 'number' && Number.isFinite(n)).map(Math.trunc);
    const wire = str(raw.kind); // Slice A's `kind` is "cited" | "related" ("citation" is read as the same); a missing or unknown kind follows the citation numbers
    const kind = wire === 'related' ? 'related' : (wire === 'cited' || wire === 'citation') ? 'citation' : nums.length > 0 ? 'citation' : 'related';
    const rawTargetKind = str(raw.target_kind);
    const pod = isPodcastTarget(rawTargetKind);
    const rawUrl = str(raw.url);
    const rawAudio = str(raw.audio_url);
    const url = pod ? (rawAudio !== '' ? safeUrl(rawAudio) : safeUrl(rawUrl)) : safeUrl(rawUrl);
    const route = pod ? '' : (str(raw.route) !== '' ? str(raw.route) : rawTargetKind === 'story' ? storyRouteOfUrl(url) : '');
    const story = !pod && rawTargetKind === 'story' && route !== '';
    const host = clean(str(raw.host)) !== '' ? hostKey(str(raw.host)) : hostOfUrl(url);
    const src = sources.find((s) => nums.includes(s.number));
    const hl = headlineAndRest(str(raw.title) !== '' ? str(raw.title) : src?.title ?? '', host, str(raw.excerpt), src?.quotes ?? [], url);
    const key = str(raw.id) !== '' ? str(raw.id) : `ref-${i}`;
    let podcastKey: string | undefined;
    let podcastMeta: string | undefined;
    if (pod) {
      const clipId = str(raw.clip_id);
      const episodeId = str(raw.episode_id);
      if (clipId !== '') podcastKey = `clip:${clipId}`;
      else if (episodeId !== '' && typeof raw.start_sec === 'number' && typeof raw.end_sec === 'number' && Number.isFinite(raw.start_sec) && Number.isFinite(raw.end_sec)) {
        podcastKey = `ep:${episodeId}:${Math.round(raw.start_sec * 1000)}-${Math.round(raw.end_sec * 1000)}`;
      } else {
        podcastKey = `ref:${key}`;
      }
      podcastMeta = [clean(str(raw.show)), podcastRangeLabel(raw.start_sec, raw.end_sec)].filter((x) => x !== '').join(' · ');
    }
    const art = pod ? undefined : storyImage(raw.image_url, raw.image_alt, raw.image_provenance);
    put(out, index, entry({
      imageUrl: art?.url ?? '', imageAlt: art ? art.alt || hl.title : '', imageCredit: art?.credit ?? '',
      key, kind, targetKind: pod ? rawTargetKind : story ? 'story' : 'external', title: hl.title, excerpt: hl.excerpt, url, host, route: story ? route : '', address: story ? addressOfRoute(route) : '',
      publicationId: pod ? '' : str(raw.publication_id), reason: str(raw.reason), nums, podcastKey, podcastMeta,
    }));
  }
  return finish(out);
}

/** The older shape: the reader's own `sources` (one per distinct cited source, its quotes as the excerpt). A choir.news story is a story; a Texture transclusion opens as its own page. */
export function refsFromSources(sources: Source[]): Ref[] {
  const out: Entry[] = []; const index = new Map<string, Entry>();
  for (const s of sources) {
    const url = safeUrl(s.url); const texture = s.kind === 'texture' && s.target !== '';
    const route = texture ? '' : storyRouteOfUrl(url);
    const story = texture || route !== '';
    const host = clean(s.host) !== '' ? hostKey(s.host) : hostOfUrl(url);
    const hl = headlineAndRest(s.title, host, '', s.quotes, url);
    put(out, index, entry({
      key: `src-${s.number}`, kind: 'citation', targetKind: story ? 'story' : 'external', title: hl.title, excerpt: hl.excerpt, url: texture ? '' : url, host, route,
      address: texture ? s.target : addressOfRoute(route), nums: [s.number],
    }));
  }
  return finish(out);
}

/** Joins the related stories the related route answered; one already cited becomes "both". */
export function mergeRelated(refs: Ref[], related: Related[]): Ref[] {
  const out: Entry[] = []; const index = new Map<string, Entry>();
  for (const r of refs) put(out, index, { ...r, nums: r.firstNumber > 0 ? [r.firstNumber].concat((r.citationLabel.match(/\d+/g) ?? []).map(Number)) : [] });
  for (const x of related) {
    const route = x.address.startsWith('pub:') ? x.address.slice(4) : '';
    if (route === '') continue;
    const imageUrl = artworkAddress(x.imageUrl);
    put(out, index, entry({ key: `rel-${routeKey(route)}`, kind: 'related', targetKind: 'story', title: clean(x.title), excerpt: cleanExcerpt(x.dek), route, address: x.address, imageUrl, imageAlt: imageUrl === '' ? '' : (x.imageAlt ?? ''), imageCredit: imageUrl === '' ? '' : (x.imageCredit ?? '') }));
  }
  return finish(out);
}

/** The display order: the first COLLAPSED_REFS rows are a balanced mix of cited rows (cited stories first, then by citation number) and related rows, then the rest in the same two groups. Idempotent. */
export function orderRefs(refs: Ref[]): Ref[] {
  const cited = refs.filter((r) => r.kind !== 'related').map((r, i) => ({ r, i }))
    .sort((a, b) => (Number(b.r.address !== '') - Number(a.r.address !== '')) || ((a.r.firstNumber || 1e9) - (b.r.firstNumber || 1e9)) || (a.i - b.i)).map((x) => x.r);
  const related = refs.filter((r) => r.kind === 'related');
  let c = Math.min(cited.length, CITED_FIRST);
  const rel = Math.min(related.length, COLLAPSED_REFS - c);
  c = Math.min(cited.length, COLLAPSED_REFS - rel);
  return [...cited.slice(0, c), ...related.slice(0, rel), ...cited.slice(c), ...related.slice(rel)];
}
