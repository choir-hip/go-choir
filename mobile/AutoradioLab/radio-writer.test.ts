// The desk's writer under bun test (radio-writer.ts). The failure list, written first:
//  W1 the candidates are the front's stories, the paper's weight first, at most 40, each with a title and a dek; a route with a space, `@` or `#`, or no dek, is left out; told routes are skipped on an extend; text only on the first ten, cut at a paragraph.
//  W2 the request carries the cause, the ahead titles (at most 20, cut), the edition text and the candidates; a server that refuses `ahead_titles` (400) is asked once more without it.
//  W3 an `open` ask places the desk's entries at the end of the sheet; the answer's segments become entries (an opening, stories) and the desk's ops are not posted back.
//  W4 `extend` is asked when fewer than two playable entries are ahead or the spoken time is short, one ask at a time, and not again while the entry it found nothing for is on air.
//  W5 a desk that fails says so once in words (signed out, unreachable) and leaves the sheet as it is; the writer fills from the phone's own stories when fewer than two are ahead.
//  W6 an answer that arrives after a sign-out (stop) is dropped whole.
//  W7 the phone's opening is a greeting by the hour, the first story with its dek once, at most two more headlines; with none it says it has no front page yet.
import { beforeEach, describe, expect, test } from 'bun:test';
import { Writer, ASK_DEADLINE_MS, DRY_FLOOR_MS, FRONT_CHECK_MS, fromFront, shapeText, candidateBody, requestBody, phoneOpening, clipBody, clipsByRoute, type WriterDeps } from './radio-writer.ts';
import { parseClips, type Clip } from './clips.ts';
import { kindLabel } from './radio-model.ts';
import { readFileSync } from 'node:fs';
import { RadioRuntime } from './radio-runtime.ts';
import type { DeckPort, DeckState } from './deck.ts';
import type { Entry } from './runsheet-model.ts';

const NOW = new Date('2023-11-14T22:00:00Z');
const row = (route: string, o: Record<string, unknown> = {}) => ({ route, title: `Title ${route}`, dek: `Dek of ${route}.`, importance: 5, sources: 3, version_count: 2, updated_at: '2023-11-14T20:00:00Z', ...o });
const front = (rows: unknown[]) => ({ stories: rows });
const EMPTY: DeckState = { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] };
const deck: DeckPort = { state: async () => EMPTY, play: async () => EMPTY, enqueue: async () => EMPTY, act: async () => EMPTY, ack: async () => EMPTY, wipe: async () => EMPTY };
const seg = (o: Record<string, unknown>) => 'event: segment\ndata: ' + JSON.stringify({ stretch_id: 'st-1', ...o }) + '\n\n';
const answer = (...segs: string[]) => segs.join('') + 'event: done\ndata: {"stretch_id":"st-1"}\n\n';

let skewMs = 0; let frontCalls = 0; let editionText = 'topics: harbours';                                                                  // the device's clock moving on (the deadline test)
let rt: RadioRuntime, w: Writer, bodies: Record<string, unknown>[], reply: () => Promise<string>, fr: unknown, gen: number, fill: Entry[];
const settle = async () => { await w.settle(); await new Promise((r) => setTimeout(r, 0)); await w.settle(); };
beforeEach(() => {
  rt = new RadioRuntime({ deck, now: () => NOW });
  bodies = []; gen = 1; fill = []; skewMs = 0; frontCalls = 0; editionText = 'topics: harbours';
  fr = front([row('/pub/a'), row('/pub/b'), row('/pub/c')]);
  reply = async () => answer(seg({ segment_id: 'st-1/0', kind: 'ident', text: 'Hello.' }), seg({ segment_id: 'st-1/1', kind: 'story', title: 'A', text: 'Story A words.', cites: [{ ref: 'pub:/pub/a@v2', role: 'subject', label: 'A' }] }));
  const d: WriterDeps = {
    rt, front: async () => { frontCalls += 1; return fr; }, texts: async (routes) => Object.fromEntries(routes.map((r) => [r, [`Para one of ${r}.`, 'Para two.']])),
    takes: async () => ({ takes: [], kept: { ids: [], handle: '', muted: [] } }), edition: async () => editionText,
    post: async (b) => { bodies.push(b); return reply(); }, now: () => new Date(NOW.getTime() + skewMs), tz: () => 'UTC', requestId: () => 'radio-test', generation: () => gen, offlineFill: () => fill,
  };
  w = new Writer(d);
});

describe('the candidates', () => {
  test('W1 freshness first, bounded, valid routes, told routes skipped, text on the first ten', () => {
    const rows = [row('/pub/low', { importance: 1 }), row('/pub/high', { importance: 10 }), row('/pub/has space'), row('/pub/at@v1'), row('/pub/nodek', { dek: '' }), row('/pub/high')];
    const c = fromFront(front(rows), NOW.getTime());
    expect(c.map((x) => x.route)).toEqual(['/pub/high', '/pub/low']);
    expect(c[0]).toMatchObject({ version: 2, title: 'Title /pub/high' });
    expect(fromFront(front(rows), NOW.getTime(), new Set(['/pub/high'])).map((x) => x.route)).toEqual(['/pub/low']);
    expect(fromFront(front(rows), NOW.getTime(), new Set(), ['/pub/low', '/pub/high', '/pub/low']).map((x) => x.route)).toEqual(['/pub/low', '/pub/high']);
    const many = fromFront(front(Array.from({ length: 60 }, (_, i) => row(`/pub/s${i}`))), NOW.getTime());
    expect(many.length).toBe(40);
    const body = candidateBody(many, Object.fromEntries(many.map((m) => [m.route, ['Words.']])), []);
    expect(body.slice(0, 10).every((b) => b.text === 'Words.')).toBe(true); expect(body[10].text).toBeUndefined();
    expect((body[0] as { updated_at?: string }).updated_at).toBe('2023-11-14T20:00:00.000Z');
  });
  test('W1 old stories, however many sources, do not crowd out fresh news; the age travels with each candidate', () => {
    const rows = [
      row('/pub/old-rich', { source_count: 126, importance: 10, updated_at: '2023-11-12T20:00:00Z' }),
      row('/pub/new', { source_count: 1, importance: 1, updated_at: '2023-11-14T21:00:00Z' }),
      row('/pub/marked', { source_count: 5, promo: true, updated_at: '2023-11-14T21:30:00Z' }),
    ];
    const c = fromFront(front(rows), NOW.getTime());
    expect(c.map((x) => x.route)).toEqual(['/pub/marked', '/pub/new', '/pub/old-rich']);
    const body = candidateBody(c, {}, []);
    expect((body[0] as { updated_at?: string }).updated_at).toBe('2023-11-14T21:30:00.000Z');
    expect((body[1] as { updated_at?: string }).updated_at).toBe('2023-11-14T21:00:00.000Z');
  });
  test('W1 text is cut at a paragraph that fits in 8 KB', () => {
    const p = 'x'.repeat(3000);
    expect(shapeText([p, p, p])?.length).toBe(6002);
    expect(shapeText(['y'.repeat(9000)])?.length).toBe(8192);
    expect(shapeText(['  ', ''])).toBeUndefined();
  });
});

describe('the request', () => {
  test('W2 cause, ahead titles, edition and candidates; a 400 about ahead_titles is asked once more without them', async () => {
    const b = requestBody('extend', [{ route: '/pub/a' }], ['One', 'x'.repeat(400), ''], 'topics', NOW, 'UTC', 'r1');
    expect(b).toMatchObject({ request_id: 'r1', cause: 'extend', tz: 'UTC', local_time: '2023-11-14T22:00:00Z', edition_text: 'topics' });
    expect((b.ahead_titles as string[]).length).toBe(2); expect((b.ahead_titles as string[])[1].length).toBe(300);
    rt.store.place({ id: 'a', kind: 'story', placed_by: 'desk', state: 'ahead', title: 'Ahead one', text: 'W.', est_seconds: 5, revision: 0 }, 'end');
    let n = 0;
    reply = async () => { n += 1; if (n === 1) throw Object.assign(new Error('400'), { status: 400 }); return answer(seg({ segment_id: 's/0', kind: 'story', title: 'S', text: 'Words.' })); };
    w.open(); await settle();
    expect(bodies.length).toBeGreaterThanOrEqual(2); expect(bodies[0].ahead_titles).toEqual(['Ahead one']); expect(bodies[1].ahead_titles).toBeUndefined();
    expect(bodies[0].candidates).toBeDefined();
  });
});

describe('placing', () => {
  test('W3 an open ask places the desk\'s entries at the end, not posted back', async () => {
    w.open(); await settle();
    const ids = rt.store.sheet.entries.map((e) => e.kind);
    expect(ids).toContain('opening'); expect(ids).toContain('story');
    expect(rt.store.pending.length).toBe(0);
    expect(rt.store.ahead().find((e) => e.kind === 'story')?.cites?.[0].ref).toBe('pub:/pub/a@v2');
  });
  test('W4 extend is asked while little is ahead, one at a time, and stops when the desk has nothing new', async () => {
    rt.store.place({ id: 'on', kind: 'story', placed_by: 'desk', state: 'ahead', title: 'On', text: 'W.', est_seconds: 5, revision: 0 }, 'end');
    rt.director.advanceIfIdle();                                                    // 'on' is on air
    let n = 0;
    reply = async () => { n += 1; return n === 1 ? answer(seg({ segment_id: 'e/0', kind: 'story', title: 'E0', text: 'Words zero.' })) : answer(seg({ segment_id: 'e/0', kind: 'story', title: 'E0', text: 'Words zero.' })); };
    w.openAhead(); await settle();
    w.checkAhead(); await settle();                                                 // the pulse says write again and the next radioWrite asks: an ask never starts another from its own tail (W8)
    expect(w.asks.every((c) => c === 'extend')).toBe(true); expect(n).toBe(2);        // the first added one; the repeat added nothing and the writer is quiet
    const asked = w.asks.length;
    w.checkAhead(); await settle();
    expect(w.asks.length).toBe(asked);                                              // not asked again with the same entry on air
    expect(w.dry).toBe(true);
  });
  test('W5 a desk that fails says so once and the sheet is left alone; the phone\'s own stories fill in', async () => {
    reply = async () => { throw Object.assign(new Error('x'), { kind: 'transport' }); };
    fill = [{ id: 'l-1', kind: 'page', placed_by: 'phone', state: 'ahead', title: 'Held story', est_seconds: 30, revision: 0, source: { ref: 'pub:/pub/h', label: 'Held story' } } as Entry];
    w.open(); await settle();
    expect(w.notice).toBe("The desk can't be reached right now.");
    expect(rt.view().notice).toBe("The desk can't be reached right now.");
    expect(rt.store.ahead().map((e) => e.id)).toEqual(['l-1']);
  });
  test('W5 preserve two queued stories and refill from cache on desk failure', async () => {
    reply = async () => { throw Object.assign(new Error('offline'), { kind: 'transport' }); };
    const page = (n: number): Entry => ({ id: 'p-'+n, kind:'page', placed_by:'phone', state:'ahead', title:'Page '+n, est_seconds:180, revision:0, source:{ref:'pub:/pub/'+n,label:'Page '+n} });
    for (const n of [1,2]) rt.store.place(page(n), 'end');
    fill = [page(3),page(4),page(5),page(6),page(7)];
    w.openAhead(); await settle();
    expect(rt.store.ahead().map(e => e.id)).toEqual(['p-1','p-2','p-3','p-4','p-5','p-6','p-7']);
  });
  test('W5 a front with nothing to tell is no failure the listener hears about', async () => {
    fr = front([]);
    w.openAhead(); await settle();
    expect(w.notice).toBe(''); expect(bodies.length).toBe(0);
  });
  test('W6 an answer after a sign-out is dropped whole', async () => {
    let release: (s: string) => void = () => undefined;
    reply = () => new Promise((r) => { release = r; });
    w.open(); await new Promise((r) => setTimeout(r, 0));
    w.stop(); gen = 2;
    release(answer(seg({ segment_id: 's/0', kind: 'story', title: 'Late', text: 'Late words.' })));
    await settle();
    expect(rt.store.sheet.entries).toEqual([]);
  });
});

describe('the phone\'s opening', () => {
  test('W7 greeting by the hour, the first story with its dek once, two more headlines', () => {
    const lines = [{ title: 'Harbour strike ends', dek: 'Dock workers voted on Tuesday. The union says talks resume Monday.' }, { title: 'Tram fares change' }, { title: 'Library opens late.' }, { title: 'Fourth' }];
    const e = phoneOpening(lines, NOW, 0, 'p-open');
    expect(e).toMatchObject({ id: 'p-open', kind: 'opening', placed_by: 'phone', title: 'Opening' });
    expect(e.text).toBe("Good evening. This is Autoradio. From the paper's front page: Harbour strike ends. Dock workers voted on Tuesday. Also: Tram fares change; and Library opens late.");
    expect(phoneOpening(lines, new Date('2023-11-14T03:00:00Z'), 0, 'x').text.startsWith('Hello.')).toBe(true);
    expect(phoneOpening(lines, new Date('2023-11-14T09:00:00Z'), 0, 'x').text.startsWith('Good morning.')).toBe(true);
    expect(phoneOpening(lines, new Date('2023-11-14T14:00:00Z'), 0, 'x').text.startsWith('Good afternoon.')).toBe(true);
    expect(phoneOpening([], NOW, 0, 'x').text).toBe("Good evening. This is Autoradio. I don't have the front page yet.");
    expect(phoneOpening([{ title: 'Same', dek: 'Same.' }], NOW, 0, 'x').text).not.toMatch(/Same\. Same\./);
  });
});

// W8 to W11 (the radio runs dry when the writer's chained ask hangs; the failure list, written first):
//  W8  an ask never starts another from its own tail: after an ask that added entries and left the time ahead short, exactly one ask has run; the next is the pulse's (`checkAhead` from `radioWrite`).
//  W9  a desk slower than the deadline is asked once more for the spell, not in a loop (a 150 s desk: ten minutes make two calls), and the first answer to arrive is used; an ask that never answers is let go at twice the deadline and asked again; `abandon` names its ask.
//  W10 `settleWithin(ms, id)` returns at its deadline and lets go that ask only.
//  W11 a dry sheet leads to an ask at the next pulse: nothing ahead, nothing in flight, the radio opened, the entry it last found nothing for no longer on air.
describe('the writer never hangs the radio dry', () => {
  test('W8 an ask does not start another from its own tail', async () => {
    w.open(); await settle();
    expect(w.asks).toEqual(['open']);
    expect(bodies.length).toBe(1);
  });
  const longStory = (n: string): string => seg({ segment_id: `s/${n}`, kind: 'story', title: `Story ${n}`, text: 'word '.repeat(700) });     // minutes of speech each
  test('W9 a desk slower than the deadline: ten minutes make fewer than five calls, the first answer to arrive is used, the other is dropped', async () => {
    const waiting: ((s: string) => void)[] = [];
    reply = () => new Promise((r) => { waiting.push(r); });
    // Four stories already queued. A real extend can add at most six segments.
    for (let i=0;i<4;i++) rt.store.place({id:'p-'+i,kind:'story',state:'ahead',placed_by:'phone',title:'Held '+i,text:'Words',est_seconds:90,revision:0},'end');
    w.openAhead(false);
    const answerAt = new Map<number, number>();                                        // call number -> the clock second its answer arrives (150 s after it was asked)
    let seenCalls = 0;
    for (let t = 0; t <= 600; t += 10) {
      skewMs = t * 1000;
      if (w.wouldAsk()) w.checkAhead();
      await new Promise((r) => setTimeout(r, 0));
      while (seenCalls < bodies.length) { answerAt.set(seenCalls, t + 150); seenCalls += 1; }
      for (const [n, at] of [...answerAt]) if (at <= t) { answerAt.delete(n); waiting[n](answer(...Array.from({length:3}, (_,i) => longStory(`${n}-${i}`)))); await new Promise((r) => setTimeout(r, 40)); }
    }
    expect(bodies.length).toBeLessThan(5); expect(bodies.length).toBeLessThanOrEqual(2);
    const titles = rt.store.ahead().map((e) => e.title);
    expect(titles.length).toBe(7); expect(new Set(titles).size).toBe(7);               // entries arrived, once: the second answer was dropped as older
    await new Promise((r) => setTimeout(r, 40)); expect(w.inFlight).toBe(false);
  });
  test('W9 an ask that never answers is let go at twice the deadline and the radio is asked again', async () => {
    reply = () => new Promise(() => undefined);
    w.openAhead(false); w.checkAhead(); await new Promise((r) => setTimeout(r, 0));
    skewMs = 2 * ASK_DEADLINE_MS + 1000;
    const logs: string[] = []; const log = console.log; console.log = (...a: unknown[]) => { logs.push(a.join(' ')); };
    try { expect(w.checkAhead()).toBe(true); } finally { console.log = log; }
    await new Promise((r) => setTimeout(r, 20));
    expect(logs.some((l) => l.includes('did not answer') && l.includes('letting it go'))).toBe(true);
    expect(bodies.length).toBe(2);
  });
  test('W9 abandon names the ask it lets go: another ask that started meanwhile is left alone', async () => {
    reply = async () => answer(seg({ segment_id: 'a/0', kind: 'story', title: 'A', text: 'Short.' }));
    w.openAhead(false); w.checkAhead(); const first = w.lastId; await settle();
    let release: (s: string) => void = () => undefined;
    reply = () => new Promise((r) => { release = r; });
    expect(w.checkAhead()).toBe(true); const second = w.lastId; await new Promise((r) => setTimeout(r, 0));
    expect(second).not.toBe(first); expect(w.inFlight).toBe(true);
    w.abandon('a stale caller', first);                                               // the first radioWrite wakes late and abandons ITS ask, which is long gone
    expect(w.inFlight).toBe(true);
    w.abandon('the right caller', second);
    expect(w.inFlight).toBe(false);
    release(answer());
  });
  test('W10 settleWithin returns at its deadline, lets go only the ask it waited for', async () => {
    reply = () => new Promise(() => undefined);
    w.openAhead(false); w.checkAhead(); const id = w.lastId; await new Promise((r) => setTimeout(r, 0));
    expect(w.inFlight).toBe(true);
    const t0 = Date.now(); await w.settleWithin(30, id);
    expect(Date.now() - t0).toBeLessThan(1000);
    expect(w.inFlight).toBe(false); expect(w.wouldAsk()).toBe(true);
  });
  test('W11 a dry sheet leads to exactly one ask at once; after a dry answer the next waits for a changed input, the listener, or the floor (review B1-2)', async () => {
    reply = async () => answer();                                                     // the desk answers with nothing
    expect(w.wouldAsk()).toBe(false);                                                 // not opened: the desk is asked once the radio is opened (the pulse's start does that, openRadioOf)
    w.openAhead(false); expect(w.wouldAsk()).toBe(true);                              // nothing on air, nothing ahead, nothing tried: ask at once
    expect(w.checkAhead()).toBe(true); await settle();
    expect(bodies.length).toBe(1);
    expect(w.dry).toBe(true); expect(w.wouldAsk()).toBe(false);                       // the desk had nothing: not asked again for the same inputs
    skewMs = FRONT_CHECK_MS - 1000; expect(w.wouldAsk()).toBe(false);                 // looked at again (the front list, one read) every two minutes, not before
    w.listenerActed(); expect(w.wouldAsk()).toBe(true);                               // the listener acted: the answer may differ
  });
  /** One pulse a second for `seconds`: the pulse says write, the mutation asks, and the ask settles. Returns the desk's calls. */
  const run = async (seconds: number): Promise<number> => {
    for (let t = 0; t <= seconds; t++) {
      skewMs = t * 1000;
      const asked = w.wouldAsk() && w.checkAhead();
      if (asked || w.inFlight) await new Promise((r) => setTimeout(r, 0));
    }
    return bodies.length;
  };
  test('W12 ten minutes with the desk down: a handful of asks, backing off (review B1-2)', async () => {
    reply = async () => { throw Object.assign(new Error('x'), { kind: 'transport' }); };
    w.openAhead(false);
    const n = await run(600);
    expect(n).toBeGreaterThanOrEqual(4); expect(n).toBeLessThanOrEqual(8);
  });
  test('W12 ten minutes with a dry desk and nothing changing: one ask, two at the most', async () => {
    reply = async () => answer();
    w.openAhead(false);
    const n = await run(600);
    expect(n).toBeGreaterThanOrEqual(1); expect(n).toBeLessThanOrEqual(2);
  });
  test('W12 a healthy desk is asked as before: the sheet fills in as many asks as it needs, one right after another', async () => {
    let k = 0;
    reply = async () => { k += 1; return answer(seg({ segment_id: `h/${k}`, kind: 'story', title: `H${k}`, text: 'Short words.' })); };      // one short entry an answer: the sheet stays short
    w.openAhead(false);
    const n = await run(8);
    expect(n).toBeGreaterThanOrEqual(5);                                              // not throttled while it answers
  });
  test('W13 with no device time (the clock reads 1970) a failure holds until the listener acts, a dry answer likewise, and no deadline fires on a clock that does not move (review B1-9)', async () => {
    skewMs = -NOW.getTime();                                                         // the clock says 0: native has not said the time
    reply = async () => { throw Object.assign(new Error('x'), { kind: 'transport' }); };
    w.openAhead(false); expect(w.checkAhead()).toBe(true); await settle();
    for (let i = 0; i < 30; i++) expect(w.wouldAsk()).toBe(false);                   // not a loop
    w.listenerActed(); expect(w.wouldAsk()).toBe(true);
    reply = () => new Promise(() => undefined); expect(w.checkAhead()).toBe(true); await new Promise((r) => setTimeout(r, 0));
    expect(w.wouldAsk()).toBe(false);                                                // an ask in flight is not "overdue" on a clock that stands at 0
  });
  test('W12 a failure is forgotten on success and on the listener\'s act', async () => {
    reply = async () => { throw Object.assign(new Error('x'), { kind: 'transport' }); };
    w.openAhead(false); expect(w.checkAhead()).toBe(true); await settle();
    expect(w.wouldAsk()).toBe(false);                                                 // backing off
    w.listenerActed(); expect(w.wouldAsk()).toBe(true);
  });
});

describe('a dry desk is asked again when the front list changes (seat 2, item 5)', () => {
  test('W14 nothing changed: the front list is read every two minutes, the model is not called until the floor; a new story on the front is asked about at once', async () => {
    reply = async () => answer();                                                   // the desk has nothing
    w.openAhead(false); expect(w.checkAhead()).toBe(true); await settle();
    expect(bodies.length).toBe(1);
    const reads0 = frontCalls;
    skewMs = FRONT_CHECK_MS - 1000; expect(w.wouldAsk()).toBe(false);
    skewMs = FRONT_CHECK_MS + 1000; expect(w.wouldAsk()).toBe(true); expect(w.checkAhead()).toBe(true); await settle();
    expect(frontCalls).toBe(reads0 + 1); expect(bodies.length).toBe(1);               // one cheap read, no model call: the front is the same
    expect(w.wouldAsk()).toBe(false);                                                // looked at; the next look is two minutes on
    fr = front([row('/pub/a'), row('/pub/b'), row('/pub/c'), row('/pub/brand-new')]);
    skewMs += FRONT_CHECK_MS + 1000; expect(w.wouldAsk()).toBe(true); expect(w.checkAhead()).toBe(true); await settle();
    expect(bodies.length).toBe(2);                                                   // a new story: asked, long before the ten-minute floor
  });
  test('W14 the floor is the fallback: after it the desk is asked whatever the front says', async () => {
    reply = async () => answer();
    w.openAhead(false); w.checkAhead(); await settle();
    skewMs = DRY_FLOOR_MS + 1000; expect(w.checkAhead()).toBe(true); await settle();
    expect(bodies.length).toBe(2);
  });
});

describe('the dry precheck sees the edition (gen review)', () => {
  test('W15 the front is the same but the listener changed the edition: asked at the next look, not at the floor', async () => {
    reply = async () => answer();
    w.openAhead(false); w.checkAhead(); await settle(); expect(bodies.length).toBe(1);
    skewMs = FRONT_CHECK_MS + 1000; w.checkAhead(); await settle(); expect(bodies.length).toBe(1);       // unchanged: the front is read, the model is not
    editionText = 'topics: harbours, jazz';
    skewMs += FRONT_CHECK_MS + 1000; expect(w.wouldAsk()).toBe(true); w.checkAhead(); await settle();
    expect(bodies.length).toBe(2);
    expect(bodies[1].edition_text).toBe('topics: harbours, jazz');
  });
});

// Podcast clips reach the deck (K1-K8; failure list written first):
//  K1 a candidate whose story has clips in the held set carries `clips` (at most 3, best first) with exactly the fields the programme route takes: clip_id, show, episode_title, published, seconds, quote; no audio address, no fingerprint.
//  K2 a story with no clip carries no `clips` key; a clip the phone cannot find again (no usable fingerprint) or one the route would refuse (under 5 s, no quote) is not offered.
//  K3 a clip is offered once, to the first story it fits; a story reached as `/a/v2` takes the clips of `/a`.
//  K4 the writer asks the desk with the clips: the request body holds them, and a podcast_clip line of the answer becomes a `clip` entry (kind label Podcast) with the clip's audio range and its story.
//  K5 a podcast_clip line naming a clip the request did not carry (and carrying no playback details) is no entry; a writer with no clip source (or one that fails) asks as before, with no `clips`.
//  K6 a clip server attached to a candidate that arrived without clips (not held by the phone, so not in the request) becomes a `clip` entry from the segment's own playback details (audio_url, start, end, show, episode_title, story_title, route, version, relocatable).
//  K7 server playback details that are unusable (relocatable false, no audio_url, no http(s) audio, an empty range) are no entry; a relocatable server detail wins over a stale local clip whose fingerprint is unusable.
//  K8 the dry precheck sees the clips: a dry answer holds no ask back once a clip for a current story is offered.
describe('podcast clips in the deck', () => {
  const fx = JSON.parse(readFileSync(new URL('../fixtures/podcasts/clips.json', import.meta.url), 'utf8')) as { clips: Record<string, unknown>[] };
  const clips = parseClips(fx);                                                    // 1, 3 and 4 carry a usable fingerprint; 2 has none
  const cand = (route: string, version = 2) => ({ route, version, title: `T ${route}`, dek: 'D.' });
  const withClips = (set: (() => Promise<Clip[]>) | undefined) => { (w as unknown as { d: WriterDeps }).d.clips = set as never; };
  const cid = clips[0].clipID;
  const clipSeg = (id: string, extra: Record<string, unknown> = {}) => seg({ segment_id: 'st-1/2', kind: 'podcast_clip', title: 'Synthetic Hour on the harbour', text: 'Here is how the show put it.', clip: { clip_id: id, story_ref: 'pub:/a@v2', seconds: 60, ...extra }, cites: [{ ref: 'pub:/a@v2', role: 'quoted', label: 'Story 1' }] });
  test('K1 K2 a candidate carries its story\'s clips with the route\'s own fields', () => {
    const own = clips.filter((c) => c.route === 'a');
    const b = candidateBody([cand('/a'), cand('/zzz')], {}, [], clipsByRoute([cand('/a'), cand('/zzz')], clips));
    const got = b[0].clips as Record<string, unknown>[];
    expect(got.length).toBeGreaterThan(0); expect(got.length).toBeLessThanOrEqual(3);
    expect(Object.keys(got[0]).sort()).toEqual(['clip_id', 'episode_title', 'published', 'quote', 'seconds', 'show']);
    expect(got[0]).toEqual({ clip_id: own[0].clipID, show: own[0].show, episode_title: own[0].episodeTitle, published: '2026-11-16T09:00:00Z', seconds: own[0].end - own[0].start, quote: own[0].quote });
    expect(b[1].clips).toBeUndefined();
    expect(clips.some((c) => c.fingerprint === null)).toBe(true);
    expect(got.map((g) => g.clip_id)).not.toContain(clips.find((c) => c.fingerprint === null)!.clipID);   // the clip with no fingerprint is not offered
    const short = { ...own[0], clipID: 'clip-0000000000ff', end: own[0].start + 2 }, noQuote = { ...own[0], clipID: 'clip-0000000000fe', quote: '  ' };
    expect(clipBody(short)).toBeNull(); expect(clipBody(noQuote)).toBeNull();
    // Full-segment clips up to 15 minutes are offered to the programme route; over 900 s is refused.
    expect(clipBody({ ...own[0], clipID: 'clip-0000000000fd', end: own[0].start + 600 })?.seconds).toBe(600);
    expect(clipBody({ ...own[0], clipID: 'clip-0000000000fc', end: own[0].start + 900 })?.seconds).toBe(900);
    expect(clipBody({ ...own[0], clipID: 'clip-0000000000fb', end: own[0].start + 901 })).toBeNull();
    // Unicode control runes (e.g. U+0085 NEL, U+007F DEL, U+0000 NUL) are stripped so Go unicode.IsControl never 400s the request
    const ctrl = clipBody({ ...own[0], show: 'Test\u0085Show\u007fOne', episodeTitle: 'Ep\u0000One', quote: 'Quote\u0085text' });
    expect(ctrl).toMatchObject({ show: 'Test Show One', episode_title: 'Ep One', quote: 'Quote text' });
    // Strict RFC 3339 check drops impossible dates/offsets Go's time.Parse(RFC3339) would reject
    for (const badPub of ['2026-02-30T09:00:00Z', '2026-13-01T00:00:00Z', '2026-11-16T24:00:00Z', '2026-11-16T09:00:00+25:00', '2026-11-16T09:00Z']) {
      expect(clipBody({ ...own[0], raw: { ...own[0].raw, published: badPub } })?.published).toBeUndefined();
    }
    expect(clipBody({ ...own[0], raw: { ...own[0].raw, published: '2024-02-29T23:59:59.123-05:00' } })?.published).toBe('2024-02-29T23:59:59.123-05:00');
  });
  test('K1 at most three clips to a story', () => {
    const many = Array.from({ length: 6 }, (_, i) => ({ ...clips[0], clipID: `clip-00000000000${i}`, route: 'a' }));
    expect((candidateBody([cand('/a')], {}, [], clipsByRoute([cand('/a')], many))[0].clips as unknown[]).length).toBe(3);
  });
  test('K3 a clip is offered once; a versioned route takes the story\'s clips', () => {
    const one = [{ ...clips[0], route: 'a' }];
    const m = clipsByRoute([cand('/a'), cand('/a/v2')], one);
    expect([...m.keys()]).toEqual(['/a']);
    expect([...clipsByRoute([cand('/a/v2')], one).keys()]).toEqual(['/a/v2']);
  });
  describe('the writer', () => {
    beforeEach(() => { fr = front([row('/a'), row('/pub/b')]); });
    test('clip-only extend holds until inputs change, mixed extends still make story progress', async () => {
      withClips(async () => clips);
      reply = async () => answer(clipSeg(cid));
      w.openAhead(); await settle();
      expect(rt.store.ahead().map(e => e.kind)).toEqual(['clip']);
      expect(w.checkAhead()).toBe(false);
      expect(bodies).toHaveLength(1);
      w.listenerActed();
      reply = async () => answer(...Array.from({length:5},(_,i)=>seg({segment_id:'mix/'+i,kind:'story',title:'Story '+i,text:'Words.'})),clipSeg(clips[2].clipID));
      expect(w.checkAhead()).toBe(true); await settle();
      expect(rt.store.ahead().filter(e => e.kind === 'story')).toHaveLength(5);
      expect(w.wouldAsk()).toBe(true);
    });
    test('K4 the request carries the clips and the desk\'s podcast_clip line becomes a Podcast entry', async () => {
      withClips(async () => clips);
      reply = async () => answer(seg({ segment_id: 'st-1/0', kind: 'ident', text: 'Hello.' }), clipSeg(cid));
      w.open(); await settle();
      const sent = (bodies[0].candidates as { route: string; clips?: { clip_id: string }[] }[]).find((c) => c.route === '/a');
      expect(sent?.clips?.map((c) => c.clip_id)).toContain(cid);
      expect(JSON.stringify(sent?.clips)).not.toContain('audio_url');
      expect(JSON.stringify(sent?.clips)).not.toContain('fingerprint');
      const e = rt.store.ahead().find((x) => x.kind === 'clip');
      expect(e).toBeDefined();
      expect(e!.source).toMatchObject({ ref: 'clip:' + cid, label: clips[0].show, clip_id: cid, url: clips[0].audioURL, start: clips[0].start, end: clips[0].end });
      expect(kindLabel(e!)).toBe('Podcast');
    });
    test('K5 a clip the request did not carry is no entry; no clip source asks with no clips', async () => {
      withClips(async () => clips);
      reply = async () => answer(clipSeg('clip-00000000dead'));
      w.open(); await settle();
      expect(rt.store.ahead().some((x) => x.kind === 'clip')).toBe(false);
      for (const set of [undefined, async () => { throw new Error('down'); }]) {
        bodies.length = 0; withClips(set as never); w.stop();
        const d = (w as unknown as { d: WriterDeps }).d; w = new Writer(d); w.open(); await settle();
        expect(bodies.length).toBeGreaterThan(0); expect(JSON.stringify(bodies[0])).not.toContain('"clips"');
      }
    });
    test('K6 a server-attached clip not held by the phone becomes an entry from the segment\'s playback details', async () => {
      withClips(async () => []);
      const id = 'clip-0000000000de';
      reply = async () => answer(seg({ segment_id: 'st-1/0', kind: 'ident', text: 'Hello.' }), clipSeg(id, {
        audio_url: clips[0].audioURL, start: clips[0].start, end: clips[0].end, show: clips[0].show, episode_title: clips[0].episodeTitle,
        story_title: clips[0].storyTitle, route: clips[0].route, version: 2, relocatable: true,
      }));
      w.open(); await settle();
      const e = rt.store.ahead().find((x) => x.kind === 'clip');
      expect(e).toBeDefined();
      expect(e!.source).toMatchObject({ ref: 'clip:' + id, label: clips[0].show, clip_id: id, url: clips[0].audioURL, start: clips[0].start, end: clips[0].end });
      expect(e!.cites?.some((c) => c.ref === 'pub:a@v2')).toBe(true);
    });
    test('K7 unusable server playback details are no entry; usable server details win over a stale local clip', async () => {
      const id = clips[1].clipID;                                                    // the fixture clip with no fingerprint
      const good = { audio_url: clips[1].audioURL, start: clips[1].start, end: clips[1].end, show: clips[1].show, episode_title: clips[1].episodeTitle, story_title: clips[1].storyTitle, route: clips[1].route, version: 2, relocatable: true };
      for (const bad of [
        { ...good, relocatable: false }, { ...good, audio_url: undefined }, { ...good, audio_url: 'file:///x.mp3' }, { ...good, start: 80, end: 70 },
      ]) {
        withClips(async () => clips);
        reply = async () => answer(clipSeg(id, bad as Record<string, unknown>));
        w.stop(); w = new Writer((w as unknown as { d: WriterDeps }).d); w.open(); await settle();
        expect(rt.store.ahead().some((x) => x.kind === 'clip')).toBe(false);
      }
      withClips(async () => clips);                                                  // holds clip 2, not relocatable locally
      reply = async () => answer(clipSeg(id, good));
      w.stop(); w = new Writer((w as unknown as { d: WriterDeps }).d); w.open(); await settle();
      const e = rt.store.ahead().find((x) => x.kind === 'clip');
      expect(e?.source).toMatchObject({ ref: 'clip:' + id, url: clips[1].audioURL, start: clips[1].start, end: clips[1].end });
    });
    test('K8 the dry precheck sees the clips', async () => {
      reply = async () => answer();
      w.openAhead(false); w.checkAhead(); await settle(); expect(bodies.length).toBe(1);
      withClips(async () => clips);
      skewMs = FRONT_CHECK_MS + 1000; expect(w.wouldAsk()).toBe(true); w.checkAhead(); await settle();
      expect(bodies.length).toBe(2);
      expect(JSON.stringify(bodies[1].candidates)).toContain(cid);
    });
  });
});
