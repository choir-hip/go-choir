// Failure list for deck-web.ts (written before the module): the browser DeckPort over mesm-tts speech and HTML audio.
//  W1 play() on a speech item opens playback synchronously with the chosen voice, emits started + sounding, sets why
//     playing and advances seconds; the place names the entry and its text digest.
//  W2 pause() / resume() move why between playing and paused_listener, pause/resume the player and freeze/advance seconds.
//  W3 a speech item that ends emits ended (finished, rendered) and auto-advances through held items, then empty.
//  W4 skip() emits ended (skipped) and advances to the next held item; play() while playing emits ended (replaced).
//  W5 audio items respect start, end (auto-advance at end), clearEnd, seekTo/seekBy and failed-audio recovery.
//  W6 ack() trims acknowledged journal lines monotonically; wipe() stops playback and clears current, held and journal.
//  W7 effectiveDeckState prefers live webDeck() state on web (even over the empty substitute) and is undefined on a
//     non-browser host; a voice choice is picked up on the next play and reset to Heart at sign-out.
//  W8 browser audio: one shared AudioContext across auto-advance; a suspended or not-yet-unlocked context never claims
//     playing nor emits sounding; pause during a pending play() rejection (AbortError) never fails or advances; a
//     persisted voice choice is loaded after a page reload before speaking.
//  W10 multi-voice DJ rotation (written before the change): consecutive speech items rotate voices naturally without
//     repeating, measure switch time, and record diversity metrics; explicit accessibility pins and fixed overrides
//     stay fixed; compact devices use the four-voice cast; wipe resets cast and metrics; next held speech voice prefetches.
//  W11 review fixes (written before the change):
//     B1 a rotated voice that fails to load/synthesize before sound is dropped from the session cast and the SAME item
//        replays in the last good voice (or Heart), never failing the item or stopping the deck.
//     R1 replaying the same itemId 3x keeps one voice.
//     R2 a rapid skip aborts the superseded voice fetch signal.
//     R3 saveData/2g/slow-2g keeps Autoradio on Heart with 0 speculative prefetch.
//     R4 play()-then-enqueue() (runtime order) triggers prefetch for the enqueued rotated voice without duplicate fetches.
//     R5 switchMs is stamped at the real first sound onset even with no poll over a 45 s segment, excluding paused time.
import { afterEach, describe, expect, test } from 'bun:test';
import { item, type DeckItem } from './deck.ts';
import { createWebDeck, estimateSpeechSeconds, isWebDeckHost, setWebDeckForTest, unlockWebAudio, webDeck, type SpeechPlayer, type WebAudioElement } from './deck-web.ts';
import { deckPort, effectiveDeckState } from './deck-native.ts';
import { currentVoiceId, forgetVoiceChoice, saveVoiceChoice, wipeVoiceChoice } from './voice-choice.ts';
import { forgetWebSpeed, saveWebSpeed } from './web-speed.ts';
import { createWebAudioOutput, createWebMesmLoader, MesmTtsPlayer, resetSharedWebAudioForTest, type MesmOutcome, type MesmReport } from './mesm-tts.ts';
import { radioMove, resetRadio } from './radio-bridge.ts';
import { RadioRuntime } from './radio-runtime.ts';
import type { Entry } from './runsheet-model.ts';
import { resetTelemetryForTest, voiceRotationStats } from './telemetry.ts';

const tick = () => new Promise((r) => setTimeout(r, 0));

function fakeSpeech(onPlay?: () => void) {
  const calls: { text: string; voice: string; speed?: number }[] = [];
  const setSpeeds: number[] = [];
  const log: string[] = [];
  // What has been heard, as media seconds of the text: a sample is heard as soon as play is called; `hear` moves it on.
  let heard = { media: 0, samples: 0, words: '' };
  let finish: ((o: MesmOutcome) => void) | undefined;
  let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
  const player: SpeechPlayer = {
    play(text, voice, speed) {
      calls.push({ text, voice, speed }); heard = { media: 0, samples: 1, words: text }; log.push('play');
      report = { ...report, playback: 'playing' };
      onPlay?.();
      return new Promise<MesmOutcome>((r) => { finish = r; });
    },
    pause() { log.push('pause'); report = { ...report, playback: 'paused' }; },
    resume() { log.push('resume'); report = { ...report, playback: 'playing' }; },
    stop() { log.push('stop'); report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
    setSpeed(speed) { setSpeeds.push(speed); },
    report: () => report,
    progress: () => ({ heard: heard.samples > 0, samples: heard.samples, at: heard.samples > 0 ? Math.min(1, heard.media / estimateSpeechSeconds(heard.words)) : 0 }),
  };
  return {
    player, calls, setSpeeds, log,
    hear: (media: number) => { heard = { ...heard, media: heard.media + media, samples: heard.samples + 24000 }; },
    finish: (o: MesmOutcome = 'ended') => { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.(o); },
  };
}

class FakeAudio implements WebAudioElement {
  src: string; currentTime = 0; duration = 0; playbackRate = 1; ended = false; preload = '';
  played = 0; paused = 0; playResult: Promise<void> | void = undefined;
  private listeners = new Map<string, (() => void)[]>();
  constructor(url: string) { this.src = url; }
  play(): Promise<void> | void { this.played += 1; return this.playResult; }
  pause(): void { this.paused += 1; }
  addEventListener(type: string, fn: () => void): void { const l = this.listeners.get(type) ?? []; l.push(fn); this.listeners.set(type, l); }
  removeEventListener(type: string, fn: () => void): void { const l = this.listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); }
  emit(type: string): void { for (const fn of [...(this.listeners.get(type) ?? [])]) fn(); }
}

function fakeAudio() {
  const elements: FakeAudio[] = [];
  return { elements, createAudio: (url: string) => { const el = new FakeAudio(url); elements.push(el); return el; } };
}

const speech = (id: string, text = 'One two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen.'): DeckItem =>
  item({ id, kind: 'speech', title: id, paragraphs: text, segment: 'story' });
const audio = (id: string, o: Partial<DeckItem> = {}): DeckItem =>
  item({ id, kind: 'audio', title: id, url: `https://example.test/${id}.mp3`, ...o });

function mem() {
  const files = new Map<string, Uint8Array>();
  const fs = {
    atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b; },
    stat: async (p: string) => { if (!files.has(p)) throw new Error('ENOENT'); return { size: 1, modifiedMs: 0 }; },
    rm: async (p: string) => { if (!files.delete(p)) throw new Error('ENOENT'); },
  };
  return { files, fs, storage: { fs, sqlite: {} } as never };
}

const globals = globalThis as typeof globalThis & { AudioContext?: unknown };
const originalAudioContext = globals.AudioContext;
afterEach(() => {
  setWebDeckForTest(undefined);
  forgetVoiceChoice();
  forgetWebSpeed();
  if (originalAudioContext === undefined) delete globals.AudioContext; else globals.AudioContext = originalAudioContext;
});

describe('W1 speech playback', () => {
  test('play opens synchronously with the chosen voice, emits started + sounding, and seconds advance', async () => {
    let now = 1000;
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => now, voice: () => 'maeve' });
    const p = deck.play(speech('s1'));
    expect(f.calls).toHaveLength(1);                       // the player was opened in the tap's turn, before any await
    expect(f.calls[0].voice).toBe('maeve');
    const s = await p;
    expect(s.why).toBe('playing');
    expect(s.item).toBe('s1');
    expect(s.duration).toBeGreaterThan(2);
    expect(s.journal.map((l) => l.type)).toEqual(['started', 'sounding']);
    expect(s.journal.map((l) => l.seq)).toEqual([1, 2]);
    expect(s.journal[0]).toMatchObject({ item: 's1', type: 'started' });
    expect(s.journal[1]).toMatchObject({ item: 's1', type: 'sounding', rendered: true });
    expect(s.place.entry).toBe('s1');
    expect(s.place.digest).toMatch(/^\d+:[0-9a-f]{8}$/);
    expect(s.place.length).toBe(speech('s1').paragraphs.length);
    f.hear(2);
    now += 2000;
    const s2 = await deck.state();
    expect(s2.seconds).toBeCloseTo(2, 1);
    expect(s2.place.seconds).toBeCloseTo(2, 1);
  });
});

describe('W2 pause and resume', () => {
  test('pause freezes seconds and resumes from the same place', async () => {
    let now = 0;
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => now });
    await deck.play(speech('s1'));
    f.hear(1);
    now += 1000;
    const paused = await deck.act('pause');
    expect(paused.why).toBe('paused_listener');
    expect(f.log).toContain('pause');
    const frozen = paused.seconds;
    expect(frozen).toBeCloseTo(1, 1);
    now += 5000;
    expect((await deck.state()).seconds).toBeCloseTo(frozen, 5);
    const resumed = await deck.act('resume');
    expect(resumed.why).toBe('playing');
    expect(f.log).toContain('resume');
    f.hear(1);
    now += 1000;
    expect((await deck.state()).seconds).toBeCloseTo(frozen + 1, 1);
  });
});

describe('W3 auto-advance', () => {
  test('a speech item that ends emits finished and plays the next held item, then empty', async () => {
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0 });
    await deck.play(speech('s1'));
    await deck.enqueue(speech('s2'));
    f.finish('ended');
    await tick();
    const s = await deck.state();
    expect(s.item).toBe('s2');
    expect(s.why).toBe('playing');
    const ended1 = s.journal.find((l) => l.type === 'ended' && l.item === 's1');
    expect(ended1).toMatchObject({ end: 'finished', rendered: true });
    expect(s.journal.some((l) => l.type === 'started' && l.item === 's2')).toBe(true);
    expect(f.calls).toHaveLength(2);
    f.finish('ended');
    await tick();
    const e = await deck.state();
    expect(e.why).toBe('empty');
    expect(e.item).toBe('');
    expect(e.journal.find((l) => l.type === 'ended' && l.item === 's2')).toMatchObject({ end: 'finished', rendered: true });
  });
});

describe('W4 skip and replace', () => {
  test('skip emits skipped and advances; play while playing emits replaced and cuts', async () => {
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0 });
    await deck.play(speech('s1'));
    await deck.enqueue(speech('s2'));
    const skipped = await deck.act('skip');
    expect(skipped.item).toBe('s2');
    expect(skipped.why).toBe('playing');
    expect(skipped.journal.find((l) => l.type === 'ended' && l.item === 's1')).toMatchObject({ end: 'skipped' });
    expect(skipped.journal.some((l) => l.type === 'started' && l.item === 's2')).toBe(true);
    const replaced = await deck.play(speech('s4'));
    expect(replaced.item).toBe('s4');
    expect(replaced.why).toBe('playing');
    expect(replaced.journal.find((l) => l.type === 'ended' && l.item === 's2')).toMatchObject({ end: 'replaced' });
    expect(replaced.journal.some((l) => l.type === 'started' && l.item === 's4')).toBe(true);
    expect(f.log).toContain('stop');
  });
});

describe('W5 audio items', () => {
  test('start is seeked, end auto-advances, and ended is finished rendered', async () => {
    const a = fakeAudio();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, createAudio: a.createAudio, now: () => 0 });
    await deck.enqueue(audio('next'));
    const s = await deck.play(audio('clip', { start: 10, end: 20 }));
    const el = a.elements[0];
    expect(el.src).toBe('https://example.test/clip.mp3');
    expect(el.currentTime).toBe(10);
    expect(el.played).toBe(1);
    expect(s.why).toBe('playing');
    expect(s.seconds).toBe(10);
    expect(s.duration).toBe(20);
    expect(s.journal.map((l) => l.type)).toEqual(['started', 'sounding']);
    el.currentTime = 15;
    expect((await deck.state()).seconds).toBe(15);
    el.currentTime = 20;
    el.emit('timeupdate');
    const after = await deck.state();
    expect(after.item).toBe('next');
    expect(after.why).toBe('playing');
    expect(after.journal.find((l) => l.type === 'ended' && l.item === 'clip')).toMatchObject({ end: 'finished', rendered: true, seconds: 20 });
    expect(a.elements).toHaveLength(2);
  });

  test('clearEnd lets the episode run on past the clip end', async () => {
    const a = fakeAudio();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, createAudio: a.createAudio, now: () => 0 });
    await deck.play(audio('clip', { start: 5, end: 10 }));
    const el = a.elements[0];
    el.duration = 100;
    await deck.act('clearEnd');
    el.currentTime = 10;
    el.emit('timeupdate');
    const s = await deck.state();
    expect(s.item).toBe('clip');
    expect(s.why).toBe('playing');
    expect(s.duration).toBe(100);
    el.currentTime = 100;
    el.emit('timeupdate');
    const e = await deck.state();
    expect(e.item).toBe('');
    expect(e.why).toBe('empty');
    expect(e.journal.find((l) => l.type === 'ended' && l.item === 'clip')).toMatchObject({ end: 'finished', rendered: true });
  });

  test('seekTo and seekBy move the element and seconds', async () => {
    const a = fakeAudio();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, createAudio: a.createAudio, now: () => 0 });
    await deck.play(audio('ep', { start: 0 }));
    const el = a.elements[0];
    el.duration = 100;
    await deck.act('seekTo', 30);
    expect(el.currentTime).toBe(30);
    expect((await deck.state()).seconds).toBe(30);
    await deck.act('seekBy', -5);
    expect(el.currentTime).toBe(25);
    expect((await deck.state()).seconds).toBe(25);
    await deck.act('seekTo', 999);
    expect(el.currentTime).toBe(100);
  });

  test('an audio error emits failed and advances to the next held item', async () => {
    const a = fakeAudio();
    const f = fakeSpeech();
    const elements = a.elements;
    const createAudio = (url: string) => {
      const el = new FakeAudio(url);
      if (url.endsWith('/bad.mp3')) el.play = () => { throw new Error('NotAllowedError'); };
      elements.push(el);
      return el;
    };
    const deck = createWebDeck({ player: f.player, createAudio, now: () => 0 });
    await deck.enqueue(audio('good'));
    await deck.play(audio('bad'));
    const s = await deck.state();
    expect(s.item).toBe('good');
    expect(s.why).toBe('playing');
    const ended = s.journal.find((l) => l.type === 'ended' && l.item === 'bad');
    expect(ended).toMatchObject({ end: 'failed', rendered: false, reason: 'NotAllowedError' });
    expect(a.elements).toHaveLength(2);
  });
});

describe('W6 ack and wipe', () => {
  test('ack trims acknowledged lines monotonically and wipe stops and clears everything', async () => {
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0 });
    const s0 = await deck.play(speech('s1'));
    expect(s0.seq).toBe(2);
    const a1 = await deck.ack(1);
    expect(a1.acked).toBe(1);
    expect(a1.journal.every((l) => l.seq > 1)).toBe(true);
    expect(a1.journal.map((l) => l.seq)).toEqual([2]);
    const a0 = await deck.ack(0);
    expect(a0.acked).toBe(1);
    const all = await deck.ack(999);
    expect(all.acked).toBe(2);
    expect(all.journal).toEqual([]);
    await deck.enqueue(speech('s2'));
    const w = await deck.wipe();
    expect(w).toMatchObject({ why: 'empty', item: '', held: [], journal: [], seq: 0, acked: 0 });
    expect(f.log).toContain('stop');
    const s1 = await deck.play(speech('s3'));
    expect(s1.journal.map((l) => l.seq)).toEqual([1, 2]);
  });
});

describe('W7 wiring and voice choice', () => {
  test('effectiveDeckState prefers live web state on web and is undefined on a non-browser host', async () => {
    delete globals.AudioContext;
    expect(isWebDeckHost()).toBe(false);
    expect(effectiveDeckState({})).toBeUndefined();
    expect(effectiveDeckState(undefined)).toBeUndefined();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0 });
    setWebDeckForTest(deck);
    globals.AudioContext = class FakeAudioContext {};
    try {
      expect(isWebDeckHost()).toBe(true);
      unlockWebAudio();
      expect(deckPort()).toBe(deck);
      await webDeck().play(speech('w1'));
      expect(effectiveDeckState({})?.item).toBe('w1');
      expect(effectiveDeckState(undefined)?.item).toBe('w1');
      const substitute = { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, place: { entry: '', digest: '', start: 0, length: 0, seconds: 0, total: 0 }, held: [], seq: 0, acked: 0, journal: [] };
      expect(effectiveDeckState(substitute)?.item).toBe('w1');
    } finally {
      setWebDeckForTest(undefined);
    }
  });

  test('a voice choice is used on the next play and reset to Heart at sign-out', async () => {
    const m = mem();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0 });
    expect(await saveVoiceChoice(m.storage, 'maeve')).toBe(true);
    expect(currentVoiceId()).toBe('maeve');
    await deck.play(speech('v1'));
    expect(f.calls[0].voice).toBe('maeve');
    await wipeVoiceChoice(m.storage);
    expect(currentVoiceId()).toBe('heart');
    await deck.play(speech('v2'));
    expect(f.calls[1].voice).toBe('heart');
  });
});

describe('W8 browser audio unlock, shared context and pause races', () => {
  // Failure list: the first press opens nothing and says nothing (Exact's own `requestIdleCallback` throws, seen live 2026-12-24); Safari waits and is
  // then refused; Chromium does not wait, or opens twice; a page without the bridge, or one that fails, opens nothing.
  test('the first press opens the audio output: when the page is idle if it can say so, else at once', () => {
    const g = globalThis as { window?: unknown; choirWeb?: unknown; requestIdleCallback?: unknown }, before = [g.window, g.choirWeb, g.requestIdleCallback, globals.AudioContext];
    let made = 0;
    class Context { currentTime = 0; destination = {}; state = 'running'; constructor() { made += 1; } async resume() { /* no-op */ } }
    const throws = () => { throw new Error('unavailable in data sources'); };
    try {
      g.requestIdleCallback = throws;
      for (const [bridge, atOnce] of [[undefined, true], [{}, true], [{ idle: () => false }, true], [{ idle: throws }, true], [{ idle: (f: () => void) => { f(); return true; } }, true], ['waits', false]] as const) {
        const waits: (() => void)[] = [], presses: (() => void)[] = [];
        g.choirWeb = bridge === 'waits' ? { idle: (f: () => void) => { waits.push(f); return true; } } : bridge;
        g.window = { addEventListener: (type: string, f: () => void) => { if (type === 'pointerdown' || type === 'keydown') presses.push(f); } };
        globals.AudioContext = Context as never; resetSharedWebAudioForTest(); made = 0;
        setWebDeckForTest(createWebDeck({ player: fakeSpeech().player, now: () => 0 })); webDeck();
        expect(presses).toHaveLength(2);
        presses[0](); presses[1]();
        expect(made).toBe(atOnce ? 1 : 0); expect(waits).toHaveLength(atOnce ? 0 : 1);
        waits[0]?.(); expect(made).toBe(1);
        presses[0](); expect(waits).toHaveLength(atOnce ? 0 : 2); waits[1]?.(); expect(made).toBe(1);
      }
    } finally { setWebDeckForTest(undefined); [g.window, g.choirWeb, g.requestIdleCallback] = before; globals.AudioContext = before[3] as never; if (before[0] === undefined) delete g.window; if (before[1] === undefined) delete g.choirWeb; if (before[2] === undefined) delete g.requestIdleCallback; resetSharedWebAudioForTest(); }
  });

  test('auto-advancing from item A to item B reuses the SAME shared AudioContext (constructed once)', async () => {
    let made = 0, closed = 0;
    class CountingContext {
      currentTime = 0; destination = {}; state = 'running';
      constructor() { made += 1; }
      createBuffer(_c: number, length: number, rate: number) { return { duration: length / rate, copyToChannel: () => undefined }; }
      createBufferSource() {
        const s = {
          buffer: null as null | { duration: number }, onended: null as null | (() => void), connect: () => undefined,
          start: () => { s.onended?.(); }, stop: () => undefined, disconnect: () => undefined,
        };
        return s;
      }
      async suspend() { /* no-op */ }
      async resume() { /* no-op */ }
      async close() { closed += 1; }
    }
    globals.AudioContext = CountingContext as never;
    resetSharedWebAudioForTest();
    expect(unlockWebAudio()).toBe(true);
    expect(made).toBe(1);
    const engine = {
      synth: (sentence: string) => sentence.startsWith('Two') ? new Promise<Float32Array>(() => undefined) : Promise.resolve(new Float32Array(240).fill(0.3)),
    };
    const deck = createWebDeck({
      createPlayer: () => new MesmTtsPlayer({ load: async () => engine, open: () => createWebAudioOutput() }),
      now: () => 0,
    });
    await deck.enqueue(speech('b', 'Two thing.'));
    await deck.play(speech('a', 'One thing.'));
    for (let i = 0; i < 100 && (await deck.state()).item !== 'b'; i++) await new Promise((r) => setTimeout(r, 5));
    const st = await deck.state();
    expect(st.item).toBe('b');
    expect(st.why).toBe('starting');                                        // b's words are still being made
    expect(st.journal.find((l) => l.type === 'ended' && l.item === 'a')).toMatchObject({ end: 'finished', rendered: true });
    expect(made).toBe(1);                                                   // the second item reused the first context
    expect(closed).toBe(0);
    await deck.act('stop');
    expect(closed).toBe(0);
    expect(made).toBe(1);
  });

  test('web launch before any user gesture does not start speech, claim playing nor emit sounding', async () => {
    class UncreatedContext {
      currentTime = 0; destination = {}; state = 'running';
      async suspend() { /* no-op */ }
      async resume() { /* no-op */ }
      async close() { /* no-op */ }
    }
    globals.AudioContext = UncreatedContext as never;
    resetSharedWebAudioForTest();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0 });
    const s = await deck.play(speech('s1'));
    expect(s.why).toBe('paused_listener');
    expect(s.item).toBe('s1');
    expect(s.journal.some((l) => l.type === 'sounding')).toBe(false);
    expect(f.calls).toHaveLength(0);
    unlockWebAudio();                                                       // the listener's gesture
    const r = await deck.act('resume');
    expect(r.why).toBe('playing');
    expect(f.calls).toHaveLength(1);
    expect(r.journal.some((l) => l.type === 'sounding')).toBe(true);
  });

  test('a suspended AudioContext never emits sounding nor leaves why playing; Play resumes once running', async () => {
    let state = 'suspended';
    class SuspendedContext {
      currentTime = 0; destination = {};
      get state() { return state; }
      async suspend() { /* no-op */ }
      async resume() { /* stays suspended until the browser allows it */ }
      async close() { /* no-op */ }
    }
    globals.AudioContext = SuspendedContext as never;
    resetSharedWebAudioForTest();
    unlockWebAudio();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0 });
    const s = await deck.play(speech('s1'));
    expect(s.why).toBe('paused_listener');
    expect(s.journal.some((l) => l.type === 'sounding')).toBe(false);
    expect(f.calls).toHaveLength(0);
    const r = await deck.act('resume');
    expect(r.why).toBe('paused_listener');
    expect(r.journal.some((l) => l.type === 'sounding')).toBe(false);
    expect(f.calls).toHaveLength(0);
    state = 'running';
    const resumed = await deck.act('resume');
    expect(resumed.why).toBe('playing');
    expect(f.calls).toHaveLength(1);
    expect(resumed.journal.some((l) => l.type === 'sounding')).toBe(true);
  });

  test('pause during a pending el.play() AbortError never fails the item nor starts the next', async () => {
    const elements: FakeAudio[] = [];
    let rejectPlay: ((e: unknown) => void) | undefined;
    const createAudio = (url: string) => {
      const el = new FakeAudio(url);
      el.playResult = new Promise<void>((_, reject) => { rejectPlay = reject; });
      elements.push(el);
      return el;
    };
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, createAudio, now: () => 0 });
    await deck.play(audio('a'));
    await deck.enqueue(audio('b'));
    expect(elements).toHaveLength(1);
    const paused = await deck.act('pause');
    expect(paused.why).toBe('paused_listener');
    expect(paused.item).toBe('a');
    rejectPlay!(Object.assign(new Error('The play() request was interrupted by a call to pause().'), { name: 'AbortError' }));
    await tick();
    const s = await deck.state();
    expect(s.why).toBe('paused_listener');
    expect(s.item).toBe('a');
    expect(s.journal.some((l) => l.type === 'ended' && l.end === 'failed')).toBe(false);
    expect(s.journal.some((l) => l.type === 'started' && l.item === 'b')).toBe(false);
    expect(elements).toHaveLength(1);
  });

  test('a non-abort el.play() rejection after pause also leaves the item paused, not failed', async () => {
    const elements: FakeAudio[] = [];
    let rejectPlay: ((e: unknown) => void) | undefined;
    const createAudio = (url: string) => {
      const el = new FakeAudio(url);
      el.playResult = new Promise<void>((_, reject) => { rejectPlay = reject; });
      elements.push(el);
      return el;
    };
    const deck = createWebDeck({ player: fakeSpeech().player, createAudio, now: () => 0 });
    await deck.play(audio('a'));
    await deck.enqueue(audio('b'));
    await deck.act('pause');
    rejectPlay!(new Error('late failure'));
    await tick();
    const s = await deck.state();
    expect(s.why).toBe('paused_listener');
    expect(s.item).toBe('a');
    expect(s.journal.some((l) => l.type === 'ended' && l.end === 'failed')).toBe(false);
    expect(elements).toHaveLength(1);
  });

  test('unlockWebAudio while speech is paused never un-pauses or auto-advances; explicit resume finishes and advances', async () => {
    type Rec = { stopped: boolean; onended: null | (() => void) };
    const started: Rec[] = [];
    class StatefulContext {
      currentTime = 0; destination = {}; state: 'suspended' | 'running' = 'suspended';
      createBuffer(_c: number, length: number, rate: number) { return { duration: length / rate, copyToChannel: () => undefined }; }
      createBufferSource() {
        const rec: Rec = { stopped: false, onended: null };
        const s = {
          buffer: null as null | { duration: number },
          get onended() { return rec.onended; },
          set onended(fn: null | (() => void)) { rec.onended = fn; },
          connect: () => undefined,
          start: () => { started.push(rec); },
          stop: () => { rec.stopped = true; },
          disconnect: () => undefined,
        };
        return s;
      }
      async suspend() { this.state = 'suspended'; }
      async resume() {
        this.state = 'running';
        // If a paused source were still live on the context, resuming the context would drive it to completion.
        for (const r of [...started]) { if (!r.stopped && r.onended) { const fn = r.onended; r.onended = null; fn(); } }
      }
      async close() { this.state = 'suspended'; }
    }
    globals.AudioContext = StatefulContext as never;
    resetSharedWebAudioForTest();
    expect(unlockWebAudio()).toBe(true);
    const engine = {
      synth: (sentence: string) => sentence.startsWith('Two') ? new Promise<Float32Array>(() => undefined) : Promise.resolve(new Float32Array(24000).fill(0.3)),
    };
    const deck = createWebDeck({
      createPlayer: () => new MesmTtsPlayer({ load: async () => engine, open: () => createWebAudioOutput() }),
      now: () => 0,
    });
    await deck.enqueue(speech('b', 'Two thing.'));
    await deck.play(speech('a', 'One thing.'));
    for (let i = 0; i < 100 && started.length === 0; i++) await new Promise((r) => setTimeout(r, 5));
    expect(started.length).toBe(1);
    const paused = await deck.act('pause');
    expect(paused.why).toBe('paused_listener');
    expect(paused.item).toBe('a');
    expect(started[0].stopped).toBe(true);
    // Any pointerdown, keydown, queue edit or Desk Listen unlocks the shared context while speech is paused:
    unlockWebAudio();
    await new Promise((r) => setTimeout(r, 20));
    const stillPaused = await deck.state();
    expect(stillPaused.why).toBe('paused_listener');
    expect(stillPaused.item).toBe('a');
    expect(started.length).toBe(1);
    // Explicit resume reschedules the remaining speech, plays to completion, and advances to b:
    const resumed = await deck.act('resume');
    expect(resumed.why).toBe('starting');                                   // the context's clock has not moved: nothing has been heard
    expect(resumed.item).toBe('a');
    expect(started.length).toBe(2);
    started[1].onended?.();
    for (let i = 0; i < 100 && (await deck.state()).item !== 'b'; i++) await new Promise((r) => setTimeout(r, 5));
    const next = await deck.state();
    expect(next.item).toBe('b');
    expect(next.why).toBe('starting');                                      // b's words are still being made
    await deck.act('stop');
  });

  test('a persisted voice choice is loaded after a page reload before the radio speaks', async () => {
    resetRadio();
    const m = mem();
    try {
      expect(await saveVoiceChoice(m.storage, 'edwin')).toBe(true);
      forgetVoiceChoice();                                                  // simulate a page reload: memory is empty, the file remains
      expect(currentVoiceId()).toBe('heart');
      await radioMove(m.storage, undefined, 'next');
      expect(currentVoiceId()).toBe('edwin');
    } finally {
      resetRadio();
    }
  });
});

describe('W9 playback speed', () => {
  test('speech starts at the saved web speed, passes it to play, and elapsed is what the player says was heard', async () => {
    const m = mem();
    expect(await saveWebSpeed(m.storage, 2)).toBe(true);
    let now = 0;
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => now });
    expect(deck.speed()).toBe(2);
    await deck.play(speech('s1'));
    expect(f.calls[0]).toMatchObject({ voice: 'heart', speed: 2 });
    now += 1000;
    expect((await deck.state()).seconds).toBe(0);                            // the clock alone moves nothing
    f.hear(2);                                                               // the player: two media seconds of audio played
    expect((await deck.state()).seconds).toBeCloseTo(2, 2);
    deck.setSpeed(1.5);
    expect(deck.speed()).toBe(1.5);
    expect(f.setSpeeds).toContain(1.5);
    f.hear(1.5);
    now += 1000;
    expect((await deck.state()).seconds).toBeCloseTo(3.5, 2);
    const paused = await deck.act('pause');
    now += 5000;
    expect((await deck.state()).seconds).toBeCloseTo(paused.seconds, 2);
    await deck.wipe();
    expect(deck.speed()).toBe(1);
    expect(f.setSpeeds).toContain(1);
  });
  test('audio elements take playbackRate at start, loadedmetadata and live setSpeed; out-of-range speeds clamp', async () => {
    const a = fakeAudio();
    const deck = createWebDeck({ player: fakeSpeech().player, createAudio: a.createAudio, now: () => 0, speed: () => 1 });
    await deck.play(audio('ep'));
    const el = a.elements[0];
    expect(el.playbackRate).toBe(1);
    deck.setSpeed(1.25);
    expect(el.playbackRate).toBe(1.25);
    deck.setSpeed(9);
    expect(deck.speed()).toBe(3);
    expect(el.playbackRate).toBe(3);
    el.emit('loadedmetadata');
    expect(el.playbackRate).toBe(3);
    deck.setSpeed(0.1);
    expect(deck.speed()).toBe(0.5);
    expect(el.playbackRate).toBe(0.5);
    await deck.wipe();
    expect(deck.speed()).toBe(1);
  });
});

describe('W10 multi-voice rotation', () => {
  const segment = (id: string, seg = 'story'): DeckItem =>
    item({ id, kind: 'speech', title: id, paragraphs: 'One two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen.', segment: seg });

  test('consecutive speech items rotate naturally without repeating, measure switch time and record diversity', async () => {
    resetTelemetryForTest();
    let now = 1000;
    const f = fakeSpeech(() => { now += 40; });
    const deck = createWebDeck({ player: f.player, now: () => now, prefetch: () => undefined });
    await deck.play(segment('s1', 'opening'));
    await deck.enqueue(segment('s2', 'story'));
    await deck.enqueue(segment('s3', 'story'));
    await deck.enqueue(segment('s4', 'transition'));
    for (let i = 0; i < 3; i++) { f.finish('ended'); await tick(); await deck.state(); await tick(); }
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'miles', 'maeve', 'hadley']);
    for (let i = 1; i < f.calls.length; i++) expect(f.calls[i].voice).not.toBe(f.calls[i - 1].voice);
    const stats = voiceRotationStats();
    expect(stats.segments).toBe(4);
    expect(stats.rotations).toBe(3);
    expect(stats.consecutiveRepeats).toBe(0);
    expect(stats.distinctVoices).toBe(4);
    expect(stats.switchMsMax).toBe(40);
  });

  test('an explicit accessibility pin overrides rotation for every segment', async () => {
    resetTelemetryForTest();
    const m = mem();
    expect(await saveVoiceChoice(m.storage, 'edwin')).toBe(true);
    const f = fakeSpeech();
    const prefetched: string[] = [];
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: (id) => { prefetched.push(id); } });
    await deck.play(segment('p1'));
    await deck.enqueue(segment('p2'));
    f.finish('ended'); await tick(); await deck.state();
    expect(f.calls.map((c) => c.voice)).toEqual(['edwin', 'edwin']);
    expect(prefetched).toEqual([]);
    const stats = voiceRotationStats();
    expect(stats.segments).toBe(2);
    expect(stats.rotations).toBe(0);
    expect(stats.distinctVoices).toBe(1);
    expect(stats.consecutiveRepeats).toBe(0);
  });

  test('compact devices rotate the four-voice cast and wipe resets cast and metrics', async () => {
    resetTelemetryForTest();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0, compact: () => true, prefetch: () => undefined });
    await deck.play(segment('c1', 'opening'));
    for (const id of ['c2', 'c3', 'c4', 'c5']) await deck.enqueue(segment(id));
    for (let i = 0; i < 4; i++) { f.finish('ended'); await tick(); await deck.state(); await tick(); }
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'miles', 'maeve', 'hadley', 'heart']);
    expect(voiceRotationStats().consecutiveRepeats).toBe(0);
    expect(voiceRotationStats().distinctVoices).toBe(4);
    await deck.wipe();
    expect(voiceRotationStats()).toEqual({ segments: 0, rotations: 0, consecutiveRepeats: 0, distinctVoices: 0, switchMsMax: 0 });
    await deck.play(segment('c6', 'opening'));
    expect(f.calls.at(-1)!.voice).toBe('heart');
    expect(voiceRotationStats().segments).toBe(1);
  });

  test('prefetches the next held speech voice when it differs and keeps a fixed voice override', async () => {
    resetTelemetryForTest();
    const prefetched: string[] = [];
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: (id) => { prefetched.push(id); } });
    await deck.enqueue(audio('a1'));
    await deck.enqueue(segment('a2'));
    await deck.play(segment('a0', 'opening'));
    expect(f.calls[0].voice).toBe('heart');
    expect(prefetched).toEqual(['miles']);
    const fixed = fakeSpeech();
    const fixedDeck = createWebDeck({ player: fixed.player, now: () => 0, voice: () => 'wren', prefetch: (id) => { prefetched.push(id); } });
    await fixedDeck.play(segment('f1'));
    await fixedDeck.enqueue(segment('f2'));
    fixed.finish('ended'); await tick(); await fixedDeck.state();
    expect(fixed.calls.map((c) => c.voice)).toEqual(['wren', 'wren']);
    expect(prefetched).toEqual(['miles']);
  });
});

describe('W11 review fixes', () => {
  const seg = (id: string, s = 'story'): DeckItem =>
    item({ id, kind: 'speech', title: id, paragraphs: 'One two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen.', segment: s });

  function scriptedSpeech(fail: (voice: string) => MesmOutcome | undefined) {
    const calls: { text: string; voice: string }[] = [];
    let heard = { media: 0, samples: 0, words: '' };
    let finish: ((o: MesmOutcome) => void) | undefined;
    let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
    const player: SpeechPlayer = {
      play(text, voice) {
        calls.push({ text, voice });
        heard = { media: 0, samples: 0, words: '' };
        const bad = fail(voice);
        if (bad) {
          report = { ...report, availability: bad === 'unavailable' ? 'unavailable' : 'error', playback: 'idle', message: 'The voice files are not here.' };
          return Promise.resolve(bad);
        }
        heard = { media: 0, samples: 1, words: text };
        report = { ...report, availability: 'ready', playback: 'playing', message: '' };
        return new Promise<MesmOutcome>((r) => { finish = r; });
      },
      pause() { report = { ...report, playback: 'paused' }; },
      resume() { report = { ...report, playback: 'playing' }; },
      stop() { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
      setSpeed() {},
      report: () => report,
      progress: () => ({ heard: heard.samples > 0, samples: heard.samples, at: heard.samples > 0 ? Math.min(1, heard.media / estimateSpeechSeconds(heard.words)) : 0 }),
    };
    return {
      player, calls,
      finish: (o: MesmOutcome = 'ended') => { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.(o); },
    };
  }

  function timedSpeech() {
    const calls: { text: string; voice: string }[] = [];
    let heard = false, samples = 0, words = '', firstSound: number | undefined;
    let finish: ((o: MesmOutcome) => void) | undefined;
    let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
    const player: SpeechPlayer = {
      play(text, voice) {
        calls.push({ text, voice }); heard = false; samples = 0; words = text; firstSound = undefined;
        report = { ...report, playback: 'playing' };
        return new Promise<MesmOutcome>((r) => { finish = r; });
      },
      pause() {}, resume() {}, stop() { const f = finish; finish = undefined; f?.('cancelled'); }, setSpeed() {},
      report: () => report,
      progress: () => ({ heard, samples, at: heard ? Math.min(1, (samples / 24000) / estimateSpeechSeconds(words)) : 0 }),
      firstSoundAt: () => firstSound,
    };
    return {
      player, calls,
      sound(at: number) { heard = true; samples = 24000; firstSound = at; },
      finish(o: MesmOutcome = 'ended') { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.(o); },
    };
  }

  function withNavigator(connection: unknown): () => void {
    const desc = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
    Object.defineProperty(globalThis, 'navigator', { value: { connection }, configurable: true, writable: true });
    return () => { if (desc) Object.defineProperty(globalThis, 'navigator', desc); else delete (globalThis as { navigator?: unknown }).navigator; };
  }

  test('B1 a rotated-voice failure drops the voice and replays the same item in the last good voice without stopping', async () => {
    resetTelemetryForTest();
    const failing = new Set(['miles', 'maeve']);
    const f = scriptedSpeech((v) => (failing.has(v) ? 'unavailable' : undefined));
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('s1', 'opening'));
    for (const id of ['s2', 's3', 's4', 's5', 's6', 's7', 's8', 's9', 's10', 's11', 's12']) await deck.enqueue(seg(id));
    for (let i = 0; i < 11; i++) {
      f.finish('ended');
      await tick(); await tick();
      const st = await deck.state();
      expect(st.why).not.toBe('stopped');
    }
    const st = await deck.state();
    expect(st.item).toBe('s12');
    expect(st.why).toBe('playing');
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'miles', 'heart', 'maeve', 'heart', 'hadley', 'edwin', 'wren', 'trevor', 'bryony', 'everly', 'hugh', 'heart', 'hadley']);
    expect(f.calls.filter((c) => c.voice === 'miles').length).toBe(1);
    expect(f.calls.filter((c) => c.voice === 'maeve').length).toBe(1);
    for (const id of ['s1', 's2', 's3']) expect(st.journal.find((l) => l.type === 'ended' && l.item === id)).toMatchObject({ end: 'finished', rendered: true });
    expect(st.journal.some((l) => l.type === 'ended' && l.end === 'failed')).toBe(false);
  });

  test('B1 fallback uses the last voice that loaded successfully, not always Heart', async () => {
    resetTelemetryForTest();
    const f = scriptedSpeech((v) => (v === 'maeve' ? 'error' : undefined));
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('g1', 'opening'));
    await deck.enqueue(seg('g2'));
    await deck.enqueue(seg('g3'));
    f.finish('ended'); await tick(); await deck.state();
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'miles']);
    f.finish('ended'); await tick(); await tick(); await deck.state();
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'miles', 'maeve', 'miles']);
    expect((await deck.state()).item).toBe('g3');
    expect((await deck.state()).why).toBe('playing');
  });

  test('R1 replaying the same itemId three times keeps its assigned voice', async () => {
    resetTelemetryForTest();
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: () => undefined });
    const same = seg('same');
    await deck.play(same);
    await deck.play(same);
    await deck.act('stop');
    await deck.play(same);
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'heart', 'heart']);
    await deck.play(seg('other'));
    expect(f.calls.at(-1)!.voice).toBe('miles');
  });

  test('R2 a rapid skip aborts the superseded voice fetch signal', async () => {
    resetTelemetryForTest();
    const fetched: { url: string; signal?: AbortSignal }[] = [];
    const env = {
      wasm: true,
      fetch: (url: string, init?: { signal?: AbortSignal }) => {
        fetched.push({ url, signal: init?.signal });
        return new Promise<{ ok: boolean; arrayBuffer(): Promise<ArrayBuffer> }>((_, reject) => {
          init?.signal?.addEventListener('abort', () => reject(new Error('aborted')));
        });
      },
      importModule: async (): Promise<unknown> => ({}),
    };
    const player = new MesmTtsPlayer({
      load: createWebMesmLoader(env as never),
      open: () => ({ write() {}, drain: async () => undefined, pause() {}, resume() {}, stop() {} }),
    });
    const deck = createWebDeck({ createPlayer: () => player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('k1', 'opening'));
    for (let i = 0; i < 20 && fetched.length === 0; i++) await Promise.resolve();
    expect(fetched.length).toBeGreaterThan(0);
    const firstSignal = fetched[0].signal;
    expect(firstSignal?.aborted).toBe(false);
    await deck.enqueue(seg('k2'));
    await deck.act('skip');
    for (let i = 0; i < 20; i++) await tick();
    expect(firstSignal?.aborted).toBe(true);
  });

  test('R3 saveData, 2g and slow-2g stay on Heart with zero speculative prefetch', async () => {
    for (const connection of [{ saveData: true }, { effectiveType: '2g' }, { effectiveType: 'slow-2g' }]) {
      resetTelemetryForTest();
      const restore = withNavigator(connection);
      try {
        const prefetched: string[] = [];
        const f = fakeSpeech();
        const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: (id) => { prefetched.push(id); }, compact: () => true });
        await deck.play(seg('d1', 'opening'));
        await deck.enqueue(seg('d2'));
        await deck.enqueue(seg('d3'));
        f.finish('ended'); await tick(); await deck.state();
        f.finish('ended'); await tick(); await deck.state();
        expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'heart', 'heart']);
        expect(prefetched).toEqual([]);
        expect(voiceRotationStats().rotations).toBe(0);
      } finally { restore(); }
    }
  });

  test('R4 play-then-enqueue prefetches the enqueued rotated voice without duplicating cached or in-flight fetches', async () => {
    resetTelemetryForTest();
    const prefetched: string[] = [];
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: (id) => { prefetched.push(id); return new Promise<boolean>(() => undefined); } });
    await deck.play(seg('r1', 'opening'));
    expect(prefetched).toEqual([]);
    await deck.enqueue(seg('r2'));
    expect(prefetched).toEqual(['miles']);
    await deck.enqueue(seg('r2'));
    await deck.enqueue(seg('r3'));
    expect(prefetched).toEqual(['miles']);
  });

  test('R5 switchMs is stamped at real first sound onset even with no poll over 45 s', async () => {
    resetTelemetryForTest();
    let now = 0;
    const t = timedSpeech();
    const deck = createWebDeck({ player: t.player, now: () => now, prefetch: () => undefined });
    await deck.play(seg('long'));
    now = 100; t.sound(100);
    now = 45100;
    t.finish('ended'); await tick();
    const st = await deck.state();
    expect(st.journal.find((l) => l.type === 'sounding' && l.item === 'long')).toBeTruthy();
    expect(voiceRotationStats().switchMsMax).toBe(100);
  });

  test('R5 paused time before first sound is excluded from switchMs', async () => {
    resetTelemetryForTest();
    let now = 0;
    const t = timedSpeech();
    const deck = createWebDeck({ player: t.player, now: () => now, prefetch: () => undefined });
    await deck.play(seg('paused'));
    now = 1000;
    expect((await deck.act('pause')).why).toBe('paused_listener');
    now = 11000;
    expect((await deck.act('resume')).why).toBe('starting');
    now = 11100; t.sound(11100);
    now = 11200;
    await deck.state();
    expect(voiceRotationStats().switchMsMax).toBe(1100);
  });

  test('B1a watchdog timeout on a hanging rotated voice drops it and falls back to Heart without stopping', async () => {
    resetTelemetryForTest();
    let now = 0;
    const calls: string[] = [];
    let heard = false, samples = 0, finish: ((o: MesmOutcome) => void) | undefined;
    let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
    const player: SpeechPlayer = {
      play(_text, voice) {
        calls.push(voice);
        if (voice !== 'heart') {
          heard = false; samples = 0;
          report = { ...report, availability: 'ready', playback: 'loading', message: '' };
          return new Promise<MesmOutcome>((r) => { finish = r; });
        }
        heard = true; samples = 1;
        report = { ...report, availability: 'ready', playback: 'playing', message: '' };
        return new Promise<MesmOutcome>((r) => { finish = r; });
      },
      pause() {}, resume() {},
      stop() { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
      setSpeed() {},
      report: () => report,
      progress: () => ({ heard, samples, at: heard ? 0.5 : 0 }),
    };
    const deck = createWebDeck({ player, now: () => now, prefetch: () => undefined });
    await deck.play(seg('a', 'opening'));
    await deck.enqueue(seg('b'));
    await deck.enqueue(seg('c'));
    const end = () => { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('ended'); };
    end(); await tick(); await tick();
    for (let i = 0; i < 31; i++) { now += 2000; await deck.state(); }
    end(); await tick(); await tick();
    for (let i = 0; i < 31; i++) { now += 2000; await deck.state(); }
    end(); await tick();
    const st = await deck.state();
    expect(calls).toEqual(['heart', 'miles', 'heart', 'maeve', 'heart']);
    expect(st.why).not.toBe('stopped');
    for (const id of ['a', 'b', 'c']) expect(st.journal.find((l) => l.type === 'ended' && l.item === id)).toMatchObject({ end: 'finished', rendered: true });
    expect(st.journal.some((l) => l.type === 'ended' && l.end === 'failed')).toBe(false);
  });

  test('B1b a replayed auto-chosen item keeps fallback recovery when its remembered voice fails', async () => {
    resetTelemetryForTest();
    let milesFails = false;
    const f = scriptedSpeech((v) => (v === 'miles' && milesFails ? 'error' : undefined));
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('a', 'opening'));
    await deck.enqueue(seg('b'));
    f.finish('ended'); await tick(); await tick();
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'miles']);
    milesFails = true;
    await deck.play(seg('b'));
    await tick(); await tick();
    const st = await deck.state();
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'miles', 'miles', 'heart']);
    expect(st.item).toBe('b');
    expect(st.why).toBe('playing');
    expect(st.journal.some((l) => l.type === 'ended' && l.end === 'failed')).toBe(false);
  });

  test('R-A an explicit accessibility pin wins over saveData', async () => {
    resetTelemetryForTest();
    const restore = withNavigator({ saveData: true });
    try {
      const prefetched: string[] = [];
      const f = fakeSpeech();
      const deck = createWebDeck({ player: f.player, now: () => 0, preference: () => 'edwin', prefetch: (id) => { prefetched.push(id); } });
      await deck.play(seg('p1', 'opening'));
      await deck.enqueue(seg('p2'));
      expect(f.calls.map((c) => c.voice)).toEqual(['edwin']);
      expect(prefetched).toEqual([]);
    } finally { restore(); }
  });

  test('R-B fallback cascades from a failing lastGood Phonon voice to Heart, and N3 an unspeakable item bans no voice', async () => {
    resetTelemetryForTest();
    let milesFails = false;
    let heartFails = false;
    const f = scriptedSpeech((v) => {
      if (v === 'maeve') return 'error';
      if (v === 'miles' && milesFails) return 'error';
      if (v === 'heart' && heartFails) return 'error';
      return undefined;
    });
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('a', 'opening'));
    await deck.enqueue(seg('b'));
    await deck.enqueue(seg('c'));
    f.finish('ended'); await tick(); await tick();
    milesFails = true;
    f.finish('ended'); await tick(); await tick();
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'miles', 'maeve', 'miles', 'heart']);
    expect((await deck.state()).item).toBe('c');
    expect((await deck.state()).why).toBe('playing');

    // N3: when one unspeakable item fails in maeve, miles, AND heart, it fails cleanly with no loop and bans zero voices.
    let badItem = true;
    const calls2: { id: string; voice: string }[] = [];
    let currentId = '';
    const f2 = scriptedSpeech((v) => { calls2.push({ id: currentId, voice: v }); return badItem ? 'error' : undefined; });
    const wrapPlay = f2.player.play.bind(f2.player);
    const player2: SpeechPlayer = { ...f2.player, play(text, voice, speed, now) { currentId = text; return wrapPlay(text, voice, speed, now); } };
    const deck2 = createWebDeck({ player: player2, now: () => 0, prefetch: () => undefined });
    badItem = false;
    await deck2.play({ ...seg('a', 'opening'), paragraphs: 'a' });
    await deck2.enqueue({ ...seg('b'), paragraphs: 'b' });
    await deck2.enqueue({ ...seg('c'), paragraphs: 'c' });
    f2.finish('ended'); await tick(); await tick();
    badItem = true;
    f2.finish('ended'); await tick(); await tick();
    const st2 = await deck2.state();
    expect(calls2.filter((x) => x.id === 'c').map((x) => x.voice)).toEqual(['maeve', 'miles', 'heart']);
    expect(st2.journal.find((l) => l.type === 'ended' && l.item === 'c')).toMatchObject({ end: 'failed' });
    badItem = false;
    await deck2.play({ ...seg('d'), paragraphs: 'd' });
    await deck2.enqueue({ ...seg('e'), paragraphs: 'e' });
    f2.finish('ended'); await tick(); await tick();
    await deck2.play({ ...seg('b-again'), paragraphs: 'b-again' });
    const dAndLater = calls2.filter((x) => x.id === 'd' || x.id === 'e' || x.id === 'b-again').map((x) => x.voice);
    expect(dAndLater).toContain('hadley');
    expect(dAndLater).not.toEqual([]);
    // confirm maeve, miles and heart were never placed in unavailableVoices by trying a fresh rotation wrap through them
    await deck2.play({ ...seg('w1'), paragraphs: 'w1' });
    await deck2.play({ ...seg('w2'), paragraphs: 'w2' });
    await deck2.play({ ...seg('w3'), paragraphs: 'w3' });
    await deck2.play({ ...seg('w4'), paragraphs: 'w4' });
    await deck2.play({ ...seg('w5'), paragraphs: 'w5' });
    await deck2.play({ ...seg('w6'), paragraphs: 'w6' });
    await deck2.play({ ...seg('w7'), paragraphs: 'w7' });
    await deck2.play({ ...seg('w8'), paragraphs: 'w8' });
    await deck2.play({ ...seg('w9'), paragraphs: 'w9' });
    const afterC = calls2.filter((x) => x.id.startsWith('w')).map((x) => x.voice);
    expect(afterC).toContain('maeve');
    expect(afterC).toContain('miles');
    expect(afterC).toContain('heart');
  });

  test('N1 a voice failing while paused parks the fallback until explicit resume and never plays while paused', async () => {
    resetTelemetryForTest();
    const calls: string[] = [];
    let paused = false, pauseCalls = 0, heard = false, samples = 0;
    let finish: ((o: MesmOutcome) => void) | undefined;
    let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
    const player: SpeechPlayer = {
      play(_text, voice) {
        calls.push(voice);
        paused = false;
        if (voice === 'miles') {
          heard = false; samples = 0;
          report = { ...report, availability: 'ready', playback: 'loading', message: '' };
          return new Promise<MesmOutcome>((r) => { finish = r; });
        }
        heard = true; samples = 1;
        report = { ...report, availability: 'ready', playback: 'playing', message: '' };
        return new Promise<MesmOutcome>((r) => { finish = r; });
      },
      pause() { paused = true; pauseCalls += 1; report = { ...report, playback: 'paused' }; },
      resume() { paused = false; report = { ...report, playback: 'playing' }; },
      stop() { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
      setSpeed() {},
      report: () => report,
      progress: () => ({ heard, samples, at: heard ? 0.5 : 0 }),
    };
    const deck = createWebDeck({ player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('a', 'opening'));
    await deck.enqueue(seg('b'));
    report = { ...report, playback: 'idle' }; const f1 = finish; finish = undefined; f1?.('ended');
    await tick(); await tick();
    expect(calls).toEqual(['heart', 'miles']);
    expect((await deck.act('pause')).why).toBe('paused_listener');
    expect(pauseCalls).toBe(1);
    const f2 = finish; finish = undefined; f2?.('error');
    await tick(); await tick();
    expect((await deck.state()).why).toBe('paused_listener');
    expect(calls).toEqual(['heart', 'miles']);
    expect(paused).toBe(true);
    await deck.act('pause');
    expect(calls).toEqual(['heart', 'miles']);
    await deck.act('resume');
    await tick(); await tick();
    expect(calls).toEqual(['heart', 'miles', 'heart']);
    expect((await deck.state()).why).toBe('playing');
  });

  test('paused Heart failure with no fallback left does not advance aloud to the next item (Probe A)', async () => {
    resetTelemetryForTest();
    const calls: string[] = [];
    let finish: ((o: MesmOutcome) => void) | undefined;
    let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
    const player: SpeechPlayer = {
      play(_text, voice) {
        calls.push(voice);
        report = { ...report, availability: 'ready', playback: 'loading', message: '' };
        return new Promise<MesmOutcome>((r) => { finish = r; });
      },
      pause() { report = { ...report, playback: 'paused' }; },
      resume() { report = { ...report, playback: 'playing' }; },
      stop() { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
      setSpeed() {},
      report: () => report,
      progress: () => ({ heard: false, samples: 0, at: 0 }),
    };
    const deck = createWebDeck({ player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('a', 'opening'));
    await deck.enqueue(seg('b'));
    expect(calls).toEqual(['heart']);
    expect((await deck.act('pause')).why).toBe('paused_listener');
    const f1 = finish; finish = undefined; f1?.('error');
    await tick(); await tick();
    const paused = await deck.state();
    expect(paused.why).toBe('paused_listener');
    expect(paused.item).toBe('');
    expect(calls).toEqual(['heart']);
    await deck.act('resume');
    await tick(); await tick();
    const resumed = await deck.state();
    expect(resumed.item).toBe('b');
    expect(calls).toEqual(['heart', 'miles']);
  });

  test('paused fallback failure after resume and re-pause does not advance aloud (Probe B)', async () => {
    resetTelemetryForTest();
    const calls: string[] = [];
    let heard = false, samples = 0;
    let finish: ((o: MesmOutcome) => void) | undefined;
    let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
    const player: SpeechPlayer = {
      play(_text, voice) {
        calls.push(voice);
        if (calls.length === 1) {
          heard = true; samples = 1;
          report = { ...report, availability: 'ready', playback: 'playing', message: '' };
        } else {
          heard = false; samples = 0;
          report = { ...report, availability: 'ready', playback: 'loading', message: '' };
        }
        return new Promise<MesmOutcome>((r) => { finish = r; });
      },
      pause() { report = { ...report, playback: 'paused' }; },
      resume() { report = { ...report, playback: 'playing' }; },
      stop() { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
      setSpeed() {},
      report: () => report,
      progress: () => ({ heard, samples, at: heard ? 0.5 : 0 }),
    };
    const deck = createWebDeck({ player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('a', 'opening'));
    await deck.enqueue(seg('b'));
    await deck.enqueue(seg('c'));
    report = { ...report, playback: 'idle' }; const f1 = finish; finish = undefined; f1?.('ended');
    await tick(); await tick();
    expect(calls).toEqual(['heart', 'miles']);
    expect((await deck.act('pause')).why).toBe('paused_listener');
    const f2 = finish; finish = undefined; f2?.('error');
    await tick(); await tick();
    expect((await deck.state()).why).toBe('paused_listener');
    expect(calls).toEqual(['heart', 'miles']);
    await deck.act('resume');
    await tick(); await tick();
    expect(calls).toEqual(['heart', 'miles', 'heart']);
    expect((await deck.act('pause')).why).toBe('paused_listener');
    const f3 = finish; finish = undefined; f3?.('error');
    await tick(); await tick();
    const paused = await deck.state();
    expect(paused.why).toBe('paused_listener');
    expect(paused.item).toBe('');
    expect(calls).toEqual(['heart', 'miles', 'heart']);
    await deck.act('resume');
    await tick(); await tick();
    const resumed = await deck.state();
    expect(resumed.item).toBe('c');
    expect(calls).toEqual(['heart', 'miles', 'heart', 'maeve']);
  });

  test('paused failure and audible ended with nothing held keep paused_listener on the deck (B1/R1)', async () => {
    for (const mode of ['error', 'ended'] as const) {
      resetTelemetryForTest();
      let heard = false, samples = 0;
      let finish: ((o: MesmOutcome) => void) | undefined;
      let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
      const player: SpeechPlayer = {
        play() {
          heard = mode === 'ended'; samples = mode === 'ended' ? 1 : 0;
          report = { ...report, availability: 'ready', playback: mode === 'ended' ? 'playing' : 'loading', message: '' };
          return new Promise<MesmOutcome>((r) => { finish = r; });
        },
        pause() { report = { ...report, playback: 'paused' }; },
        resume() { report = { ...report, playback: 'playing' }; },
        stop() { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
        setSpeed() {},
        report: () => report,
        progress: () => ({ heard, samples, at: heard ? 0.5 : 0 }),
      };
      const deck = createWebDeck({ player, now: () => 0, prefetch: () => undefined });
      await deck.play(seg('a', 'opening'));
      expect((await deck.state()).held).toEqual([]);
      expect((await deck.act('pause')).why).toBe('paused_listener');
      const f = finish; finish = undefined; f?.(mode);
      await tick(); await tick();
      const st = await deck.state();
      expect(st.why).toBe('paused_listener');
      expect(st.item).toBe('');
    }
  });

  test('RadioRuntime with nothing held stays silent when paused speech fails or ends, then Play starts the queued page (B1/R1)', async () => {
    for (const mode of ['error', 'ended'] as const) {
      resetTelemetryForTest();
      const calls: string[] = [];
      let heard = false, samples = 0;
      let finish: ((o: MesmOutcome) => void) | undefined;
      let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
      const player: SpeechPlayer = {
        play(text, voice) {
          calls.push(`${voice}:${text.slice(0, 14)}`);
          const isAudible = mode === 'ended' && calls.length === 1;
          heard = isAudible; samples = isAudible ? 1 : 0;
          report = { ...report, availability: 'ready', playback: isAudible ? 'playing' : 'loading', message: '' };
          return new Promise<MesmOutcome>((r) => { finish = r; });
        },
        pause() { report = { ...report, playback: 'paused' }; },
        resume() { report = { ...report, playback: 'playing' }; },
        stop() { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
        setSpeed() {},
        report: () => report,
        progress: () => ({ heard, samples, at: heard ? 0.5 : 0 }),
      };
      const deck = createWebDeck({ player, now: () => 0, prefetch: () => undefined });
      let file = '';
      const rt = new RadioRuntime({
        deck,
        storage: { read: async () => file, write: async (t) => { file = t; }, remove: async () => { file = ''; } },
        resolvers: { webPage: async () => ({ title: 'T b', paragraphs: ['Fetched page words for b.'] }) },
        now: () => new Date('2023-11-14T22:00:00Z'),
      });
      const storyA: Entry = { id: 'a', kind: 'story', placed_by: 'listener', state: 'ahead', title: 'T a', text: 'Words of a, said aloud.', est_seconds: 10, revision: 0 };
      const pageB: Entry = { id: 'b', kind: 'page', placed_by: 'listener', state: 'ahead', title: 'T b', text: '', est_seconds: 10, revision: 0, source: { ref: 'url:https://example.test/b', label: 'b', url: 'https://example.test/b' } };
      rt.play(storyA);
      rt.queue(pageB);
      await rt.pump();
      await tick(); await tick();
      await rt.pump();
      expect((await deck.state()).held).toEqual([]);
      expect(rt.store.ahead().map((e) => e.id)).toEqual(['b']);
      expect(await rt.toggle()).toBe('paused');
      const f = finish; finish = undefined; f?.(mode);
      await tick(); await tick();
      await rt.pump(); await rt.pump();
      const paused = await deck.state();
      expect(paused.why).toBe('paused_listener');
      expect(paused.item).toBe('');
      expect(rt.store.onAir()).toBeUndefined();
      expect(calls.length).toBe(1);
      expect(await rt.toggle()).toBe('started');
      await rt.pump();
      await tick(); await tick();
      expect(rt.store.onAir()?.id).toBe('b');
      expect(calls.length).toBe(2);
    }
  });

  test('N2 a transient Heart failure never removes Heart from the session cast', async () => {
    resetTelemetryForTest();
    let heartFails = true;
    const f = scriptedSpeech((v) => (v === 'heart' && heartFails ? 'error' : undefined));
    const deck = createWebDeck({ player: f.player, now: () => 0, prefetch: () => undefined });
    await deck.play(seg('h1', 'opening'));
    await tick(); await tick();
    expect(f.calls.map((c) => c.voice)).toEqual(['heart']);
    heartFails = false;
    await deck.play(seg('h1', 'opening'));
    await tick(); await tick();
    expect(f.calls.map((c) => c.voice)).toEqual(['heart', 'heart']);
    expect((await deck.state()).why).toBe('playing');
  });

  test('NIT switchMs after a fallback keeps the failed attempt wait time', async () => {
    resetTelemetryForTest();
    let now = 0;
    const calls: string[] = [];
    let heard = false, samples = 0, firstSound: number | undefined;
    let finish: ((o: MesmOutcome) => void) | undefined;
    let report: MesmReport = { availability: 'ready', playback: 'idle', message: '' };
    const player: SpeechPlayer = {
      play(_text, voice) {
        calls.push(voice);
        if (voice === 'miles') {
          heard = false; samples = 0; firstSound = undefined;
          report = { ...report, availability: 'ready', playback: 'loading', message: '' };
          return new Promise<MesmOutcome>((r) => { finish = r; });
        }
        heard = false; samples = 0; firstSound = undefined;
        report = { ...report, availability: 'ready', playback: 'playing', message: '' };
        return new Promise<MesmOutcome>((r) => { finish = r; });
      },
      pause() {}, resume() {},
      stop() { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
      setSpeed() {},
      report: () => report,
      progress: () => ({ heard, samples, at: heard ? 0.5 : 0 }),
      firstSoundAt: () => firstSound,
    };
    const deck = createWebDeck({ player, now: () => now, prefetch: () => undefined });
    await deck.play(seg('h1', 'opening'));
    await deck.enqueue(seg('h2'));
    heard = true; samples = 1; firstSound = 50;
    now = 60; await deck.state();
    report = { ...report, playback: 'idle' }; const f1 = finish; finish = undefined; f1?.('ended');
    await tick(); await tick();
    // miles starts at now=60, fails at now=560, heart sounds at now=660 -> cumulative switchMs = 600
    now = 560;
    const f2 = finish; finish = undefined; f2?.('error');
    await tick(); await tick();
    heard = true; samples = 1; firstSound = 660;
    now = 670; await deck.state();
    expect(calls).toEqual(['heart', 'miles', 'heart']);
    expect(voiceRotationStats().switchMsMax).toBe(600);
  });

  test('NIT a prefetch resolving after wipe does not repopulate prefetchedVoices', async () => {
    resetTelemetryForTest();
    const prefetched: string[] = [];
    let resolveFirst: ((ok: boolean) => void) | undefined;
    const deck = createWebDeck({
      player: fakeSpeech().player, now: () => 0,
      prefetch: (id) => {
        prefetched.push(id);
        if (prefetched.length === 1) return new Promise<boolean>((r) => { resolveFirst = r; });
        return Promise.resolve(true);
      },
    });
    await deck.play(seg('w1', 'opening'));
    await deck.enqueue(seg('w2'));
    expect(prefetched).toEqual(['miles']);
    await deck.wipe();
    resolveFirst?.(true);
    await tick(); await tick();
    await deck.play(seg('w3', 'opening'));
    await deck.enqueue(seg('w4'));
    expect(prefetched).toEqual(['miles', 'miles']);
  });
});
