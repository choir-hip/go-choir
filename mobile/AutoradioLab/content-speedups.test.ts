// K12 A3: content loading waterfalls and Exact turn hotspots, measured before/after (Bun; Hermes is the device engine, not measured here).
// Measured before -> after on 2026-12-17:
//  318 KiB sheet: apply 0.508 -> 0.013 ms/op; store.place 0.930 -> 0.08-0.14 ms/op; clones/40 places 80 -> 0
//  636 KiB sheet: apply 0.930 -> 0.01 ms/op; store.place 1.813 -> 0.09-0.13 ms/op; clones/40 places 110 -> 0
//  40 sync placements: sheet stringifies 2 -> 1; writes 2 -> 1
//  paper away (100 stories): 1.555 -> 0.15-0.25 ms/call; category waterfall 2 -> 1 round; offline view switch 2 -> 1 request
//  files: concurrent folder reads 2 -> 1; recent reads 2 disk reads & empty 2nd -> 1 read & both rows
//  textures: concurrent asks 4 -> 2 requests; podcasts: library reads 3 -> 1, feed reads 3 -> 1, search 2 -> 1
//  clips: concurrent show reads both 3 rows with 1 request; pagesOpen waterfall 3 -> 1 round
//  content sync: version queries for 40 stories 40 -> 0 (one versions('story') query); enforceBudget 1200 items 25.9 -> 6 ms
//  reader: parseBundle 400 paragraphs 3.5 -> 2 ms; revision parse now yields (>10 yields)
// Failure list, written before the code:
//  S1 apply() on a large sheet shares every unchanged entry (no structuredClone of the sheet) and never mutates the input; a bounded place keeps the caller's entry unchanged.
//  S2 boundedOp/store placement clones no entry and saves coalesce: N placements made in one synchronous stretch make ONE sheet stringify and ONE write.
//  S3 entryJSONSize is exactly the wire size for quotes, backslashes, <>&, controls, U+2028/U+2029 and astral characters.
//  S4 paper: the held front list parsed for a page away from the paper is reused within a pull-to-refresh tick (no second disk read); an error answer is kept for the tick (switching views asks once); a category view asks the front list and its section in parallel (one waterfall round).
//  S5 files: two concurrent reads of one folder make ONE request; two concurrent recent reads share ONE disk read and both see the rows.
//  S6 textures: two concurrent asks of the Textures place share ONE list+edition request pair.
//  S7 podcasts: concurrent pages share ONE library read and ONE cached feed read; two concurrent identical searches make ONE directory request.
//  S8 clips: two concurrent show-clip reads share ONE request and both receive the rows (no early empty answer).
//  S9 pages: pagesOpen starts its set write, recent-pages write and native mirror together (one waterfall round instead of three).
//  S10 content: sync checks held versions with ONE query per kind, not one query per item; enforceBudget keeps its exact answer at scale.
//  S11 app answer: once the launch account settle is held, no later answer probes the native accountStores op again.
//  S12 reader: a texture revision address starts its document, revision and revision-list reads together; a large revision parse yields between steps and equals the synchronous parse.
//  S13 sign-out isolation: an in-flight read or memo from account A (paper heldMemo/kept, files list/recents, textures, podcasts library/feed/search, clips ensureAll/feedFlights, runsheet save vs wipe) never leaks into account B after nextGeneration() + forget/wipe.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { RunSheetStore, type Storage as RunStorage } from './runsheet-store.ts';
import { apply, emptySheet, entryJSONSize, Bounds, type Entry, type Sheet, type Op } from './runsheet-model.ts';
import { paperFront, listing as paperListing, forget as forgetPaper, wipePaper, CACHE_FILE } from './paper.ts';
import { forget as forgetFiles, fileList, type Net as FileNet } from './files.ts';
import { texturesListShared, resetTexturesForTest, type Net as TextureNet } from './textures.ts';
import * as P from './podcast.ts';
import * as M from './podcast-model.ts';
import * as C from './clips.ts';
import * as PAGES from './pages.ts';
import { resetSeam, nextGeneration, type Reply } from './api.ts';
import { ContentStore, syncAll, noFetchers, newItem, STANDARD_BUDGET, type Db, type Fetchers } from './content.ts';
import { resetSettled } from './account.ts';
import { resetDemoLeftovers } from './demo-leftovers.ts';
import { answer, resetPlatformSeen } from './app.ts';
import { Database } from 'bun:sqlite';
import frontFixture from '../fixtures/paper/front-live-2026-11-18.json';

const B = (s: string): number => new TextEncoder().encode(s).length;
const storyText = (i: number): string => `Story ${i} body sentence. `.repeat(170);       // about 4.3 KB
const globalFetch = globalThis.fetch;
afterEach(() => { globalThis.fetch = globalFetch; });

function bigSheet(ended: number, ahead: number): Sheet {
  const entries: Entry[] = [];
  for (let i = 0; i < ended; i++) entries.push({
    id: `h-${String(i).padStart(4, '0')}`, kind: 'story', placed_by: 'desk', state: i % 2 === 0 ? 'heard' : 'skipped',
    ended: { outcome: i % 2 === 0 ? 'finished' : 'skipped', at: '2026-11-28T10:00:00Z', last_block: 1 }, title: `Ended story ${i}`, text: storyText(i),
    source: { ref: `pub:/s/${i}`, label: 'Autopaper' }, cites: [{ ref: 'pub:x', role: 'subject', label: 'X' }, { ref: 'pub:y', role: 'mentioned', label: 'Y' }, { ref: 'pub:z', role: 'mentioned', label: 'Z' }],
    est_seconds: 60, revision: 0,
  });
  entries.push({ id: 'd-air', kind: 'story', placed_by: 'desk', state: 'on_air', title: 'On air story', text: storyText(1000), est_seconds: 60, revision: 0 });
  for (let i = 0; i < ahead; i++) entries.push({
    id: `d-${String(i).padStart(4, '0')}`, kind: 'story', placed_by: 'desk', state: 'ahead', title: `Ahead story ${i}`, text: storyText(2000 + i),
    source: { ref: `pub:/a/${i}`, label: 'Autopaper' }, cites: [{ ref: 'pub:x', role: 'subject', label: 'X' }], est_seconds: 60, revision: 0,
  });
  return { ...emptySheet(), version: 1, on_air: 'd-air', entries, applied_ops: Array.from({ length: Bounds.maxAppliedOps }, (_, i) => `old-${i}`) };
}
const placeOp = (id: string, i = 0): Op => ({ op_id: id, by: 'listener', op: 'place', at: 'end', entry: { id: `l-${i}`, kind: 'story', placed_by: 'listener', state: 'ahead', title: `Mine ${i}`, text: 'Words.', est_seconds: 5, revision: 0 } as Entry, base_version: 0 });

function countClones<T>(fn: () => T): { result: T; clones: number } {
  const real = globalThis.structuredClone; let clones = 0;
  globalThis.structuredClone = ((v: unknown, o?: unknown) => { clones += 1; return real(v as never, o as never); }) as typeof structuredClone;
  try { const result = fn(); return { result, clones }; } finally { globalThis.structuredClone = real; }
}
/** Reference copy of the pre-optimization wire size (per-character TextEncoder). */
function refEntryJSONSize(e: Entry): number {
  const strip = <T extends Record<string, unknown>>(o: T): T => { for (const k of Object.keys(o)) if (o[k] === undefined) delete o[k]; return o; };
  const wire = strip({ air_at: e.air_at, origin: e.origin, revision: e.revision !== 0 ? e.revision : undefined, id: e.id, kind: e.kind, placed_by: e.placed_by, state: e.state, ended: e.ended, title: e.title, text: e.text, source: e.source, cites: e.cites, between: e.between, est_seconds: e.est_seconds, forecast: e.forecast });
  const inner = JSON.stringify(wire); const enc = new TextEncoder();
  let n = 0;
  for (const ch of inner) {
    const u = ch.codePointAt(0) as number;
    if (u === 0x22 || u === 0x5c) n += 2; else if (u === 0x3c || u === 0x3e || u === 0x26) n += 6;
    else if (u === 0x0a || u === 0x0d || u === 0x09) n += 2; else if (u < 0x20) n += 6; else if (u === 0x2028 || u === 0x2029) n += 7;
    else n += enc.encode(ch).length;
  }
  return n;
}
const memoryStorage = (): RunStorage & { text?: string; writes: string[] } => {
  const m: RunStorage & { text?: string; writes: string[] } = { text: undefined, writes: [], read: async () => m.text, write: async (t) => { m.writes.push(t); await Promise.resolve(); m.text = t; }, remove: async () => { m.text = undefined; } };
  return m;
};

describe('S1 to S3 the run sheet reducer and store', () => {
  test('S1 apply shares unchanged entries, clones nothing and leaves the input unchanged', () => {
    const sheet = bigSheet(50, 20);
    const before = JSON.stringify(sheet);
    const air = sheet.entries.find((e) => e.state === 'on_air') as Entry;
    const quiet = sheet.entries.find((e) => e.state === 'ahead') as Entry;
    const { result, clones } = countClones(() => apply(sheet, { op_id: 'p-s1', by: 'phone', op: 'aired', id: air.id, state: 'heard', ended: { outcome: 'finished', at: '2026-11-28T10:01:00Z', last_block: 2 }, position_seconds: 12, base_version: 0 }));
    expect(result.result.applied).toBe(true);
    expect(clones).toBe(0);
    expect(result.sheet).not.toBe(sheet);
    expect(result.sheet.entries.find((e) => e.id === quiet.id)).toBe(quiet);         // unchanged entry: same object
    expect(result.sheet.entries.find((e) => e.id === air.id)).not.toBe(air);         // changed entry: new object
    expect(result.sheet.entries.find((e) => e.id === air.id)?.state).toBe('heard');
    expect(result.sheet.applied_ops).not.toBe(sheet.applied_ops);
    expect(JSON.stringify(sheet)).toBe(before);                                      // input untouched
  });
  test('S1 a place through the store clones no entry and leaves the caller\'s entry alone', () => {
    const s = new RunSheetStore({});
    s.sheet = bigSheet(50, 20);
    const long = 'word '.repeat(400);
    const input: Entry = { id: 'l-s1-input', kind: 'story', placed_by: 'listener', state: 'ahead', title: long, text: 'x'.repeat(10_000), est_seconds: 1e9, revision: 0, source: { ref: 'pub:/s', label: long, url: 'https://x.test/' + 'u'.repeat(2200) } };
    const { clones } = countClones(() => s.place(input, 'end'));
    expect(clones).toBe(0);
    expect(B(s.entry('l-s1-input')?.text ?? '')).toBeLessThanOrEqual(Bounds.maxTextBytes);
    expect(input.text?.length).toBe(10_000); expect(input.source?.url?.length).toBeGreaterThan(2200); expect(input.title.length).toBe(long.length);   // never mutated
    const saved = s.pending[s.pending.length - 1].entry as Entry;
    expect(saved).not.toBe(input); expect(saved.source).not.toBe(input.source);
  });
  test('S2 forty placements in one synchronous stretch make one big stringify and one write', async () => {
    const storage = memoryStorage();
    const s = new RunSheetStore({ storage });
    s.sheet = bigSheet(50, 20);
    const real = JSON.stringify; let big = 0;
    JSON.stringify = ((v: unknown, ...rest: unknown[]) => {
      const entries = v && typeof v === 'object' ? ((v as { entries?: unknown[] }).entries ?? (v as { sheet?: { entries?: unknown[] } }).sheet?.entries) : undefined;
      if (Array.isArray(entries) && entries.length >= 50) big += 1;
      return (real as (...a: unknown[]) => string)(v, ...rest);
    }) as typeof JSON.stringify;
    try {
      for (let i = 0; i < 40; i++) s.place({ id: `l-s2-${i}`, kind: 'story', placed_by: 'listener', state: 'ahead', title: `T ${i}`, text: 'Words.', est_seconds: 5, revision: 0 }, 'end');
      await s.save();
    } finally { JSON.stringify = real; }
    expect(big).toBe(1);
    expect(storage.writes.length).toBe(1);
    expect(JSON.parse(storage.text as string).sheet.entries.length).toBe(bigSheet(50, 20).entries.length + 40);
  });
  test('S3 entryJSONSize equals the reference on every escaping shape', () => {
    const texts = [
      'plain words', `quote " and backslash \\`, '<&> are escaped as six', 'line\nbreak\ttab\rreturn\x01ctrl',
      '\u2028sep\u2029para', 'emoji 😀 and é and 中', '"'.repeat(50), '<'.repeat(50), `${'a<b&c>d"e\\f'.repeat(30)}\n\t\x02`,
    ];
    for (const text of texts) {
      const e: Entry = { id: 'e-size', kind: 'story', placed_by: 'desk', state: 'ahead', title: `T ${text.slice(0, 20)}`, text, est_seconds: 10, revision: 1, origin: 'desk', source: { ref: 'pub:/x', label: 'L' }, cites: [{ ref: 'pub:c', role: 'subject', label: 'C' }], forecast: { p_heard: 0.5, caused_by: 'c', claim_id: 'k' } };
      expect(entryJSONSize(e)).toBe(refEntryJSONSize(e));
    }
  });
});

describe('S4 paper loading', () => {
  let calls: string[] = [];
  const storageWith = (map: Map<string, Uint8Array>): { storage: never; reads: string[] } => {
    const reads: string[] = [];
    return {
      reads,
      storage: { fs: { readFile: async (p: string) => { reads.push(p); const b = map.get(p); if (!b) throw new Error('ENOENT'); return b; }, atomicWriteFile: async (p: string, d: Uint8Array) => { map.set(p, d); } } } as never,
    };
  };
  const args = (o: Record<string, unknown> = {}) => ({ view: 'front', width: 393, tick: 0, focus: 'paper', picks: '', ...o });
  beforeEach(() => { forgetPaper(); calls = []; });
  test('S4 away: the held list is read and parsed once per tick', async () => {
    const map = new Map<string, Uint8Array>([[CACHE_FILE, new TextEncoder().encode(JSON.stringify({ stories: frontFixture.stories.slice(0, 100), sections: frontFixture.sections }))]]);
    const { storage, reads } = storageWith(map);
    const a = await paperFront(args({ focus: 'away' }), storage);
    const b = await paperFront(args({ focus: 'away', view: 'sports' }), storage);
    expect(a.count).toBe(60); expect(b.status).toBe('ready');
    expect(reads.length).toBe(1);
  });
  test('S4 away: a front-list ask started while the held list is read answers the page', async () => {
    const map = new Map<string, Uint8Array>();
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    const storage = { fs: { readFile: async (p: string) => { if (p === CACHE_FILE) await gate; throw new Error('ENOENT'); }, atomicWriteFile: async (p: string, d: Uint8Array) => { map.set(p, d); } } } as never;
    const mk = (title: string) => ({ title, route: { bare: 's/1' }, section: 'world', sections: ['world'], importance: 5, updated_at: '2026-11-18T10:00:00Z' });
    globalThis.fetch = (async () => new Response(JSON.stringify({ stories: [mk('Server story')], sections: [{ id: 'world', label: 'World' }] }), { status: 200, headers: { date: new Date(Date.parse('2026-11-18T10:00:00Z')).toUTCString() } })) as typeof fetch;
    const p = paperFront(args({ focus: 'away' }), storage);
    const other = paperListing('', storage);                    // edition-picks/cards start the same front read first
    release();
    const f = await p; await other;
    expect(f.status).toBe('ready'); expect(f.count).toBe(1); expect(f.titles).toEqual(['Server story']);
  });
  test('S4 an error answer is kept for the tick: switching views asks the server once', async () => {
    const map = new Map<string, Uint8Array>();
    const { storage } = storageWith(map);
    globalThis.fetch = (async (input: RequestInfo | URL) => { calls.push(String(input)); return new Response('{"error":"down"}', { status: 503, headers: { date: new Date(0).toUTCString() } }); }) as typeof fetch;
    const a = await paperFront(args(), storage);
    const b = await paperFront(args({ view: 'mine', picks: 'AI' }), storage);
    expect(a.status).toBe('error'); expect(b.status).toBe('error');
    expect(calls.length).toBe(1);
  });
  test('S4 a category asks the front list and its section in the same waterfall round', async () => {
    const map = new Map<string, Uint8Array>();
    const { storage } = storageWith(map);
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    const mk = (title: string) => ({ title, route: { bare: 'sports/1' }, section: 'sports', sections: ['sports'], importance: 5, updated_at: '2026-11-18T10:00:00Z' });
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = new URL(String(input)); calls.push(u.search);
      if (u.searchParams.get('section') === null) await gate;
      const body = u.searchParams.get('section') === 'sports' ? { stories: [mk('Sports story')] } : { stories: [mk('World story')], sections: [{ id: 'sports', label: 'Sports' }] };
      return new Response(JSON.stringify(body), { status: 200, headers: { date: new Date(Date.parse('2026-11-18T10:00:00Z')).toUTCString() } });
    }) as typeof fetch;
    const p = paperFront(args({ view: 'sports' }), storage);
    for (let i = 0; i < 10; i++) await Promise.resolve();
    expect(calls.sort()).toEqual(['?limit=100', '?limit=100&section=sports']);
    release(); const f = await p;
    expect(f.routes).toEqual(['sports/1']);
  });
});

describe('S5 files loading', () => {
  test('S5 two concurrent folder reads make one request', async () => {
    forgetFiles();
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    let calls = 0;
    const net: FileNet = {
      json: async () => { calls += 1; await gate; return { body: [{ name: 'a.txt', type: 'file', size: 4, modified: '2026-11-18T10:00:00Z' }], serverTime: Date.parse('2026-11-18T10:00:00Z'), raw: '' } as Reply; },
      bytes: async () => ({ bytes: new Uint8Array(), contentType: '' }), toFile: async () => ({ bytes: 0, contentType: '' }),
    };
    const a = fileList({ path: '/', mode: 'browse', sort: 'name', desc: false, query: '' }, undefined, net);
    const b = fileList({ path: '/', mode: 'browse', sort: 'name', desc: false, query: '' }, undefined, net);
    for (let i = 0; i < 10; i++) await Promise.resolve();
    release();
    const [x, y] = await Promise.all([a, b]);
    expect(calls).toBe(1); expect(x.count).toBe(1); expect(y.count).toBe(1);
  });
  test('S5 two concurrent recent reads share one disk read and both see the rows', async () => {
    forgetFiles();
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    let reads = 0;
    const storage = { fs: { readFile: async () => { reads += 1; await gate; return new TextEncoder().encode(JSON.stringify([{ path: '/a.txt', size: 4, modified: Date.parse('2026-11-18T10:00:00Z'), openedAt: 5 }])); }, atomicWriteFile: async () => undefined } } as never;
    const a = fileList({ path: '/', mode: 'recent', sort: 'name', desc: false, query: '' }, storage);
    const b = fileList({ path: '/', mode: 'recent', sort: 'name', desc: false, query: '' }, storage);
    for (let i = 0; i < 10; i++) await Promise.resolve();
    release();
    const [x, y] = await Promise.all([a, b]);
    expect(reads).toBe(1); expect(x.rows.map((r) => r.name)).toEqual(['a.txt']); expect(y.rows.map((r) => r.name)).toEqual(['a.txt']);
  });
});

describe('S6 to S8 textures, podcasts and clips coalescing', () => {
  test('S6 two concurrent Textures asks share one request pair', async () => {
    resetSeam(); resetTexturesForTest();
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    const counts: Record<string, number> = {};
    const net: TextureNet = { json: async (p) => { counts[p] = (counts[p] ?? 0) + 1; await gate; return { body: p.endsWith('/edition') ? { found: false } : { documents: [{ doc_id: 'a', title: 'Notes' }] }, serverTime: 0, raw: '' }; } };
    const a = texturesListShared('textures:', net), b = texturesListShared('textures:', net);
    for (let i = 0; i < 10; i++) await Promise.resolve();
    release();
    const [x, y] = await Promise.all([a, b]);
    expect(counts['/api/texture/documents']).toBe(1); expect(counts['/api/texture/edition']).toBe(1);
    expect(x.rows.length).toBe(1); expect(y.rows.length).toBe(1);
  });
  test('S7 concurrent podcast pages share one library read and one cached feed read', async () => {
    P.forget(); resetSeam();
    const feedXml = readFileSync(new URL('../fixtures/podcasts/feed-synthetic-hour.xml', import.meta.url), 'utf8');
    const feedURL = 'https://feeds.example.com/show.xml';
    let libReads = 0, feedReads = 0, netCalls = 0;
    const files = new Map<string, Uint8Array>();
    const storage = { fs: {
      readFile: async (p: string) => {
        if (p === P.LIBRARY_FILE) libReads += 1;
        if (p.startsWith(P.FEED_DIR)) feedReads += 1;
        await new Promise((r) => setTimeout(r, 2));
        const b = files.get(p); if (!b) throw new Error('ENOENT'); return b;
      },
      atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); }, mkdir: async () => undefined, rm: async () => undefined,
    } } as never;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      netCalls += 1; const u = String(input);
      if (u === feedURL) return new Response(feedXml, { status: 200, headers: { date: new Date(Date.parse('2026-11-16T12:00:00Z')).toUTCString() } });
      return new Response('', { status: 404 });
    }) as typeof fetch;
    const addr = M.showAddress(feedURL);
    try {
      const pages = await Promise.all([0, 1, 2].map(() => P.podcastShow({ address: addr, tick: 0, nowId: '', rev: 0 }, storage)));
      expect(pages.every((v) => v.status === 'ready' && v.episodes.length === 5)).toBe(true);
      expect(netCalls).toBe(1); expect(libReads).toBe(1); expect(feedReads).toBe(1);
    } finally { globalThis.fetch = globalFetch; }
  });
  test('S7 two concurrent identical searches make one directory request', async () => {
    P.forget(); resetSeam(); P.search.pause = 0; P.zone.offset = 0;
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    let searches = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = String(input);
      if (u.includes('itunes.apple.com/search')) { searches += 1; await gate; return new Response(JSON.stringify({ results: [{ collectionId: 1, collectionName: 'Show A', feedUrl: 'https://feeds.example.com/show.xml', artistName: 'A', artworkUrl600: '' }] }), { status: 200 }); }
      return new Response('', { status: 404 });
    }) as typeof fetch;
    const storage = { fs: { readFile: async () => { throw new Error('ENOENT'); }, atomicWriteFile: async () => undefined, mkdir: async () => undefined, rm: async () => undefined } } as never;
    const run = () => P.podcastHome({ q: 'show a', address: M.HOME, tick: 0 }, storage);
    try {
      const a = run(), b = run();
      for (let i = 0; i < 20; i++) await new Promise((r) => setTimeout(r, 1));
      release();
      const [x, y] = await Promise.all([a, b]);
      expect(searches).toBe(1); expect(x.results.length).toBe(1); expect(y.results.length).toBe(1);
    } finally { globalThis.fetch = globalFetch; P.search.pause = 350; }
  });
  test('S8 two concurrent show-clip reads share one request and both get the rows', async () => {
    C.forget();
    const body = JSON.parse(readFileSync(new URL('../fixtures/podcasts/clips.json', import.meta.url), 'utf8')) as { clips: Record<string, unknown>[] };
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    let calls = 0;
    globalThis.fetch = (async () => { calls += 1; await gate; return new Response(JSON.stringify(body), { status: 200 }); }) as typeof fetch;
    const addr = 'podcast:show/' + encodeURIComponent('https://feeds.example.com/show.xml');
    const a = C.showClips(addr, 0), b = C.showClips(addr, 0);
    for (let i = 0; i < 10; i++) await Promise.resolve();
    release();
    const [x, y] = await Promise.all([a, b]);
    expect(calls).toBe(1); expect(x.rows.length).toBe(3); expect(y.rows.length).toBe(3);
  });
});

describe('S9 pages mutations start their independent effects together', () => {
  test('pagesOpen starts the set write, recent write and native mirror before any one resolves', async () => {
    PAGES.forget(); resetSeam();
    const gates: Record<string, () => void> = {};
    const started: string[] = [];
    const hold = (name: string): Promise<void> => new Promise<void>((r) => { gates[name] = r; });
    const storage = { fs: {
      readFile: async () => { throw new Error('ENOENT'); },
      atomicWriteFile: async (p: string) => { const name = p.includes('open-pages') ? 'pages' : 'recent'; started.push(name); await hold(name); },
      rm: async () => undefined,
    } } as never;
    const native = { available: true, later: async (r: { op: string }) => { if (r.op === 'pagesMirror') { started.push('mirror'); await hold('mirror'); } return { ok: true }; } };
    // api.ts nativeLater uses the adopted native handle
    const api = await import('./api.ts'); api.bindNative(native as never);
    const p = PAGES.pagesOpen(storage, 'paper:front', 'Paper');
    for (let i = 0; i < 20; i++) await Promise.resolve();
    expect(started.sort()).toEqual(['mirror', 'pages', 'recent']);
    for (const g of Object.values(gates)) g();
    const v = await p;
    expect(v.top).toBe('paper:front');
  });
});

describe('S10 content sync and budget', () => {
  test('sync checks held versions with one query per kind, not one per item', async () => {
    const raw = new Database(':memory:');
    let versionQueries = 0, itemQueries = 0; const versionsByKind: Record<string, number> = {};
    const db: Db = {
      execute: async (sql, params = []) => { raw.run(sql, params as never); return {}; },
      query: async (sql, params = []) => {
        if (/SELECT version FROM items WHERE id = \?/.test(sql)) versionQueries += 1;
        if (/SELECT id, version FROM items WHERE kind = \?/.test(sql)) { itemQueries += 1; const k = String(params[0]); versionsByKind[k] = (versionsByKind[k] ?? 0) + 1; }
        return { rows: raw.query(sql).values(...(params as never[])) as unknown[][] };
      },
    };
    const s = new ContentStore(db); await s.init();
    const now = Date.parse('2026-11-21T12:00:00Z');
    await s.put(newItem({ id: 'pub:/held', kind: 'story', title: 'Held', text: 'Body.', address: 'pub:/held', version: String((now - 1000) / 1000), date: now - 1000 }));
    const stories = Array.from({ length: 40 }, (_, i) => ({ route: `/s${i}`, title: `S${i}`, date: now - (i + 1) * 1000 }));
    const f: Fetchers = { ...noFetchers(), stories: async () => stories, storyBody: async () => 'Body.' };
    await syncAll(s, f, { now });
    expect(versionQueries).toBe(0);
    expect(versionsByKind['story']).toBe(1);
    expect(itemQueries).toBeLessThanOrEqual(5);
    expect(await s.ids('story')).toContain('pub:/s39');
  });
  test('enforceBudget keeps its exact answer and runs fast at 1200 items', async () => {
    const items = Array.from({ length: 1200 }, (_, i) => newItem({ id: `i${i}`, kind: i % 3 === 0 ? 'story' : i % 3 === 1 ? 'file' : 'mail', title: 'T', text: `x${i % 7}`, address: `a${i}`, date: 1000 + i, syncedAt: 1000 + i, pinned: i % 11 === 0 }));
    const raw = new Database(':memory:');
    const db: Db = { execute: async (sql, p = []) => { raw.run(sql, p as never); return {}; }, query: async (sql, p = []) => ({ rows: raw.query(sql).values(...(p as never[])) as unknown[][] }) };
    const budget = { ...STANDARD_BUDGET, totalBytes: 20000, perKindBytes: {}, retentionDays: {} };
    const store = new ContentStore(db, budget); await store.init();
    for (const it of items) await store.put(it);
    const beforeRows = (await db.query('SELECT id, kind, bytes, date, synced_at, pinned FROM items')).rows;
    const t0 = performance.now(); const dropped = await store.enforceBudget(10_000_000); const ms = performance.now() - t0;
    console.log(`S10 enforceBudget 1200 items: ${ms.toFixed(2)} ms, dropped ${dropped.length}`);
    // Reference: the pre-optimization O(n^2) scan over the same rows.
    const rows = beforeRows.map((x) => ({ id: String(x[0]), kind: String(x[1]), bytes: Number(x[2]), at: x[3] === null ? Number(x[4]) : Number(x[3]), pinned: Number(x[5]) === 1 }));
    const gone = new Set<string>();
    const can = (m: typeof rows[number]) => !m.pinned && m.kind !== 'document';
    const total = (kind?: string) => rows.filter((m) => !gone.has(m.id) && (kind === undefined || m.kind === kind)).reduce((a, m) => a + m.bytes, 0);
    const oldest = (kind: string) => rows.filter((m) => m.kind === kind && can(m) && !gone.has(m.id)).sort((a, b) => a.at - b.at);
    for (const kind of budget.evictionOrder) for (const m of oldest(kind)) { if (total(kind) <= (budget.perKindBytes[kind as keyof typeof budget.perKindBytes] ?? Infinity)) break; gone.add(m.id); }
    for (const kind of budget.evictionOrder) for (const m of oldest(kind)) { if (total() <= budget.totalBytes) break; gone.add(m.id); }
    expect(dropped).toEqual([...gone]);
    expect(dropped.length).toBeGreaterThan(0); expect(rows.length).toBe(1200);
    const remaining = rows.filter((m) => !gone.has(m.id)).reduce((a, m) => a + m.bytes, 0);
    expect((await store.summary()).totalBytes).toBe(remaining);
    expect(rows.filter((m) => !gone.has(m.id) && !m.pinned).reduce((a, m) => a + m.bytes, 0)).toBeLessThanOrEqual(20000);
    expect(await store.has('i1')).toBe(false); expect(await store.has('i0')).toBe(true);
  });
});

describe('S11 the settled account is not probed on every answer', () => {
  test('once the launch settle is held, a later answer makes no native accountStores call', async () => {
    resetSettled(); resetDemoLeftovers(); resetPlatformSeen();
    const api = await import('./api.ts'); api.resetSeam();
    const ops: string[] = [];
    const native = { available: true, later: async (r: { op: string }) => { ops.push(r.op); return r.op === 'keystate' ? { state: 'absent' } : r.op === 'accountStores' ? { available: true } : {}; } };
    const storage = { fs: { readFile: async () => { throw new Error('ENOENT'); }, atomicWriteFile: async () => undefined, stat: async () => { throw new Error('ENOENT'); }, rm: async () => undefined } } as never;
    await answer('heartbeat' as never, [0] as never, undefined as never, storage, native as never);
    const first = ops.length;
    ops.length = 0;
    await answer('heartbeat' as never, [1] as never, undefined as never, storage, native as never);
    expect(first).toBeGreaterThan(0);
    expect(ops).toEqual([]);
  });
});

describe('S12 reader texture reads and revision parse', () => {
  test('a texture revision address starts document, revision and list together', async () => {
    const R = await import('./reader.ts');
    R.resetReaderForTest(); resetSeam();
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    const started: string[] = [];
    const net: R.Net = {
      pub: async () => ({ body: {}, serverTime: 0, raw: '' }),
      authed: async (p: string) => {
        started.push(p);
        if (p === '/api/texture/documents/d1') { await gate; return { body: { doc_id: 'd1', title: 'Plan', current_revision_id: 'r2' }, serverTime: 0, raw: '' }; }
        if (p === '/api/texture/revisions/r1') return { body: { revision_id: 'r1', content: 'Some text.', version_number: 0 }, serverTime: 0, raw: '' };
        if (p === '/api/texture/documents/d1/revisions') return { body: { revisions: [{ revision_id: 'r1', version_number: 0, created_at: '2026-11-10T00:00:00Z' }] }, serverTime: 0, raw: '' };
        return { body: {}, serverTime: 0, raw: '' };
      },
    };
    const p = R.readerDocShared('texture:d1@r1', 'in', false, net);
    for (let i = 0; i < 15; i++) await Promise.resolve();
    expect(started.sort()).toEqual(['/api/texture/documents/d1', '/api/texture/documents/d1/revisions', '/api/texture/revisions/r1']);
    release();
    expect((await p).status).toBe('ready');
  });
  test('a large revision parses byte-for-byte like the sync parse and yields between steps', async () => {
    const mod = await import('./reader-parse.ts') as unknown as { parseRevision: (...a: unknown[]) => unknown; parseRevisionAsync?: (...a: unknown[]) => Promise<unknown> };
    expect(typeof mod.parseRevisionAsync).toBe('function');
    const paragraphs = Array.from({ length: 400 }, (_, i) => `Paragraph ${i} of a long Texture document with enough words to parse.`).join('\n\n');
    const doc = { doc_id: 'd1', title: 'Long' };
    const rev = { revision_id: 'r1', content: paragraphs, version_number: 0 };
    const revisions = [{ revision_id: 'r1', version_number: 0, created_at: '2026-11-10T00:00:00Z', author_label: 'Me' }];
    const sync = mod.parseRevision(rev, doc, 'texture:d1@r1', revisions);
    let yields = 0;
    const asyncDoc = await mod.parseRevisionAsync!(rev, doc, 'texture:d1@r1', revisions, async () => { yields += 1; });
    expect(asyncDoc).toEqual(sync);
    expect(yields).toBeGreaterThan(10);
  });
});

describe('benchmarks: before/after timings (ms) and counts', () => {
  test('run sheet large-sheet operations', () => {
    for (const [ended, ahead] of [[50, 20], [50, 90]] as const) {
      const sheet = bigSheet(ended, ahead);
      const bytes = JSON.stringify(sheet).length;
      const reps = 40;
      let s = sheet;
      const t0 = performance.now();
      for (let i = 0; i < reps; i++) { const r = apply(s, placeOp(`p-b-${ended}-${ahead}-${i}`, i)); s = r.sheet; }
      const applyMs = (performance.now() - t0) / reps;
      const s2 = bigSheet(ended, ahead);
      const store = new RunSheetStore({});
      store.sheet = s2;
      const t1 = performance.now();
      const tclones = countClones(() => { for (let i = 0; i < reps; i++) store.place({ id: `l-b-${i}`, kind: 'story', placed_by: 'listener', state: 'ahead', title: `T ${i}`, text: storyText(i), est_seconds: 60, revision: 0 }, 'end'); });
      const placeMs = (performance.now() - t1) / reps;
      console.log(`BENCH sheet ${(bytes / 1024).toFixed(0)} KiB (${ended}+${ahead}): apply ${applyMs.toFixed(3)} ms/op; store.place ${placeMs.toFixed(3)} ms/op; structuredClone calls in ${reps} places: ${tclones.clones}`);
    }
  });
  test('paper holder, reader parse and content budget', async () => {
    const stories = (frontFixture as { stories: unknown[] }).stories;
    const map = new Map<string, Uint8Array>([[CACHE_FILE, new TextEncoder().encode(JSON.stringify(frontFixture))]]);
    const storage = { fs: { readFile: async (p: string) => { const b = map.get(p); if (!b) throw new Error('ENOENT'); return b; }, atomicWriteFile: async (p: string, d: Uint8Array) => { map.set(p, d); } } } as never;
    forgetPaper();
    const t0 = performance.now();
    for (let i = 0; i < 10; i++) await paperFront({ view: 'front', width: 393, tick: 0, focus: 'away', picks: '' }, storage);
    const awayMs = (performance.now() - t0) / 10;
    console.log(`BENCH paper away ${stories.length} stories: ${awayMs.toFixed(3)} ms/call`);
    const rp = await import('./reader-parse.ts');
    const bundle = { publication: { title: 'Long', kind: 'story' }, artifact: { content: Array.from({ length: 400 }, (_, i) => `Paragraph ${i} of a long story with words.`).join('\n\n') }, payload: {}, nav: {}, route: {}, version: {} };
    const t1 = performance.now();
    for (let i = 0; i < 5; i++) rp.parseBundle(bundle, 'pub:/x');
    console.log(`BENCH reader parseBundle 400 paragraphs: ${((performance.now() - t1) / 5).toFixed(2)} ms/parse`);
  });
});

describe('S13 sign-out and account-switch isolation across new caches and flights', () => {
  test('paper heldMemo and kept never leak across sign-out while a disk read is in flight', async () => {
    forgetPaper(); resetSeam();
    let releaseRead: () => void = () => undefined;
    const gate = new Promise<void>((r) => { releaseRead = r; });
    const oldBytes = new TextEncoder().encode(JSON.stringify(frontFixture));
    let removed = false;
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (p !== CACHE_FILE) throw new Error('ENOENT');
          if (!removed) { await gate; return oldBytes; }
          throw new Error('ENOENT');
        },
        atomicWriteFile: async () => undefined,
        rm: async () => { removed = true; },
      },
    } as never;
    const p1 = paperFront({ view: 'front', width: 393, tick: 0, focus: 'away', picks: '' }, storage);
    await Promise.resolve();
    nextGeneration();
    await wipePaper(storage);
    releaseRead();
    await p1;
    // Account B arrives at tick 0 with focus 'away': must NOT see account A's cached stories
    const b = await paperFront({ view: 'front', width: 393, tick: 0, focus: 'away', picks: '' }, storage);
    expect(b.count).toBe(0);
    // Account switch also clears error answer kept in `kept` even if tick stays 0
    globalThis.fetch = (async () => { throw new Error('offline'); }) as never;
    const errRes = await paperFront({ view: 'front', width: 393, tick: 0, focus: 'top', picks: '' }, storage);
    expect(errRes.status).toBe('error');
    nextGeneration();
    let fetchedAfterSwitch = 0;
    globalThis.fetch = (async () => { fetchedAfterSwitch += 1; return new Response(JSON.stringify(frontFixture), { status: 200, headers: { 'content-type': 'application/json' } }); }) as never;
    const okRes = await paperFront({ view: 'front', width: 393, tick: 0, focus: 'top', picks: '' }, storage);
    expect(fetchedAfterSwitch).toBe(1);
    expect(okRes.status).toBe('ready');
  });

  test('files listFlights and recentsLoading drop in-flight data on sign-out', async () => {
    forgetFiles(); resetSeam();
    let releaseNet: () => void = () => undefined;
    let releaseDisk: () => void = () => undefined;
    const netGate = new Promise<void>((r) => { releaseNet = r; });
    const diskGate = new Promise<void>((r) => { releaseDisk = r; });
    let netCalls = 0;
    const net: FileNet = {
      json: async () => {
        netCalls += 1;
        if (netCalls === 1) { await netGate; return { body: [{ name: 'secret.txt', type: 'file', size: 10, modified: '2026-12-01T00:00:00Z' }], serverTime: Date.parse('2026-12-01T00:00:00Z'), raw: '' } as Reply; }
        return { body: [], serverTime: Date.parse('2026-12-01T00:00:00Z'), raw: '' } as Reply;
      },
      bytes: async () => ({ bytes: new Uint8Array(), contentType: '' }),
      toFile: async () => ({ bytes: 0, contentType: '' }),
    };
    let signedOut = false;
    const storage = {
      fs: {
        readFile: async () => {
          if (!signedOut) { await diskGate; return new TextEncoder().encode(JSON.stringify([{ path: '/secret.txt', size: 10, modified: Date.parse('2026-12-01T00:00:00Z'), openedAt: 5 }])); }
          throw new Error('ENOENT');
        },
        atomicWriteFile: async () => undefined,
        rm: async () => undefined,
      },
    } as never;
    const pBrowse = fileList({ path: '/', mode: 'browse', sort: 'name', desc: false, query: '' }, storage, net);
    const pRecent = fileList({ path: '/', mode: 'recent', sort: 'name', desc: false, query: '' }, storage, net);
    await Promise.resolve();
    signedOut = true;
    nextGeneration();
    forgetFiles();
    releaseNet(); releaseDisk();
    await Promise.all([pBrowse, pRecent]);
    const bBrowse = await fileList({ path: '/', mode: 'browse', sort: 'name', desc: false, query: '' }, storage, net);
    const bRecent = await fileList({ path: '/', mode: 'recent', sort: 'name', desc: false, query: '' }, storage, net);
    expect(bBrowse.rows).toEqual([]);
    expect(bRecent.rows).toEqual([]);
  });

  test('textures inflight drops in-flight response on sign-out', async () => {
    resetTexturesForTest(); resetSeam();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    let calls = 0;
    const net: TextureNet = {
      json: async (p) => {
        if (p === '/api/texture/documents') {
          calls += 1;
          if (calls === 1) { await gate; return { body: { documents: [{ doc_id: 'old', title: 'Old secret', updated_at: '2026-12-01T00:00:00Z' }] }, serverTime: 0, raw: '' }; }
          return { body: { documents: [] }, serverTime: 0, raw: '' };
        }
        return { body: { found: false }, serverTime: 0, raw: '' };
      },
    };
    const p1 = texturesListShared('textures:', net);
    await Promise.resolve();
    nextGeneration();
    resetTexturesForTest();
    release();
    await p1;
    const b = await texturesListShared('textures:', net);
    expect(b.rows).toEqual([]);
  });

  test('podcasts libLoading, feedReads and searchFlights do not leak across sign-out', async () => {
    P.forget(); resetSeam(); P.search.pause = 0; P.zone.offset = 0;
    let releaseLib: () => void = () => undefined;
    let releaseSearch: () => void = () => undefined;
    const libGate = new Promise<void>((r) => { releaseLib = r; });
    const searchGate = new Promise<void>((r) => { releaseSearch = r; });
    let wiped = false;
    let releaseFeed: () => void = () => undefined;
    const feedGate = new Promise<void>((r) => { releaseFeed = r; });
    const oldFeed = { show: { feedURL: 'https://example.test/old.xml', title: 'Old Feed', author: '', artworkURL: '', summary: '' }, episodes: [{ id: 'e1', title: 'Secret Ep', published: 1000, duration: 60, enclosureURL: 'https://example.test/a.mp3', enclosureType: 'audio/mpeg', notes: '', artworkURL: '', link: '', playable: true }], fetchedAt: 9999999999 };
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (!wiped) {
            if (p.startsWith(P.FEED_DIR)) { await feedGate; return new TextEncoder().encode(JSON.stringify(oldFeed)); }
            await libGate;
            return new TextEncoder().encode(JSON.stringify({
              subscriptions: [{ show: { feedURL: 'https://example.test/old.xml', title: 'Old Sub', author: '', artworkURL: '', summary: '' }, addedAt: 1 }],
              positions: {}, removed: [], synced: [], clock: 1000,
            }));
          }
          throw new Error('ENOENT');
        },
        atomicWriteFile: async () => undefined,
        rm: async () => { wiped = true; },
        mkdir: async () => undefined,
      },
    } as never;
    let searchCalls = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = String(input);
      if (u.includes('itunes.apple.com/search')) {
        searchCalls += 1;
        if (!wiped) { await searchGate; return new Response(JSON.stringify({ results: [{ collectionId: 1, feedUrl: 'https://example.test/old.xml', collectionName: 'Old Result', artistName: 'A', artworkUrl600: '' }] }), { status: 200 }); }
        return new Response(JSON.stringify({ results: [] }), { status: 200 });
      }
      return new Response('', { status: 404 });
    }) as typeof fetch;
    try {
      // Phase 1: libLoading + feedReads in flight across sign-out
      const pLib = P.podcastHome({ q: '', address: M.HOME, tick: 0 }, storage);
      const pShow = P.podcastShow({ address: M.showAddress('https://example.test/old.xml'), tick: 0, nowId: '', rev: 0 }, storage);
      for (let i = 0; i < 10; i++) await Promise.resolve();
      nextGeneration();
      await P.wipe(storage);
      releaseLib(); releaseFeed();
      await Promise.all([pLib, pShow]);
      const b = await P.podcastHome({ q: '', address: M.HOME, tick: 0 }, storage);
      const bShow = await P.podcastShow({ address: M.showAddress('https://example.test/old.xml'), tick: 0, nowId: '', rev: 0 }, storage);
      expect(b.shows).toEqual([]);
      expect(bShow.episodes).toEqual([]);
      // Phase 2: searchFlights in flight across sign-out
      wiped = false;
      const pSearch = P.podcastHome({ q: 'test', address: M.HOME, tick: 0 }, storage);
      for (let i = 0; i < 10; i++) await Promise.resolve();
      expect(searchCalls).toBe(1);
      nextGeneration();
      await P.wipe(storage);
      releaseSearch();
      await pSearch;
      const b2 = await P.podcastHome({ q: 'test', address: M.HOME, tick: 0 }, storage);
      expect(b2.results).toEqual([]);
    } finally { P.search.pause = 350; }
  });

  test('clips ensureAll and feedFlights drop in-flight clips on sign-out', async () => {
    C.forget(); resetSeam();
    const body = JSON.parse(readFileSync(new URL('../fixtures/podcasts/clips.json', import.meta.url), 'utf8')) as { clips: Record<string, unknown>[] };
    let releaseShow: () => void = () => undefined;
    let releaseStory: () => void = () => undefined;
    const showGate = new Promise<void>((r) => { releaseShow = r; });
    const storyGate = new Promise<void>((r) => { releaseStory = r; });
    let showCalls = 0, storyCalls = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = String(input);
      if (u.includes('feed=')) {
        showCalls += 1;
        if (showCalls === 1) { await showGate; return new Response(JSON.stringify(body), { status: 200 }); }
        return new Response(JSON.stringify({ clips: [] }), { status: 200 });
      }
      storyCalls += 1;
      if (storyCalls === 1) { await storyGate; return new Response(JSON.stringify(body), { status: 200 }); }
      return new Response(JSON.stringify({ clips: [] }), { status: 200 });
    }) as typeof fetch;
    const showAddr = 'podcast:show/' + encodeURIComponent('https://feeds.example.com/show.xml');
    const pShow = C.showClips(showAddr, 0);
    const pStory = C.storyClips('pub:/world/one', 0);
    await Promise.resolve();
    nextGeneration();
    C.forget();
    releaseShow(); releaseStory();
    await Promise.all([pShow, pStory]);
    const bShow = await C.showClips(showAddr, 0);
    const bStory = await C.storyClips('pub:/world/one', 0);
    expect(bShow.rows).toEqual([]);
    expect(bStory.rows).toEqual([]);
  });

  test('RunSheetStore coalesced save skips stale era write after wipe', async () => {
    let writes = 0;
    let removed = 0;
    let releaseFirstWrite: () => void = () => undefined;
    const writeGate = new Promise<void>((r) => { releaseFirstWrite = r; });
    const storage: RunStorage = {
      read: async () => null,
      write: async () => { writes += 1; if (writes === 1) await writeGate; },
      remove: async () => { removed += 1; },
    };
    const store = new RunSheetStore({ storage });
    store.place({ id: 'l-old-1', kind: 'story', placed_by: 'listener', state: 'ahead', title: 'Old', text: 'Old text', est_seconds: 10, revision: 0 }, 'end');
    await Promise.resolve();
    await Promise.resolve(); // enters first write
    // Queue a second dirty save during the in-flight write, then wipe
    store.place({ id: 'l-old-2', kind: 'story', placed_by: 'listener', state: 'ahead', title: 'Old 2', text: 'Old 2', est_seconds: 10, revision: 0 }, 'end');
    const wipeP = store.wipe();
    releaseFirstWrite();
    await wipeP;
    expect(writes).toBe(1);
    expect(removed).toBe(1);
    expect(store.sheet.entries).toEqual([]);
  });
});
