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
    expect(placed).toEqual(['p/n1', 'p/n2', 'p/n3', 'p/n4', 'p/n5', 'p/n6', 'p/mag-1', 'p/mag-2', 'p/mag-3', 'p/mag-4']);
  });
});
