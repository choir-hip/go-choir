// The run sheet's restore under Exact's answer ownership (docs/problems/radio-restore-empty-after-let-go-2026-11-25.md). Failure list, written first:
//  R1 the answer that first asks for the radio (a pulse) is let go while its reads are out: a later hold still restores the sheet from its file (6 ahead), never an empty sheet kept for the process.
//  R2 a refused sheet read is not an empty sheet: the radio stays not restored, the pulse says `hold`, and the next hold restores it.
//  R3 an absent sheet file IS an empty sheet: restored, and nothing more is due for it.
//  R4 the pulse makes no deck call of its own: it reads the deck state the contract hands it (`ds`), and lines in it the pump has not read make the hold due.
//  R5 no resource answer arms a timer (the restore's post and its retry timer ran as the first pulse, and Exact refused the timer).
//  R6 the run sheet store arms no retry timer after a post the route did not take; a post Exact refused (the answer let go) is no failure: no backoff.
//  R7 a sheet act sent before any hold restores first: the act is added to the sheet from the file, not to an empty one the file then replaces.
//  R8 the desk is not asked to write onto a sheet not yet read: no `write` while not restored.
//
// The model of Exact (pinned prelude.js), as settle-once.test.ts has it: AsyncLocalStorage stands for the answer each step runs as; an answer let go has its native calls rejected and its storage
// refused ("called outside an answer: it was never run", js/src/storage.js:127-137); a timer armed by a let-go answer throws.
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, test } from 'bun:test';
import { AsyncLocalStorage } from 'node:async_hooks';
import { adoptNative, resetSeam } from './api.ts';
import { forgetOnboarding } from './onboarding.ts';
import { getRadio, queueAdd, radioHold, radioPulse, resetRadio, setRadioTimeoutsForTest, wipeRadio, SHEET_FILE, SHEET_BAD_FILE, RESTORE_TRIES } from './radio-bridge.ts';

beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });
import { paperStory } from './runsheet-entries.ts';
import { RunSheetStore, routePoster, type Poster, type PostOutcome, type Storage as RunStorage } from './runsheet-store.ts';

class FakePoster implements Poster {
  answer: PostOutcome = { kind: 'notYet' };
  async post(): Promise<PostOutcome> { return this.answer; }
  async fetchSheet() { return undefined; }
}

type Call = { id: string; letGo: boolean; replied: boolean; waiting: Set<(e: Error) => void> };
const calls = new AsyncLocalStorage<Call>();
const realSet = globalThis.setTimeout;
let armedBy: string[] = [];
let n = 0;
const newCall = (id = 'c' + ++n): Call => ({ id, letGo: false, replied: false, waiting: new Set() });
const letGo = (c: Call): void => { c.letGo = true; for (const w of c.waiting) w(new Error('the answer was let go before this fetch')); c.waiting.clear(); };
const asCall = async <T>(c: Call, f: () => Promise<T>): Promise<T> => { try { return await calls.run(c, f); } finally { c.replied = true; } };
const tick = async (k = 20) => { for (let i = 0; i < k; i++) await new Promise((r) => realSet(r, 1)); };

const EMPTY_DS = { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] };

/** The app module: `deck` reads are counted, and gated while `gate` is set; a call made by (or in flight for) an answer let go is rejected. */
function phone(world: { gate?: Promise<void>; ops: string[]; deck?: unknown }) {
  return { available: true, later: (r: { op: string; name?: string }) => {
    const c = calls.getStore();
    if (c?.letGo) return Promise.reject(new Error('the answer was let go before this fetch'));
    return new Promise((res, rej) => {
      c?.waiting.add(rej);
      void (async () => {
        if (r.op === 'deck' && world.gate) await world.gate;
        if (c?.letGo) return;
        c?.waiting.delete(rej);
        world.ops.push(r.op === 'deck' ? 'deck:' + r.name : r.op);
        if (r.op === 'radioFacts') return res({ at: 1_700_000_000_000, ready: false, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [] });
        if (r.op === 'deck') return res(world.deck ?? EMPTY_DS);
        return res({ ok: true });
      })();
    });
  } };
}

/** app:/data as Exact gives it to an answer: an answer let go, or one that has replied, is refused. `refuse` refuses the next n sheet reads the same way (the answer's storage wait failed);
 *  `fail` fails the next n sheet reads as the disk would (not a refusal), with `failCode`; `gate`, when set, holds the next sheet read after its bytes were read (the read began before what the test does next). */
function disk(seed: Record<string, string> = {}) {
  const files = new Map<string, Uint8Array>(Object.entries(seed).map(([k, v]) => [k, new TextEncoder().encode(v)]));
  const st = { refuse: 0, fail: 0, failCode: 'failed', reads: 0, gate: undefined as Promise<void> | undefined };
  const guard = (): void => {
    const c = calls.getStore();
    if (c && (c.letGo || c.replied)) throw Object.assign(new Error('storage.readFile() called outside an answer: it was never run. Start storage inside an answer'), { kind: 'Unavailable', code: 'failed' });
  };
  const fs = {
    readFile: async (p: string) => {
      guard();
      if (p === SHEET_FILE) {
        st.reads += 1;
        if (st.refuse > 0) { st.refuse -= 1; throw Object.assign(new Error("the answer's storage wait failed"), { kind: 'Unavailable', code: 'failed' }); }
        if (st.fail > 0) { st.fail -= 1; throw Object.assign(new Error(st.failCode === 'denied' ? 'denied: app:/data/runsheet.json is not granted' : 'Input/output error (os error 5)'), { kind: 'Unavailable', code: st.failCode }); }
      }
      const b = files.get(p); if (!b) throw Object.assign(new Error('No such file or directory (os error 2)'), { kind: 'Unavailable', code: 'ENOENT' });
      if (p === SHEET_FILE && st.gate) { const g = st.gate; st.gate = undefined; await g; guard(); }
      return b;
    },
    atomicWriteFile: async (p: string, b: Uint8Array) => { guard(); files.set(p, b); },
    rm: async (p: string) => { guard(); files.delete(p); },
    rename: async (from: string, to: string) => { guard(); const b = files.get(from); if (!b) throw Object.assign(new Error('No such file or directory (os error 2)'), { code: 'ENOENT' }); files.set(to, b); files.delete(from); },
  };
  return { files, st, storage: { fs } as never };
}

/** A sheet file with six entries ahead and their six place ops pending (never posted). */
async function sixAhead(): Promise<string> {
  let text = '';
  const mem: RunStorage = { read: async () => text || undefined, write: async (t) => { text = t; }, remove: async () => { text = ''; } };
  const s = new RunSheetStore({ storage: mem });
  for (let i = 1; i <= 6; i++) s.place(paperStory('world/story-' + i, 'Story ' + i), 'end', { by: 'listener' });
  await s.save();
  return text;
}

beforeEach(() => {
  armedBy = [];
  globalThis.setTimeout = ((fn: (...a: unknown[]) => void, ms?: number, ...a: unknown[]) => {
    const c = calls.getStore();
    if (c) armedBy.push(c.id);
    if (c?.letGo || c?.replied) throw new Error('setTimeout() is unavailable here: a timer belongs to the answer that arms it, and none is running');
    return realSet(fn, ms, ...a);
  }) as typeof setTimeout;
  resetSeam(); resetRadio(); forgetOnboarding();
});
afterEach(() => { globalThis.setTimeout = realSet; });

const ahead = async (storage: never, native: never): Promise<number> => (await asCall(newCall(), () => getRadio(storage, native, false))).rt.store.ahead().length;

describe('the run sheet is restored by a mutation, and kept as a value', () => {
  test('R1 the first answer to ask for the radio is a pulse, let go before it answers: the hold still restores the six entries', async () => {
    let open!: () => void; const world = { gate: new Promise<void>((r) => { open = r; }), ops: [] as string[] };
    const native = phone(world); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() });
    const a = newCall('pulse-A');
    const first = asCall(a, () => radioPulse(d.storage, native as never, EMPTY_DS)).catch(() => undefined);
    await tick(5);
    letGo(a); open(); await first;                                                         // A is asked again (a native touch) while its reads are out
    await asCall(newCall('hold-B'), () => radioHold(d.storage, native as never));
    expect(await ahead(d.storage, native as never)).toBe(6);
  });

  test('R2 a refused sheet read leaves the radio not restored, the pulse says hold, and the next hold restores', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() }); d.st.refuse = 1;
    await asCall(newCall(), () => radioHold(d.storage, native as never));
    expect(await ahead(d.storage, native as never)).toBe(0);
    const p = await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS));
    expect(p.hold).toBe(true);
    await asCall(newCall(), () => radioHold(d.storage, native as never));
    expect(await ahead(d.storage, native as never)).toBe(6);
    expect(d.st.reads).toBe(2);
  });

  test('R3 an absent sheet file is an empty sheet: restored once, and the hold is no longer due for it', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk();
    expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS))).hold).toBe(true);
    await asCall(newCall(), () => radioHold(d.storage, native as never));
    expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS))).hold).toBe(false);
    await asCall(newCall(), () => radioHold(d.storage, native as never));
    expect(d.st.reads).toBe(1);
  });
});

describe('the pulse reads the deck the contract read', () => {
  test('R4 no deck call in the pulse; a journal line in `ds` the pump has not read makes the hold due', async () => {
    const world = { ops: [] as string[] }; const native = phone(world); adoptNative(native as never, 'test');
    const d = disk();
    await asCall(newCall(), () => radioHold(d.storage, native as never));
    world.ops.length = 0;
    const quiet = await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS));
    expect(quiet.hold).toBe(false);
    const ds = { ...EMPTY_DS, seq: 1, journal: [{ seq: 1, type: 'remote', item: '', at: '2026-11-25T00:00:00Z', block: 0, seconds: 0, final: 0, rendered: false, end: '', command: 'next', reason: '' }] };
    const due = await asCall(newCall(), () => radioPulse(d.storage, native as never, ds));
    expect(due.hold).toBe(true);
    expect(world.ops.filter((o) => o.startsWith('deck:'))).toEqual([]);
  });
});

describe('no timer from an answer that may be let go', () => {
  test('R5 the pulses and the screens\' reads arm no timer, with ops pending in the restored sheet', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() });
    await asCall(newCall('pulse-1'), () => radioPulse(d.storage, native as never, EMPTY_DS));
    await asCall(newCall('hold'), () => radioHold(d.storage, native as never));
    await tick(5);
    await asCall(newCall('pulse-2'), () => radioPulse(d.storage, native as never, EMPTY_DS));
    await tick(5);
    expect(armedBy.filter((id) => id.startsWith('pulse'))).toEqual([]);
    expect(armedBy.filter((id) => id === 'hold')).toEqual([]);
  });

  test('R6 a post the route did not take arms no retry timer; a post Exact refused (let go) is not a failure', async () => {
    const at = { t: 1_700_000_000_000 };
    const p = new FakePoster(); p.answer = { kind: 'offline' };
    const s = new RunSheetStore({ poster: p, now: () => new Date(at.t) });
    const before = armedBy.length;
    const c = newCall('w');
    await asCall(c, async () => { s.place(paperStory('a', 'A'), 'end', { by: 'listener' }); await s.flushTask; });
    expect(armedBy.length).toBe(before);                                                   // no setTimeout: the pulse calls for the next post
    expect(s.canPost).toBe(false);                                                         // offline: it backs off
    const refused = routePoster(async () => { throw new Error('network: the answer was let go before this fetch'); });
    const s2 = new RunSheetStore({ poster: refused, now: () => new Date(at.t) });
    s2.place(paperStory('b', 'B'), 'end', { by: 'listener' }); await s2.flushTask;
    expect(s2.pending.length).toBe(1);
    expect(s2.canPost).toBe(true);                                                         // no backoff: the next pulse calls for the post at once
  });
});

describe('the sheet is read before it is changed or written to', () => {
  test('R7 a sheet act sent before any hold lands on the sheet from the file', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() });
    await asCall(newCall(), () => queueAdd(d.storage, native as never, 'end', 'story', 'world/story-7', 'Story 7', ''));
    expect(await ahead(d.storage, native as never)).toBe(7);
  });

  test('R8 no write is due while the sheet is not restored, though the writer would ask and ops are pending', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() }); d.st.refuse = 1;
    await asCall(newCall(), () => radioHold(d.storage, native as never));
    const r = await asCall(newCall(), () => getRadio(d.storage, native as never, false));
    r.writer.openAhead(false);                                                             // the writer would ask the desk now
    r.rt.store.pending.push({ op_id: 'p-x', by: 'phone', op: 'remove', id: 'x', base_version: 0 } as never);   // and a post would be made
    expect(r.writer.wouldAsk() || r.rt.store.canPost).toBe(true);
    const p = await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS));
    expect(p.write).toBe(false);
  });

  test('R11 a hold replaced while it reads (a mutation sent again lets the first go): the next restores, and the file is whole', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const six = await sixAhead();
    const d = disk({ [SHEET_FILE]: six });
    let open!: () => void; d.st.gate = new Promise<void>((res) => { open = res; });
    const a = newCall('hold-A');
    const first = asCall(a, () => radioHold(d.storage, native as never)).catch(() => undefined);
    await tick(5);
    letGo(a); open(); await first;
    await asCall(newCall('hold-B'), () => radioHold(d.storage, native as never));
    expect(await ahead(d.storage, native as never)).toBe(6);
    expect(JSON.parse(new TextDecoder().decode(d.files.get(SHEET_FILE))).sheet.entries.length).toBe(6);
  });
});

describe('a sheet that cannot be read does not hold the radio for ever', () => {
  test('R9 a read that keeps failing (not a refusal): after RESTORE_TRIES holds the file is moved aside whole, the radio is restored empty, and it is said once', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const six = await sixAhead();
    const d = disk({ [SHEET_FILE]: six }); d.st.fail = 1000;
    const lines: string[] = []; const log = console.log; console.log = (...a: unknown[]) => { lines.push(a.join(' ')); };
    try {
      for (let i = 0; i < RESTORE_TRIES - 1; i++) await asCall(newCall(), () => radioHold(d.storage, native as never));
      expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS))).hold).toBe(true);
      await asCall(newCall(), () => radioHold(d.storage, native as never));
      expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS))).hold).toBe(false);
      for (let i = 0; i < 3; i++) await asCall(newCall(), () => radioHold(d.storage, native as never));
    } finally { console.log = log; }
    expect(await ahead(d.storage, native as never)).toBe(0);
    expect(d.files.has(SHEET_FILE)).toBe(false);
    expect(new TextDecoder().decode(d.files.get(SHEET_BAD_FILE))).toBe(six);               // moved aside, not deleted
    expect(d.st.reads).toBe(RESTORE_TRIES);
    expect(lines.filter((l) => l.startsWith('radio: restore')).length).toBeLessThanOrEqual(2);   // the first failure and the giving up, not one a second
  });

  test('R9b a refusal that will not pass (denied) gives up at once', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() }); d.st.fail = 1000; d.st.failCode = 'denied';
    await asCall(newCall(), () => radioHold(d.storage, native as never));
    expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS))).hold).toBe(false);
    expect(d.files.has(SHEET_BAD_FILE)).toBe(true);
  });

  test('R9c an answer let go is not a failed read: refusals do not count toward giving up', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() }); d.st.refuse = RESTORE_TRIES + 2;
    for (let i = 0; i < RESTORE_TRIES + 2; i++) await asCall(newCall(), () => radioHold(d.storage, native as never));
    expect(d.files.has(SHEET_FILE)).toBe(true);
    await asCall(newCall(), () => radioHold(d.storage, native as never));
    expect(await ahead(d.storage, native as never)).toBe(6);
  });
});

describe('a restore that finishes after a sign-out', () => {
  test('R10 the launch restore read the old sheet, the sign-out wiped it meanwhile: nothing of it is taken or written back', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() });
    let open!: () => void; d.st.gate = new Promise<void>((res) => { open = res; });
    const h = newCall('hold');
    const hold = asCall(h, () => radioHold(d.storage, native as never)).catch(() => undefined);
    await tick(5);
    const old = await asCall(newCall(), () => getRadio(d.storage, native as never, false));
    await asCall(newCall('signout'), () => wipeRadio(d.storage));
    expect(d.files.has(SHEET_FILE)).toBe(false);
    open(); await hold; await tick(5);
    expect(old.rt.store.ahead().length).toBe(0);
    expect(d.files.has(SHEET_FILE)).toBe(false);
  });
});

describe('one hold at a time', () => {
  test('R12 the pulse that calls for a hold marks it: same-tick pulses keep hold open (no holdKick cancel), a later tick before the hold starts does not call again, and an unsent mark goes stale', async () => {
    const native = phone({ ops: [] }); adoptNative(native as never, 'test');
    const d = disk({ [SHEET_FILE]: await sixAhead() });
    expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS, 0))).hold).toBe(true);
    expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS, 0))).hold).toBe(true);  // same holdKey: keeps holdKick's after(1, holdNow) armed
    expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS, 1))).hold).toBe(false); // new holdKey while still due: no duplicate hold
    const r = await asCall(newCall(), () => getRadio(d.storage, native as never, false));
    r.holdFlag = { phase: 'due', at: -1_000_000, key: '0|0' };                              // the mark of a pulse long ago whose hold was never sent
    expect((await asCall(newCall(), () => radioPulse(d.storage, native as never, EMPTY_DS, 1))).hold).toBe(true);
  });
});
