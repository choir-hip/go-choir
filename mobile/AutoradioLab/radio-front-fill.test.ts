// The radio never waits, through the bridge (radio-bridge.ts): a launch with nothing but the paper's front page. The opening plays, it ends, and the first front story is read next with no ask of the desk;
// the pulse hands native the paper's list as the turn's `candidates` (it was a Swift story list). Native and the network are fakes; the desk's route is never answered (a desk that is slow or down).
import { afterAll, beforeEach, describe, expect, test } from 'bun:test';
import { adoptNative } from './api.ts';
import { forgetOnboarding } from './onboarding.ts';
import { radioHold, radioPulse, getRadio, wipeRadio } from './radio-bridge.ts';

const realFetch = globalThis.fetch;
afterAll(() => { globalThis.fetch = realFetch; });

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
  calls = []; at = 1_700_000_000_000; seq = 0; journal = []; current = ''; held = [];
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
    for (let round = 0; round < 5; round++) {
      // Simulate page-1 refreshes between writes: newsCursor must NEVER reset back to cur-2.
      await r.fetchFront();
      r.writer.listenerActed();
      await radioWrite(undefined, native as never);
      for (const e of r.rt.store.sheet.entries) {
        const ref = e.source?.ref ?? '';
        if (ref.startsWith('pub:')) {
          const ck = canonicalRoute(ref);
          if (!placed.includes(ck)) placed.push(ck);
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

function parseStoredTasteCount(buf: Uint8Array): number {
  return (JSON.parse(new TextDecoder().decode(buf)) as { seen: unknown[] }).seen.length;
}
