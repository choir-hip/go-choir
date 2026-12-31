// Failure list for client-side clips memory cache, LRU story cache, adjacent
// story prefetch, typed-story view reuse, and runtime script externalization:
//  C1 Clips summary: fetchPublicClips stores full clips in TS memory, returns tiny {ready, gen, count}.
//  C2 Clips failure & cache bypass: non-200, network error, or malformed payload throws without corrupting prior state; tick > 0 sends cache: 'no-store'.
//  C3 Clips refresh, route index & race guard: refresh bumps monotonic gen, updates O(1) bare-route index, and older slow fetch cannot overwrite a newer refresh.
//  C4 Zero gen guard: gen <= 0 always yields an empty clip feed.
//  S1 Uncached default & no-store: missing Cache-Control, no-store, no-cache, or max-age=0 never caches (even on prefetch), never prefetches, and no-store never writes recentRawViews.
//  S2 Cacheable LRU hit: public/private max-age > 0 caches Resolved JSON; repeat read makes 0 fetches.
//  S3 LRU bound (24) & cacheable pruning: 25th distinct story evicts LRU and prunes cacheableRoutes; reading an older entry refreshes recency.
//  S4 TTL & caps: expired entries refetch and prune cacheableRoutes; pinned /vN caps at 300s, bare routes cap at 60s, huge max-age clamps cleanly before ms multiply.
//  S5 Route-bound reload: higher reloadTick for route evicts & fetches with cache: 'no-store'; other routes stay cached; failed reload lets next tick retry.
//  S6 In-flight coalescing & reload race: concurrent reads coalesce; slow normal fetch resolving after a faster reload never overwrites fresh cache.
//  S7 Adjacent prefetch & concurrency cap: only runs when current story was cacheable; only caches when prefetched response carries positive max-age; caps global activePrefetches at 2.
//  S8 Typed-story reuse & mismatch fallback: storyPanels reuses cached raw Resolved JSON when all 6 identity fields match (0 second fetch), else fetches fresh.
//  E1 Externalize large script: >100 KB plain inline <script> moves to exact-app.<hash12>.js registered in files.
//  E2 Preserve small & attributed scripts: small inline scripts and <script type="module"> / <script src=...> stay untouched.
//  E3 Deduplicate across HTML pages: identical large runtime scripts across multiple pages produce one hashed asset.
//  E4 Sequential tag scanner: literal "<script>" inside a small script string or ">" in quoted attrs never corrupts earlier scripts or misses the real >100 KB runtime script.

import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {
  fetchPublicClips,
  getCachedStoryView,
  getPublicClipsFeed,
  getPublicClipsForRoute,
  isRouteCacheable,
  parseCacheMaxAgeMs,
  prefetchAdjacent,
  prefetchStory,
  resetStoryCacheForTest,
  resolveStoryCached,
} from './story-cache.ts';
import { storyPanels } from './app.ts';
import { externalizeRuntimeScript } from './package-web.mjs';

function makeResolved(slug: string, rev = 1, extra: Record<string, unknown> = {}) {
  const bare = `/pub/texture/${slug}`;
  const permalink = `${bare}/v${rev}`;
  return {
    route: { path: bare, state: 'active', bare, permalink },
    publication: { id: `pub-${slug}`, title: `Title ${slug} v${rev}`, slug, state: 'published', kind: 'story' },
    version: {
      id: `ver-${slug}-${rev}`,
      revision: rev,
      content_hash: 'ch',
      source_revision_hash: 'srh',
      projection_hash: `proj-${slug}-${rev}`,
      manifest_hash: 'mh',
      published_at: '2026-12-30T10:00:00Z',
    },
    artifact: {
      manifest_id: 'man-1',
      media_type: 'text/plain; charset=utf-8',
      content: `Body for ${slug} v${rev}`,
      body_doc: { schema: 'choir.texture_doc.v1' },
      render_model: [
        { id: 'b1', kind: 'paragraph', text: `Body for ${slug} v${rev}`, start: 0, end: 12, span_id: 'sp', text_hash: 'th' },
      ],
    },
    citations: [],
    references: [],
    ...extra,
  };
}

function makeClip(id: string, route: string) {
  return {
    clip_id: id,
    story: { route, version: 1, title: 'Clip story' },
    show: 'Daily Brief',
    episode_title: 'Morning',
    audio_url: 'https://media.example/ep.mp3',
    duration_seconds: 90,
    start: 10,
    end: 40,
    quote: 'A podcast quote.',
  };
}

beforeEach(() => {
  resetStoryCacheForTest();
});

afterEach(() => {
  resetStoryCacheForTest();
});

describe('public clips TS memory cache (C1-C4)', () => {
  test('C1-C4: fetches clips into memory, uses cache no-store on refresh, indexes by route, handles 503 and slow-refresh race', async () => {
    const requests: { url: string; init?: RequestInit }[] = [];
    let attempt = 0;
    const mockFetch = (async (input: string | URL | Request, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
      requests.push({ url, init });
      attempt += 1;
      if (attempt === 1) {
        return new Response(
          JSON.stringify({
            generated_at: '2026-12-30T12:00:00Z',
            clips: [
              makeClip('c1', '/pub/texture/alpha'),
              makeClip('c2', '/pub/texture/beta'),
            ],
          }),
          { status: 200, headers: { 'content-type': 'application/json' } },
        );
      }
      if (attempt === 2) {
        return new Response('Unavailable', { status: 503 });
      }
      if (attempt === 3) {
        return new Response(JSON.stringify({ generated_at: 'bad' }), { status: 200 });
      }
      return new Response(
        JSON.stringify({
          generated_at: '2026-12-30T13:00:00Z',
          clips: [makeClip('c3', '/pub/texture/gamma')],
        }),
        { status: 200, headers: { 'content-type': 'application/json' } },
      );
    }) as typeof fetch;

    const s1 = await fetchPublicClips('https://choir.news', 0, mockFetch);
    expect(s1).toEqual({ ready: true, gen: 1, count: 2 });
    expect(Object.keys(s1).sort()).toEqual(['count', 'gen', 'ready']);
    expect(requests[0].url).toBe('https://choir.news/api/platform/podcast-clips?limit=200');
    expect(requests[0].init?.credentials).toBe('omit');
    expect(requests[0].init?.cache).toBeUndefined();

    expect(getPublicClipsFeed(0).clips).toEqual([]);
    expect(getPublicClipsFeed(s1.gen).clips).toHaveLength(2);
    expect(getPublicClipsForRoute('/pub/texture/alpha', s1.gen).clips.map((c) => c.clip_id)).toEqual(['c1']);
    expect(getPublicClipsForRoute('/pub/texture/missing', s1.gen).clips).toEqual([]);
    expect(getPublicClipsForRoute('/pub/texture/alpha', 0).clips).toEqual([]);

    // 503 throws, sends cache: 'no-store' on tick > 0, and preserves prior cache
    await expect(fetchPublicClips('https://choir.news', 1, mockFetch)).rejects.toThrow();
    expect(requests[1].init?.cache).toBe('no-store');
    expect(getPublicClipsFeed(s1.gen).clips).toHaveLength(2);

    // Invalid payload (missing clips array) throws
    await expect(fetchPublicClips('https://choir.news', 2, mockFetch)).rejects.toThrow();

    // Retry refreshes cache and bumps generation
    const s2 = await fetchPublicClips('https://choir.news', 3, mockFetch);
    expect(s2).toEqual({ ready: true, gen: 2, count: 1 });
    expect(requests[3].init?.cache).toBe('no-store');
    expect(getPublicClipsForRoute('/pub/texture/alpha', s2.gen).clips).toEqual([]);
    expect(getPublicClipsForRoute('/pub/texture/gamma', s2.gen).clips.map((c) => c.clip_id)).toEqual(['c3']);

    // Out-of-order slow refresh cannot overwrite a newer refresh
    let releaseSlow!: () => void;
    const slowGate = new Promise<void>((r) => { releaseSlow = r; });
    let raceCall = 0;
    const raceFetch = (async () => {
      raceCall += 1;
      if (raceCall === 1) {
        await slowGate;
        return new Response(JSON.stringify({ generated_at: 'stale', clips: [makeClip('stale', '/pub/texture/stale')] }), { status: 200 });
      }
      return new Response(JSON.stringify({ generated_at: 'fresh', clips: [makeClip('fresh', '/pub/texture/fresh')] }), { status: 200 });
    }) as typeof fetch;

    const slowReq = fetchPublicClips('https://choir.news', 4, raceFetch);
    const freshSummary = await fetchPublicClips('https://choir.news', 5, raceFetch);
    expect(freshSummary.gen).toBe(3);
    releaseSlow();
    await slowReq;
    expect(getPublicClipsForRoute('/pub/texture/fresh', freshSummary.gen).clips.map((c) => c.clip_id)).toEqual(['fresh']);
    expect(getPublicClipsForRoute('/pub/texture/stale', freshSummary.gen).clips).toEqual([]);
  });
});

describe('story LRU cache, reload, coalescing and adjacent prefetch (S1-S8)', () => {
  test('parseCacheMaxAgeMs clamps pinned (300s), bare (60s), huge values, and rejects no-store/no-cache/zero', () => {
    expect(parseCacheMaxAgeMs(null)).toBe(0);
    expect(parseCacheMaxAgeMs('')).toBe(0);
    expect(parseCacheMaxAgeMs('no-store')).toBe(0);
    expect(parseCacheMaxAgeMs('no-cache, max-age=60')).toBe(0);
    expect(parseCacheMaxAgeMs('public, max-age=0')).toBe(0);
    expect(parseCacheMaxAgeMs('public, max-age=60', true)).toBe(60_000);
    expect(parseCacheMaxAgeMs('private, max-age=120', true)).toBe(120_000);
    expect(parseCacheMaxAgeMs('public, max-age=3600, immutable', true)).toBe(300_000);
    expect(parseCacheMaxAgeMs('public, max-age=3600', false)).toBe(60_000);
    expect(parseCacheMaxAgeMs('public, max-age=999999999999999999999999', true)).toBe(300_000);
    expect(parseCacheMaxAgeMs('public, max-age=999999999999999999999999', false)).toBe(60_000);
  });

  test('S1: uncached responses (missing header, max-age=0, no-store) never cache (even on prefetch), never trigger prefetch, and no-store skips recentRawViews', async () => {
    let calls = 0;
    const mockFetch = (async (input: string | URL | Request) => {
      calls += 1;
      const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url);
      const route = url.searchParams.get('route') ?? '';
      const slug = route.split('/')[3] || 'a';
      const headers: Record<string, string> =
        calls === 1 ? {}
          : calls === 2 ? { 'cache-control': 'no-store' }
            : calls === 3 ? {}
              : { 'cache-control': 'public, max-age=0' };
      return new Response(JSON.stringify(makeResolved(slug, 1)), { status: 200, headers });
    }) as typeof fetch;

    const r1 = await resolveStoryCached('https://choir.news', '/pub/texture/a/v1', 0, { fetcher: mockFetch });
    expect(r1.publication.title).toBe('Title a v1');
    expect(isRouteCacheable('/pub/texture/a/v1')).toBe(false);
    // Normal non-no-store response still populates recentRawViews for storyPanels
    expect(getCachedStoryView('/pub/texture/a/v1', '/pub/texture/a', 'ver-a-1', 1, 'proj-a-1', 'choir.texture_doc.v1')).not.toBeNull();

    // Second read gets Cache-Control: no-store -> clears recentRawViews too
    await resolveStoryCached('https://choir.news', '/pub/texture/a/v1', 0, { fetcher: mockFetch });
    expect(calls).toBe(2);
    expect(getCachedStoryView('/pub/texture/a/v1', '/pub/texture/a', 'ver-a-1', 1, 'proj-a-1', 'choir.texture_doc.v1')).toBeNull();

    // Adjacent prefetch does nothing for uncached current story
    const prefetched = await prefetchAdjacent(
      'https://choir.news',
      '/pub/texture/prev/v1',
      '/pub/texture/next/v1',
      '/pub/texture/a/v1',
      { fetcher: mockFetch },
    );
    expect(prefetched).toBe(0);
    expect(calls).toBe(2);

    // Direct prefetchStory with missing Cache-Control or max-age=0 does NOT cache
    expect(await prefetchStory('https://choir.news', '/pub/texture/p1/v1', { fetcher: mockFetch })).toBe(false);
    expect(await prefetchStory('https://choir.news', '/pub/texture/p2/v1', { fetcher: mockFetch })).toBe(false);
    expect(isRouteCacheable('/pub/texture/p1/v1')).toBe(false);
    expect(isRouteCacheable('/pub/texture/p2/v1')).toBe(false);
    // Reading p1 still hits network
    await resolveStoryCached('https://choir.news', '/pub/texture/p1/v1', 0, { fetcher: mockFetch });
    expect(calls).toBe(5);
  });

  test('S2-S4: LRU caches 24 entries, refreshes recency, prunes cacheableRoutes on eviction/expiry, enforces 300s pinned & 60s bare caps', async () => {
    let now = 1_000_000;
    const fetched: string[] = [];
    const mockFetch = (async (input: string | URL | Request) => {
      const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url);
      const route = url.searchParams.get('route') ?? '';
      fetched.push(route);
      const slug = route.split('/')[3] || 's';
      return new Response(JSON.stringify(makeResolved(slug, 1)), {
        status: 200,
        headers: { 'cache-control': 'public, max-age=600' },
      });
    }) as typeof fetch;

    const opts = { fetcher: mockFetch, now: () => now };

    // Fill 24 entries: s-0 .. s-23
    for (let i = 0; i < 24; i++) {
      await resolveStoryCached('https://choir.news', `/pub/texture/s-${i}/v1`, 0, opts);
    }
    expect(fetched).toHaveLength(24);
    expect(isRouteCacheable('/pub/texture/s-1/v1')).toBe(true);

    // Access s-0 -> cache hit, promotes s-0 to most recent (so s-1 becomes LRU)
    await resolveStoryCached('https://choir.news', '/pub/texture/s-0/v1', 0, opts);
    expect(fetched).toHaveLength(24);

    // Insert 25th entry -> evicts s-1 and prunes s-1 from cacheableRoutes
    await resolveStoryCached('https://choir.news', '/pub/texture/s-24/v1', 0, opts);
    expect(fetched).toHaveLength(25);
    expect(isRouteCacheable('/pub/texture/s-1/v1')).toBe(false);
    expect(isRouteCacheable('/pub/texture/s-0/v1')).toBe(true);

    // s-0 still cached (0 new fetch)
    await resolveStoryCached('https://choir.news', '/pub/texture/s-0/v1', 0, opts);
    expect(fetched).toHaveLength(25);

    // s-1 was evicted -> refetches
    await resolveStoryCached('https://choir.news', '/pub/texture/s-1/v1', 0, opts);
    expect(fetched).toHaveLength(26);

    // Bare route caps at 60s even when server sends max-age=600
    await resolveStoryCached('https://choir.news', '/pub/texture/bare-cap', 0, opts);
    expect(fetched).toHaveLength(27);
    now += 59_000;
    await resolveStoryCached('https://choir.news', '/pub/texture/bare-cap', 0, opts);
    expect(fetched).toHaveLength(27);
    now += 2_000;
    await resolveStoryCached('https://choir.news', '/pub/texture/bare-cap', 0, opts);
    expect(fetched).toHaveLength(28);

    // Pinned s-0 still valid at +299s total (61s already elapsed; advance +238s = 299s)
    now += 238_000;
    await resolveStoryCached('https://choir.news', '/pub/texture/s-0/v1', 0, opts);
    expect(fetched).toHaveLength(28);

    // Advance past 300s cap -> expires and prunes cacheableRoutes before refetching
    now += 2_000;
    expect(getCachedStoryView('/pub/texture/s-0/v1', '/pub/texture/s-0', 'ver-s-0-1', 1, 'proj-s-0-1', 'choir.texture_doc.v1', now)).toBeNull();
    expect(isRouteCacheable('/pub/texture/s-0/v1')).toBe(false);
    await resolveStoryCached('https://choir.news', '/pub/texture/s-0/v1', 0, opts);
    expect(fetched).toHaveLength(29);
  });

  test('S5: route-bound reloadTick sends cache: no-store, leaves other routes cached, and retries on next tick after failure', async () => {
    let revCounter = 0;
    let failNext = false;
    const calls: { route: string; cache?: RequestCache }[] = [];
    const mockFetch = (async (input: string | URL | Request, init?: RequestInit) => {
      const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url);
      const route = url.searchParams.get('route') ?? '';
      calls.push({ route, cache: init?.cache });
      if (failNext) {
        failNext = false;
        return new Response('Error', { status: 503 });
      }
      revCounter += 1;
      const slug = route.split('/')[3] || 'a';
      return new Response(
        JSON.stringify(makeResolved(slug, 1, { artifact: { ...makeResolved(slug, 1).artifact, content: `Fetch #${revCounter}` } })),
        { status: 200, headers: { 'cache-control': 'public, max-age=60' } },
      );
    }) as typeof fetch;

    const a1 = await resolveStoryCached('https://choir.news', '/pub/texture/a/v1', 0, { fetcher: mockFetch });
    const b1 = await resolveStoryCached('https://choir.news', '/pub/texture/b/v1', 0, { fetcher: mockFetch });
    expect(a1.artifact.content).toBe('Fetch #1');
    expect(b1.artifact.content).toBe('Fetch #2');
    expect(calls[0].cache).toBeUndefined();

    // Explicit reload on B (reloadTick=1) forces fresh fetch with cache: 'no-store'
    const b2 = await resolveStoryCached('https://choir.news', '/pub/texture/b/v1', 1, { fetcher: mockFetch });
    expect(b2.artifact.content).toBe('Fetch #3');
    expect(calls[2]).toEqual({ route: '/pub/texture/b/v1', cache: 'no-store' });

    // Re-reading B with same tick=1 hits cache
    const b2Cached = await resolveStoryCached('https://choir.news', '/pub/texture/b/v1', 1, { fetcher: mockFetch });
    expect(b2Cached.artifact.content).toBe('Fetch #3');
    expect(calls).toHaveLength(3);

    // Navigating back to A with tick=0 MUST still hit cache!
    const a2 = await resolveStoryCached('https://choir.news', '/pub/texture/a/v1', 0, { fetcher: mockFetch });
    expect(a2.artifact.content).toBe('Fetch #1');
    expect(calls).toHaveLength(3);

    // Failed reload on A (tick=2), followed by successful retry (tick=3)
    failNext = true;
    await expect(resolveStoryCached('https://choir.news', '/pub/texture/a/v1', 2, { fetcher: mockFetch })).rejects.toThrow();
    const a3 = await resolveStoryCached('https://choir.news', '/pub/texture/a/v1', 3, { fetcher: mockFetch });
    expect(a3.artifact.content).toBe('Fetch #4');
    expect(calls[4]).toEqual({ route: '/pub/texture/a/v1', cache: 'no-store' });
  });

  test('S6: concurrent reads coalesce, and a slow in-flight read resolving after a faster reload never overwrites fresh cache', async () => {
    let calls = 0;
    let releaseCoalesce!: () => void;
    const gate = new Promise<void>((r) => { releaseCoalesce = r; });
    const mockFetch = (async () => {
      calls += 1;
      await gate;
      return new Response(JSON.stringify(makeResolved('shared', 1)), {
        status: 200,
        headers: { 'cache-control': 'public, max-age=60' },
      });
    }) as typeof fetch;

    const p1 = resolveStoryCached('https://choir.news', '/pub/texture/shared/v1', 0, { fetcher: mockFetch });
    const p2 = resolveStoryCached('https://choir.news', '/pub/texture/shared/v1', 0, { fetcher: mockFetch });
    releaseCoalesce();
    const [r1, r2] = await Promise.all([p1, p2]);
    expect(calls).toBe(1);
    expect(r1.publication.title).toBe('Title shared v1');
    expect(r2.publication.title).toBe('Title shared v1');

    // Race: slow normal fetch in flight -> reload arrives and resolves first -> slow normal fetch resolves later
    let releaseSlow!: () => void;
    const slowGate = new Promise<void>((r) => { releaseSlow = r; });
    let raceAttempt = 0;
    const raceFetch = (async (_input: string | URL | Request, init?: RequestInit) => {
      raceAttempt += 1;
      if (raceAttempt === 1) {
        await slowGate;
        return new Response(
          JSON.stringify(makeResolved('race', 1, { artifact: { ...makeResolved('race', 1).artifact, content: 'Stale slow' } })),
          { status: 200, headers: { 'cache-control': 'public, max-age=60' } },
        );
      }
      expect(init?.cache).toBe('no-store');
      return new Response(
        JSON.stringify(makeResolved('race', 1, { artifact: { ...makeResolved('race', 1).artifact, content: 'Fresh reload' } })),
        { status: 200, headers: { 'cache-control': 'public, max-age=60' } },
      );
    }) as typeof fetch;

    const slowNormal = resolveStoryCached('https://choir.news', '/pub/texture/race/v1', 0, { fetcher: raceFetch });
    const fastReload = await resolveStoryCached('https://choir.news', '/pub/texture/race/v1', 1, { fetcher: raceFetch });
    expect(fastReload.artifact.content).toBe('Fresh reload');
    releaseSlow();
    await slowNormal;

    // Cache MUST retain 'Fresh reload', never overwritten by late-arriving 'Stale slow'
    const afterRace = await resolveStoryCached('https://choir.news', '/pub/texture/race/v1', 1, { fetcher: raceFetch });
    expect(afterRace.artifact.content).toBe('Fresh reload');
    expect(raceAttempt).toBe(2);
  });

  test('S7: prefetchAdjacent warms pinned prev/next, ignores bare/invalid/errors, and caps global activePrefetches at 2', async () => {
    const fetched: string[] = [];
    const mockFetch = (async (input: string | URL | Request) => {
      const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url);
      const route = url.searchParams.get('route') ?? '';
      fetched.push(route);
      if (route.includes('broken')) return new Response('Not found', { status: 404 });
      const slug = route.split('/')[3] || 'x';
      return new Response(JSON.stringify(makeResolved(slug, 1)), {
        status: 200,
        headers: { 'cache-control': 'public, max-age=60' },
      });
    }) as typeof fetch;

    // Load current cacheable story
    await resolveStoryCached('https://choir.news', '/pub/texture/mid/v1', 0, { fetcher: mockFetch });
    expect(fetched).toEqual(['/pub/texture/mid/v1']);

    // Bare routes & invalid routes are ignored
    const skipped = await prefetchAdjacent(
      'https://choir.news',
      '/pub/texture/bare-only',
      'https://evil.example/v1',
      '/pub/texture/mid/v1',
      { fetcher: mockFetch },
    );
    expect(skipped).toBe(0);
    expect(fetched).toEqual(['/pub/texture/mid/v1']);

    // Valid pinned Unicode prev + broken next: warms prev, swallows 404 on next
    const warmed = await prefetchAdjacent(
      'https://choir.news',
      '/pub/texture/東京-1/v2',
      '/pub/texture/broken/v1',
      '/pub/texture/mid/v1',
      { fetcher: mockFetch },
    );
    expect(warmed).toBe(1);
    expect(fetched).toEqual(['/pub/texture/mid/v1', '/pub/texture/broken/v1', '/pub/texture/東京-1/v2']);

    // Reading prefetched prev hits cache with 0 additional fetches
    const prev = await resolveStoryCached('https://choir.news', '/pub/texture/東京-1/v2', 0, { fetcher: mockFetch });
    expect(prev.publication.slug).toBe('東京-1');
    expect(fetched).toHaveLength(3);

    // Global activePrefetches cap = 2 across overlapping navigations
    const gates: (() => void)[] = [];
    let inflightCount = 0;
    let maxConcurrent = 0;
    const slowFetch = (async (input: string | URL | Request) => {
      const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url);
      const route = url.searchParams.get('route') ?? '';
      const slug = route.split('/')[3] || 'g';
      inflightCount += 1;
      maxConcurrent = Math.max(maxConcurrent, inflightCount);
      await new Promise<void>((r) => gates.push(r));
      inflightCount -= 1;
      return new Response(JSON.stringify(makeResolved(slug, 1)), {
        status: 200,
        headers: { 'cache-control': 'public, max-age=60' },
      });
    }) as typeof fetch;

    const batch1 = prefetchAdjacent('https://choir.news', '/pub/texture/g1/v1', '/pub/texture/g2/v1', '/pub/texture/mid/v1', { fetcher: slowFetch });
    const batch2 = prefetchAdjacent('https://choir.news', '/pub/texture/g3/v1', '/pub/texture/g4/v1', '/pub/texture/mid/v1', { fetcher: slowFetch });
    expect(await batch2).toBe(0);
    expect(maxConcurrent).toBe(2);
    while (gates.length) gates.shift()!();
    expect(await batch1).toBe(2);
  });

  test('S8: storyPanels reuses cached raw Resolved view when all 6 identity fields match and falls back to fresh fetch on mismatch', async () => {
    const bare = '/pub/texture/typed-cached';
    const permalink = `${bare}/v2`;
    let fetchCount = 0;
    const origFetch = globalThis.fetch;
    globalThis.fetch = (async () => {
      fetchCount += 1;
      const proj = fetchCount === 1 ? 'proj-typed-cached-2' : 'proj-typed-cached-fresh';
      return new Response(
        JSON.stringify(
          makeResolved('typed-cached', 2, {
            version: {
              id: 'ver-typed-cached-2',
              revision: 2,
              content_hash: 'ch',
              source_revision_hash: 'srh',
              projection_hash: proj,
              manifest_hash: 'mh',
              published_at: '2026-12-30T10:00:00Z',
            },
            artifact: {
              manifest_id: 'm1',
              media_type: 'text/plain',
              content: 'Typed story',
              render_model: [],
              body_doc: {
                schema: 'choir.texture_doc.v4',
                doc: {
                  content: [
                    {
                      type: 'paragraph',
                      content: [{ type: 'text', text: fetchCount === 1 ? 'Cached typed paragraph.' : 'Fresh typed paragraph.' }],
                    },
                  ],
                },
              },
            },
          }),
        ),
        { status: 200, headers: { 'content-type': 'application/json', 'cache-control': 'public, max-age=60' } },
      );
    }) as typeof fetch;

    try {
      await resolveStoryCached('https://choir.news', permalink, 0);
      expect(fetchCount).toBe(1);
      expect(getCachedStoryView(permalink, bare, 'ver-typed-cached-2', 2, 'proj-typed-cached-2', 'choir.texture_doc.v4')).not.toBeNull();

      // Exact identity match -> 0 additional fetch
      const rows = await storyPanels('choir.texture_doc.v4', bare, permalink, 2, 'ver-typed-cached-2', 'proj-typed-cached-2');
      expect(rows).toHaveLength(1);
      expect(fetchCount).toBe(1);

      // Mismatched projection_hash -> cache misses and falls back to fresh fetch
      expect(getCachedStoryView(permalink, bare, 'ver-typed-cached-2', 2, 'proj-typed-cached-fresh', 'choir.texture_doc.v4')).toBeNull();
      const freshRows = await storyPanels('choir.texture_doc.v4', bare, permalink, 2, 'ver-typed-cached-2', 'proj-typed-cached-fresh');
      expect(freshRows).toHaveLength(1);
      expect(fetchCount).toBe(2);
    } finally {
      globalThis.fetch = origFetch;
    }
  });
});

describe('package-web externalizeRuntimeScript (E1-E4)', () => {
  test('E1-E3: extracts >100KB inline runtime script into hashed asset, preserves small/attributed scripts, deduplicates', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'exact3-ext-'));
    try {
      const bigBody = `(()=>{const $symbols=${JSON.stringify('x'.repeat(120_000))};console.log($symbols.length)})();`;
      const smallBody = 'window.choirWeb={slow:()=>false};';
      const moduleBody = `export const x=${JSON.stringify('y'.repeat(120_000))};`;
      const html = `<!doctype html><html><head><script>${smallBody}</script><script type="module">${moduleBody}</script><script src="/exact3/keep.js"></script></head><body><script>${bigBody}</script></body></html>`;
      const files: Record<string, string> = {};

      const out1 = externalizeRuntimeScript(html, tmp, files);
      const assetNames = Object.keys(files);
      expect(assetNames).toHaveLength(1);
      const asset = assetNames[0];
      expect(asset).toMatch(/^exact-app\.[0-9a-f]{12}\.js$/);
      expect(files[asset]).toBe(asset);
      expect(fs.readFileSync(path.join(tmp, asset), 'utf8')).toBe(bigBody);
      expect(out1).toContain(`<script src="/exact3/${asset}"></script>`);
      expect(out1).toContain(`<script>${smallBody}</script>`);
      expect(out1).toContain(`<script type="module">${moduleBody}</script>`);
      expect(out1).toContain(`<script src="/exact3/keep.js"></script>`);
      expect(out1).not.toContain(bigBody);

      // Deduplicates across a second HTML page
      const out2 = externalizeRuntimeScript(html, tmp, files);
      expect(out2).toBe(out1);
      expect(Object.keys(files)).toEqual([asset]);
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true });
    }
  });

  test('E4: sequential tag scanner skips literal <script> inside earlier script strings and quoted > in attributes', () => {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'exact3-ext-e4-'));
    try {
      const trickySmall = `window.probe="<script>fake";const y='<script>';`;
      const trickyAttr = `console.log("attr with >");`;
      const bigBody = `(()=>{const $symbols=${JSON.stringify('z'.repeat(120_000))};return $symbols.length})();`;
      const html = `<!doctype html><html><head><script>${trickySmall}</script><script data-note="a>b">${trickyAttr}</script></head><body><script>${bigBody}</script></body></html>`;
      const files: Record<string, string> = {};

      const out = externalizeRuntimeScript(html, tmp, files);
      const assetNames = Object.keys(files);
      expect(assetNames).toHaveLength(1);
      const asset = assetNames[0];
      expect(fs.readFileSync(path.join(tmp, asset), 'utf8')).toBe(bigBody);
      expect(out).toContain(`<script>${trickySmall}</script>`);
      expect(out).toContain(`<script data-note="a>b">${trickyAttr}</script>`);
      expect(out).toContain(`<script src="/exact3/${asset}"></script>`);
      expect(out).not.toContain(bigBody);
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true });
    }
  });
});
