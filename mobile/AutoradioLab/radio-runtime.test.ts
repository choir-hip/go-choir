// The radio runtime under bun test (radio-runtime.ts): the store and the director over a FAKE deck. The deck is the native audio surface; this file is the other half of
// the rule "shared code decides, the deck plays": what is handed to the deck, and what the deck's journal makes shared code do. The failure list, written first:
//  T1  an entry placed now is handed to the deck as one item named for it (speech: its words; audio: its address); what was on air is cut and the deck is not asked twice.
//  T2  the deck's `started` line is the document's start (the director's message clears); its `ended finished` line, with sound, ends the entry heard and the NEXT is handed over.
//  T3  an end with no sound (`failed`) is skipped once (failed, never a choice), the radio goes on; two in a row stop it and say so.
//  T4  a line is read once (the journal number), and is acknowledged to the deck after it was read, never before.
//  T5  the deck plays a held item by itself while shared code is not running: the next pump airs that entry on the sheet (no second `play` to the deck), in order.
//  T6  the deck holds at most three items after the one playing, only entries whose sound needs no fetch, in the sheet's order; a reorder changes what it holds.
//  T7  skip with nothing ahead stops the deck; a later arrival starts again; clearing the queue stops nothing that is on air.
//  T8  a paper story, a page, a book, a take and a file are resolved by the phone before the deck is told: what cannot be had is skipped once and the radio goes on; an entry that
//      was cut or skipped while its words were still being fetched is never played late.
//  T9  remote audio (a clip, an episode): its end is the entry's end; the lock screen's next is one skip, previous restarts an entry that has gone on and seeks audio to its start.
//  T10 the listener's turn is open: the end waits for it and the next starts when it ends; a listener pause stops nothing from starting by itself.
//  T11 the screens' view (what is on air, the scrubber labels, the desk's notice) comes from the store, the deck's state and the player's own facts: nothing is invented.
//  T12 a restart restores the sheet from the runtime's own file; what was on air stays on air, unjudged, and is handed to the deck again (the listener's place: radio-resume.test.ts).
//  W1  a relaunch after a pause of under five minutes keeps it: nothing plays, no welcome-back line; a place with no pause time (written before `pausedAt`) is kept paused too.
//  W2  a relaunch after a pause of five minutes or more plays on: a spoken welcome-back line (the show and what is coming) first, then the podcast clip, backed up three seconds; the line is never on the sheet nor posted.
//  W3  the listener's skip, or the lock screen's next, during the welcome-back line goes on into the entry; it is never marked skipped.
//  W4  the deck already sounding the entry on air (the audio outlived the process) is not interrupted by a welcome-back line.
//  W5  an opening or a transition on air is already an introduction: no second one.
//  W6  a lock-screen pause the deck journalled is kept while young and let go of at five minutes, by the journal line's own time.
//  W7  the pause time is stamped when the listener pauses, kept as it was while the pause stands, and cleared on Play.
//  W8  `buildWelcomeBackLine`: the time of day, the podcast or title, at most two stories after it, clean titles (never an address or an id); nothing for an opening or a transition.
//  T13 a sign-out wipe forgets the sheet, the held items and what was on air: the deck is stopped and a late journal line for the old account does nothing.
import { afterAll, beforeEach, describe, expect, test } from 'bun:test';
import { RadioRuntime, type Resolvers, type NativeFacts } from './radio-runtime.ts';
import { DECK_HELD_MAX, item as deckItem, type DeckEvent, type DeckItem, type DeckOp, type DeckPort, type DeckState, type DeckWhy } from './deck.ts';
import type { Storage } from './runsheet-store.ts';
import type { Entry, Op } from './runsheet-model.ts';
import { clock } from './clock.ts';
import { audio, paperStory, readAloud, book, webPage, filesAudio } from './runsheet-entries.ts';
import { buildWelcomeBackLine } from './radio-runtime.ts';
import { AUTOPLAY_AFTER_PAUSE_MS, decodePlace, encodePlace, type ListenPlace } from './listen-place.ts';
import { clipRecordFor, ensureClipRecord, forget as forgetClips } from './clips.ts';
import { resetTelemetryForTest, telemetryEvents } from './telemetry.ts';

const story = (id: string, o: Partial<Entry> = {}): Entry => ({ id, kind: 'story', placed_by: 'desk', state: 'ahead', title: `T ${id}`, text: `Words of ${id}.`, est_seconds: 10, revision: 0, ...o });
const transition = (id: string, after: string, before: string): Entry => ({ id, kind: 'transition', placed_by: 'desk', state: 'ahead', title: '', text: 'And now.', est_seconds: 3, revision: 0, between: { after, before } });
const placeOp = (e: Entry, cause = 'extend'): Op => ({ op_id: 'o-' + e.id, by: 'desk', op: 'place', at: 'end', entry: e, reason: cause, base_version: 0 });

/** A deck as the native one behaves for what shared code can see: one item playing, a held list, a numbered journal; an item that ends plays the next held one by itself. */
class FakeDeck implements DeckPort {
  why: DeckWhy = 'empty'; item = ''; held: DeckItem[] = []; seq = 0; acked = 0; journal: DeckEvent[] = []; seconds = 0; block = 0; duration = 0;
  played: DeckItem[] = []; ops: { op: DeckOp; value?: number }[] = []; acks: number[] = [];
  current?: DeckItem; silentRun = 0;
  private line(type: DeckEvent['type'], item: string, o: Partial<DeckEvent> = {}): void {
    this.seq += 1;
    this.journal.push({ seq: this.seq, type, item, at: '2023-11-14T22:00:00Z', block: 0, seconds: 0, final: 0, rendered: false, end: '', command: '', reason: '', ...o });
  }
  async state(): Promise<DeckState> {
    return { why: this.why, item: this.item, block: this.block, seconds: this.seconds, duration: this.duration, held: this.held.map((h) => h.id), seq: this.seq, acked: this.acked, journal: this.journal.filter((l) => l.seq > this.acked) };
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
    return this.state();
  }
  async act(op: DeckOp, value?: number): Promise<DeckState> {
    this.ops.push({ op, value });
    if (op === 'stop') { if (this.current) this.line('ended', this.current.id, { end: 'stopped' }); this.current = undefined; this.item = ''; this.held = []; this.why = 'stopped'; }
    if (op === 'trim') this.held.splice(value ?? 0);
    if (op === 'pause') this.why = 'paused_listener';
    if (op === 'resume') this.why = 'playing';
    if (op === 'skip') this.end('skipped');
    return this.state();
  }
  async ack(seq: number): Promise<DeckState> { this.acks.push(seq); this.acked = Math.max(this.acked, seq); return this.state(); }
  async wipe(): Promise<DeckState> { this.current = undefined; this.item = ''; this.held = []; this.why = 'empty'; this.journal = []; this.seq = 0; this.acked = 0; return this.state(); }
  // ---- what the audio does, from the test
  /** The playing item ends; the deck plays on through its held items by itself (shared code may be frozen). */
  end(end: DeckEvent['end'] = 'finished', o: { rendered?: boolean; block?: number; seconds?: number; final?: number; reason?: string } = {}): void {
    const c = this.current; if (!c) return;
    this.line('ended', c.id, { end, rendered: o.rendered ?? end === 'finished', block: o.block ?? 0, seconds: o.seconds ?? 0, final: o.final ?? 0, reason: o.reason ?? '' });
    this.current = undefined; this.item = ''; this.why = 'empty';
    this.silentRun = (o.rendered ?? end === 'finished') ? 0 : this.silentRun + 1;      // rule 4: two in a row that made no sound stop the deck
    if (this.silentRun >= 2) { this.why = 'stopped'; return; }
    const next = this.held.shift();
    if (next) { this.current = next; this.item = next.id; this.why = 'playing'; this.line('started', next.id); }
  }
  remote(command: DeckEvent['command']): void { this.line('remote', this.current?.id ?? '', { command, block: this.block, seconds: this.seconds }); }
  /** The lock screen's next as Deck.remoteNext does it: the line first, then the skip and the next held item plays on, with shared code not running. */
  remoteNext(): void {
    this.remote('next');
    const c = this.current; if (!c) return;
    this.line('ended', c.id, { end: 'skipped', block: this.block, seconds: this.seconds });
    this.current = undefined; this.item = ''; this.why = 'empty';
    const next = this.held.shift();
    if (next) { this.current = next; this.item = next.id; this.why = 'playing'; this.line('started', next.id); }
  }
}

let deck: FakeDeck, rt: RadioRuntime, files: Map<string, string>, facts: NativeFacts, fetched: string[];
let resolvers: Partial<Resolvers>;
const NOW = new Date('2023-11-14T22:00:00Z');
const storage = (): Storage => ({ read: async () => files.get('sheet'), write: async (t) => { files.set('sheet', t); }, remove: async () => { files.delete('sheet'); } });
const make = (): RadioRuntime => new RadioRuntime({ deck, storage: storage(), now: () => NOW, resolvers, native: { facts: async () => facts } });
const flushMicrotasks = async () => { for (let i = 0; i < 16; i++) await Promise.resolve(); };
const idle = async () => { await flushMicrotasks(); await new Promise((r) => setTimeout(r, 0)); await flushMicrotasks(); };
const playedIds = () => deck.played.map((p) => p.id);

beforeEach(() => {
  deck = new FakeDeck(); files = new Map(); fetched = [];
  facts = { turnOpen: false, remainder: '', audio: undefined, position: { block: 0, seconds: 0 }, remote: undefined, wants: false };
  resolvers = {
    story: async (route) => { fetched.push('story:' + route); return route === 'missing' ? undefined : { title: 'Full ' + route, paragraphs: [`Para one of ${route}.`, `Para two of ${route}.`] }; },
    webPage: async (url) => { fetched.push('web:' + url); return { title: 'A page', paragraphs: ['Page words.'] }; },
    book: async (id, at) => { fetched.push(`book:${id}@${at}`); return { title: 'A book', paragraphs: ['Block one.', 'Block two.'] }; },
    take: async (id) => { fetched.push('take:' + id); return id === 'gone' ? undefined : { url: 'app:/cache/takes/' + id + '.m4a' }; },
    file: async (a) => { fetched.push('file:' + a); return { url: 'app:/cache/files/h/' + a.split('/').pop() }; },
  };
  rt = make();
});

describe('what the deck is handed', () => {
  test('T1 a story placed now is one speech item named for the entry; what was on air is cut', async () => {
    rt.director.open({ ...story('p-open'), kind: 'opening', placed_by: 'phone', title: 'Opening' });
    await idle();
    expect(playedIds()).toEqual(['p-open']);
    expect(deck.played[0]).toMatchObject({ kind: 'speech', document: 'rs:p-open', paragraphs: 'Words of p-open.', segment: 'opening' });
    rt.play(story('l-1', { placed_by: 'listener' }));
    await idle();
    expect(rt.store.entry('p-open')?.ended?.outcome).toBe('cut');
    expect(playedIds()).toEqual(['p-open', 'l-1']);
  });
  test('T1 an audio entry is an audio item at its address and range', async () => {
    rt.play(audio({ url: 'https://x/a.mp3', title: 'Clip', show: 'Show', start: 10, end: 40 }, 'clip-1'));
    await idle();
    expect(deck.played[0]).toMatchObject({ kind: 'audio', url: 'https://x/a.mp3', show: 'Show', start: 10, end: 40 });
  });
});

describe('what the deck reports', () => {
  test('T2 a finished end with sound is heard, and the next entry is handed over', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend');
    await idle();
    deck.end('finished', { block: 1, seconds: 8 }); await rt.pump(); await idle();
    expect(rt.store.entry('a')?.state).toBe('heard'); expect(rt.store.entry('a')?.ended?.outcome).toBe('finished'); expect(rt.store.entry('a')?.ended?.last_block).toBe(1);
    expect(rt.store.onAir()?.id).toBe('b');
  });
  test('T3 an end with no sound is skipped once as failed and the radio goes on; two in a row stop it', async () => {
    rt.play(story('a', { placed_by: 'listener' }));
    for (const id of ['b', 'c', 'd']) rt.director.applyFromDesk(placeOp(story(id)), 'extend');
    await idle();
    deck.end('failed', { rendered: false, reason: 'the engine could not start it' }); await rt.pump(); await idle();
    expect(rt.store.entry('a')?.state).toBe('skipped'); expect(rt.store.entry('a')?.ended?.outcome).toBe('failed');
    expect(rt.store.onAir()?.id).toBe('b');
    deck.end('failed', { rendered: false }); await rt.pump(); await idle();
    expect(rt.director.wants).toBe(false); expect(rt.director.message).toContain('could not play'); expect(rt.store.onAir()).toBeUndefined();
  });
  test('T4 a journal line is read once and acknowledged after it was read', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend');
    await idle();
    await rt.pump(); await rt.pump();
    expect(deck.acks.length).toBeGreaterThan(0); expect(deck.acks.at(-1)).toBe(deck.seq);
    const before = rt.store.sheet.version;
    await rt.pump(); expect(rt.store.sheet.version).toBe(before);
    deck.end('finished'); await rt.pump(); await idle();
    const v = rt.store.sheet.version;
    await rt.pump(); expect(rt.store.sheet.version).toBe(v);
  });
  test('T5 the deck played a held item while shared code was frozen: the sheet follows, with no second play', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); rt.director.applyFromDesk(placeOp(story('c')), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).toEqual(['b', 'c']);
    deck.end('finished'); deck.end('finished');                       // a ends, b plays on its own, b ends, c plays on its own: shared code was not running
    await rt.pump(); await idle();
    expect(rt.store.entry('a')?.state).toBe('heard'); expect(rt.store.entry('b')?.state).toBe('heard'); expect(rt.store.onAir()?.id).toBe('c');
    expect(playedIds()).toEqual(['a']);                                // the deck was asked to play only the first
  });
});

describe('what the deck holds', () => {
  test('T6 every ready entry ahead, in order, only those that need no fetch', async () => {
    rt.play(story('a', { placed_by: 'listener' }));
    for (const id of ['b', 'c', 'd', 'e']) rt.director.applyFromDesk(placeOp(story(id)), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).toEqual(['b', 'c', 'd', 'e']);
    rt.store.move('e', 'next'); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).toEqual(['e', 'b', 'c', 'd']);
  });
  test('T6 a story to fetch is not held; what follows it is not either (order is kept)', async () => {
    rt.play(story('a', { placed_by: 'listener' }));
    rt.director.applyFromDesk(placeOp(story('b')), 'extend'); rt.store.place(paperStory('/pub/x', 'X'), 'end'); rt.director.applyFromDesk(placeOp(story('d')), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).toEqual(['b']);
  });
  test('T6 a transition is held with its rule: it plays only after an entry heard to its end', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(transition('t', 'a', 'b')), 'extend'); rt.director.applyFromDesk(placeOp(story('b')), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).toEqual(['t', 'b']);
    expect(deck.held[0].requiresPreviousHeard).toBe(true); expect(deck.held[1].requiresPreviousHeard).toBe(false);
  });
});

describe('the deck plays on without shared code', () => {
  test('T6b six ready entries are all held, so the radio plays through them while shared code is frozen', async () => {
    rt.play(story('a', { placed_by: 'listener' }));
    for (const id of ['b', 'c', 'd', 'e', 'f', 'g']) rt.director.applyFromDesk(placeOp(story(id)), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).toEqual(['b', 'c', 'd', 'e', 'f', 'g']);
    for (let i = 0; i < 7; i++) deck.end('finished');
    await rt.pump(); await idle();
    expect(['a', 'b', 'c', 'd', 'e', 'f', 'g'].every((id) => rt.store.entry(id)?.state === 'heard')).toBe(true);
    expect(playedIds()).toEqual(['a']);
  });
});

describe('a deck that cannot be read is not an empty deck (review B1-5)', () => {
  test('T14 a failed state read during the pump replays nothing: the entry sounding goes on and is not handed over again', async () => {
    rt.play(story('a', { placed_by: 'listener' })); await idle();
    expect(playedIds()).toEqual(['a']);
    let fail = true; const read = deck.state.bind(deck);
    deck.state = async () => { if (fail) throw new Error('the module did not answer'); return read(); };
    rt.director.applyFromDesk(placeOp(story('b')), 'extend');
    await rt.pump(); await idle();
    fail = false; await rt.pump(); await idle();
    expect(playedIds()).toEqual(['a']);                                   // not 'a' again from a failed read that looked like an empty deck
  });
});

describe('what the runtime remembers does not grow without end (review B1-7)', () => {
  test('T14b an entry that left the sheet is forgotten by the next pump', async () => {
    rt.play(story('a', { placed_by: 'listener' }));
    for (const id of ['b', 'c', 'd']) rt.director.applyFromDesk(placeOp(story(id)), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(rt.knownCount()).toBeGreaterThanOrEqual(4);
    rt.clear(); await idle(); await rt.pump(); await idle();
    expect(rt.knownCount()).toBeLessThanOrEqual(1);                       // the one on air (and what the sheet still holds)
  });
});

describe('seat 2 items 3 and 7', () => {
  test('T14c what was handed to the deck for an entry that left the sheet is forgotten too', async () => {
    rt.play(story('a', { placed_by: 'listener' }));
    for (const id of ['b', 'c', 'd']) rt.director.applyFromDesk(placeOp(story(id)), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(rt.heldSentCount()).toBeGreaterThanOrEqual(3);
    rt.clear(); await idle(); await rt.pump(); await idle();
    expect(rt.heldSentCount()).toBe(0);
  });
  test('T8d a pause made while the next entry\'s words are being fetched is not overridden: the entry starts, and is paused', async () => {
    let release: (v: { title: string; paragraphs: string[] }) => void = () => undefined;
    rt.play(story('a', { placed_by: 'listener' })); await idle();
    resolvers.story = () => new Promise((r) => { release = r; });
    rt = make();
    rt.play(story('a2', { placed_by: 'listener' })); await idle();
    rt.play(paperStory('/pub/slow', 'Slow')); await idle();
    expect(await rt.toggle()).toBe('paused');                                  // the listener presses Pause while the words are on their way
    release({ title: 'Slow', paragraphs: ['Words.'] }); await idle(); await rt.pump(); await idle();
    expect(deck.why).toBe('paused_listener');                                  // not 'playing': the start did not override the pause
    expect(await rt.toggle()).toBe('resumed'); expect(deck.why).toBe('playing');
  });
});

describe('stopping and starting', () => {
  test('T7 skip with nothing ahead stops the deck; a later arrival starts again', async () => {
    rt.play(story('a', { placed_by: 'listener' })); await idle();
    rt.skip(); await idle();
    expect(deck.ops.map((o) => o.op)).toContain('stop'); expect(rt.store.onAir()).toBeUndefined();
    rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle();
    expect(rt.store.onAir()?.id).toBe('b'); expect(playedIds().at(-1)).toBe('b');
  });
  test('T7 clearing the queue keeps what is on air', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle();
    rt.clear(); await idle();
    expect(rt.store.onAir()?.id).toBe('a'); expect(rt.store.ahead()).toEqual([]); expect(deck.ops.map((o) => o.op)).not.toContain('stop');
  });
});

describe('what the phone resolves first', () => {
  test('T8 a paper story is fetched in full and handed over as its paragraphs, named for its route', async () => {
    rt.play(paperStory('/pub/x', 'X')); await idle();
    expect(fetched).toEqual(['story:/pub/x']);
    expect(deck.played[0]).toMatchObject({ kind: 'speech', paragraphs: 'Para one of /pub/x.\n\nPara two of /pub/x.', document: 'pub:/pub/x' });
  });
  test('T8 a web page, a book, a take and a file', async () => {
    rt.play(webPage('https://e.org/p', 'P')); await idle();
    expect(deck.played.at(-1)).toMatchObject({ kind: 'speech', paragraphs: 'Page words.' });
    rt.play(book('b1', 'B', 7)); await idle();
    expect(fetched).toContain('book:b1@7'); expect(deck.played.at(-1)?.paragraphs).toBe('Block one.\n\nBlock two.');
    rt.play({ id: 'l-take', kind: 'take', placed_by: 'listener', state: 'ahead', title: 'T', est_seconds: 5, revision: 0, source: { ref: 'take:t1', label: 'Ana' } } as Entry); await idle();
    expect(deck.played.at(-1)).toMatchObject({ kind: 'audio', url: 'app:/cache/takes/t1.m4a' });
    rt.play(filesAudio('file:/Music/a.mp3', 'A')); await idle();
    expect(deck.played.at(-1)).toMatchObject({ kind: 'audio', url: 'app:/cache/files/h/a.mp3' });
  });
  test('T8 what cannot be had is skipped once as failed and the radio goes on', async () => {
    rt.play(paperStory('missing', 'Gone')); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle();
    expect(rt.store.entry(rt.store.sheet.entries[0].id)?.ended?.outcome).toBe('failed'); expect(rt.store.onAir()?.id).toBe('b');
    expect(playedIds().at(-1)).toBe('b');
  });
  test('T8b a skip while the on-air entry\'s words are being fetched leaves the NEXT entry playing, not stopped behind it (review B1-1)', async () => {
    let release: (v: { title: string; paragraphs: string[] }) => void = () => undefined;
    resolvers.story = () => new Promise((r) => { release = r; });
    rt = make();
    rt.play(paperStory('/pub/slow', 'Slow')); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle();
    rt.skip(); await idle();                                  // the stop (for the slow one) and the start of b, while the pump waits for the words
    release({ title: 'Slow', paragraphs: ['Late words.'] }); await idle(); await rt.pump(); await idle();
    expect(rt.store.onAir()?.id).toBe('b');
    expect(deck.item).toBe('b'); expect(deck.why).toBe('playing');       // the deck plays what the sheet has on air
    expect(playedIds()).toEqual(['b']);
  });
  test('T8c twice Next through two slow stories ends with the last one on air and sounding', async () => {
    const waiting: ((v: { title: string; paragraphs: string[] }) => void)[] = [];
    resolvers.story = () => new Promise((r) => { waiting.push(r); });
    rt = make();
    rt.play(paperStory('/pub/one', 'One')); rt.director.applyFromDesk(placeOp(paperStory('/pub/two', 'Two')), 'extend'); rt.director.applyFromDesk(placeOp(story('c')), 'extend'); await idle();
    rt.skip(); await idle(); rt.skip(); await idle();
    for (const w of waiting) w({ title: 'x', paragraphs: ['Words.'] });
    await idle(); await rt.pump(); await idle();
    expect(rt.store.onAir()?.id).toBe('c'); expect(deck.item).toBe('c'); expect(deck.why).toBe('playing');
  });
  test('T8 an entry cut while its words were being fetched is never played late', async () => {
    let release: (v: { title: string; paragraphs: string[] }) => void = () => undefined;
    resolvers.story = () => new Promise((r) => { release = r; });
    rt = make();
    rt.play(paperStory('/pub/slow', 'Slow')); await idle();
    rt.play(story('l-now', { placed_by: 'listener' })); await idle();
    release({ title: 'Slow', paragraphs: ['Late words.'] }); await idle();
    expect(playedIds()).toEqual(['l-now']);
  });
});

describe('remote audio and the lock screen', () => {
  test('T9 the end of audio is the end of its entry; the lock screen\'s next is one skip', async () => {
    rt.play(audio({ url: 'https://x/a.mp3', title: 'Ep', show: 'Show' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle();
    deck.end('finished', { seconds: 300 }); await rt.pump(); await idle();
    expect(rt.store.sheet.entries.find((e) => e.kind === 'episode')?.ended?.outcome).toBe('finished'); expect(rt.store.onAir()?.id).toBe('b');
    deck.remote('next'); await rt.pump(); await idle();
    expect(rt.store.entry('b')?.ended?.outcome).toBe('skipped'); expect(rt.store.onAir()).toBeUndefined();
  });
  test('T9 the lock screen\'s next, acted on by the deck while shared code was not running, is one skip cut where it was, and the next entry is not started twice', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); rt.director.applyFromDesk(placeOp(story('c')), 'extend');
    await idle(); await rt.pump(); await idle();
    deck.block = 3; deck.seconds = 11; deck.remoteNext(); deck.block = 0; deck.seconds = 0;
    await rt.pump(); await idle();
    expect(rt.store.entry('a')?.state).toBe('skipped'); expect(rt.store.entry('a')?.ended?.last_block).toBe(3); expect(rt.store.entry('a')?.ended?.outcome).toBe('skipped');
    expect(rt.store.onAir()?.id).toBe('b'); expect(playedIds()).toEqual(['a']);             // b played on by the deck: shared code did not play it again
    expect(deck.held.map((h) => h.id)).toEqual(['c']);
  });
  test('T9 previous on an entry that has gone on, or on audio, was done by the deck: shared code does not play it again', async () => {
    rt.play(story('a', { placed_by: 'listener' })); await idle();
    deck.block = 2; deck.seconds = 9; deck.remote('previous'); await rt.pump(); await idle();
    expect(playedIds()).toEqual(['a']);
    rt.play(audio({ url: 'https://x/a.mp3', title: 'Ep', show: 'Show' })); await idle();
    deck.block = 0; deck.seconds = 50; deck.remote('previous'); await rt.pump(); await idle();
    expect(deck.ops.filter((o) => o.op === 'seekTo')).toEqual([]);
  });
  test('T9 previous on an entry just begun is the entry before it: shared code plays that', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle(); await rt.pump(); await idle();
    deck.end('finished'); await rt.pump(); await idle();            // b on air
    deck.block = 0; deck.seconds = 1; deck.remote('previous'); await rt.pump(); await idle();
    expect(rt.store.onAir()?.title).toBe('T a');
  });
});

describe('the listener speaks', () => {
  test('T10 the end waits for the turn and the next starts when it ends', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle();
    facts.turnOpen = true; await rt.pump();
    deck.end('finished'); await rt.pump(); await idle();
    expect(rt.store.onAir()?.id).toBe('a');                           // closed only when the turn ends
    facts.turnOpen = false; await rt.turnEnded(); await idle();
    expect(rt.store.entry('a')?.state).toBe('heard'); expect(rt.store.onAir()?.id).toBe('b');
  });
  test('T10 a listener pause starts nothing by itself', async () => {
    rt.play(story('a', { placed_by: 'listener' })); await idle();
    deck.why = 'paused_listener'; await rt.pump();
    expect(rt.view().playing).toBe(false); expect(rt.view().paused).toBe(true);
  });
});

describe('the screens\' view', () => {
  test('T11 on air, up next and the desk come from the store, the deck and the facts', async () => {
    rt.play(audio({ url: 'https://x/a.mp3', title: 'Ep', show: 'Show' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle();
    deck.duration = 250; deck.seconds = 62;
    facts.remote = { elapsed: 62, duration: 250 };
    rt.setDesk({ notice: 'The desk is out.', writing: true, dry: false });
    await rt.pump();
    const v = rt.view();
    expect(v).toMatchObject({ current: 'Ep', currentKind: 'audio', audio: true, playing: true, elapsedLabel: '1:02', remainingLabel: '-3:08', notice: 'The desk is out.', writing: true });
    expect(v.fraction).toBeCloseTo(62 / 250, 5);
    expect(rt.view().waiting).toBe(false); deck.why = 'held_session'; await rt.pump(); expect(rt.view().waiting).toBe(true);
  });
  test('T11 with nothing on air the view is empty and plain', async () => {
    expect(rt.view()).toMatchObject({ current: '', audio: false, playing: false, onAir: false, duration: 0, elapsedLabel: '' });
  });
});

describe('a launch after the deck played while shared code was gone', () => {
  const line = (n: number, type: DeckEvent['type'], item: string, o: Partial<DeckEvent> = {}): DeckEvent =>
    ({ seq: n, type, item, at: '2023-11-14T03:00:00Z', block: 0, seconds: 0, final: 0, rendered: false, end: '', command: '', reason: '', ...o });
  test('T12b a finished end the deck journalled keeps its verdict and does not replay; the entry it began alone is aired and ended', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); rt.director.applyFromDesk(placeOp(story('c')), 'extend');
    await idle(); await rt.pump(); await idle();
    const lines = [line(2, 'ended', 'a', { end: 'finished', rendered: true, block: 1, seconds: 8 }), line(3, 'started', 'b'), line(4, 'ended', 'b', { end: 'finished', rendered: true, block: 2, seconds: 9, at: '2023-11-14T03:05:00Z' }), line(5, 'started', 'c')];
    deck = new FakeDeck(); deck.journal = lines; deck.seq = 5;
    const again = make(); await again.restore(); await idle();
    expect(again.store.entry('a')?.ended).toMatchObject({ outcome: 'finished', last_block: 1 });
    expect(again.store.entry('b')?.state).toBe('heard'); expect(again.store.entry('b')?.ended?.at).toBe('2023-11-14T03:05:00Z');
    expect(again.store.onAir()?.id).toBe('c'); expect(again.store.entry('c')?.ended).toBeUndefined();      // c was sounding when the process died: no verdict, and it is taken up
    expect(deck.played.map((i) => i.id)).toEqual(['welcome-back-c']); expect(deck.held[0]?.id).toBe('c'); expect(deck.acks[0]).toBe(5);       // c is introduced, then taken up              // a and b are not played again; the launch's lines are acknowledged first
  });
  test('T12c with no journal an entry on air at the kill stays on air and plays again', async () => {
    rt.play(story('a', { placed_by: 'listener' })); await idle();
    deck = new FakeDeck(); const again = make(); await again.restore(); await idle();
    expect(again.store.onAir()?.id).toBe('a'); expect(again.store.entry('a')?.ended).toBeUndefined();
    expect(deck.played.map((i) => i.id)).toEqual(['welcome-back-a']); expect(deck.held[0]?.id).toBe('a');      // opened with no word of where we are would be jarring: the line first, the entry held right behind it
  });
});

describe('restart and sign-out', () => {
  test('T12 a restart restores the sheet; what was on air stays on air and is handed to the deck again, what was ahead follows it', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle();
    expect(files.has('sheet')).toBe(true);
    deck = new FakeDeck(); const again = make(); await again.restore(); await idle();
    expect(again.store.onAir()?.id).toBe('a'); expect(again.store.entry('a')?.ended).toBeUndefined(); expect(again.store.ahead().map((e) => e.id)).toEqual(['b']);
    expect(deck.played.map((i) => i.id)).toEqual(['welcome-back-a']); expect(deck.held.map((i) => i.id)).toEqual(['a']);
    deck.end(); await again.pump(); await idle();                                    // the welcome-back line is heard; a plays on
    expect(deck.item).toBe('a'); expect(again.store.entry('a')?.ended).toBeUndefined(); expect(again.store.onAir()?.id).toBe('a');
    deck.end(); await again.pump(); await idle();
    expect(again.store.entry('a')?.state).toBe('heard'); expect(again.store.onAir()?.id).toBe('b');       // the radio was on: what follows plays after it
  });
  test('T13 sign-out stops the deck, forgets the sheet and ignores a late line', async () => {
    rt.play(story('a', { placed_by: 'listener' })); rt.director.applyFromDesk(placeOp(story('b')), 'extend'); await idle(); await rt.pump(); await idle();
    await rt.signOut(); await idle();
    expect(deck.ops.map((o) => o.op)).toContain('stop'); expect(rt.store.sheet.entries).toEqual([]); expect(files.has('sheet')).toBe(false);
    deck.end('finished'); await rt.pump(); await idle();
    expect(rt.store.sheet.entries).toEqual([]); expect(rt.view().onAir).toBe(false);
  });
});

// RED: the posted operations (what the phone tells the computer about the run sheet). T14 to T17, written first.
//  T14 a listener's placement and the phone's own `aired` reports are posted, in order, with op ids; the desk's entries are the desk's and are not posted back.
//  T15 a route that is not there yet (404) or no network leaves the ops pending, in order; they go when it answers, once each.
//  T16 an end is reported with where it ended (the deck's block and seconds), `heard` and `finished`; a failed start is `skipped` and `failed`, never a choice.
//  T17 sign-out reports the entry on air as `left` while the old key is held, then forgets what was never answered: nothing is posted afterwards.
import type { Poster, PostOutcome } from './runsheet-store.ts';
describe('the clip card', () => {
  test('T18 keep listening clears the clip end in place with no restart; the card stops being a clip', async () => {
    rt.play(audio({ url: 'https://x/a.mp3', title: 'Ep', show: 'Show', start: 10, end: 40, episode_id: 'pod:f/g' }, 'clip-1')); await idle();
    expect(rt.view()).toMatchObject({ clip: true, keepTitle: 'Ep (Show)' });
    expect(deck.played.length).toBe(1);
    deck.seconds = 25; await rt.keepListening(); await idle();
    expect(deck.played.length).toBe(1);                             // zero restart / zero 2s rebuffer pause
    expect(deck.ops.some((o) => o.op === 'clearEnd')).toBe(true);
    expect(rt.view().clip).toBe(false); expect(rt.store.onAir()?.id).toBe(deck.played[0].id);
  });
});

describe('clip relocation records (T20)', () => {
  test('T20 a clip item carries its clipRecord on play and when held ahead', async () => {
    const rec1 = JSON.stringify({ clip_id: 'clip-0000000000c1', audio_url: 'https://x/clip1.mp3' });
    const rec2 = JSON.stringify({ clip_id: 'clip-0000000000c2', audio_url: 'https://x/clip2.mp3' });
    const held: Record<string, string> = { 'clip-0000000000c1': rec1, 'clip-0000000000c2': rec2 };
    resolvers.clipRecordSync = (id) => held[id] ?? '';
    resolvers.clipRecord = async (id) => held[id] ?? '';
    const clip1 = audio({ url: 'https://x/clip1.mp3', title: 'Clip One', show: 'Show', start: 10, end: 40 }, 'clip-0000000000c1');
    rt.play(clip1); await idle();
    expect(deck.played[0]).toMatchObject({ kind: 'audio', clipRecord: rec1, start: 10, end: 40 });
    const clip2 = audio({ url: 'https://x/clip2.mp3', title: 'Clip Two', show: 'Show', start: 20, end: 50 }, 'clip-0000000000c2');
    rt.director.applyFromDesk(placeOp(clip2), 'extend'); await idle(); await rt.pump(); await idle();
    expect(deck.held.find((h) => h.id === clip2.id)?.clipRecord).toBe(rec2);
  });
  test('T20b a clip with no held record is not held ahead; the fetch warms and play attaches it', async () => {
    const rec = JSON.stringify({ clip_id: 'clip-0000000000c3', audio_url: 'https://x/clip3.mp3' });
    const asked: string[] = [];
    resolvers.clipRecordSync = () => '';
    resolvers.clipRecord = async (id) => { asked.push(id); return rec; };
    rt.play(story('a', { placed_by: 'listener' })); await idle(); await rt.pump(); await idle();
    const clip = audio({ url: 'https://x/clip3.mp3', title: 'Clip Three', show: 'Show', start: 5, end: 35 }, 'clip-0000000000c3');
    rt.director.applyFromDesk(placeOp(clip), 'extend'); await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).not.toContain(clip.id);
    expect(asked).toContain('clip-0000000000c3');
    deck.end('finished', { block: 1, seconds: 8 }); await rt.pump(); await idle(); await rt.pump(); await idle();
    expect(asked.filter((x) => x === 'clip-0000000000c3').length).toBeGreaterThanOrEqual(2);
    expect(deck.played.at(-1)).toMatchObject({ id: clip.id, clipRecord: rec });
  });
  test('T20b2 a clip missing from the server set is fetched once per account generation across pumps', async () => {
    const realFetch = globalThis.fetch;
    const fetched: string[] = [];
    forgetClips();
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      fetched.push(String(input));
      return new Response(JSON.stringify({ clips: [] }), { status: 200 });
    }) as typeof fetch;
    try {
      resolvers.clipRecordSync = (id) => clipRecordFor(id);
      resolvers.clipRecord = (id) => ensureClipRecord(id);
      rt.play(story('a', { placed_by: 'listener' })); await idle(); await rt.pump(); await idle();
      const clip = audio({ url: 'https://x/missing.mp3', title: 'Missing', show: 'Show', start: 5, end: 35 }, 'clip-0000000000ff');
      rt.director.applyFromDesk(placeOp(clip), 'extend');
      await idle(); await rt.pump(); await idle(); await rt.pump(); await idle();
      expect(fetched.length).toBe(1);
      deck.end('finished', { block: 1, seconds: 8 });
      await rt.pump(); await idle(); await rt.pump(); await idle(); await rt.pump(); await idle();
      expect(fetched.length).toBe(1);
      expect(deck.played.map((p) => p.id)).not.toContain(clip.id);
      expect(rt.store.entry(clip.id)?.ended?.outcome).toBe('failed');
    } finally {
      globalThis.fetch = realFetch;
      forgetClips();
    }
  });
  test('T20b3 bounded audio with clip:<episode_id> or clip:x refs plays normally without relocation', async () => {
    const asked: string[] = [];
    resolvers.clipRecordSync = () => '';
    resolvers.clipRecord = async (id) => { asked.push(id); return ''; };
    const bounded = audio({ url: 'https://x/bounded.mp3', title: 'Bounded', show: 'Show', start: 5, end: 35, episode_id: 'pod:f/e' });
    expect(bounded.source?.ref).toBe('clip:pod:f/e'); expect(bounded.source?.clip_id).toBeUndefined();
    rt.play(bounded); await idle();
    expect(deck.played[0]).toMatchObject({ id: bounded.id, kind: 'audio', url: 'https://x/bounded.mp3', start: 5, end: 35 });
    expect(deck.played[0]?.clipRecord ?? '').toBe('');
    expect(rt.store.entry(bounded.id)?.ended).toBeUndefined();
    rt.play(story('a', { placed_by: 'listener' })); await idle();
    const x = audio({ url: 'https://x/x.mp3', title: 'X', show: 'Show', start: 1, end: 4 });
    expect(x.source?.ref).toBe('clip:x');
    rt.director.applyFromDesk(placeOp(x), 'extend'); await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).toContain(x.id);
    expect(asked).toEqual([]);
  });
  test('T20e Keep listening clears the known clipRecord so a later deck play does not re-locate the clip', async () => {
    const rec = JSON.stringify({ clip_id: 'clip-0000000000c5', audio_url: 'https://x/c5.mp3' });
    resolvers.clipRecordSync = (id) => id === 'clip-0000000000c5' ? rec : '';
    const clip = audio({ url: 'https://x/c5.mp3', title: 'Clip Five', show: 'Show', start: 5, end: 35 }, 'clip-0000000000c5');
    rt.play(clip); await idle();
    expect(rt.deckItemFor(clip.id)?.clipRecord).toBe(rec);
    expect(rt.deckItemFor(clip.id)?.end).toBe(35);
    deck.seconds = 25; await rt.keepListening(); await idle();
    expect(rt.isKept(clip.id)).toBe(true);
    expect(rt.deckItemFor(clip.id)?.clipRecord).toBe('');
    expect(rt.deckItemFor(clip.id)?.end).toBe(0);
  });
  test('T20c a clip with no usable record is neither held nor played when a clipRecord resolver is configured', async () => {
    resolvers.clipRecordSync = () => '';
    resolvers.clipRecord = async () => '';
    rt.play(story('a', { placed_by: 'listener' })); await idle(); await rt.pump(); await idle();
    const clip = audio({ url: 'https://x/clip4.mp3', title: 'Clip Four', show: 'Show', start: 5, end: 35 }, 'clip-0000000000c4');
    rt.director.applyFromDesk(placeOp(clip), 'extend'); await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).not.toContain(clip.id);
    deck.end('finished', { block: 1, seconds: 8 }); await rt.pump(); await idle(); await rt.pump(); await idle();
    expect(deck.played.map((p) => p.id)).not.toContain(clip.id);
    expect(rt.store.entry(clip.id)?.ended?.outcome).toBe('failed');
  });
});

// Build 23 failure list (docs/problems/podcast-clips-off-front-lookup-and-ios-ats-2026-12-20.md):
//  T21 a desk clip entry names its story in `cites`; that route (bare: no `pub:`, no `@v…`) goes with the clip id to `resolvers.clipRecord`, both when
//      the clip is warmed ahead and when it starts; a warm fetch that finds the clip makes the next pulse hold it (`deckDirty`).
//  T22 a clip that cannot start says why in a code a report can tell apart: no record, unusable fingerprint, fetch, disagreement, locate.
describe('clip route lookup and failure codes (T21, T22)', () => {
  const ID = 'clip-0000000000d1';
  const ROUTE = '/pub/texture/three-oil-tankers-pub57c2605df';
  const withCite = (e: Entry): Entry => ({ ...e, cites: [{ ref: 'pub:' + ROUTE + '@v226', role: 'subject', label: 'Three oil tankers' }] });
  const rec = JSON.stringify({ clip_id: ID, audio_url: 'https://x/d1.mp3' });
  test('T21 the story route reaches clipRecord when warming ahead and when starting; a warm hit is held on the next pulse', async () => {
    const asked: Array<[string, string | undefined]> = [];
    let have = '';
    resolvers.clipRecordSync = () => have;
    resolvers.clipRecord = async (id, route) => { asked.push([id, route]); have = rec; return rec; };
    rt.play(story('a', { placed_by: 'listener' })); await idle(); await rt.pump(); await idle();
    const clip = withCite(audio({ url: 'https://x/d1.mp3', title: 'Clip D1', show: 'Show', start: 5, end: 35 }, ID, 'desk'));
    rt.director.applyFromDesk(placeOp(clip), 'extend'); await idle(); await rt.pump(); await idle(); await rt.pump(); await idle();
    expect(asked[0]).toEqual([ID, ROUTE]);                                                            // the warm: bare route, no pub: and no @v
    expect(deck.held.find((h) => h.id === clip.id)?.clipRecord).toBe(rec);                             // the warm hit marked the deck dirty: held without waiting for the start
    const n = asked.length;
    have = ''; deck.end('finished', { block: 1, seconds: 8 }); await rt.pump(); await idle(); await rt.pump(); await idle();
    expect(asked.length).toBeGreaterThanOrEqual(n);
    expect(asked.every(([id, r]) => id === ID && r === ROUTE)).toBe(true);
  });
  test('T21b a clip with no cite asks with no route', async () => {
    const asked: Array<[string, string | undefined]> = [];
    resolvers.clipRecordSync = () => '';
    resolvers.clipRecord = async (id, route) => { asked.push([id, route]); return rec; };
    const clip = audio({ url: 'https://x/d1.mp3', title: 'Clip D1', show: 'Show', start: 5, end: 35 }, ID);
    rt.play(clip); await idle();
    expect(asked[0]).toEqual([ID, '']);
  });
  test('T22 a missing record is noted as clip_record_missing', async () => {
    resetTelemetryForTest();
    resolvers.clipRecordSync = () => '';
    resolvers.clipRecord = async () => '';
    rt.play(withCite(audio({ url: 'https://x/d1.mp3', title: 'Clip D1', show: 'Show', start: 5, end: 35 }, ID))); await idle();
    expect(telemetryEvents().some((e) => e.type === 'playback' && e.action === 'error' && e.reason === 'clip_record_missing')).toBe(true);
  });
  test('T22b the deck\'s clip failures are told apart', async () => {
    const cases: Array<[string, string]> = [
      ['clip fingerprint unusable', 'clip_fingerprint_unusable'],
      ['clip locate failed: not in the window', 'clip_locate_failed'],
      ['clip fetch failed: offline', 'clip_fetch_failed'],
      ['clip locate failed: head and tail disagree', 'clip_disagree'],
    ];
    for (const [reason, code] of cases) {
      resetTelemetryForTest();
      resolvers.clipRecordSync = () => rec; resolvers.clipRecord = async () => rec;
      const r = make();
      r.play(audio({ url: 'https://x/d1.mp3', title: 'Clip D1', show: 'Show', start: 5, end: 35 }, ID)); await idle();
      deck.end('failed', { reason }); await r.pump(); await idle();
      expect(telemetryEvents().some((e) => e.type === 'playback' && e.action === 'error' && e.reason === code)).toBe(true);
    }
  });
});

describe('the deck\'s time', () => {
  test('T19an end is posted with the time the deck wrote it, not the pump\'s', async () => {
    const posted: Op[] = [];
    const prt = new RadioRuntime({ deck, storage: storage(), poster: { post: async (ops) => { posted.push(...ops); return { kind: 'answered', results: [] }; }, fetchSheet: async () => undefined }, now: () => new Date('2023-11-14T07:00:00Z'), resolvers });
    prt.play(story('a', { placed_by: 'listener' })); await idle();
    deck.end('finished', { block: 1, seconds: 3 }); deck.journal[deck.journal.length - 1].at = '2023-11-14T03:00:00Z';
    await prt.pump(); await idle(); await prt.store.flushTask;
    expect(posted.find((o) => o.op === 'aired' && o.id === 'a' && o.state === 'heard')?.ended?.at).toBe('2023-11-14T03:00:00Z');
  });
});

describe('posted ops', () => {
  let posts: Op[][], outcome: PostOutcome, prt: RadioRuntime;
  const poster: Poster = { post: async (ops) => { posts.push(ops); return outcome; }, fetchSheet: async () => undefined };
  const flat = () => posts.flat().map((o) => [o.op, o.id ?? o.entry?.id, o.state ?? o.at]);
  beforeEach(() => {
    posts = []; outcome = { kind: 'answered', results: [] }; deck = new FakeDeck(); files = new Map();
    prt = new RadioRuntime({ deck, storage: storage(), poster, now: () => NOW, resolvers });
  });
  test('T14 the listener\'s placement and the phone\'s reports are posted; the desk\'s entries are not', async () => {
    prt.play(story('a', { placed_by: 'listener' })); prt.director.applyFromDesk(placeOp(story('b')), 'extend');
    await idle(); await prt.store.flushTask;
    expect(flat()[0]).toEqual(['place', 'a', 'now']);
    deck.end('finished', { block: 2, seconds: 9 }); await prt.pump(); await idle(); await prt.store.flushTask;
    const ops = posts.flat();
    expect(ops.some((o) => o.op === 'place' && o.entry?.id === 'b')).toBe(false);
    const ended = ops.find((o) => o.op === 'aired' && o.id === 'a' && o.state === 'heard');
    expect(ended?.ended).toMatchObject({ outcome: 'finished', last_block: 2 }); expect(ended?.position_seconds).toBe(9);
    expect(ops.some((o) => o.op === 'aired' && o.id === 'b' && o.state === 'on_air')).toBe(true);
    expect(new Set(ops.map((o) => o.op_id)).size).toBe(ops.length);
  });
  test('T15 a route that is not there leaves the ops pending, in order, and they go once when it answers', async () => {
    outcome = { kind: 'notYet' };
    prt.play(story('a', { placed_by: 'listener' })); await idle(); await prt.store.flushTask;
    prt.skip(); await idle(); await prt.store.flushTask;
    expect(prt.store.pending.map((o) => o.op)).toEqual(['place', 'skip']);
    outcome = { kind: 'answered', results: [] }; posts = [];
    prt.store.flush(); await prt.store.flushTask; expect(posts.length).toBe(0);            // backing off after the refusal (30 s): not posted again at once (review B1-3)
    prt.store.flush(true); await prt.store.flushTask;                                       // the wait over
    expect(posts.flat().map((o) => o.op)).toEqual(['place', 'skip']); expect(prt.store.pending).toEqual([]);
    prt.store.flush(); await prt.store.flushTask; expect(posts.length).toBe(1);
  });
  test('T16 a failed start is skipped and failed, never a choice', async () => {
    prt.play(story('a', { placed_by: 'listener' })); await idle();
    deck.end('failed', { rendered: false }); await prt.pump(); await idle(); await prt.store.flushTask;
    const o = posts.flat().find((x) => x.op === 'aired' && x.id === 'a' && x.state === 'skipped');
    expect(o?.ended?.outcome).toBe('failed');
  });
  test('T17 sign-out reports left with the old key, then nothing more is posted', async () => {
    prt.play(story('a', { placed_by: 'listener' })); await idle(); await prt.store.flushTask;
    posts = [];
    await prt.signOut(); await idle();
    const left = posts.flat().find((o) => o.op === 'aired' && o.id === 'a');
    expect(left).toMatchObject({ state: 'heard' }); expect(left?.ended?.outcome).toBe('left');
    const n = posts.length;
    prt.store.flush(); await prt.store.flushTask; expect(posts.length).toBe(n);
    expect(prt.store.pending).toEqual([]); expect(prt.store.poster).toBeUndefined();
  });
});

describe('sign-out when the route does not answer', () => {
  test('T17b a poster that never answers does not hold the sign-out, and nothing is posted under the next account', async () => {
    let posts = 0;
    const silent: Poster = { post: () => { posts++; return new Promise(() => undefined); }, fetchSheet: async () => undefined };
    const prt = new RadioRuntime({ deck, storage: storage(), poster: silent, now: () => NOW, resolvers });
    prt.play(story('a', { placed_by: 'listener' })); await idle();
    let askedTimeout = 0;
    const origSettle = prt.store.settlePending.bind(prt.store);
    prt.store.settlePending = (ms) => { askedTimeout = ms; return origSettle(Math.min(ms, 60)); };
    const t0 = Date.now(); await prt.signOut();
    expect(askedTimeout).toBe(3000);
    expect(Date.now() - t0).toBeLessThan(5000);
    expect(prt.store.pending).toEqual([]); expect(prt.store.poster).toBeUndefined(); expect(files.has('sheet')).toBe(false);
    const n = posts; prt.store.flush(); expect(posts).toBe(n);
  });
});

describe('what the pulse says is due (the pump itself is a mutation: it is not let go with the pulse)', () => {
  test('T14 the desk places entries: held list and starts are due until a pump, then nothing is', async () => {
    rt.director.open({ ...story('p-open'), kind: 'opening', placed_by: 'phone', title: 'Opening' });
    await idle(); await rt.pump(); await idle();
    expect(rt.needsWork()).toBe(false);
    rt.director.applyFromDesk(placeOp(story('d-1')), 'extend'); rt.director.applyFromDesk(placeOp(story('d-2')), 'extend');
    await rt.peek();
    expect(rt.needsWork()).toBe(true);                         // the deck holds neither: someone must enqueue them
    await rt.pump(); await rt.peek();
    expect(deck.held.map((h) => h.id)).toEqual(['d-1', 'd-2']);
    expect(rt.needsWork()).toBe(false);
  });
  test('T14b a journal line the pump has not read is work', async () => {
    rt.director.open({ ...story('p-open'), kind: 'opening', placed_by: 'phone', title: 'Opening' });
    await idle(); await rt.pump(); await idle();
    deck.end('finished'); await rt.peek();
    expect(rt.needsWork()).toBe(true);
    await rt.pump(); await rt.peek();
    expect(rt.needsWork()).toBe(false);
  });
});

// The background proof reads sound HEARD from one console line, a heartbeat that sound moved: `radio: heard <n> s of the entry on air, block <b>`. A line is written when the deck says `playing` for the entry on air, at least 10 s of the
// device clock have passed since the last line (the first at once), and the deck's position (block, whole seconds) DIFFERS from the one at the last line, in either direction (a block boundary can make seconds fall: the earlier
// blocks are an estimate). A deck that says playing while the position stands still writes nothing: that is the silence the check catches. The failure list, written first:
//  H1 an advancing position: a line at once, then one per 10 s of the clock at the soonest, the position and the block in it
//  H2 a position that stands still writes nothing however long; a paused deck writes nothing
//  H3 the line carries numbers only: no title, route or id
//  H4 a new entry on air always differs, even at the same position
//  H5 ticks of 4.9 to 5.1 s: lines are never more than 15 s apart, and never less than 10
//  H6 seconds that FALL at a block change still write a line; so does a new block at the same seconds
//  H7 a reading that is not a finite number writes nothing
describe('the sound heard, for the background proof', () => {
  const was = clock.ms;
  afterAll(() => { clock.ms = was; });
  const heardLines = async (fn: () => Promise<void>): Promise<string[]> => {
    const out: string[] = [], log = console.log;
    console.log = (...a: unknown[]) => { const s = a.join(' '); if (s.startsWith('radio: heard')) out.push(s); };
    try { await fn(); } finally { console.log = log; }
    return out;
  };
  const see = async (ms: number, seconds: number, block = 0, why: DeckWhy = 'playing') => { clock.ms = ms; deck.seconds = seconds; deck.block = block; deck.why = why; rt.seeDeck(await deck.state()); };
  const read = (l: string) => { const m = /^radio: heard (\d+) s of the entry on air, block (\d+)$/.exec(l); return m ? [Number(m[1]), Number(m[2])] : []; };
  beforeEach(async () => { rt.director.open({ ...story('p-secret-id'), kind: 'opening', placed_by: 'phone', title: 'A Secret Title' }); await idle(); });
  test('H1 an advancing position writes a line at once, then one per 10 s at the soonest', async () => {
    const lines = await heardLines(async () => { for (let k = 0; k <= 40; k++) await see(1_000_000 + k * 5000, 20 + k * 5, 3 + Math.floor(k / 4)); });
    expect(lines.length).toBe(21);                               // 0, 10, ... 200 s of the clock
    expect(lines[0]).toBe('radio: heard 20 s of the entry on air, block 3');
    expect(lines[1]).toBe('radio: heard 30 s of the entry on air, block 3');
  });
  test('H2 a still position writes nothing however long; a paused deck writes nothing', async () => {
    const lines = await heardLines(async () => { for (let k = 0; k <= 200; k++) await see(1_000_000 + k * 5000, 20, 2); await see(2_100_000, 40, 4, 'paused_listener'); });
    expect(lines.length).toBe(1);                                // the first reading only
  });
  test('H3 the line is numbers only', async () => {
    const lines = await heardLines(async () => { await see(1_000_000, 7, 1); await see(1_020_000, 27, 2); });
    expect(lines.length).toBe(2);
    for (const l of lines) { expect(l).not.toContain('p-secret-id'); expect(l).not.toContain('Secret'); expect(read(l).length).toBe(2); }
  });
  test('H4 a new entry on air always differs, even at the same position', async () => {
    const lines = await heardLines(async () => {
      await see(1_000_000, 50, 5); await see(1_020_000, 70, 7);
      rt.director.applyFromDesk(placeOp(story('d-next')), 'extend'); await rt.pump(); await idle(); deck.end('finished'); await rt.pump(); await idle(); await rt.pump(); await idle();
      await see(1_040_000, 70, 7); await see(1_060_000, 23, 2);
    });
    expect(lines.map((l) => read(l).join('/'))).toEqual(['50/5', '70/7', '70/7', '23/2']);
  });
  test('H5 ticks of 4.9 to 5.1 s: lines are 10 to 15 s apart', async () => {
    let t = 1_000_000, x = 12345;
    const lines = await heardLines(async () => {
      for (let k = 0; k < 400; k++) { x = (x * 1103515245 + 12345) % 2147483648; t += 4900 + (x % 201); await see(t, 5 * k, 0); }
    });
    expect(lines.length).toBeGreaterThan(100);
    // the clock of each line: reread from the position (5 s per tick, tick k at 5 * k): lines are whole ticks apart, 2 or 3 ticks (9.8 to 15.3 s)
    const ks = lines.map((l) => read(l)[0] / 5);
    for (let i = 1; i < ks.length; i++) expect(ks[i] - ks[i - 1]).toBeGreaterThanOrEqual(2);
    for (let i = 1; i < ks.length; i++) expect(ks[i] - ks[i - 1]).toBeLessThanOrEqual(3);
  });
  test('H6 seconds that fall at a block change still write; a new block at the same seconds too', async () => {
    const lines = await heardLines(async () => { await see(1_000_000, 100, 5); await see(1_010_000, 96, 6); await see(1_020_000, 96, 7); await see(1_030_000, 96, 7); });
    expect(lines.map((l) => read(l).join('/'))).toEqual(['100/5', '96/6', '96/7']);
  });
  test('H7 a reading that is not finite writes nothing', async () => {
    const lines = await heardLines(async () => { await see(1_000_000, Number.NaN, 1); await see(1_020_000, Number.POSITIVE_INFINITY, 2); });
    expect(lines.length).toBe(0);
  });
});

describe('podcast clip lead-in transitions', () => {
  test('a transition immediately preceding a podcast clip sets requiresPreviousHeard=false while story transitions keep true', async () => {
    const s1 = story('d-1.s0', { placed_by: 'listener' });
    const trStory = transition('d-1.s1', 'd-1.s0', 'd-1.s2');
    const s2 = story('d-1.s2');
    const trClip = transition('d-1.s3', 'd-1.s2', 'd-1.s4');
    const clip = audio({ title: 'Business Daily on EU-India', show: 'Business Daily', url: 'https://example.com/ep.mp3', start: 10, end: 95 });
    clip.id = 'd-1.s4';
    clip.kind = 'clip';
    clip.text = 'From Business Daily, the EU envoy on the trade talks.';
    rt.play(s1);
    for (const e of [trStory, s2, trClip, clip]) rt.director.applyFromDesk(placeOp(e), 'extend');
    await idle(); await rt.pump(); await idle();
    const heldById = new Map(deck.held.map((it) => [it.id, it]));
    expect(heldById.get('d-1.s1')?.requiresPreviousHeard).toBe(true);
    expect(heldById.get('d-1.s3')?.requiresPreviousHeard).toBe(false);
    expect(heldById.get('d-1.s4')?.kind).toBe('audio');
  });
});


// ---- W: the relaunch after a pause, and the welcome-back line

describe('autoplay on launch and the welcome-back line', () => {
  const NOW_MS = NOW.getTime();
  const MIN = 60_000;
  const placeStore = (): Storage => ({ read: async () => files.get('place'), write: async (t) => { files.set('place', t); }, remove: async () => { files.delete('place'); } });
  const launchOn = (d: FakeDeck, nowMs = NOW_MS): RadioRuntime => new RadioRuntime({ deck: d, storage: storage(), place: placeStore(), now: () => new Date(nowMs), resolvers, native: { facts: async () => facts } });
  const welcomeIn = (d: FakeDeck): DeckItem | undefined => d.played.find((i) => i.id.startsWith('welcome-back-'));
  /** A podcast clip on air with two stories (and the transitions the desk puts between) after it, written to the sheet's file by a first launch. */
  const sheetWithClip = async (): Promise<string> => {
    const clip = audio({ title: 'EU-India talks', show: 'Business Daily', url: 'https://example.com/ep.mp3', start: 10, end: 900 }, 'clip-1');
    rt.play(clip);
    for (const e of [transition('tr1', clip.id, 's1'), story('s1', { title: 'Fed holds rates' }), transition('tr2', 's1', 's2'), story('s2', { title: 'Chip stocks rally' })]) rt.director.applyFromDesk(placeOp(e), 'extend');
    await idle(); await rt.pump(); await idle();
    return clip.id;
  };
  const savePlace = (p: ListenPlace) => files.set('place', encodePlace(p));
  const placeOf = (id: string, o: Partial<ListenPlace> = {}): ListenPlace => ({ id, seconds: 125, para: 0, digest: '', paused: true, ...o });

  test('W1 a pause of two minutes is kept: nothing plays and no welcome-back line; a pause with no time is kept too', async () => {
    const id = await sheetWithClip();
    for (const p of [placeOf(id, { pausedAt: NOW_MS - 2 * MIN }), placeOf(id, { pausedAt: NOW_MS - AUTOPLAY_AFTER_PAUSE_MS + 1 }), placeOf(id)]) {
      savePlace(p);
      const d = new FakeDeck(); const b = launchOn(d);
      await b.restore(); await idle(); await b.pump(); await idle();
      expect(d.played).toEqual([]); expect(b.parked).toBe(id); expect(b.store.onAir()?.id).toBe(id);
      expect(b.view()).toMatchObject({ onAir: true, playing: false, paused: true });
    }
  });

  test('W2 a pause of six minutes plays on: the welcome-back line first (the show, then the two stories), then the clip three seconds back; nothing is posted for the line', async () => {
    const id = await sheetWithClip();
    savePlace(placeOf(id, { pausedAt: NOW_MS - 6 * MIN }));
    const d = new FakeDeck(); const b = launchOn(d);
    await b.restore(); await idle(); await b.pump(); await idle();
    const pending = b.store.pending.length;                                        // what the first launch left to post, restored from the sheet's file
    expect(b.parked).toBeUndefined();
    expect(d.played.map((i) => i.id)).toEqual(['welcome-back-' + id]);
    const w = d.played[0];
    expect(w).toMatchObject({ kind: 'speech', segment: 'opening', requiresPreviousHeard: false });
    expect(w.paragraphs).toMatch(/^Good (morning|afternoon|evening), picking up with Business Daily — and after that, Fed holds rates and Chip stocks rally\.$/);
    expect(d.held.map((i) => i.id)[0]).toBe(id);                                   // the clip is held right behind the line: it rolls in with no gap
    expect(d.held[0]).toMatchObject({ kind: 'audio', url: 'https://example.com/ep.mp3', seconds: 122 });
    expect(b.store.onAir()?.id).toBe(id);
    d.end(); await b.pump(); await idle();                                         // the line is heard; the deck plays on into the clip
    expect(d.item).toBe(id); expect(b.store.onAir()?.id).toBe(id); expect(b.store.entry(id)?.ended).toBeUndefined();
    expect(b.store.entry('welcome-back-' + id)).toBeUndefined();
    expect(b.store.pending.length).toBe(pending);                                  // no op for the line, none for the clip
    expect(JSON.stringify(b.store.pending)).not.toContain('welcome-back');
    expect(d.held.map((i) => i.id)).toEqual(['tr1', 's1', 'tr2', 's2']);          // and what follows is held behind the clip again
  });

  test('W2 a place backs audio up three seconds only past five seconds', async () => {
    const id = await sheetWithClip();
    for (const [seconds, want] of [[4, 4], [5, 5], [6, 3], [125, 122]] as const) {
      savePlace(placeOf(id, { paused: false, seconds }));
      const d = new FakeDeck(); const b = launchOn(d);
      await b.restore(); await idle();
      expect((d.held[0] ?? d.played.find((i) => i.id === id))?.seconds).toBe(want);
    }
  });

  test('W3 skipping during the welcome-back line goes on into the clip, which is never skipped', async () => {
    const id = await sheetWithClip();
    savePlace(placeOf(id, { pausedAt: NOW_MS - 7 * MIN }));
    const d = new FakeDeck(); const b = launchOn(d);
    await b.restore(); await idle(); await b.pump(); await idle();
    expect(welcomeIn(d)).toBeDefined();
    b.skip(); await idle(); await b.pump(); await idle();
    expect(d.item).toBe(id); expect(d.played.at(-1)).toMatchObject({ id, kind: 'audio', seconds: 122 });
    expect(b.store.onAir()?.id).toBe(id); expect(b.store.entry(id)?.ended).toBeUndefined(); expect(b.store.entry(id)?.state).not.toBe('skipped');
    expect(JSON.stringify(b.store.pending)).not.toContain('"skip"');
  });

  test('W3 the lock screen\'s next during the welcome-back line goes on into the clip, which is never skipped', async () => {
    const id = await sheetWithClip();
    savePlace(placeOf(id, { pausedAt: NOW_MS - 7 * MIN }));
    const d = new FakeDeck(); const b = launchOn(d);
    await b.restore(); await idle(); await b.pump(); await idle();
    d.remoteNext(); await b.pump(); await idle();
    expect(d.item).toBe(id);
    expect(b.store.onAir()?.id).toBe(id); expect(b.store.entry(id)?.ended).toBeUndefined();
    expect(JSON.stringify(b.store.pending)).not.toContain('"skip"');
  });

  test('W3 a pump while the line plays does not start the clip over it', async () => {
    const id = await sheetWithClip();
    savePlace(placeOf(id, { pausedAt: NOW_MS - 7 * MIN }));
    const d = new FakeDeck(); const b = launchOn(d);
    await b.restore(); await idle();
    for (let i = 0; i < 6; i++) { await b.pump(); await b.replayOnAir(); await idle(); }
    expect(d.played.map((i) => i.id)).toEqual(['welcome-back-' + id]);
    expect(b.needsWork()).toBe(false);
  });

  test('W4 a deck already sounding the entry on air is not interrupted by a welcome-back line', async () => {
    const id = await sheetWithClip();                                              // the first launch's deck is still playing the clip: the audio outlived the process
    savePlace(placeOf(id, { paused: false, seconds: 30 }));
    expect(deck.item).toBe(id); expect(deck.why).toBe('playing');
    const before = deck.played.length;
    const b = launchOn(deck);
    await b.restore(); await idle(); await b.pump(); await idle();
    expect(deck.played.length).toBe(before); expect(welcomeIn(deck)).toBeUndefined(); expect(deck.item).toBe(id);
    expect(b.parked).toBeUndefined();
  });

  test('W5 an opening or a transition on air is not introduced again', async () => {
    rt.director.open({ ...story('p-open'), kind: 'opening', placed_by: 'phone', title: 'Opening' });
    await idle();
    let d = new FakeDeck(); let b = launchOn(d);
    await b.restore(); await idle(); await b.pump(); await idle();
    expect(d.played.map((i) => i.id)).toEqual(['p-open']);
    files.delete('sheet');
    rt = make(); rt.play({ ...transition('tr-now', 'a', 'b'), placed_by: 'listener' }); await idle();
    d = new FakeDeck(); b = launchOn(d);
    await b.restore(); await idle(); await b.pump(); await idle();
    expect(d.played.map((i) => i.id)).toEqual(['tr-now']);
  });

  test('W6 a lock-screen pause the deck journalled is kept while young and let go of at five minutes', async () => {
    const id = await sheetWithClip();
    savePlace(placeOf(id, { paused: false }));
    const pausedAgo = (ms: number): FakeDeck => {
      const d = new FakeDeck(); d.seq = 1;
      d.journal.push({ seq: 1, type: 'remote', item: id, at: new Date(NOW_MS - ms).toISOString(), block: 0, seconds: 0, final: 0, rendered: false, end: '', command: 'pause', reason: '' });
      return d;
    };
    let d = pausedAgo(1 * MIN); let b = launchOn(d);
    await b.restore(); await idle();
    expect(d.played).toEqual([]); expect(b.parked).toBe(id);
    d = pausedAgo(9 * MIN); b = launchOn(d);
    await b.restore(); await idle(); await b.pump(); await idle();
    expect(b.parked).toBeUndefined(); expect(d.played.map((i) => i.id)).toEqual(['welcome-back-' + id]);
  });

  test('W7 the pause is stamped on the listener\'s pause, kept while it stands and cleared on Play', async () => {
    const id = await sheetWithClip();
    let t = NOW_MS;
    const mk = (d: FakeDeck): RadioRuntime => new RadioRuntime({ deck: d, storage: storage(), place: placeStore(), now: () => new Date(t), resolvers, native: { facts: async () => facts } });
    savePlace(placeOf(id, { pausedAt: NOW_MS - 2 * MIN }));
    const p = mk(new FakeDeck()); await p.restore(); await idle(); await p.pump();
    t = NOW_MS + 3 * MIN;
    expect(p.parked).toBe(id);
    expect(p.listenPlace()).toMatchObject({ id, paused: true, pausedAt: NOW_MS - 2 * MIN });   // the stamp of the first pause stands: it is not moved to the later clock
    expect(p.placeDue()).toBe(false);                                                // so a standing pause writes nothing more
    files.delete('place'); files.delete('sheet');
    const q = mk(new FakeDeck()); q.markRestored();
    q.play(story('q1', { placed_by: 'listener' })); await idle(); await q.pump(); await idle();
    expect(q.listenPlace()).toMatchObject({ id: 'q1', paused: false }); expect(q.listenPlace().pausedAt).toBeUndefined();
    expect(await q.toggle()).toBe('paused'); await q.peek();
    expect(q.listenPlace()).toMatchObject({ paused: true, pausedAt: t });
    await q.savePlace(); expect(decodePlace(files.get('place'))).toMatchObject({ id: 'q1', paused: true, pausedAt: t });
    const stamped = t; t += 20 * MIN; await q.peek();
    expect(q.listenPlace().pausedAt).toBe(stamped);                                  // as stamped, not the later clock
    expect(await q.toggle()).toBe('resumed'); await q.peek();
    expect(q.listenPlace().pausedAt).toBeUndefined(); expect(q.listenPlace().paused).toBe(false);
    await q.savePlace(); expect(decodePlace(files.get('place'))?.pausedAt).toBeUndefined();
  });

  test('W9 a fresh pause before savePlace flushes stamps now, never the stale savedPlace.pausedAt', async () => {
    const id = await sheetWithClip();
    let t = NOW_MS;
    const mk = (d: FakeDeck): RadioRuntime => new RadioRuntime({ deck: d, storage: storage(), place: placeStore(), now: () => new Date(t), resolvers, native: { facts: async () => facts } });
    // Case A: stale pause (>= 5 min) autoplays on launch; listener pauses immediately during welcome-back BEFORE savePlace has flushed the unpaused place.
    const staleAt = NOW_MS - 10 * MIN;
    savePlace(placeOf(id, { paused: true, pausedAt: staleAt }));
    const d1 = new FakeDeck();
    const r1 = mk(d1); await r1.restore(); await idle(); await r1.pump(); await idle();
    expect(d1.item).toBe('welcome-back-' + id);
    t = NOW_MS + 5_000;
    expect(await r1.toggle()).toBe('paused'); await r1.peek();
    expect(r1.listenPlace()).toMatchObject({ id, paused: true, pausedAt: t });       // fresh pause stamp, NEVER staleAt
    expect(r1.placeDue()).toBe(true);
    // Case B: young parked pause -> listener presses Play -> pauses again BEFORE savePlace writes the unpaused file.
    t = NOW_MS;
    const youngAt = NOW_MS - 2 * MIN;
    savePlace(placeOf(id, { paused: true, pausedAt: youngAt }));
    const d2 = new FakeDeck();
    const r2 = mk(d2); await r2.restore(); await idle(); await r2.pump();
    expect(r2.parked).toBe(id);
    t = NOW_MS + 10_000;
    expect(await r2.toggle()).toBe('resumed'); await idle();
    expect(r2.listenPlace().paused).toBe(false);
    // Notice we do NOT call savePlace() here: savedPlace in memory still has paused: true, pausedAt: youngAt.
    t = NOW_MS + 20_000;
    expect(await r2.toggle()).toBe('paused'); await r2.peek();
    expect(r2.listenPlace()).toMatchObject({ id, paused: true, pausedAt: t });       // fresh pause stamp, NOT youngAt
    expect(r2.placeDue()).toBe(true);
  });

  test('W10 a pause journalled on welcome-back-<id> survives relaunch under the five-minute rule; skip during welcome trims duplicate held item', async () => {
    const id = await sheetWithClip();
    savePlace(placeOf(id, { paused: false }));
    const welcomePauseDeck = (agoMs: number): FakeDeck => {
      const d = new FakeDeck(); d.seq = 1;
      d.journal.push({ seq: 1, type: 'remote', item: 'welcome-back-' + id, at: new Date(NOW_MS - agoMs).toISOString(), block: 0, seconds: 0, final: 0, rendered: false, end: '', command: 'pause', reason: '' });
      return d;
    };
    let d = welcomePauseDeck(1 * MIN); let b = launchOn(d);
    await b.restore(); await idle();
    expect(d.played).toEqual([]); expect(b.parked).toBe(id);
    expect(b.listenPlace()).toMatchObject({ id, paused: true, pausedAt: NOW_MS - 1 * MIN });
    d = welcomePauseDeck(8 * MIN); b = launchOn(d);
    await b.restore(); await idle(); await b.pump(); await idle();
    expect(b.parked).toBeUndefined(); expect(d.played.map((i) => i.id)).toEqual(['welcome-back-' + id]);
    // Skip during welcome-back immediately removes the duplicate held entry without waiting for a later pump.
    b.skip(); await idle();
    expect(d.item).toBe(id);
    expect(d.held.some((h) => h.id === id)).toBe(false);
  });

  test('W11 remote play + remote pause in one unread journal batch replaces pauseStamp with the new pause time', async () => {
    const id = await sheetWithClip();
    const t1 = NOW_MS - 10 * MIN, t2 = NOW_MS - 30_000;
    let t = t1;
    const d = new FakeDeck();
    const r = new RadioRuntime({ deck: d, storage: storage(), place: placeStore(), now: () => new Date(t), resolvers, native: { facts: async () => facts } });
    savePlace(placeOf(id, { paused: false }));
    await r.restore(); await idle(); await r.pump(); await idle();
    // Skip welcome-back into the clip, then pause at t1 and persist.
    r.skip(); await idle(); await r.pump(); await idle();
    expect(await r.toggle()).toBe('paused'); await r.peek();
    expect(r.listenPlace()).toMatchObject({ id, paused: true, pausedAt: t1 });
    await r.savePlace();
    // While shared code is frozen, lock screen journals play then pause at t2 in one unread batch.
    t = NOW_MS;
    d.seq += 1; d.journal.push({ seq: d.seq, type: 'remote', item: id, at: new Date(t2 - 5_000).toISOString(), block: 0, seconds: 0, final: 0, rendered: false, end: '', command: 'play', reason: '' });
    d.seq += 1; d.journal.push({ seq: d.seq, type: 'remote', item: id, at: new Date(t2).toISOString(), block: 0, seconds: 0, final: 0, rendered: false, end: '', command: 'pause', reason: '' });
    d.why = 'paused_listener';
    await r.pump(); await idle();
    expect(r.listenPlace()).toMatchObject({ id, paused: true, pausedAt: t2 });
    expect(r.placeDue()).toBe(true);
  });
});

describe('the welcome-back line', () => {
  const at = (h: number): Date => new Date(2026, 11, 18, h, 30, 0);
  const clip = audio({ title: 'EU-India talks', show: 'Business Daily', url: 'https://example.com/ep.mp3', start: 10, end: 90 }, 'clip-1');
  const ep = audio({ title: 'Long Episode', show: '', url: 'https://example.com/e.mp3' });
  test('W8 the time of day, the podcast or title, at most two stories after it', () => {
    expect(buildWelcomeBackLine(clip, [story('a', { title: 'Fed holds rates' })], at(9))).toBe('Good morning, picking up with Business Daily — and after that, Fed holds rates.');
    expect(buildWelcomeBackLine(clip, [story('a', { title: 'One' }), story('b', { title: 'Two' }), story('c', { title: 'Three' })], at(13))).toBe('Good afternoon, picking up with Business Daily — and after that, One and Two.');
    expect(buildWelcomeBackLine(ep, [], at(19))).toBe('Good evening, picking up with Long Episode.');
    expect(buildWelcomeBackLine(story('x', { title: 'Fed holds rates' }), [story('y', { title: 'Next one' })], at(0))).toBe('Good morning, picking up with Fed holds rates — and after that, Next one.');
    expect(buildWelcomeBackLine(story('x', { title: 'Fed holds rates' }), [], at(12))).toBe('Good afternoon, picking up with Fed holds rates.');
    expect(buildWelcomeBackLine(story('x', { title: 'Late' }), [], at(18))).toMatch(/^Good evening/);
    expect(buildWelcomeBackLine(story('x', { title: 'Early' }), [], at(11))).toMatch(/^Good morning/);
  });
  test('W8 transitions are not named; titles are trimmed and never an address or an id', () => {
    const t = transition('tr', 'a', 'b');
    const line = buildWelcomeBackLine(story('x', { title: '  Fed   holds\nrates.  ' }), [t, story('y', { title: 'https://x.example/a?b=1' }), story('z', { title: 'p-0123456789abcdef' }), story('w', { title: 'Real one!' })], at(9));
    expect(line).toBe('Good morning, picking up with Fed holds rates — and after that, Real one.');
    expect(line).not.toMatch(/https?:|p-0123|pub:|rs:|clip:/);
    const long = buildWelcomeBackLine(story('x', { title: 'word '.repeat(60) }), [], at(9));
    expect(long.length).toBeLessThan(120);
  });
  test('W8 an opening or a transition gets no line', () => {
    expect(buildWelcomeBackLine({ ...story('o'), kind: 'opening' }, [story('a')], at(9))).toBe('');
    expect(buildWelcomeBackLine(transition('t', 'a', 'b'), [story('a')], at(9))).toBe('');
  });
});

describe('shared voice selection for the native deck (voice-choice.ts)', () => {
  const compact = ['heart', 'miles', 'maeve', 'hadley'];
  test('auto rotates the compact cast per unique entry id and never repeats adjacent voices', async () => {
    facts.voiceCompact = true; facts.voiceAvailable = compact;
    rt.play(story('a', { placed_by: 'listener' }));
    for (const id of ['b', 'c', 'd']) rt.director.applyFromDesk(placeOp(story(id)), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(deck.played[0].voice).toBe('heart');
    expect(deck.held.map((h) => h.id)).toEqual(['b', 'c', 'd']);
    expect(deck.held.map((h) => h.voice)).toEqual(['miles', 'maeve', 'hadley']);
    expect(new Set(deck.held.map((h) => h.id)).size).toBe(deck.held.length);
  });

  test('remembered item voice wins on repeat and the map is bounded', async () => {
    facts.voiceCompact = true; facts.voiceAvailable = compact;
    const choose = (id: string): string => (rt as unknown as { withVoice(i: DeckItem): DeckItem }).withVoice(deckItem({ id, kind: 'speech', paragraphs: 'Words.', segment: 'story' })).voice;
    expect(choose('a')).toBe('heart');
    expect(choose('b')).toBe('miles');
    expect(choose('c')).toBe('maeve');
    expect(choose('a')).toBe('heart');
    const map = (rt as unknown as { itemVoices: Map<string, string> }).itemVoices;
    for (let i = 0; i < 300; i++) choose('item-' + i);
    expect(map.size).toBe(256);
  });

  test('an explicit pin wins for every item; an unavailable pin falls back to auto rotation', async () => {
    facts.voiceCompact = true; facts.voiceAvailable = compact; facts.voicePreference = 'maeve';
    rt.play(story('a', { placed_by: 'listener' }));
    rt.director.applyFromDesk(placeOp(story('b')), 'extend');
    await idle(); await rt.pump(); await idle();
    expect([deck.played[0].voice, ...deck.held.map((h) => h.voice)]).toEqual(['maeve', 'maeve']);

    deck = new FakeDeck(); files = new Map();
    facts.voicePreference = 'edwin';
    const rt2 = make();
    rt2.play(story('a2', { placed_by: 'listener' }));
    await idle();
    expect(deck.played[0].voice).toBe('heart');
  });

  test('a fresh runtime after wipe resets rotation to Heart', async () => {
    facts.voiceCompact = true; facts.voiceAvailable = compact;
    rt.play(story('a', { placed_by: 'listener' }));
    await idle();
    rt.play(story('b', { placed_by: 'listener' }));
    await idle();
    expect(deck.played.map((p) => p.voice)).toEqual(['heart', 'miles']);
    deck = new FakeDeck(); files = new Map();
    const fresh = make();
    fresh.play(story('a', { placed_by: 'listener' }));
    await idle();
    expect(deck.played[0].voice).toBe('heart');
  });
});

describe('voice pin and availability changes invalidate the native held queue', () => {
  const compact = ['heart', 'miles', 'maeve', 'hadley'];
  async function startHeld(): Promise<void> {
    facts.voiceCompact = true; facts.voiceAvailable = compact;
    rt.play(story('a', { placed_by: 'listener' }));
    for (const id of ['b', 'c']) rt.director.applyFromDesk(placeOp(story(id)), 'extend');
    await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.id)).toEqual(['b', 'c']);
    expect(deck.held.map((h) => h.voice)).toEqual(['miles', 'maeve']);
  }
  test('a new pin arriving during enqueue survives completion of the earlier sync', async () => {
    await startHeld();
    const enqueue = deck.enqueue.bind(deck);
    let changed = false;
    deck.enqueue = async (item, at) => {
      if (!changed) { changed = true; facts.voicePreference = 'heart'; rt.useFacts({ ...facts }); }
      return enqueue(item, at);
    };
    facts.voicePreference = 'hadley'; rt.useFacts({ ...facts });
    await rt.pump(); await idle();
    expect(changed).toBe(true);
    expect(rt.needsWork()).toBe(true);
    await rt.pump(); await idle();
    expect(deck.held.map(h => h.voice)).toEqual(['heart', 'heart']);
  });
  test('reuse after sign-out starts rotation from scratch even for a known item', async () => {
    await startHeld();
    await rt.signOut();
    rt.useFacts({ ...facts });
    rt.play(story('b', { placed_by: 'listener' }));
    await idle();
    expect(deck.played.at(-1)?.voice).toBe('heart');
  });
  test('a pin change re-sends the held items with the pinned voice', async () => {
    await startHeld();
    facts.voicePreference = 'hadley'; rt.useFacts({ ...facts });
    expect(rt.needsWork()).toBe(true);
    await rt.pump(); await idle();
    expect(deck.held.map((h) => [h.id, h.voice])).toEqual([['b', 'hadley'], ['c', 'hadley']]);
  });
  test('availability changes re-send the held items and explicit empty availability means no voice', async () => {
    await startHeld();
    facts.voiceAvailable = ['heart']; rt.useFacts({ ...facts });
    expect(rt.needsWork()).toBe(true);
    await rt.pump(); await idle();
    expect(deck.held.map((h) => h.voice)).toEqual(['heart', 'heart']);
    facts.voiceAvailable = []; rt.useFacts({ ...facts });
    expect(rt.needsWork()).toBe(true);
    await rt.pump(); await idle();
    expect(deck.held.map((h) => h.voice)).toEqual(['', ''], 'an explicit empty installed-cast list never falls back to Heart');
    facts.voiceAvailable = compact; rt.useFacts({ ...facts });
    expect(rt.needsWork()).toBe(true);
    await rt.pump(); await idle();
    expect(deck.held.map((h) => h.voice)).toEqual(['heart', 'heart']);
  });
});
