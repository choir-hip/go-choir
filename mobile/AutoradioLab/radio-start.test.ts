// A PLAIN launch has no driver whose dumps pull resources in: the radio must start from what the page itself asks. This holds the chain on the shared-code side with a fake native module:
// the pulse says the start is due once the native side says the first run is over (`ready`), and `radioHold` then opens the radio and hands the deck its first entry.
import { afterAll, beforeAll, describe, expect, test } from 'bun:test';
import { adoptNative } from './api.ts';
import { forgetOnboarding } from './onboarding.ts';
import { radioHold, radioPulse, setRadioTimeoutsForTest, wipeRadio } from './radio-bridge.ts';

const realFetch = globalThis.fetch;
beforeAll(() => {
  setRadioTimeoutsForTest({ settlePendingMs: 0, frontWaitMs: 0 });
  globalThis.fetch = (async () => { throw new Error('offline'); }) as never;
});
afterAll(async () => {
  globalThis.fetch = realFetch;
  await wipeRadio(undefined);
  setRadioTimeoutsForTest(undefined);
});

const calls: { op: string; name?: string }[] = [];
let ready = false;
let at = 1_700_000_000_000;
const native = {
  available: true,
  later: async (r: { op: string; name?: string; [k: string]: unknown }) => {
    calls.push({ op: r.op, name: r.name });
    if (r.op === 'radioFacts') return { at, ready, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [] };
    if (r.op === 'deck') return { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] };
    return {};
  },
};

describe('the radio starts in a launch nothing but the page drives', () => {
  test('not ready: nothing is due; ready: the pulse says hold, and radioHold plays the opening', async () => {
    forgetOnboarding();                        // nor the first run's memory of another test file
    await wipeRadio(undefined);                // another test file may have made the module's one radio
    adoptNative(native as never, 'test');
    await radioHold(undefined, native as never);             // the sheet is read first (a hold): until then the pulse says hold for that alone
    const before = await radioPulse(undefined, native as never);
    expect(before.hold).toBe(false);
    ready = true;
    const due = await radioPulse(undefined, native as never);
    expect(due.hold).toBe(true);
    at += 3000;                                // the front page may not come (no network here): 2 s after the first run was over the radio opens without it
    await radioHold(undefined, native as never);
    expect(calls.some((c) => c.op === 'deck' && c.name === 'deckPlay')).toBe(true);
  });
});

describe('the first run is over in shared code before native has been told', () => {
  test('native says not ready but onboarding.json says done: the start is due (nothing asked `ob`)', async () => {
    forgetOnboarding();
    await wipeRadio(undefined);
    ready = false; calls.length = 0;
    const store = { fs: { readFile: async (p: string) => { if (p.endsWith('onboarding.json')) return new TextEncoder().encode(JSON.stringify({ offered: true, skipped: false, setupDone: false, micRefused: false, topicsStarted: false, editionDone: true, voicePicked: 0 })); throw Object.assign(new Error('absent'), { code: 'ENOENT' }); }, atomicWriteFile: async () => undefined, rm: async () => undefined } };
    adoptNative(native as never, 'test');
    await radioHold(undefined, native as never);             // the sheet is read first (a hold; no sheet here): until then the pulse says hold for that alone
    forgetOnboarding(); calls.length = 0;                     // what that hold read of the first run is not what this test is about
    const due = await radioPulse(store as never, native as never);
    expect(due.hold).toBe(true);
    expect(calls.some((c) => c.op === 'obMirror')).toBe(true);             // native is told too
    // A read that FAILS (not an absent file) is not "no progress": the memory stays unloaded, nothing is written over the stored value, and the next read gets it.
    forgetOnboarding();
    let fail = true; const written: string[] = [];
    const store2 = { fs: { readFile: async (p: string) => { if (fail) throw new Error('read failed'); return new TextEncoder().encode(JSON.stringify({ offered: true, skipped: false, setupDone: false, micRefused: false, topicsStarted: false, editionDone: true, voicePicked: 0 })); }, atomicWriteFile: async (p: string) => { written.push(p); }, rm: async () => undefined } };
    expect((await radioPulse(store2 as never, native as never)).hold).toBe(false);
    expect(written.filter((p) => p.endsWith('onboarding.json'))).toEqual([]);
    fail = false; at += 3000;                    // the first pulse marked a hold due (no hold ran here): the mark goes stale
    expect((await radioPulse(store2 as never, native as never)).hold).toBe(true);
  });
});
