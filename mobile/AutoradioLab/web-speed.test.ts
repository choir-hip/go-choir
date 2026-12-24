// Failure list for web-speed.ts and the web speed wiring (written before the implementation):
//  W1 a speed outside [0.5, 3.0] is not clamped, a UI speed is not snapped to 0.05, or a non-number is not 1.
//  W2 the speed does not persist at app:/data/web-speed.json, an unreadable or wrong file is not 1, a failed write claims saved,
//     a stale generation write lands after sign-out, or currentWebSpeed is not synchronous under the account generation.
//  W3 sign-out does not wipe the file or reset the speed to 1, or the grants do not name it.
//  W4 the browser deck does not start at the saved speed, does not pass it to speech, takes elapsed from anywhere but the audio heard,
//     does not set playbackRate on audio elements and live setSpeed, lets an audio element change pitch with speed, or does not reset to 1 on wipe.
//  W5 radioPage prefers the stale static radioView speed on web instead of the live facts speed, or loses native rawSpeed precedence;
//     radio-bridge facts on web do not carry currentWebSpeed.
//  W6 the contracts or app.ts do not wire the web speed source/actions, or the web shows a speed control other than the phone's one toggle and drawer.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { bindNative, nextGeneration, resetSeam } from './api.ts';
import { WIPES, wipeAll, wipedPaths } from './account.ts';
import { createWebDeck, estimateSpeechSeconds, setWebDeckForTest, type SpeechPlayer, type WebAudioElement } from './deck-web.ts';
import { item, type DeckItem } from './deck.ts';
import { EMPTY_FACTS, radioPage } from './radio-page.ts';
import { getRadio, radioPageFacts, resetRadio } from './radio-bridge.ts';
import { nativeOps } from './native-answers.ts';
import {
  DEFAULT_WEB_SPEED, MAX_WEB_SPEED, MIN_WEB_SPEED, WEB_SPEED_FILE, clampWebSpeed, currentWebSpeed, forgetWebSpeed,
  loadWebSpeed, saveWebSpeed, snapWebSpeed, wipeWebSpeed,
} from './web-speed.ts';

const read = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const tick = () => new Promise((r) => setTimeout(r, 0));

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
const bytes = (s: string) => new TextEncoder().encode(s);

beforeEach(() => { resetSeam(); resetRadio(); forgetWebSpeed(); });
afterEach(() => { resetRadio(); setWebDeckForTest(undefined); forgetWebSpeed(); });

describe('W1 clamping and snapping', () => {
  test('clamps to 0.5..3, snaps to 0.05, default 1', () => {
    expect([MIN_WEB_SPEED, MAX_WEB_SPEED, DEFAULT_WEB_SPEED]).toEqual([0.5, 3, 1]);
    expect(clampWebSpeed(0.1)).toBe(0.5);
    expect(clampWebSpeed(9)).toBe(3);
    expect(clampWebSpeed(1.3)).toBeCloseTo(1.3, 5);
    expect(clampWebSpeed(NaN)).toBe(1);
    expect(clampWebSpeed(undefined)).toBe(1);
    expect(snapWebSpeed(1.234)).toBe(1.25);
    expect(snapWebSpeed(0.51)).toBe(0.5);
    expect(snapWebSpeed(2.998)).toBe(3);
    expect(snapWebSpeed(NaN)).toBe(1);
    expect(snapWebSpeed(0.75)).toBe(0.75);
  });
});

describe('W2 persistence and the synchronous copy', () => {
  test('saves the JSON file, loads it, rejects corrupt files as 1', async () => {
    const m = mem();
    expect(await loadWebSpeed(m.storage)).toBe(1);
    expect(currentWebSpeed()).toBe(1);
    expect(await saveWebSpeed(m.storage, 1.5)).toBe(true);
    expect(JSON.parse(new TextDecoder().decode(m.files.get(WEB_SPEED_FILE)))).toEqual({ v: 1, speed: 1.5 });
    expect(currentWebSpeed()).toBe(1.5);
    forgetWebSpeed();
    expect(currentWebSpeed()).toBe(1);
    expect(await loadWebSpeed(m.storage)).toBe(1.5);
    expect(currentWebSpeed()).toBe(1.5);
    for (const text of ['', 'not json', 'null', '[]', '{}', '{"v":2,"speed":2}', '{"v":1,"speed":"2"}', '{"v":1,"speed":-1}', '{"v":1,"speed":0}']) {
      const c = mem(); c.files.set(WEB_SPEED_FILE, bytes(text));
      expect(await loadWebSpeed(c.storage)).toBe(1);
    }
    const rounded = mem(); rounded.files.set(WEB_SPEED_FILE, bytes('{"v":1,"speed":1.234}'));
    expect(await loadWebSpeed(rounded.storage)).toBe(1.25);
  });
  test('a failed write and a stale generation save are refused', async () => {
    const m = mem();
    m.fs.atomicWriteFile = async () => { throw new Error('disk full'); };
    expect(await saveWebSpeed(m.storage, 2)).toBe(false);
    expect(currentWebSpeed()).toBe(1);
    expect(m.files.size).toBe(0);
    const n = mem();
    const stale = saveWebSpeed(n.storage, 2); nextGeneration();
    expect(await stale).toBe(false);
    expect(n.files.size).toBe(0);
    expect(await saveWebSpeed(undefined, 2)).toBe(false);
  });
  test('a stale loadWebSpeed finishing after a newer saveWebSpeed returns the newer saved speed', async () => {
    const m = mem();
    m.files.set(WEB_SPEED_FILE, bytes('{"v":1,"speed":1}'));
    let releaseRead!: () => void;
    const origRead = m.fs.readFile;
    m.fs.readFile = async (p) => { await new Promise<void>((r) => { releaseRead = r; }); return origRead(p); };
    const pendingLoad = loadWebSpeed(m.storage);
    expect(await saveWebSpeed(m.storage, 2)).toBe(true);
    releaseRead();
    expect(await pendingLoad).toBe(2);
    expect(currentWebSpeed()).toBe(2);
  });
});

describe('W3 sign-out wipe and grants', () => {
  test('the file is in the wipe list and wipedPaths, and the wipe resets speed to 1', async () => {
    expect(wipedPaths()).toContain(WEB_SPEED_FILE);
    expect(WIPES.some((w) => w.name === 'web-speed')).toBe(true);
    const app = read('./app.ts');
    expect(app).toContain('fs.read app:/data/web-speed.json');
    expect(app).toContain('fs.write app:/data/web-speed.json');
    const m = mem();
    expect(await saveWebSpeed(m.storage, 2)).toBe(true);
    expect(currentWebSpeed()).toBe(2);
    expect(await wipeAll(m.storage, undefined, WIPES.filter((w) => w.name === 'web-speed'))).toEqual([]);
    expect(m.files.size).toBe(0);
    expect(currentWebSpeed()).toBe(1);
    expect(await wipeWebSpeed(undefined)).toBeUndefined();
  });
});

function fakeSpeech() {
  const calls: { text: string; voice: string; speed?: number }[] = [];
  const setSpeeds: number[] = [];
  let heard = { media: 0, samples: 0, words: '' };
  const log: string[] = [];
  let finish: ((o: 'ended' | 'cancelled' | 'unavailable' | 'error') => void) | undefined;
  let report = { availability: 'ready' as const, playback: 'idle' as const, message: '' };
  const player: SpeechPlayer = {
    play(text, voice, speed) { calls.push({ text, voice, speed }); heard = { media: 0, samples: 1, words: text }; log.push('play'); report = { ...report, playback: 'playing' }; return new Promise((r) => { finish = r; }); },
    pause() { log.push('pause'); report = { ...report, playback: 'paused' }; },
    resume() { log.push('resume'); report = { ...report, playback: 'playing' }; },
    stop() { log.push('stop'); report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.('cancelled'); },
    setSpeed(speed) { setSpeeds.push(speed); },
    report: () => report,
    progress: () => ({ heard: heard.samples > 0, samples: heard.samples, at: heard.samples > 0 ? Math.min(1, heard.media / estimateSpeechSeconds(heard.words)) : 0 }),
  };
  return { player, calls, setSpeeds, log, hear: (media: number) => { heard = { ...heard, media: heard.media + media, samples: heard.samples + 24000 }; }, finish: (o: 'ended' = 'ended') => { report = { ...report, playback: 'idle' }; const f = finish; finish = undefined; f?.(o); } };
}

class FakeAudio implements WebAudioElement {
  src: string; currentTime = 0; duration = 0; playbackRate = 1; ended = false; preload = '';
  preservesPitch = false; mozPreservesPitch = false; webkitPreservesPitch = false;
  pitchHeld(): boolean { return this.preservesPitch && this.mozPreservesPitch && this.webkitPreservesPitch; }
  dropPitch(): void { this.preservesPitch = this.mozPreservesPitch = this.webkitPreservesPitch = false; }
  private listeners = new Map<string, (() => void)[]>();
  constructor(url: string) { this.src = url; }
  play(): Promise<void> | void {}
  pause(): void {}
  addEventListener(type: string, fn: () => void): void { const l = this.listeners.get(type) ?? []; l.push(fn); this.listeners.set(type, l); }
  removeEventListener(type: string, fn: () => void): void { const l = this.listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); }
  emit(type: string): void { for (const fn of [...(this.listeners.get(type) ?? [])]) fn(); }
}

const speech = (id: string, text = 'One two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen.'): DeckItem =>
  item({ id, kind: 'speech', title: id, paragraphs: text, segment: 'story' });
const audio = (id: string): DeckItem => item({ id, kind: 'audio', title: id, url: `https://example.test/${id}.mp3` });

describe('W4 browser deck speed', () => {
  test('speech starts at the saved speed, and elapsed is what the player says was heard', async () => {
    const m = mem();
    expect(await saveWebSpeed(m.storage, 2)).toBe(true);
    let now = 0;
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, now: () => now });
    expect(deck.speed()).toBe(2);
    await deck.play(speech('s1'));
    expect(f.calls[0].speed).toBe(2);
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
    await deck.act('pause');
    const frozen = (await deck.state()).seconds;
    now += 5000;
    expect((await deck.state()).seconds).toBeCloseTo(frozen, 2);
    await deck.wipe();
    expect(deck.speed()).toBe(1);
    expect(f.setSpeeds).toContain(1);
  });
  test('audio elements take playbackRate at start, loadedmetadata and live setSpeed; clamps out-of-range speeds', async () => {
    const elements: FakeAudio[] = [];
    const createAudio = (url: string) => { const el = new FakeAudio(url); elements.push(el); return el; };
    const f = fakeSpeech();
    const deck = createWebDeck({ player: f.player, createAudio, now: () => 0, speed: () => 1 });
    await deck.play(audio('ep'));
    const el = elements[0];
    expect(el.playbackRate).toBe(1);
    expect(el.pitchHeld()).toBe(true);
    el.dropPitch();
    deck.setSpeed(1.25);
    expect(el.playbackRate).toBe(1.25);
    expect(el.pitchHeld()).toBe(true);
    deck.setSpeed(9);
    expect(deck.speed()).toBe(3);
    expect(el.playbackRate).toBe(3);
    el.dropPitch();
    el.emit('loadedmetadata');
    expect(el.playbackRate).toBe(3);
    expect(el.pitchHeld()).toBe(true);
    deck.setSpeed(0.1);
    expect(deck.speed()).toBe(0.5);
    expect(el.playbackRate).toBe(0.5);
  });
});

describe('W5 radio page and facts speed', () => {
  const sheet = JSON.stringify({ version: 1, entries: [{ id: 's-1', kind: 'story', placed_by: 'desk', state: 'on_air', title: 'Story', est_seconds: 180, revision: 0 }] });
  test('web prefers facts.speed over the static radioView speed; native keeps rawSpeed first', () => {
    const base = { ...EMPTY_FACTS, at: 100, sheet, playing: true, onAir: true, progress: 0.25, spokenDuration: 300, speed: 1.5 };
    const web = radioPage({ ...base, webSpeed: true, speed: 1.5 }, {}, { entries: [] }, 0, 1.0);
    expect(web.elapsed).toBe('0:50'); expect(web.remaining).toBe('-2:30');
    const webLow = radioPage({ ...base, webSpeed: true, speed: 1 }, {}, { entries: [] }, 0, 1.5);
    expect(webLow.elapsed).toBe('1:15'); expect(webLow.remaining).toBe('-3:45');
    const native = radioPage({ ...base, webSpeed: false, speed: 1 }, {}, { entries: [] }, 0, 1.5);
    expect(native.elapsed).toBe('0:50'); expect(native.remaining).toBe('-2:30');
  });
  test('the web facts carry currentWebSpeed and webSpeed true; readFacts speed reaches the runtime', async () => {
    const m = mem();
    expect(await saveWebSpeed(m.storage, 1.5)).toBe(true);
    bindNative(null);
    const facts = await radioPageFacts(undefined, undefined);
    expect(facts.webSpeed).toBe(true);
    expect(facts.speed).toBe(1.5);
    const r = await getRadio(undefined, undefined);
    expect(r.rt.speed()).toBe(1.5);
    await tick();
  });
});

describe('W6 wiring', () => {
  test('native ops, app sources, members and radio contracts carry the web speed', () => {
    expect(nativeOps('web')).toEqual({ known: true, all: false, ops: ['radioSpeed'] });
    expect(nativeOps('android').ops).not.toContain('radioSpeed');
    const app = read('./app.ts');
    expect(app).toContain('webSpeed: async');
    expect(app).toContain('webSpeedSet: async');
    expect(app).toContain("import { currentWebSpeed, loadWebSpeed, saveWebSpeed, snapWebSpeed } from './web-speed.ts';");
    expect(app).toContain('webDeck().setSpeed(next)');
    const bar = read('./members-bar.contract');
    expect(bar).toContain('derive speedNow = speedLive > 0 and speedBase == ri.speedValue ? speedLive : ri.speedValue');
    expect(bar).toContain('resource wsp = webSpeed(signedOutTick) when inBrowser as shape WebSpeed else empty(speed=1)');
    expect(bar).toContain('mutation wspm as shape WebSpeed refreshes wsp, rpulse');
    expect(bar).toContain('derive speedActive = inBrowser ? (speedLive > 0 and speedBase == wsp.speed ? speedLive : wsp.speed) : speedNow');
    expect(bar).toContain('send wspm = webSpeedSet(speed)');
    expect(bar).toContain('send wspm = webSpeedSet("1")');
    const radio = read('./radio.contract');
    expect(radio).not.toContain('radio-speed-presets');
    expect(radio).not.toContain('radio-speed-preset-');
    expect(radio).not.toContain('press=setSpeed(');
    for (const id of ['toggle', 'drawer', 'down', 'slider', 'up', 'reset']) expect(radio.split(`testId="radio-speed-${id}"`).length).toBe(2);
    const bridge = read('./radio-bridge.ts');
    expect(bridge).toContain('if (!later) return { ...NO_FACTS, speed: currentWebSpeed() };');
    expect(bridge).toContain('webSpeed,');
  });
});
