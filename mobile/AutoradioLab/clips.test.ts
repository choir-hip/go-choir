// The clips pages under bun test: a show's clip rows and what a row does. These carry the rules of the Swift JoinsTests (J1, J3, J6) and the
// shared half of DJClipsTests that belong to the pages; the native half ("clips play from fingerprinted audio") stays in ClipLocatorTests, where the
// locator and the fingerprint are. Failure list:
//  C1 the fixture's clips parse; a row with no id, no http(s) audio or an empty or negative range is dropped; a bad body is nothing.
//  C2 "clips play from fingerprinted audio": a row offers the clip only when both fingerprints decode (12 s each, version 1, bands 8), the file is
//     seekable by bitrate and the bitrate is known; any other row says "episode only" and Play never asks the locator for it.
//  C3 a show lists its own clips (the feed matched without case or a trailing slash), ordered by id, at most ten, with the quote, the story and the length.
//  C4 a show's feed is asked once a session (and again after a retry), not on every draw; a 404 or a failure is no rows, silently.
//  C5 Play and Queue answer the clip's id for the native locator; a clip the phone does not have says so; Open episode answers the episode's page with
//     the clip's audio and start in the address, and does nothing for a clip with no feed.
import { beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import * as C from './clips.ts';
import { allElements, ancestors } from './contract-rules.ts';
import { parseEpisode } from './podcast-model.ts';
import { nextGeneration } from './api.ts';

const body = JSON.parse(readFileSync(new URL('../fixtures/podcasts/clips.json', import.meta.url), 'utf8')) as { clips: Record<string, unknown>[] };
const FEED = 'https://feeds.example.com/show.xml';
let calls: string[] = [];
let handler: (u: URL) => Response;

beforeEach(() => {
  C.forget(); calls = [];
  handler = () => new Response(JSON.stringify(body), { status: 200 });
  globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); return handler(new URL(String(input))); }) as typeof fetch;
});

describe('C1 parsing', () => {
  test('the fixture parses; unusable rows are dropped', () => {
    expect(C.parseClips(body).map((c) => c.clipID)).toEqual(['clip-000000000001', 'clip-000000000002', 'clip-000000000003', 'clip-000000000004']);
    const bad = [{ ...body.clips[0], clip_id: '' }, { ...body.clips[0], audio_url: 'file:///x.mp3' }, { ...body.clips[0], start: 70, end: 10 }, { ...body.clips[0], start: -1 }, 'x', null];
    expect(C.parseClips({ clips: bad })).toEqual([]);
    for (const b of [null, 'nope', {}, { clips: 'x' }]) expect(C.parseClips(b)).toEqual([]);
  });
});

describe('C2 clips play from fingerprinted audio', () => {
  const fp = (o: Record<string, unknown> = {}): ReturnType<typeof C.parseClip> => C.parseClip({ ...body.clips[0], fingerprint: { ...(body.clips[0].fingerprint as object), ...o } });
  test('a usable fingerprint offers the clip', () => { expect(C.row(fp()!).episodeOnly).toBe(false); });
  test('a clip with no fingerprint (an old record) is the episode', () => { expect(C.row(C.parseClip(body.clips[1])!).episodeOnly).toBe(true); });
  test('every way a fingerprint is unusable is the episode', () => {
    const short = btoa(String.fromCharCode(1, 8, 0, 60) + '\u0007'.repeat(60 * 8));
    for (const o of [{ seekable_by_bitrate: false }, { bitrate_kbps: 0 }, { version: 2 }, { end: 10, start: 10 }, { head: 'not base64!!' }, { tail: short }, { head: btoa('xx') }]) {
      expect(C.row(fp(o)!).episodeOnly).toBe(true);
    }
  });
});

describe('C3 and C4 a show\'s clips', () => {
  test('its own clips by feed, ordered, with quote, story and length', async () => {
    const r = await C.showClips('podcast:show/' + encodeURIComponent(FEED), 0);
    expect(r.rows.map((x) => x.clipID)).toEqual(['clip-000000000001', 'clip-000000000002', 'clip-000000000004']);
    expect(r.rows[0]).toEqual({ clipID: 'clip-000000000001', show: 'Synthetic Hour', episode: 'Episode One', length: '1 min', quote: 'A quote 1.', story: 'Story 1', episodeOnly: false, readStory: false });
    expect(r.rows[1].episodeOnly).toBe(true);
  });
  test('asked once, and again after a retry; the request is public and names the feed', async () => {
    const a = 'podcast:show/' + encodeURIComponent(FEED);
    await C.showClips(a, 0); await C.showClips(a, 0);
    expect(calls.length).toBe(1); expect(calls[0]).toContain('/api/platform/podcast-clips?'); expect(calls[0]).toContain('feed=' + encodeURIComponent(FEED));
    await C.showClips(a, 1);
    expect(calls.length).toBe(2);
  });
  test('a missing route, a failure, another page: no rows, silently', async () => {
    handler = () => new Response('', { status: 404 });
    expect((await C.showClips('podcast:show/' + encodeURIComponent(FEED), 0)).rows).toEqual([]);
    globalThis.fetch = (async () => { throw new Error('offline'); }) as typeof fetch;
    expect((await C.showClips('podcast:show/' + encodeURIComponent('https://x.example.com/'), 0)).rows).toEqual([]);
    expect((await C.showClips('radio:', 0)).rows).toEqual([]);
  });
  test('at most ten', async () => {
    const many = Array.from({ length: 14 }, (_, i) => ({ ...body.clips[0], clip_id: 'clip-' + (100 + i).toString(16).padStart(12, '0') }));
    handler = () => new Response(JSON.stringify({ clips: many }), { status: 200 });
    expect((await C.showClips('podcast:show/' + encodeURIComponent(FEED), 0)).rows.length).toBe(10);
  });
});

describe('C5 what a row does', () => {
  test('play and queue answer the clip for the native locator', async () => {
    const p = await C.clipAct('play', 'clip-000000000001');
    expect({ ...p.play, record: '' }).toEqual({ op: 'play', id: '', url: '', title: '', show: '', start: 0, clip: 'clip-000000000001', feed: FEED, record: '' }); expect(p.message).toBe('');
    const q = await C.clipAct('queue', 'clip-000000000001');
    expect(q.play.op).toBe('queue'); expect(q.message).toBe('Added to the queue.');
  });
  test('a clip the phone does not have says so and does nothing, for every op', async () => {
    for (const op of ['play', 'queue', 'open', 'story']) {
      const a = await C.clipAct(op, 'gone');
      expect(a.message).toBe(C.GONE); expect(a.play.clip).toBe(''); expect(a.open).toBe('');
    }
    expect(calls.length).toBe(1);                                                // the bulk set was asked for once
  });
  test('open episode names the episode page with the clip\'s audio and start', async () => {
    const a = await C.clipAct('open', 'clip-000000000001');
    const p = parseEpisode(a.open)!;
    expect(p.feed).toBe(FEED); expect(p.id).toBe('guid-1'); expect(p.hint).toEqual({ enclosure: 'https://cdn.example.com/one.mp3', start: 10, title: 'Episode One', show: 'Synthetic Hour' });
    expect(a.openTitle).toBe('Episode One');
    const none = { ...body.clips[0], clip_id: 'clip-0000000000f1', feed_url: '', episode_guid: '' };
    handler = () => new Response(JSON.stringify({ clips: [none] }), { status: 200 }); C.forget();
    expect((await C.clipAct('open', 'clip-0000000000f1')).open).toBe('');
    const noGuid = { ...body.clips[0], clip_id: 'clip-0000000000f2', episode_guid: '' };
    handler = () => new Response(JSON.stringify({ clips: [noGuid] }), { status: 200 }); C.forget();
    expect(parseEpisode((await C.clipAct('open', 'clip-0000000000f2')).open)!.id).toBe('https://cdn.example.com/one.mp3');
  });
});

// Failure list for the story page's "Hear it" (carries the Swift JoinHearItTests J3, DJClipsTests C9 and J6's bulk-set rules; the Swift HearIt.rows,
// ClipStore.shouldAsk and the native fetch are deleted):
//  H1 a story page lists the clips cut for its story (a version of the story has the story's clips), at most three, with the story's title; another page lists none.
//  H2 the whole set is asked for once a retry (one request, never one per story), again after a retry (a data source has no clock); a 404 or a failure is no rows, silently.
//  H3 Play and Queue hand the native side the clip's own record (its audio and its fingerprint), so the native side never asks the server for a clip.
describe('H1 hear it on a story page', () => {
  test('the story\'s own clips and nothing else', async () => {
    const r = await C.storyClips('pub:a', 0);
    expect(r.rows.map((x) => x.clipID)).toEqual(['clip-000000000001', 'clip-000000000002', 'clip-000000000004']);
    expect(r.rows[0].story).toBe('Story 1');
    expect((await C.storyClips('pub:a/v3', 0)).rows.length).toBe(3);
    expect((await C.storyClips('pub:b', 0)).rows.map((x) => x.clipID)).toEqual(['clip-000000000003']);
    for (const a of ['pub:zzz', 'texture:doc1', 'doc:abc', 'podcast:show/x', '']) expect((await C.storyClips(a, 0)).rows).toEqual([]);
  });
  test('at most three', async () => {
    const many = Array.from({ length: 6 }, (_, i) => ({ ...body.clips[0], clip_id: 'clip-' + (200 + i).toString(16).padStart(12, '0') }));
    handler = () => new Response(JSON.stringify({ clips: many }), { status: 200 });
    expect((await C.storyClips('pub:a', 0)).rows.length).toBe(3);
  });
});

describe('H2 one bulk request', () => {
  test('many stories, one request; the public route with a limit', async () => {
    await C.storyClips('pub:a', 0); await C.storyClips('pub:b', 0); await C.storyClips('pub:a/v2', 0);
    expect(calls.length).toBe(1); expect(calls[0]).toContain('/api/platform/podcast-clips?'); expect(calls[0]).toContain('limit=200'); expect(calls[0]).not.toContain('feed=');
    await C.storyClips('pub:a', 1);
    expect(calls.length).toBe(2);
  });
  test('a page that is not a story asks for nothing', async () => {
    await C.storyClips('texture:doc1', 0); await C.storyClips('radio:', 0);
    expect(calls.length).toBe(0);
  });
  test('a 404 and an offline phone are no rows, and a later success shows them', async () => {
    handler = () => new Response('', { status: 404 });
    expect((await C.storyClips('pub:a', 0)).rows).toEqual([]);
    globalThis.fetch = (async () => { throw new Error('offline'); }) as typeof fetch;
    expect((await C.storyClips('pub:a', 1)).rows).toEqual([]);
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); return new Response(JSON.stringify(body), { status: 200 }); }) as typeof fetch;
    expect((await C.storyClips('pub:a', 2)).rows.length).toBe(3);
  });
  test('the clips of a story fetched here are found by Play without a second request', async () => {
    await C.storyClips('pub:a', 0);
    expect((await C.clipAct('play', 'clip-000000000001')).play.clip).toBe('clip-000000000001');
    expect(calls.length).toBe(1);
  });
  test('forgetting the account\'s session drops the set', async () => {
    await C.storyClips('pub:a', 0);
    expect(C.remembered()).toBeGreaterThan(0);
    C.forget();
    expect(C.remembered()).toBe(0);
    await C.storyClips('pub:a', 0);
    expect(calls.length).toBe(2);
  });
});

describe('R the clip record handed to the deck', () => {
  test('rememberClip keeps a fresher row, and clipRecordFor only answers for a usable fingerprint', () => {
    const c = C.parseClip(body.clips[0])!;
    expect(C.clipRecordFor(c.clipID)).toBe('');
    C.rememberClip(c);
    expect(JSON.parse(C.clipRecordFor(c.clipID)).clip_id).toBe(c.clipID);
    const noFp = C.parseClip(body.clips[1])!;
    C.rememberClip(noFp);
    expect(C.clipRecordFor(noFp.clipID)).toBe('');
    C.rememberClip({ ...c, raw: { ...c.raw, quote: 'A fresher quote.' } });
    expect(JSON.parse(C.clipRecordFor(c.clipID)).quote).toBe('A fresher quote.');
    expect(calls.length).toBe(0);
  });
  test('ensureClipRecord answers from memory and on a miss fetches the set once, deduped', async () => {
    const c = C.parseClip(body.clips[0])!;
    C.rememberClip(c);
    expect(JSON.parse(await C.ensureClipRecord(c.clipID)).clip_id).toBe(c.clipID);
    expect(calls.length).toBe(0);
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); await gate; return new Response(JSON.stringify(body), { status: 200 }); }) as typeof fetch;
    const a = C.ensureClipRecord('clip-000000000004'), b = C.ensureClipRecord('clip-000000000004');
    await Promise.resolve();
    release();
    expect(JSON.parse(await a).clip_id).toBe('clip-000000000004');
    expect(JSON.parse(await b).clip_id).toBe('clip-000000000004');
    expect(calls.length).toBe(1);
    expect(calls[0]).toContain('/api/platform/podcast-clips?'); expect(calls[0]).toContain('limit=200');
  });
  test('a transient fetch failure does not poison missedIDs and a later retry succeeds', async () => {
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); throw new Error('offline'); }) as typeof fetch;
    expect(await C.ensureClipRecord('clip-000000000001')).toBe('');
    expect(calls.length).toBe(1);
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); return new Response(JSON.stringify(body), { status: 200 }); }) as typeof fetch;
    expect(JSON.parse(await C.ensureClipRecord('clip-000000000001')).clip_id).toBe('clip-000000000001');
    expect(calls.length).toBe(2, 'the retry fetches again after the transient failure');
  });
  test('a clip missing from the whole set is fetched at most once per account generation', async () => {
    expect(await C.ensureClipRecord('clip-ffffffffffff')).toBe('');
    expect(calls.length).toBe(1);
    expect(await C.ensureClipRecord('clip-ffffffffffff')).toBe('');
    expect(calls.length).toBe(1, 'the same missing id is not fetched again in this generation');
    expect(await C.ensureClipRecord('clip-eeeeeeeeeeee')).toBe('');
    expect(calls.length).toBe(2);
    expect(await C.ensureClipRecord('clip-eeeeeeeeeeee')).toBe('');
    expect(calls.length).toBe(2);
    const c = C.parseClip({ ...body.clips[0], clip_id: 'clip-ffffffffffff' })!;
    C.rememberClip(c);
    expect(JSON.parse(await C.ensureClipRecord('clip-ffffffffffff')).clip_id).toBe('clip-ffffffffffff');
    expect(calls.length).toBe(2, 'a remembered clip clears the miss without a request');
    C.forget();
    expect(await C.ensureClipRecord('clip-ffffffffffff')).toBe('');
    expect(calls.length).toBe(3, 'a new account generation asks again');
  });
  test('ensureClipRecord drops a set that lands after the account changed', async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); await gate; return new Response(JSON.stringify(body), { status: 200 }); }) as typeof fetch;
    const pending = C.ensureClipRecord('clip-000000000001');
    nextGeneration(); C.forget();
    release();
    expect(await pending).toBe('');
  });
});

// Build 23 failure list (docs/problems/podcast-clips-off-front-lookup-and-ios-ats-2026-12-20.md):
//  O1 a clip whose story rotated off the front page is absent from the unfiltered `?limit=200` set; the story's own route finds it.
//  O2 concurrent asks for one route are one request; a set landing after the account changed is dropped; a transient failure stays retryable.
//  O3 a confirmed route miss is cached per (clip, route): another route is still asked, and a later fetch that carries the clip wins.
//  O4 `forget()` wipes route misses and flights; `normalizeClipRoute` turns a cite ref into a bare story route.
describe('O off-front clips are found by their story route', () => {
  const ID = 'clip-0000000000a1';
  const ROUTE = '/pub/texture/three-oil-tankers-pub57c2605df';
  const offFront = (): Clip => C.parseClip({ ...body.clips[0], clip_id: ID })!;
  type Clip = NonNullable<ReturnType<typeof C.parseClip>>;
  const routed = (h?: (r: string) => Response | undefined): void => {
    handler = (u) => {
      const r = u.searchParams.get('route');
      if (r === null) return new Response(JSON.stringify(body), { status: 200 });              // the front page: never carries the off-front clip
      return h?.(r) ?? new Response(JSON.stringify({ clips: r === ROUTE ? [{ ...body.clips[0], clip_id: ID }] : [] }), { status: 200 });
    };
  };
  test('normalizeClipRoute strips pub:, the version and whitespace, and refuses what is not a story route', () => {
    expect(C.normalizeClipRoute('pub:/pub/texture/slug@v226')).toBe('/pub/texture/slug');
    expect(C.normalizeClipRoute('  pub:/pub/texture/slug/v12 ')).toBe('/pub/texture/slug');
    expect(C.normalizeClipRoute('/pub/texture/slug')).toBe('/pub/texture/slug');
    expect(C.normalizeClipRoute('pub:pub/texture/slug@v3')).toBe('/pub/texture/slug');
    for (const bad of ['', '   ', 'https://x.example/a', 'rs:abc', 'clip:clip-1', 'pub:', 'file:/x']) expect(C.normalizeClipRoute(bad)).toBe('');
  });
  test('O1 a route fetch finds a clip the whole set does not carry, without the whole-set request', async () => {
    routed();
    const rec = JSON.parse(await C.ensureClipRecord(ID, 'pub:' + ROUTE + '@v226'));
    expect(rec.clip_id).toBe(ID);
    expect(calls.length).toBe(1);
    expect(calls[0]).toContain('route=' + encodeURIComponent(ROUTE)); expect(calls[0]).toContain('limit=20');
    expect(C.clipRecordFor(ID)).not.toBe('');
  });
  test('without a route the unfiltered set is all there is (the clip stays missing)', async () => {
    routed();
    expect(await C.ensureClipRecord(ID)).toBe('');
    expect(calls.length).toBe(1); expect(calls[0]).toContain('limit=200'); expect(calls[0]).not.toContain('route=');
  });
  test('O2 concurrent asks for one route are one request', async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); await gate; return new Response(JSON.stringify({ clips: [{ ...body.clips[0], clip_id: ID }] }), { status: 200 }); }) as typeof fetch;
    const a = C.ensureClipRecord(ID, ROUTE), b = C.ensureClipRecord(ID, 'pub:' + ROUTE + '@v9');
    await Promise.resolve(); release();
    expect(JSON.parse(await a).clip_id).toBe(ID); expect(JSON.parse(await b).clip_id).toBe(ID);
    expect(calls.length).toBe(1);
  });
  test('O2 a route answer that lands after the account changed is dropped', async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); await gate; return new Response(JSON.stringify({ clips: [{ ...body.clips[0], clip_id: ID }] }), { status: 200 }); }) as typeof fetch;
    const pending = C.ensureClipRecord(ID, ROUTE);
    nextGeneration(); C.forget();
    release();
    expect(await pending).toBe('');
    expect(C.clipRecordFor(ID)).toBe('');
  });
  test('O2 a transient route failure proves nothing: the next ask goes to the route again', async () => {
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); throw new Error('offline'); }) as typeof fetch;
    expect(await C.ensureClipRecord(ID, ROUTE)).toBe('');
    const first = calls.length;
    routed();
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); return handler(new URL(String(input))); }) as typeof fetch;
    expect(JSON.parse(await C.ensureClipRecord(ID, ROUTE)).clip_id).toBe(ID);
    expect(calls.slice(first).some((u) => u.includes('route='))).toBe(true);
  });
  test('O3 a confirmed route miss is cached per (clip, route), and another route is still asked', async () => {
    routed();
    expect(await C.ensureClipRecord(ID, '/pub/texture/elsewhere')).toBe('');
    const n = calls.length;                                                                     // the route, then the whole set
    expect(n).toBe(2);
    expect(await C.ensureClipRecord(ID, '/pub/texture/elsewhere')).toBe('');
    expect(calls.length).toBe(n, 'neither the confirmed route miss nor the whole-set miss is asked again');
    expect(JSON.parse(await C.ensureClipRecord(ID, ROUTE)).clip_id).toBe(ID);
    expect(calls.length).toBe(n + 1, 'the true route is asked (the whole-set miss is not repeated)');
  });
  test('O3 a clip that a later fetch carries clears its route miss', async () => {
    routed();
    expect(await C.ensureClipRecord(ID, '/pub/texture/elsewhere')).toBe('');
    C.rememberClip(offFront());
    expect(JSON.parse(await C.ensureClipRecord(ID, '/pub/texture/elsewhere')).clip_id).toBe(ID);
    expect(calls.length).toBe(2);
  });
  test('O3 a route that answers without the clip falls back to the whole set, which may carry it', async () => {
    routed((r) => (r === ROUTE ? new Response(JSON.stringify({ clips: [] }), { status: 200 }) : undefined));
    handler = ((prev) => (u: URL) => (u.searchParams.get('route') === null ? new Response(JSON.stringify({ clips: [{ ...body.clips[0], clip_id: ID }] }), { status: 200 }) : prev(u)))(handler);
    expect(JSON.parse(await C.ensureClipRecord(ID, ROUTE)).clip_id).toBe(ID);
    expect(calls.length).toBe(2);
  });
  test('O4 forget wipes route misses and flights', async () => {
    routed();
    expect(await C.ensureClipRecord(ID, '/pub/texture/elsewhere')).toBe('');
    expect(calls.length).toBe(2);
    C.forget();
    expect(await C.ensureClipRecord(ID, '/pub/texture/elsewhere')).toBe('');
    expect(calls.length).toBe(4, 'a new generation asks the route and the set again');
  });
});

describe('H5 the writer\'s held set', () => {
  test('heldClips asks the whole set once and returns the server\'s best-first order', async () => {
    const r = await C.heldClips();
    expect(calls.length).toBe(1); expect(calls[0]).toContain('/api/platform/podcast-clips?'); expect(calls[0]).toContain('limit=200');
    expect(r.map((c) => c.clipID)).toEqual(['clip-000000000001', 'clip-000000000002', 'clip-000000000003', 'clip-000000000004']);
    await C.heldClips();
    expect(calls.length).toBe(1);
  });
});

describe('H4 refresh, replacement, order and the account', () => {
  test('a story reached again from another page asks again, and a failed first ask is retried then (no tick needed)', async () => {
    handler = () => new Response('', { status: 500 });
    expect((await C.storyClips('pub:a', 0)).rows).toEqual([]);
    expect((await C.storyClips('pub:a', 0)).rows).toEqual([]);          // the same page drawn again: no new request
    expect(calls.length).toBe(1);
    handler = () => new Response(JSON.stringify(body), { status: 200 });
    await C.storyClips('radio:', 0);                                      // another page on top
    expect((await C.storyClips('pub:a', 0)).rows.length).toBe(3);
    expect(calls.length).toBe(2);
    await C.storyClips('pub:b', 0);                                       // a swipe to the next story asks nothing more
    expect(calls.length).toBe(2);
  });
  test('a fetched clip replaces the held one with the same id; ids absent from the answer stay', async () => {
    await C.storyClips('pub:a', 0);
    const changed = body.clips.filter((c) => c.clip_id === 'clip-000000000001').map((c) => ({ ...c, audio_url: 'https://cdn.example.com/new.mp3', quote: 'A repaired quote.' }));
    handler = () => new Response(JSON.stringify({ clips: changed }), { status: 200 });
    const r = await C.storyClips('pub:a', 1);
    expect(r.rows.find((x) => x.clipID === 'clip-000000000001')!.quote).toBe('A repaired quote.');
    expect(r.rows.length).toBe(3);
    expect(JSON.parse((await C.clipAct('play', 'clip-000000000001')).play.record).audio_url).toBe('https://cdn.example.com/new.mp3');
  });
  test('a story keeps the server\'s order (best first), not the order of the ids', async () => {
    const mk = (id: string) => ({ ...body.clips[0], clip_id: id, story: { route: '/a', title: 'S' } });
    handler = () => new Response(JSON.stringify({ clips: [mk('clip-0000000000c3'), mk('clip-0000000000a1'), mk('clip-0000000000b2')] }), { status: 200 });
    expect((await C.storyClips('pub:a', 0)).rows.map((x) => x.clipID)).toEqual(['clip-0000000000c3', 'clip-0000000000a1', 'clip-0000000000b2']);
  });
  test('a clip set that lands after the account changed is dropped', async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); await gate; return new Response(JSON.stringify(body), { status: 200 }); }) as typeof fetch;
    const pending = C.storyClips('pub:a', 0);
    nextGeneration(); C.forget();
    release();
    expect((await pending).rows).toEqual([]);
    expect(C.remembered()).toBe(0);
  });
});

describe('H3 the native side is handed the clip, not asked to find it', () => {
  test('play and queue carry the record the server sent, fingerprint included', async () => {
    for (const op of ['play', 'queue']) {
      const a = await C.clipAct(op, 'clip-000000000001');
      const rec = JSON.parse(a.play.record) as Record<string, unknown>;
      expect(rec.clip_id).toBe('clip-000000000001'); expect(rec.audio_url).toBe('https://cdn.example.com/one.mp3');
      expect(rec.fingerprint).toEqual(body.clips[0].fingerprint);
    }
  });
  test('a clip with no fingerprint is handed over without one (the native side plays its episode)', async () => {
    const rec = JSON.parse((await C.clipAct('play', 'clip-000000000002')).play.record) as Record<string, unknown>;
    expect(rec.fingerprint).toBeUndefined();
  });
  test('open episode hands nothing to the native side', async () => {
    expect((await C.clipAct('open', 'clip-000000000001')).play.record).toBe('');
  });
});

describe('A-6 a show fetch does not reorder a story\'s clips', () => {
  test('the server\'s best-first order of the whole set stays when a show page fetches a part of it', async () => {
    const before = (await C.storyClips('pub:a', 0)).rows.map((x) => x.clipID);
    expect(before).toEqual(['clip-000000000001', 'clip-000000000002', 'clip-000000000004']);
    const part = [body.clips[3], body.clips[0]];                                         // the show's own fetch answers two of the three, the worst first
    handler = (u) => new Response(JSON.stringify(u.searchParams.has('feed') ? { clips: part } : body), { status: 200 });
    await C.showClips('podcast:show/' + encodeURIComponent(FEED), 0);
    expect((await C.storyClips('pub:a', 0)).rows.map((x) => x.clipID)).toEqual(before);
  });
});

// Latest Clips failure list:
// L1 A page outside Shows or a non-Latest tab fetches clips, or either home address fails to load them.
// L2 The shelf loses server rank, exceeds twelve rows, duplicates a story request or ignores a refresh.
// L3 A late response repopulates the cache after sign-out, or the new account keeps the old request.
// L4 A story tap opens an invalid address, loses the title or breaks playback, queue or episode navigation.
// L5 The string Shows tab misses numeric tab zero, the shelf leaks into YouTube, or an empty banner contradicts it.
// L6 An untitled clip has a leading separator, actions overflow, or Read story appears on the story itself.
describe('Latest Clips', () => {
  test('L1 only the Latest tab of either Shows home requests the public set', async () => {
    for (const address of ['', 'radio:', 'pub:/pub/texture/news', 'podcast:show/' + encodeURIComponent(FEED)]) {
      expect(await C.latestClips(address, 0, 1)).toEqual({ rows: [] });
    }
    for (const address of ['shows:', 'podcasts:']) {
      for (const tab of [-1, 1, 2, 3, 4]) expect(await C.latestClips(address, tab, 1)).toEqual({ rows: [] });
    }
    expect(calls).toHaveLength(0);
    for (const address of ['shows:', 'podcasts:']) {
      C.forget();
      expect((await C.latestClips(address, 0, 1)).rows).toHaveLength(body.clips.length);
      expect((await C.latestClips(address, 1, 1)).rows).toEqual([]);
    }
    expect(calls.map((url) => new URL(url).pathname + new URL(url).search)).toEqual(Array(2).fill('/api/platform/podcast-clips?limit=200'));
  });

  test('L2 a story and Latest share one request, then a new tick reorders the same ids by rank', async () => {
    const clips = Array.from({ length: 15 }, (_, i) => ({ ...body.clips[0], clip_id: 'clip-' + (100 + i) }));
    handler = () => Response.json({ clips });
    const [latest, story] = await Promise.all([C.latestClips('shows:', 0, 0), C.storyClips('pub:a', 0)]);
    expect(C.LATEST_MAX).toBe(12);
    expect(latest.rows.map((r) => r.clipID)).toEqual(clips.slice(0, 12).map((c) => c.clip_id));
    expect(story.rows).toEqual(latest.rows.slice(0, C.STORY_MAX));
    expect(await C.latestClips('podcasts:', 0, 0)).toEqual(latest);
    expect(calls).toHaveLength(1);
    clips.reverse();
    expect((await C.latestClips('shows:', 0, 1)).rows.map((r) => r.clipID)).toEqual(clips.slice(0, 12).map((c) => c.clip_id));
    expect(calls).toHaveLength(2);
  });

  test('L3 sign-out discards an in-flight response and the next account fetches afresh', async () => {
    const pending = C.latestClips('shows:', 0, 0);
    nextGeneration(); C.forget();
    expect((await pending).rows).toEqual([]);
    expect(C.remembered()).toBe(0);
    expect((await C.latestClips('shows:', 0, 0)).rows).toHaveLength(body.clips.length);
    expect(calls).toHaveLength(2);
  });

  test('L4 Read story normalizes a published route and leaves the other row actions intact', async () => {
    const linked = { ...body.clips[0], story: { route: '/pub/texture/news/v4', title: 'The news' } };
    handler = () => Response.json({ clips: [linked] });
    const { clipID } = (await C.latestClips('shows:', 0, 0)).rows[0];
    expect(await C.clipAct('story', clipID)).toMatchObject({ open: 'pub:/pub/texture/news', openTitle: 'The news', play: { op: '' } });
    for (const op of ['play', 'queue']) expect((await C.clipAct(op, clipID)).play).toMatchObject({ op, clip: clipID });
    expect(parseEpisode((await C.clipAct('open', clipID)).open)?.id).toBe('guid-1');
    C.rememberClip(C.parseClip({ ...linked, story: { route: 'pub:/pub/texture/news@v4' } })!);
    expect((await C.clipAct('story', clipID)).openTitle).toBe('Story');
    for (const route of ['', 'https://example.org', 'radio:', '/other']) {
      C.rememberClip(C.parseClip({ ...linked, story: { route, title: 'Bad route' } })!);
      expect(await C.clipAct('story', clipID)).toMatchObject({ open: '', openTitle: '', message: '', play: { op: '' } });
    }
    expect(calls).toHaveLength(1);
  });
  // docs/problems/shows-latest-clips-stale-rows-2026-12-26.md, F1 to F8.
  const mk = (n: number) => ({ ...body.clips[0], clip_id: 'clip-' + n });
  const span = (from: number, count: number) => Array.from({ length: count }, (_, i) => mk(from + i));
  const ids = (clips: { clip_id?: unknown }[]) => clips.map((c) => c.clip_id);
  const shelfIDs = async (tick: number) => (await C.latestClips('shows:', 0, tick)).rows.map((r) => r.clipID);
  const answer = (clips: unknown[]) => { handler = () => Response.json({ clips }); };

  test('F1 F2 membership and order follow the newest answer across the twelve-row cap; dropped clips stay cached', async () => {
    answer(span(100, 15));
    expect(await shelfIDs(0)).toEqual(ids(span(100, 12)));
    const rotated = [...span(200, 8), mk(113), mk(101), ...span(300, 5)];
    answer(rotated);
    expect(await shelfIDs(1)).toEqual(ids(rotated.slice(0, 12)));
    answer([mk(101), mk(100)]);
    expect(await shelfIDs(2)).toEqual(ids([mk(101), mk(100)]));
    expect(C.clipRecordFor('clip-200')).not.toBe('');
    expect((await C.clipAct('play', 'clip-200')).play.clip).toBe('clip-200');
  });

  test('F3 show, route and remembered clips are cached but never join or reorder the shelf', async () => {
    handler = (u) => Response.json({ clips: u.searchParams.has('feed') ? [mk(900), mk(101)] : u.searchParams.has('route') ? [mk(901)] : [mk(100), mk(101)] });
    await C.showClips('podcast:show/' + encodeURIComponent(FEED), 0);
    await C.ensureClipRecord('clip-901', '/pub/texture/elsewhere');
    C.rememberClip(C.parseClip(mk(902))!);
    expect(await shelfIDs(0)).toEqual(['clip-100', 'clip-101']);
    expect(C.remembered()).toBe(5);
  });

  test('F4 a successful empty answer empties the shelf', async () => {
    expect((await shelfIDs(0)).length).toBeGreaterThan(0);
    answer([]);
    expect(await shelfIDs(1)).toEqual([]);
    expect(C.remembered()).toBeGreaterThan(0);
  });

  test('F5 a failed or malformed answer keeps the last successful shelf', async () => {
    answer([mk(100), mk(101)]);
    await shelfIDs(0);
    handler = () => new Response('', { status: 500 });
    expect(await shelfIDs(1)).toEqual(['clip-100', 'clip-101']);
    handler = () => Response.json({ error: 'no clips field' });
    expect(await shelfIDs(2)).toEqual(['clip-100', 'clip-101']);
    globalThis.fetch = (async () => { throw new Error('offline'); }) as typeof fetch;
    expect(await shelfIDs(3)).toEqual(['clip-100', 'clip-101']);
  });

  test('F6 forget drops the membership even when the next ask fails', async () => {
    await shelfIDs(0);
    C.forget();
    handler = () => new Response('', { status: 500 });
    expect(await shelfIDs(0)).toEqual([]);
  });

  test('F6 a late answer from before forget does not restore the membership or cache', async () => {
    answer([mk(100)]);
    expect(await shelfIDs(0)).toEqual(['clip-100']);
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    globalThis.fetch = (async () => { await gate; return Response.json({ clips: [mk(200)] }); }) as typeof fetch;
    const pending = shelfIDs(1);
    await Promise.resolve();
    C.forget();
    release();
    expect(await pending).toEqual([]);
    expect(C.remembered()).toBe(0);
    globalThis.fetch = (async (input: RequestInfo | URL) => handler(new URL(String(input)))) as typeof fetch;
    handler = () => new Response('', { status: 500 });
    expect(await shelfIDs(2)).toEqual([]);
  });

  test('F7 an older whole request that lands late does not replace the newer answer, order or cache rows', async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    let n = 0;
    const oldRow = { ...mk(100), quote: 'Old quote.' }, freshRow = { ...mk(100), quote: 'Fresh quote.' };
    globalThis.fetch = (async () => {
      if (++n === 1) { await gate; return Response.json({ clips: [oldRow, mk(150)] }); }
      return Response.json({ clips: [freshRow, mk(200)] });
    }) as typeof fetch;
    const older = C.ensureClipRecord('clip-100');
    expect(await shelfIDs(0)).toEqual(['clip-100', 'clip-200']);
    release();
    expect(JSON.parse(await older).quote).toBe('Fresh quote.');
    expect(C.remembered()).toBe(2);
    expect(JSON.parse((await C.clipAct('play', 'clip-100')).play.record).quote).toBe('Fresh quote.');
    expect(await shelfIDs(0)).toEqual(['clip-100', 'clip-200']);
  });

  test('F8 Read story is offered only with a public story route and a title', () => {
    const can = (story: unknown) => C.row(C.parseClip({ ...body.clips[0], story })!).readStory;
    expect(can({ route: '/pub/texture/news/v4', title: 'The news' })).toBe(true);
    expect(can({ route: 'pub:/pub/texture/news@v4', title: 'The news' })).toBe(true);
    for (const title of ['', '   ', undefined]) expect(can({ route: '/pub/texture/news', title })).toBe(false);
    for (const route of ['', 'https://example.org', 'radio:', '/other', '/pub/', undefined]) expect(can({ route, title: 'The news' })).toBe(false);
  });

  test('F9 returning to Shows Latest on the same tick reloads after a failed first ask', async () => {
    handler = () => new Response('', { status: 500 });
    expect(await shelfIDs(0)).toEqual([]);
    expect(await shelfIDs(0)).toEqual([]);                              // the same page drawn again: no retry loop
    expect(calls).toHaveLength(1);
    await C.latestClips('radio:', 0, 0);                               // another page on top
    answer([mk(100), mk(101)]);
    expect(await shelfIDs(0)).toEqual(['clip-100', 'clip-101']);
    expect(calls).toHaveLength(2);
  });

  test('F10 an Exact let-go refusal is not an answer: the next ask on the same tick fetches again', async () => {
    answer([mk(100)]);
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      if (calls.length === 1) throw new Error('the answer was let go before this fetch');
      return handler(new URL(String(input)));
    }) as typeof fetch;
    expect(await shelfIDs(0)).toEqual([]);
    expect(await shelfIDs(0)).toEqual(['clip-100']);
    expect(calls).toHaveLength(2);
  });

  test('F11 a shared ask whose starter answer was let go is retried in the waiting answer', async () => {
    let rejectFirst!: (e: Error) => void;
    let n = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      if (++n === 1) return new Promise<Response>((_, reject) => { rejectFirst = reject; });
      return Response.json({ clips: [mk(100)] });
    }) as typeof fetch;
    const starter = C.latestClips('shows:', 0, 0);
    const follower = C.latestClips('shows:', 0, 0);
    rejectFirst(new Error('the answer was let go before this reply; the request may already have been sent'));
    expect((await starter).rows).toEqual([]);
    expect((await follower).rows.map((r) => r.clipID)).toEqual(['clip-100']);
    expect(calls).toHaveLength(2);
  });

  test('F12 whitespace-only story titles normalize to empty and surrounding whitespace is trimmed', async () => {
    const clip = (title: unknown) => C.parseClip({ ...body.clips[0], story: { route: '/pub/texture/news', title } })!;
    const blank = clip('   \t ');
    expect(blank.storyTitle).toBe('');
    expect(C.row(blank)).toMatchObject({ story: '', readStory: false });
    const padded = clip('  The news  ');
    expect(C.row(padded)).toMatchObject({ story: 'The news', readStory: true });
    C.rememberClip(blank);
    expect(await C.clipAct('story', blank.clipID)).toMatchObject({ open: 'pub:/pub/texture/news', openTitle: 'Story' });
  });

  test('F13 three callers share one deferred replacement after a let-go refusal', async () => {
    let rejectFirst!: (e: Error) => void;
    let releaseSecond!: () => void;
    const secondGate = new Promise<void>((r) => { releaseSecond = r; });
    let n = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      if (++n === 1) return new Promise<Response>((_, reject) => { rejectFirst = reject; });
      await secondGate;
      return Response.json({ clips: [mk(100), mk(101)] });
    }) as typeof fetch;
    const starter = shelfIDs(0);
    const waiter1 = shelfIDs(0);
    const waiter2 = shelfIDs(0);
    rejectFirst(new Error('the answer was let go before this fetch'));
    expect(await starter).toEqual([]);
    await Promise.resolve(); await Promise.resolve();
    expect(calls).toHaveLength(2);
    let settled = 0;
    waiter1.then(() => { settled += 1; }, () => { settled += 1; });
    waiter2.then(() => { settled += 1; }, () => { settled += 1; });
    await Promise.resolve(); await Promise.resolve();
    expect(settled).toBe(0);
    releaseSecond();
    expect(await waiter1).toEqual(['clip-100', 'clip-101']);
    expect(await waiter2).toEqual(['clip-100', 'clip-101']);
    expect(calls).toHaveLength(2);
  });

  test('F14 three callers share one deferred replacement after a failure cleared asked on a retry tick', async () => {
    let rejectFirst!: (e: Error) => void;
    let releaseSecond!: () => void;
    const secondGate = new Promise<void>((r) => { releaseSecond = r; });
    let n = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      if (++n === 1) return new Promise<Response>((_, reject) => { rejectFirst = reject; });
      await secondGate;
      return Response.json({ clips: [mk(100), mk(101)] });
    }) as typeof fetch;
    const starter = shelfIDs(0);
    const waiter1 = shelfIDs(1);
    const waiter2 = shelfIDs(1);
    rejectFirst(new Error('offline'));
    expect(await starter).toEqual([]);
    await Promise.resolve(); await Promise.resolve();
    expect(calls).toHaveLength(2);
    let settled = 0;
    waiter1.then(() => { settled += 1; }, () => { settled += 1; });
    waiter2.then(() => { settled += 1; }, () => { settled += 1; });
    await Promise.resolve(); await Promise.resolve();
    expect(settled).toBe(0);
    releaseSecond();
    expect(await waiter1).toEqual(['clip-100', 'clip-101']);
    expect(await waiter2).toEqual(['clip-100', 'clip-101']);
    expect(calls).toHaveLength(2);
  });

  test('F15 a refused replacement is terminal for shared waiters and the next ask fetches again', async () => {
    let rejectFirst!: (e: Error) => void;
    let rejectSecond!: (e: Error) => void;
    let n = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      const k = ++n;
      if (k === 1) return new Promise<Response>((_, reject) => { rejectFirst = reject; });
      if (k === 2) return new Promise<Response>((_, reject) => { rejectSecond = reject; });
      return Response.json({ clips: [mk(100)] });
    }) as typeof fetch;
    const starter = shelfIDs(0);
    const waiter1 = shelfIDs(0);
    const waiter2 = shelfIDs(0);
    rejectFirst(new Error('the answer was let go before this fetch'));
    expect(await starter).toEqual([]);
    await Promise.resolve(); await Promise.resolve();
    expect(calls).toHaveLength(2);
    rejectSecond(new Error('the answer was let go before this reply; the request may already have been sent'));
    expect(await waiter1).toEqual([]);
    expect(await waiter2).toEqual([]);
    expect(calls).toHaveLength(2);
    expect(await shelfIDs(0)).toEqual(['clip-100']);
    expect(calls).toHaveLength(3);
  });

  test('F16 a failed replacement is terminal, a same-page redraw asks nothing, and a retry tick asks again', async () => {
    let rejectFirst!: (e: Error) => void;
    let n = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      const k = ++n;
      if (k === 1) return new Promise<Response>((_, reject) => { rejectFirst = reject; });
      if (k === 2) return new Response('', { status: 500 });
      return Response.json({ clips: [mk(100)] });
    }) as typeof fetch;
    const starter = shelfIDs(0);
    const waiter1 = shelfIDs(1);
    const waiter2 = shelfIDs(1);
    rejectFirst(new Error('offline'));
    expect(await starter).toEqual([]);
    expect(await waiter1).toEqual([]);
    expect(await waiter2).toEqual([]);
    expect(calls).toHaveLength(2);
    expect(await shelfIDs(1)).toEqual([]);
    expect(calls).toHaveLength(2);
    expect(await shelfIDs(2)).toEqual(['clip-100']);
    expect(calls).toHaveLength(3);
  });

  test('F17 forget drops an in-flight answer and its waiters without a replacement, stale merge or asked flag', async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => { release = r; });
    let n = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      if (++n === 1) { await gate; return Response.json({ clips: [mk(100)] }); }
      return Response.json({ clips: [mk(200)] });
    }) as typeof fetch;
    const starter = shelfIDs(0);
    const waiter1 = shelfIDs(0);
    const waiter2 = shelfIDs(0);
    C.forget();
    release();
    expect(await starter).toEqual([]);
    expect(await waiter1).toEqual([]);
    expect(await waiter2).toEqual([]);
    expect(C.remembered()).toBe(0);
    expect(calls).toHaveLength(1);
    expect((await C.heldClips()).map((c) => c.clipID)).toEqual(['clip-200']);
    expect(C.remembered()).toBe(1);
    expect(C.clipRecordFor('clip-100')).toBe('');
    expect(calls).toHaveLength(2);
  });

  test('F18 an account change drops the old flight, never joins it, and fetches fresh without a stale merge', async () => {
    let releaseOld!: () => void;
    let releaseNew!: () => void;
    const oldGate = new Promise<void>((r) => { releaseOld = r; });
    const newGate = new Promise<void>((r) => { releaseNew = r; });
    let n = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      if (++n === 1) { await oldGate; return Response.json({ clips: [mk(100)] }); }
      await newGate;
      return Response.json({ clips: [mk(200)] });
    }) as typeof fetch;
    const oldStarter = shelfIDs(0);
    const oldWaiter1 = shelfIDs(0);
    const oldWaiter2 = shelfIDs(0);
    nextGeneration(); C.forget();
    const fresh = shelfIDs(0);
    await Promise.resolve(); await Promise.resolve();
    expect(calls).toHaveLength(2);
    expect(C.remembered()).toBe(0);
    releaseOld();
    expect(await oldStarter).toEqual([]);
    expect(await oldWaiter1).toEqual([]);
    expect(await oldWaiter2).toEqual([]);
    expect(C.remembered()).toBe(0);
    expect(calls).toHaveLength(2);
    let settled = false;
    fresh.then(() => { settled = true; });
    await Promise.resolve(); await Promise.resolve();
    expect(settled).toBe(false);
    releaseNew();
    expect(await fresh).toEqual(['clip-200']);
    expect(C.remembered()).toBe(1);
    expect(C.clipRecordFor('clip-100')).toBe('');
    expect(calls).toHaveLength(2);
  });
});

describe('Latest Clips contracts', () => {
  const source = (file: string) => readFileSync(new URL(file, import.meta.url), 'utf8');
  const elements = allElements();
  function parents(file: string, match: string) {
    const els = elements.find((es) => es[0]?.file === file)!;
    const hits = els.filter((e) => e.text.includes(match));
    expect(hits, match).toHaveLength(1);
    return ancestors(els, els.indexOf(hits[0])).map((a) => a.text);
  }

  test('L5 Latest provides a dedicated All/Podcasts shelf and suppresses the empty prompt while clips exist', () => {
    expect(source('members-joins.contract')).toContain('resource latestPodClips = latestClips(pg.top, showsTab, podTick) as shape ClipRows else empty()');
    expect(source('app.contract')).toMatch(/^    latestPodClips$/m);
    expect(source('app.ts')).toContain("latestClips: ([address, tab, tick]) => latestClips(address, tab === 'latest' ? 0 : -1, tick)");
    const shelf = parents('podcasts.contract', 'ClipRow(r=r, byStory=true, pad=16)');
    expect(shelf).toContain('component ShowsLatestTab');
    expect(shelf).toContain('if showsLatestFilter == "all" or showsLatestFilter == "podcasts"');
    expect(shelf).toContain('if latestPodClips.rows.length > 0');
    expect(shelf).toContain('PlainList(testId="shows-latest-clips")');
    expect(shelf).toContain('for r in latestPodClips.rows key=r.clipID');
    const section = 'column gap=8 width="100%" testId="shows-latest-clips-section"';
    expect(shelf).toContain(section);
    expect(parents('podcasts.contract', 'SectionHeader(label="Latest Clips")')).toContain(section);
    expect(parents('podcasts.contract', 'testId="shows-latest-clips-note"')).toContain('if clipNote != ""');
    expect(parents('podcasts.contract', 'testId="shows-latest-empty"')).toContain('if podLatest.status == "empty" and latestPodClips.rows.length == 0');
  });

  test('L6 Read story is conditional, actions wrap, and untitled rows fall back to episode metadata', () => {
    const actions = parents('clips.contract', 'button press=clipDo("story", r.clipID) testId=`clip-story-${r.clipID}`');
    expect(actions).toContain('if byStory and r.readStory');
    expect(actions).toContain('row gap=16 flex-wrap="wrap" align-items="center"');
    expect(source('clips.contract')).toContain('byStory and r.story != "" ? `${r.story} · ${r.show} · ${r.length}` : `${r.show} · ${r.episode} · ${r.length}`');
  });
});

// Combined episode-clips and PD1 integration failure list (clips.ts combines webURL audio/feed validation, refusedHere, HOME/LEGACY_HOME, trimmed titles, shared replacement, identity and story gates):
//  U1 parseClip applies shared webURL to both audio and feed and trims the story title: malformed audio drops the row, malformed feed clears feedURL but keeps playback, and a whitespace-only title hides Read story.
//  U2 Shows → Latest on HOME and LEGACY_HOME shares one let-go refusal's single replacement, then serves only validated rows and keeps Open episode and Read story on the same rules.
//  U3 a show lists only clips whose trimmed webURL feed matches its feed key.
describe('U combined episode clips and PD1 rules', () => {
  const rowA = () => ({ ...body.clips[0], clip_id: 'clip-0000000000u1', story: { route: '/pub/texture/news/v4', title: '  The news  ' }, feed_url: '  ' + FEED + ' ', audio_url: '  https://cdn.example.com/one.mp3  ', episode_guid: 'guid-u1' });
  const rowB = () => ({ ...body.clips[0], clip_id: 'clip-0000000000u2', story: { route: '/pub/texture/news', title: '   ' }, feed_url: 'https://?x', audio_url: 'https://cdn.example.com/two.mp3', episode_guid: 'guid-u2' });
  const rowBad = () => ({ ...body.clips[0], clip_id: 'clip-0000000000u3', audio_url: 'https://?x' });

  test('U1 trimmed title, validated feed and audio, Read story and Open episode gates', () => {
    const a = C.parseClip(rowA())!;
    expect(a.storyTitle).toBe('The news'); expect(a.feedURL).toBe(FEED); expect(a.audioURL).toBe('https://cdn.example.com/one.mp3');
    expect(C.row(a)).toMatchObject({ story: 'The news', readStory: true });
    const b = C.parseClip(rowB())!;
    expect(b.storyTitle).toBe(''); expect(b.feedURL).toBe(''); expect(b.audioURL).toBe('https://cdn.example.com/two.mp3');
    expect(C.row(b)).toMatchObject({ story: '', readStory: false });
    expect(C.parseClip(rowBad())).toBeNull();
  });

  test('U2 Latest on both home addresses shares one let-go replacement and keeps identity and story gates', async () => {
    let rejectFirst!: (e: Error) => void;
    let releaseSecond!: () => void;
    const gate = new Promise<void>((r) => { releaseSecond = r; });
    let n = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      if (++n === 1) return new Promise<Response>((_, reject) => { rejectFirst = reject; });
      await gate;
      return Response.json({ clips: [rowA(), rowB(), rowBad()] });
    }) as typeof fetch;
    const starter = C.latestClips('shows:', 0, 0);
    const waiterHome = C.latestClips('shows:', 0, 0);
    const waiterLegacy = C.latestClips('podcasts:', 0, 0);
    rejectFirst(new Error('the answer was let go before this fetch'));
    expect((await starter).rows).toEqual([]);
    await Promise.resolve(); await Promise.resolve();
    expect(calls).toHaveLength(2);
    releaseSecond();
    const [home, legacy] = await Promise.all([waiterHome, waiterLegacy]);
    expect(home.rows.map((r) => ({ clipID: r.clipID, story: r.story, readStory: r.readStory }))).toEqual([
      { clipID: 'clip-0000000000u1', story: 'The news', readStory: true },
      { clipID: 'clip-0000000000u2', story: '', readStory: false },
    ]);
    expect(legacy.rows).toEqual(home.rows);
    expect(calls).toHaveLength(2);
    const opened = await C.clipAct('open', 'clip-0000000000u1');
    const p = parseEpisode(opened.open)!;
    expect(p.feed).toBe(FEED); expect(p.id).toBe('guid-u1');
    expect((await C.clipAct('open', 'clip-0000000000u2')).open).toBe('');
    expect(await C.clipAct('story', 'clip-0000000000u2')).toMatchObject({ open: 'pub:/pub/texture/news', openTitle: 'Story' });
    expect(calls).toHaveLength(2);
  });

  test('U3 a show lists only clips whose validated feed matches', async () => {
    const good = { ...rowA(), clip_id: 'clip-0000000000u4' };
    const bad = { ...rowA(), clip_id: 'clip-0000000000u5', feed_url: 'https://?x' };
    handler = (u) => Response.json({ clips: u.searchParams.has('feed') ? [good, bad] : [good, bad] });
    const r = await C.showClips('podcast:show/' + encodeURIComponent(FEED), 0);
    expect(r.rows.map((x) => x.clipID)).toEqual(['clip-0000000000u4']);
  });
});
