// Autoradio v1.1 Build 2 performance, zero-sleep startup, overrun-risk and podcast clip compatibility regression tests.
// Failure list (pinned against the real iPhone diagnostic report autoradio-diag-20261217T090642Z.json):
//  P1 Zero-sleep startup: radioPulse never sets slow=true before restore + startup complete (even while holdFlag is busy), so radioClockSlow (5000 ms) is never armed on cold start; once started and genuinely idle/paused/locked, slow=true holds.
//  P2 Event-driven wake: rhm, rwm and obm all declare `refreshes rpulse` in contracts so restore/start, writer and onboarding completion wake the radio with zero polling wait.
//  P3 Eager resource gating: Settings resources (tc, tx, acctInfo, cmpt, sfacts, learnt, about, bld) and Files (fsList) carry `when` clauses so none fire on cold launch on Radio; contentSyncKick defers past cold-launch startup.
//  P4 Parallel computer.ts snapshot: /update and /lifecycle/status start concurrently before either resolves.
//  P5 Non-blocking pagesOpen: returns the updated PageList immediately before slow storage/mirror I/O completes, while preserving generation ordering and sign-out safety.
//  P6 Burst & duplicate elimination: fetchFrontReply coalesces concurrent calls and reuses fresh replies (let-go safe); syncContent uses clock.ms instead of GET /health; syncStories caps per-run resolves at STORIES_PER_RUN; syncDocuments skips unchanged empty docs; writer.texts reads SQLite heldWords without hitting /resolve.
//  P7 Redundant bridge elimination: radioHold on a restored sheet avoids duplicate radioFacts and deckState round-trips across getRadio -> pump -> replayOnAir -> keepHeld -> peek.
//  P8 Accurate lap telemetry: clock jumps across lapYield / readFacts async boundaries never emit false overrun_risk events, while genuine lapAt / lapTimed slow stretches still record warn/overrun_risk.
//  P9 Podcast clip & feed reporting: desk podcast_clip segments with lead-in text are held on the deck (holdable) as audio items and played cleanly; POST /api/platform/podcast-feeds retries after pull-to-refresh and reports newly synced subscriptions.
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, test } from 'bun:test';
import { readdirSync, readFileSync } from 'node:fs';
import { Database } from 'bun:sqlite';
import { adoptNative, bindNative, nextGeneration, resetSeam, resetSession } from './api.ts';
import { clock } from './clock.ts';
import { snapshot } from './computer.ts';
import { ContentStore, STORIES_PER_RUN, newItem, noFetchers, syncAll, type Db } from './content.ts';
import { contentStore, forgetContent, syncContent } from './content-run.ts';
import { EMPTY_ITEM, type DeckItem, type DeckPort, type DeckState } from './deck.ts';
import { setDeckPortForTest } from './deck-native.ts';
import { lap, lapAt, lapYield, resetLapClock } from './lap.ts';
import { forgetOnboarding } from './onboarding.ts';
import * as P from './pages.ts';
import { fetchFrontReply, forget as forgetPaper } from './paper.ts';
import * as Pod from './podcast.ts';
import { StretchDecoder, entryFrom, placeOp } from './programme-model.ts';
import { getRadio, radioHold, radioPulse, resetRadio, setRadioTimeoutsForTest, wipeRadio, SHEET_FILE } from './radio-bridge.ts';
import { RadioRuntime } from './radio-runtime.ts';
import { RunSheetStore } from './runsheet-store.ts';
import { resetTelemetryForTest, telemetryEvents } from './telemetry.ts';

const src = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const EMPTY_DS: DeckState = { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, place: { entry: '', digest: '', start: 0, length: 0, seconds: 0, total: 0 }, held: [], seq: 0, acked: 0, journal: [] };

function memStorage(seed: Record<string, string> = {}) {
  const files = new Map<string, Uint8Array>(Object.entries(seed).map(([k, v]) => [k, new TextEncoder().encode(v)]));
  const raw = new Database(':memory:');
  const db: Db & { close(): Promise<void> } = {
    execute: async (sql, p = []) => { raw.run(sql, p as never); return {}; },
    query: async (sql, p = []) => ({ rows: raw.query(sql).values(...(p as never[])) as unknown[][] }),
    close: async () => raw.close(),
  };
  const storage = {
    fs: {
      readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
      atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
      rm: async (p: string) => { files.delete(p); },
      rename: async (a: string, b: string) => { const x = files.get(a); if (x) { files.set(b, x); files.delete(a); } },
      mkdir: async () => undefined,
    },
    sqlite: { open: async () => db },
  };
  return { files, db, storage: storage as never };
}

class SpyDeck implements DeckPort {
  stateCalls = 0;
  played: DeckItem[] = [];
  heldItems: DeckItem[] = [];
  why: DeckState['why'] = 'empty';
  item = '';
  seq = 0;
  async state(): Promise<DeckState> {
    this.stateCalls += 1;
    return { ...EMPTY_DS, why: this.why, item: this.item, held: this.heldItems.map((i) => i.id), seq: this.seq };
  }
  async play(it: DeckItem): Promise<DeckState> {
    this.played.push(it);
    this.item = it.id;
    this.why = 'playing';
    this.seq += 1;
    return { ...EMPTY_DS, why: this.why, item: this.item, held: this.heldItems.map((i) => i.id), seq: this.seq };
  }
  async enqueue(it: DeckItem, at = -1): Promise<DeckState> {
    const i = at < 0 ? this.heldItems.length : Math.min(at, this.heldItems.length);
    this.heldItems = [...this.heldItems.slice(0, i), it];
    return { ...EMPTY_DS, why: this.why, item: this.item, held: this.heldItems.map((x) => x.id), seq: this.seq };
  }
  async act(op: Parameters<DeckPort['act']>[0], value?: number): Promise<DeckState> {
    if (op === 'trim' && value !== undefined) this.heldItems = this.heldItems.slice(0, value);
    if (op === 'pause') this.why = 'paused_listener';
    if (op === 'stop') { this.why = 'stopped'; this.item = ''; }
    return { ...EMPTY_DS, why: this.why, item: this.item, held: this.heldItems.map((x) => x.id), seq: this.seq };
  }
  async ack(): Promise<DeckState> { return this.state(); }
  async wipe(): Promise<DeckState> { this.heldItems = []; this.item = ''; this.why = 'empty'; return this.state(); }
}

const realFetch = globalThis.fetch;

beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });

beforeEach(async () => {
  clock.ms = 1_800_000_000_000;
  resetTelemetryForTest();
  resetLapClock();
  resetSeam();
  resetRadio();
  forgetOnboarding();
  forgetPaper();
  P.forget();
  Pod.forget();
  await forgetContent();
  setDeckPortForTest(undefined);
});

afterEach(() => {
  globalThis.fetch = realFetch;
  setDeckPortForTest(undefined);
});

describe('P1 & P2 zero-sleep, event-driven startup', () => {
  test('P1 radioPulse never arms slow (5 s) before restore and startup complete, even while holdFlag is busy', async () => {
    const native = {
      available: true,
      later: async (r: { op: string }) => (r.op === 'radioFacts'
        ? { at: clock.ms, ready: false, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], foreground: true }
        : { ok: true }),
    };
    adoptNative(native as never, 'test');
    const m = memStorage();
    // 1st pulse (radioTick=0): not restored yet -> hold=true, slow=false
    const p1 = await radioPulse(m.storage, native as never, EMPTY_DS, 0);
    expect(p1.hold).toBe(true);
    expect(p1.slow).toBe(false);
    // Same-tick re-evaluation (e.g. ds/rnote settling right after boot): keeps hold=true so Exact never cancels holdKick's after(1, holdNow).
    const p1b = await radioPulse(m.storage, native as never, EMPTY_DS, 0);
    expect(p1b.hold).toBe(true);
    expect(p1b.slow).toBe(false);
    // Next radioTick (radioTick=1) while holdFlag is still marked 'due': hold=false (no duplicate hold), STILL slow=false!
    const p2 = await radioPulse(m.storage, native as never, EMPTY_DS, 1);
    expect(p2.hold).toBe(false);
    expect(p2.slow).toBe(false);
    // After restore finishes while onboarding is not finished yet (!started, nothing on air): STILL slow=false!
    await radioHold(m.storage, native as never);
    const p3 = await radioPulse(m.storage, native as never, EMPTY_DS, 2);
    expect(p3.slow).toBe(false);
  });

  test('P2 contracts refresh ds + rpulse on radioHold and rpulse on radioWrite and onboarding completion', () => {
    const radioC = src('members-radio.contract');
    expect(radioC).toContain('mutation rhm as shape RadioTick refreshes ds, rpulse');
    expect(radioC).toContain('mutation rwm as shape RadioTick refreshes rpulse');
    const obC = src('members-onboarding.contract');
    expect(obC).toContain('mutation obm as shape Onboarding refreshes ob, pgs, rpulse');
  });
});

describe('P3 launch thundering herd gating', () => {
  test('P3 Settings and Files resources are gated with when clauses and contentSyncKick is deferred past launch', () => {
    const settingsC = src('members-settings.contract');
    for (const name of ['tc', 'tx', 'acctInfo', 'cmpt', 'sfacts', 'learnt', 'about', 'bld']) {
      const line = settingsC.split('\n').find((l) => l.trim().startsWith(`resource ${name} =`));
      expect(line, `missing resource ${name}`).toBeDefined();
      expect(line, `resource ${name} must be gated with when`).toContain(' when ');
    }
    const filesC = src('members-files.contract');
    expect(filesC).toContain('resource fsList = fileList(fsPath, fsMode, fsSort, fsDesc, fsQuery, acs.state) when pg.top.startsWith("file:")');
    const nbC = src('members-notebook.contract');
    expect(nbC).not.toContain('after(1, contentKick)');
    expect(nbC).toContain('after(3000, contentKick)');
  });
});

describe('P4 parallel computer.ts snapshot', () => {
  test('P4 /update and /lifecycle/status start concurrently before either resolves', async () => {
    let releaseUpd!: () => void;
    let releaseLife!: () => void;
    const updGate = new Promise<void>((r) => { releaseUpd = r; });
    const lifeGate = new Promise<void>((r) => { releaseLife = r; });
    const started: string[] = [];
    const call = async (_m: 'GET' | 'POST', path: string) => {
      started.push(path);
      if (path === '/api/compute/status') return { computers: [{ computer_id: 'c1', kind: 'interactive', current: true, state: 'running' }] };
      if (path.endsWith('/update')) { await updGate; return { update_available: { target: 'sha2' } }; }
      if (path.endsWith('/lifecycle/status')) { await lifeGate; return { state: 'running', realization_epoch: 7 }; }
      throw new Error('unexpected ' + path);
    };
    const p = snapshot(call);
    await new Promise((r) => setTimeout(r, 10));
    // Both per-computer requests must be in flight concurrently before either resolves
    expect(started).toEqual(['/api/compute/status', '/api/computers/c1/update', '/api/computers/c1/lifecycle/status']);
    releaseLife(); releaseUpd();
    expect(await p).toEqual({ id: 'c1', state: 'running', epoch: 7, target: 'sha2' });
  });
});

describe('P5 non-blocking pagesOpen', () => {
  test('P5 returns the new PageList immediately without waiting on slow disk write or native mirror', async () => {
    let releaseDisk!: () => void;
    let releaseMirror!: () => void;
    const diskGate = new Promise<void>((r) => { releaseDisk = r; });
    const mirrorGate = new Promise<void>((r) => { releaseMirror = r; });
    const files = new Map<string, Uint8Array>();
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { await diskGate; files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
      },
    } as never;
    let mirrorStarted = false, blockMirror = false;
    bindNative({ available: true, later: async (r: { op: string }) => { if (r.op === 'pagesMirror' && blockMirror) { mirrorStarted = true; await mirrorGate; } return { ok: true }; } } as never);
    // Prime initial load
    await P.pagesView(storage);
    blockMirror = true;
    // Open destination: must resolve immediately while diskGate and mirrorGate are still blocked
    const view = await P.pagesOpen(storage, 'settings:root', 'Settings');
    expect(view.top).toBe('settings:root');
    expect(files.has(P.PAGES_FILE)).toBe(false);
    expect(mirrorStarted).toBe(true);
    releaseDisk(); releaseMirror();
    await P.flushPages();
    expect(files.has(P.PAGES_FILE)).toBe(true);
    expect(JSON.parse(new TextDecoder().decode(files.get(P.PAGES_FILE)!)).recency[0]).toBe('settings:root');
  });

  test('P5b wipePages finishes immediately even if a native pagesMirror call is wedged (never hangs sign-out)', async () => {
    const files = new Map<string, Uint8Array>();
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
      },
    } as never;
    let blockMirror = false;
    // Never-resolving native mirror once armed
    bindNative({ available: true, later: async (r: { op: string }) => { if (r.op === 'pagesMirror' && blockMirror) await new Promise(() => undefined); return { ok: true }; } } as never);
    await P.pagesView(storage);
    blockMirror = true;
    await P.pagesOpen(storage, 'settings:root', 'Settings');
    const done = await Promise.race([P.wipePages(storage).then(() => 'wiped'), new Promise((r) => setTimeout(() => r('hung'), 250))]);
    expect(done).toBe('wiped');
    expect(files.has(P.PAGES_FILE)).toBe(false);
  });
});

describe('P6 launch burst and duplicate elimination', () => {
  test('P6a fetchFrontReply coalesces concurrent calls, reuses fresh replies, and recovers if starter is let go', async () => {
    let calls = 0;
    let release!: () => void;
    const gate = new Promise<void>((r) => { release = r; });
    globalThis.fetch = (async () => {
      calls += 1;
      if (calls === 1) await gate;
      return new Response(JSON.stringify({ stories: [{ route: { bare: '/pub/a' }, title: 'A' }] }), { status: 200 });
    }) as typeof fetch;
    const [a, b] = [fetchFrontReply(60), fetchFrontReply(100)];
    release();
    await Promise.all([a, b]);
    expect(calls).toBe(1);
    // Within FRONT_FRESH_MS on device clock, another caller reuses the cached reply
    await fetchFrontReply(100);
    expect(calls).toBe(1);

    // Let-go safety: if starter fails with Exact let-go refusal, the second caller fetches cleanly in its own answer
    forgetPaper(); calls = 0;
    let rejectFirst!: (e: Error) => void;
    const firstGate = new Promise<Response>((_, rej) => { rejectFirst = rej; });
    globalThis.fetch = (async () => {
      calls += 1;
      if (calls === 1) return firstGate;
      return new Response(JSON.stringify({ stories: [{ route: { bare: '/pub/b' }, title: 'B' }] }), { status: 200 });
    }) as typeof fetch;
    const starter = fetchFrontReply(100).catch(() => null);
    const follower = fetchFrontReply(100);
    rejectFirst(new Error('the answer was let go before this reply'));
    await starter;
    const res = await follower;
    expect(calls).toBe(2);
    expect((res.body as { stories: unknown[] }).stories.length).toBe(1);
  });

  test('P6b syncContent uses clock.ms with zero GET /health calls, caps story resolve attempts at STORIES_PER_RUN, skips unchanged empty docs, and runs foreground returns without silent cooldown drops', async () => {
    const urls: string[] = [];
    globalThis.fetch = (async (u: RequestInfo | URL) => {
      urls.push(String(u));
      return new Response('{}', { status: 200 });
    }) as typeof fetch;
    const m = memStorage();
    let storyFetches = 0, docFetches = 0, failStories = false;
    const f = {
      ...noFetchers(),
      stories: async () => Array.from({ length: 30 }, (_, i) => ({ route: `/pub/s${i}`, title: `S${i}`, date: clock.ms - i * 1000 })),
      storyBody: async (r: string) => { storyFetches += 1; return failStories ? null : `Body of ${r}`; },
      documentPage: async () => ({ docs: [{ id: 'empty-1', title: 'Empty', updated: '2026-12-17T00:00:00Z' }], next: null }),
      documentBody: async () => { docFetches += 1; return null; },
    };
    const r1 = await syncContent('k1', m.storage, { fetchers: f, busy: async () => false });
    expect(r1.state).toBe('done');
    expect(urls.filter((u) => u.includes('/health'))).toEqual([]);
    expect(storyFetches).toBe(STORIES_PER_RUN);
    expect(docFetches).toBe(1);
    // Foreground return with a new key runs even shortly after (no silent cooldown drop), skips unchanged empty docs, and caps failed attempts too
    clock.ms += 15_000;
    storyFetches = 0;
    failStories = true;
    await syncContent('k2', m.storage, { fetchers: f, busy: async () => false });
    expect(docFetches).toBe(1);
    expect(storyFetches).toBe(STORIES_PER_RUN);
  });

  test('P6c writer.texts reads SQLite heldWords without hitting /resolve and coalesces concurrent uncached story resolves', async () => {
    const m = memStorage();
    const cs = (await contentStore(m.storage))!;
    await cs.put(newItem({ id: 'pub:/pub/held-story', kind: 'story', title: 'Held Title', text: 'First paragraph.\nSecond paragraph.', date: clock.ms, address: 'pub:/pub/held-story', version: '1', syncedAt: clock.ms }));
    let resolveCalls = 0;
    let releaseResolve!: () => void;
    const gate = new Promise<void>((r) => { releaseResolve = r; });
    const resolvePayload = JSON.stringify({
      publication: { id: 'pub-live', title: 'Live Story' },
      payload: { revision: 1, text: 'Paragraph one.\n\nParagraph two.' },
      artifact: { manifest_id: 'm1', content: '' },
    });
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = new URL(String(input));
      if (u.pathname === '/api/platform/publications/resolve') {
        resolveCalls += 1;
        await gate;
        return new Response(resolvePayload, { status: 200 });
      }
      return new Response('{}', { status: 200 });
    }) as typeof fetch;
    const native = { available: true, later: async (r: { op: string }) => (r.op === 'radioFacts' ? { at: clock.ms, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], foreground: true } : { ok: true }) };
    adoptNative(native as never, 'test');
    const r = await getRadio(m.storage, native as never);
    // Access the wired writer.texts callback directly to verify storage was passed and coalescing works
    const texts = (r.writer as unknown as { d: { texts: (routes: string[]) => Promise<Record<string, string[]>> } }).d.texts;
    // 1. Held story comes from SQLite with zero network calls
    const heldOut = await texts(['/pub/held-story']);
    expect(resolveCalls).toBe(0);
    expect(heldOut['/pub/held-story']).toEqual(['First paragraph.', 'Second paragraph.']);
    // 2. Concurrent uncached resolves for the same route coalesce into a single /resolve request
    const p1 = texts(['/pub/live-story']);
    const p2 = texts(['/pub/live-story']);
    await new Promise((res) => setTimeout(res, 10));
    expect(resolveCalls).toBe(1);
    releaseResolve();
    const [o1, o2] = await Promise.all([p1, p2]);
    expect(resolveCalls).toBe(1);
    expect(o1['/pub/live-story']).toEqual(['Paragraph one.', 'Paragraph two.']);
    expect(o2['/pub/live-story']).toEqual(['Paragraph one.', 'Paragraph two.']);
  });
});

describe('P7 & P8 redundant native calls and accurate lap telemetry', () => {
  test('P7 radioHold on an already-restored radio avoids duplicate radioFacts and deckState round-trips', async () => {
    const spyDeck = new SpyDeck();
    setDeckPortForTest(() => spyDeck);
    let factsCalls = 0;
    const native = {
      available: true,
      later: async (r: { op: string }) => {
        if (r.op === 'radioFacts') {
          factsCalls += 1;
          clock.ms += 250; // simulate a 250 ms native bridge round-trip
          return { at: clock.ms, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: true, inbox: [], foreground: true };
        }
        return { ok: true };
      },
    };
    adoptNative(native as never, 'test');
    const m = memStorage();
    // Initial restore + start
    const s = new RunSheetStore({ storage: { read: async () => undefined, write: async (t) => { m.files.set(SHEET_FILE, new TextEncoder().encode(t)); }, remove: async () => undefined } });
    s.applyFromDesk(placeOp({ id: 'd-1', kind: 'story', placed_by: 'desk', state: 'ahead', title: 'Story 1', text: 'First story.', est_seconds: 30, revision: 0 }, 'open'));
    s.airedOnAir('d-1');
    await s.save();
    await radioHold(m.storage, native as never);
    // Now steady-state radioHold: must do only ONE radioFacts call (not 4) and ONE deckState call (not 4), and zero false lap overrun_risk events!
    factsCalls = 0;
    spyDeck.stateCalls = 0;
    resetTelemetryForTest();
    resetLapClock();
    await radioHold(m.storage, native as never);
    expect(factsCalls).toBe(1);
    expect(spyDeck.stateCalls).toBe(1);
    expect(telemetryEvents().filter((e) => e.type === 'lap')).toEqual([]);
  });

  test('P8 lapYield resets turn baseline so time elapsed while yielded is not misreported as overrun_risk, while genuine clock.ms advances still report', async () => {
    const g = globalThis as { scheduler?: { yield?: () => Promise<void> } };
    const orig = g.scheduler;
    g.scheduler = { yield: async () => { clock.ms += 200; } };
    try {
      resetTelemetryForTest();
      resetLapClock();
      lap('story: entities');
      await lapYield('story: entities');
      lap('story: resolved blocks');
      expect(telemetryEvents().filter((e) => e.type === 'lap')).toEqual([]);
      // Genuine slow stretch when clock.ms advances inside an un-yielded turn still triggers overrun_risk!
      resetLapClock();
      lap('stretch: start');
      clock.ms += 140;
      lap('stretch: end');
      expect(telemetryEvents().filter((e) => e.type === 'lap' && e.level === 'overrun_risk').length).toBe(1);
    } finally {
      if (orig === undefined) delete g.scheduler; else g.scheduler = orig;
    }
  });
});

describe('P10 cold-launch refusal and recovery without eager /auth/whoami', () => {
  test('P10 radioPulse surfaces rejectedDigest + monotonic refusalSeq and account.contract guards recovery against stale initial state', async () => {
    const acctC = src('account.contract');
    expect(acctC).toContain('task noteRefusal when (rpulse.refused and acs.state != "rejected") or csState == "signedout"');
    expect(acctC).toContain('task noteRecovery when acs.state == "rejected" and ((rpulse.refusalSeq > 0 and not rpulse.refused) or csState == "done"');
    expect(acctC).toContain('${rpulse.refusalSeq}|${csState}|${mbx.status}|${fsList.status}|${acctInfo.status}');
    const api = await import('./api.ts');
    resetSession();
    const native = {
      available: true,
      later: async (r: { op: string }) => {
        if (r.op === 'session') return { found: true, value: 'key-123', computerId: 'c1' };
        if (r.op === 'radioFacts') return { at: clock.ms, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], foreground: true };
        return { ok: true };
      },
    };
    adoptNative(native as never, 'test');
    const m = memStorage();
    // Before any 401: refused=false, refusalSeq=0
    const p0 = await radioPulse(m.storage, native as never, EMPTY_DS);
    expect(p0.refused).toBe(false);
    expect(p0.refusalSeq).toBe(0);
    // Simulate a 401 on any authenticated request (e.g. radioWrite)
    globalThis.fetch = (async () => new Response('{"error":"unauthorized"}', { status: 401 })) as typeof fetch;
    await api.authedJSON('/api/platform/takes').catch(() => undefined);
    const p1 = await radioPulse(m.storage, native as never, EMPTY_DS);
    expect(p1.refused).toBe(true);
    expect(p1.refusalSeq).toBe(1);
    // Simulate a 200 recovery on any authenticated request
    globalThis.fetch = (async () => new Response('{}', { status: 200 })) as typeof fetch;
    await api.authedJSON('/api/platform/takes');
    const p2 = await radioPulse(m.storage, native as never, EMPTY_DS);
    expect(p2.refused).toBe(false);
    expect(p2.refusalSeq).toBe(2);
  });
});

describe('P9 podcast clip playback & feed reporting compatibility', () => {
  test('P9a desk podcast_clip segment with lead-in text is enqueued in deck held list and played cleanly', async () => {
    const dec = new StretchDecoder();
    const sse = [
      'event: segment',
      'data: ' + JSON.stringify({
        stretch_id: 'st1', segment_id: 'st1/0', kind: 'story', title: 'Story 1', text: 'Lead story words.', cites: [],
      }),
      '',
      'event: segment',
      'data: ' + JSON.stringify({
        stretch_id: 'st1', segment_id: 'st1/1', kind: 'podcast_clip', title: 'Clip title', text: 'Here is how the show put it.',
        cites: [{ ref: 'pub:/a@v1', role: 'quoted', label: 'Story 1' }],
        clip: {
          clip_id: 'clip-000000000001', story_ref: 'pub:/a@v1', seconds: 45,
          audio_url: 'https://cdn.example.com/ep1.mp3', start: 120, end: 165,
          show: 'Synthetic Hour', episode_title: 'Episode 1', story_title: 'Story 1', route: '/a', version: 1, relocatable: true,
        },
      }),
      '',
    ].join('\n');
    const segs = [...dec.feed(sse), ...dec.finish()].filter((e) => e.type === 'segment');
    expect(segs.length).toBe(2);
    const e0 = entryFrom(segs[0].type === 'segment' ? segs[0].segment : (null as never), { clip: () => undefined, take: () => undefined })!;
    const e1 = entryFrom(segs[1].type === 'segment' ? segs[1].segment : (null as never), { clip: () => undefined, take: () => undefined })!;
    expect(e1.kind).toBe('clip');
    expect(e1.text).toBe('Here is how the show put it.');

    const deck = new SpyDeck();
    const rt = new RadioRuntime({ deck });
    rt.markRestored();
    rt.director.applyFromDesk(placeOp(e0, 'open'), 'open');
    rt.director.applyFromDesk(placeOp(e1, 'open'), 'open');
    rt.director.advanceIfIdle();
    await rt.pump();
    expect(deck.played.map((i) => i.id)).toEqual([e0.id]);
    // The desk podcast_clip MUST be enqueued into deck.heldItems despite having non-empty lead-in text!
    expect(deck.heldItems.map((i) => ({ id: i.id, kind: i.kind, start: i.start, end: i.end }))).toEqual([
      { id: e1.id, kind: 'audio', start: 120, end: 165 },
    ]);
  });

  test('P9c K18 G1: PageDeck and its global pan are retired, every added axis id exists and every removed id is gone, while kept ids remain', () => {
    const lab = new URL('./', import.meta.url).pathname;
    const files = readdirSync(lab).filter((f) => f.endsWith('.contract') && !f.includes('.test.')).sort();
    const code = files.map((f) => ({ name: f, lines: readFileSync(lab + f, 'utf8').split('\n').map((l) => l.replace(/(^|\s)\/\/.*$/, '')) }));
    const all = code.map((f) => f.lines.join('\n')).join('\n');
    const pages = code.find((f) => f.name === 'pages.contract')!.lines.join('\n');
    expect(pages).not.toContain('Placard'); expect(pages).not.toContain('PageDeck');
    expect(pages).not.toMatch(/\bpan=/); expect(pages).not.toContain('deck-slot-'); expect(pages).not.toContain('page-placard-');
    const app = code.find((f) => f.name === 'app.contract')!.lines.join('\n');
    expect(app).not.toContain('page-deck'); expect(app).toContain('PageStage()');
    for (const gone of ['radio-tab-next', 'radio-tab-heard', 'paper-views', 'paper-sections-toggle', 'paper-sections', 'shows-tabs', 'shows-tab-', 'page-deck', 'deck-slot-', 'page-placard-']) {
      expect(all, gone).not.toContain(`testId="${gone}`); expect(all, gone).not.toContain(`testId=\`${gone}`);
    }
    for (const added of ['testId="radio-axis"', 'testId="paper-axis"', 'testId="shows-axis"', 'testId="reader-axis"', 'testId="radio-axis-view"', 'testId="paper-axis-view"', 'testId="shows-axis-view"', 'testId="reader-axis-view"', 'testId="shows-pane-latest"', 'testId="shows-pane-podcasts"', 'testId="shows-pane-youtube"', 'testId="shows-pane-playlists"', 'testId="shows-pane-subscriptions"']) expect(all, added).toContain(added);
    const axis = code.find((f) => f.name === 'axis.contract')!.lines.join('\n');
    expect(axis).toContain('testId=`${testId}-prev`'); expect(axis).toContain('testId=`${testId}-next`');
    expect(axis).toContain('component GzhelAxis'); expect(axis).toContain('component AxisView'); expect(axis).toContain('component AxisPager');
    for (const kept of ['testId="radio-next-list"', 'testId="radio-heard"', 'testId="paper-scroll"', 'testId=`paper-band-', 'testId="radio-page"', 'testId="launcher-layer"', 'testId="bar-mark"']) expect(all, kept).toContain(kept);
  });

  test('P9b POST /api/platform/podcast-feeds retries on pull-to-refresh after a failure and succeeds on 200', async () => {
    resetSession();
    bindNative({ available: true, later: async (r: { op?: string }) => (r.op === 'session' ? { found: true, value: 'key-123', computerId: 'c1' } : { found: true, value: 'key-123' }) } as never);
    let reportStatus = 404;
    let reportCalls = 0;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const u = new URL(String(input));
      if (u.pathname === '/api/platform/podcast-feeds' && init?.method === 'POST') {
        reportCalls += 1;
        return new Response(reportStatus === 200 ? '{}' : '{"error":"not found"}', { status: reportStatus });
      }
      if (u.pathname === '/api/podcast/subscriptions') return new Response(JSON.stringify({ subscriptions: [] }), { status: 200 });
      if (u.pathname === '/api/platform/podcast-popular') return new Response(JSON.stringify({ shows: [] }), { status: 200 });
      return new Response('{}', { status: 200 });
    }) as typeof fetch;
    const m = memStorage();
    await Pod.podcastHome({ q: '', address: 'podcasts:', tick: 0 }, m.storage);
    expect(reportCalls).toBe(1);
    // Server now supports POST /api/platform/podcast-feeds (200); pull-to-refresh (tick=1) retries and reports cleanly
    reportStatus = 200;
    await Pod.podcastHome({ q: '', address: 'podcasts:', tick: 1 }, m.storage);
    expect(reportCalls).toBe(2);
  });
});
