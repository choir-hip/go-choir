// The composer's dictation controller and caret splice (design 2026-12-20, 4.4; Scripta liveComposer/useDictation).
// Failure list, written before the code:
//  C1 spliceDictation: empty inserted returns before+after; adds a space on a side only where words would run together
//     (not before closing punctuation, not when the person's own text already has the space); insertAtCaret clamps the caret.
//  C2 dictation states idle -> starting -> dictating -> stopping -> idle; the partial line is liveTextOf(confirmed, volatile);
//     elapsed comes from the passed clock fact, never a wall clock.
//  C3 starting and stopping are single-flight: a second start while starting calls the port once; a second stop while stopping calls the port once
//     and returns the final transcript once.
//  C4 the final transcript is inserted at the caret with spliceDictation spacing, preserving the existing draft text; dictation never sends anything.
//  C5 cancel discards the pending capture: no transcript is inserted and a later stop does nothing; cancel calls the port's cancel.
//  C6 errors (permission, no model, no speech heard) map to plain lines and keep the composer text; a failed start leaves no capture open.
//  C7 a sign-out wipe forgets the dictation state and tells the port to cancel.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { clock } from './clock.ts';
import {
  dictationAct, dictationSnapshot, dictationView, forgetDictation, wipeDictation,
  insertAtCaret, liveTextOf, spliceDictation, type DictationPort,
} from './composer.ts';

type PortLog = { start: number; stop: number; cancel: number; poll: number };
function fakePort(opts: { start?: () => Promise<{ ok: boolean; error?: string }>; stop?: () => Promise<{ ok: boolean; confirmed?: string; volatile?: string; error?: string }>; poll?: () => Promise<{ confirmed?: string; volatile?: string }> } = {}): { port: DictationPort; log: PortLog } {
  const log: PortLog = { start: 0, stop: 0, cancel: 0, poll: 0 };
  const port: DictationPort = {
    async start() { log.start += 1; return opts.start ? opts.start() : { ok: true }; },
    async stop() { log.stop += 1; return opts.stop ? opts.stop() : { ok: true, confirmed: 'hello world' }; },
    async cancel() { log.cancel += 1; },
    async poll() { log.poll += 1; return opts.poll ? opts.poll() : {}; },
  };
  return { port, log };
}

describe('spliceDictation and insertAtCaret', () => {
  test('C1 spacing rules from Scripta liveComposer', () => {
    expect(spliceDictation('', 'hello', '')).toBe('hello');
    expect(spliceDictation('', '', 'after')).toBe('after');
    expect(spliceDictation('before', 'hello', 'after')).toBe('before hello after');
    expect(spliceDictation('before ', 'hello', ' after')).toBe('before hello after');
    expect(spliceDictation('before', 'hello', '.')).toBe('before hello.');
    expect(spliceDictation('before', 'hello', ', yes')).toBe('before hello, yes');
    expect(spliceDictation('before', 'hello', '!')).toBe('before hello!');
    expect(spliceDictation('before', 'hello', ')')).toBe('before hello)');
    expect(spliceDictation('before', '', 'after')).toBe('beforeafter');
  });
  test('C1 insertAtCaret preserves both sides and clamps the caret', () => {
    expect(insertAtCaret('abcd', 2, 'XY')).toEqual({ text: 'ab XY cd', caret: 6 });
    expect(insertAtCaret('abcd', 0, 'XY')).toEqual({ text: 'XY abcd', caret: 3 });
    expect(insertAtCaret('abcd', 4, 'XY')).toEqual({ text: 'abcd XY', caret: 7 });
    expect(insertAtCaret('abcd', 99, 'XY')).toEqual({ text: 'abcd XY', caret: 7 });
    expect(insertAtCaret('abcd', -5, 'XY')).toEqual({ text: 'XY abcd', caret: 3 });
    expect(insertAtCaret('keep', 2, '')).toEqual({ text: 'keep', caret: 2 });
  });
});

describe('dictation controller', () => {
  test('C2 partial line, states and elapsed from the clock fact', async () => {
    forgetDictation();
    clock.ms = 100_000;
    let confirmed = '', volatile = '';
    const { port } = fakePort({ poll: async () => ({ confirmed, volatile }) });
    const started = await dictationAct('start', 'draft', 5, port, clock.ms);
    expect(started.status).toBe('dictating');
    expect(dictationView(clock.ms)).toMatchObject({ status: 'dictating', active: true, elapsed: 0 });
    confirmed = 'hello'; volatile = 'wor';
    const snap = await dictationSnapshot(clock.ms + 3_000, port);
    expect(snap.line).toBe('hello wor');
    expect(snap.elapsed).toBe(3);
    expect(liveTextOf({ confirmed: ' a ', volatile: ' b ' })).toBe('a b');
  });

  test('C3 starting and stopping are single-flight', async () => {
    forgetDictation();
    let release!: () => void;
    const gate = new Promise<void>((r) => { release = r; });
    let starts = 0, stops = 0;
    const port: DictationPort = {
      async start() { starts += 1; await gate; return { ok: true }; },
      async stop() { stops += 1; return { ok: true, confirmed: 'done' }; },
      async cancel() {},
    };
    const a = dictationAct('start', 'draft', 0, port, 0);
    const b = dictationAct('start', 'draft', 0, port, 0);
    expect(dictationView(0).status).toBe('starting');
    release();
    await Promise.all([a, b]);
    expect(starts).toBe(1);
    expect(dictationView(0).status).toBe('dictating');
    const s1 = dictationAct('stop', 'draft', 5, port, 0);
    const s2 = dictationAct('stop', 'draft', 5, port, 0);
    const [r1, r2] = await Promise.all([s1, s2]);
    expect(stops).toBe(1);
    expect([r1.inserted, r2.inserted].filter(Boolean).length).toBe(1);
    expect([r1.text, r2.text].filter((t) => t.includes('done')).length).toBe(1);
  });

  test('C4 the final transcript splices at the caret, preserves the draft, and never sends', async () => {
    forgetDictation();
    const { port, log } = fakePort({ stop: async () => ({ ok: true, confirmed: 'hello world' }) });
    await dictationAct('start', 'Ask about', 9, port, 0);
    const res = await dictationAct('stop', 'Ask about', 9, port, 0);
    expect(log).toMatchObject({ start: 1, stop: 1 });
    expect(res).toMatchObject({ status: 'idle', inserted: true, text: 'Ask about hello world', caret: 21 });
    expect(res.error).toBe('');
    const mid = await (async () => {
      forgetDictation();
      const p = fakePort({ stop: async () => ({ ok: true, confirmed: 'inserted' }) });
      await dictationAct('start', 'before after', 7, p.port, 0);
      return dictationAct('stop', 'before after', 7, p.port, 0);
    })();
    expect(mid).toMatchObject({ text: 'before inserted after', inserted: true });
    const src = readFileSync(new URL('./composer.ts', import.meta.url), 'utf8');
    expect(src).not.toContain('choirAsk');
    expect(src).not.toContain('sendAsk');
    expect(src).not.toContain('chatSend');
  });

  test('C5 cancel discards the pending capture and no later stop inserts', async () => {
    forgetDictation();
    const { port, log } = fakePort({ stop: async () => ({ ok: true, confirmed: 'must not land' }) });
    await dictationAct('start', 'draft', 5, port, 0);
    const cancelled = await dictationAct('cancel', 'draft', 5, port, 0);
    expect(cancelled).toMatchObject({ status: 'idle', inserted: false, text: 'draft', caret: 5 });
    expect(log.cancel).toBe(1);
    const after = await dictationAct('stop', 'draft', 5, port, 0);
    expect(after).toMatchObject({ status: 'idle', inserted: false, text: 'draft', caret: 5 });
    expect(log.stop).toBe(0);
  });

  test('C6 errors map to plain lines and keep the composer text', async () => {
    forgetDictation();
    const denied = fakePort({ start: async () => ({ ok: false, error: 'permission denied' }) });
    const r = await dictationAct('start', 'keep me', 4, denied.port, 0);
    expect(r).toMatchObject({ status: 'error', inserted: false, text: 'keep me', caret: 4 });
    expect(r.error.toLowerCase()).toContain('microphone');
    expect(dictationView(0).line.toLowerCase()).toContain('microphone');
    forgetDictation();
    const noModel = fakePort({ start: async () => ({ ok: false, error: 'no speech model on this phone' }) });
    const r2 = await dictationAct('start', 'keep me', 4, noModel.port, 0);
    expect(r2.error.toLowerCase()).toContain('model');
    forgetDictation();
    const silent = fakePort({ stop: async () => ({ ok: true, confirmed: '' }) });
    await dictationAct('start', 'keep me', 4, silent.port, 0);
    const r3 = await dictationAct('stop', 'keep me', 4, silent.port, 0);
    expect(r3).toMatchObject({ status: 'idle', inserted: false, text: 'keep me', caret: 4 });
    expect(r3.error.toLowerCase()).toContain('hear');
  });

  test('C7 sign-out wipe forgets the state and cancels the port', async () => {
    forgetDictation();
    const { port, log } = fakePort();
    await dictationAct('start', 'draft', 0, port, 0);
    await wipeDictation(port);
    expect(log.cancel).toBe(1);
    expect(dictationView(0)).toMatchObject({ status: 'idle', active: false, line: '' });
  });
});
