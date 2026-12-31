// "Sources & related stories": one list at the end of a published story that joins what the story cites (the bundle's `references`, Slice A; for an older bundle the
// published citation context's sources) with the stories the related route answers (texture-related-stories.ts). A story that is both cited and related is ONE row.
// Every row has a headline and a short excerpt, never just a host. The article shows the first REFERENCES_COLLAPSED rows, a balanced mix of both kinds, and the rest
// on a button; the list is rendered into the article HTML like the related block it replaces, so a click is read by the article's own click handler
// (referencesToggleTarget, and relatedLinkTarget for a story row). Failure list: tests/autopaper-unified-references.spec.js.

import { escapeHTML, parsePublicationRoute, storyPath } from '../../lib/app-sdk';
import { publishedImageCredit, safeImageURL } from './texture-published-image';
import { relatedAgeLabel, visibleRelatedLinks, type RelatedStories } from './texture-related-stories';

/** The rows shown before "Show all". */
export const REFERENCES_COLLAPSED = 6;
const CITED_FIRST = 4;
const HEADLINE_MAX = 90;
const EXCERPT_MAX = 240;
const STORY_PREFIX = '/pub/texture/';

export type Reference = {
  key: string;
  kind: 'citation' | 'related' | 'both';
  targetKind: 'story' | 'external';
  title: string;
  excerpt: string;
  url: string;
  host: string;
  /** Story route, including /vN for historical desk references. */
  route: string;
  publicationId: string;
  numbers: number[];
  reason: string;
  /** The age of a related story, '' when unknown. */
  meta: string;
  /** The story's picture, its alt and its credit line; all '' when there is no safe picture. */
  imageUrl: string;
  imageAlt: string;
  imageCredit: string;
};

type PublishedSourceLike = { number?: number; title?: string; url?: string; host?: string; citations?: { quote?: string }[] };
type Source = { number: number; title: string; url: string; host: string; quotes: string[] };

const clean = (v: unknown): string => String(v ?? '').replace(/[\s ]+/g, ' ').trim();
const hostKey = (h: string): string => h.trim().toLowerCase().replace(/^www\./, '');
export const safeUrl = (u: unknown): string => (/^https?:\/\/[^\s]+$/i.test(String(u ?? '').trim()) ? String(u).trim() : '');
function hostOfUrl(u: string): string {
  try { return new URL(u).host.replace(/^www\./i, '').toLowerCase(); } catch { return ''; }
}
export function urlKey(u: string): string {
  const s = safeUrl(u);
  return s ? s.replace(/^https?:\/\//i, '').replace(/#.*$/, '').replace(/\/+$/, '').replace(/^www\./i, '').toLowerCase() : '';
}
/** A route in any of the shapes the server and the app use, as `/pub/texture/<slug>` ('' when it is not a story route). */
export function bareStoryRoute(route: unknown): string {
  let r = String(route ?? '').trim().replace(/[?#].*$/, '').replace(/\/+$/, '').replace(/\/v[1-9][0-9]*$/, '');
  if (!r) return '';
  if (!r.startsWith('/')) r = `/${r}`;
  const slug = parsePublicationRoute(r).slug;
  return slug ? `${STORY_PREFIX}${slug}` : '';
}
const routeOfChoirUrl = (u: string): string => {
  try {
    const url = new URL(u);
    return /^(www\.)?choir\.news$/i.test(url.host) ? bareStoryRoute(url.pathname) : '';
  } catch { return ''; }
};

function cutWord(s: string, max: number): { head: string; used: number } {
  if (s.length <= max) return { head: s, used: s.length };
  let i = s.lastIndexOf(' ', max);
  if (i < max / 2) i = max;
  return { head: s.slice(0, i).replace(/[\s,;:–—-]+$/, ''), used: i };
}
export function cleanExcerpt(s: unknown): string {
  const t = clean(s);
  return t.length <= EXCERPT_MAX ? t : `${cutWord(t, EXCERPT_MAX).head}…`;
}
function firstClause(text: string): { head: string; used: number } {
  const m = /^(.+?[.!?…]["'”’)]*)(?:\s|$)/.exec(text);
  const sentence = m ? m[1] : text;
  if (sentence.length <= HEADLINE_MAX) return { head: sentence, used: sentence.length };
  const span = sentence.slice(0, HEADLINE_MAX + 1);
  const at = Math.max(span.lastIndexOf(', '), span.lastIndexOf('; '), span.lastIndexOf(': '), span.lastIndexOf(' – '), span.lastIndexOf(' — '));
  if (at >= 30) return { head: span.slice(0, at), used: at + 1 };
  const cut = cutWord(sentence, HEADLINE_MAX);
  return { head: `${cut.head}…`, used: cut.used };
}
function slugHeadline(url: string): string {
  let path = '';
  try { path = new URL(safeUrl(url)).pathname; } catch { return ''; }
  const segs = path.split('/').filter(Boolean);
  for (let i = segs.length - 1; i >= 0; i--) {
    let seg = segs[i];
    try { seg = decodeURIComponent(seg); } catch { /* keep */ }
    const words = seg.replace(/\.[a-z0-9]{2,5}$/i, '').split(/[-_+]+/).filter(Boolean);
    if (words.length >= 2 && words.some((w) => /[a-z]{3,}/i.test(w))) {
      const t = words.join(' ');
      return t.charAt(0).toUpperCase() + t.slice(1);
    }
  }
  return '';
}
const isBareHost = (title: string, host: string): boolean => {
  const t = hostKey(title);
  return !t || t === 'source' || (!!host && t === hostKey(host)) || /^[a-z0-9.-]+\.[a-z]{2,}$/i.test(t);
};

/** The headline and the rest of the excerpt: a real title stays; an empty one or a bare host is taken from the excerpt (or the first quote), then the URL's slug, then the host once. */
export function headlineAndExcerpt(title: unknown, host: string, excerpt: unknown, quotes: string[], url: string): { title: string; excerpt: string } {
  const t = clean(title);
  const text = clean(excerpt) || clean(quotes[0]);
  if (!isBareHost(t, host)) return { title: t, excerpt: cleanExcerpt(text) };
  if (text) {
    const c = firstClause(text);
    return { title: c.head, excerpt: cleanExcerpt(text.slice(c.used)) };
  }
  const slug = slugHeadline(url);
  if (slug) return { title: slug, excerpt: '' };
  return { title: t && t !== 'Source' ? t : host || 'Source', excerpt: '' };
}

/** The picture fields of a server record: nothing unless the address is safe to load; the headline stands in for a missing alt. */
function pictureOf(o: any, title: string): { imageUrl: string; imageAlt: string; imageCredit: string } {
  const imageUrl = safeImageURL(o?.image_url);
  if (!imageUrl) return { imageUrl: '', imageAlt: '', imageCredit: '' };
  return { imageUrl, imageAlt: clean(o.image_alt) || title, imageCredit: publishedImageCredit(o.image_provenance) };
}

function keysOf(r: Reference): string[] {
  const k: string[] = [];
  if (r.route) k.push(`r:${r.route.toLowerCase()}`);
  if (r.publicationId) k.push(`p:${r.publicationId}`);
  const u = urlKey(r.url);
  if (u) k.push(`u:${u}`);
  return k;
}
function put(list: Reference[], index: Map<string, Reference>, x: Reference): void {
  const have = keysOf(x).map((k) => index.get(k)).find(Boolean);
  if (!have) {
    list.push(x);
    for (const k of keysOf(x)) index.set(k, x);
    return;
  }
  have.numbers = Array.from(new Set(have.numbers.concat(x.numbers))).sort((a, b) => a - b);
  if (have.kind !== x.kind) have.kind = 'both';
  if (!have.route && x.route) { have.route = x.route; have.targetKind = 'story'; }
  if (!have.publicationId) have.publicationId = x.publicationId;
  if (!have.url) { have.url = x.url; if (!have.host) have.host = x.host; }
  if (!have.title || (isBareHost(have.title, have.host) && !isBareHost(x.title, x.host))) have.title = x.title;
  if (!have.excerpt) have.excerpt = x.excerpt;
  if (!have.reason) have.reason = x.reason;
  if (!have.meta) have.meta = x.meta;
  // the picture travels whole to a row that has none; a row with one only takes what it lacks
  if (!have.imageUrl) {
    if (x.imageUrl) { have.imageUrl = x.imageUrl; have.imageAlt = x.imageAlt; have.imageCredit = x.imageCredit; }
  } else {
    if (!have.imageAlt) have.imageAlt = x.imageAlt;
    if (!have.imageCredit) have.imageCredit = x.imageCredit;
  }
  for (const k of keysOf(have)) if (!index.has(k)) index.set(k, have);
}

function sourcesOf(published: { sources?: PublishedSourceLike[] } | null | undefined): Source[] {
  return (published?.sources || []).map((s, i) => ({
    number: Number(s.number) || i + 1,
    title: clean(s.title),
    url: safeUrl(s.url),
    host: clean(s.host),
    quotes: (s.citations || []).map((c) => clean(c.quote)).filter(Boolean),
  }));
}

/**
 * The rows, unordered: the bundle's `references` when it has any (with the published sources filling an excerpt or title a reference lacks), else one row
 * per published source; then the related stories; duplicates (by route, publication id or URL) joined. Never throws.
 */
export function unifyReferences(bundle: any, published: { sources?: PublishedSourceLike[] } | null | undefined, related: RelatedStories | null | undefined, now: number = Date.now()): Reference[] {
  const out: Reference[] = [];
  const index = new Map<string, Reference>();
  const sources = sourcesOf(published);
  const refs = Array.isArray(bundle?.references) ? bundle.references.filter((r: unknown) => r && typeof r === 'object') : [];
  let n = 0;
  if (refs.length > 0) {
    for (const raw of refs) {
      n++;
      const numbers = (Array.isArray(raw.citation_numbers) ? raw.citation_numbers : []).map((x: unknown) => Math.trunc(Number(x))).filter((x: number) => Number.isFinite(x) && x > 0);
      // Slice A's `kind` is "cited" | "related" ("citation" is read as the same); a missing or unknown kind follows the citation numbers
      const kind: Reference['kind'] = raw.kind === 'related' ? 'related' : (raw.kind === 'cited' || raw.kind === 'citation') ? 'citation' : numbers.length ? 'citation' : 'related';
      const url = safeUrl(raw.url);
      const bare = raw.target_kind === 'story' ? bareStoryRoute(raw.route) || routeOfChoirUrl(url) : '';
      // Only explicit historical desk links carry a revision. Keep it on both click paths.
      const revision = bundle?.publication?.kind === 'desk' ? parsePublicationRoute(raw.route).revision : 0;
      const route = bare && revision > 0 ? `${bare}/v${revision}` : bare;
      const host = hostKey(clean(raw.host)) || hostOfUrl(url);
      const src = sources.find((s) => numbers.includes(s.number));
      const hl = headlineAndExcerpt(clean(raw.title) || src?.title, host, raw.excerpt, src?.quotes || [], url);
      put(out, index, {
        key: clean(raw.id) || `ref-${n}`, kind, targetKind: route ? 'story' : 'external', title: hl.title, excerpt: hl.excerpt, url, host, route,
        publicationId: clean(raw.publication_id), numbers, reason: clean(raw.reason), meta: '',
        ...pictureOf(String(raw.target_kind).startsWith('podcast_') ? null : raw, hl.title),
      });
    }
  } else {
    for (const s of sources) {
      const route = routeOfChoirUrl(s.url);
      const host = hostKey(s.host) || hostOfUrl(s.url);
      const hl = headlineAndExcerpt(s.title, host, '', s.quotes, s.url);
      put(out, index, {
        key: `src-${s.number}`, kind: 'citation', targetKind: route ? 'story' : 'external', title: hl.title, excerpt: hl.excerpt, url: s.url, host, route,
        publicationId: '', numbers: [s.number], reason: '', meta: '',
        ...pictureOf(null, ''),
      });
    }
  }
  for (const link of visibleRelatedLinks(related)) {
    n++;
    put(out, index, {
      key: `rel-${parsePublicationRoute(String(link.route.bare)).slug}`, kind: 'related', targetKind: 'story', title: clean(link.title), excerpt: cleanExcerpt(link.dek),
      url: '', host: '', route: bareStoryRoute(link.route.bare), publicationId: clean(link.publication_id), numbers: [], reason: clean(link.reason), meta: relatedAgeLabel(link.updated_at, now),
      ...pictureOf(link, clean(link.title)),
    });
  }
  const used = new Set<string>();
  for (const r of out) { let k = r.key; for (let i = 2; used.has(k); i++) k = `${r.key}~${i}`; r.key = k; used.add(k); }
  return out;
}

/** The display order: the first REFERENCES_COLLAPSED rows are a balanced mix (cited stories first, then by citation number; related rows in the server's order), then the rest. Idempotent. */
export function orderReferences(refs: Reference[]): Reference[] {
  const cited = refs.map((r, i) => ({ r, i })).filter((x) => x.r.kind !== 'related')
    .sort((a, b) => (Number(b.r.targetKind === 'story') - Number(a.r.targetKind === 'story')) || ((a.r.numbers[0] || 1e9) - (b.r.numbers[0] || 1e9)) || (a.i - b.i)).map((x) => x.r);
  const related = refs.filter((r) => r.kind === 'related');
  let c = Math.min(cited.length, CITED_FIRST);
  const rel = Math.min(related.length, REFERENCES_COLLAPSED - c);
  c = Math.min(cited.length, REFERENCES_COLLAPSED - rel);
  return [...cited.slice(0, c), ...related.slice(0, rel), ...cited.slice(c), ...related.slice(rel)];
}

/** The quiet label over a row: CITED STORY, RELATED STORY, SOURCE · host (the host only when it is not the headline). Citation numbers lead a cited row. */
export function referenceLabel(r: Reference): string {
  const story = r.targetKind === 'story';
  let label: string;
  if (r.kind === 'related') label = story ? 'Related story' : r.host && !isBareHost(r.title, r.host) ? `Related · ${r.host}` : 'Related';
  else if (story) label = r.kind === 'both' ? 'Cited story · Related' : 'Cited story';
  else label = r.host && hostKey(r.title) !== hostKey(r.host) ? `Source · ${r.host}` : 'Source';
  const nums = r.kind !== 'related' && r.numbers.length ? `${r.numbers.join(', ')} · ` : '';
  return `${nums}${label}${r.meta ? ` · ${r.meta}` : ''}`;
}

/** One picture of the story's collection (the bundle's `media_candidates`). */
export type MediaPicture = { src: string; alt: string; caption: string; credit: string; sourceUrl: string };

/** The bundle's pictures that have a corpus image address and can say what they are. Never throws. */
export function mediaOf(bundle: any): MediaPicture[] {
  const list = Array.isArray(bundle?.media_candidates) ? bundle.media_candidates : [];
  const out: MediaPicture[] = [];
  for (const m of list) {
    if (!m || typeof m !== 'object') continue;
    const raw = clean(m.image_url);
    const src = raw.startsWith('/api/') || raw.startsWith('https://') ? raw : '';
    const who = [clean(m.creator) || 'Wikimedia Commons', clean(m.license)].filter(Boolean).join(' · ');
    if (!src) continue;
    out.push({ src, alt: clean(m.image_alt) || clean(m.caption), caption: clean(m.caption), credit: `${clean(m.label) || 'File photo'}: ${who}`, sourceUrl: safeUrl(m.source_url) });
  }
  return out;
}

function renderMediaHTML(media: MediaPicture[]): string {
  if (media.length === 0) return '';
  const items = media.map((m) => {
    const credit = m.sourceUrl ? `<a href="${escapeHTML(m.sourceUrl)}" rel="noopener noreferrer" target="_blank">${escapeHTML(m.credit)}</a>` : escapeHTML(m.credit);
    return `<li class="reference-picture"><figure><img src="${escapeHTML(m.src)}" alt="${escapeHTML(m.alt)}" loading="lazy" decoding="async">`
      + `<figcaption>${m.caption ? `<span class="reference-title">${escapeHTML(m.caption)}</span>` : ''}<span class="reference-label">${credit}</span></figcaption></figure></li>`;
  }).join('');
  return `<ul class="reference-pictures" data-reference-pictures>${items}</ul>`;
}

/**
 * The section, as HTML for the article. Everything the server sent is escaped. Empty when there are no rows. A story row is a real anchor to its Autopaper page
 * (a plain click is taken over by the reader: relatedLinkTarget); an external source is an anchor with rel="noopener noreferrer" and target="_blank".
 */
export function renderReferencesHTML(refs: Reference[], expanded: boolean, media: MediaPicture[] = []): string {
  if (refs.length === 0 && media.length === 0) return '';
  const shown = expanded ? refs : refs.slice(0, REFERENCES_COLLAPSED);
  const items = shown.map((r) => {
    const label = `<span class="reference-label">${escapeHTML(referenceLabel(r))}</span>`;
    const credit = r.imageUrl && r.imageCredit ? `<span class="reference-credit" data-reference-credit>${escapeHTML(r.imageCredit)}</span>` : '';
    const words = `${label}<span class="reference-title">${escapeHTML(r.title)}</span>${r.excerpt ? `<span class="reference-excerpt">${escapeHTML(r.excerpt)}</span>` : ''}${credit}`;
    const body = r.imageUrl
      ? `<span class="reference-thumb" data-reference-thumb><img src="${escapeHTML(r.imageUrl)}" alt="${escapeHTML(r.imageAlt || r.title)}" loading="lazy" decoding="async"></span><span class="reference-body">${words}</span>`
      : words;
    const cls = r.imageUrl ? 'reference-link reference-link--with-thumb' : 'reference-link';
    let inner: string;
    if (r.route) {
      const { slug, revision } = parsePublicationRoute(r.route);
      inner = `<a class="${cls}" href="${escapeHTML(storyPath(slug, revision))}" data-related-link data-related-route="${escapeHTML(r.route)}" data-related-title="${escapeHTML(r.title)}" data-related-publication-id="${escapeHTML(r.publicationId)}" data-related-reason="${escapeHTML(r.reason)}">${body}</a>`;
    } else if (r.url) {
      inner = `<a class="${cls}" href="${escapeHTML(r.url)}" rel="noopener noreferrer" target="_blank">${body}</a>`;
    } else {
      inner = `<span class="${cls}">${body}</span>`;
    }
    return `<li class="reference-item" data-reference-kind="${r.kind}">${inner}</li>`;
  }).join('');
  const toggle = refs.length > REFERENCES_COLLAPSED
    ? `<button type="button" class="references-toggle" data-references-toggle aria-expanded="${expanded ? 'true' : 'false'}">${expanded ? 'Show fewer' : `Show all ${refs.length} sources &amp; related stories`}</button>`
    : '';
  return `<section class="references" data-texture-references data-texture-related contenteditable="false" aria-label="Sources and related stories">`
    + `<h2 class="references-heading">Sources &amp; related stories</h2><ul class="references-list">${items}</ul>${toggle}${renderMediaHTML(media)}</section>`;
}

/** True when the click is on the section's expand/collapse button. */
export function referencesToggleTarget(event: { target?: unknown }): boolean {
  return !!(event.target as { closest?: (s: string) => Element | null } | null)?.closest?.('[data-references-toggle]');
}
