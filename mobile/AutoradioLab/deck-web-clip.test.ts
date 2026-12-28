// Failure list for fingerprint-matched podcast clips in the browser deck (deck-web.ts over clip-locator.ts):
//  C1 a held clip is prefetched once while the item before it plays; it plays the exact cut bytes from the located offset, logs
//     `clip-located offset_s=...`, reports episode-time seconds, finishes rendered, revokes the object URL, and plays on
//  C2 an unusable clipRecord fails the item cleanly and never plays the raw URL/timestamps
//  C3 a refused locate (not in the window, 200 host, CORS/fetch error) fails cleanly with the locator's words and never plays raw audio
//  C4 skipping or wiping while locating aborts/ignores the late result: no audio, no object URL, no journal line for the next account
//  C5 pause during locate holds sound until resume; seekTo/seekBy map episode seconds into the cut local file
//  C6 Keep listening (clearEnd) does not interrupt the cut file and continues the full episode at clipEndInEpisode on the resolved
//     URL (fallback to the record's audio URL); if the episode cannot start, the heard clip still ends finished and the deck plays on
//  C7 trimming a held clip aborts its prefetch; skipping/stopping an active clip revokes its object URL and advances
//  C8 public and signed-in use the same deck path: clipRecord alone drives relocation (no auth dependency)
import { afterEach, describe, expect, test } from 'bun:test';
import { item, type DeckItem, type DeckState } from './deck.ts';
import { createWebDeck, setWebDeckForTest, type SpeechPlayer, type WebAudioElement } from './deck-web.ts';
import { ClipLocator, type ClipLocating } from './clip-locator.ts';
import type { ClipFingerprintRecord } from './clip-fingerprint.ts';
import { locate, unpack } from './clip-fingerprint.ts';
import { GatedFetch, PcmContainer, ServedFile, WavDecoder, fpRecord, synth, wavPcm } from './clip-test-support.ts';

const tick = () => new Promise((r) => setTimeout(r, 0));
const settle = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); await tick(); for (let i = 0; i < 8; i++) await Promise.resolve(); };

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

function fakeSpeech() {
  let finish: ((o: 'ended' | 'cancelled') => void) | undefined;
  let heard = false;
  const log: string[] = [];
  const player: SpeechPlayer = {
    play(text, voice, _speed, _now) {
      heard = false; log.push('play' + (voice ? ':' + voice : ''));
      return new Promise((resolve) => { finish = resolve; });
    },
    pause() { log.push('pause'); },
    resume() { log.push('resume'); },
    stop() { log.push('stop'); const f = finish; finish = undefined; f?.('cancelled'); },
    report: () => ({ availability: 'ready', playback: 'playing', message: '' }),
    progress: () => ({ heard, samples: heard ? 1 : 0, at: 0 }),
  };
  return {
    player, log,
    sound() { heard = true; },
    finish() { heard = true; const f = finish; finish = undefined; f?.('ended'); },
  };
}

const speech = (id: string): DeckItem => item({ id, kind: 'speech', title: id, paragraphs: 'One two three four five six seven eight nine ten.', segment: 'story' });
const audio = (id: string, o: Partial<DeckItem> = {}): DeckItem => item({ id, kind: 'audio', title: id, url: `https://example.test/${id}.mp3`, ...o });

function clipRecordJSON(rec: ClipFingerprintRecord, id = 'clip-0000000000c1', audioURL = 'https://example.test/ep.mp3'): string {
  return JSON.stringify({
    clip_id: id, audio_url: audioURL, start: rec.start, end: rec.end, show: 'Show', episode_title: 'Ep', quote: 'q', support: 0.9,
    fingerprint: {
      version: rec.version, head: Buffer.from(rec.head).toString('base64'), tail: Buffer.from(rec.tail).toString('base64'),
      head_at: rec.headAt, tail_at: rec.tailAt, start: rec.start, end: rec.end, file_bytes: rec.fileBytes, file_seconds: rec.fileSeconds,
      first_frame_offset: rec.firstFrameOffset, bitrate_kbps: rec.bitrateKbps, seekable_by_bitrate: rec.seekableByBitrate,
    },
  });
}

function rig(config: { source?: Int16Array; leadSeconds?: number; rec?: ClipFingerprintRecord; fetcher?: (source: Int16Array, rec: ClipFingerprintRecord) => ReturnType<typeof makeFetcher>; resolvedURL?: string } = {}) {
  const source = config.source ?? synth(80, 7);
  const rec = config.rec ?? fpRecord(source, 10, 40);
  const lead = synth(config.leadSeconds ?? 7.3, 1234);
  const served = new Int16Array(lead.length + source.length);
  served.set(lead, 0); served.set(source, lead.length);
  const fetcher = config.fetcher ? config.fetcher(source, rec) : new ServedFile(served, 206, undefined, config.resolvedURL);
  const lines: string[] = [];
  const locator = new ClipLocator({ fetcher, decoder: WavDecoder, container: PcmContainer, margin: 40, log: (line) => lines.push(line) });
  const elements: FakeAudio[] = [];
  const blobs = new Map<string, { bytes: Uint8Array; mime: string; revoked: boolean }>();
  let blobN = 0;
  const objectURL = (bytes: Uint8Array, mime: string) => {
    const url = `blob:test/${++blobN}`;
    const rec = { bytes: bytes.slice(), mime, revoked: false };
    blobs.set(url, rec);
    return { url, revoke: () => { rec.revoked = true; } };
  };
  const createAudio = (url: string) => {
    const el = new FakeAudio(url);
    elements.push(el);
    return el;
  };
  const speechFake = fakeSpeech();
  let now = 0;
  const deck = createWebDeck({
    player: speechFake.player, createAudio, objectURL, locator, now: () => (now += 1000), voice: () => 'heart',
  });
  return { deck, locator, lines, fetcher, elements, blobs, objectURL, rec, source, served, speech: speechFake };
}

function makeFetcher(source: Int16Array, _rec: ClipFingerprintRecord) { return new ServedFile(source); }

const ended = (s: DeckState, id: string) => s.journal.find((l) => l.type === 'ended' && l.item === id);
const clipItem = (rec: ClipFingerprintRecord, id = 'c1', o: Partial<DeckItem> = {}): DeckItem =>
  audio(id, { url: 'https://example.test/ep.mp3', start: rec.start, end: rec.end, clipRecord: clipRecordJSON(rec, `clip-${id.padEnd(12, '0')}`), ...o });

afterEach(() => { setWebDeckForTest(undefined); });

describe('C1 prefetched located clip plays its cut bytes', () => {
  test('prefetch once during speech, play located bytes, log offset, report episode seconds, finish and revoke, advance', async () => {
    const r = rig({ resolvedURL: 'https://cdn.example/landed.mp3' });
    await r.deck.enqueue(speech('s')); // no-op current undefined? enqueue starts when empty: avoid; play speech first
    await r.deck.play(speech('s'));
    r.speech.sound();
    await r.deck.enqueue(clipItem(r.rec), 0);
    await r.deck.enqueue(audio('next'), 1);
    expect(r.fetcher.calls).toBe(1);                             // prefetched while the preceding speech plays
    await settle();
    expect(r.lines.length).toBe(1);
    expect(r.lines[0]).toContain('ok=true');
    expect(r.speech.log.some((l) => l === 'play:heart')).toBe(true);
    // the located clip was not started while speech was still playing
    expect(r.elements.length).toBe(0);
    r.speech.finish();
    await settle();
    let s = await r.deck.state();
    expect(s.item).toBe('c1');
    expect(s.why).toBe('playing');
    expect(r.fetcher.calls).toBe(1);                             // reused, never fetched twice
    expect(r.elements.length).toBe(1);
    const el = r.elements[0];
    expect(el.src.startsWith('blob:test/')).toBe(true);
    const blob = r.blobs.get(el.src)!;
    expect(blob.mime).toBe('audio/wav');
    const kept = wavPcm(blob.bytes);
    expect(kept.length / 16_000).toBeCloseTo(30, 1);
    const m = locate(unpack(r.rec.head)!, (await import('./clip-fingerprint.ts')).track(kept));
    expect(m!.pos).toBeLessThanOrEqual(3);
    expect(m!.peak).toBeGreaterThan(0.9);
    const note = s.journal.find((l) => l.type === 'system' && l.command.startsWith('clip-located '));
    expect(note?.command).toBe('clip-located offset_s=7.30');
    expect(s.seconds).toBeCloseTo(10, 0);                        // baseStart (10) + local 0
    expect(s.duration).toBeCloseTo(80, 0);                       // fingerprinted file seconds
    expect(el.currentTime).toBe(0);
    el.currentTime = 5;
    s = await r.deck.state();
    expect(s.seconds).toBeCloseTo(15, 1);
    el.currentTime = 30;
    el.emit('ended');
    await settle();
    s = await r.deck.state();
    expect(s.item).toBe('next');
    expect(s.why).toBe('playing');
    expect(ended(s, 'c1')).toMatchObject({ end: 'finished', rendered: true, seconds: 40 });
    expect(blob.revoked).toBe(true);
    expect(r.fetcher.calls).toBe(1);
  });
});

describe('C2/C3 fail closed, never raw audio', () => {
  test('unusable clipRecord fails with its reason and plays on; no raw audio element', async () => {
    const r = rig();
    await r.deck.play(speech('s'));
    await r.deck.enqueue(audio('bad', { url: 'https://example.test/bad.mp3', start: 10, end: 40, clipRecord: '{not json' }), 0);
    await r.deck.enqueue(audio('next'), 1);
    r.speech.finish();
    await settle();
    const s = await r.deck.state();
    expect(s.item).toBe('next');
    expect(ended(s, 'bad')).toMatchObject({ end: 'failed', rendered: false, reason: 'clip fingerprint unusable' });
    expect(r.elements.map((e) => e.src)).toEqual(['https://example.test/next.mp3']);
    expect(r.elements.some((e) => e.src === 'https://example.test/bad.mp3')).toBe(false);

    // an old row without a usable fingerprint (seekable false) is also unusable
    const badFp = JSON.parse(clipRecordJSON(r.rec));
    badFp.fingerprint.seekable_by_bitrate = false;
    const r3 = rig();
    await r3.deck.play(speech('s'));
    await r3.deck.enqueue(audio('bad', { url: 'https://example.test/bad.mp3', start: 10, end: 40, clipRecord: JSON.stringify(badFp) }), 0);
    r3.speech.finish();
    await settle();
    const s3 = await r3.deck.state();
    expect(ended(s3, 'bad')).toMatchObject({ end: 'failed', reason: 'clip fingerprint unusable' });
    expect(r3.elements.some((e) => e.src === 'https://example.test/bad.mp3')).toBe(false);
  });

  test('refused locate (not in window), 200 host, and CORS/transport fetch failure fail cleanly with locator words and never play raw audio', async () => {
    for (const [name, fetcherFactory, expected] of [
      ['not in window', (source: Int16Array) => new ServedFile(synth(80, 99)), 'not in the window'],
      ['200 ignored range', (source: Int16Array) => new ServedFile(source, 200), 'fetch failed'],
    ] as const) {
      const r = rig({ fetcher: fetcherFactory });
      await r.deck.play(speech('s'));
      await r.deck.enqueue(clipItem(r.rec), 0);
      await r.deck.enqueue(audio('next'), 1);
      r.speech.finish();
      await settle();
      const s = await r.deck.state();
      expect(s.item).toBe('next');
      const line = ended(s, 'c1');
      expect(line?.end).toBe('failed');
      expect(line?.reason).toContain('clip locate failed:');
      expect(line?.reason).toContain(expected);
      expect(r.elements.some((e) => e.src.includes('ep.mp3'))).toBe(false);
      expect(r.elements.map((e) => e.src)).toEqual(['https://example.test/next.mp3']);
    }
    // A browser CORS block is a TypeError from fetch: the locator refuses; nothing plays.
    const cors: ClipLocating = {
      locate: async () => ({ refused: 'fetch failed (transport(Failed to fetch))' }),
      discard: () => undefined, wipe: () => undefined,
    };
    const elements: FakeAudio[] = [];
    const sf = fakeSpeech();
    const deck = createWebDeck({ player: sf.player, createAudio: (url) => { const e = new FakeAudio(url); elements.push(e); return e; }, locator: cors, now: () => 0, voice: () => 'heart' });
    await deck.play(speech('s'));
    await deck.enqueue(clipItem(fpRecord(synth(80, 7), 10, 40)), 0);
    await deck.enqueue(audio('next'), 1);
    sf.finish();
    await settle();
    const s = await deck.state();
    expect(s.item).toBe('next');
    expect(ended(s, 'c1')?.reason).toContain('clip locate failed: fetch failed (transport(Failed to fetch))');
    expect(elements.some((e) => e.src.includes('ep.mp3'))).toBe(false);
  });
});

describe('C4 cancel/wipe while locating', () => {
  test('skip during locate aborts the fetch, ignores the late result, and plays the next item', async () => {
    const source = synth(80, 7), rec = fpRecord(source, 10, 40);
    const gated = new GatedFetch(source);
    const r = rig({ source, rec, fetcher: () => gated });
    await r.deck.play(speech('s'));
    r.speech.sound();
    await r.deck.enqueue(clipItem(rec), 0);
    await r.deck.enqueue(audio('next'), 1);
    while (!gated.entered) await new Promise((res) => setTimeout(res, 1));
    // still locating; skip moves on to next at once
    const skipped = await r.deck.act('skip'); // skip speech -> clip starts and awaits gated prefetch? prefetch already gated
    expect(gated.aborted).toBe(false);
    // skip again while clip locate is pending
    const skipped2 = await r.deck.act('skip');
    expect(skipped2.item).toBe('next');
    expect(gated.aborted).toBe(true);
    expect(ended(skipped2, 'c1')).toMatchObject({ end: 'skipped' });
    gated.releaseGate();
    await settle();
    const s = await r.deck.state();
    expect(s.item).toBe('next');
    expect(s.journal.some((l) => l.type === 'ended' && l.item === 'c1' && l.end === 'failed')).toBe(false);
    expect(r.blobs.size).toBe(0);
    expect(r.elements.map((e) => e.src)).toEqual(['https://example.test/next.mp3']);
  });

  test('wipe during locate clears everything and wipes the locator; the late result is never played', async () => {
    const source = synth(80, 7), rec = fpRecord(source, 10, 40);
    const gated = new GatedFetch(source);
    const base = rig({ source, rec, fetcher: () => gated });
    let wiped = 0;
    const loc: ClipLocating = { locate: (c, s) => base.locator.locate(c, s), discard: (c) => base.locator.discard(c), wipe: () => { wiped += 1; } };
    const sf = fakeSpeech();
    const elements: FakeAudio[] = [];
    const blobs: string[] = [];
    const deck = createWebDeck({ player: sf.player, createAudio: (url) => { const e = new FakeAudio(url); elements.push(e); return e; }, objectURL: () => ({ url: 'blob:test/late', revoke: () => undefined }), locator: loc, now: () => 0, voice: () => 'heart' });
    await deck.play(speech('s'));
    await deck.enqueue(clipItem(rec), 0);
    sf.finish();
    while (!gated.entered) await new Promise((res) => setTimeout(res, 1));
    const w = await deck.wipe();
    expect(w).toMatchObject({ why: 'empty', item: '', held: [], journal: [] });
    expect(wiped).toBe(1);
    expect(gated.aborted).toBe(true);
    gated.releaseGate();
    await settle();
    const s = await deck.state();
    expect(s.item).toBe('');
    expect(elements.length).toBe(0);
    expect(blobs.length).toBe(0);
  });
});

describe('C5 pause during locate and seeking in a located clip', () => {
  test('pause holds the located clip silent until resume; seek maps episode seconds into the cut file', async () => {
    const source = synth(80, 7), rec = fpRecord(source, 10, 40);
    const gated = new GatedFetch(source);
    const r = rig({ source, rec, fetcher: () => gated });
    await r.deck.play(clipItem(rec));
    while (!gated.entered) await new Promise((res) => setTimeout(res, 1));
    const paused = await r.deck.act('pause');
    expect(paused.why).toBe('paused_listener');
    gated.releaseGate();
    await settle();
    let s = await r.deck.state();
    expect(s.why).toBe('paused_listener');
    expect(r.elements.length).toBe(1);
    expect(r.elements[0].played).toBe(0);
    expect(s.journal.some((l) => l.type === 'sounding')).toBe(false);
    const resumed = await r.deck.act('resume');
    await settle();
    expect(resumed.why).toBe('playing');
    const el = r.elements[0];
    expect(el.played).toBe(1);
    s = await r.deck.state();
    expect(s.seconds).toBeCloseTo(10, 0);
    await r.deck.act('seekTo', 20);
    expect(el.currentTime).toBeCloseTo(10, 1);                  // 20 episode - baseStart 10
    s = await r.deck.state();
    expect(s.seconds).toBeCloseTo(20, 1);
    await r.deck.act('seekBy', 5);
    expect(el.currentTime).toBeCloseTo(15, 1);
    s = await r.deck.state();
    expect(s.seconds).toBeCloseTo(25, 1);
    await r.deck.act('seekTo', 2);
    expect(el.currentTime).toBe(0);
    await r.deck.act('seekTo', 35);
    expect(el.currentTime).toBeCloseTo(25, 1);
    s = await r.deck.state();
    expect(s.seconds).toBeCloseTo(35, 1);
  });
});

describe('C6 Keep listening continues the episode at the measured end', () => {
  test('clearEnd leaves the cut file playing, then hands off to resolvedURL at clipEndInEpisode with no end', async () => {
    const resolved = 'https://cdn.example/redirected.mp3';
    const r = rig({ resolvedURL: resolved });
    await r.deck.play(clipItem(r.rec));
    await settle();
    expect(r.elements.length).toBe(1);
    const clipEl = r.elements[0];
    const clipSrc = clipEl.src;
    expect(clipEl.played).toBe(1);
    await r.deck.act('clearEnd');
    const mid = await r.deck.state();
    expect(mid.item).toBe('c1');
    expect(mid.why).toBe('playing');
    expect(clipEl.paused).toBe(0);
    expect(r.blobs.get(clipSrc)?.revoked).toBe(false);
    // The cut file runs out: the episode begins at rec.start + offset + clip length = 10 + 7.3 + 30 = 47.3
    clipEl.currentTime = 30;
    clipEl.emit('ended');
    await settle();
    let s = await r.deck.state();
    expect(s.item).toBe('c1');
    expect(s.why).toBe('playing');
    expect(r.elements.length).toBe(2);
    const ep = r.elements[1];
    expect(ep.src).toBe(resolved);
    expect(ep.currentTime).toBeCloseTo(47.3, 1);
    expect(ep.played).toBe(1);
    expect(r.blobs.get(clipSrc)?.revoked).toBe(true);
    expect(ended(s, 'c1')).toBeUndefined();
    s = await r.deck.state();
    expect(s.seconds).toBeCloseTo(47.3, 1);
    await r.deck.act('seekStart');
    expect(ep.currentTime).toBeCloseTo(17.3, 1);
    await r.deck.act('seekTo', 40);
    ep.currentTime = 0; // the browser has not accepted the pre-metadata seek
    expect((await r.deck.state()).seconds).toBe(40);
    await r.deck.act('seekBy', 5);
    ep.currentTime = 0;
    let actual = 0, refuse = true;
    Object.defineProperty(ep, 'currentTime', { get: () => actual, set: (n: number) => {
      if (refuse) throw new Error('not seekable yet');
      actual = n;
    } });
    ep.emit('loadedmetadata');
    expect((await r.deck.state()).seconds).toBe(45);
    refuse = false;
    ep.emit('canplay');
    expect(ep.currentTime).toBe(45);
    await r.deck.act('seekTo', 0);
    expect(ep.currentTime).toBe(0);
    ep.currentTime = 80;
    ep.emit('ended');
    await settle();
    s = await r.deck.state();
    expect(s.item).toBe('');
    expect(ended(s, 'c1')).toMatchObject({ end: 'finished', rendered: true });
    expect(r.elements.length).toBe(2);
  });

  test('falls back to the record audio URL when the resolved URL fails; both failing still finishes the heard clip and advances', async () => {
    const resolved = 'https://cdn.example/redirected.mp3';
    const r = rig({ resolvedURL: resolved });
    const failResolved = r.elements;
    const sf = fakeSpeech();
    const attempted: string[] = [];
    const baseObjectURL = (bytes: Uint8Array, _mime: string) => {
      const url = `blob:test/f${Math.random().toString(16).slice(2)}`;
      return { url, revoke: () => undefined };
    };
    const deck = createWebDeck({
      player: sf.player, objectURL: baseObjectURL, locator: r.locator, now: () => 0, voice: () => 'heart',
      createAudio: (url) => {
        attempted.push(url);
        const el = new FakeAudio(url);
        if (url === resolved) el.play = () => { throw new Error('redirect rejected'); };
        failResolved.push(el);
        return el;
      },
    });
    await deck.play(clipItem(r.rec));
    await settle();
    const clipEl = failResolved[0];
    await deck.act('clearEnd');
    clipEl.currentTime = 30;
    clipEl.emit('ended');
    await settle();
    const s = await deck.state();
    expect(s.item).toBe('c1');
    expect(failResolved.length).toBe(3);
    expect(attempted[1]).toBe(resolved);
    expect(attempted[2]).toBe('https://example.test/ep.mp3');
    expect(failResolved[2].currentTime).toBeCloseTo(47.3, 1);
    expect(failResolved[2].played).toBe(1);

    // Both fail: the clip was heard, so it finishes rendered and advances.
    const r2 = rig();
    const sf2 = fakeSpeech();
    const els: FakeAudio[] = [];
    const createAudio2 = (url: string) => {
      const el = new FakeAudio(url);
      if (url.endsWith('/ep.mp3')) el.play = () => { throw new Error('episode unavailable'); };
      els.push(el);
      return el;
    };
    const deck3 = createWebDeck({ player: sf2.player, locator: r2.locator, now: () => 0, voice: () => 'heart', createAudio: createAudio2 });
    await deck3.enqueue(audio('next'));
    await deck3.play(clipItem(r2.rec));
    await settle();
    const clipEl2 = els[0];
    expect(clipEl2.src.startsWith('blob:')).toBe(true);
    await deck3.act('clearEnd');
    clipEl2.currentTime = 30;
    clipEl2.emit('ended');
    await settle();
    const s3 = await deck3.state();
    expect(s3.item).toBe('next');
    expect(ended(s3, 'c1')).toMatchObject({ end: 'finished', rendered: true });
  });
});

describe('C7 prefetch prune and active discard', () => {
  test('trimming a held clip aborts its prefetch; skipping an active clip revokes its URL and advances', async () => {
    const source = synth(80, 7), rec = fpRecord(source, 10, 40);
    const gated = new GatedFetch(source);
    const r = rig({ source, rec, fetcher: () => gated });
    r.speech.sound();
    await r.deck.play(speech('s'));
    await r.deck.enqueue(clipItem(rec), 0);
    while (!gated.entered) await new Promise((res) => setTimeout(res, 1));
    await r.deck.act('trim', 0);
    expect(gated.aborted).toBe(true);
    gated.releaseGate();
    await settle();
    let s = await r.deck.state();
    expect(s.item).toBe('s');
    expect(r.elements.length).toBe(0);

    // now a located clip skipped while playing
    const r2 = rig();
    await r2.deck.enqueue(audio('next'));
    await r2.deck.play(clipItem(r2.rec));
    await settle();
    const el = r2.elements[0];
    const clipSrc = el.src;
    expect(clipSrc.startsWith('blob:')).toBe(true);
    const skipped = await r2.deck.act('skip');
    expect(skipped.item).toBe('next');
    expect(ended(skipped, 'c1')).toMatchObject({ end: 'skipped' });
    expect(r2.blobs.get(clipSrc)?.revoked).toBe(true);
    expect(r2.elements.map((e) => e.src)).toEqual(['', 'https://example.test/next.mp3']);
  });
});

describe('C8 same path for any listener', () => {
  test('relocation depends only on clipRecord, not account state; bytes equal for two decks', async () => {
    const source = synth(80, 7), rec = fpRecord(source, 10, 40);
    const a = rig({ source, rec });
    const b = rig({ source, rec });
    await a.deck.play(clipItem(rec));
    await b.deck.play(clipItem(rec));
    await settle();
    const ba = a.blobs.get(a.elements[0].src)!, bb = b.blobs.get(b.elements[0].src)!;
    expect([...ba.bytes]).toEqual([...bb.bytes]);
    expect(a.lines.at(-1)?.includes('ok=true')).toBe(true);
    expect(b.lines.at(-1)?.includes('ok=true')).toBe(true);
  });
});

test('Keep listening while locating survives through the measured end', async () => {
  const source = synth(80, 7), rec = fpRecord(source, 10, 40);
  const gated = new GatedFetch(source);
  const r = rig({ source, rec, fetcher: () => gated });
  await r.deck.play(clipItem(rec));
  await r.deck.act('clearEnd');
  gated.releaseGate();
  await settle();
  r.elements[0].currentTime = 30;
  r.elements[0].emit('ended');
  await settle();
  expect(r.elements).toHaveLength(2);
  expect(r.elements[1].currentTime).toBeCloseTo(40, 1);
});

test('only the nearest held clip starts a window fetch', async () => {
  const r = rig();
  await r.deck.play(speech('s'));
  await r.deck.enqueue(clipItem(r.rec));
  await r.deck.enqueue({...clipItem(r.rec), id: 'second', clipRecord: clipRecordJSON(r.rec, 'clip-0000000000c2')});
  expect(r.fetcher.calls).toBe(1);
  await settle();
});

test('ending a clip preserves the next queue entry using the same clip ID', async () => {
  const r = rig();
  const first = clipItem(r.rec);
  await r.deck.play(first);
  await settle();
  await r.deck.enqueue({ ...first, id: 'again' }, 0);
  await settle();
  expect(r.fetcher.calls).toBe(2);
  await r.deck.act('skip');
  await settle();
  expect((await r.deck.state()).item).toBe('again');
  expect(r.fetcher.calls).toBe(2);
});

test('fallback to the original episode URL retains Pause and a zero seek', async () => {
  const r = rig({ resolvedURL: 'https://cdn.example/redirected.mp3' });
  await r.deck.play(clipItem(r.rec));
  await settle();
  await r.deck.act('clearEnd');
  r.elements[0].emit('ended');
  await settle();
  await r.deck.act('pause');
  await r.deck.act('seekTo', 0);
  r.elements[1].emit('error');
  await settle();
  const fallback = r.elements[2];
  fallback.emit('loadedmetadata');
  expect(fallback.currentTime).toBe(0);
  expect(fallback.played).toBe(0);
  expect((await r.deck.state()).why).toBe('paused_listener');
});
