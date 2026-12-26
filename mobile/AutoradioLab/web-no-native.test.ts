// Exact Web has no native module and no player. Failure list, written first:
//  N1 with no player the radio must not ask for a hold over and over: the entry on air never reaches a deck, so "not in the deck" stayed due for ever (about 800 holds in seconds in a browser).
//  N2 with no player the desk is not asked for a programme again and again; nothing is due once the sheet is read and the radio has started.
//  N3 a deck whose package is not bound says so (`absent`); one that answers, or fails for another reason, does not.
//  N4 web offers no voice or player control, and no sign-in that nothing here can finish; other platforms are unchanged.
//  N5 the first run (voice setup) is not offered on web.
import { afterAll, beforeAll, describe, expect, test } from 'bun:test';
import { accountState } from './account-state.ts';
import { adoptNative, resetSeam } from './api.ts';
import { nativeDeck, setDeckPortForTest } from './deck-native.ts';
import { nativeOps } from './native-answers.ts';
import { forgetOnboarding, onboardingAct } from './onboarding.ts';
import { radioHold, radioPulse, setRadioTimeoutsForTest, wipeRadio } from './radio-bridge.ts';
import { resetWebRoute } from './web-route.ts';

beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0, frontWaitMs: 0 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });

const absent = async (): Promise<never> => { throw Object.assign(new Error('not bound'), { name: 'NotSupportedError' }); };

describe('a host with no player', () => {
  test('N3 the deck says it is absent only after NotSupportedError', async () => {
    const none = nativeDeck(absent);
    expect(none.absent?.()).toBe(false);
    await none.state();
    expect(none.absent?.()).toBe(true);
    const broken = nativeDeck(async () => { throw new Error('bridge'); });
    await broken.state().catch(() => undefined);
    expect(broken.absent?.()).toBe(false);
    // a start is not waited for (and `deckState` answers a silent default on web): the refusal arrives later, through the callback
    const late = nativeDeck(async (name, _args, onAbsent) => { if (name === 'deckPlay') onAbsent?.(); return {}; });
    await late.state();
    expect(late.absent?.()).toBe(false);
    await late.play({} as never);
    expect(late.absent?.()).toBe(true);
  });

  test('N1 N2 after the radio has started, later ticks call for no hold and no write', async () => {
    forgetOnboarding();
    await wipeRadio(undefined);
    let at = 1_700_000_000_000;
    const native = { available: true, later: async (r: { op: string }) => (r.op === 'radioFacts' ? { at, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [] } : {}) };
    adoptNative(native as never, 'test');
    setDeckPortForTest(() => nativeDeck(absent));
    const realFetch = globalThis.fetch;
    globalThis.fetch = (async () => { throw new Error('offline'); }) as never;      // no network: the radio starts from what it holds
    try {
      await radioHold(undefined, native as never);             // the sheet is read and the deck found absent
      at += 3000;
      await radioPulse(undefined, native as never, undefined, 1);
      await radioHold(undefined, native as never);             // the start, once
      let holds = 0;
      for (let tick = 2; tick < 12; tick++) {
        at += 1000;
        const p = await radioPulse(undefined, native as never, undefined, tick);
        if (p.hold) holds += 1;
        expect(p.live).toBe(false);
      }
      expect(holds).toBe(0);
    } finally {
      globalThis.fetch = realFetch;
      setDeckPortForTest(undefined);
      await wipeRadio(undefined);
      resetSeam();
    }
  }, 30_000);
});

describe('what web offers', () => {
  test('N4 no voice or player op on web beyond the shared deck\'s radio speed; iPhone answers all', () => {
    expect(nativeOps('web')).toEqual({ known: true, all: false, ops: ['radioSpeed'] });
    expect(nativeOps('ios')).toEqual({ known: true, all: true, ops: [] });
  });

  test('N4 no key on web: no sign-in line and no action', async () => {
    resetSeam();
    adoptNative({ available: true, later: async () => ({ state: 'absent' }) } as never, 'test');
    expect(await accountState('', '', 'native', 'web')).toMatchObject({ state: 'noSignIn', message: '', action: '' });
    expect(await accountState('', '', 'native', 'ios')).toMatchObject({ state: 'signedOut', action: 'signIn' });
    resetSeam();
  });

  test('N5 the first run is not offered on web', async () => {
    forgetOnboarding();
    resetWebRoute();
    const opened: string[] = [];
    const g = globalThis as { choirWeb?: unknown };
    g.choirWeb = { href: () => 'https://choir.news/exact/', replace: () => undefined, onPop: () => undefined };
    try {
      await onboardingAct('offer', '', '', 'radio:', { openPage: async (a: string) => { opened.push(a); } } as never);
      expect(opened).toEqual([]);
    } finally { delete g.choirWeb; resetWebRoute(); forgetOnboarding(); }
  });
});

describe('the pages ask before drawing a microphone control', () => {
  test('N6 both Take buttons are gated off in a browser, and only there', async () => {
    const spine = await Bun.file(new URL('./spine.contract', import.meta.url)).text();
    const radio = await Bun.file(new URL('./radio.contract', import.meta.url)).text();
    expect(spine).toContain('derive inBrowser = hpg.platform == "web"');
    expect(radio.match(/testId="radio-take-start"/g)?.length).toBe(2);
    expect(radio).toContain('if rp.onAir == false and tp.state == "idle" and not inBrowser');
    expect(radio).toContain('if tp.state == "idle" and not inBrowser');
  });
});
