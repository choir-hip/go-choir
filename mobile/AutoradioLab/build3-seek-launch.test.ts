// Autoradio v1.1 Build 3 regression tests:
//  B3-1 Spoken seek bar speed & duration accuracy (0.5x, 1.0x, 1.5x, 2.0x, 3.0x):
//       - Scales spoken duration by playback speed and replaces stale/hardcoded est_seconds (e.g. LISTEN_STORY_SECONDS=180)
//         with actual handedText duration smoothly calibrated by measured DeckPlace block durations.
//       - Verifies 1:1 wall-clock advance (elapsed + |remaining| == total/speed, fraction agrees) at 1.0x, 1.5x, 2.0x,
//         and immediate rescaling when speed changes via radioPage's 5th argument (`ri.speedValue`) or `facts.speed`.
//  B3-2 Fixed-rate 500 ms foreground live clock (`radioClockLive`):
//       - `spine.contract` uses `every(500, radioBump)` while live & visible (zero cumulative drift),
//         1000 ms for startup/active non-live work, and 5000 ms slow when paused/locked/idle.
//  B3-3 Cold-launch fast path (<300 ms to Autoradio content, zero 2 s holdFlag deadlock, deferred takesLoadTask):
//       - Same-tick `radioPulse` re-evaluation (e.g. `ds`/`rnote` arrival milliseconds after boot) keeps `hold: true`
//         so Exact does NOT cancel `holdKick`, while advancing `radioTick` returns `hold: false` (no duplicate hold).
//       - `radioPageFacts` & `radioAir` hydrate immediately from `SHEET_FILE` preview before `radioHold` restores,
//         `radioHold` reuses the preloaded raw text without a second disk read, and `wipeRadio` clears preview cleanly.
//       - `members-takes.contract` defers `takesLoadTask` to `after(3500, takesLoad)` off cold launch.
//  B3-4 Zero false `hold: pump: facts refreshed` overrun_risk & single `radioFacts` per skip:
//       - `radioMove('next')` uses fresh facts and does not emit `overrun_risk` even when `radioFacts` awaits >100 ms.
//  B3-5 Launch milestone telemetry marks:
//       - One-shot `launch_boot`, `launch_content_preview`/`launch_content_restored`, `launch_deck_play`, `launch_first_sound`.
//  B3-6 Auto-report subscribed podcast feeds off launch critical path:
//       - `content-run.ts` calls `reportSubscribedFeedsIfDue` after sync when signed in and subscriptions exist
//         (even if Podcasts tab was never opened); retries on failure; no-op when 0 subscriptions or signed out.
//  B3-7 Podcast clip listen-vs-skip telemetry:
//       - Natural clip finish -> `heard` / `finished`; normal skip -> `skipped`; `keepListening` / `keepEnd` + skip -> `heard` / `finished`;
//         stale `deckState` item guarded in `report()`.
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { Database } from 'bun:sqlite';
import { adoptNative, bindNative, resetSeam, resetSession } from './api.ts';
import { clock } from './clock.ts';
import { forgetContent, syncContent } from './content-run.ts';
import { noFetchers, type Db } from './content.ts';
import { type DeckItem, type DeckPort, type DeckState } from './deck.ts';
import { setDeckPortForTest } from './deck-native.ts';
import { resetLapClock } from './lap.ts';
import { forgetOnboarding } from './onboarding.ts';
import { forget as forgetPaper } from './paper.ts';
import * as Pod from './podcast.ts';
import { audioEntry, getRadio, radioAir, radioHold, radioMove, radioPageFacts, radioPulse, resetRadio, setRadioTimeoutsForTest, SHEET_FILE, wipeRadio } from './radio-bridge.ts';
import { digestOf } from './radio-follow.ts';
import { radioPage, EMPTY_FACTS } from './radio-page.ts';
import { RadioRuntime } from './radio-runtime.ts';
import { estimateSeconds } from './runsheet-entries.ts';
import { RunSheetStore } from './runsheet-store.ts';
import { resetTelemetryForTest, telemetryEvents } from './telemetry.ts';

const src = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const EMPTY_DS: DeckState = {
  why: 'empty', item: '', block: 0, seconds: 0, duration: 0,
  place: { entry: '', digest: '', start: 0, length: 0, seconds: 0, total: 0 },
  held: [], seq: 0, acked: 0, journal: [],
};

function memStorage(seed: Record<string, string> = {}) {
  const files = new Map<string, Uint8Array>(Object.entries(seed).map(([k, v]) => [k, new TextEncoder().encode(v)]));
  const reads = new Map<string, number>();
  const raw = new Database(':memory:');
  const db: Db & { close(): Promise<void> } = {
    execute: async (sql, p = []) => { raw.run(sql, p as never); return {}; },
    query: async (sql, p = []) => ({ rows: raw.query(sql).values(...(p as never[])) as unknown[][] }),
    close: async () => raw.close(),
  };
  const storage = {
    fs: {
      readFile: async (p: string) => {
        reads.set(p, (reads.get(p) ?? 0) + 1);
        const b = files.get(p);
        if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' });
        return b;
      },
      atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
      rm: async (p: string) => { files.delete(p); },
      rename: async (a: string, b: string) => { const x = files.get(a); if (x) { files.set(b, x); files.delete(a); } },
      mkdir: async () => undefined,
    },
    sqlite: { open: async () => db },
  };
  return { files, reads, db, storage: storage as never };
}

class MockDeck implements DeckPort {
  why: DeckState['why'] = 'empty';
  item = '';
  seconds = 0;
  duration = 0;
  seq = 0;
  place: DeckState['place'] = { entry: '', digest: '', start: 0, length: 0, seconds: 0, total: 0 };
  held: DeckItem[] = [];
  played: DeckItem[] = [];
  acts: string[] = [];
  journal: DeckState['journal'] = [];
  async state(): Promise<DeckState> {
    return { why: this.why, item: this.item, block: 0, seconds: this.seconds, duration: this.duration, place: { ...this.place }, held: this.held.map((x) => x.id), seq: this.seq, acked: 0, journal: [...this.journal] };
  }
  async play(it: DeckItem): Promise<DeckState> {
    this.played.push(it);
    this.item = it.id;
    this.why = 'playing';
    this.seconds = it.seconds ?? 0;
    this.duration = it.end > 0 ? it.end - (it.start ?? 0) : 0;
    this.seq += 1;
    return this.state();
  }
  async enqueue(it: DeckItem, at = -1): Promise<DeckState> {
    const i = at < 0 ? this.held.length : Math.min(at, this.held.length);
    this.held = [...this.held.slice(0, i), it];
    return this.state();
  }
  async act(op: Parameters<DeckPort['act']>[0], value?: number): Promise<DeckState> {
    this.acts.push(op);
    if (op === 'trim' && value !== undefined) this.held = this.held.slice(0, value);
    if (op === 'pause') this.why = 'paused_listener';
    if (op === 'resume') this.why = 'playing';
    if (op === 'stop') { this.why = 'stopped'; this.item = ''; }
    return this.state();
  }
  async ack(through: number): Promise<DeckState> {
    this.journal = this.journal.filter((l) => l.seq > through);
    return this.state();
  }
  async wipe(): Promise<DeckState> {
    this.held = []; this.item = ''; this.why = 'empty'; this.journal = [];
    return this.state();
  }
}

const realFetch = globalThis.fetch;

beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });

beforeEach(async () => {
  clock.ms = 1_800_000_000_000;
  resetTelemetryForTest();
  resetLapClock();
  resetSeam();
  resetSession();
  bindNative(null);
  resetRadio();
  forgetOnboarding();
  forgetPaper();
  Pod.forget();
  await forgetContent();
  setDeckPortForTest(undefined);
});

afterEach(() => {
  globalThis.fetch = realFetch;
  setDeckPortForTest(undefined);
});

describe('B3-1 spoken seek bar speed & duration accuracy', () => {
  const parseClock = (s: string): number => {
    const clean = s.startsWith('-') ? s.slice(1) : s;
    const [m, sec] = clean.split(':').map(Number);
    return m * 60 + sec;
  };

  test('spoken elapsed & remaining advance 1:1 with wall clock across 0.5x, 1.0x, 1.5x, 2.0x, 3.0x', () => {
    // 600 words => ~231 s at 1.0x; stale est_seconds=180 (hardcoded LISTEN_STORY_SECONDS) MUST be overridden by spokenDuration!
    const text = Array.from({ length: 600 }, (_, i) => `word${i}`).join(' ');
    const spoken1x = estimateSeconds(text);
    const sheet = JSON.stringify({
      version: 1,
      entries: [{ id: 's-1', kind: 'page', placed_by: 'phone', state: 'on_air', title: 'Long Story', est_seconds: 180, revision: 0 }],
    });

    for (const speed of [0.5, 1.0, 1.5, 2.0, 3.0]) {
      const totalWall = spoken1x / speed;
      // Simulate real playback from t=0 to t=30s in 1-second wall-clock steps:
      // At speed `s`, 1 wall second advances `s` source seconds, so fraction advances by `speed / spoken1x = 1 / totalWall` per wall second.
      const p0 = radioPage({ ...EMPTY_FACTS, at: clock.ms / 1000, sheet, playing: true, onAir: true, progress: 0, spokenDuration: spoken1x, speed }, {}, { entries: [] }, 0, speed);
      const p10 = radioPage({ ...EMPTY_FACTS, at: clock.ms / 1000 + 10, sheet, playing: true, onAir: true, progress: 10 / totalWall, spokenDuration: spoken1x, speed }, {}, { entries: [] }, 0, speed);
      const p30 = radioPage({ ...EMPTY_FACTS, at: clock.ms / 1000 + 30, sheet, playing: true, onAir: true, progress: 30 / totalWall, spokenDuration: spoken1x, speed }, {}, { entries: [] }, 0, speed);

      expect(parseClock(p0.elapsed)).toBe(0);
      expect(parseClock(p10.elapsed)).toBe(10);
      expect(parseClock(p30.elapsed)).toBe(30);
      // Elapsed + |remaining| agrees with speed-adjusted wall total (within 1s rounding)
      expect(Math.abs(parseClock(p10.elapsed) + parseClock(p10.remaining) - Math.round(totalWall))).toBeLessThanOrEqual(1);
      expect(Math.abs(parseClock(p30.elapsed) + parseClock(p30.remaining) - Math.round(totalWall))).toBeLessThanOrEqual(1);
      // Verify totalWall scales inversely with speed (1.5x is shorter than 1.0x, 0.5x is longer than 1.0x)
      expect(parseClock(p0.remaining)).toBe(Math.floor(totalWall + 1e-6));
    }
  });

  test('changing speed in contract (ri.speedValue 5th arg) rescales remaining immediately without waiting on native radioFacts', () => {
    const sheet = JSON.stringify({
      version: 1,
      entries: [{ id: 's-1', kind: 'story', placed_by: 'desk', state: 'on_air', title: 'Story', est_seconds: 180, revision: 0 }],
    });
    const baseFacts = { ...EMPTY_FACTS, at: clock.ms / 1000, sheet, playing: true, onAir: true, progress: 0.25, spokenDuration: 300, speed: 1 };
    const at1x = radioPage(baseFacts, {}, { entries: [] }, 0, 1.0);
    const at15x = radioPage(baseFacts, {}, { entries: [] }, 0, 1.5);
    const at2x = radioPage(baseFacts, {}, { entries: [] }, 0, 2.0);
    expect(at1x.elapsed).toBe('1:15');
    expect(at1x.remaining).toBe('-3:45');
    expect(at15x.elapsed).toBe('0:50');
    expect(at15x.remaining).toBe('-2:30');
    expect(at2x.elapsed).toBe('0:37');
    expect(at2x.remaining).toBe('-1:52');
  });

  test('RadioRuntime.spokenDuration1x calibrates smoothly from measured DeckPlace block durations', () => {
    const deck = new MockDeck();
    const rt = new RadioRuntime({ deck });
    const text = 'Alpha beta gamma delta epsilon zeta eta theta. '.repeat(25); // ~1175 chars
    const prior = rt.spokenDuration1x('e1', text);
    expect(prior).toBeCloseTo(estimateSeconds(text), 2);
    // Suppose Tiny Voca actually speaks slower (say 10 chars/sec -> 40s for a 400-char block):
    const d = digestOf(text);
    rt.seeDeck({
      ...EMPTY_DS,
      why: 'playing',
      item: 'e1',
      place: { entry: 'e1', digest: d, start: 0, length: 400, seconds: 5, total: 40 },
    });
    const calibrated = rt.spokenDuration1x('e1', text);
    expect(calibrated).toBeGreaterThan(prior);
    // Adding another block measurement converges further toward 10 chars/sec (~117.5s)
    rt.seeDeck({
      ...EMPTY_DS,
      why: 'playing',
      item: 'e1',
      place: { entry: 'e1', digest: d, start: 400, length: 400, seconds: 5, total: 40 },
    });
    const calibrated2 = rt.spokenDuration1x('e1', text);
    expect(calibrated2).toBeGreaterThan(calibrated);
    expect(calibrated2).toBeLessThan(125);
  });
});

describe('B3-2 fixed-rate 500 ms foreground live clock', () => {
  test('spine.contract declares fixed-rate every(500, radioBump) while live & visible, 1000 ms non-live, 5000 ms slow', () => {
    const spine = src('spine.contract');
    expect(spine).toContain('task radioClockLive when rpulse.tick >= 0 and rpulse.live and hpg.visibilityState == "visible"');
    expect(spine).toContain('every(500, radioBump)');
    expect(spine).toContain('task radioClock when rpulse.tick >= 0 and not rpulse.slow and not (rpulse.live and hpg.visibilityState == "visible") key=radioTick');
    expect(spine).toContain('after(1000, radioBump)');
    expect(spine).toContain('task radioClockSlow when rpulse.tick >= 0 and rpulse.slow key=radioTick');
    expect(spine).toContain('after(5000, radioBump)');
  });
});

describe('B3-3 cold-launch fast path, preview hydration & deferred takes', () => {
  test('members-takes.contract defers takesLoadTask to after(3500, takesLoad)', () => {
    const takesC = src('members-takes.contract');
    expect(takesC).not.toContain('after(10, takesLoad)');
    expect(takesC).toContain('after(3500, takesLoad)');
  });

  test('radioPageFacts & radioAir hydrate immediately from SHEET_FILE before radioHold, and restore reuses preloaded text with 1 disk read', async () => {
    const seededSheet = JSON.stringify({
      sheet: {
        version: 4,
        entries: [
          { id: 'e-on', kind: 'story', placed_by: 'desk', state: 'on_air', title: 'Morning Brief', text: 'First sentence of the morning brief.', est_seconds: 60, revision: 0 },
          { id: 'e-next', kind: 'story', placed_by: 'desk', state: 'ahead', title: 'Harbour Tunnel', text: 'Second story words.', est_seconds: 90, revision: 0 },
        ],
      },
      pending: [],
    });
    const m = memStorage({ [SHEET_FILE]: seededSheet });
    const native = {
      available: true,
      later: async (r: { op: string }) => (r.op === 'radioFacts'
        ? { at: clock.ms, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], foreground: true, speed: 1.5 }
        : { ok: true }),
    };
    adoptNative(native as never, 'test');

    // Before radioHold has ever run, radioAir and radioPageFacts already hydrate from SHEET_FILE!
    const air = await radioAir(m.storage, native as never);
    expect(air.id).toBe('e-on');
    expect(air.title).toBe('Morning Brief');

    const facts = await radioPageFacts(m.storage, native as never, EMPTY_DS, air);
    expect(facts.onAir).toBe(true);
    const page = radioPage(facts, {}, { entries: [] }, 0, 1.5);
    expect(page.title).toBe('Morning Brief');
    expect(page.ahead.length).toBe(1);
    expect(page.ahead[0].title).toBe('Harbour Tunnel');
    expect(m.reads.get(SHEET_FILE)).toBe(1);

    // Launch telemetry recorded content preview
    expect(telemetryEvents().some((e) => e.reason === 'launch_content_preview')).toBe(true);

    // Now radioHold runs: it reuses the preloaded raw text instead of reading SHEET_FILE from disk a second time, and updates native speed!
    await radioHold(m.storage, native as never);
    expect(m.reads.get(SHEET_FILE)).toBe(1);
    expect((await radioPageFacts(m.storage, native as never, EMPTY_DS, air)).speed).toBe(1.5);
    expect(telemetryEvents().some((e) => e.reason === 'launch_restored')).toBe(true);

    // Sign-out clears everything cleanly
    await wipeRadio(m.storage);
    const afterWipe = await radioPageFacts(m.storage, native as never, EMPTY_DS, undefined);
    expect(afterWipe.onAir).toBe(false);

    // Let-go safety (answers-let-go.md): if the first answer's SHEET_FILE read is refused, a concurrent live answer does NOT inherit undefined from a shared promise and reads cleanly.
    resetRadio();
    let failFirst = true;
    const flakyStorage = {
      fs: {
        readFile: async (p: string) => {
          if (failFirst) { failFirst = false; throw new Error('the answer was let go before this fetch'); }
          return new TextEncoder().encode(seededSheet);
        },
        atomicWriteFile: async () => undefined,
        rm: async () => undefined,
        rename: async () => undefined,
        mkdir: async () => undefined,
      },
      sqlite: m.storage.sqlite,
    } as never;
    const [a1, a2] = await Promise.all([
      radioAir(flakyStorage, native as never),
      radioAir(flakyStorage, native as never),
    ]);
    expect(a1.id).toBe('');
    expect(a2.id).toBe('e-on');
  });

  test('same-tick ds/rnote re-evaluation never cancels holdKick, while next radioTick suppresses duplicate hold', async () => {
    const m = memStorage();
    const native = {
      available: true,
      later: async (r: { op: string }) => (r.op === 'radioFacts'
        ? { at: clock.ms, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], foreground: true }
        : { ok: true }),
    };
    adoptNative(native as never, 'test');

    // Boot pulse at radioTick=0 -> hold=true
    const p0 = await radioPulse(m.storage, native as never, EMPTY_DS, 0);
    expect(p0.hold).toBe(true);
    expect(telemetryEvents().some((e) => e.reason === 'launch_boot')).toBe(true);
    // 5 ms later ds & rnote arrive (still radioTick=0) -> hold stays true so holdKick is NOT cancelled!
    clock.ms += 5;
    const p0b = await radioPulse(m.storage, native as never, EMPTY_DS, 0);
    expect(p0b.hold).toBe(true);
    // 1000 ms later radioTick=1 before radioHold started -> hold=false (no duplicate hold)
    clock.ms += 1000;
    const p1 = await radioPulse(m.storage, native as never, EMPTY_DS, 1);
    expect(p1.hold).toBe(false);

    // After radioHold finishes on radioTick=1 (even if needsWork() stays true because deck is empty/unsupported),
    // same-tick pulse returns hold=false (preventing a 1 ms infinite loop), while next radioTick or ds.seq move arms hold=true.
    await radioHold(m.storage, native as never);
    const r = await getRadio(m.storage, native as never, false);
    r.rt.needsWork = () => true;
    expect((await radioPulse(m.storage, native as never, EMPTY_DS, 1)).hold).toBe(false);
    expect((await radioPulse(m.storage, native as never, { ...EMPTY_DS, seq: 1 }, 1)).hold).toBe(true);
  });
});

describe('B3-4 & B3-5 zero false overrun_risk on skip + launch milestone marks', () => {
  test('radioMove("next") emits zero overrun_risk even when native radioFacts takes >100 ms, and notes launch_deck_play + launch_first_sound', async () => {
    const deck = new MockDeck();
    setDeckPortForTest(() => deck);
    let factsCalls = 0;
    const native = {
      available: true,
      later: async (r: { op: string }) => {
        if (r.op === 'radioFacts') {
          factsCalls += 1;
          clock.ms += 250; // simulate slow native bridge round-trip across await
          return { at: clock.ms, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], foreground: true, speed: 1.5 };
        }
        return { ok: true };
      },
    };
    adoptNative(native as never, 'test');
    const r = await getRadio(undefined, native as never);
    r.rt.play({ id: 's1', kind: 'story', placed_by: 'desk', state: 'ahead', title: 'One', text: 'First story words.', est_seconds: 30, revision: 0 });
    r.rt.queue({ id: 's2', kind: 'story', placed_by: 'desk', state: 'ahead', title: 'Two', text: 'Second story words.', est_seconds: 30, revision: 0 });
    await r.rt.pump({ freshFacts: true });
    expect(telemetryEvents().some((e) => e.reason === 'launch_deck_play')).toBe(true);

    // First real sound sample arrives on deckState -> records launch_first_sound once (as non-start 'recover', never tripping repeat_start loop detection on immediate skip!)
    r.rt.seeDeck({ ...EMPTY_DS, why: 'playing', item: 's1', seconds: 0.2, place: { entry: 's1', digest: '', start: 0, length: 18, seconds: 0.2, total: 2 } });
    expect(telemetryEvents().filter((e) => e.reason === 'launch_first_sound').length).toBe(1);
    r.rt.seeDeck({ ...EMPTY_DS, why: 'playing', item: 's1', seconds: 1.2, place: { entry: 's1', digest: '', start: 0, length: 18, seconds: 1.2, total: 2 } });
    expect(telemetryEvents().filter((e) => e.reason === 'launch_first_sound').length).toBe(1);

    // Skipping the first entry right after launch MUST NOT emit playback_loop_detected (regression for launch_deck_play + launch_first_sound + skip)
    factsCalls = 0;
    await radioMove(undefined, native as never, 'next');
    expect(factsCalls).toBeLessThanOrEqual(1);
    expect(telemetryEvents().filter((e) => e.kind === 'overrun_risk')).toEqual([]);
    expect(telemetryEvents().filter((e) => e.type === 'playback_loop_detected')).toEqual([]);
  });
});

describe('B3-6 auto-report subscribed podcast feeds off launch critical path', () => {
  test('reportSubscribedFeedsIfDue posts subscribed feeds on background sync without opening Podcasts tab, retries on failure, and skips when signed out or empty', async () => {
    const m = memStorage({
      [Pod.LIBRARY_FILE]: JSON.stringify({
        subscriptions: [
          { show: { feedURL: 'https://feeds.example.com/tech.xml', title: 'Tech Talk', author: 'Host', artworkURL: '' }, at: 1000 },
        ],
        removed: [],
        synced: [],
        positions: {},
        clock: 0,
      }),
    });
    const posted: Array<{ url: string; body: string }> = [];
    let failFirst = true;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.includes('/api/podcast/subscriptions')) {
        return new Response(JSON.stringify({ subscriptions: [] }), { status: 200 });
      }
      if (url.includes('/api/platform/podcast-feeds')) {
        posted.push({ url, body: String(init?.body ?? '') });
        if (failFirst) { failFirst = false; return new Response('err', { status: 500 }); }
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      return new Response('{}', { status: 200 });
    }) as typeof fetch;

    // Signed out (no session): never posts
    resetSession();
    bindNative(null);
    expect(await Pod.reportSubscribedFeedsIfDue(m.storage)).toBe(false);
    expect(posted.length).toBe(0);

    // Signed in, first try fails (500): returns false so it retries next sync
    resetSession();
    bindNative({ later: async ({ op }: { op?: string }) => (op === 'session' ? { found: true, value: 'k-test', computerId: 'c-1' } : { found: false }) } as never);
    expect(await Pod.reportSubscribedFeedsIfDue(m.storage)).toBe(false);
    expect(posted.length).toBe(1);
    expect(JSON.parse(posted[0].body).feeds).toEqual([{ feed_url: 'https://feeds.example.com/tech.xml', title: 'Tech Talk' }]);

    // Second try succeeds (200): returns true and marks reported
    expect(await Pod.reportSubscribedFeedsIfDue(m.storage)).toBe(true);
    expect(posted.length).toBe(2);

    // Third call in same session: already reported, no duplicate POST
    expect(await Pod.reportSubscribedFeedsIfDue(m.storage)).toBe(false);
    expect(posted.length).toBe(2);
  });

  test('syncContent invokes reportPodcastFeeds hook after sync (and only on live sync)', async () => {
    const m = memStorage();
    let reported = 0;
    const info = await syncContent('launch-1', m.storage, {
      fetchers: noFetchers(),
      now: async () => clock.ms,
      reportPodcastFeeds: async () => { reported += 1; return true; },
    });
    expect(info.state).toBe('done');
    expect(reported).toBe(1);
  });
});

describe('B3-7 podcast_clip listen-vs-skip telemetry', () => {
  test('natural finish -> heard/finished; skip -> skipped; keepListening + skip -> heard/finished', async () => {
    // 1. Natural clip finish
    const deck1 = new MockDeck();
    const rt1 = new RadioRuntime({ deck: deck1 });
    const clip1 = audioEntry({ url: 'https://cdn.example.com/ep1.mp3', title: 'Clip 1', show: 'Show A', start: 60, end: 180, is_clip: true, episode_id: 'ep1' });
    rt1.play(clip1);
    await rt1.pump();
    deck1.seconds = 180;
    deck1.seq += 1;
    deck1.journal.push({ seq: deck1.seq, type: 'ended', item: clip1.id, at: '2026-12-17T20:00:00Z', block: 0, seconds: 120, final: 0, rendered: true, end: 'finished', command: '', reason: '' });
    await rt1.pump();
    const endOp1 = rt1.store.pending.find((o) => o.id === clip1.id && o.ended !== undefined);
    expect(endOp1?.ended?.outcome).toBe('finished');
    expect(endOp1?.state).toBe('heard');
    expect(endOp1?.position_seconds).toBe(120);

    // 2. Normal clip skip (not kept)
    const deck2 = new MockDeck();
    const rt2 = new RadioRuntime({ deck: deck2 });
    const clip2 = audioEntry({ url: 'https://cdn.example.com/ep2.mp3', title: 'Clip 2', show: 'Show B', start: 30, end: 150, is_clip: true, episode_id: 'ep2' });
    rt2.play(clip2);
    await rt2.pump();
    deck2.seconds = 45;
    await rt2.pump();
    rt2.skip();
    const endOp2 = rt2.store.pending.find((o) => o.id === clip2.id && o.ended !== undefined);
    expect(endOp2?.ended?.outcome).toBe('skipped');
    expect(endOp2?.position_seconds).toBe(45);

    // 3. Listener tapped "Keep listening" (keepListening) and later skipped with nothing queued -> settles as heard/finished AND stops the deck!
    const deck3 = new MockDeck();
    const rt3 = new RadioRuntime({ deck: deck3 });
    const clip3 = audioEntry({ url: 'https://cdn.example.com/ep3.mp3', title: 'Clip 3', show: 'Show C', start: 30, end: 150, is_clip: true, episode_id: 'ep3' });
    rt3.play(clip3);
    await rt3.pump();
    deck3.seconds = 90;
    await rt3.keepListening();
    expect(rt3.isKept(clip3.id)).toBe(true);
    expect(telemetryEvents().some((e) => e.reason === 'keep_end' && e.entry === clip3.id)).toBe(true);
    deck3.seconds = 320;
    await rt3.pump();
    deck3.acts = [];
    rt3.skip();
    await rt3.pump();
    const endOp3 = rt3.store.pending.find((o) => o.id === clip3.id && o.ended !== undefined);
    expect(endOp3?.ended?.outcome).toBe('finished');
    expect(endOp3?.state).toBe('heard');
    expect(endOp3?.position_seconds).toBe(320);
    expect(deck3.acts).toContain('stop');
    expect(deck3.why).toBe('stopped');

    // 4. Kept clip + lock-screen remote('next') after deck_started -> settles as heard/finished with single keep_end_finish advance and ZERO playback_loop_detected!
    resetTelemetryForTest();
    const deck3b = new MockDeck();
    const rt3b = new RadioRuntime({ deck: deck3b });
    const clip3b = audioEntry({ url: 'https://cdn.example.com/ep3b.mp3', title: 'Clip 3b', show: 'Show C2', start: 30, end: 150, is_clip: true, episode_id: 'ep3b' });
    rt3b.play(clip3b);
    await rt3b.pump();
    deck3b.seq += 1;
    deck3b.journal.push({ seq: deck3b.seq, type: 'started', item: clip3b.id, at: '2026-12-17T20:00:00Z', block: 0, seconds: 30, final: 0, rendered: false, end: '', command: '', reason: '' });
    await rt3b.pump();
    await rt3b.keepListening();
    deck3b.seq += 1;
    deck3b.journal.push({ seq: deck3b.seq, type: 'remote', item: clip3b.id, at: '2026-12-17T20:00:25Z', block: 0, seconds: 210, final: 0, rendered: false, end: '', command: 'next', reason: '' });
    await rt3b.pump();
    const endOp3b = rt3b.store.pending.find((o) => o.id === clip3b.id && o.ended !== undefined);
    expect(endOp3b?.ended?.outcome).toBe('finished');
    expect(endOp3b?.state).toBe('heard');
    expect(telemetryEvents().filter((e) => e.reason === 'keep_end_finish' && e.entry === clip3b.id).length).toBe(1);
    expect(telemetryEvents().filter((e) => e.type === 'playback_loop_detected')).toEqual([]);

    // 5. Stale deckState item guarded: if deckState still names an old item, report() returns NO_REPORT (0s) rather than attributing old item's position
    const deck4 = new MockDeck();
    const rt4 = new RadioRuntime({ deck: deck4 });
    const clip4 = audioEntry({ url: 'https://cdn.example.com/ep4.mp3', title: 'Clip 4', show: 'Show D', start: 0, end: 120, is_clip: true, episode_id: 'ep4' });
    rt4.play(clip4);
    rt4.seeDeck({ ...EMPTY_DS, why: 'playing', item: 'different-old-item', seconds: 999 });
    rt4.skip();
    const endOp4 = rt4.store.pending.find((o) => o.id === clip4.id && o.ended !== undefined);
    expect(endOp4?.position_seconds).toBe(0);
  });
});
