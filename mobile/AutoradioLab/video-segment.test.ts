// YouTube videos as first-class Autoradio segments and queue items (Shows Slice 2, part B). Shared Exact code only: a `video` run sheet entry, the director's plan for it, the runtime's
// playback rules (foreground / locked), the bridge's play-and-queue, the Autoradio page's facts and stage, and Picture in Picture yielding to YouTube's own.
// Failure list, written before the code:
//  V1 `video` is a run sheet kind and needs no text (`textRequired('video') === false`); a video entry with no text is a valid entry that survives a decode of its own wire JSON.
//  V2 `videoEntry({ videoId, title, channel, startSec, estSeconds })`: kind video, placed by the listener, ahead, source ref `youtube:<id>`, label the channel, url the watch link at the same second, start the second; a bad id is no entry.
//  V3 `videoOf(entry)` reads the id, second, channel and the two official addresses back from the entry (never from a stranger's ref); every other entry is none. `kindWord` says "video" and an untitled one is named after its channel, then "Video".
//  V4 the director plans a video as { kind: 'video', videoId, startSec, title, channel, embedUrl, watchUrl } with the podcast twin as `audioFallback` when one is given; a broken ref is "cannot", never a started player.
//  V5 FOREGROUND: a video that goes on air stops the deck (one audible source), stays on air, is NEVER handed to the deck, and a later pump (with or without a podcast twin) never switches it to audio.
//  V6 LOCKED with a podcast twin: the twin's audio is handed to the deck under the video's entry id, and its end is the video's end. LOCKED with no twin: a video is passed over, never aired and never lost.
//  V7 the held list (iOS pre-holding): locked, a twin is held as audio in its place and a YouTube-only video is left out so the deck plays on over it; in front, the list stops at the video (the video is next, not the entry after it).
//  V8 the deck played on by itself over a left-out video while shared code was frozen: the next pump airs that entry (the first airable one), and the video is still ahead, still `ahead`, in front of what is left.
//  V9 skip on a video airs the next entry; remove, replay and queue are the sheet's own ops (a video is an ordinary entry); a video on air alone does not make the runtime ask for work again and again.
//  V10 the bridge: `radioPlayVideo(now)` places the video on air, stops what sounds and stops Picture in Picture; `queued` and `next` place it ahead and play nothing; a bad id answers an error and places nothing;
//      locked with no twin, "now" is "next" and says YouTube plays when the app is open.
//  V11 the Autoradio page: a video on air says so (badge `YOUTUBE · channel`, kind "YouTube") and carries `videoEmbedUrl`, `videoWatchUrl`, `videoChannel`; every other entry carries "" for all three; Up next calls it "YouTube".
//  V12 the on-air stage mounts the unobstructed official embed (one `hatch="youtube"` iframe, 240 tall, no overlay) only while the radio page is in front, with Next and "Open in Safari / YouTube"; Picture in Picture yields.
//  V13 sign-out forgets the twins held for entries; nothing native is added.
import { afterAll, beforeAll, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { RadioRuntime, type NativeFacts, type Resolvers } from './radio-runtime.ts';
import { DECK_HELD_MAX, type DeckEvent, type DeckItem, type DeckOp, type DeckPort, type DeckState, type DeckWhy } from './deck.ts';
import type { Storage } from './runsheet-store.ts';
import { KINDS, decodeSheet, emptySheet, textRequired, validEntry, type Entry } from './runsheet-model.ts';
import { displayTitle, forgetLongURLs, kindWord, setVideoPublished, setVideoTwin, videoEntry, videoOf, videoPublishedOf, videoTwinOf } from './runsheet-entries.ts';
import { findAudioTwin } from './shows-normalize.ts';
import { plan } from './radio-director.ts';
import { make, kindLabel, stageBadge } from './radio-model.ts';
import { isPrivateSegment } from './pip-plan.ts';
import { embedUrl, watchUrl } from './shows-youtube-model.ts';
import { adoptNative, resetSeam } from './api.ts';
import { forgetOnboarding } from './onboarding.ts';
import { getRadio, radioPlayVideo, setRadioTimeoutsForTest, wipeRadio } from './radio-bridge.ts';
import { clock } from './clock.ts';

beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });

const src = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const VID = 'dQw4w9WgXcQ', VID2 = 'abcdefghijk';
const TWIN = { url: 'https://cdn.example.com/show-ep.mp3', title: 'Why the budget fight is not over', show: 'The Daily Show', episodeId: 'pod:feed/ep1' };

const story = (id: string, o: Partial<Entry> = {}): Entry => ({ id, kind: 'story', placed_by: 'listener', state: 'ahead', title: `T ${id}`, text: `Words of ${id}.`, est_seconds: 10, revision: 0, ...o });
const video = (id = VID, o: { title?: string; channel?: string; startSec?: number } = {}): Entry =>
  videoEntry({ videoId: id, title: o.title ?? 'A video', channel: o.channel ?? 'A Channel', startSec: o.startSec ?? 0, estSeconds: 300 }) as Entry;

// ---- V1 .. V4 the entry, its helpers and the plan

describe('V1 the kind', () => {
  test('video is a kind and needs no text', () => {
    expect(KINDS).toContain('video'); expect(textRequired('video')).toBe(false);
    for (const k of ['opening', 'transition', 'story', 'answer', 'result'] as const) expect(textRequired(k)).toBe(true);
  });
  test('a video entry is valid with no text and survives its own wire JSON', () => {
    const e = video();
    expect(e.text).toBeUndefined(); expect(validEntry(e)).toBe(true);
    const sheet = { ...emptySheet(), entries: [e] };
    const back = decodeSheet(JSON.parse(JSON.stringify(sheet)));
    expect(back.entries[0]).toMatchObject({ kind: 'video', source: { ref: `youtube:${VID}` } });
  });
});

describe('V2 V3 the helpers', () => {
  test('videoEntry', () => {
    const e = videoEntry({ videoId: VID, title: 'A video', channel: 'A Channel', startSec: 90, estSeconds: 300 }) as Entry;
    expect(e).toMatchObject({ kind: 'video', placed_by: 'listener', state: 'ahead', title: 'A video', est_seconds: 300 });
    expect(e.id.startsWith('l-')).toBe(true);
    expect(e.source).toEqual({ ref: `youtube:${VID}`, label: 'A Channel', url: watchUrl(VID, 90), start: 90 });
  });
  test('a bad id is no entry', () => {
    for (const id of ['', 'short', 'has space!!', '../../etc/pw', 'x'.repeat(12)]) expect(videoEntry({ videoId: id, title: 't', channel: 'c', startSec: 0, estSeconds: 1 })).toBeUndefined();
  });
  test('videoOf reads the entry back; no other entry is a video', () => {
    expect(videoOf(video(VID, { startSec: 7, channel: 'Chan' }))).toEqual({ videoId: VID, startSec: 7, channel: 'Chan', embedUrl: embedUrl(VID, 7), watchUrl: watchUrl(VID, 7) });
    expect(videoOf(story('a'))).toBeUndefined();
    expect(videoOf({ ...video(), source: { ref: 'youtube:not an id', label: 'x' } })).toBeUndefined();
    expect(videoOf({ ...video(), source: { ref: 'url:https://x.test/', label: 'x' } })).toBeUndefined();
    expect(videoOf({ ...video(), source: undefined })).toBeUndefined();
  });
  test('the words for it', () => {
    expect(kindWord(video())).toBe('video');
    expect(displayTitle(video(VID, { title: '' }))).toBe('A Channel');
    expect(displayTitle({ ...video(VID, { title: '' }), source: { ref: `youtube:${VID}`, label: '' } })).toBe('Video');
    expect(kindLabel(video())).toBe('YouTube');
    expect(stageBadge(video())).toBe('YOUTUBE · A Channel');
    expect(stageBadge(video(VID, { channel: '' }))).toBe('YOUTUBE');
  });
  test('a twin is held by entry id, in memory, and a sign-out forgets it', () => {
    const e = video(); setVideoTwin(e.id, TWIN);
    expect(videoTwinOf(e.id)).toEqual(TWIN);
    forgetLongURLs();
    expect(videoTwinOf(e.id)).toBeUndefined();
  });
});

describe('V4 the director plans it', () => {
  test('a video is a player and nothing else', () => {
    const e = video(VID, { startSec: 12, title: 'T', channel: 'C' });
    expect(plan(e)).toEqual({ kind: 'video', videoId: VID, startSec: 12, title: 'T', channel: 'C', embedUrl: embedUrl(VID, 12), watchUrl: watchUrl(VID, 12) });
    expect(plan(e, undefined, undefined, TWIN)).toMatchObject({ kind: 'video', audioFallback: TWIN });
  });
  test('a broken ref is cannot, not a player', () => {
    expect(plan({ ...video(), source: { ref: 'youtube:nope', label: 'x' } }).kind).toBe('cannot');
    expect(plan({ ...video(), source: undefined }).kind).toBe('cannot');
  });
});

// ---- V5 .. V9 the runtime, over a fake deck

class FakeDeck implements DeckPort {
  why: DeckWhy = 'empty'; item = ''; held: DeckItem[] = []; seq = 0; acked = 0; journal: DeckEvent[] = [];
  played: DeckItem[] = []; ops: { op: DeckOp; value?: number }[] = []; current?: DeckItem;
  private line(type: DeckEvent['type'], item: string, o: Partial<DeckEvent> = {}): void {
    this.seq += 1;
    this.journal.push({ seq: this.seq, type, item, at: '2023-11-14T22:00:00Z', block: 0, seconds: 0, final: 0, rendered: false, end: '', command: '', reason: '', ...o });
  }
  async state(): Promise<DeckState> { return { why: this.why, item: this.item, block: 0, seconds: 0, duration: 0, held: this.held.map((h) => h.id), seq: this.seq, acked: this.acked, journal: this.journal.filter((l) => l.seq > this.acked) }; }
  async play(item: DeckItem): Promise<DeckState> {
    if (this.current) this.line('ended', this.current.id, { end: 'replaced' });
    this.current = item; this.item = item.id; this.why = 'playing'; this.played.push(item); this.line('started', item.id);
    return this.state();
  }
  async enqueue(item: DeckItem, at?: number): Promise<DeckState> {
    this.held = this.held.filter((h) => h.id !== item.id);
    if (at !== undefined && at >= 0 && at < this.held.length) this.held.splice(at);
    if (this.held.length < DECK_HELD_MAX) this.held.push(item);
    return this.state();
  }
  async act(op: DeckOp, value?: number): Promise<DeckState> {
    this.ops.push({ op, value });
    if (op === 'stop') { if (this.current) this.line('ended', this.current.id, { end: 'stopped' }); this.current = undefined; this.item = ''; this.held = []; this.why = 'stopped'; }
    if (op === 'trim') this.held.splice(value ?? 0);
    if (op === 'pause') this.why = 'paused_listener';
    if (op === 'resume') this.why = 'playing';
    return this.state();
  }
  async ack(seq: number): Promise<DeckState> { this.acked = Math.max(this.acked, seq); return this.state(); }
  async wipe(): Promise<DeckState> { this.current = undefined; this.item = ''; this.held = []; this.why = 'empty'; this.journal = []; this.seq = 0; this.acked = 0; return this.state(); }
  end(end: DeckEvent['end'] = 'finished'): void {
    const c = this.current; if (!c) return;
    this.line('ended', c.id, { end, rendered: end === 'finished' });
    this.current = undefined; this.item = ''; this.why = 'empty';
    const next = this.held.shift();
    if (next) { this.current = next; this.item = next.id; this.why = 'playing'; this.line('started', next.id); }
  }
}

let deck: FakeDeck, rt: RadioRuntime, files: Map<string, string>, facts: NativeFacts, resolvers: Partial<Resolvers>;
const NOW = new Date('2023-11-14T22:00:00Z');
const storage = (): Storage => ({ read: async () => files.get('sheet'), write: async (t) => { files.set('sheet', t); }, remove: async () => { files.delete('sheet'); } });
const idle = async () => { for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0)); };
const playedIds = () => deck.played.map((p) => p.id);
const heldIds = () => deck.held.map((h) => h.id);
const twins: Record<string, typeof TWIN> = {};

beforeEach(() => {
  deck = new FakeDeck(); files = new Map(); for (const k of Object.keys(twins)) delete twins[k];
  facts = { turnOpen: false, remainder: '', audio: undefined, position: { block: 0, seconds: 0 }, remote: undefined, wants: false, foreground: true };
  resolvers = { twin: (v) => twins[v.videoId] };
  forgetLongURLs();
  rt = new RadioRuntime({ deck, storage: storage(), now: () => NOW, resolvers, native: { facts: async () => facts } });
});

describe('V5 in front: the video stays a video', () => {
  test('a video placed now stops what sounds, stays on air and is never handed to the deck', async () => {
    rt.play(story('a')); await idle();
    expect(playedIds()).toEqual(['a']);
    const v = video(); rt.play(v); await idle();
    expect(rt.store.onAir()?.id).toBe(v.id); expect(rt.store.onAir()?.kind).toBe('video');
    expect(deck.ops.some((o) => o.op === 'stop')).toBe(true);
    expect(playedIds()).toEqual(['a']); expect(deck.why).toBe('stopped');
    await rt.pump(); await idle(); await rt.pump(); await idle();
    expect(playedIds()).toEqual(['a']); expect(rt.store.onAir()?.id).toBe(v.id);
  });
  test('with a podcast twin it is still the video: in front it never switches to audio', async () => {
    twins[VID] = TWIN;
    const v = video(); rt.play(v); await idle(); await rt.pump(); await idle();
    expect(rt.store.onAir()?.id).toBe(v.id); expect(playedIds()).toEqual([]);
  });
  test('the video airs in its turn: after the entry before it ends, nothing after the video plays first', async () => {
    const v = video(), b = story('b');
    rt.play(story('a')); rt.queue(v); rt.queue(b); await idle(); await rt.pump(); await idle();
    expect(heldIds()).toEqual([]);                                   // in front the held list stops at the video
    deck.end('finished'); await rt.pump(); await idle();
    expect(rt.store.onAir()?.id).toBe(v.id); expect(playedIds()).toEqual(['a']);
  });
  test('skip on a video airs the next entry; the video is skipped, not failed', async () => {
    const v = video(), b = story('b');
    rt.play(v); rt.queue(b); await idle();
    rt.skip(); await idle();
    expect(rt.store.entry(v.id)?.state).toBe('skipped'); expect(rt.store.entry(v.id)?.ended?.outcome).toBe('skipped');
    expect(rt.store.onAir()?.id).toBe('b'); expect(playedIds()).toEqual(['b']);
  });
  test('a video on air does not keep the runtime asking for work', async () => {
    rt.play(video()); await idle(); await rt.pump(); await idle();
    expect(rt.needsWork()).toBe(false);
  });
});

describe('V6 locked: the twin plays, a YouTube-only video is passed over', () => {
  test('a twin is the deck\'s audio under the video\'s own id, and its end is the video\'s end', async () => {
    facts.foreground = false; twins[VID] = TWIN;
    const v = video(VID, { title: 'T' }); rt.play(v); await idle();
    expect(playedIds()).toEqual([v.id]);
    expect(deck.played[0]).toMatchObject({ kind: 'audio', url: TWIN.url, show: 'The Daily Show', title: TWIN.title });
    expect(rt.store.onAir()?.kind).toBe('video');
    deck.end('finished'); await rt.pump(); await idle();
    expect(rt.store.entry(v.id)?.state).toBe('heard');
  });
  test('a twin held by the bridge at queue time is used before any lookup', async () => {
    facts.foreground = false;
    const v = video(); setVideoTwin(v.id, TWIN); rt.play(v); await idle();
    expect(deck.played[0]).toMatchObject({ kind: 'audio', url: TWIN.url });
  });
  test('YouTube-only: the entry before it ends and the next AUDIBLE entry airs; the video stays ahead', async () => {
    facts.foreground = false;
    const v = video(), b = story('b');
    rt.play(story('a')); rt.queue(v); rt.queue(b); await idle(); await rt.pump(); await idle();
    expect(rt.store.ahead().map((e) => e.id)).toEqual([v.id, 'b']);
    // the director's own advance (JS awake while the audio sounds): the video is passed over
    rt.director.finish('a', true); await idle();
    expect(rt.store.onAir()?.id).toBe('b');
    expect(rt.store.entry(v.id)?.state).toBe('ahead'); expect(rt.store.ahead().map((e) => e.id)).toEqual([v.id]);
  });
  test('YouTube-only with nothing audible behind it: it waits on the sheet, ahead, and the radio does not fail it', async () => {
    facts.foreground = false;
    const v = video();
    rt.play(story('a')); rt.queue(v); await idle();
    rt.director.finish('a', true); await idle();
    expect(rt.store.entry(v.id)?.state).toBe('ahead'); expect(rt.store.onAir()).toBeUndefined();
  });
  test('unlocked again, the waiting video airs', async () => {
    facts.foreground = false;
    const v = video();
    rt.play(story('a')); rt.queue(v); await idle();
    rt.director.finish('a', true); await idle();
    facts.foreground = true; rt.director.advanceIfIdle(); await idle();
    expect(rt.store.onAir()?.id).toBe(v.id);
  });
});

describe('V7 V8 the held list', () => {
  test('locked: a YouTube-only video is left out; the list goes on over it', async () => {
    facts.foreground = false;
    rt.play(story('a')); rt.queue(story('x')); rt.queue(video()); rt.queue(story('y')); await idle(); await rt.pump(); await idle();
    expect(heldIds()).toEqual(['x', 'y']);
  });
  test('locked: a twin is held as audio, in its place', async () => {
    facts.foreground = false; twins[VID] = TWIN;
    const v = video();
    rt.play(story('a')); rt.queue(story('x')); rt.queue(v); rt.queue(story('y')); await idle(); await rt.pump(); await idle();
    expect(heldIds()).toEqual(['x', v.id, 'y']);
    expect(deck.held[1]).toMatchObject({ kind: 'audio', url: TWIN.url, show: 'The Daily Show' });
  });
  test('in front: the list stops at the video, with or without a twin', async () => {
    twins[VID] = TWIN;
    rt.play(story('a')); rt.queue(story('x')); rt.queue(video()); rt.queue(story('y')); await idle(); await rt.pump(); await idle();
    expect(heldIds()).toEqual(['x']);
  });
  test('the list follows the lock: held the moment the facts say locked', async () => {
    rt.play(story('a')); rt.queue(video()); rt.queue(story('y')); await idle(); await rt.pump(); await idle();
    expect(heldIds()).toEqual([]);
    facts.foreground = false;
    expect(rt.needsWork()).toBe(true);                                                   // the held list is no longer the sheet's next entries: the pump has work
    await rt.pump(); await idle();
    expect(heldIds()).toEqual(['y']);
    await rt.pump(); await idle(); expect(rt.needsWork()).toBe(false);                    // the deck's next state shows the list it holds
  });
  test('the deck played on over the video while shared code was frozen: the sheet follows, the video stays ahead', async () => {
    facts.foreground = false;
    const v = video();
    rt.play(story('a')); rt.queue(v); rt.queue(story('y')); await idle(); await rt.pump(); await idle();
    deck.end('finished');                                                               // a ends and the deck itself starts y: shared code was not running
    await rt.pump(); await idle();
    expect(rt.store.entry('a')?.state).toBe('heard');
    expect(rt.store.onAir()?.id).toBe('y');
    expect(rt.store.entry(v.id)?.state).toBe('ahead');
    expect(playedIds()).toEqual(['a']);                                                 // no second play to the deck
  });
});

// ---- V10 the bridge

const dk = { why: 'empty', item: '', seq: 0 };
const calls: string[] = [];
let nativeForeground = true;
const nativeHost = {
  available: true,
  later: async (r: { op: string; name?: string; args?: Record<string, unknown> }) => {
    calls.push(`${r.op}:${r.name ?? ''}:${String(r.args?.op ?? '')}`);
    if (r.op === 'radioFacts') return { foreground: nativeForeground, at: 1_700_000_000_000, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], sentences: [], sentenceIndex: 0, progress: 0 };
    if (r.op === 'deck') {
      const a = r.args ?? {};
      if (r.name === 'deckPlay') { dk.item = String(a.id); dk.why = 'playing'; dk.seq += 1; }
      if (r.name === 'deckAct') { if (a.op === 'pause') dk.why = 'paused_listener'; if (a.op === 'resume') dk.why = 'playing'; if (a.op === 'stop') { dk.why = 'stopped'; dk.item = ''; } }
      return { why: dk.why, item: dk.item, block: 0, seconds: 1, duration: 240, held: [], seq: dk.seq, acked: 0, journal: [] };
    }
    return {};
  },
};
describe('V10 the bridge', () => {
  beforeEach(async () => { forgetOnboarding(); resetSeam(); await wipeRadio(undefined); adoptNative(nativeHost as never, 'test'); Object.assign(dk, { why: 'empty', item: '', seq: 0 }); calls.length = 0; nativeForeground = true; clock.ms = 1_700_000_000_000; });
  test('now: on air as a video, the deck stopped, Picture in Picture stopped', async () => {
    const r = await getRadio(undefined, nativeHost as never, false);
    r.rt.play(story('a')); await r.rt.pump({ freshFacts: true });
    expect(dk.why).toBe('playing');
    const a = await radioPlayVideo(undefined, nativeHost as never, 'now', VID, 'A video', 'A Channel', 30);
    expect(a.status).toBe('ok');
    const air = r.rt.store.onAir();
    expect(air?.kind).toBe('video'); expect(air?.source).toEqual({ ref: `youtube:${VID}`, label: 'A Channel', url: watchUrl(VID, 30), start: 30 });
    expect(dk.why).toBe('stopped');
    expect(calls.some((c) => c.includes('deckPlay') && c.includes(VID))).toBe(false);
  });
  test('queued and next: ahead, nothing plays, the note is a plain sentence', async () => {
    const r = await getRadio(undefined, nativeHost as never, false);
    r.rt.play(story('a')); await r.rt.pump({ freshFacts: true });
    const q = await radioPlayVideo(undefined, nativeHost as never, 'queued', VID, 'One', 'C', 0);
    const n = await radioPlayVideo(undefined, nativeHost as never, 'next', VID2, 'Two', 'C', 0);
    expect(q.status).toBe('queued'); expect(q.message).toMatch(/queue/i); expect(n.status).toBe('queued');
    expect(r.rt.store.ahead().map((e) => videoOf(e)?.videoId)).toEqual([VID2, VID]);
    expect(r.rt.store.onAir()?.id).toBe('a'); expect(dk.why).toBe('playing');
  });
  test('a bad id answers an error and places nothing', async () => {
    const r = await getRadio(undefined, nativeHost as never, false);
    for (const id of ['', 'nope', '../x']) expect((await radioPlayVideo(undefined, nativeHost as never, 'now', id, 't', 'c', 0)).status).toBe('error');
    expect(r.rt.store.sheet.entries.length).toBe(0);
  });
  test('locked with no podcast twin, now is next: YouTube plays when the app is open', async () => {
    nativeForeground = false;
    const r = await getRadio(undefined, nativeHost as never, false);
    r.rt.play(story('a')); await r.rt.pump({ freshFacts: true });
    const a = await radioPlayVideo(undefined, nativeHost as never, 'now', VID, 'A video', 'C', 0);
    expect(a.status).toBe('queued'); expect(a.message).toMatch(/open/i);
    expect(r.rt.store.onAir()?.id).toBe('a'); expect(r.rt.store.ahead().map((e) => videoOf(e)?.videoId)).toEqual([VID]);
  });
  test('the sign-out wipe forgets the twins and publish timestamps', async () => {
    const e = video(); setVideoTwin(e.id, TWIN); setVideoPublished(e.id, VID, '2026-12-20T01:00:00Z');
    await wipeRadio(undefined);
    expect(videoTwinOf(e.id)).toBeUndefined();
    expect(videoPublishedOf(e.id, VID)).toBeUndefined();
  });
  test('publishedAt is forwarded into lock-screen twin resolution and enforces the 72-hour window', async () => {
    const r = await getRadio(undefined, nativeHost as never, false);
    const a = await radioPlayVideo(undefined, nativeHost as never, 'queued', VID, 'Weekly Roundup', 'Acquired', 0, '2026-12-20T01:00:00Z');
    expect(a.status).toBe('queued');
    const queued = r.rt.store.ahead()[0];
    expect(queued).toBeDefined();
    expect(videoPublishedOf(queued!.id, VID)).toBe('2026-12-20T01:00:00Z');
    const staleEp = { show: 'Acquired', title: 'Weekly Roundup', url: 'https://cdn.example.com/old.mp3', publishedAt: '2026-12-01T01:00:00Z', episodeId: 'pod:f/old' };
    const freshEp = { show: 'Acquired', title: 'Weekly Roundup', url: 'https://cdn.example.com/new.mp3', publishedAt: '2026-12-19T12:00:00Z', episodeId: 'pod:f/new' };
    expect(findAudioTwin({ title: queued!.title, channel: queued!.source?.label ?? '', publishedAt: videoPublishedOf(queued!.id, VID) }, [staleEp])).toBeNull();
    expect(findAudioTwin({ title: queued!.title, channel: queued!.source?.label ?? '', publishedAt: videoPublishedOf(queued!.id, VID) }, [staleEp, freshEp])?.episodeId).toBe('pod:f/new');
  });
});

// ---- V11 the page, V12 the stage, V13 the boundary

describe('V11 the Autoradio page', () => {
  const sheetOf = (entries: Entry[]) => ({ ...emptySheet(), version: 1, on_air: entries.find((e) => e.state === 'on_air')?.id, entries });
  test('a video on air', () => {
    const v = { ...video(VID, { title: 'A video', channel: 'A Channel', startSec: 30 }), state: 'on_air' as const };
    const p = make({ sheet: sheetOf([v, story('b')]), now: 0 });
    expect(p.onAir).toBe(true); expect(p.kindLabel).toBe('YouTube'); expect(p.stageBadge).toBe('YOUTUBE · A Channel'); expect(p.title).toBe('A video');
    expect(p.videoEmbedUrl).toBe(embedUrl(VID, 30)); expect(p.videoWatchUrl).toBe(watchUrl(VID, 30)); expect(p.videoChannel).toBe('A Channel');
    expect(p.ahead[0].kind).toBe('Story');
  });
  test('every other entry carries no video address', () => {
    const p = make({ sheet: sheetOf([{ ...story('a'), state: 'on_air' as const }]), now: 0 });
    expect([p.videoEmbedUrl, p.videoWatchUrl, p.videoChannel]).toEqual(['', '', '']);
    expect(make({ sheet: sheetOf([]), now: 0 }).videoEmbedUrl).toBe('');
  });
  test('Up next names a queued video YouTube', () => {
    const p = make({ sheet: sheetOf([{ ...story('a'), state: 'on_air' as const }, video()]), now: 0 });
    expect(p.ahead[0]).toMatchObject({ kind: 'YouTube', title: 'A video' });
  });
  test('a video is no private segment, so Picture in Picture does not call it private; its ref is public', () => {
    expect(isPrivateSegment('video', { sourceRef: `youtube:${VID}` })).toBe(false);
    expect(isPrivateSegment('video', { sourceRef: 'mail:x' })).toBe(true);
    expect(src('pip-plan.ts')).toMatch(/PUBLIC_REF_PREFIXES = \[[^\]]*'youtube:'/);
  });
});

describe('V12 V13 the stage and the boundary', () => {
  const radio = src('radio.contract');
  test('the stage mounts the one official embed, only in front, with Next and the Safari link', () => {
    expect(radio).toMatch(/if rp\.onAir and rp\.videoEmbedUrl != "" and pg\.top == "radio:"/);
    expect(radio).toContain('iframe src=rp.videoEmbedUrl title="YouTube video player" width="100%" height=240 testId="radio-youtube-player" hatch="youtube"');
    expect(radio.split('\n').filter((l) => !l.trim().startsWith('//') && /\bhatch="/.test(l)).length).toBe(1);
    expect(radio).toContain('testId="radio-youtube-open"'); expect(radio).toContain('Open in Safari / YouTube'); expect(radio).toContain('press=ytOpenRadioVideo');
    expect(radio).toContain('testId="radio-next"');
    const i = radio.indexOf('iframe src=rp.videoEmbedUrl'); const line = radio.slice(radio.lastIndexOf('\n', i), radio.indexOf('\n', i));
    expect(line).not.toMatch(/z-index|position="absolute"|opacity|pointer-events/);
  });
  test('the page contract carries the three fields; the radio page injects pg', () => {
    const t = src('radio-types.contract');
    for (const f of ['videoEmbedUrl', 'videoWatchUrl', 'videoChannel']) expect(t).toMatch(new RegExp(`shape RadioPageInfo[\\s\\S]*\\n  ${f}: string`));
    expect(radio).toMatch(/component RadioPage\n\s+inject\n[\s\S]*\n\s+pg: PageList/);
  });
  test('Picture in Picture yields to YouTube\'s own while a video is on air', () => {
    const m = src('members-radio.contract');
    expect(m).toMatch(/task pipYieldVideo when rp\.videoEmbedUrl != "" and pipLive key=rp\.title\n\s+after\(1, radioPipStop\)/);
    expect(m).toContain('action ytOpenRadioVideo\n    openURL(rp.videoWatchUrl)');
  });
  test('no native file and no deck path for YouTube media', () => {
    const own = ['runsheet-entries.ts', 'radio-director.ts', 'radio-runtime.ts', 'radio-bridge.ts', 'shows-normalize.ts'].map(src).join('\n').replace(/\/\/[^\n]*/g, '');
    expect(own).not.toMatch(/googlevideo|videoplayback|get_video_info|youtubei|ytInitialPlayerResponse|youtube-dl|yt-dlp|adblock|skipAd|hideAd|youtube\.com|youtu\.be/i);
    expect(src('app.json')).toContain('"youtube"');
    expect(JSON.parse(src('app.json')).hatches).toEqual({ youtube: ['ios'] });
  });
});
