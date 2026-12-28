// Listening only (radio-writer.ts `mode`): with no account, or no consent to outside AI, the radio plays the paper's own stories and sends nothing to a model.
// The failure list, written first:
//  L1 mode 'listening': the first ask places the paper's front stories (public routes, `pub:`), placed by the phone, in the paper's weight order, at most LISTEN_BATCH; no desk request, no story text fetch, no notice.
//  L2 the next ask skips what was told and goes on to the stories after it; when all stories are exhausted it does NOT wrap around or repeat, sets dry=true, keeps notice='', and does not call offlineFill.
//  L3 mode 'desk' is the old behaviour: the desk is posted to; and a mode that throws is 'desk' (never a silent downgrade of a signed-in listener to the paper's order by a failed read).
//  L4 an empty front places nothing and says nothing.
//  L5 cause 'open' in listening mode still skips already-told and persistently seen canonical routes (`/pub/a` == `pub:/pub/a/v2`).
//  L6 listening mode is NOT capped at MAX_ITEMS=40: story #45 plays after #0..#44 without repeating #0.
//  L7 moreFront paginates deeper when unseen stories drop below LISTEN_BATCH.
//  L8 rankListening orders unseen listening stories before placing the batch.
import { beforeEach, describe, expect, test } from 'bun:test';
import { Writer, LISTEN_BATCH, type WriterDeps } from './radio-writer.ts';
import { RadioRuntime } from './radio-runtime.ts';
import { paperStory } from './runsheet-entries.ts';
import type { DeckPort, DeckState } from './deck.ts';
import type { Story } from './paper-model.ts';

const NOW = new Date('2023-11-14T22:00:00Z');
const row = (route: string, importance: number, extra: Record<string, unknown> = {}) => ({
  route, title: `Title ${route}`, dek: `Dek of ${route}.`, importance, sources: 3, version_count: 2,
  updated_at: new Date(NOW.getTime() - (20 - importance) * 60000).toISOString(),
  ...extra,
});
const EMPTY: DeckState = { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] };
const deck: DeckPort = { state: async () => EMPTY, play: async () => EMPTY, enqueue: async () => EMPTY, act: async () => EMPTY, ack: async () => EMPTY, wipe: async () => EMPTY };
let rt: RadioRuntime, w: Writer, posts: number, textCalls: number, offlineCalls: number, fr: unknown, mode: () => Promise<'desk' | 'listening'>;
let seenRoutes: Set<string>;
let moreFrontFn: ((minUnseen: number) => Promise<Story[]>) | undefined;
let rankFn: ((stories: Story[], now: number) => Story[]) | undefined;
const settle = async () => { await w.settle(); await new Promise((r) => setTimeout(r, 0)); await w.settle(); };
const stories = () => rt.store.sheet.entries.filter((e) => e.kind === 'page').map((e) => e.source?.ref);
beforeEach(() => {
  rt = new RadioRuntime({ deck, now: () => NOW });
  posts = 0; textCalls = 0; offlineCalls = 0; mode = async () => 'listening';
  seenRoutes = new Set(); moreFrontFn = undefined; rankFn = undefined;
  fr = { stories: Array.from({ length: 2 * LISTEN_BATCH }, (_, i) => row(`/pub/s${i}`, 20 - i)) };
  const d: WriterDeps = {
    rt, front: async () => fr, texts: async () => { textCalls += 1; return {}; }, takes: async () => ({ takes: [], kept: { ids: [], handle: '', muted: [] } }), edition: async () => '',
    post: async () => { posts += 1; return 'event: done\ndata: {}\n\n'; }, now: () => NOW, tz: () => 'UTC', requestId: () => 'r', generation: () => 1, mode: () => mode(),
    seenRoutes: () => seenRoutes,
    moreFront: (min) => (moreFrontFn ? moreFrontFn(min) : Promise.resolve([])),
    rankListening: (list, now) => (rankFn ? rankFn(list, now) : list),
    offlineFill: () => { offlineCalls += 1; return []; },
  };
  w = new Writer(d);
});

describe('listening only', () => {
  test('L1 the paper\'s own stories in the paper\'s order, nothing sent to a model, nothing said', async () => {
    w.open(); await settle();
    expect(stories()).toEqual(Array.from({length: LISTEN_BATCH}, (_,i) => 'pub:/pub/s' + i));
    expect(rt.store.sheet.entries.every((e) => e.placed_by === 'phone')).toBe(true);
    expect(posts).toBe(0); expect(textCalls).toBe(0); expect(w.notice).toBe('');
  });
  test('L2 the next ask goes on after what was told; exhausted list does NOT wrap around, sets dry=true, keeps notice empty, and skips offlineFill', async () => {
    w.open(); await settle();
    const first = stories(); for (const e of rt.store.sheet.entries) e.state = 'heard'; w.listenerActed();
    w.checkAhead(); await settle();
    const refs = stories(); expect(first.length).toBe(LISTEN_BATCH); expect(refs.slice(LISTEN_BATCH, LISTEN_BATCH * 2)).toEqual(Array.from({ length: LISTEN_BATCH }, (_, i) => `pub:/pub/s${LISTEN_BATCH + i}`));
    fr = { stories: [row('/pub/only', 5)] };
    const markHeard = () => { for (const e of rt.store.sheet.entries) e.state = 'heard'; };
    markHeard(); w.listenerActed(); w.checkAhead(); await settle();
    expect(stories().filter((r) => r === 'pub:/pub/only').length).toBe(1);
    markHeard(); w.listenerActed(); w.checkAhead(); await settle();
    expect(stories().filter((r) => r === 'pub:/pub/only').length).toBe(1);          // never repeated
    expect(w.dry).toBe(true);
    expect(w.notice).toBe('');
    expect(offlineCalls).toBe(0);
  });
  test('L3 the desk is posted to when the mode says desk, and when it cannot say', async () => {
    mode = async () => 'desk'; w.open(); await settle(); expect(posts).toBe(1);
    posts = 0; mode = async () => { throw new Error('keystate failed'); }; w.listenerActed(); w.checkAhead(); await settle(); expect(posts).toBe(1);
  });
  test('L4 an empty front places nothing and says nothing', async () => {
    fr = { stories: [] }; w.open(); await settle();
    expect(rt.store.sheet.entries.length).toBe(0); expect(w.notice).toBe(''); expect(offlineCalls).toBe(0);
  });
  test('L5 open still skips already-told and persistently seen canonical routes', async () => {
    rt.store.place(paperStory('/pub/s0/v2', 'S0', 'phone'), 'end');
    seenRoutes.add('pub/s1');
    fr = { stories: [row('/pub/s0', 20), row('/pub/s1', 19), row('/pub/s2', 18), row('/pub/s3', 17)] };
    w.open(); await settle();
    const ahead = rt.store.ahead().map((e) => e.source?.ref);
    expect(ahead).toEqual(['pub:/pub/s0/v2', 'pub:/pub/s2', 'pub:/pub/s3']);
  });
  test('L6 listening mode is not capped at MAX_ITEMS=40', async () => {
    const many = Array.from({ length: 48 }, (_, i) => row(`/pub/m${i}`, 100 - i));
    for (let i = 0; i < 40; i++) seenRoutes.add(`pub/m${i}`);
    fr = { stories: many };
    w.open(); await settle();
    expect(stories()).toEqual(Array.from({length: LISTEN_BATCH}, (_,i) => 'pub:/pub/m' + (40+i)));
  });
  test('L7 moreFront deepens listening supply when unseen count drops below LISTEN_BATCH', async () => {
    fr = { stories: [row('/pub/p1', 10)] };
    moreFrontFn = async () => [
      { route: '/pub/p2', title: 'P2', dek: 'D2', section: 'science', words: 300, importance: 5, sources: 2, versions: 1, updated: NOW.getTime(), kind: '', author: '', respondsTo: '', entities: [], sections: [], prominence: 0.7, promo: false },
      { route: '/pub/p3', title: 'P3', dek: 'D3', section: 'opinion', words: 500, importance: 5, sources: 2, versions: 1, updated: NOW.getTime(), kind: 'opinion', author: 'a', respondsTo: '', entities: [], sections: [], prominence: 0.6, promo: false },
    ];
    w.open(); await settle();
    expect(stories()).toEqual(['pub:/pub/p1', 'pub:/pub/p2', 'pub:/pub/p3']);
  });
  test('L8 rankListening controls placement order', async () => {
    fr = { stories: [row('/pub/s0', 20), row('/pub/s1', 19), row('/pub/s2', 18), row('/pub/s3', 17)] };
    rankFn = (list) => [...list].reverse();
    w.open(); await settle();
    expect(stories()).toEqual(['pub:/pub/s3', 'pub:/pub/s2', 'pub:/pub/s1', 'pub:/pub/s0']);
  });
  test('L9 concurrent frontFill placing top routes while ask awaits front produces zero duplicate routes', async () => {
    fr = { stories: [row('/pub/s0', 20), row('/pub/s1', 19), row('/pub/s2', 18), row('/pub/s3', 17)] };
    const origFront = (w as unknown as { d: WriterDeps }).d.front;
    (w as unknown as { d: WriterDeps }).d.front = async () => {
      const body = await origFront();
      // Simulate concurrent frontFill placing canonical variants of s0 and s1 before placement runs.
      rt.store.place(paperStory('/pub/s0/v2', 'S0', 'phone'), 'end');
      rt.store.place(paperStory('pub/s1', 'S1', 'phone'), 'end');
      return body;
    };
    w.open(); await settle();
    const refs = rt.store.sheet.entries.map((e) => e.source?.ref).filter((x): x is string => Boolean(x));
    const canonical = refs.map((r) => r.replace(/^pub:/, '').replace(/^\/+/, '').replace(/\/v\d+$/, ''));
    expect(new Set(canonical).size).toBe(canonical.length);
    expect(canonical).toEqual(['pub/s0', 'pub/s1', 'pub/s2', 'pub/s3']);
  });
});

// A clip must not displace a story, replay, or turn into an entire episode.
import { parseClips } from './clips.ts';
import { readFileSync } from 'node:fs';
test('local listening queues eight stories plus a matched, relocatable clip without a desk call', async () => {
  const clips = parseClips(JSON.parse(readFileSync(new URL('../fixtures/podcasts/clips.json', import.meta.url), 'utf8')));
  (w as unknown as { d: WriterDeps }).d.clips = async () => [
    { ...clips[0], route: 'pub/s0', fingerprint: null },
    { ...clips[0], route: 'pub/s1' }, { ...clips[0], route: 'pub/s2' },
  ];
  w.open(); await settle();
  expect(stories().length).toBeGreaterThanOrEqual(8);
  const ahead = rt.store.ahead();
  expect(ahead.filter(e => e.kind === 'clip' || e.kind === 'episode')).toHaveLength(1);
  expect(ahead[2].cites?.[0].ref).toBe('pub:/pub/s1');
  expect(ahead[2]).toMatchObject({ kind: 'clip', placed_by: 'phone', source: { clip_id: clips[0].clipID, start: clips[0].fingerprint!.start } });
  expect(posts).toBe(0);
});

test('clip service failure preserves public stories and local-only playback', async () => {
  (w as unknown as { d: WriterDeps }).d.clips = async () => { throw new Error('unavailable'); };
  w.open(); await settle();
  expect(stories()).toHaveLength(8);
  expect(posts).toBe(0);
  expect(w.notice).toBe('');
});

test('refill while six stories remain does not repeat or discard the previous batch', async () => {
  w.open(); await settle();
  const first = stories();
  for (const e of rt.store.ahead().slice(0,2)) e.state = 'heard';
  expect(w.checkAhead()).toBe(true);
  await settle();
  expect(stories().slice(0, first.length)).toEqual(first);
  expect(new Set(stories()).size).toBe(stories().length);
  expect(rt.store.ahead().length).toBeGreaterThanOrEqual(7);
  expect(w.checkAhead()).toBe(false);
});
