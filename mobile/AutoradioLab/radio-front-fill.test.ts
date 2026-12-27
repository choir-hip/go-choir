// The radio never waits, through the bridge (radio-bridge.ts): a launch with nothing but the paper's front page. The opening plays, it ends, and the first front story is read next with no ask of the desk;
// the pulse hands native the paper's list as the turn's `candidates` (it was a Swift story list). Native and the network are fakes; the desk's route is never answered (a desk that is slow or down).
import { afterAll, beforeAll, beforeEach, describe, expect, test } from 'bun:test';
import { adoptNative } from './api.ts';
import { clock } from './clock.ts';
import { forgetOnboarding } from './onboarding.ts';
import { queueAct, queueAdd, radioPageAct, radioWrite, radioHold, radioPulse, radioPlayPause, getRadio, setRadioTimeoutsForTest, wipeRadio } from './radio-bridge.ts';

const realFetch = globalThis.fetch;
beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0, writerFetchMs: 50 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); globalThis.fetch = realFetch; });

const stories = [1, 2, 3, 4].map((n) => ({ title: `Story ${n}`, dek: `Dek of story ${n}.`, route: { bare: `/p/s${n}` }, section: 'world', importance: 9 - n, updated_at: '2026-11-23T10:00:00Z', version_count: 1 }));
type Call = { op: string; name?: string; args?: Record<string, unknown>; [k: string]: unknown };
let calls: Call[], at: number, seq: number, journal: Record<string, unknown>[], current: string, held: string[];
const line = (type: string, item: string, o: Record<string, unknown> = {}): void => { seq += 1; journal.push({ seq, type, item, at: '2026-11-23T10:00:00Z', block: 0, seconds: 0, final: 0, rendered: false, end: '', command: '', reason: '', ...o }); };
const native = {
  available: true,
  later: async (r: Call) => {
    calls.push(r);
    if (r.op === 'radioFacts') return { at, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, foreground: true, inbox: [] };
    if (r.op === 'deck') {
      const a = r.args ?? {};
      if (r.name === 'deckPlay') { current = String(a.id); line('started', current); }
      if (r.name === 'deckAct' && a.op === 'stop') current = '';
      if (r.name === 'deckAck') journal = journal.filter((l) => (l.seq as number) > Number(a.seq));
      return { why: current ? 'playing' : 'empty', item: current, block: 0, seconds: 0, duration: 0, held, seq, acked: 0, journal };
    }
    return { ok: true };
  },
};
beforeEach(async () => {
  forgetOnboarding(); await wipeRadio(undefined); adoptNative(native as never, 'test');
  calls = []; at = 1_700_000_000_000; clock.ms = at; seq = 0; journal = []; current = ''; held = [];
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const u = String(input);
    if (u.includes('/publications/front')) return new Response(JSON.stringify({ stories }), { status: 200, headers: { 'content-type': 'application/json' } });
    if (u.includes('/publications/resolve') || u.includes('/publications/')) return new Response(JSON.stringify({ publication: { id: 'p', title: 'Full' }, payload: { revision: 1, text: '# Full\n\nWords of the story.' } }), { status: 200 });   // the shape Go's bundle has: publication.id and payload.revision are the fields story-text anchors on
    return new Response('no desk here', { status: 503 });
  }) as typeof fetch;
});

describe('F1 a launch with a desk that never answers', () => {
  test('the opening plays, then the paper\'s first story: the radio does not wait; the pulse pushes the paper\'s list as the turn\'s candidates', async () => {
    await radioPulse(undefined, native as never);
    at += 3000;
    await radioHold(undefined, native as never);
    const r = await getRadio(undefined, native as never, false);
    const opening = r.rt.store.onAir();
    expect(opening?.kind).toBe('opening'); expect(opening?.text).toContain('Story 1');
    // the opening ends (the deck says so); nothing was written ahead
    expect(r.rt.store.ahead().filter((e) => e.placed_by !== 'phone').length).toBe(0);
    line('ended', opening!.id, { end: 'finished', rendered: true, seconds: 9 }); current = '';
    await r.rt.pump();
    for (let i = 0; i < 10; i++) await new Promise((res) => setTimeout(res, 0));
    const air = r.rt.store.onAir();
    expect(air?.kind).toBe('page'); expect(air?.placed_by).toBe('phone'); expect(air?.source?.ref).toBe('pub:/p/s1');
    const played = calls.filter((c) => c.op === 'deck' && c.name === 'deckPlay').map((c) => String((c.args as { id: string }).id));
    expect(played).toEqual([opening!.id, air!.id]);
    // the paper's list goes to native with the queue snapshot
    await radioPulse(undefined, native as never);
    const set = calls.filter((c) => c.op === 'radioSet' && c.snapshot !== undefined).at(-1) as { candidates?: { route: string; title: string }[] } | undefined;
    expect(set?.candidates?.map((c) => c.route)).toEqual(['/p/s1', '/p/s2', '/p/s3', '/p/s4']);
    expect(set?.candidates?.map((c) => c.title)).toEqual(['Story 1', 'Story 2', 'Story 3', 'Story 4']);
  });
});

describe('F1b the main Play control starts public listening when nothing is held', () => {
  test('Play on a fresh signed-out launch opens the paper from the held front list with no desk ask', async () => {
    setRadioTimeoutsForTest({ settlePendingMs: 0, writerFetchMs: 50, frontWaitMs: 0 });
    await radioPlayPause(undefined, native as never);
    const r = await getRadio(undefined, native as never, false);
    const air = r.rt.store.onAir();
    expect(air?.kind).toBe('opening');
    expect(air?.text).toContain('Story 1');
    expect(r.rt.store.ahead().filter((e) => e.placed_by !== 'phone').length).toBe(0);
  });
});

test('window close pause keeps the current item and the ordered Playing Next queue', async () => {
  const deck = native as never;
  await radioPlayPause(undefined, deck);
  await queueAdd(undefined, deck, 'next', 'story', '/p/s2', 'Story 2', '');
  await queueAdd(undefined, deck, 'next', 'story', '/p/s3', 'Story 3', '');
  const { rt } = await getRadio(undefined, deck, false);
  const air = rt.store.onAir()?.id;
  const ahead = () => rt.store.ahead().map(e => e.id);
  const saved = ahead();
  expect(air).toBeTruthy();
  expect(saved.length).toBeGreaterThanOrEqual(2);
  calls = [];
  await queueAct(undefined, deck, 'pause', '');
  expect(calls.filter(c => c.name === 'deckAct').map(c => c.args?.op)).toEqual(['pause']);
  expect(calls.some(c => c.name === 'deckPlay')).toBe(false);
  expect(rt.store.onAir()?.id).toBe(air);
  expect(ahead()).toEqual(saved);
});

describe('F2 logged-out cursor deepening and persistent seen dedupe', () => {
  test('frontFill canonicalizes routes and respects extraSeen keys', async () => {
    const { frontFill } = await import('./radio-writer.ts');
    const out = frontFill(
      [{ route: '/pub/a', title: 'A' }, { route: 'pub/b/v2', title: 'B' }, { route: '/pub/c', title: 'C' }],
      [],
      3,
      new Set(['pub:/pub/a/v3']),
      new Set(['pub/b']),
    );
    expect(out.map((e) => e.source?.ref)).toEqual(['pub:/pub/c']);
  });

  test('persistent taste file stops repeats after relaunch and learns from skip through radioMove', async () => {
    const files = new Map<string, Uint8Array>();
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;
    const { radioMove } = await import('./radio-bridge.ts');
    const { TASTE_FILE, readTaste, seenRouteSet } = await import('./radio-taste.ts');
    const rich = [
      { title: 'Sports Lead', dek: 'Game.', route: { bare: '/p/sports-1' }, section: 'sports', importance: 9, updated_at: '2026-11-23T11:00:00Z', version_count: 1 },
      { title: 'Science Next', dek: 'Lab.', route: { bare: '/p/sci-1' }, section: 'science', importance: 8, updated_at: '2026-11-23T10:00:00Z', version_count: 1 },
    ];
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = String(input);
      if (u.includes('/publications/front')) return new Response(JSON.stringify({ stories: rich }), { status: 200, headers: { 'content-type': 'application/json' } });
      if (u.includes('/publications/resolve')) return new Response(JSON.stringify({ publication: { id: 'p', title: 'Full' }, payload: { revision: 1, text: '# Full\n\nWords.' } }), { status: 200 });
      return new Response('no desk', { status: 503 });
    }) as typeof fetch;

    await wipeRadio(storage);
    await radioPulse(storage, native as never);
    at += 3000;
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    const opening = r.rt.store.onAir()!;
    line('ended', opening.id, { end: 'finished', rendered: true, seconds: 5 }); current = '';
    await r.rt.pump();
    for (let i = 0; i < 6; i++) await new Promise((res) => setTimeout(res, 0));
    expect(r.rt.store.onAir()?.source?.ref).toBe('pub:/p/sports-1');
    await radioMove(storage, native as never, 'next');
    expect(files.has(TASTE_FILE)).toBe(true);
    const saved = await readTaste(storage);
    expect(seenRouteSet(saved).has('p/sports-1')).toBe(true);
    expect(saved.sections.sports.score).toBeLessThan(0);

    // Real relaunch: reset memory, reboot, and confirm p/sports-1 never replays.
    const { resetRadio, radioWrite } = await import('./radio-bridge.ts');
    resetRadio();
    await radioPulse(storage, native as never);
    at += 3000;
    await radioHold(storage, native as never);
    await radioWrite(storage, native as never);
    const r2 = await getRadio(storage, native as never, false);
    const activeAfterRelaunch = r2.rt.store.sheet.entries
      .filter((e) => e.state === 'ahead' || e.state === 'on_air')
      .map((e) => e.source?.ref ?? '');
    expect(activeAfterRelaunch).not.toContain('pub:/p/sports-1');
    expect(activeAfterRelaunch).toContain('pub:/p/sci-1');
  });
});

describe('F3 multi-page cursor pagination and Magazine deepening', () => {
  test('advances newsCursor across 3 news pages without resetting on repeated front fetches, then deepens into Magazine with 0 repeats', async () => {
    const mk = (id: string, section = 'world', kind = '', updated_at = '2026-11-23T10:00:00Z') => ({
      title: `Story ${id}`,
      dek: `Dek for ${id}.`,
      route: { bare: `/p/${id}` },
      section,
      kind,
      importance: 5,
      updated_at,
      version_count: 1,
    });
    const cursorsSeen: string[] = [];
    const { radioWrite } = await import('./radio-bridge.ts');
    const { canonicalRoute } = await import('./programme-model.ts');
    const { clearFrontCache } = await import('./paper.ts');
    clearFrontCache();

    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = new URL(String(input));
      if (u.pathname.includes('/publications/front')) {
        const cursor = u.searchParams.get('cursor') ?? '';
        const section = u.searchParams.get('section') ?? '';
        cursorsSeen.push(`${section || 'news'}:${cursor || 'page1'}`);
        if (section === 'opinion') {
          return new Response(JSON.stringify({ stories: [mk('mag-1', 'opinion', 'opinion', '2026-11-22T10:00:00Z'), mk('mag-2', 'opinion', 'opinion', '2026-11-22T10:00:00Z'), mk('mag-3', 'opinion', 'opinion', '2026-11-22T10:00:00Z'), mk('mag-4', 'opinion', 'opinion', '2026-11-22T10:00:00Z')] }), { status: 200 });
        }
        if (cursor === '') return new Response(JSON.stringify({ stories: [mk('n1', 'world', '', '2026-11-23T12:00:00Z'), mk('n2', 'world', '', '2026-11-23T11:50:00Z')], next_cursor: 'cur-2' }), { status: 200 });
        if (cursor === 'cur-2') return new Response(JSON.stringify({ stories: [mk('n3', 'world', '', '2026-11-23T11:40:00Z'), mk('n4', 'world', '', '2026-11-23T11:30:00Z')], next_cursor: 'cur-3' }), { status: 200 });
        if (cursor === 'cur-3') return new Response(JSON.stringify({ stories: [mk('n5', 'world', '', '2026-11-23T11:20:00Z'), mk('n6', 'world', '', '2026-11-23T11:10:00Z')] }), { status: 200 });
      }
      if (u.pathname.includes('/publications/resolve')) return new Response(JSON.stringify({ publication: { id: 'p', title: 'Full' }, payload: { revision: 1, text: '# Full\n\nWords.' } }), { status: 200 });
      return new Response('no desk', { status: 503 });
    }) as typeof fetch;

    await wipeRadio(undefined);
    await radioPulse(undefined, native as never);
    at += 3000;
    await radioHold(undefined, native as never);
    const r = await getRadio(undefined, native as never, false);
    const placed: string[] = [];
    const seenEntryIds = new Set<string>();
    for (let round = 0; round < 5; round++) {
      // Simulate page-1 refreshes between writes: newsCursor must NEVER reset back to cur-2.
      await r.fetchFront();
      r.writer.listenerActed();
      await radioWrite(undefined, native as never);
      for (const e of r.rt.store.sheet.entries) {
        const ref = e.source?.ref ?? '';
        if (ref.startsWith('pub:')) {
          if (!seenEntryIds.has(e.id)) {
            seenEntryIds.add(e.id);
            placed.push(canonicalRoute(ref));
          }
          e.state = 'heard';
        }
      }
      r.rt.store.sheet.entries = r.rt.store.sheet.entries.filter((e) => e.state !== 'on_air');
      if (r.rt.store.onAir()) r.rt.director.playingId = undefined;
    }
    expect(cursorsSeen).toContain('news:cur-2');
    expect(cursorsSeen).toContain('news:cur-3');
    expect(cursorsSeen).toContain('opinion:page1');
    expect(cursorsSeen.filter((c) => c === 'news:cur-2').length).toBe(1);
    // Because F3 sets e.state = 'heard' directly (ledger-only sync, zero fabricated taste signals),
    // cold-start parity preserves rankStoriesForRadio order: n1..n6 (newer) before mag-1..mag-4 (older), 0 repeats.
    expect(placed.length).toBe(10);
    expect(new Set(placed).size).toBe(10);
    expect(placed).toEqual(['p/n1', 'p/n2', 'p/n3', 'p/n4', 'p/n5', 'p/n6', 'p/mag-1', 'p/mag-2', 'p/mag-3', 'p/mag-4']);
  });
});

describe('F4 Round-2 durability regressions (B1 read clobber, B2 missed ledger paths, NB1 empty filtered page)', () => {
  const seedTaste300 = () => JSON.stringify({
    v: 1,
    seen: Array.from({ length: 300 }, (_, i) => ({ key: `old/story-${i}`, at: 1_700_000_000_000 - i * 1000, outcome: 'heard' })),
    sections: {}, entities: {}, kinds: {}, shows: {},
    calibration: { total: 0, heard: 0, brierSum: 0 },
  });

  test('B1a refused taste read never overwrites 300 saved entries, and retries cleanly on next mutation', async () => {
    const { TASTE_FILE, readTaste } = await import('./radio-taste.ts');
    const { radioPlayStory, radioMove } = await import('./radio-bridge.ts');
    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(seedTaste300())]]);
    let refuseTaste = true;
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (p === TASTE_FILE && refuseTaste) throw new Error('the answer was let go before this fetch');
          const b = files.get(p);
          if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' });
          return b;
        },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;

    // Preserve seeded TASTE_FILE without wipeRadio deleting it.
    const { resetRadio } = await import('./radio-bridge.ts');
    resetRadio();
    await radioHold(storage, native as never);
    await radioPlayStory(storage, native as never, '/p/new-1', 'New 1');
    await radioMove(storage, native as never, 'next');
    expect((await parseStoredTasteCount(files.get(TASTE_FILE)!))).toBe(300);

    refuseTaste = false;
    await radioHold(storage, native as never);
    const after = await readTaste(storage);
    expect(after.seen.length).toBe(301);
    expect(after.seen.some((s) => s.key === 'p/new-1')).toBe(true);
  });

  test('B1b concurrent play/skip while first taste read is pending never shrinks 300 entries to 1', async () => {
    const { TASTE_FILE, readTaste } = await import('./radio-taste.ts');
    const { radioPlayStory, radioMove, resetRadio } = await import('./radio-bridge.ts');
    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(seedTaste300())]]);
    let releaseRead!: () => void;
    let gateReads = true;
    const readGate = new Promise<void>((r) => { releaseRead = r; });
    let tasteReadStarted = false;
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (p === TASTE_FILE && gateReads) {
            tasteReadStarted = true;
            await readGate;
          }
          const b = files.get(p);
          if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' });
          return b;
        },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;

    resetRadio();
    const holdP = radioHold(storage, native as never);
    for (let i = 0; i < 10 && !tasteReadStarted; i++) await new Promise((r) => setTimeout(r, 0));
    expect(tasteReadStarted).toBe(true);
    const playP = radioPlayStory(storage, native as never, '/p/race-1', 'Race 1');
    const skipP = radioMove(storage, native as never, 'next');
    await new Promise((r) => setTimeout(r, 5));
    expect(parseStoredTasteCount(files.get(TASTE_FILE)!)).toBe(300);

    gateReads = false;
    releaseRead();
    await Promise.all([holdP, playP, skipP]);
    const after = await readTaste(storage);
    expect(after.seen.length).toBe(301);
    expect(after.seen.some((s) => s.key === 'p/race-1')).toBe(true);
  });

  test('B2 playNow cut and relaunch journal finish both land in the seen ledger', async () => {
    const { TASTE_FILE, readTaste, seenRouteSet } = await import('./radio-taste.ts');
    const { radioPlayStory, resetRadio } = await import('./radio-bridge.ts');
    const files = new Map<string, Uint8Array>();
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;

    await wipeRadio(storage);
    await radioPlayStory(storage, native as never, '/p/s1', 'S1');
    await radioPlayStory(storage, native as never, '/p/s2', 'S2');
    const r1 = await getRadio(storage, native as never, false);
    const s2Id = r1.rt.store.onAir()!.id;
    expect(seenRouteSet(await readTaste(storage)).has('p/s1')).toBe(true);

    // Ensure sheet save completes before simulated kill/relaunch.
    await new Promise((res) => setTimeout(res, 10));
    resetRadio();
    line('ended', s2Id, { end: 'finished', rendered: true, seconds: 40 });
    current = '';
    await radioHold(storage, native as never);
    const saved = await readTaste(storage);
    expect(seenRouteSet(saved).has('p/s1')).toBe(true);
    expect(seenRouteSet(saved).has('p/s2')).toBe(true);
    expect(files.has(TASTE_FILE)).toBe(true);
  });

  test('NB1 empty filtered page with next_cursor still advances instead of exhausting early', async () => {
    const mk = (id: string) => ({
      title: `Story ${id}`,
      dek: `Dek for ${id}.`,
      route: { bare: `/p/${id}` },
      section: 'world',
      importance: 5,
      updated_at: '2026-11-23T12:00:00Z',
      version_count: 1,
    });
    const { radioWrite } = await import('./radio-bridge.ts');
    const { clearFrontCache } = await import('./paper.ts');
    clearFrontCache();
    const cursors: string[] = [];
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = new URL(String(input));
      if (u.pathname.includes('/publications/front')) {
        const cursor = u.searchParams.get('cursor') ?? '';
        const section = u.searchParams.get('section') ?? '';
        cursors.push(`${section || 'news'}:${cursor || 'page1'}`);
        if (section === 'opinion') return new Response(JSON.stringify({ stories: [] }), { status: 200 });
        if (cursor === '') return new Response(JSON.stringify({ stories: [mk('a1')], next_cursor: 'empty-mid' }), { status: 200 });
        if (cursor === 'empty-mid') return new Response(JSON.stringify({ stories: [], next_cursor: 'after-empty' }), { status: 200 });
        if (cursor === 'after-empty') return new Response(JSON.stringify({ stories: [mk('a2'), mk('a3'), mk('a4')] }), { status: 200 });
      }
      if (u.pathname.includes('/publications/resolve')) return new Response(JSON.stringify({ publication: { id: 'p', title: 'Full' }, payload: { revision: 1, text: '# Full\n\nWords.' } }), { status: 200 });
      return new Response('no desk', { status: 503 });
    }) as typeof fetch;

    await wipeRadio(undefined);
    await radioPulse(undefined, native as never);
    at += 3000;
    await radioHold(undefined, native as never);
    await radioWrite(undefined, native as never);
    const r = await getRadio(undefined, native as never, false);
    expect(cursors).toContain('news:empty-mid');
    expect(cursors).toContain('news:after-empty');
    const refs = r.rt.store.sheet.entries.map((e) => e.source?.ref).filter((x): x is string => Boolean(x));
    expect(refs).toEqual(['pub:/p/a1', 'pub:/p/a2', 'pub:/p/a3', 'pub:/p/a4']);
  });
});

describe('F5 Round-3 regressions (B1 relaunch idempotence, B2 single count + late skip + voice turnOps, NB1 first-session survey)', () => {
  const memStore = () => {
    const files = new Map<string, Uint8Array>();
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;
    return { files, storage };
  };

  test('B1 relaunching 5 times with no listening leaves calibration and scores strictly unchanged', async () => {
    const { readTaste } = await import('./radio-taste.ts');
    const { resetRadio } = await import('./radio-bridge.ts');
    const { paperStory } = await import('./runsheet-entries.ts');
    const { storage } = memStore();

    await wipeRadio(storage);
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    await r.fetchFront();
    const s1 = paperStory('/p/s1', 'Story 1');
    r.rt.play(s1);
    await r.rt.pump({ freshFacts: true });
    line('ended', s1.id, { end: 'finished', rendered: true, seconds: 40 });
    current = '';
    await radioHold(storage, native as never);

    const baseline = await readTaste(storage);
    expect(baseline.calibration.total).toBe(1);
    expect(baseline.calibration.heard).toBe(1);
    expect(baseline.seen.length).toBe(1);
    const worldScore = baseline.sections.world.score;
    const newsScore = baseline.kinds.news.score;

    for (let i = 0; i < 5; i++) {
      resetRadio();
      await radioHold(storage, native as never);
      const after = await readTaste(storage);
      expect(after.calibration.total).toBe(1);
      expect(after.calibration.heard).toBe(1);
      expect(after.seen.length).toBe(1);
      expect(after.sections.world.score).toBe(worldScore);
      expect(after.kinds.news.score).toBe(newsScore);
    }
  });

  test('B2 single count with empty ahead: late skip scores once at -0.35 and single heard scores once', async () => {
    const { readTaste } = await import('./radio-taste.ts');
    const { radioMove } = await import('./radio-bridge.ts');
    const { paperStory } = await import('./runsheet-entries.ts');
    const { storage } = memStore();
    const lateNative = {
      available: true,
      later: async (r: Call) => {
        calls.push(r);
        if (r.op === 'radioFacts') return { at, ready: true, turnOpen: false, position: { block: 0, seconds: 35 }, wants: false, foreground: true, inbox: [] };
        if (r.op === 'deck') {
          const a = r.args ?? {};
          if (r.name === 'deckPlay') { current = String(a.id); line('started', current); }
          if (r.name === 'deckAct' && a.op === 'stop') current = '';
          if (r.name === 'deckAck') journal = journal.filter((l) => (l.seq as number) > Number(a.seq));
          return { why: current ? 'playing' : 'empty', item: current, block: 0, seconds: current ? 35 : 0, duration: 120, held, seq, acked: 0, journal };
        }
        return { ok: true };
      },
    };

    adoptNative(lateNative as never, 'test');
    await wipeRadio(storage);
    await radioHold(storage, lateNative as never);
    const r = await getRadio(storage, lateNative as never, false);
    await r.fetchFront();
    const s1 = paperStory('/p/s1', 'Story 1');
    r.rt.play(s1);
    await r.rt.pump({ freshFacts: true });
    expect(r.rt.store.ahead().length).toBe(0);
    await radioMove(storage, lateNative as never, 'next');

    const skippedTaste = await readTaste(storage);
    expect(skippedTaste.calibration.total).toBe(1);
    expect(skippedTaste.calibration.heard).toBe(0);
    expect(skippedTaste.sections.world.neg).toBe(1);
    expect(skippedTaste.sections.world.score).toBeCloseTo(-0.35, 6);

    adoptNative(native as never, 'test');
    await wipeRadio(storage);
    await radioHold(storage, native as never);
    const r2 = await getRadio(storage, native as never, false);
    await r2.fetchFront();
    const s2 = paperStory('/p/s2', 'Story 2');
    r2.rt.play(s2);
    await r2.rt.pump({ freshFacts: true });
    expect(r2.rt.store.ahead().length).toBe(0);
    line('ended', s2.id, { end: 'finished', rendered: true, seconds: 40 });
    current = '';
    await radioHold(storage, native as never);

    const heardTaste = await readTaste(storage);
    expect(heardTaste.calibration.total).toBe(1);
    expect(heardTaste.calibration.heard).toBe(1);
  });

  test('B2/NB2 voice turnOps skip uses pre-op airReport and clear records cleared (-0.2) instead of removed (-0.8)', async () => {
    const { readTaste } = await import('./radio-taste.ts');
    const { paperStory } = await import('./runsheet-entries.ts');
    const { resetTurnLog } = await import('./voice-queue.ts');
    const { storage } = memStore();
    resetTurnLog();
    const inboxQueue: string[] = [];
    const voiceNative = {
      available: true,
      later: async (r: Call) => {
        calls.push(r);
        if (r.op === 'radioFacts') {
          const out = inboxQueue.splice(0);
          return { at, ready: true, turnOpen: false, position: { block: 0, seconds: 35 }, wants: false, foreground: true, inbox: out };
        }
        if (r.op === 'deck') {
          const a = r.args ?? {};
          if (r.name === 'deckPlay') { current = String(a.id); line('started', current); }
          if (r.name === 'deckAct' && a.op === 'stop') current = '';
          if (r.name === 'deckAck') journal = journal.filter((l) => (l.seq as number) > Number(a.seq));
          return { why: current ? 'playing' : 'empty', item: current, block: 0, seconds: current ? 35 : 0, duration: 120, held, seq, acked: 0, journal };
        }
        return { ok: true };
      },
    };

    adoptNative(voiceNative as never, 'test');
    await wipeRadio(storage);
    await radioHold(storage, voiceNative as never);
    const r = await getRadio(storage, voiceNative as never, false);
    await r.fetchFront();
    const s1 = paperStory('/p/s1', 'Story 1');
    const s2 = paperStory('/p/s2', 'Story 2');
    const s3 = paperStory('/p/s3', 'Story 3');
    r.rt.play(s1);
    r.rt.queue(s2);
    r.rt.queue(s3);
    await r.rt.pump({ freshFacts: true });

    inboxQueue.push(JSON.stringify({ verb: 'turnOps', json: JSON.stringify({ turn_id: 'turn-skip-1', base_version: r.rt.store.sheet.version, ops: [{ op: 'skip', id: s1.id }] }) }));
    await radioHold(storage, voiceNative as never);
    const afterSkip = await readTaste(storage);
    expect(afterSkip.calibration.total).toBe(1);
    expect(afterSkip.sections.world.neg).toBe(1);
    expect(afterSkip.sections.world.score).toBeCloseTo(-0.35, 6);

    expect(r.rt.store.ahead().length).toBe(1);
    inboxQueue.push(JSON.stringify({ verb: 'turnOps', json: JSON.stringify({ turn_id: 'turn-clear-1', base_version: r.rt.store.sheet.version, ops: [{ op: 'clear' }] }) }));
    await radioHold(storage, voiceNative as never);
    const afterClear = await readTaste(storage);
    expect(afterClear.calibration.total).toBe(1);
    // s2 promoted on air after s1 skip; the remaining cleared ahead entry s3 (-0.2) drops world from -0.35 to -0.55 (not -1.15 from -0.8 removed).
    expect(afterClear.sections.world.score).toBeCloseTo(-0.55, 6);
  });

  test('NB1 survey picks saved after first boot apply in the same session without relaunch', async () => {
    const { surveyAct, wipeSurvey } = await import('./onboarding-survey.ts');
    const { storage } = memStore();
    await wipeSurvey(storage);
    await wipeRadio(storage);
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    expect(r.surveyPicks).toEqual([]);

    await surveyAct('set', 'World', '0', 'World', storage);
    await radioHold(storage, native as never);
    expect(r.surveyPicks).toEqual([{ label: 'World', level: 0 }]);
  });
});

describe('F6 Seat 1 Codex RED regressions (B1-B6 + concurrency)', () => {
  const memStore = () => {
    const files = new Map<string, Uint8Array>();
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;
    return { files, storage };
  };

  test('B1 refused ledger read defers automatic placement until recovered, then skips seen routes', async () => {
    const { TASTE_FILE } = await import('./radio-taste.ts');
    const { radioWrite, resetRadio } = await import('./radio-bridge.ts');
    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(JSON.stringify({
      v: 1,
      seen: [{ key: 'p/s1', at: 1_700_000_000_000, outcome: 'heard' }],
      sections: {}, entities: {}, kinds: {}, shows: {},
      calibration: { total: 0, heard: 0, brierSum: 0 },
    }))]]);
    let failTaste = true;
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (p === TASTE_FILE && failTaste) throw Object.assign(new Error('EIO'), { code: 'EIO' });
          const b = files.get(p);
          if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' });
          return b;
        },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;

    resetRadio();
    await radioHold(storage, native as never);
    await radioWrite(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    expect(r.rt.store.sheet.entries.filter((e) => (e.source?.ref ?? '').startsWith('pub:'))).toEqual([]);

    failTaste = false;
    at += 15_000;
    clock.ms = at;
    await radioHold(storage, native as never);
    await radioWrite(storage, native as never);
    const refs = r.rt.store.sheet.entries.map((e) => e.source?.ref).filter((x): x is string => Boolean(x));
    expect(refs).not.toContain('pub:/p/s1');
    expect(refs).toEqual(['pub:/p/s2', 'pub:/p/s3', 'pub:/p/s4']);
  });

  test('B2 offline listening avoids desk errors and rechecks canonical routes before each offline placement', async () => {
    const { Writer } = await import('./radio-writer.ts');
    const { RadioRuntime } = await import('./radio-runtime.ts');
    const { heldStory, paperStory } = await import('./runsheet-entries.ts');
    let releaseOffline!: () => void;
    const offlineGate = new Promise<void>((res) => { releaseOffline = res; });
    const deck = {
      state: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      play: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      enqueue: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      act: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      ack: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      wipe: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
    };
    const rt = new RadioRuntime({ deck, now: () => new Date(at) });
    const writer = new Writer({
      rt,
      mode: async () => 'listening',
      front: async () => { throw new Error('offline'); },
      texts: async () => ({}),
      takes: async () => ({ takes: [], kept: { kept: [] } }),
      edition: async () => '',
      post: async () => { throw new Error('must not post'); },
      now: () => new Date(at),
      tz: () => 'UTC',
      requestId: () => 'r1',
      generation: () => 0,
      offlineFill: async () => {
        await offlineGate;
        return [heldStory('off-1', 'S1', 'Words.', '/p/s1'), heldStory('off-2', 'S2', 'Words.', '/p/s2')];
      },
    });
    writer.open();
    await new Promise((r) => setTimeout(r, 5));
    // Simulate concurrent placement of /p/s1 while offlineFill is awaiting storage.
    rt.store.place(paperStory('/p/s1', 'S1', 'phone'), 'end');
    releaseOffline();
    await writer.settle();
    const refs = rt.store.sheet.entries.map((e) => e.source?.ref).filter((x): x is string => Boolean(x));
    expect(refs).toEqual(['pub:/p/s1', '/p/s2']);
    expect(writer.notice).toBe('');
  });

  test('B3 pagination keeps morePending true across fetch budget even at clock === 0 and finishes on next write', async () => {
    const { TASTE_FILE } = await import('./radio-taste.ts');
    const { radioWrite, resetRadio } = await import('./radio-bridge.ts');
    const { clearFrontCache } = await import('./paper.ts');
    clearFrontCache();
    const mk = (id: string) => ({
      title: `Story ${id}`,
      dek: `Dek ${id}.`,
      route: { bare: `/p/${id}` },
      section: 'world',
      importance: 5,
      updated_at: '2026-11-23T12:00:00Z',
      version_count: 1,
    });
    const seen = Array.from({ length: 600 }, (_, i) => ({ key: `p/s${i}`, at: 1_700_000_000_000 - i, outcome: 'heard' }));
    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(JSON.stringify({
      v: 1, seen, sections: {}, entities: {}, kinds: {}, shows: {},
      calibration: { total: 0, heard: 0, brierSum: 0 },
    }))]]);
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;
    const zeroClockNative = {
      available: true,
      later: async (r: Call) => {
        if (r.op === 'radioFacts') return { at: 0, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, foreground: true, inbox: [] };
        if (r.op === 'deck') return { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] };
        return { ok: true };
      },
    };
    const requestedCursors: string[] = [];
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = new URL(String(input));
      if (u.pathname.includes('/publications/front')) {
        const cursor = u.searchParams.get('cursor') ?? '';
        requestedCursors.push(cursor || 'page1');
        const start = cursor === '' ? 0 : Number(cursor);
        const batch = Array.from({ length: 100 }, (_, i) => mk(`s${start + i}`));
        const next_cursor = start < 600 ? String(start + 100) : undefined;
        return new Response(JSON.stringify({ stories: batch, ...(next_cursor ? { next_cursor } : {}) }), { status: 200 });
      }
      if (u.pathname.includes('/publications/resolve')) return new Response(JSON.stringify({ publication: { id: 'p', title: 'Full' }, payload: { revision: 1, text: '# Full\n\nWords.' } }), { status: 200 });
      return new Response('no desk', { status: 503 });
    }) as typeof fetch;

    adoptNative(zeroClockNative as never, 'test');
    clock.ms = 0;
    resetRadio();
    await radioHold(storage, zeroClockNative as never);
    await radioWrite(storage, zeroClockNative as never);
    const r = await getRadio(storage, zeroClockNative as never, false);
    expect(r.archive.morePending).toBe(true);
    expect(r.writer.dry).toBe(false);
    expect(r.writer.wouldAsk()).toBe(true);

    await radioWrite(storage, zeroClockNative as never);
    expect(requestedCursors).toContain('600');
    const refs = r.rt.store.sheet.entries.map((e) => e.source?.ref).filter((x): x is string => Boolean(x));
    expect(refs).toEqual(Array.from({length: 8}, (_,i) => 'pub:/p/s' + (600+i)));
  });

  test('B4 explicit Technology: skip is never contradicted by tech_ai queues or completions in notebook carry', async () => {
    const { TASTE_FILE, freshTaste, recordSignal, writeTaste } = await import('./radio-taste.ts');
    const { surveyAct, wipeSurvey } = await import('./onboarding-survey.ts');
    const { readSnapshot, buildStateCarryText } = await import('./state-carry.ts');
    const { storage, files } = memStore();
    await wipeSurvey(storage);
    await surveyAct('set', 'Technology', '0', 'Technology', storage);
    let t = freshTaste();
    t = recordSignal(t, { kind: 'queued', meta: { key: 'p/t1', section: 'tech_ai' }, now: at });
    t = recordSignal(t, { kind: 'queued', meta: { key: 'p/t2', section: 'tech_ai' }, now: at });
    await writeTaste(0, storage, t);
    const textQueued = buildStateCarryText(await readSnapshot(storage));
    expect(textQueued).toContain('- Technology: skip');
    expect(textQueued).not.toContain('Techai');
    expect(textQueued.match(/Technology:/g)?.length).toBe(1);

    t = recordSignal(t, { kind: 'heard', meta: { key: 'p/t1', section: 'tech_ai' }, now: at });
    t = recordSignal(t, { kind: 'heard', meta: { key: 'p/t2', section: 'tech_ai' }, now: at });
    files.set(TASTE_FILE, new TextEncoder().encode(JSON.stringify(t)));
    const textHeard = buildStateCarryText(await readSnapshot(storage));
    expect(textHeard).toContain('- Technology: skip');
    expect(textHeard).not.toContain('Techai');
    expect(textHeard.match(/Technology:/g)?.length).toBe(1);
  });

  test('B5 voice turnOps batch ignores refused remove after clear and scores two skips in one batch', async () => {
    const { readTaste } = await import('./radio-taste.ts');
    const { paperStory } = await import('./runsheet-entries.ts');
    const { resetTurnLog } = await import('./voice-queue.ts');
    const { storage } = memStore();
    resetTurnLog();
    const inboxQueue: string[] = [];
    const voiceNative = {
      available: true,
      later: async (r: Call) => {
        if (r.op === 'radioFacts') return { at, ready: true, turnOpen: false, position: { block: 0, seconds: 35 }, wants: false, foreground: true, inbox: inboxQueue.splice(0) };
        if (r.op === 'deck') {
          const a = r.args ?? {};
          if (r.name === 'deckPlay') { current = String(a.id); line('started', current); }
          if (r.name === 'deckAct' && a.op === 'stop') current = '';
          if (r.name === 'deckAck') journal = journal.filter((l) => (l.seq as number) > Number(a.seq));
          return { why: current ? 'playing' : 'empty', item: current, block: 0, seconds: current ? 35 : 0, duration: 120, held, seq, acked: 0, journal };
        }
        return { ok: true };
      },
    };
    adoptNative(voiceNative as never, 'test');
    await wipeRadio(storage);
    await radioHold(storage, voiceNative as never);
    const r = await getRadio(storage, voiceNative as never, false);
    await r.fetchFront();
    const s1 = paperStory('/p/s1', 'S1');
    const s2 = paperStory('/p/s2', 'S2');
    const s3 = paperStory('/p/s3', 'S3');
    const s4 = paperStory('/p/s4', 'S4');
    r.rt.play(s1);
    r.rt.queue(s2);
    r.rt.queue(s3);
    r.rt.queue(s4);
    await r.rt.pump({ freshFacts: true });

    inboxQueue.push(JSON.stringify({
      verb: 'turnOps',
      json: JSON.stringify({ turn_id: 't-mix', base_version: r.rt.store.sheet.version, ops: [{ op: 'clear' }, { op: 'remove', id: s2.id }] }),
    }));
    await radioHold(storage, voiceNative as never);
    const afterClear = await readTaste(storage);
    // 3 cleared ahead stories (-0.2 each = -0.6), refused remove ignored.
    expect(afterClear.sections.world.score).toBeCloseTo(-0.6, 6);

    r.rt.queue(s2);
    await r.rt.pump({ freshFacts: true });
    inboxQueue.push(JSON.stringify({
      verb: 'turnOps',
      json: JSON.stringify({ turn_id: 't-skip2', base_version: r.rt.store.sheet.version, ops: [{ op: 'skip' }, { op: 'skip' }] }),
    }));
    await radioHold(storage, voiceNative as never);
    const afterSkip2 = await readTaste(storage);
    expect(afterSkip2.calibration.total).toBe(2);
  });

  test('B6 Brier calibration settles the original pre-start forecast instead of drifted mid-playback taste', async () => {
    const { readTaste } = await import('./radio-taste.ts');
    const { queueAdd } = await import('./radio-bridge.ts');
    const { paperStory } = await import('./runsheet-entries.ts');
    const { storage } = memStore();
    await wipeRadio(storage);
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    await r.fetchFront();
    const s1 = paperStory('/p/s1', 'Story 1');
    r.rt.play(s1);
    await r.rt.pump({ freshFacts: true });
    // Queue another world story during playback (drifts world score up).
    await queueAdd(storage, native as never, 'queued', 'story', '/p/s2', 'Story 2', '');
    line('ended', s1.id, { end: 'finished', rendered: true, seconds: 40 });
    current = '';
    await radioHold(storage, native as never);
    const saved = await readTaste(storage);
    expect(saved.calibration.total).toBe(1);
    expect(saved.calibration.heard).toBe(1);
    expect(saved.calibration.brierSum).toBeCloseTo(0.25, 6);
  });

  test('NB stale survey read completion never reverts newer picks, and concurrent flushes serialize writes', async () => {
    const { SURVEY_FILE, surveyAct, wipeSurvey } = await import('./onboarding-survey.ts');
    const { TASTE_FILE, readTaste } = await import('./radio-taste.ts');
    const { radioPlayStory, radioMove } = await import('./radio-bridge.ts');
    const files = new Map<string, Uint8Array>();
    let holdSurveyRead = false;
    let releaseSurveyRead!: () => void;
    const surveyGate = new Promise<void>((res) => { releaseSurveyRead = res; });
    let holdTasteWrite = false;
    let releaseTasteWrite!: () => void;
    const tasteWriteGate = new Promise<void>((res) => { releaseTasteWrite = res; });
    let inFlightWrites = 0;
    let maxConcurrentWrites = 0;
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (p === SURVEY_FILE && holdSurveyRead) {
            holdSurveyRead = false;
            const snap = files.get(p);
            await surveyGate;
            if (!snap) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' });
            return snap;
          }
          const b = files.get(p);
          if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' });
          return b;
        },
        atomicWriteFile: async (p: string, b: Uint8Array) => {
          if (p === TASTE_FILE) {
            inFlightWrites += 1;
            maxConcurrentWrites = Math.max(maxConcurrentWrites, inFlightWrites);
            try {
              if (holdTasteWrite) { holdTasteWrite = false; await tasteWriteGate; }
              files.set(p, b);
            } finally {
              inFlightWrites -= 1;
            }
            return;
          }
          files.set(p, b);
        },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;

    await wipeSurvey(storage);
    await wipeRadio(storage);
    await surveyAct('set', 'World', '3', 'World', storage);
    holdSurveyRead = true;
    const staleHold = radioHold(storage, native as never);
    await new Promise((res) => setTimeout(res, 5));
    await surveyAct('set', 'World', '0', 'World', storage);
    releaseSurveyRead();
    await staleHold;
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    expect(r.surveyPicks).toEqual([{ label: 'World', level: 0 }]);

    holdTasteWrite = true;
    const p1 = radioPlayStory(storage, native as never, '/p/s1', 'S1');
    await new Promise((res) => setTimeout(res, 5));
    const p2 = radioMove(storage, native as never, 'next');
    await new Promise((res) => setTimeout(res, 5));
    releaseTasteWrite();
    await Promise.all([p1, p2]);
    expect(maxConcurrentWrites).toBe(1);
    const finalTaste = await readTaste(storage);
    expect(finalTaste.seen.some((s) => s.key === 'p/s1')).toBe(true);
    expect(finalTaste.kinds.news.pos).toBe(1);
    expect(finalTaste.kinds.news.neg).toBe(1);
  });

  test('permanent EIO backs off taste reads and writer asks, allows slow pulse, and recovers immediately when readable', async () => {
    const { TASTE_FILE } = await import('./radio-taste.ts');
    const { radioWrite, resetRadio } = await import('./radio-bridge.ts');
    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(JSON.stringify({
      v: 1, seen: [{ key: 'p/s1', at: 1_700_000_000_000, outcome: 'heard' }],
      sections: {}, entities: {}, kinds: {}, shows: {}, calibration: { total: 0, heard: 0, brierSum: 0 },
    }))]]);
    let failTaste = true;
    let tasteReads = 0;
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (p === TASTE_FILE) {
            tasteReads += 1;
            if (failTaste) throw Object.assign(new Error('EIO'), { code: 'EIO' });
          }
          const b = files.get(p);
          if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' });
          return b;
        },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;
    let zCur = '';
    const zeroNative = {
      available: true,
      later: async (r: Call) => {
        if (r.op === 'radioFacts') return { at: 0, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, foreground: false, inbox: [] };
        if (r.op === 'deck') {
          const a = r.args ?? {};
          if (r.name === 'deckPlay') zCur = String(a.id);
          if (r.name === 'deckAct' && a.op === 'stop') zCur = '';
          return { why: zCur ? 'playing' : 'empty', item: zCur, block: 0, seconds: 0, duration: 0, held, seq, acked: 0, journal: [] };
        }
        return { ok: true };
      },
    };

    adoptNative(zeroNative as never, 'test');
    clock.ms = 0;
    resetRadio();
    await radioHold(storage, zeroNative as never);
    await radioWrite(storage, zeroNative as never);
    const r = await getRadio(storage, zeroNative as never, false);
    expect(r.writer.wouldAsk()).toBe(false);

    let sawSlow = false;
    let writesDue = 0;
    for (let i = 0; i < 200; i++) {
      const p = await radioPulse(storage, zeroNative as never);
      if (p.slow) sawSlow = true;
      if (p.write) { writesDue += 1; await radioWrite(storage, zeroNative as never); }
      if (p.hold) await radioHold(storage, zeroNative as never);
    }
    expect(tasteReads).toBe(5);
    expect(r.writer.asks.length).toBe(1);
    expect(writesDue).toBeLessThanOrEqual(2);
    expect(sawSlow).toBe(true);

    failTaste = false;
    const { radioMove } = await import('./radio-bridge.ts');
    await radioMove(storage, zeroNative as never, 'next');
    expect(r.tasteLoaded).toBe(true);
    expect(r.writer.wouldAsk()).toBe(true);
  });

  test('2500-story archive self-merge and refresh stay linear (< 200 ms)', async () => {
    const { TASTE_FILE } = await import('./radio-taste.ts');
    const { radioWrite, resetRadio } = await import('./radio-bridge.ts');
    const { clearFrontCache } = await import('./paper.ts');
    clearFrontCache();
    const mk = (id: string) => ({
      title: `Story ${id}`, dek: `Dek ${id}.`, route: { bare: `/p/${id}` },
      section: 'world', importance: 5, updated_at: '2026-11-23T12:00:00Z', version_count: 1,
    });
    const seen = Array.from({ length: 2000 }, (_, i) => ({ key: `p/s${i}`, at: 1_700_000_000_000 - i, outcome: 'heard' }));
    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(JSON.stringify({
      v: 1, seen, sections: {}, entities: {}, kinds: {}, shows: {}, calibration: { total: 0, heard: 0, brierSum: 0 },
    }))]]);
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;
    const big = Array.from({ length: 2500 }, (_, i) => mk(`s${i}`));
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = new URL(String(input));
      if (u.pathname.includes('/publications/front')) return new Response(JSON.stringify({ stories: big }), { status: 200 });
      if (u.pathname.includes('/publications/resolve')) return new Response(JSON.stringify({ publication: { id: 'p', title: 'Full' }, payload: { revision: 1, text: '# Full\n\nWords.' } }), { status: 200 });
      return new Response('no desk', { status: 503 });
    }) as typeof fetch;

    resetRadio();
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    const t0 = performance.now();
    await r.fetchFront();
    await r.fetchFront();
    const elapsed = performance.now() - t0;
    expect(r.archive.stories.length).toBe(2500);
    expect(elapsed).toBeLessThan(200);
    await radioWrite(storage, native as never);
  });

  test('offline listening contains offlineFill errors and playNow cut clears stale forecast', async () => {
    const { Writer } = await import('./radio-writer.ts');
    const { RadioRuntime } = await import('./radio-runtime.ts');
    const { paperStory } = await import('./runsheet-entries.ts');
    const deck = {
      state: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      play: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      enqueue: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      act: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      ack: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
      wipe: async () => ({ why: 'empty' as const, item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] }),
    };
    const rt = new RadioRuntime({ deck, now: () => new Date(at) });
    const writer = new Writer({
      rt,
      mode: async () => 'listening',
      front: async () => { throw new Error('offline'); },
      texts: async () => ({}),
      takes: async () => ({ takes: [], kept: { kept: [] } }),
      edition: async () => '',
      post: async () => { throw new Error('must not post'); },
      now: () => new Date(at),
      tz: () => 'UTC',
      requestId: () => 'r-off-err',
      generation: () => 0,
      offlineFill: async () => { throw new Error('content store unavailable'); },
    });
    writer.open();
    await writer.settle();
    expect(writer.notice).toBe('');
    expect(writer.dry).toBe(true);

    const { storage } = memStore();
    await wipeRadio(storage);
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    await r.fetchFront();
    const s1 = paperStory('/p/s1', 'S1');
    const s2 = paperStory('/p/s2', 'S2');
    r.rt.play(s1);
    await r.rt.pump({ freshFacts: true });
    expect(r.forecasts.has(s1.id)).toBe(true);
    r.rt.play(s2);
    await r.rt.pump({ freshFacts: true });
    await radioHold(storage, native as never);
    expect(r.forecasts.has(s1.id)).toBe(false);
  });

  test('holdInner awaits pump when tasteLoaded flips false -> true and calls nothing after resolving', async () => {
    const { TASTE_FILE } = await import('./radio-taste.ts');
    const { resetRadio } = await import('./radio-bridge.ts');
    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(JSON.stringify({
      v: 1, seen: [], sections: {}, entities: {}, kinds: {}, shows: {}, calibration: { total: 0, heard: 0, brierSum: 0 },
    }))]]);
    let failTaste = true;
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (p === TASTE_FILE && failTaste) throw Object.assign(new Error('EIO'), { code: 'EIO' });
          const b = files.get(p);
          if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' });
          return b;
        },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;

    let trackDuring = false;
    let trackAfter = false;
    const duringCalls: string[] = [];
    const afterCalls: string[] = [];
    const trackedNative = {
      available: true,
      later: async (req: Call) => {
        if (trackDuring && req.op === 'deck') duringCalls.push(`deck:${String(req.name)}`);
        if (trackAfter && req.op === 'deck') afterCalls.push(`deck:${String(req.name)}`);
        return native.later(req);
      },
    };
    const origFetch = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      if (trackDuring) duringCalls.push(`fetch:${new URL(String(input)).pathname}`);
      if (trackAfter) afterCalls.push(`fetch:${new URL(String(input)).pathname}`);
      return origFetch(input, init);
    }) as typeof fetch;

    adoptNative(trackedNative as never, 'test');
    resetRadio();
    await radioHold(storage, trackedNative as never);
    const r = await getRadio(storage, trackedNative as never, false);
    expect(r.tasteLoaded).toBe(false);
    // Simulate finished opening with an empty sheet and director wanting playback so holdInner must enter advanceIfIdle + pump.
    r.started = true;
    r.rt.store.sheet.entries = [];
    (r.rt.director as unknown as { playingId?: string }).playingId = undefined;
    current = '';
    journal = [];
    r.rt.director.wants = true;
    expect(r.rt.store.onAir()).toBeUndefined();
    expect(r.rt.director.wants).toBe(true);
    expect(r.started).toBe(true);
    expect(r.tasteLoaded).toBe(false);

    failTaste = false;
    clock.ms += 60_000;
    at = clock.ms;
    trackDuring = true;
    trackAfter = false;
    await radioHold(storage, trackedNative as never);
    trackDuring = false;
    trackAfter = true;
    await new Promise((res) => setTimeout(res, 25));

    expect(r.tasteLoaded).toBe(true);
    expect(duringCalls).toContain('deck:deckPlay');
    expect(r.rt.store.onAir()).toBeDefined();
    expect(afterCalls).toEqual([]);
  });

  test('offlineFill skips seen stories beyond default limit 5 and returns unseen cached stories #6..#13', async () => {
    const { Database } = await import('bun:sqlite');
    const { contentStore, forgetContent, localStories } = await import('./content-run.ts');
    const { TASTE_FILE } = await import('./radio-taste.ts');
    const { radioWrite, resetRadio } = await import('./radio-bridge.ts');
    const { clearFrontCache } = await import('./paper.ts');
    clearFrontCache();
    await forgetContent();

    const body4k = 'x'.repeat(4096);
    const many = Array.from({ length: 600 }, (_, i) => ({
      id: `m${i}`, kind: 'story' as const, title: `Many ${i}`, text: body4k,
      date: 1_700_000_600_000 - i * 1000, address: `/p/m${i}`, source: 'paper', version: '1', pinned: false, syncedAt: 1_700_000_600_000, meta: {},
    }));
    const bigSkip = new Set(Array.from({ length: 500 }, (_, i) => `/p/m${i}`));
    const filtered = localStories(many, { told: [], held: new Set(), skip: (addr) => bigSkip.has(addr) });
    expect(filtered.map((s) => s.title)).toEqual(['Many 500', 'Many 501', 'Many 502', 'Many 503', 'Many 504']);

    const rawDb = new Database(':memory:');
    const db = {
      execute: async (sql: string, p: unknown[] = []) => { rawDb.run(sql, p as never); return {}; },
      query: async (sql: string, p: unknown[] = []) => ({ rows: rawDb.query(sql).values(...(p as never[])) as unknown[][] }),
      close: async () => rawDb.close(),
    };
    const seen = Array.from({ length: 5 }, (_, i) => ({ key: `p/c${i}`, at: 1_700_000_000_000 - i, outcome: 'heard' }));
    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(JSON.stringify({
      v: 1, seen, sections: {}, entities: {}, kinds: {}, shows: {}, calibration: { total: 0, heard: 0, brierSum: 0 },
    }))]]);
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
      sqlite: { open: async () => db },
    } as never;

    const cs = (await contentStore(storage))!;
    for (let i = 0; i < 13; i++) {
      await cs.put({
        id: `c${i}`,
        kind: 'story',
        title: `Cached ${i}`,
        text: `Body text for cached story ${i}.`,
        date: 1_700_000_010_000 - i * 1000,
        address: `/p/c${i}`,
        source: 'paper',
        version: '1',
        pinned: false,
        syncedAt: 1_700_000_010_000,
        meta: {},
      });
    }

    globalThis.fetch = (async () => new Response('offline', { status: 503 })) as typeof fetch;
    resetRadio();
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    r.rt.store.sheet.entries = [];
    r.writer.open();
    await radioWrite(storage, native as never);
    await r.writer.settle();
    const titles = r.rt.store.sheet.entries.map((e) => e.title);
    expect(titles).toEqual(['Cached 5', 'Cached 6', 'Cached 7', 'Cached 8', 'Cached 9', 'Cached 10', 'Cached 11', 'Cached 12']);
    await forgetContent();
  });

  test('moreFront ignores invalid routes when counting unseen stories so pagination does not stop early', async () => {
    const { TASTE_FILE } = await import('./radio-taste.ts');
    const { radioWrite, resetRadio } = await import('./radio-bridge.ts');
    const { clearFrontCache } = await import('./paper.ts');
    clearFrontCache();

    const files = new Map<string, Uint8Array>([[TASTE_FILE, new TextEncoder().encode(JSON.stringify({
      v: 1, seen: [], sections: {}, entities: {}, kinds: {}, shows: {}, calibration: { total: 0, heard: 0, brierSum: 0 },
    }))]]);
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never;

    const cursors: string[] = [];
    const badPage = Array.from({ length: 10 }, (_, i) => ({
      title: `Bad ${i}`, dek: `Dek ${i}.`, route: { bare: `/p/bad ${i}#frag` },
      section: 'world', importance: 5, updated_at: '2026-11-23T12:00:00Z', version_count: 1,
    }));
    const goodPage = [
      { title: 'Good 1', dek: 'Dek 1.', route: { bare: '/p/good-1' }, section: 'world', importance: 5, updated_at: '2026-11-23T11:00:00Z', version_count: 1 },
      { title: 'Good 2', dek: 'Dek 2.', route: { bare: '/p/good-2' }, section: 'world', importance: 5, updated_at: '2026-11-23T11:00:00Z', version_count: 1 },
    ];
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = new URL(String(input));
      if (u.pathname.includes('/publications/front')) {
        const cur = u.searchParams.get('cursor') ?? '';
        cursors.push(cur);
        if (cur === '') return new Response(JSON.stringify({ stories: badPage, next_cursor: 'c2' }), { status: 200 });
        if (cur === 'c2') return new Response(JSON.stringify({ stories: goodPage, next_cursor: '' }), { status: 200 });
        return new Response(JSON.stringify({ stories: [], next_cursor: '' }), { status: 200 });
      }
      return new Response('no desk', { status: 503 });
    }) as typeof fetch;

    resetRadio();
    await radioHold(storage, native as never);
    const r = await getRadio(storage, native as never, false);
    r.rt.store.sheet.entries = [];
    r.writer.open();
    await radioWrite(storage, native as never);
    await r.writer.settle();
    expect(cursors).toContain('c2');
    expect(r.archive.stories.some((s) => s.route === '/p/good-1')).toBe(true);
  });
});

function parseStoredTasteCount(buf: Uint8Array): number {
  return (JSON.parse(new TextDecoder().decode(buf)) as { seen: unknown[] }).seen.length;
}

// Manual Play can bypass launch autoplay. Starting a saved queue must arm the
// writer without replacing the selected story with an opening.
test('manual Play with a waiting story starts refill without an opening', async () => {
  const deck = native as never;
  await queueAdd(undefined, deck, 'next', 'story', '/p/s2', 'Story 2', '');
  const r = await getRadio(undefined, deck, false);
  expect(r.started).toBe(false);
  expect(r.rt.store.ahead()).toHaveLength(1);
  expect(r.writer.wouldAsk()).toBe(false);
  await radioPlayPause(undefined, deck);
  expect(r.rt.store.onAir()?.source?.ref).toContain('/p/s2');
  expect(r.started).toBe(true);
  expect(r.writer.wouldAsk()).toBe(true);
  const { d } = r.writer as unknown as { d: import('./radio-writer.ts').WriterDeps };
  let requests = 0;
  d.mode = async () => 'desk';
  d.front = async () => ({ stories });
  d.takes = async () => ({takes: [], kept: {ids: [], handle: '', muted: []}});
  d.clips = async () => [];
  d.texts = async () => ({});
  d.post = async () => { requests++; return 'event: done\ndata: {}\n\n'; };
  const pulse = await radioPulse(undefined, deck);
  expect(pulse.write).toBe(true);
  await radioWrite(undefined, deck);
  expect(requests).toBe(1);
  expect(r.rt.store.onAir()?.source?.ref).toContain('/p/s2');
});

for (const action of ['now', 'playAt', 'row']) {
  test('manual playback arms refill before autoplay via ' + action, async () => {
    const deck = native as never;
    await queueAdd(undefined, deck, action === 'now' ? 'now' : 'next', 'story', '/p/s2', 'Story 2', '');
    const r = await getRadio(undefined, deck, false);
    if (action !== 'now') {
      expect(r.writer.wouldAsk()).toBe(false);
      if (action === 'playAt') await queueAct(undefined, deck, 'playAt', '0');
      else await radioPageAct(undefined, deck, 'play', r.rt.store.ahead()[0].id, '');
    }
    expect(r.rt.store.onAir()?.source?.ref).toContain('/p/s2');
    expect(r.started).toBe(true);
    expect(r.writer.wouldAsk()).toBe(true);
  });
}

// A late toggle must neither wake the previous writer nor start the new
// account's programme. Fence the result after the actual sign-out path.
for (const result of ['resumed', 'nothing'] as const) {
  test('sign-out discards a pending Play result of ' + result, async () => {
    const deck = native as never;
    const old = await getRadio(undefined, deck, false);
    let entered!: () => void, release!: () => void;
    const pending = new Promise<void>(resolve => { entered = resolve; });
    const answer = new Promise<void>(resolve => { release = resolve; });
    old.rt.toggle = async () => { entered(); await answer; return result; };
    const play = radioPlayPause(undefined, deck);
    await pending;
    await wipeRadio(undefined);
    const fresh = await getRadio(undefined, deck, false);
    expect(fresh).not.toBe(old);
    const before = calls.filter(c => c.name === 'deckPlay').length;
    release();
    await play;
    expect(calls.filter(c => c.name === 'deckPlay')).toHaveLength(before);
    for (const r of [old, fresh]) {
      expect(r.started).toBe(false);
      expect(r.writer.wouldAsk()).toBe(false);
      expect(r.rt.store.onAir()).toBeUndefined();
    }
  });
}
