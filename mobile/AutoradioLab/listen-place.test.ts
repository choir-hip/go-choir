// The listener's place file (listen-place.ts): what the relaunch reads to decide whether the radio plays on its own (owner, 2026-12-18: "Opening the app should autoplay even if
// it was last paused if the pause was like 5+ minutes ago"). The failure list, written first; each line has a test below.
//  A1  a place carries `pausedAt` (epoch ms) and it round-trips; anything that is not a finite positive number decodes to no `pausedAt`; an unpaused place never carries one.
//  A2  a place written before `pausedAt` existed still decodes (no `pausedAt`).
//  A3  `shouldAutoplayOnLaunch`: nothing saved or not paused plays; a pause under five minutes old does not; five minutes or more does; a pause with no known time, or no device time now, does not
//      (the conservative side: never blast sound over a listener who may have just paused).
//  A4  `placeDue` does not call a write every pulse while the pause stands, but writes once to stamp a pause saved with no time.
import { describe, expect, test } from 'bun:test';
import { AUTOPLAY_AFTER_PAUSE_MS, decodePlace, encodePlace, placeDue, shouldAutoplayOnLaunch, PLACE_EVERY_MS, type ListenPlace } from './listen-place.ts';

const p = (o: Partial<ListenPlace> = {}): ListenPlace => ({ id: 'a', seconds: 10, para: 0, digest: '', paused: false, ...o });
const T0 = 1_800_000_000_000;

describe('the place file', () => {
  test('A1 pausedAt round-trips; bad values decode to none; an unpaused place carries none', () => {
    expect(decodePlace(encodePlace(p({ paused: true, pausedAt: T0 })))).toEqual(p({ paused: true, pausedAt: T0 }));
    for (const bad of [0, -5, 1.5, NaN, Infinity, 'x', null, undefined]) {
      const text = JSON.stringify({ id: 'a', seconds: 1, para: 0, digest: '', paused: true, pausedAt: bad });
      expect(decodePlace(text)?.pausedAt).toBeUndefined();
    }
    expect(encodePlace(p({ paused: false, pausedAt: T0 }))).not.toContain('pausedAt');
    expect(decodePlace(JSON.stringify({ id: 'a', seconds: 1, para: 0, digest: '', paused: false, pausedAt: T0 }))?.pausedAt).toBeUndefined();
    expect(encodePlace(p({ paused: true }))).not.toContain('pausedAt');
  });
  test('A2 a place written before pausedAt existed still decodes', () => {
    expect(decodePlace('{"id":"a","seconds":4,"para":1,"digest":"d","paused":true}')).toEqual({ id: 'a', seconds: 4, para: 1, digest: 'd', paused: true });
  });
});

describe('autoplay on launch', () => {
  test('A3 five minutes of pause is the line', () => {
    expect(AUTOPLAY_AFTER_PAUSE_MS).toBe(5 * 60 * 1000);
    expect(shouldAutoplayOnLaunch(undefined, T0)).toBe(true);
    expect(shouldAutoplayOnLaunch(p(), T0)).toBe(true);
    const paused = (agoMs: number | undefined) => p({ paused: true, ...(agoMs === undefined ? {} : { pausedAt: T0 - agoMs }) });
    expect(shouldAutoplayOnLaunch(paused(2 * 60_000), T0)).toBe(false);
    expect(shouldAutoplayOnLaunch(paused(AUTOPLAY_AFTER_PAUSE_MS - 1), T0)).toBe(false);
    expect(shouldAutoplayOnLaunch(paused(AUTOPLAY_AFTER_PAUSE_MS), T0)).toBe(true);
    expect(shouldAutoplayOnLaunch(paused(6 * 60_000), T0)).toBe(true);
    expect(shouldAutoplayOnLaunch(paused(undefined), T0)).toBe(false);               // a place from before pausedAt: stays paused
    expect(shouldAutoplayOnLaunch(p({ paused: true, pausedAt: 0 }), T0)).toBe(false);
    expect(shouldAutoplayOnLaunch(paused(6 * 60_000), 0)).toBe(false);                // no device time: never blast
    expect(shouldAutoplayOnLaunch(p({ paused: true, pausedAt: T0 + 60_000 }), T0)).toBe(false);   // a pause in the future (clock moved): not stale
  });
  test('A4 a standing pause is not rewritten every pulse; a legacy pause or fresh pause timestamp writes once', () => {
    const saved = p({ paused: true, pausedAt: T0 });
    expect(placeDue(saved, p({ paused: true, pausedAt: T0 }), T0 + PLACE_EVERY_MS * 10, T0)).toBe(false);      // standing pause: same stamp, zero churn
    expect(placeDue(saved, p({ paused: true, pausedAt: T0 + 90_000 }), T0 + 90_000, T0)).toBe(true);         // a fresh pause replacing an unflushed older pause writes its new stamp at once
    expect(placeDue(p({ paused: true }), p({ paused: true, pausedAt: T0 }), T0, T0)).toBe(true);             // a legacy pause: stamped once
    expect(placeDue(p({ paused: true }), p({ paused: true }), T0, T0)).toBe(false);                          // no device time to stamp with: nothing to write
    expect(placeDue(p(), p({ paused: true, pausedAt: T0 }), T0, T0)).toBe(true);                             // a new pause
  });
});
