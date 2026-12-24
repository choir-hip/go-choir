// Failure list for "the browser deck says it is playing only while sound is made" (written before the change). The real MesmTtsPlayer and
// createWebAudioOutput run over a fake AudioContext whose clock moves only when a test moves it, and a fake voice.
//  A1 a slow voice: "playing", a moving position or a `sounding` line while nothing has sounded (a wall clock standing in for audio).
//  A2 a voice that never arrives, with timers refused (Exact Web): the deck waits for ever instead of failing with a reason; the stuck load is reused.
//  A3 empty, wholly non-finite or effectively silent output ends as finished or rendered.
//  A4 one silent sentence among good ones kills the item; or a voice that broke part way is read on to the end as finished.
//  A5 a context that says "running" while its clock stands still counts as playing, at the start or part way.
//  A6 a suspend and resume part way through a sentence loses or invents position.
//  A7 pause or Stop do not work while starting; a pause counts against the voice's time; sound starts while paused.
//  A8 a speed change moves the position by anything but the audio played.
//  A9 the next item inherits the last one's position or claims playing before its own sound.
//  A10 an item nobody could hear is journalled heard, or the page shows no reason, or says On air while starting.
//  A13 the first item that never sounds is replaced by the next one's plain "Starting": its reason is not seen for another minute.
//  A14 a voice that is slow, not stuck, is thrown away at the deadline, so every try starts from nothing and none ever plays.
//  A15 a speed change while the last audible words play out fails the item at once instead of playing them at the new speed.
//  A16 the reason the last item failed is shown as the state of the next one when the listener pauses it, or is still there after sign-out.
//  A17 a voice that was late once, then loaded, is thrown away at its next single miss; or a loaded voice that hangs is kept.
//  A11 an HTML audio item claims playing before the element plays.
//  A12 the file that unlocks the shared <audio> element holds no sample, which WebKit cannot decode ("Media failed to decode").
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { item, type DeckItem, type DeckState } from './deck.ts';
import { createWebDeck, SILENT_WAV, setWebDeckForTest, unlockWebAudio, type WebAudioElement, type WebDeck } from './deck-web.ts';
import { createWebAudioOutput, MesmTtsPlayer, resetSharedWebAudioForTest, type MesmEngine } from './mesm-tts.ts';
import { digestOf, runOf } from './radio-follow.ts';
import { barInfo } from './bar.ts';
import { make } from './radio-model.ts';
import { RadioRuntime } from './radio-runtime.ts';
import type { Entry } from './runsheet-model.ts';

const tick = () => new Promise((r) => setTimeout(r, 0));
const settle = async () => { for (let i = 0; i < 20; i++) await tick(); };
const RATE = 24000;
const tone = (seconds: number, v = 0.3): Float32Array => new Float32Array(Math.round(seconds * RATE)).fill(v);

/** A browser AudioContext whose clock moves only by `advance`; a source ends when the clock passes it. */
type Source = { buffer: { duration: number } | null; onended: (() => void) | null; at: number; started: boolean; over: boolean };
function fakeContext() {
  const state = { time: 0, run: 'running', frozen: false, sources: [] as Source[] };
  class Context {
    destination = {};
    get currentTime() { return state.time; }
    get state() { return state.run; }
    createBuffer(_c: number, length: number, rate: number) { return { duration: length / rate, copyToChannel: () => undefined }; }
    createBufferSource() {
      const s = {
        buffer: null, onended: null, at: 0, started: false, over: false, connect: () => undefined, disconnect: () => undefined,
        start(at: number) { s.at = at; s.started = true; }, stop() { s.over = true; },
      } as Source & { connect(): void; disconnect(): void; start(at: number): void; stop(): void };
      state.sources.push(s);
      return s;
    }
    async suspend() { state.run = 'suspended'; }
    async resume() { /* the test moves the state */ }
    async close() { /* never */ }
  }
  (globalThis as { AudioContext?: unknown }).AudioContext = Context;
  resetSharedWebAudioForTest();
  const advance = async (seconds: number): Promise<void> => {
    if (state.run === 'running' && !state.frozen) state.time += seconds;
    for (const s of state.sources) if (s.started && !s.over && s.buffer && s.at + s.buffer.duration <= state.time) { s.over = true; s.onended?.(); }
    await settle();
  };
  return { state, advance };
}

const text = 'The first sentence is here. The second sentence follows it. The third one ends the story.';
const speech = (id: string, paragraphs = text): DeckItem => item({ id, kind: 'speech', title: id, paragraphs, segment: 'story' });

const originalContext = (globalThis as { AudioContext?: unknown }).AudioContext;
const realSetTimeout = globalThis.setTimeout;
let ctx: ReturnType<typeof fakeContext>;
beforeEach(() => { ctx = fakeContext(); });
afterEach(() => {
  globalThis.setTimeout = realSetTimeout;
  setWebDeckForTest(undefined);
  resetSharedWebAudioForTest();
  if (originalContext === undefined) delete (globalThis as { AudioContext?: unknown }).AudioContext; else (globalThis as { AudioContext?: unknown }).AudioContext = originalContext;
});

/** A deck over the real player, with its own millisecond clock. `run(n)` moves the clocks one second at a time and reads the deck, as the page's pulse does. */
function rig(load: (n: number) => Promise<MesmEngine>) {
  unlockWebAudio();                                                         // the listener's tap
  let ms = 1000, loads = 0;
  const deck: WebDeck = createWebDeck({
    createPlayer: () => new MesmTtsPlayer({ load: () => load(++loads), open: () => createWebAudioOutput() }),
    now: () => ms,
  });
  const run = async (seconds: number, step = 1): Promise<DeckState> => {
    await settle();
    let st = deck.snapshot();
    for (let t = 0; t < seconds - 1e-9; t += step) { ms += step * 1000; await ctx.advance(step); st = deck.snapshot(); }
    return st;
  };
  return { deck, run, loads: () => loads };
}
const voice = (synth: (sentence: string, speed?: number) => Float32Array | Promise<Float32Array> = () => tone(4)): MesmEngine => ({ synth: async (s, sp) => synth(s, sp) });
const ready = (e: MesmEngine = voice()) => async () => e;
const types = (s: DeckState) => s.journal.map((l) => l.type);
const ended = (s: DeckState, id: string) => s.journal.find((l) => l.type === 'ended' && l.item === id);

describe('A1 a slow voice', () => {
  test('is starting, at zero, with no sounding line, until the first non-silent sample has begun to play', async () => {
    let arrive!: (e: MesmEngine) => void;
    const r = rig(() => new Promise((res) => { arrive = res; }));
    await r.deck.play(speech('s1'));
    const waiting = await r.run(8);
    expect(waiting).toMatchObject({ why: 'starting', item: 's1', seconds: 0 });
    expect(waiting.place.seconds).toBe(0);
    expect(types(waiting)).toEqual(['started']);
    // two seconds of leading silence, then sound
    arrive(voice(() => { const y = tone(4); y.fill(0, 0, 2 * RATE); return y; }));
    await settle();
    const quiet = await r.run(1.5, 0.5);
    expect(quiet.why).toBe('starting');
    expect(types(quiet)).toEqual(['started']);
    const sounding = await r.run(1, 0.5);
    expect(sounding.why).toBe('playing');
    expect(types(sounding)).toEqual(['started', 'sounding']);
    expect(sounding.seconds).toBeGreaterThan(0);
  });
});

describe('A2 a voice that never arrives', () => {
  test('fails with a reason when timers are refused, is not rendered, and is loaded afresh once it was late twice', async () => {
    globalThis.setTimeout = ((fn: () => void, msDelay?: number) => { if ((msDelay ?? 0) >= 1000) throw new Error('refused'); return realSetTimeout(fn, msDelay); }) as typeof setTimeout;
    const r = rig((n) => (n === 1 ? new Promise<MesmEngine>(() => undefined) : Promise.resolve(voice())));
    await r.deck.play(speech('s1'));
    expect((await r.run(55, 2)).why).toBe('starting');
    const gone = await r.run(10, 2);
    expect(ended(gone, 's1')).toMatchObject({ end: 'failed', rendered: false, reason: 'The voice did not arrive in time.' });
    expect(gone.item).toBe('');
    await r.deck.play(speech('again'));
    expect(ended(await r.run(65, 2), 'again')).toMatchObject({ end: 'failed' });
    expect(r.loads()).toBe(1);
    await r.deck.play(speech('s2'));
    expect((await r.run(2)).why).toBe('playing');
    expect(r.loads()).toBe(2);
  });
  test('A14 a voice that takes 90 s is kept: the next item plays it, with one load', async () => {
    let arrive!: (e: MesmEngine) => void;
    const r = rig(() => new Promise((res) => { arrive = res; }));
    await r.deck.play(speech('s1'));
    await r.deck.enqueue(speech('s2'));
    const st = await r.run(90, 2);
    expect(ended(st, 's1')).toMatchObject({ end: 'failed' });
    expect(st).toMatchObject({ item: 's2', why: 'starting' });
    arrive(voice());
    expect(await r.run(2)).toMatchObject({ item: 's2', why: 'playing' });
    expect(r.loads()).toBe(1);
  });
  test('A17 a loaded voice that hangs is loaded afresh after one miss', async () => {
    const r = rig((n) => Promise.resolve(n === 1 ? { synth: () => new Promise<Float32Array>(() => undefined) } : voice()));
    await r.deck.play(speech('s1'));
    expect(ended(await r.run(64, 2), 's1')).toMatchObject({ end: 'failed' });
    await r.deck.play(speech('s2'));
    expect((await r.run(2)).why).toBe('playing');
    expect(r.loads()).toBe(2);
  });
  test('a long gap between two reads counts for little: a page that was asleep does not fail a voice at once', async () => {
    const r = rig(() => new Promise<MesmEngine>(() => undefined));
    await r.deck.play(speech('s1'));
    await r.run(1);
    expect((await r.run(600, 600)).why).toBe('starting');
  });
});

describe('A3 nothing audible', () => {
  for (const [name, make_] of [['empty', () => new Float32Array(0)], ['NaN', () => tone(2, NaN)], ['zero', () => tone(2, 0)], ['very quiet', () => tone(2, 0.004)]] as const) {
    test(`${name} output fails with a reason and is never finished or rendered`, async () => {
      const r = rig(ready(voice(make_)));
      await r.deck.play(speech('s1', 'One sentence only.'));
      const st = await r.run(5);
      expect(ended(st, 's1')).toMatchObject({ end: 'failed', rendered: false, reason: 'The voice made no sound.' });
      expect(st.journal.some((l) => l.rendered || l.end === 'finished' || l.type === 'sounding')).toBe(false);
    });
  }
  test('an item with no words at all is never finished', async () => {
    const r = rig(ready());
    await r.deck.play(speech('s1', '   '));
    const st = await r.run(2);
    expect(ended(st, 's1')).toMatchObject({ end: 'failed', rendered: false });
  });
});

describe('A4 some sentences silent', () => {
  test('one silent sentence among good ones is passed over and the item finishes', async () => {
    const r = rig(ready(voice((s) => (s.includes('second') ? tone(2, 0) : tone(2)))));
    await r.deck.play(speech('s1'));
    const st = await r.run(12);
    expect(ended(st, 's1')).toMatchObject({ end: 'finished', rendered: true });
  });
  test('three silent sentences in a row fail the item, after what did sound has played', async () => {
    const r = rig(ready(voice((s) => (s.includes('Good') ? tone(3) : tone(1, 0)))));
    await r.deck.play(speech('s1', 'Good start. Bad one. Bad two. Bad three. Good end.'));
    const mid = await r.run(2);
    expect(mid.why).toBe('playing');
    const st = await r.run(5);
    expect(ended(st, 's1')).toMatchObject({ end: 'failed', rendered: true, reason: 'The voice made no sound.' });
  });
  test('A15 a speed change while the audible words play out is applied, not a failure', async () => {
    const said: number[] = [];
    const r = rig(ready(voice((s, sp) => { if (s.includes('Good')) said.push(sp ?? 1); return s.includes('Good') ? tone(3) : tone(1, 0); })));
    await r.deck.play(speech('s1', 'Good start. Bad one. Bad two. Bad three.'));
    await r.run(1);
    r.deck.setSpeed(1.5);
    const st = await r.run(1);
    expect(ended(st, 's1')).toBeUndefined();
    expect(st.why).toBe('playing');
    expect(said).toEqual([1, 1.5]);
    expect(ended(await r.run(8), 's1')).toMatchObject({ end: 'failed', rendered: true });
  });
});

describe('A5 a clock that stands still', () => {
  test('a "running" context whose time does not advance is never playing, then fails', async () => {
    ctx.state.frozen = true;
    const r = rig(ready());
    await r.deck.play(speech('s1'));
    const st = await r.run(10);
    expect(st).toMatchObject({ why: 'starting', seconds: 0 });
    expect(types(st)).toEqual(['started']);
    const gone = await r.run(60);
    expect(ended(gone, 's1')).toMatchObject({ end: 'failed', rendered: false, reason: 'No sound came out of the browser.' });
  });
  test('a stall part way is not playing, holds the position, and is playing again when the clock moves', async () => {
    const r = rig(ready());
    await r.deck.play(speech('s1'));
    const before = await r.run(3);
    expect(before.why).toBe('playing');
    ctx.state.frozen = true;
    const stalled = await r.run(5);
    expect(stalled.why).toBe('starting');
    expect(stalled.seconds).toBeCloseTo(before.seconds, 5);
    ctx.state.frozen = false;
    const again = await r.run(1);
    expect(again.why).toBe('playing');
    expect(again.seconds).toBeGreaterThan(before.seconds);
  });
});

describe('A6 suspend and resume mid-sentence', () => {
  test('the position holds while suspended and goes on from there', async () => {
    const r = rig(ready());
    await r.deck.play(speech('s1'));
    const before = await r.run(2);
    ctx.state.run = 'suspended';
    const held = await r.run(6);
    expect(held.why).toBe('paused_listener');
    expect(held.seconds).toBeCloseTo(before.seconds, 5);
    ctx.state.run = 'running';
    await r.deck.act('resume');
    await settle();
    const after = await r.run(1);
    expect(after.why).toBe('playing');
    expect(after.seconds).toBeGreaterThan(before.seconds);
    expect(after.seconds).toBeLessThan(before.seconds + 2.5);
  });
});

describe('A7 pause and Stop while starting', () => {
  test('pause holds it silent, does not count against the voice, and resume goes back to starting', async () => {
    let arrive!: (e: MesmEngine) => void;
    const r = rig(() => new Promise((res) => { arrive = res; }));
    await r.deck.play(speech('s1'));
    expect((await r.deck.act('pause')).why).toBe('paused_listener');
    const held = await r.run(90);
    expect(held).toMatchObject({ why: 'paused_listener', item: 's1' });
    arrive(voice());
    await settle();
    expect(await r.run(3)).toMatchObject({ why: 'paused_listener', seconds: 0 });
    expect(ctx.state.sources).toHaveLength(0);
    expect((await r.deck.act('resume')).why).toBe('starting');
    await settle();
    expect((await r.run(1)).why).toBe('playing');
  });
  test('stop while starting ends it, unrendered', async () => {
    const r = rig(() => new Promise<MesmEngine>(() => undefined));
    await r.deck.play(speech('s1'));
    const st = await r.deck.act('stop');
    expect(st).toMatchObject({ why: 'stopped', item: '' });
    expect(ended(st, 's1')).toMatchObject({ end: 'stopped', rendered: false });
  });
});

describe('A8 speed', () => {
  test('the position is the share of the words whose audio has played, across a change part way', async () => {
    const r = rig(ready(voice((_s, speed = 1) => tone(4 / speed))));
    await r.deck.play(speech('s1'));
    const a = await r.run(2);                                                 // half of the first sentence
    const share = a.seconds / a.duration;
    expect(share).toBeGreaterThan(0.1);
    expect(share).toBeLessThan(0.2);
    r.deck.setSpeed(2);
    await settle();
    const b = r.deck.snapshot();
    expect(b.seconds).toBeCloseTo(a.seconds, 1);
    const c = await r.run(1);                                                 // the rest of the first sentence, at twice the speed
    expect(c.seconds / c.duration).toBeCloseTo(share * 2, 1);
  });
});

describe('A9 the next item', () => {
  test('starts at zero and is starting until its own sound plays', async () => {
    let n = 0;
    const r = rig(ready(voice(() => (++n > 1 ? new Promise<Float32Array>(() => undefined) : tone(2)))));
    await r.deck.enqueue(speech('s2', 'Two.'));
    await r.deck.play(speech('s1', 'One.'));
    expect((await r.run(1)).why).toBe('playing');
    const next = await r.run(3);
    expect(ended(next, 's1')).toMatchObject({ end: 'finished', rendered: true });
    expect(next).toMatchObject({ item: 's2', why: 'starting', seconds: 0 });
  });
});

describe('A10 what the listener is told', () => {
  const air = { id: 's1', address: '', handedId: 's1', handedText: text, title: 'Story', audio: false };
  const ds = { why: 'starting', item: 's1', block: 0, seconds: 0, duration: 10, place: { entry: 's1', digest: digestOf(text), start: 0, length: text.length, seconds: 0, total: 10 }, held: [], seq: 1, acked: 0, journal: [] };
  test('the bar says STARTING, not NOW PLAYING, and its button pauses', () => {
    const run = runOf(ds, air);
    expect(run).toMatchObject({ starting: true, playing: false, paused: false, sounding: true });
    expect(barInfo({ phase: 'idle', ...run }, { entries: [] })).toMatchObject({ state: 'starting', text: 'Story', playing: true });
  });
  test('the page says Starting, not On air', () => {
    const sheet = { version: 1, entries: [{ id: 's1', kind: 'story', title: 'Story', text: '', state: 'on_air', placed_by: 'phone', est_seconds: 10, source: { ref: 'pub:x', label: '', url: '' } }] } as never;
    const page = make({ sheet, playing: false, starting: true, now: 0 } as never);
    expect(page).toMatchObject({ state: 'starting', statusLine: 'Starting', playing: false, starting: true });
  });
});

describe('A11 HTML audio', () => {
  test('is starting until the element plays', async () => {
    unlockWebAudio();
    let started!: () => void;
    const el: WebAudioElement = { src: '', currentTime: 0, duration: 60, play: () => new Promise<void>((r) => { started = r; }), pause: () => undefined };
    const deck = createWebDeck({ createAudio: () => el, now: () => 0 });
    const first = await deck.play(item({ id: 'a', kind: 'audio', url: 'https://example.test/a.mp3' }));
    expect(first.why).toBe('starting');
    expect(first.journal.map((l) => l.type)).toEqual(['started']);
    started();
    await settle();
    const st = deck.snapshot();
    expect(st.why).toBe('playing');
    expect(st.journal.map((l) => l.type)).toEqual(['started', 'sounding']);
  });
});

describe('A10 through the radio: the sheet, the page and the button', () => {
  const story = (id: string): Entry => ({ id, kind: 'story', placed_by: 'listener', state: 'ahead', title: `T ${id}`, text: `Words of ${id}, said aloud.`, est_seconds: 10, revision: 0 });
  const radio = (r: ReturnType<typeof rig>) => {
    let file = '';
    return new RadioRuntime({ deck: r.deck, storage: { read: async () => file, write: async (t) => { file = t; }, remove: async () => { file = ''; } }, now: () => new Date('2023-11-14T22:00:00Z') });
  };
  test('a silent voice leaves the entry failed, never heard, and the page says why', async () => {
    const r = rig(ready(voice(() => tone(2, 0))));
    const rt = radio(r);
    rt.play(story('a'));
    await settle();
    await r.run(3);
    await rt.pump(); await settle(); await rt.pump();
    expect(rt.store.entry('a')?.ended?.outcome).toBe('failed');
    expect(rt.store.entry('a')?.state).not.toBe('heard');
    expect(rt.director.message).toBe('Can’t speak: The voice made no sound.');
  });
  test('A13 the page says why the first item failed while the next one is starting', () => {
    const sheet = { version: 1, entries: [{ ...story('b'), state: 'on_air' }] };
    const page = make({ sheet, playing: false, starting: true, message: 'Can’t speak: The voice did not arrive in time.', now: 1 } as never);
    expect(page).toMatchObject({ state: 'starting', starting: true, statusLine: 'Last try failed: The voice did not arrive in time. Starting' });
  });
  test('A16 pausing the item after a failed one says paused, not the old reason; sign-out leaves no reason', async () => {
    let n = 0;
    const r = rig((): Promise<MesmEngine> => Promise.resolve({ synth: () => (n++ === 0 ? Promise.resolve(tone(1, 0)) : new Promise<Float32Array>(() => undefined)) }));
    const rt = radio(r);
    rt.play({ ...story('a'), text: 'One.' });
    rt.store.place(story('b'), 'end', { by: 'listener' } as never);
    await settle();
    for (let i = 0; i < 3; i++) { await r.run(1); await rt.pump(); await settle(); }
    expect(rt.view()).toMatchObject({ current: 'T b', starting: true, message: 'Can’t speak: The voice made no sound.' });
    expect(await rt.toggle()).toBe('paused');
    await rt.pump();
    expect(rt.view()).toMatchObject({ paused: true, message: '' });
    await rt.signOut();
    expect(rt.director.message).toBe('');
  });
  test('while starting the radio is not playing, and the button and a video both pause it', async () => {
    const r = rig(() => new Promise<MesmEngine>(() => undefined));
    const rt = radio(r);
    rt.play(story('a'));
    await settle(); await rt.pump();
    expect(rt.view()).toMatchObject({ onAir: true, starting: true, playing: false, paused: false });
    expect(await rt.toggle()).toBe('paused');
    expect(r.deck.snapshot().why).toBe('paused_listener');
    expect(await rt.toggle()).toBe('resumed');
    expect(r.deck.snapshot().why).toBe('starting');
    expect(await rt.pauseIfPlaying()).toBe(true);
    expect(r.deck.snapshot().why).toBe('paused_listener');
  });
});

describe('A10 the contracts draw it', () => {
  const read = (f: string) => readFileSync(new URL(f, import.meta.url), 'utf8');
  test('the page button says Pause while starting, and the bar has a STARTING line', () => {
    expect(read('./radio.contract')).toContain('if rp.playing or rp.starting');
    expect(read('./bar.contract')).toContain('"STARTING"');
  });
});

describe('A12 the unlock file', () => {
  test('is a WAV with samples in it', () => {
    const b = Uint8Array.from(atob(SILENT_WAV.slice(SILENT_WAV.indexOf(',') + 1)), (c) => c.charCodeAt(0));
    const view = new DataView(b.buffer);
    expect(new TextDecoder().decode(b.slice(36, 40))).toBe('data');
    expect(view.getUint32(40, true)).toBeGreaterThan(0);
    expect(view.getUint32(40, true)).toBe(b.length - 44);
    expect(view.getUint32(4, true)).toBe(b.length - 8);
  });
});

// ---- Android: speech through an <audio> element, so it reaches a car ----------------------------------------------------
// Chromium on Android sends Web Audio to the phone's own speaker while Bluetooth is connected (issue 40479730), so there speech is WAV files on an <audio>
// element. Written before the change. The real player and output run over a fake element whose clock the test moves.
//  E1 Android speech still goes to an AudioContext, or the platform rule sends iPhone, iPad or desktop to the element.
//  E2 "playing" before the element's own clock has moved; a clock that stands still counts as sound or never fails.
//  E3 ready-to-play depends on an AudioContext there, or claims unlocked before any tap.
//  E4 the sentences are not joined (a gap at every one), the first sound waits for more than one sentence, the lookahead runs away, or words are lost or repeated.
//  E5 pause and resume make a new file or lose the place.
//  E6 a speed change sets playbackRate, or drops or repeats audio.
//  E7 items do not auto-advance, or each needs a new element (a new gesture).
//  E8 speech and podcast swap on the one element and leave the other's source, events, rate or place behind.
//  E9 a blob URL is never revoked.
//  E10 a refused play(), an AbortError or an `error` hangs or gives no reason.
//  E11 a pause by the car or the system reads as a broken voice, or the next item starts sound over it.
import { fakeElements, type FakeElements } from './fake-audio-element.ts';
import { createSpeechOutput, speechPlaysThroughElement, webAudioAudible } from './mesm-tts.ts';

describe('Android: speech through an audio element', () => {
  let els: FakeElements;
  beforeEach(() => { els = fakeElements(); resetSharedWebAudioForTest(); ctx.state.run = 'suspended'; });
  afterEach(() => { setWebDeckForTest(undefined); resetSharedWebAudioForTest(); els.restore(); });

  function android(load: (n: number) => Promise<MesmEngine> = ready(), tap = true) {
    if (tap) unlockWebAudio();
    let ms = 1000, loads = 0;
    const deck = createWebDeck({ createPlayer: () => new MesmTtsPlayer({ load: () => load(++loads), open: () => createSpeechOutput() }), now: () => ms });
    const run = async (seconds: number, step = 0.25): Promise<DeckState> => {
      await settle();
      let st = deck.snapshot();
      for (let t = 0; t < seconds - 1e-9; t += step) { ms += step * 1000; els.advance(step); await settle(); st = deck.snapshot(); }
      return st;
    };
    return { deck, run, el: () => els.wavElements()[0]! };
  }
  const uas = {
    'Android Chrome': ['Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36', true],
    'Android Firefox': ['Mozilla/5.0 (Android 14; Mobile; rv:140.0) Gecko/140.0 Firefox/140.0', true],
    'iPhone': ['Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1', false],
    'iPad': ['Mozilla/5.0 (iPad; CPU OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1', false],
    'desktop Chrome': ['Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36', false],
  } as const;
  for (const [name, [ua, element]] of Object.entries(uas)) test(`E1 ${name} speaks through ${element ? 'an audio element' : 'WebAudio'}`, () => { expect(speechPlaysThroughElement(ua)).toBe(element); });

  test('E1 E2 nothing is scheduled on an AudioContext, and "playing" waits for the element\'s clock', async () => {
    const r = android();
    await r.deck.play(speech('s1'));
    await settle();
    expect(r.deck.snapshot()).toMatchObject({ why: 'starting', seconds: 0 });
    const st = await r.run(1);
    expect(st.why).toBe('playing');
    expect(st.journal.map((l) => l.type)).toEqual(['started', 'sounding']);
    expect(st.seconds).toBeGreaterThan(0);
    expect(ctx.state.sources).toHaveLength(0);
    expect(r.el().playbackRate).toBe(1);
  });
  test('E2 a clock that stands still is never playing, then fails with a reason', async () => {
    els.state.frozen = true;
    const r = android();
    await r.deck.play(speech('s1'));
    const st = await r.run(10, 1);
    expect(st).toMatchObject({ why: 'starting', seconds: 0 });
    expect(ended(await r.run(60, 1), 's1')).toMatchObject({ end: 'failed', rendered: false, reason: 'No sound came out of the browser.' });
  });
  test('E3 no tap: paused, tap to play; after it, ready whatever the AudioContext does', async () => {
    els.state.activated = false;
    const r = android(ready(), false);
    expect(webAudioAudible()).toBe(false);
    expect((await r.deck.play(speech('s1'))).why).toBe('paused_listener');
    els.state.activated = true;
    unlockWebAudio();
    expect(webAudioAudible()).toBe(true);
    await r.deck.act('resume');
    expect((await r.run(1)).why).toBe('playing');
  });
  test('E4 E9 one sentence starts at once, what is ready is joined, the place rises, and every URL is revoked', async () => {
    const made: number[] = [];
    const r = android(ready(voice((s) => { made.push(made.length); return tone(1.5); })));
    await r.deck.play(speech('s1', 'One here. Two here. Three here. Four here. Five here. Six here. Seven here. Eight here.'));
    await settle();
    expect(els.made).toHaveLength(1);
    expect((await els.samples(els.made[0])).length).toBeLessThan(2.5 * RATE);
    expect(made.length).toBeLessThan(8);                                     // the lookahead holds the voice back
    let last = 0, st = r.deck.snapshot();
    for (let i = 0; i < 80 && st.item === 's1'; i++) { st = await r.run(0.25); if (st.item === 's1') { expect(st.seconds).toBeGreaterThanOrEqual(last); last = st.seconds; } }
    expect(ended(st, 's1')).toMatchObject({ end: 'finished', rendered: true });
    expect(made).toHaveLength(8);
    expect(els.made.length).toBeLessThanOrEqual(5);                          // joined: fewer files than sentences
    let total = 0;
    for (const url of els.made) total += (await els.samples(url)).length;
    expect(total / RATE).toBeGreaterThanOrEqual(8 * 1.5);                    // all eight, with their joins
    expect(total / RATE).toBeLessThan(8 * 2.5);
    expect(els.leaked()).toEqual([]);
  });
  test('E5 pause and resume keep the file and the place', async () => {
    const r = android();
    await r.deck.play(speech('s1'));
    const before = await r.run(2);
    const src = r.el().src, files = els.made.length, at = r.el().currentTime;
    await r.deck.act('pause');
    const held = await r.run(90, 2);
    expect(held).toMatchObject({ why: 'paused_listener', item: 's1' });
    expect(held.seconds).toBeCloseTo(before.seconds, 5);
    expect(r.el().paused).toBe(true);
    await r.deck.act('resume');
    expect([r.el().src, els.made.length, r.el().currentTime]).toEqual([src, files, at]);
    const after = await r.run(0.5);
    expect(after.why).toBe('playing');
    expect(after.seconds).toBeGreaterThan(before.seconds);
  });
  test('E6 E9 a speed change says the rest again from the same place, at playbackRate 1', async () => {
    const said: number[] = [];
    const r = android(ready(voice((_s, speed = 1) => { said.push(speed); return tone(4 / speed); })));
    await r.deck.play(speech('s1'));
    const a = await r.run(2);
    r.deck.setSpeed(2);
    await settle();
    expect(r.deck.snapshot().seconds).toBeCloseTo(a.seconds, 1);
    expect(r.el().playbackRate).toBe(1);
    expect((await els.samples(r.el().src)).length / RATE).toBeLessThan(2);
    expect(said).toContain(2);
    const done = await r.run(10);
    expect(ended(done, 's1')).toMatchObject({ end: 'finished' });
    expect(els.leaked()).toEqual([]);
  });
  test('E7 E9 two items advance on the one element with no new tap, and Stop leaves it usable', async () => {
    const r = android(ready(voice(() => tone(2))));
    await r.deck.enqueue(speech('s2', 'Two here. And more.'));
    await r.deck.play(speech('s1', 'One here. And more.'));
    const count = els.all.length;
    const st = await r.run(12);
    expect(ended(st, 's1')).toMatchObject({ end: 'finished' });
    expect(ended(st, 's2')).toMatchObject({ end: 'finished' });
    expect(els.all.length).toBe(count);
    expect(els.wavElements()).toHaveLength(1);
    await r.deck.play(speech('s3'));
    await r.run(1);
    await r.deck.act('stop');
    expect(r.el().src).toBe('');
    expect(r.el().count('ended')).toBe(0);
    await r.deck.play(speech('s4'));
    expect((await r.run(1)).why).toBe('playing');
    await r.deck.act('stop');
    expect(els.leaked()).toEqual([]);
  });
  test('E8 speech then podcast then speech leaves nothing of one with the other', async () => {
    const r = android();
    r.deck.setSpeed(1.5);
    await r.deck.play(speech('s1'));
    await r.run(1);
    const el = r.el();
    await r.deck.play(item({ id: 'p', kind: 'audio', url: 'https://example.test/p.mp3' }));
    await settle();
    expect([el.src, el.playbackRate, el.currentTime, el.paused]).toEqual(['https://example.test/p.mp3', 1.5, 0, false]);
    expect(el.count('pause')).toBe(0);                                         // none of speech's listeners
    el.advance(5);
    expect(r.deck.snapshot()).toMatchObject({ item: 'p', seconds: 5 });
    await r.deck.play(speech('s2'));
    await settle();
    expect(el.src).toStartWith('blob:');
    expect([el.playbackRate, el.count('loadedmetadata'), el.count('ended')]).toEqual([1, 0, 1]);
    expect((await r.run(1)).why).toBe('playing');
  });
  for (const [name, reason, expected] of [['NotSupportedError', 'no decoder', 'The audio could not play.'], ['SecurityError', 'blocked', 'The audio could not play.']] as const) {
    test(`E10 play() refused with ${name} fails with a reason`, async () => {
      const r = android();
      els.state.playResult = () => Promise.reject(Object.assign(new Error(reason), { name }));
      await r.deck.play(speech('s1'));
      await settle();
      expect(ended(r.deck.snapshot(), 's1')).toMatchObject({ end: 'failed', rendered: false, reason: expected });
      expect(els.leaked()).toEqual([]);
    });
  }
  test('E10 an AbortError is not a failure', async () => {
    const r = android();
    els.state.playResult = () => Promise.reject(Object.assign(new Error('interrupted'), { name: 'AbortError' }));
    await r.deck.play(speech('s1'));
    await settle();
    expect(r.deck.snapshot()).toMatchObject({ item: 's1' });
  });
  test('E10 a play() the browser does not allow waits as paused, and the tap plays it', async () => {
    const r = android();
    els.state.playResult = () => Promise.reject(Object.assign(new Error('gesture'), { name: 'NotAllowedError' }));
    await r.deck.play(speech('s1'));
    const held = await r.run(90, 2);
    expect(held).toMatchObject({ why: 'paused_listener', item: 's1' });
    els.state.playResult = undefined;
    unlockWebAudio();
    await r.deck.act('resume');
    expect((await r.run(1)).why).toBe('playing');
  });
  test('E10 an element `error` part way fails with a reason', async () => {
    const r = android();
    await r.deck.play(speech('s1'));
    await r.run(1);
    r.el().emit('error');
    await settle();
    expect(ended(r.deck.snapshot(), 's1')).toMatchObject({ end: 'failed', rendered: true, reason: 'The audio could not play.' });
    expect(els.leaked()).toEqual([]);
  });
  test('E11 a pause from the car is a pause: no failure, nothing restarts, and resume goes on', async () => {
    const r = android();
    await r.deck.play(speech('s1'));
    const before = await r.run(2);
    r.el().pause();
    await settle();
    const held = await r.run(90, 2);
    expect(held).toMatchObject({ why: 'paused_listener', item: 's1' });
    expect(held.seconds).toBeCloseTo(before.seconds, 1);
    expect(r.el().paused).toBe(true);
    await r.deck.act('resume');
    expect((await r.run(0.5)).why).toBe('playing');
  });
  test('E11 the car pausing just as a file ends, then playing, goes on with the next sentence', async () => {
    const r = android();
    await r.deck.play(speech('s1'));
    await r.run(2);
    const el = r.el(), files = el.sources.length;
    el.pause(); await settle();
    el.ended = true; el.emit('ended'); await settle();                       // the end was already on its way
    expect(r.deck.snapshot().why).toBe('paused_listener');
    expect(el.sources.length).toBe(files);
    await el.play(); el.emit('play'); await settle();
    expect(el.sources.length).toBe(files + 1);
    expect(el.paused).toBe(false);
    expect((await r.run(1)).why).toBe('playing');
  });
  test('E11 the system resuming what it paused is playing again; a pause by the listener stays one', async () => {
    const r = android();
    await r.deck.play(speech('s1'));
    await r.run(2);
    r.el().pause(); await settle();
    expect(r.deck.snapshot().why).toBe('paused_listener');
    await r.el().play(); r.el().emit('play'); await settle();
    expect((await r.run(0.5)).why).toBe('playing');
    await r.deck.act('pause');
    await r.el().play(); r.el().emit('play'); await settle();                  // the car's play button while the radio says paused
    expect(r.el().paused).toBe(true);
    r.el().pause();
    expect((await r.run(2)).why).toBe('paused_listener');
  });
});
