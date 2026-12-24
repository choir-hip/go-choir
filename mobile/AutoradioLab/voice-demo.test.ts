// Failure list for voice-demo.ts (written before the implementation):
//  V15 the unlock or the hush is not done synchronously in the tap, a previous preview is not stopped, or the demo is not played in the chosen voice.
//  V16 a host without browser audio creates a player or pauses the radio; a preview error throws or leaves an unhandled rejection.
//  V17 stop() does not silence the preview; a rapid replacement lets the old voice talk over the new one.
import { describe, expect, test } from 'bun:test';
import { createVoicePreviewer, defaultVoicePreviewer, type VoicePreviewPlayer } from './voice-demo.ts';
import type { Voice } from './voice-choice.ts';

const voice = (id: string, label: string): Voice => ({ id, label, accent: 'us', engine: 'heart-v3', sampleRateHz: 24000, gainDb: 0, leadingSilenceMs: 20, trailingGapScale: 1, multiVoiceReady: true });
const tick = () => new Promise((r) => setTimeout(r, 0));

function rig(o: { host?: boolean; reject?: boolean; hold?: boolean } = {}) {
  const events: string[] = [];
  const plays: { text: string; voice: string; speed?: number }[] = [];
  const stops = { player: 0 };
  const finishes: ((o: string) => void)[] = [];
  const player: VoicePreviewPlayer = {
    play(text, voiceId, speed) {
      events.push(`play:${voiceId}`);
      plays.push({ text, voice: voiceId, speed });
      if (o.reject) return Promise.reject(new Error('boom'));
      if (o.hold) return new Promise((r) => { finishes.push(r as never); });
      return Promise.resolve('ended');
    },
    stop() { stops.player += 1; events.push('player-stop'); },
  };
  let players = 0;
  const previewer = createVoicePreviewer({
    isHost: () => o.host !== false,
    unlock: () => { events.push('unlock'); return true; },
    createPlayer: () => { players += 1; return player; },
    pauseRadio: () => { events.push('pause-radio'); },
  });
  return { previewer, events, plays, stops, playerCount: () => players, finishAll: (x = 'ended') => { for (const f of finishes.splice(0)) f(x); } };
}

describe('V15 the preview seam', () => {
  test('arm unlocks and hushes synchronously; play speaks in the chosen voice at natural speed', async () => {
    const r = rig();
    const v = voice('maeve', 'Maeve');
    r.previewer.arm();
    expect(r.events).toEqual(['unlock', 'pause-radio']);
    const started = r.previewer.play(v, "Hi, I'm Maeve. This is how Autoradio sounds with my voice.");
    expect(r.events).toContain('play:maeve');
    expect(r.plays[0]).toEqual({ text: "Hi, I'm Maeve. This is how Autoradio sounds with my voice.", voice: 'maeve', speed: 1 });
    await started;
    expect(r.playerCount()).toBe(1);
  });
  test('a second arm stops the previous player immediately and creates the player once', () => {
    const r = rig({ hold: true });
    const v = voice('wren', 'Wren');
    r.previewer.arm();
    void r.previewer.play(v, 'one');
    r.previewer.arm();
    expect(r.stops.player).toBe(1);
    expect(r.events.filter((e) => e === 'unlock')).toHaveLength(2);
    void r.previewer.play(voice('hugh', 'Hugh'), 'two');
    expect(r.playerCount()).toBe(1);
    expect(r.plays.map((p) => p.voice)).toEqual(['wren', 'hugh']);
    r.previewer.stop();
    expect(r.stops.player).toBe(2);
  });
});

describe('V16 safety', () => {
  test('no browser host creates no player, pauses nothing, and play does nothing', async () => {
    const r = rig({ host: false });
    r.previewer.arm();
    expect(r.events).toEqual(['unlock']);
    expect(await r.previewer.play(voice('heart', 'Heart'), 'sample')).toBeUndefined();
    expect(r.playerCount()).toBe(0);
    expect(r.events).not.toContain('pause-radio');
    r.previewer.stop();
  });
  test('a rejecting or throwing player never rejects the preview promise', async () => {
    const r = rig({ reject: true });
    r.previewer.arm();
    expect(await r.previewer.play(voice('maeve', 'Maeve'), 'sample')).toBeUndefined();
    const throwing = createVoicePreviewer({ isHost: () => true, unlock: () => { throw new Error('blocked'); }, createPlayer: () => { throw new Error('no audio'); }, pauseRadio: () => { throw new Error('no radio'); } });
    expect(() => throwing.arm()).not.toThrow();
    expect(await throwing.play(voice('maeve', 'Maeve'), 'sample')).toBe('error');
    expect(() => throwing.stop()).not.toThrow();
  });
  test('the default previewer is quiet where there is no AudioContext', async () => {
    expect(() => defaultVoicePreviewer.arm()).not.toThrow();
    expect(await defaultVoicePreviewer.play(voice('heart', 'Heart'), 'sample')).toBeUndefined();
    expect(() => defaultVoicePreviewer.stop()).not.toThrow();
  });
});

describe('V17 replacement ordering', () => {
  test('the latest arming wins and an older play resolves as cancelled after the newer one', async () => {
    const r = rig({ hold: true });
    const a = r.previewer.play(voice('wren', 'Wren'), 'one');
    r.previewer.arm();
    const b = r.previewer.play(voice('hugh', 'Hugh'), 'two');
    r.finishAll('ended');
    await tick();
    expect(await a).toBe('cancelled');
    expect(await b).toBe('ended');
  });
  test('starting web deck playback or Choir Desk listen stops an active voice preview so voices never overlap', async () => {
    const { readFileSync } = require('node:fs');
    const demo = readFileSync(new URL('./voice-demo.ts', import.meta.url), 'utf8');
    const deck = readFileSync(new URL('./deck-web.ts', import.meta.url), 'utf8');
    const listen = readFileSync(new URL('./desk-listen.ts', import.meta.url), 'utf8');
    expect(demo).toContain('onWebDeckStart(() => { defaultVoicePreviewer.stop(); });');
    expect(demo).toContain('onDeskListenStart(() => { defaultVoicePreviewer.stop(); });');
    expect(deck).toContain('notifyBeforePlay();');
    expect(listen).toContain('beforeListenHooks');
    const { onWebDeckStart, createWebDeck } = await import('./deck-web.ts');
    const { onDeskListenStart, deskListen } = await import('./desk-listen.ts');
    let deckStopped = 0;
    let listenStopped = 0;
    onWebDeckStart(() => { deckStopped += 1; });
    onDeskListenStart(() => { listenStopped += 1; });
    const d = createWebDeck({
      audioReady: () => true,
      player: { play: () => Promise.resolve('ended'), pause: () => undefined, resume: () => undefined, stop: () => undefined, report: () => ({ availability: 'ready', playback: 'idle', message: '' }), progress: () => ({ heard: true, samples: 1, at: 0 }) },
    });
    await d.play({ id: 'i1', kind: 'speech', url: '', paragraphs: 'Hello.', block: 0, start: 0, end: 0, seconds: 0, title: '', show: '', requiresPreviousHeard: false });
    expect(deckStopped).toBeGreaterThan(0);
    await deskListen('doc:1', 'Hello.', undefined, { play: () => Promise.resolve('ended'), stop: () => undefined, report: () => ({ availability: 'ready', playback: 'idle', message: '' }) } as never);
    expect(listenStopped).toBeGreaterThan(0);
  });
});
