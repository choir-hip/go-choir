// The radio takes the listener up where they were after a relaunch, and starts from what the phone holds (docs/problems/radio-restore-empty-after-let-go-2026-11-25.md,
// "Follow-up: restore the listening place"). The failure list, written first; each line has a test below.
//  P1  an entry on air at the kill is not closed `failed`: it stays on air, nothing is posted for it, and it is handed to the deck again.
//  P2  audio is taken up at the seconds the place says; speech at the paragraph the voice was in (the same words), and the place then counts paragraphs of the whole text.
//  P3  a place that names another entry, or a text rewritten since, starts the entry from its beginning (never at a paragraph of other words).
//  P4  journal lines the deck wrote while shared code was gone are settled first: a finished entry is heard and not played again; the entry the deck went on to is the one taken up.
//  P5  the listener's pause is kept: an entry paused when the app died (the place, or a lock-screen pause the deck journalled after the place) waits on air for Play, nothing plays,
//      the hold is not called for it again and again; Play takes it up at its place and the radio goes on after it.
//  P6  a resumed entry that cannot start goes to the next saved entry (failed by the phone, never heard).
//  P8  opening on an entry under way says where we are first: a welcome-back line (a deck item of its own, never on the sheet or posted) plays and the entry is held right behind it; a pause of
//      five minutes or more is let go of (the line, then the entry), a younger pause or one with no time stays (listen-place.test.ts, radio-runtime.test.ts W1 to W8).
//  P7  the place is written when a new entry is on air or the listener pauses, and otherwise at most every PLACE_EVERY_MS while it moves; a sign-out removes it.
// Through the bridge (the app's mutations, with the network hanging):
//  B1  a relaunch with an entry on air: the first hold hands it to the deck with no request made and no opening placed in front of it.
//  B2  a relaunch with a saved queue and nothing on air: the hold plays the queue's first entry, with no opening and no request (a front fetch that never answers holds nothing).
//  B3  with no saved programme, the opening plays at once from the front list the phone kept, with no request; with nothing kept at all, after FRONT_WAIT_MS at most (it says it has no front page yet).
//  B4  a paper story whose words the phone holds (the content store) is spoken from them: no /resolve request.
//  B5  a place saved paused: the hold plays nothing; Play (the queue's toggle) plays it.
//  B6  sign-out removes the place file with the sheet; the next radio takes nothing up.
//  B7  a fresh front list is asked in `radioWrite` after the radio started from the held one, never in the hold.
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, test } from 'bun:test';
import { Database } from 'bun:sqlite';
import { RadioRuntime, type Resolvers } from './radio-runtime.ts';
import { DECK_HELD_MAX, NO_PLACE as NO_DECK_PLACE, type DeckEvent, type DeckItem, type DeckOp, type DeckPlace, type DeckPort, type DeckState, type DeckWhy } from './deck.ts';
import { RunSheetStore, type Storage } from './runsheet-store.ts';
import type { Entry, Op } from './runsheet-model.ts';
import { audio, paperStory } from './runsheet-entries.ts';
import { clock } from './clock.ts';
import { digestOf } from './radio-follow.ts';
import { decodePlace, encodePlace, paragraphAt, placeDue, resumeText, PLACE_EVERY_MS, type ListenPlace } from './listen-place.ts';
import { adoptNative, resetSeam } from './api.ts';
import { forgetOnboarding } from './onboarding.ts';
import { getRadio, queueAct, radioHold, radioPulse, radioWrite, resetRadio, setRadioTimeoutsForTest, wipeRadio, SHEET_FILE, PLACE_FILE, FRONT_WAIT_MS } from './radio-bridge.ts';
import { CACHE_FILE as PAPER_CACHE, forget as forgetPaper } from './paper.ts';
import { contentStore, forgetContent } from './content-run.ts';
import { newItem, type Db } from './content.ts';

const story = (id: string, o: Partial<Entry> = {}): Entry => ({ id, kind: 'story', placed_by: 'desk', state: 'ahead', title: `T ${id}`, text: `One of ${id}.\n\nTwo of ${id}.\n\nThree of ${id}.`, est_seconds: 30, revision: 0, ...o });
const placeOp = (e: Entry): Op => ({ op_id: 'o-' + e.id, by: 'desk', op: 'place', at: 'end', entry: e, reason: 'extend', base_version: 0 });
const idle = async () => { for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0)); };

class FakeDeck implements DeckPort {
  why: DeckWhy = 'empty'; item = ''; held: DeckItem[] = []; seq = 0; acked = 0; journal: DeckEvent[] = []; seconds = 0; block = 0; place: DeckPlace = NO_DECK_PLACE;
  played: DeckItem[] = []; ops: DeckOp[] = []; current?: DeckItem;
  line(type: DeckEvent['type'], item: string, o: Partial<DeckEvent> = {}): void {
    this.seq += 1;
    this.journal.push({ seq: this.seq, type, item, at: new Date(clock.ms || 1).toISOString(), block: 0, seconds: 0, final: 0, rendered: false, end: '', command: '', reason: '', ...o });
  }
  async state(): Promise<DeckState> {
    return { why: this.why, item: this.item, block: this.block, seconds: this.seconds, duration: 0, place: this.place, held: this.held.map((h) => h.id), seq: this.seq, acked: this.acked, journal: this.journal.filter((l) => l.seq > this.acked) };
  }
  async play(item: DeckItem): Promise<DeckState> {
    if (this.current) this.line('ended', this.current.id, { end: 'replaced' });
    this.current = item; this.item = item.id; this.why = 'playing'; this.played.push(item); this.line('started', item.id);
    return this.state();
  }
  async enqueue(item: DeckItem, at?: number): Promise<DeckState> {
    this.held = this.held.filter((h) => h.id !== item.id);
    if (at !== undefined && at >= 0 && at < this.held.length) this.held.splice(at);
    if (this.held.length < DECK_HELD_MAX) this.held.push(item);
    // Mirror Deck.swift:484 / DeckController.kt:70-74: enqueueing while nothing is current and deck is not stopped starts playing immediately.
    if (!this.current && this.why !== 'stopped') {
      const next = this.held.shift();
      if (next) { this.current = next; this.item = next.id; this.why = 'playing'; this.played.push(next); this.line('started', next.id); }
    }
    return this.state();
  }
  async act(op: DeckOp, value?: number): Promise<DeckState> {
    this.ops.push(op);
    if (op === 'stop') { if (this.current) this.line('ended', this.current.id, { end: 'stopped' }); this.current = undefined; this.item = ''; this.held = []; this.why = 'stopped'; }
    if (op === 'trim') this.held.splice(value ?? 0);
    if (op === 'pause' && this.current) { this.why = 'paused_listener'; this.line('remote', this.current.id, { command: 'pause' }); }
    if (op === 'resume' && this.current) { this.why = 'playing'; this.line('remote', this.current.id, { command: 'play' }); }
    return this.state();
  }
  async ack(seq: number): Promise<DeckState> { this.acked = Math.max(this.acked, seq); return this.state(); }
  async wipe(): Promise<DeckState> { this.current = undefined; this.item = ''; this.held = []; this.why = 'empty'; this.journal = []; this.seq = 0; this.acked = 0; return this.state(); }
  end(): void {
    const c = this.current; if (!c) return;
    this.line('ended', c.id, { end: 'finished', rendered: true });
    this.current = undefined; this.item = ''; this.why = 'empty';
    const next = this.held.shift();
    if (next) { this.current = next; this.item = next.id; this.why = 'playing'; this.line('started', next.id); }
  }
  /** The app is killed: the next launch's deck closes the open item (Deck.closeOpenAtBoot) and holds nothing. */
  killed(): FakeDeck {
    const d = new FakeDeck(); d.seq = this.seq; d.acked = this.acked; d.journal = this.journal.filter((l) => l.seq > this.acked);
    if (this.current) d.line('ended', this.current.id, { end: 'failed', reason: 'interrupted by a restart', rendered: true });
    return d;
  }
}

const mem = (files: Map<string, string>, key: string): Storage => ({ read: async () => files.get(key), write: async (t) => { files.set(key, t); }, remove: async () => { files.delete(key); } });
let files: Map<string, string>, fetched: string[], storyOk = false;
const resolvers: Partial<Resolvers> = { story: async (route) => { fetched.push(route); return storyOk ? { title: 'Words', paragraphs: ['Held words.'] } : undefined; } };
const make = (deck: FakeDeck): RadioRuntime => new RadioRuntime({ deck, storage: mem(files, 'sheet'), place: mem(files, 'place'), resolvers, now: () => new Date(clock.ms || 1) });
/** A runtime of the launch before the kill: restored (from nothing), as every launch's is before a place is written. */
const first = async (deck: FakeDeck): Promise<RadioRuntime> => { const r = make(deck); await r.restore(); return r; };

describe('the listener\'s place, through the runtime', () => {
  beforeEach(() => { files = new Map(); fetched = []; storyOk = false; clock.ms = 1_800_000_000_000; });

  test('P1 P2 audio on air at the kill is not closed: it is handed to the deck again at the seconds reached, and nothing is posted for it', async () => {
    const deck = new FakeDeck(); const a = await first(deck);
    a.play(audio({ url: 'https://x/ep.mp3', title: 'Ep', show: 'Show' })); await idle(); await a.pump();
    const id = a.store.onAir()!.id;
    deck.seconds = 125; await a.peek();
    expect(a.placeDue()).toBe(true); await a.savePlace();
    expect(decodePlace(files.get('place'))).toMatchObject({ id, seconds: 125, paused: false });
    const pending = a.store.pending.length;
    const deck2 = deck.killed(); const b = make(deck2);
    await b.restore(); await idle();
    expect(b.store.onAir()?.id).toBe(id); expect(b.store.entry(id)?.ended).toBeUndefined();
    expect(b.store.pending.length).toBe(pending);                                   // no `failed` op
    expect(deck2.played.map((i) => i.id)).toEqual(['welcome-back-' + id]);          // opening on it under way: the line first
    expect(deck2.held.map((i) => [i.id, i.seconds])).toEqual([[id, 122]]);           // the entry right behind it, three seconds back from the place so it does not come in mid-word
  });

  test('P2 speech is taken up at the paragraph the voice was in; the place then counts paragraphs of the whole text', async () => {
    const deck = new FakeDeck(); const a = await first(deck);
    a.director.applyFromDesk(placeOp(story('s')), 'extend'); a.director.advanceIfIdle(); await idle(); await a.pump();
    const handed = a.handed('s').text;
    expect(handed.split('\n\n').length).toBe(3);
    deck.place = { entry: 's', digest: digestOf(handed), start: handed.indexOf('Two'), length: 3, seconds: 0, total: 0 }; await a.peek();
    await a.savePlace();
    expect(decodePlace(files.get('place'))).toMatchObject({ id: 's', para: 1, digest: digestOf(handed) });
    const deck2 = deck.killed(); const b = make(deck2);
    await b.restore(); await idle();
    expect(deck2.held[0].paragraphs).toBe('Two of s.\n\nThree of s.');
    deck2.end(); await b.pump(); await idle();                                       // the welcome-back line is heard; the story goes on from the paragraph
    const said = deck2.current!.paragraphs;
    deck2.place = { entry: 's', digest: digestOf(said), start: said.indexOf('Three'), length: 5, seconds: 0, total: 0 }; await b.peek();
    expect(b.listenPlace()).toMatchObject({ id: 's', para: 2, digest: digestOf(handed) });       // the whole text's paragraph, so a second relaunch is not off by one
  });

  test('P3 a place for another entry, or for words rewritten since, starts the entry from its beginning', async () => {
    const deck = new FakeDeck(); const a = await first(deck);
    a.director.applyFromDesk(placeOp(story('s')), 'extend'); a.director.advanceIfIdle(); await idle(); await a.pump();
    files.set('place', encodePlace({ id: 'other', seconds: 0, para: 2, digest: 'x', paused: true }));
    let deck2 = deck.killed(); let b = make(deck2); await b.restore(); await idle();
    expect(deck2.held[0].paragraphs.startsWith('One of s.')).toBe(true);                       // and not paused: the place was not this entry's
    files.set('place', encodePlace({ id: 's', seconds: 0, para: 2, digest: digestOf('other words'), paused: false }));
    deck2 = deck.killed(); b = make(deck2); await b.restore(); await idle();
    expect(deck2.held[0].paragraphs.startsWith('One of s.')).toBe(true);
    expect(resumeText('a\n\nb', 1, digestOf('a\n\nb'))).toBe('b'); expect(resumeText('a\n\nb', 5, digestOf('a\n\nb'))).toBeUndefined();
    expect(paragraphAt('a\n\nb\n\nc', 0)).toBe(0); expect(paragraphAt('a\n\nb\n\nc', 3)).toBe(1); expect(paragraphAt('a\n\nb\n\nc', 6)).toBe(2);
  });

  test('P4 what the deck finished while shared code was gone is heard and not replayed; the entry it went on to is taken up', async () => {
    const deck = new FakeDeck(); const a = await first(deck);
    for (const id of ['a', 'b', 'c']) a.director.applyFromDesk(placeOp(story(id)), 'extend');
    a.director.advanceIfIdle(); await idle(); await a.pump(); await idle();
    await a.savePlace();                                                             // the place names a
    deck.end();                                                                      // a finishes and the deck goes on to b by itself (shared code frozen)
    const deck2 = deck.killed(); const b = make(deck2);
    await b.restore(); await idle();
    expect(b.store.entry('a')?.state).toBe('heard');
    expect(b.store.onAir()?.id).toBe('b'); expect(deck2.played.map((i) => i.id)).toEqual(['welcome-back-b']); expect(deck2.held[0].id).toBe('b');
    expect(deck2.held[0].paragraphs.startsWith('One of b.')).toBe(true);
  });

  test('P4b lock-screen skip journalled while frozen settles the skipped entry and takes up the next entry instead of replaying', async () => {
    const deck = new FakeDeck(); const a = await first(deck);
    a.director.applyFromDesk(placeOp(story('s1')), 'extend'); a.director.applyFromDesk(placeOp(story('s2')), 'extend');
    a.director.advanceIfIdle(); await idle(); await a.pump(); await idle();
    expect(deck.current?.id).toBe('s1');
    // Simulate lock-screen Next while shared code is frozen: remote next + ended(skipped) for s1 + started for s2, then kill.
    deck.line('remote', 's1', { command: 'next' });
    deck.line('ended', 's1', { end: 'skipped', block: 0, seconds: 4, rendered: true });
    const next = deck.held.shift()!;
    deck.current = next; deck.item = next.id; deck.why = 'playing'; deck.line('started', next.id);
    const deck2 = deck.killed(); const b = make(deck2);
    await b.restore(); await idle(); await b.pump(); await idle();
    expect(b.store.entry('s1')?.state).toBe('skipped');
    expect(b.store.entry('s1')?.ended?.outcome).toBe('skipped');
    expect(b.store.onAir()?.id).toBe('s2');
    expect(deck2.played.map((i) => i.id)).toEqual(['welcome-back-s2']); expect(deck2.held[0].id).toBe('s2');
  });

  test('P5 a pause the listener made is kept across the relaunch; Play takes the entry up and the radio goes on after it', async () => {
    const deck = new FakeDeck(); const a = await first(deck);
    a.director.applyFromDesk(placeOp(story('s')), 'extend'); a.director.applyFromDesk(placeOp(story('t')), 'extend');
    a.director.advanceIfIdle(); await idle(); await a.pump();
    expect(await a.toggle()).toBe('paused'); await a.peek();
    expect(a.placeDue()).toBe(true); await a.savePlace();
    expect(decodePlace(files.get('place'))?.paused).toBe(true);
    const deck2 = deck.killed(); const b = make(deck2);
    await b.restore(); await idle(); await b.pump(); await b.peek(); await idle();
    expect(deck2.played).toEqual([]);
    expect(b.store.onAir()?.id).toBe('s'); expect(b.view()).toMatchObject({ onAir: true, playing: false, paused: true });
    expect(b.needsWork()).toBe(false);                                               // the pulse does not call a hold for it each second
    await b.replayOnAir(); expect(deck2.played).toEqual([]);
    expect(await b.toggle()).toBe('resumed'); await idle();
    expect(deck2.played.map((i) => i.id)).toEqual(['s']);
    deck2.end(); await b.pump(); await idle();
    expect(b.store.onAir()?.id).toBe('t');
  });

  test('P5 a lock-screen pause the deck journalled after the last place was written is a pause', async () => {
    const deck = new FakeDeck(); const a = await first(deck);
    a.director.applyFromDesk(placeOp(story('s')), 'extend'); a.director.advanceIfIdle(); await idle(); await a.pump();
    await a.savePlace(); expect(decodePlace(files.get('place'))?.paused).toBe(false);
    await deck.act('pause');                                                         // Deck.listenerPaused from the lock screen, shared code not running: journalled, not read
    const deck2 = deck.killed(); const b = make(deck2);
    await b.restore(); await idle();
    expect(deck2.played).toEqual([]); expect(b.parked).toBe('s');
  });

  test('P6 a resumed entry that cannot start goes to the next saved entry, failed by the phone', async () => {
    const deck = new FakeDeck(); const a = await first(deck);
    storyOk = true;
    a.play(paperStory('world/gone', 'Gone')); a.director.applyFromDesk(placeOp(story('next')), 'extend'); await idle(); await a.pump(); await idle();
    const gone = a.store.onAir()!.id;
    storyOk = false;                                                                 // the story cannot be had after the relaunch
    const deck2 = deck.killed(); const b = make(deck2);
    await b.restore(); await idle(); await b.pump(); await idle();
    expect(fetched).toContain('world/gone');
    expect(b.store.entry(gone)?.ended?.outcome).toBe('failed'); expect(b.store.entry(gone)?.state).toBe('skipped');
    expect(b.store.onAir()?.id).toBe('next'); expect(deck2.played.map((i) => i.id)).toEqual(['next']);
  });

  test('P7 the place is written at a new entry or a pause, else at most every PLACE_EVERY_MS; a sign-out removes it', async () => {
    const p = (o: Partial<ListenPlace> = {}): ListenPlace => ({ id: 'a', seconds: 10, para: 0, digest: '', paused: false, ...o });
    expect(placeDue(undefined, p(), 1000, 0)).toBe(true);
    expect(placeDue(undefined, p({ id: '' }), 1000, 0)).toBe(false);
    expect(placeDue(p(), p({ seconds: 20 }), 1000 + PLACE_EVERY_MS - 1, 1000)).toBe(false);
    expect(placeDue(p(), p({ seconds: 20 }), 1000 + PLACE_EVERY_MS, 1000)).toBe(true);
    expect(placeDue(p(), p({ paused: true }), 1001, 1000)).toBe(true);
    expect(placeDue(p(), p({ id: 'b' }), 1001, 1000)).toBe(true);
    expect(placeDue(p(), p({ seconds: 20 }), 0, 1000)).toBe(false);                   // no device time: a move alone is not due
    const deck = new FakeDeck(); const a = await first(deck);
    a.director.applyFromDesk(placeOp(story('s')), 'extend'); a.director.advanceIfIdle(); await idle(); await a.pump();
    await a.savePlace(); expect(files.has('place')).toBe(true);
    await a.signOut();
    expect(files.has('place')).toBe(false); expect(files.has('sheet')).toBe(false);
  });
});

// ---- through the bridge ----

/** A deck behind the package hook (deck-native.ts calls the package names; the preload routes them here). */
function packageDeck(deck: FakeDeck): void {
  (globalThis as { __autoradioDeckPackage?: unknown }).__autoradioDeckPackage = async (name: string, args: Record<string, unknown>) => {
    switch (name) {
      case 'deckState': return deck.state();
      case 'deckPlay': return deck.play(args.item as DeckItem);
      case 'deckEnqueue': return deck.enqueue(args.item as DeckItem, args.at as number | undefined);
      case 'deckAct': return deck.act(args.op as DeckOp, args.value as number | undefined);
      case 'deckAck': return deck.ack(args.through as number);
      case 'deckWipe': return deck.wipe();
      default: return deck.state();
    }
  };
}
const nativeFacts = { available: true, later: async (r: { op: string }) => (r.op === 'radioFacts' ? { at: clock.ms, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], foreground: true } : { ok: true }) };

function adapter(): Db {
  const raw = new Database(':memory:');
  return { execute: async (sql, p = []) => { raw.run(sql, p as never); return {}; }, query: async (sql, p = []) => ({ rows: raw.query(sql).values(...(p as never[])) as unknown[][] }) } as Db;
}
function disk(seed: Record<string, string> = {}) {
  const fs = new Map<string, Uint8Array>(Object.entries(seed).map(([k, v]) => [k, new TextEncoder().encode(v)]));
  const db = adapter();
  const storage = {
    fs: {
      readFile: async (p: string) => { const b = fs.get(p); if (!b) throw Object.assign(new Error('No such file or directory (os error 2)'), { code: 'ENOENT' }); return b; },
      atomicWriteFile: async (p: string, b: Uint8Array) => { fs.set(p, b); },
      rm: async (p: string) => { fs.delete(p); },
      rename: async (a: string, b: string) => { const x = fs.get(a); if (x) { fs.set(b, x); fs.delete(a); } },
    },
    sqlite: { open: async () => db },
  };
  return { fs, storage: storage as never };
}
/** A saved sheet: `onAir` on air (when given) and `ahead` after it, all desk stories with their words. */
async function savedSheet(onAir: string | undefined, ahead: string[], extra: (s: RunSheetStore) => void = () => undefined): Promise<string> {
  let text = '';
  const s = new RunSheetStore({ storage: { read: async () => text || undefined, write: async (t) => { text = t; }, remove: async () => { text = ''; } } });
  if (onAir) { s.applyFromDesk(placeOp(story(onAir))); s.airedOnAir(onAir); }
  for (const id of ahead) s.applyFromDesk(placeOp(story(id)));
  extra(s);
  await s.save();
  return text;
}
const FRONT_BODY = JSON.stringify({ stories: [{ route: '/pub/a', title: 'Held headline', dek: 'Held dek.', updated_at: '2026-12-10T09:00:00Z' }] });

describe('the launch starts from what the phone holds (the bridge)', () => {
  let urls: string[]; const realFetch = globalThis.fetch;
  beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0, writerFetchMs: 50 }); });
  afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });
  beforeEach(async () => {
    urls = []; clock.ms = 1_800_000_000_000;
    globalThis.fetch = ((u: unknown) => { urls.push(String(u)); return new Promise(() => undefined); }) as typeof fetch;      // the network never answers
    resetSeam(); resetRadio(); forgetOnboarding(); forgetPaper(); await forgetContent();
    adoptNative(nativeFacts as never, 'test');
  });
  afterEach(() => { globalThis.fetch = realFetch; delete (globalThis as { __autoradioDeckPackage?: unknown }).__autoradioDeckPackage; });

  test('B1 an entry on air at the kill plays on the first hold, with no request and no opening in front of it', async () => {
    const deck = new FakeDeck(); packageDeck(deck);
    const d = disk({ [SHEET_FILE]: await savedSheet('a', ['b', 'c']) });
    await radioHold(d.storage, nativeFacts as never);
    await radioHold(d.storage, nativeFacts as never);
    expect(deck.played.map((i) => i.id)).toEqual(['welcome-back-a']); expect(deck.held[0]?.id).toBe('a');      // the line first, the entry held right behind it
    const r = await getRadio(d.storage, nativeFacts as never, false);
    expect(r.rt.store.sheet.entries.some((e) => e.kind === 'opening')).toBe(false);
    expect(r.rt.store.ahead().map((e) => e.id)).toEqual(['b', 'c']);
    expect(urls).toEqual([]);
  });

  test('B2 a saved queue with nothing on air: its first entry plays, with no opening and no request', async () => {
    const deck = new FakeDeck(); packageDeck(deck);
    const d = disk({ [SHEET_FILE]: await savedSheet(undefined, ['b', 'c']) });
    await radioHold(d.storage, nativeFacts as never);                               // restored and started in the one hold (the first run is over)
    await radioHold(d.storage, nativeFacts as never);
    expect(deck.played.map((i) => i.id)).toEqual(['b']);
    const r = await getRadio(d.storage, nativeFacts as never, false);
    expect(r.rt.store.sheet.entries.some((e) => e.kind === 'opening')).toBe(false);
    expect(urls).toEqual([]);
  });

  test('B3 no saved programme: the opening plays at once from the front list the phone kept; with nothing kept, within FRONT_WAIT_MS of a request that never answers', async () => {
    let deck = new FakeDeck(); packageDeck(deck);
    let d = disk({ [PAPER_CACHE]: FRONT_BODY });
    await radioHold(d.storage, nativeFacts as never); await radioHold(d.storage, nativeFacts as never);
    expect(deck.played[0]?.title).toBe('Opening'); expect(deck.played[0].paragraphs).toContain('Held headline');
    expect(urls).toEqual([]);
    await wipeRadio(d.storage); resetRadio(); forgetPaper();
    deck = new FakeDeck(); packageDeck(deck);
    d = disk(); urls.length = 0;
    expect(FRONT_WAIT_MS).toBe(2000);
    const waitMs = 40;
    setRadioTimeoutsForTest({ settlePendingMs: 0, frontWaitMs: waitMs, writerFetchMs: 50 });
    try {
      const t0 = performance.now();
      await radioHold(d.storage, nativeFacts as never); await radioHold(d.storage, nativeFacts as never);
      expect(deck.played[0]?.paragraphs).toContain("I don't have the front page yet");
      expect(performance.now() - t0).toBeLessThan(FRONT_WAIT_MS + 1500);
      expect(performance.now() - t0).toBeLessThan(waitMs + 500);
      expect(urls.filter((u) => u.includes('/publications/front')).length).toBe(1);
    } finally {
      setRadioTimeoutsForTest({ settlePendingMs: 0, writerFetchMs: 50 });
    }
  }, 15_000);                                                                        // production sign-out/front-wait budgets verified above with bounded test timeouts

  test('B4 a paper story whose words the phone holds is spoken from them, with no /resolve request', async () => {
    const deck = new FakeDeck(); packageDeck(deck);
    const d = disk({ [SHEET_FILE]: await savedSheet(undefined, [], (s) => { s.place(paperStory('/pub/held', 'Held'), 'end', { by: 'listener' }); s.airedOnAir(s.ahead(1)[0].id); }) });
    const store = await contentStore(d.storage);
    await store!.put(newItem({ id: 'pub:/pub/held', kind: 'story', title: 'Held', text: 'The first line.\nThe second line.', date: null, address: 'pub:/pub/held' }));
    await radioHold(d.storage, nativeFacts as never); await radioHold(d.storage, nativeFacts as never);
    expect(deck.played.map((i) => i.id.startsWith('welcome-back-'))).toEqual([true]); expect(deck.held[0]?.paragraphs).toBe('The first line.\n\nThe second line.');
    expect(urls.filter((u) => u.includes('/resolve'))).toEqual([]);
  });

  test('B5 a place saved paused: the hold plays nothing; Play plays it', async () => {
    const deck = new FakeDeck(); packageDeck(deck);
    const d = disk({ [SHEET_FILE]: await savedSheet('a', ['b']), [PLACE_FILE]: encodePlace({ id: 'a', seconds: 0, para: 1, digest: digestOf(story('a').text!), paused: true }) });
    await radioHold(d.storage, nativeFacts as never); await radioHold(d.storage, nativeFacts as never);
    expect(deck.played).toEqual([]);
    const q = await queueAct(d.storage, nativeFacts as never, 'toggle', '');
    expect(deck.played.map((i) => [i.id, i.paragraphs])).toEqual([['a', 'Two of a.\n\nThree of a.']]);
    expect(q.playing || deck.why === 'playing').toBe(true);
  });

  test('B5b a place paused six minutes ago: the hold says the welcome-back line and plays on; a pause of two minutes waits', async () => {
    const paused = (agoMs: number) => encodePlace({ id: 'a', seconds: 0, para: 1, digest: digestOf(story('a').text!), paused: true, pausedAt: clock.ms - agoMs });
    let deck = new FakeDeck(); packageDeck(deck);
    let d = disk({ [SHEET_FILE]: await savedSheet('a', ['b']), [PLACE_FILE]: paused(2 * 60_000) });
    await radioHold(d.storage, nativeFacts as never); await radioHold(d.storage, nativeFacts as never);
    expect(deck.played).toEqual([]);
    await wipeRadio(d.storage); resetRadio();
    deck = new FakeDeck(); packageDeck(deck);
    d = disk({ [SHEET_FILE]: await savedSheet('a', ['b']), [PLACE_FILE]: paused(6 * 60_000) });
    await radioHold(d.storage, nativeFacts as never); await radioHold(d.storage, nativeFacts as never);
    expect(deck.played.map((i) => i.id)).toEqual(['welcome-back-a']); expect(deck.held[0]).toMatchObject({ id: 'a', paragraphs: 'Two of a.\n\nThree of a.' });
  }, 15_000);

  test('B6 sign-out removes the place with the sheet: the next radio takes nothing up', async () => {
    const deck = new FakeDeck(); packageDeck(deck);
    const d = disk({ [SHEET_FILE]: await savedSheet('a', []) });
    await radioHold(d.storage, nativeFacts as never); await radioHold(d.storage, nativeFacts as never);
    deck.seconds = 3; await radioPulse(d.storage, nativeFacts as never, await deck.state()); await radioHold(d.storage, nativeFacts as never);
    expect(d.fs.has(PLACE_FILE)).toBe(true);
    await wipeRadio(d.storage);
    expect(d.fs.has(PLACE_FILE)).toBe(false); expect(d.fs.has(SHEET_FILE)).toBe(false);
  });

  test('B7 the fresh front list is asked by radioWrite after the start, not by the hold', async () => {
    const deck = new FakeDeck(); packageDeck(deck);
    const d = disk({ [PAPER_CACHE]: FRONT_BODY });
    await radioHold(d.storage, nativeFacts as never); await radioHold(d.storage, nativeFacts as never);
    expect(urls).toEqual([]);
    const p = await radioPulse(d.storage, nativeFacts as never, await deck.state());
    expect(p.write).toBe(true);
    void radioWrite(d.storage, nativeFacts as never);                               // it waits on a request that never answers
    await idle();
    expect(urls.some((u) => u.includes('/api/platform/publications/front'))).toBe(true);
  });
});
