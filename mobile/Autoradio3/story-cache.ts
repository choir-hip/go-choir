// Client-side TS module memory caches for Autoradio 3 (shared across Web, iOS, Android):
// 1. Public podcast clips catalogue (~750 KB) kept out of Exact's reactive state so
//    $hold()/state()/appEsmSync() never stringify hundreds of acoustic fingerprints per flush.
// 2. Bounded 24-entry LRU story cache + in-flight coalescing + adjacent prev/next prefetch
//    (enabled only when the server sends a positive Cache-Control max-age header).
// 3. Recent raw Resolved JSON handoff so storyPanels() reuses immutable v2/v4 revisions
//    without issuing a redundant second /resolve request.

import { canonicalStoryRoute } from './reader-nav.ts';
import { withDeadline } from './timeout-host.ts';

export type CachedClipStory = {
  route: string;
  version: number;
  title: string;
};

export type CachedClip = {
  fingerprint?: unknown;
  clip_id: string;
  story: CachedClipStory;
  show: string;
  episode_title: string;
  audio_url: string;
  feed_url?: string | null;
  episode_guid?: string | null;
  duration_seconds: number;
  start: number;
  end: number;
  quote: string;
};

export type CachedClipFeed = {
  generated_at: string;
  clips: CachedClip[];
};

export type ClipFeedSummary = {
  ready: boolean;
  gen: number;
  count: number;
};

type InlineAttrsData = {
  id: string | null;
  source_entity_id: string | null;
  display_mode: string | null;
};

type SourceChild7Data = { type: string | null; text: string | null; attrs: InlineAttrsData | null };
type SourceChild6Data = { type: string | null; text: string | null; attrs: InlineAttrsData | null; content: SourceChild7Data[] | null };
type SourceChild5Data = { type: string | null; text: string | null; attrs: InlineAttrsData | null; content: SourceChild6Data[] | null };
type SourceChild4Data = { type: string | null; text: string | null; attrs: InlineAttrsData | null; content: SourceChild5Data[] | null };
type SourceChild3Data = { type: string | null; text: string | null; attrs: InlineAttrsData | null; content: SourceChild4Data[] | null };
type SourceChild2Data = { type: string | null; text: string | null; attrs: InlineAttrsData | null; content: SourceChild3Data[] | null };
type SourceChild1Data = { type: string | null; text: string | null; attrs: InlineAttrsData | null; content: SourceChild2Data[] | null };
type SourceParagraphData = { type: string | null; text: string | null; attrs: InlineAttrsData | null; content: SourceChild1Data[] | null };

export type ResolvedStoryData = {
  image_url: string | null;
  image_alt: string | null;
  image_provenance: {
    attribution: string | null;
    creator: string | null;
    license: string | null;
    source_url: string | null;
    label: string | null;
    ai_generated: boolean | null;
  } | null;
  media_candidates: {
    corpus_image_id: string | null;
    image_url: string | null;
    image_alt: string | null;
    caption: string | null;
    label: string | null;
    attribution: string | null;
    creator: string | null;
    license: string | null;
    source_url: string | null;
  }[] | null;
  nav: {
    revision: number;
    prev: number;
    next: number | null;
    latest: number | null;
  } | null;
  route: {
    path: string;
    state: string;
    bare: string;
    permalink: string;
  };
  publication: {
    id: string;
    title: string;
    slug: string;
    state: string;
    kind: string;
  };
  version: {
    id: string;
    revision: number;
    content_hash: string;
    source_revision_hash: string;
    projection_hash: string;
    manifest_hash: string;
    published_at: string;
  };
  artifact: {
    manifest_id: string;
    media_type: string;
    content: string;
    body_doc: {
      doc: { content: SourceParagraphData[] | null } | null;
      schema: string;
    };
    render_model: {
      id: string;
      kind: string;
      text: string;
      start: number;
      end: number;
      span_id: string;
      text_hash: string;
    }[];
  };
  citations: {
    id: string;
    to_kind: string;
    to_id: string;
  }[];
  references: {
    id: string | null;
    excerpt: string | null;
    citation_numbers: number[] | null;
    kind: string | null;
    target_kind: string | null;
    route: string | null;
    url: string | null;
    title: string | null;
  }[] | null;
  transclusions: {
    ref: { quote: string | null } | null;
    anchor_id: string | null;
    source_entity_id: string | null;
    snapshot_text: string | null;
    access_policy: { route: string | null; visibility: string | null } | null;
  }[] | null;
};

// --- 1. Public clips module-memory store ---

const EMPTY_CLIPS: CachedClipFeed = { generated_at: '', clips: [] };
let clipsFeed: CachedClipFeed = EMPTY_CLIPS;
let clipsByBare = new Map<string, CachedClip[]>();
let clipsGen = 0;
let clipsFetchSeq = 0;

export function setPublicClipsCache(feed: CachedClipFeed): number {
  const list = Array.isArray(feed?.clips) ? feed.clips : [];
  const nextFeed: CachedClipFeed = {
    generated_at: typeof feed?.generated_at === 'string' ? feed.generated_at : '',
    clips: list,
  };
  const nextIndex = new Map<string, CachedClip[]>();
  for (const clip of list) {
    const bare = canonicalStoryRoute(clip?.story?.route ?? '');
    if (!bare) continue;
    const bucket = nextIndex.get(bare);
    if (bucket) bucket.push(clip);
    else nextIndex.set(bare, [clip]);
  }
  clipsFeed = nextFeed;
  clipsByBare = nextIndex;
  clipsGen += 1;
  return clipsGen;
}

export function getPublicClipsFeed(gen: number): CachedClipFeed {
  if (gen <= 0 || clipsGen <= 0) return EMPTY_CLIPS;
  return clipsFeed;
}

export function getPublicClipsForRoute(bareRoute: string, gen: number): CachedClipFeed {
  if (gen <= 0 || clipsGen <= 0) return EMPTY_CLIPS;
  const bare = canonicalStoryRoute(bareRoute);
  if (!bare) return EMPTY_CLIPS;
  return { generated_at: clipsFeed.generated_at, clips: clipsByBare.get(bare) ?? [] };
}

function apiUrl(origin: string, path: string): string {
  const base = (origin ?? '').replace(/\/+$/, '');
  return base ? base + path : path;
}

export async function fetchPublicClips(
  origin: string,
  tick: number,
  fetcher: typeof fetch = fetch,
): Promise<ClipFeedSummary> {
  const seq = ++clipsFetchSeq;
  const response = await fetcher(apiUrl(origin, '/api/platform/podcast-clips?limit=200'), {
    credentials: 'omit',
    redirect: 'error',
    ...(tick > 0 ? { cache: 'no-store' as RequestCache } : {}),
    ...withDeadline(15000),
  });
  if (response.status !== 200) throw Error('Clips unavailable');
  const data = await response.json();
  if (!data || !Array.isArray(data.clips)) throw Error('Invalid clips feed');
  if (seq !== clipsFetchSeq) {
    return { ready: clipsGen > 0, gen: clipsGen, count: clipsFeed.clips.length };
  }
  const gen = setPublicClipsCache({
    generated_at: typeof data.generated_at === 'string' ? data.generated_at : '',
    clips: data.clips,
  });
  return { ready: true, gen, count: data.clips.length };
}

// --- 2. Bounded LRU story cache + coalescing + adjacent prefetch ---

const STORY_CACHE_MAX = 24;
const PINNED_MAX_AGE_SECONDS = 300;
const BARE_MAX_AGE_SECONDS = 60;
const RECENT_RAW_MAX = 4;
const MAX_ACTIVE_PREFETCHES = 2;
const PINNED_STORY_ROUTE = /^\/pub\/texture\/[\p{L}\p{N}_-]+\/v[1-9][0-9]*$/u;

type StoryCacheEntry = {
  data: ResolvedStoryData;
  raw: unknown;
  expiresAt: number;
};

const storyCache = new Map<string, StoryCacheEntry>();
const recentRawViews = new Map<string, unknown>();
const cacheableRoutes = new Set<string>();
const inFlight = new Map<string, Promise<ResolvedStoryData>>();
const routeFetchSeq = new Map<string, number>();
const seenReloadTickByRoute = new Map<string, number>();
let activePrefetches = 0;

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function optStr(v: unknown): string | null {
  return typeof v === 'string' ? v : null;
}

function num(v: unknown): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : 0;
}

function optNum(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null;
}

function normalizeSourceNodes(nodes: unknown, depth: number): unknown[] | null {
  if (!Array.isArray(nodes)) return null;
  return nodes.map((raw) => {
    const n = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
    const rawAttrs = n.attrs && typeof n.attrs === 'object' ? (n.attrs as Record<string, unknown>) : null;
    const attrs: InlineAttrsData | null = rawAttrs
      ? {
          id: optStr(rawAttrs.id),
          source_entity_id: optStr(rawAttrs.source_entity_id),
          display_mode: optStr(rawAttrs.display_mode),
        }
      : null;
    if (depth >= 7) {
      return { type: optStr(n.type), text: optStr(n.text), attrs };
    }
    return {
      type: optStr(n.type),
      text: optStr(n.text),
      attrs,
      content: normalizeSourceNodes(n.content, depth + 1),
    };
  });
}

export function normalizeResolved(raw: Record<string, unknown>): ResolvedStoryData {
  const route = (raw.route && typeof raw.route === 'object' ? raw.route : {}) as Record<string, unknown>;
  const pub = (raw.publication && typeof raw.publication === 'object' ? raw.publication : {}) as Record<string, unknown>;
  const ver = (raw.version && typeof raw.version === 'object' ? raw.version : {}) as Record<string, unknown>;
  const art = (raw.artifact && typeof raw.artifact === 'object' ? raw.artifact : {}) as Record<string, unknown>;
  const bodyDoc = (art.body_doc && typeof art.body_doc === 'object' ? art.body_doc : {}) as Record<string, unknown>;
  const doc = bodyDoc.doc && typeof bodyDoc.doc === 'object' ? (bodyDoc.doc as Record<string, unknown>) : null;
  const prov = raw.image_provenance && typeof raw.image_provenance === 'object'
    ? (raw.image_provenance as Record<string, unknown>)
    : null;
  const nav = raw.nav && typeof raw.nav === 'object' ? (raw.nav as Record<string, unknown>) : null;

  return {
    image_url: optStr(raw.image_url),
    image_alt: optStr(raw.image_alt),
    image_provenance: prov
      ? {
          attribution: optStr(prov.attribution),
          creator: optStr(prov.creator),
          license: optStr(prov.license),
          source_url: optStr(prov.source_url),
          label: optStr(prov.label),
          ai_generated: typeof prov.ai_generated === 'boolean' ? prov.ai_generated : null,
        }
      : null,
    media_candidates: Array.isArray(raw.media_candidates)
      ? raw.media_candidates.map((item) => {
          const p = (item && typeof item === 'object' ? item : {}) as Record<string, unknown>;
          return {
            corpus_image_id: optStr(p.corpus_image_id),
            image_url: optStr(p.image_url),
            image_alt: optStr(p.image_alt),
            caption: optStr(p.caption),
            label: optStr(p.label),
            attribution: optStr(p.attribution),
            creator: optStr(p.creator),
            license: optStr(p.license),
            source_url: optStr(p.source_url),
          };
        })
      : null,
    nav: nav
      ? {
          revision: num(nav.revision),
          prev: num(nav.prev),
          next: optNum(nav.next),
          latest: optNum(nav.latest),
        }
      : null,
    route: {
      path: str(route.path),
      state: str(route.state),
      bare: str(route.bare),
      permalink: str(route.permalink),
    },
    publication: {
      id: str(pub.id),
      title: str(pub.title),
      slug: str(pub.slug),
      state: str(pub.state),
      kind: str(pub.kind),
    },
    version: {
      id: str(ver.id),
      revision: num(ver.revision),
      content_hash: str(ver.content_hash),
      source_revision_hash: str(ver.source_revision_hash),
      projection_hash: str(ver.projection_hash),
      manifest_hash: str(ver.manifest_hash),
      published_at: str(ver.published_at),
    },
    artifact: {
      manifest_id: str(art.manifest_id),
      media_type: str(art.media_type),
      content: str(art.content),
      body_doc: {
        doc: doc ? { content: normalizeSourceNodes(doc.content, 0) as SourceParagraphData[] | null } : null,
        schema: str(bodyDoc.schema),
      },
      render_model: Array.isArray(art.render_model)
        ? art.render_model.map((item) => {
            const b = (item && typeof item === 'object' ? item : {}) as Record<string, unknown>;
            return {
              id: str(b.id),
              kind: str(b.kind),
              text: str(b.text),
              start: num(b.start),
              end: num(b.end),
              span_id: str(b.span_id),
              text_hash: str(b.text_hash),
            };
          })
        : [],
    },
    citations: Array.isArray(raw.citations)
      ? raw.citations.map((item) => {
          const c = (item && typeof item === 'object' ? item : {}) as Record<string, unknown>;
          return {
            id: str(c.id),
            to_kind: str(c.to_kind),
            to_id: str(c.to_id),
          };
        })
      : [],
    references: Array.isArray(raw.references)
      ? raw.references.map((item) => {
          const r = (item && typeof item === 'object' ? item : {}) as Record<string, unknown>;
          return {
            id: optStr(r.id),
            excerpt: optStr(r.excerpt),
            citation_numbers: Array.isArray(r.citation_numbers)
              ? r.citation_numbers.filter((x): x is number => typeof x === 'number' && Number.isFinite(x))
              : null,
            kind: optStr(r.kind),
            target_kind: optStr(r.target_kind),
            route: optStr(r.route),
            url: optStr(r.url),
            title: optStr(r.title),
          };
        })
      : null,
    transclusions: Array.isArray(raw.transclusions)
      ? raw.transclusions.map((item) => {
          const t = (item && typeof item === 'object' ? item : {}) as Record<string, unknown>;
          const ref = t.ref && typeof t.ref === 'object' ? (t.ref as Record<string, unknown>) : null;
          const pol = t.access_policy && typeof t.access_policy === 'object'
            ? (t.access_policy as Record<string, unknown>)
            : null;
          return {
            ref: ref ? { quote: optStr(ref.quote) } : null,
            anchor_id: optStr(t.anchor_id),
            source_entity_id: optStr(t.source_entity_id),
            snapshot_text: optStr(t.snapshot_text),
            access_policy: pol ? { route: optStr(pol.route), visibility: optStr(pol.visibility) } : null,
          };
        })
      : null,
  };
}

export function parseCacheMaxAgeMs(header: string | null | undefined, pinned = true): number {
  if (!header) return 0;
  const lower = header.toLowerCase();
  if (/(?:^|[,\s])no-(?:store|cache)(?:$|[,\s=])/.test(lower)) return 0;
  const match = /(?:^|[,\s])max-age\s*=\s*(\d+)(?:$|[,\s])/.exec(lower);
  if (!match) return 0;
  const rawSeconds = Number(match[1]);
  if (!(rawSeconds > 0)) return 0;
  const capSeconds = pinned ? PINNED_MAX_AGE_SECONDS : BARE_MAX_AGE_SECONDS;
  return Math.min(rawSeconds, capSeconds) * 1000;
}

function pruneCacheableForEntry(route: string, entry: StoryCacheEntry): void {
  cacheableRoutes.delete(route);
  const permalink = entry.data?.route?.permalink ?? '';
  if (permalink && permalink !== route) {
    let stillReferenced = false;
    for (const [k, v] of storyCache) {
      if (k === permalink || v.data?.route?.permalink === permalink) {
        stillReferenced = true;
        break;
      }
    }
    if (!stillReferenced) cacheableRoutes.delete(permalink);
  }
}

function lruGetEntry(route: string, nowMs: number): StoryCacheEntry | null {
  const entry = storyCache.get(route);
  if (!entry) return null;
  if (nowMs >= entry.expiresAt) {
    storyCache.delete(route);
    pruneCacheableForEntry(route, entry);
    return null;
  }
  // Refresh LRU recency.
  storyCache.delete(route);
  storyCache.set(route, entry);
  return entry;
}

function lruGet(route: string, nowMs: number): ResolvedStoryData | null {
  return lruGetEntry(route, nowMs)?.data ?? null;
}

export function peekCachedStory(route: string, nowMs = Date.now()): ResolvedStoryData | null {
  if (!route) return null;
  const wantPinned = PINNED_STORY_ROUTE.test(route);
  const direct = lruGet(route, nowMs);
  if (direct && (!wantPinned || direct.route.permalink === route)) return direct;
  for (const [key, entry] of storyCache) {
    if (nowMs >= entry.expiresAt) continue;
    if (entry.data.route.permalink === route || (!wantPinned && entry.data.route.bare === route)) {
      storyCache.delete(key);
      storyCache.set(key, entry);
      return entry.data;
    }
  }
  return null;
}

function lruSet(route: string, data: ResolvedStoryData, raw: unknown, ttlMs: number, nowMs: number): void {
  if (ttlMs <= 0) return;
  storyCache.delete(route);
  storyCache.set(route, { data, raw, expiresAt: nowMs + ttlMs });
  while (storyCache.size > STORY_CACHE_MAX) {
    const oldest = storyCache.keys().next().value;
    if (oldest === undefined) break;
    const evicted = storyCache.get(oldest);
    storyCache.delete(oldest);
    if (evicted) pruneCacheableForEntry(oldest, evicted);
  }
}

function rememberRecentRaw(permalink: string, raw: unknown): void {
  if (!permalink) return;
  recentRawViews.delete(permalink);
  recentRawViews.set(permalink, raw);
  while (recentRawViews.size > RECENT_RAW_MAX) {
    const oldest = recentRawViews.keys().next().value;
    if (oldest === undefined) break;
    recentRawViews.delete(oldest);
  }
}

function markCacheable(route: string, data: ResolvedStoryData, cacheable: boolean): void {
  const permalink = typeof data?.route?.permalink === 'string' ? data.route.permalink : '';
  if (cacheable) {
    cacheableRoutes.add(route);
    if (permalink) cacheableRoutes.add(permalink);
  } else {
    cacheableRoutes.delete(route);
    if (permalink) cacheableRoutes.delete(permalink);
  }
}

export function isRouteCacheable(route: string): boolean {
  return !!route && cacheableRoutes.has(route);
}

function nextRouteSeq(route: string): number {
  const next = (routeFetchSeq.get(route) ?? 0) + 1;
  routeFetchSeq.set(route, next);
  return next;
}

type ResolveOpts = {
  fetcher?: typeof fetch;
  now?: () => number;
};

async function fetchAndStoreStory(
  origin: string,
  route: string,
  fetcher: typeof fetch,
  nowFn: () => number,
  bypassCache: boolean,
  seq: number,
): Promise<ResolvedStoryData> {
  const url = apiUrl(origin, '/api/platform/publications/resolve?route=' + encodeURIComponent(route));
  const response = await fetcher(url, {
    credentials: 'omit',
    redirect: 'error',
    ...(bypassCache ? { cache: 'no-store' as RequestCache } : {}),
    ...withDeadline(15000),
  });
  if (response.status !== 200) throw Error('Unavailable story');
  const raw = await response.json();
  if (!raw || typeof raw !== 'object') throw Error('Invalid story');
  const data = normalizeResolved(raw as Record<string, unknown>);

  // Guard against an older in-flight fetch overwriting a newer reload/refresh.
  if (routeFetchSeq.get(route) !== seq) {
    return data;
  }

  const ccHeader = response.headers?.get?.('cache-control') ?? '';
  const hasNoStore = /(?:^|[,\s])no-store(?:$|[,\s=])/i.test(ccHeader);
  const pinned = PINNED_STORY_ROUTE.test(route);
  const ttlMs = parseCacheMaxAgeMs(ccHeader, pinned);

  const nowMs = nowFn();
  if (ttlMs > 0) {
    lruSet(route, data, raw, ttlMs, nowMs);
    markCacheable(route, data, true);
  } else {
    storyCache.delete(route);
    markCacheable(route, data, false);
  }

  if (data.route.permalink) {
    if (hasNoStore) {
      recentRawViews.delete(data.route.permalink);
    } else {
      rememberRecentRaw(data.route.permalink, raw);
    }
  }
  return data;
}

export async function resolveStoryCached(
  origin: string,
  route: string,
  reloadTick: number,
  opts: ResolveOpts = {},
): Promise<ResolvedStoryData> {
  if (!route) throw Error('Missing story route');
  const fetcher = opts.fetcher ?? fetch;
  const nowFn = opts.now ?? Date.now;

  const prevTick = seenReloadTickByRoute.get(route) ?? 0;
  const bypassCache = reloadTick > 0 && reloadTick > prevTick;

  if (bypassCache) {
    seenReloadTickByRoute.set(route, reloadTick);
    const seq = nextRouteSeq(route);
    const prior = storyCache.get(route);
    storyCache.delete(route);
    if (prior) pruneCacheableForEntry(route, prior);
    else cacheableRoutes.delete(route);
    recentRawViews.delete(route);
    inFlight.delete(route);

    const promise = fetchAndStoreStory(origin, route, fetcher, nowFn, true, seq);
    inFlight.set(route, promise);
    try {
      return await promise;
    } finally {
      if (inFlight.get(route) === promise) inFlight.delete(route);
    }
  }

  const cached = lruGet(route, nowFn());
  if (cached) return cached;

  const pending = inFlight.get(route);
  if (pending) {
    try {
      return await pending;
    } catch {
      // If a coalesced background prefetch failed or was let go, retry explicitly.
    }
  }

  const seq = nextRouteSeq(route);
  const promise = fetchAndStoreStory(origin, route, fetcher, nowFn, false, seq);
  inFlight.set(route, promise);
  try {
    return await promise;
  } finally {
    if (inFlight.get(route) === promise) inFlight.delete(route);
  }
}

export async function prefetchStory(
  origin: string,
  route: string,
  opts: ResolveOpts = {},
): Promise<boolean> {
  if (!PINNED_STORY_ROUTE.test(route)) return false;
  const fetcher = opts.fetcher ?? fetch;
  const nowFn = opts.now ?? Date.now;
  if (lruGet(route, nowFn()) !== null) return false;
  const existing = inFlight.get(route);
  if (existing) {
    try {
      await existing;
      return lruGet(route, nowFn()) !== null;
    } catch {
      return false;
    }
  }
  if (activePrefetches >= MAX_ACTIVE_PREFETCHES) return false;
  activePrefetches += 1;
  const seq = nextRouteSeq(route);
  const promise = fetchAndStoreStory(origin, route, fetcher, nowFn, false, seq);
  inFlight.set(route, promise);
  try {
    await promise;
    return lruGet(route, nowFn()) !== null;
  } catch {
    return false;
  } finally {
    activePrefetches = Math.max(0, activePrefetches - 1);
    if (inFlight.get(route) === promise) inFlight.delete(route);
  }
}

export async function prefetchAdjacent(
  origin: string,
  prevPage: string,
  nextPage: string,
  currentPermalink: string,
  opts: ResolveOpts = {},
): Promise<number> {
  if (!isRouteCacheable(currentPermalink)) return 0;
  const seen = new Set<string>([currentPermalink]);
  const targets: string[] = [];
  for (const candidate of [nextPage, prevPage]) {
    const trimmed = (candidate ?? '').trim();
    if (!trimmed || seen.has(trimmed) || !PINNED_STORY_ROUTE.test(trimmed)) continue;
    seen.add(trimmed);
    targets.push(trimmed);
    if (targets.length >= MAX_ACTIVE_PREFETCHES) break;
  }
  if (targets.length === 0) return 0;
  const results = await Promise.all(targets.map((route) => prefetchStory(origin, route, opts)));
  return results.reduce((sum, ok) => sum + (ok ? 1 : 0), 0);
}

// Reuses the already-fetched immutable raw Resolved JSON for storyPanels()
// only when every identity & projection field matches exactly.
export function getCachedStoryView(
  permalink: string,
  bare: string,
  version: string,
  revision: number,
  projection: string,
  schema: string,
  nowMs = Date.now(),
): Record<string, unknown> | null {
  const matches = (view: unknown): view is Record<string, unknown> => {
    if (!view || typeof view !== 'object') return false;
    const v = view as {
      route?: { bare?: unknown; permalink?: unknown };
      version?: { id?: unknown; revision?: unknown; projection_hash?: unknown };
      artifact?: { body_doc?: { schema?: unknown } };
    };
    return (
      v.route?.bare === bare &&
      v.route?.permalink === permalink &&
      v.version?.id === version &&
      v.version?.revision === revision &&
      v.version?.projection_hash === projection &&
      v.artifact?.body_doc?.schema === schema
    );
  };

  const fromLru = lruGetEntry(permalink, nowMs)?.raw;
  if (matches(fromLru)) return fromLru;
  const fromRecent = recentRawViews.get(permalink);
  if (matches(fromRecent)) return fromRecent;
  return null;
}

export function resetStoryCacheForTest(): void {
  clipsFeed = EMPTY_CLIPS;
  clipsByBare = new Map();
  clipsGen = 0;
  clipsFetchSeq = 0;
  storyCache.clear();
  recentRawViews.clear();
  cacheableRoutes.clear();
  inFlight.clear();
  routeFetchSeq.clear();
  seenReloadTickByRoute.clear();
  activePrefetches = 0;
}
