// The desk's writer, in shared code (it was Swift: RunSheetWriter, ProgrammeRouteFeed, RouteStretchSource.candidates and StretchCandidates). It asks the programme route for entries and places them at the end
// of the sheet, `open` first and then `extend` whenever the spoken time ahead is short, with one ask in flight. Nothing is swapped in: a desk that fails leaves the sheet as it is and says so once.
// The decisions (when to ask, what a segment becomes, what an ended ask says, which stories are already told) are programme-model.ts; this module is the request and the placing.
// The route answers an event stream to a POST, which shared code cannot read as it arrives (docs/reference/exact/gaps.md 36): the whole answer is read when it ends, so the entries of one write arrive together.
import { lapYield, lap } from './lap.ts';
import { cutBytes, oneLine, paperStory } from './runsheet-entries.ts';
import { clipEntryOf } from './clip-entry.ts';
import { AHEAD_FLOOR_SECONDS, AHEAD_STORIES, StretchDecoder, askOutcome, canonicalRoute, entryFrom, placeOp, plainWords, shortOnStories, shouldAskMore, toldCanonicalRoutes, toldRoutes, type Incoming } from './programme-model.ts';
import { parseStory, rankStoriesForRadio, type Story } from './paper-model.ts';
import { candidateJSON, candidates as takeCandidates, merged, title as takeTitle, type Kept, type Take } from './takes.ts';
import { usable, type Clip } from './clips.ts';
import type { ClipInfo } from './programme-model.ts';
import type { RadioRuntime } from './radio-runtime.ts';
import type { Entry } from './runsheet-model.ts';

export const MAX_ITEMS = 40, MAX_TEXT_ITEMS = 10, MAX_TITLE_BYTES = 300, MAX_DEK_BYTES = 1000, MAX_TEXT_BYTES = 8 * 1024, MAX_ROUTE_BYTES = 256;
export const PROGRAMME_PATH = '/api/autoradio/programme';

export type Candidate = { route: string; version: number; title: string; dek: string; text?: string; updatedAt?: number | null };
const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

export const validRoute = (r: string): boolean => r !== '' && new TextEncoder().encode(r).length <= MAX_ROUTE_BYTES && !/[@#\s\u0000-\u001f\u007f-\u009f]/.test(r);

/** The candidates from the front list (the paper's prominence/newest order, today's news before older stories). `skipping`: routes already told in this listening. `onlyRoutes`: a list handed over, in its order. */
export function fromFront(front: unknown, now: number, skipping: Set<string> = new Set(), onlyRoutes?: string[]): Candidate[] {
  const skipCanonical = new Set<string>();
  for (const r of skipping) { const c = canonicalRoute(r); if (c !== '') skipCanonical.add(c); }
  const rows = Array.isArray(obj(front).stories) ? (obj(front).stories as unknown[]) : [];
  const parsed: { s: Story; row: Record<string, unknown> }[] = [];
  const seen = new Set<string>();
  for (const row of rows) {
    const s = parseStory(row);
    if (!s || !validRoute(s.route)) continue;
    const ck = canonicalRoute(s.route);
    if (ck === '' || skipCanonical.has(ck) || seen.has(ck)) continue;
    seen.add(ck);
    parsed.push({ s, row: obj(row) });
  }
  const n = (r: Record<string, unknown>, k: string): number | undefined => (typeof r[k] === 'number' && Number.isFinite(r[k]) ? Math.trunc(r[k] as number) : undefined);
  const candidates: Candidate[] = [];
  for (const s of rankStoriesForRadio(parsed.map((x) => x.s), now)) {
    const title = cutBytes(oneLine(s.title), MAX_TITLE_BYTES), dek = cutBytes(oneLine(s.dek), MAX_DEK_BYTES);
    if (title === '' || dek === '') continue;
    const row = parsed.find((x) => x.s.route === s.route)?.row ?? {};
    candidates.push({ route: s.route, version: Math.max(1, n(row, 'latest_revision') ?? n(row, 'version_count') ?? 1), title, dek, updatedAt: s.updated });
  }
  if (onlyRoutes) {
    const by = new Map(candidates.map((c) => [c.route, c]));
    const told = new Set<string>(), out: Candidate[] = [];
    for (const r of onlyRoutes) { const c = by.get(r); if (c && !told.has(r)) { told.add(r); out.push(c); } }
    return out.slice(0, MAX_ITEMS);
  }
  return candidates.slice(0, MAX_ITEMS);
}

/** The radio never waits: what plays when nothing is ahead. The paper's front stories (in the order given: the paper's weight first) that the sheet does not already hold, as entries the phone places
 *  at the end; their words are fetched when each starts. `removed` are the routes of fill stories the listener took off the sheet: a removal sticks. The saved queue goes before these; nothing is made up when every story is told. */
export const FILL_STORIES = AHEAD_STORIES + 1;
export function frontFill(stories: { route: string; title: string }[], entries: Entry[], n = FILL_STORIES, removed: ReadonlySet<string> = new Set(), extraSeen: ReadonlySet<string> = new Set()): Entry[] {
  const told = toldCanonicalRoutes(entries);
  for (const r of removed) { const c = canonicalRoute(r); if (c !== '') told.add(c); }
  for (const r of extraSeen) { const c = canonicalRoute(r); if (c !== '') told.add(c); }
  const seen = new Set<string>(), out: Entry[] = [];
  for (const s of stories) {
    if (out.length >= n) break;
    if (!validRoute(s.route)) continue;
    const ck = canonicalRoute(s.route);
    if (ck === '' || told.has(ck) || seen.has(ck)) continue;
    seen.add(ck);
    out.push(paperStory(s.route, s.title, 'phone'));
  }
  return out;
}

/** Paragraph text for the model: cut at a paragraph that fits in 8 KB (or inside the first one). */
export function shapeText(paragraphs: string[]): string | undefined {
  let out = '';
  for (const p of paragraphs.map((x) => x.trim()).filter((x) => x !== '')) {
    const next = out === '' ? p : out + '\n\n' + p;
    if (new TextEncoder().encode(next).length > MAX_TEXT_BYTES) { if (out === '') out = cutBytes(p, MAX_TEXT_BYTES); break; }
    out = next;
  }
  return out === '' ? undefined : out;
}

/** The clips the desk may lead in, by story: the whole clip set clips.ts already holds (one request for everything, never one per story), at most three a story, the server's order (best first). Only a clip the phone can
 *  find in a served file (`usable`: both fingerprints) is offered: the entry builder drops any other, so the desk is never given a clip it could not place. A clip is offered once, to the first story it fits. */
export const MAX_CLIPS_PER_STORY = 3;
const bareRoute = (r: string): string => r.replace(/^\//, '').replace(/\/v[1-9][0-9]*$/, '');
const clipLine = (v: string, max = 200): string => cutBytes(oneLine(v.replace(/\p{Cc}/gu, ' ')), max);
/** Pure RFC 3339 check matching Go's time.Parse(time.RFC3339) without using Date.parse or new Date(). */
function isStrictRFC3339(s: string): boolean {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.\d{1,9})?(Z|[+-](\d{2}):(\d{2}))$/.exec(s);
  if (!m) return false;
  const yr = +m[1], mo = +m[2], dy = +m[3], hr = +m[4], mi = +m[5], sc = +m[6];
  if (mo < 1 || mo > 12 || hr > 23 || mi > 59 || sc > 59) return false;
  if (m[7] !== 'Z' && (+m[8] > 23 || +m[9] > 59)) return false;
  const leap = (yr % 4 === 0 && yr % 100 !== 0) || yr % 400 === 0;
  const days = [0, 31, leap ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
  return dy >= 1 && dy <= days[mo];
}
/** One clip as the programme route's `candidates[].clips` takes it (Go programmeClip: clip_id, show, episode_title, published, seconds, quote; the audio address stays on the phone), or null when the route would refuse it
 *  (a refused clip fails the whole request): show and episode title one line of 1-200 bytes (no Unicode control runes), 5 to 900 seconds (full podcast segments up to 15 minutes), a quote of 1-400 bytes, `published` strict RFC 3339 or left out. */
export function clipBody(c: Clip): Record<string, unknown> | null {
  const seconds = Math.round((c.end - c.start) * 10) / 10, show = clipLine(c.show), ep = clipLine(c.episodeTitle), quote = clipLine(c.quote, 400);
  if (!/^clip-[0-9a-f]{12,64}$/.test(c.clipID) || show === '' || ep === '' || quote === '' || !(seconds >= 5 && seconds <= 900) || !usable(c.fingerprint)) return null;
  const o: Record<string, unknown> = { clip_id: c.clipID, show, episode_title: ep, seconds, quote };
  const pub = typeof c.raw.published === 'string' ? c.raw.published : '';
  if (pub !== '' && isStrictRFC3339(pub)) o.published = pub;
  return o;
}
/** Clips by candidate route, at most three each, each clip once. */
export function clipsByRoute(items: Pick<Candidate, 'route'>[], clips: Clip[]): Map<string, Clip[]> {
  const out = new Map<string, Clip[]>(), used = new Set<string>();
  for (const c of items.slice(0, MAX_ITEMS)) {
    const want = bareRoute(c.route), exact = c.route.replace(/^\//, '');
    const mine = clips.filter((k) => !used.has(k.clipID) && (k.route === exact || bareRoute(k.route) === want) && clipBody(k) !== null).slice(0, MAX_CLIPS_PER_STORY);
    for (const k of mine) used.add(k.clipID);
    if (mine.length) out.set(c.route, mine);
  }
  return out;
}
/** What the entry builder looks a clip up by when the desk leads one in: only the clips the request carried. */
export function clipLookup(items: Candidate[], found: Map<string, Clip[]>): (id: string) => ClipInfo | undefined {
  const by = new Map<string, ClipInfo>();
  for (const c of items) for (const k of found.get(c.route) ?? []) {
    const bound = usable(k.fingerprint) ? k.fingerprint! : null;
    const start = bound ? bound.start : k.start, end = bound ? bound.end : k.end;
    by.set(k.clipID, { clip_id: k.clipID, show: k.show, audio_url: k.audioURL, start, end, seconds: end - start, route: k.route, version: c.version, story_title: k.storyTitle, episode_title: k.episodeTitle, relocatable: bound !== null });
  }
  return (id) => by.get(id);
}

/** The request's `candidates`: the stories with the first ten's text and the clips found for each, then the takes (together at most 40). */
export function candidateBody(items: Candidate[], texts: Record<string, string[]>, takes: Take[], clips: Map<string, Clip[]> = new Map()): Record<string, unknown>[] {
  const stories = items.slice(0, MAX_ITEMS).map((c, i) => {
    const t = i < MAX_TEXT_ITEMS ? shapeText(texts[c.route] ?? []) : undefined;
    const o: Record<string, unknown> = { route: c.route, version: c.version, title: c.title, dek: c.dek };
    if (typeof c.updatedAt === 'number' && Number.isFinite(c.updatedAt)) {
      const at = new Date(c.updatedAt);
      if (!Number.isNaN(at.getTime())) o.updated_at = at.toISOString();
    }
    if (t) o.text = t;
    const k = (clips.get(c.route) ?? []).map(clipBody).filter((x): x is Record<string, unknown> => x !== null);
    if (k.length) o.clips = k;
    return o;
  });
  return merged(stories, takes);
}

export function requestBody(cause: string, candidates: Record<string, unknown>[], aheadTitles: string[], editionText: string, now: Date, tz: string, requestId: string): Record<string, unknown> {
  const body: Record<string, unknown> = { request_id: requestId, cause, local_time: now.toISOString().replace(/\.\d{3}Z$/, 'Z'), tz, candidates };
  const titles = aheadTitles.slice(0, 20).map((t) => cutBytes(t, MAX_TITLE_BYTES)).filter((t) => t !== '');
  if (titles.length) body.ahead_titles = titles;
  if (editionText !== '') body.edition_text = editionText;
  return body;
}

/** What the phone says first, every time, from the front titles it holds: no model, no network. */
export function phoneOpening(lines: { title: string; dek?: string }[], now: Date, offsetMinutes: number, id: string): Entry {
  const h = new Date(now.getTime() + offsetMinutes * 60000).getUTCHours();
  const hello = h < 5 ? 'Hello' : h < 12 ? 'Good morning' : h < 18 ? 'Good afternoon' : 'Good evening';
  const sentence = (s: string): string => { const t = s.trim(); return t === '' ? '' : '.!?'.includes(t[t.length - 1]) ? t : t + '.'; };
  const strip = (s: string): string => s.replace(/^[.!? \n]+|[.!? \n]+$/g, '');
  const seen = new Set<string>();
  const named = lines.filter((l) => { const t = l.title.trim(); if (t === '' || seen.has(t.toLowerCase())) return false; seen.add(t.toLowerCase()); return true; });
  let text = `${hello}. This is Autoradio.`;
  if (named.length) {
    const first = named[0];
    text += " From the paper's front page: " + sentence(first.title);
    const firstSentence = (first.dek ?? '').trim().split(/(?<=[.!?])\s+/)[0] ?? '';
    const d = strip(firstSentence), t = strip(first.title).toLowerCase();
    if (d !== '' && !d.toLowerCase().startsWith(t) && !t.startsWith(d.toLowerCase())) text += ' ' + sentence(d);
    const rest = named.slice(1, 3).map((l) => strip(l.title));
    if (rest.length) text += ' Also: ' + rest.join('; and ') + '.';
  } else text += " I don't have the front page yet.";
  text = cutBytes(text, 8 * 1024);
  return { id, kind: 'opening', placed_by: 'phone', state: 'ahead', title: 'Opening', text, est_seconds: Math.max(1, Math.round(text.split(/\s+/).filter(Boolean).length / 2.6)), revision: 0 };
}

export type WriterDeps = {
  rt: RadioRuntime;
  front(): Promise<unknown>;
  /** The paragraphs of the first stories' text, by route, within a deadline; a story whose text is late goes without it. */
  texts(routes: string[]): Promise<Record<string, string[]>>;
  /** The podcast clips the phone holds (clips.ts: the whole set, one request), best first; late or failed is none. Optional: a writer without it asks the desk with no clips. */
  clips?(): Promise<Clip[]>;
  takes(): Promise<{ takes: Take[]; kept: Kept }>;
  edition(): Promise<string>;
  /** POST the programme route; the whole answer as text. Throws with `kind` 'signedOut' | 'transport' | 'other'. */
  post(body: Record<string, unknown>): Promise<string>;
  now(): Date; tz(): string; requestId(): string; generation(): number;
  /** Stories held on the phone, to play when the desk cannot be reached and fewer than seven stories are ahead. */
  offlineFill?(): Entry[] | Promise<Entry[]>;
  /** 'listening': there is no account, or the person has not agreed to outside AI answers (consent.ts): the radio plays the paper's own stories in the paper's order and the desk is not asked (nothing goes to a model).
   *  'desk' (the default): the desk is asked. A mode that cannot be read is 'desk': a signed-in listener is never downgraded by a failed read (the post itself still refuses with no key or no consent). */
  mode?(): Promise<'desk' | 'listening'>;
  /** Persistent canonical seen keys (`radio-taste.ts`), merged with `toldCanonicalRoutes(sheet.entries)` in listening mode so repeats cannot return after `trimTail` or relaunch. */
  seenRoutes?(): ReadonlySet<string>;
  /** Whether the persistent seen ledger has finished loading (false on a refused/failed read): listening mode defers automatic placement until true. */
  seenReady?(): boolean;
  /** Local taste + survey + diversity ranker for listening mode (defaults to `rankStoriesForRadio`). */
  rankListening?(stories: Story[], now: number): Story[];
  /** Paginate Autopaper (`next_cursor` and Magazine) when unseen stories in the current pool drop below `minUnseen`. */
  moreFront?(minUnseen: number): Promise<Story[]>;
  /** Whether pagination still has an available cursor after `moreFront` hit its per-write fetch budget (false on genuine exhaustion or fetch error). */
  hasMoreFront?(): boolean;
};
/** Listening only: how many of the paper's stories one ask places, and the length each is reckoned at (a story's real length is not known before it is read; the writer replenishes below the story floor). */
export const LISTEN_BATCH = FILL_STORIES, LISTEN_STORY_SECONDS = 180;

/** An ask that has not answered in this long is OVERDUE. The Writer itself would then allow ONE more ask for the dry spell (the first answer to arrive is applied, the other dropped as older), but the bridge never reaches that:
 *  its `radioWrite` waits for its ask and the pulse calls for no second `radioWrite` while one waits (radio-bridge.ts: the flag, stale after 260 s), because a mutation sent again replaces the first and the first is the one waiting
 *  for the reply. So in the app an overdue ask is not asked twice: it is abandoned at twice this long (an answer let go, a fetch dropped, a continuation that never ran) and the pulse asks again. The re-ask branch below is kept for
 *  a caller that is not the bridge's radioWrite (the tests). A deadline on a hang, not a limit on calls. The transport's own timeout is the same 120 s (api.ts AUTHED_TIMEOUT_MS), so a real request slower than this fails there; the
 *  request itself cannot be cancelled from here (no abort signal reaches Exact's fetch in the reference). */
export const ASK_DEADLINE_MS = 120_000;
const GIVE_UP_MS = 2 * ASK_DEADLINE_MS;
/** After a FAILED ask the next waits BACKOFF_BASE_MS, then twice that, and so on up to BACKOFF_MAX_MS (a provider's refusal or a desk that is down is not asked again every pulse: ten minutes make about six asks).
 *  Reset by an answer that adds entries and by the listener's own act. */
export const BACKOFF_BASE_MS = 10_000, BACKOFF_MAX_MS = 300_000;
/** After a DRY answer (the desk had nothing to add) the next waits until an input to the ask changed (the candidates, the stories' text, the edition: compared when the floor ends, before any model call), the listener acted, or
 *  this floor: ten minutes, about the time a new story takes to be published on the paper's front page, so new material is looked for without asking every pulse. */
export const DRY_FLOOR_MS = 600_000;
/** While a dry answer holds, the front list is READ (one GET, no model call) this often: a story published meanwhile is asked about at once, not behind the floor. */
export const FRONT_CHECK_MS = 120_000;

/** Between two entries of a long answer: lets the next turn start (Exact gives a turn about 100 ms of CPU; Bun has no scheduler). */
const yieldTurn = (label: string): Promise<void> => lapYield(`writer: ${label}`);

type Flight = { id: number; startedAt: number; epoch: number; task?: Promise<void> };

export class Writer {
  latency = 0; dry = false; notice = ''; asks: string[] = [];
  /** The id of the ask `checkAhead` last started: a caller that waits for its ask names it, so it can abandon only that one (never another ask that started meanwhile). */
  lastId = 0;
  private opened = false; private quietOn?: string; private stops = 0;
  private flights: Flight[] = []; private nextId = 0;
  /** Entries the desk placed so far: an answer is used only when nothing newer was applied since its ask began. */
  private applied = 0;
  /** The one extra ask of this dry spell has been made. Cleared when an answer is applied or an ask fails, or a new spell begins (an ask starts with none in flight). */
  private reasked = false;
  /** Backoff after failures (the device clock the next ask may start at; 0: none) and how many failed in a row. With no device time (0) a hold stays until the listener acts or an answer arrives: never a loop. */
  private failures = 0; private holdUntil = 0;
  /** The last dry answer: when (device ms; -1 none) and the inputs it was given (the signature a later ask compares before it calls the model). */
  private dryAt = -1; private dryKey = ''; private dryFrontKey = ''; private dryChecked = 0;
  constructor(private d: WriterDeps) {}
  get inFlight(): boolean { return this.flights.length > 0; }
  settle(): Promise<void> { return Promise.all(this.flights.map((f) => f.task ?? Promise.resolve())).then(() => undefined); }
  open(): void { this.opened = true; this.ask('open'); }
  /** The radio opened: the desk is asked from now on. `start` false only marks it (the pulse starts the ask inside an answer that waits for it). */
  openAhead(start = true): void { this.opened = true; if (start) this.checkAhead(); }
  private nowMs(): number { return this.d.now().getTime(); }
  /** The listener did something (queued, played, skipped, moved, asked): what the desk answered before may differ now. */
  listenerActed(): void { this.failures = 0; this.holdUntil = 0; this.dryAt = -1; this.dryKey = ''; this.dryFrontKey = ''; }
  /** Backing off after a failure, or waiting out a dry answer's floor. */
  private held(): boolean {
    const t = this.nowMs(), known = t > 0;
    if (this.holdUntil !== 0 && (!known || t < this.holdUntil)) return true;
    if (this.dryAt >= 0 && (!known || t - Math.max(this.dryAt, this.dryChecked) < FRONT_CHECK_MS)) return true;      // a dry answer: looked at again (the front list, one read) every FRONT_CHECK_MS; the ask path decides whether the model is called
    return false;
  }
  private quiet(): boolean { return this.quietOn !== undefined && this.quietOn === this.d.rt.store.onAir()?.id; }
  private age(f: Flight): number { return this.d.now().getTime() - f.startedAt; }
  /** The sheet changed or an entry started: is the time ahead short? */
  checkAhead(): boolean {
    if (!this.opened) return false;
    for (const f of this.flights.filter((x) => this.age(x) > GIVE_UP_MS)) this.abandon('no answer in twice its deadline', f.id);
    if (!this.wouldAsk()) return false;
    if (this.flights.length === 0) this.reasked = false;
    else { this.reasked = true; console.log(`writer: the desk's ask is overdue (${Math.round(this.age(this.flights[0]) / 1000)} s); one more is made for this spell and the first answer to arrive is used`); }
    this.ask('extend');
    return true;
  }
  /** Would an ask start now? (The pulse says so; a mutation then asks, and waits: a long fetch needs an answer that stays.) */
  wouldAsk(): boolean {
    if (!this.opened || this.quiet() || this.held() || !shouldAskMore(this.d.rt.store.ahead(), this.latency)) return false;
    if (this.flights.length === 0) return true;
    return this.flights.length === 1 && !this.reasked && this.age(this.flights[0]) > ASK_DEADLINE_MS;      // overdue: one more, once per spell. Not reached through the bridge (see ASK_DEADLINE_MS): its radioWrite is in flight
  }
  /** One ask can no longer answer, or its answer is not wanted: it is let go (its late result is dropped whole, as after a stop). Only the ask named: another that started meanwhile is not touched. */
  abandon(why: string, id: number): void {
    const i = this.flights.findIndex((f) => f.id === id);
    if (i < 0) return;
    console.log(`writer: the desk's ask ${id} did not answer (${why}); letting it go`);
    this.flights.splice(i, 1);
    this.publish(this.flights.length > 0);
  }
  /** Wait for the ask `id`, but not for ever: at `ms` that ask (and no other) is abandoned, so a mutation that waits on it returns. */
  async settleWithin(ms: number, id: number): Promise<void> {
    const f = this.flights.find((x) => x.id === id);
    if (!f?.task) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const late = new Promise<boolean>((res) => { timer = setTimeout(() => res(true), ms); });
    const timedOut = await Promise.race([f.task.then(() => false, () => false), late]);
    if (timer !== undefined) clearTimeout(timer);
    if (timedOut) this.abandon(`no answer in ${Math.round(ms / 1000)} s`, id);
  }
  stop(): void { this.stops += 1; this.flights = []; this.reasked = false; this.quietOn = undefined; this.publish(false); }
  private publish(writing: boolean): void { this.d.rt.setDesk({ notice: this.notice, writing, dry: this.dry }); }

  private ask(cause: string): void {
    const gen = this.d.generation(), stops = this.stops, store = this.d.rt.store, airId = store.onAir()?.id, started = this.d.now().getTime();
    const fl: Flight = { id: ++this.nextId, startedAt: started, epoch: this.applied };
    this.lastId = fl.id; this.flights.push(fl); this.asks.push(cause); this.publish(true);
    const live = (): boolean => gen === this.d.generation() && stops === this.stops && this.flights.includes(fl);
    fl.task = (async () => {
      let sig = '', fkey = '', unchanged = false, listeningDone = false, listeningOffline = false, deepened = false;
      let addedStories = 0, added = 0, received = 0, dropped = 0, firstAt: number | undefined, failure: { kind: 'cancelled' | 'empty' | 'signedOut' | 'transport' | 'other' } | undefined;
      const currentSkipping = (): Set<string> => {
        const s = toldCanonicalRoutes(store.sheet.entries);
        if (this.d.seenRoutes) for (const k of this.d.seenRoutes()) { const c = canonicalRoute(k); if (c !== '') s.add(c); }
        return s;
      };
      try {
        const now = this.d.now();
        const skipping = cause === 'open' ? new Set<string>() : toldRoutes(store.sheet.entries);
        const listening = (await this.d.mode?.().catch(() => 'desk' as const)) === 'listening';                          // decide mode before fetching front so offline listening never emits a desk error
        if (listening) {
          if (this.d.seenReady && !this.d.seenReady()) {
            const t = this.nowMs();
            this.drop(fl); this.dry = false; this.reasked = false;
            this.failures += 1;
            this.holdUntil = Math.max(1, t) + Math.min(BACKOFF_MAX_MS, BACKOFF_BASE_MS * 2 ** (this.failures - 1));
            this.notice = '';
            this.publish(false);
            return;
          }
          let front: unknown;
          try {
            front = await this.d.front();
            await yieldTurn('after the front list');
          } catch {
            front = undefined;
          }
          if (front === undefined) {
            if (this.d.offlineFill) {
              let fill: Entry[] = [];
              try { fill = await this.d.offlineFill(); } catch { fill = []; }
              if (!live()) return;
              for (const e of fill) {
                if (!live()) return;
                const ck = canonicalRoute(e.source?.ref ?? '');
                if (ck !== '' && currentSkipping().has(ck)) continue;
                const r = store.place(e, 'end', { by: 'phone', reason: 'listening offline: a story held on this phone' });
                if (r?.applied) { added += 1; received += 1; this.applied += 1; } else dropped += 1;
                await yieldTurn('after placing an offline story');
              }
            }
            listeningDone = true;
            listeningOffline = true;
            console.log(`writer: listening offline: ${added} held story/stories placed, no desk request`);
          } else {
          const pool: Story[] = [];
          const poolSeen = new Set<string>();
          const addStories = (stories: Story[]): void => {
            const skipNow = currentSkipping();
            for (const s of stories) {
              if (!validRoute(s.route)) continue;
              const ck = canonicalRoute(s.route);
              if (ck === '' || skipNow.has(ck) || poolSeen.has(ck)) continue;
              const title = cutBytes(oneLine(s.title), MAX_TITLE_BYTES), dek = cutBytes(oneLine(s.dek), MAX_DEK_BYTES);
              if (title === '' || dek === '') continue;
              poolSeen.add(ck);
              pool.push(s);
            }
          };
          const rawRows = Array.isArray(obj(front).stories) ? (obj(front).stories as unknown[]) : [];
          const frontStories: Story[] = [];
          for (const row of rawRows) { const s = parseStory(row); if (s) frontStories.push(s); }
          addStories(frontStories);
          if (pool.length < LISTEN_BATCH && this.d.moreFront) {
            deepened = true;
            try { addStories(await this.d.moreFront(LISTEN_BATCH)); } catch { /* stay with the stories already loaded */ }
          }
          const ranked = this.d.rankListening ? this.d.rankListening(pool, now.getTime()) : rankStoriesForRadio(pool, now.getTime());
          if (ranked.length === 0) {
            listeningDone = true;
            console.log('writer: listening only: no unseen stories available, no desk request');
          } else {
            // Listening only: the paper's own stories, none sent anywhere. Re-check canonical seen routes before each placement so concurrent frontFill or listener actions across yieldTurn never duplicate.
            const clips = this.d.clips ? await this.d.clips().catch(() => [] as Clip[]) : [];
            if (!live()) return;
            const matches = clipsByRoute(ranked, clips);
            let placed = 0;
            for (const s of ranked) {
              if (placed >= LISTEN_BATCH) break;
              if (!live()) return;
              if (currentSkipping().has(canonicalRoute(s.route))) continue;
              const title = cutBytes(oneLine(s.title), MAX_TITLE_BYTES);
              const e = { ...paperStory(s.route, title, 'phone'), est_seconds: LISTEN_STORY_SECONDS };
              const r = store.place(e, 'end', { by: 'phone', reason: 'listening only: the paper, in its own order' });
              if (r?.applied) { added += 1; received += 1; placed += 1; this.applied += 1; } else dropped += 1;
              if (r?.applied && live()) {
                const clip = matches.get(s.route)?.find(c => !store.sheet.entries.some(entry => entry.source?.clip_id === c.clipID));
                if (clip) {
                  const cut = clipEntryOf(clip, 'phone');
                  cut.cites = [{ ref: 'pub:' + s.route, role: 'quoted', label: title }];
                  const result = store.place(cut, 'end', { by: 'phone', reason: 'podcast clip for the preceding story' });
                  if (result?.applied) { added += 1; received += 1; this.applied += 1; } else dropped += 1;
                }
              }
              await yieldTurn('after placing a story');
            }
            listeningDone = true;
            console.log(`writer: listening only: ${added} of the paper's stories placed, no desk request`);
          }
          }
        } else {
        const front = await this.d.front();
        await yieldTurn('after the front list');
        let items = fromFront(front, now.getTime(), skipping);
        if (items.length === 0 && skipping.size > 0) items = fromFront(front, now.getTime());   // everything told: the desk is still asked, with the whole list
        if (items.length === 0) { failure = { kind: 'empty' }; throw new Error('no story to tell'); }
        // The takes and the edition are read before the precheck (a local read each): a dry answer's inputs are the front list, the takes the desk may play and the edition; any of them changing is a reason to ask.
        const { takes: all, kept } = await this.d.takes();
        const editionText = await this.d.edition();
        const held = this.d.clips ? await this.d.clips().catch(() => [] as Clip[]) : [];
        const found = clipsByRoute(items, held);
        const picked = takeCandidates(all, kept);
        const clipKey = items.map((c) => `${c.route}@${c.version}:${(found.get(c.route) ?? []).map((k) => k.clipID).join('+')}`).join('|');
        fkey = `${items.map((c) => `${c.route}@${c.version}`).join('|')}#${picked.map((t) => t.takeID).join(',')}#${editionText}#${clipKey}`;
        const before = this.dryAt >= 0 && this.nowMs() > 0 && this.nowMs() - this.dryAt < DRY_FLOOR_MS;      // inside the floor a dry answer's inputs are compared; after it the desk is asked whatever they say
        if (cause !== 'open' && before && this.dryFrontKey !== '' && fkey === this.dryFrontKey) { this.dryChecked = this.nowMs(); throw Object.assign(new Error('unchanged'), { kind: 'unchanged' }); }     // the same inputs as when the desk had nothing: no story loads, no model call
        const texts = await this.d.texts(items.slice(0, MAX_TEXT_ITEMS).map((c) => c.route));
        await yieldTurn('after takes');
        await yieldTurn('before candidates');
        const body = requestBody(cause, candidateBody(items, texts, picked, found), store.ahead(20).map((e) => e.title || ''), editionText, now, this.d.tz(), this.d.requestId());
        sig = JSON.stringify([body.candidates, body.edition_text ?? '']);
        if (cause !== 'open' && this.dryAt >= 0 && this.nowMs() - this.dryAt < DRY_FLOOR_MS && this.dryKey !== '' && sig === this.dryKey) throw Object.assign(new Error('unchanged'), { kind: 'unchanged' });     // nothing the desk is given has changed since it had nothing to add: no model call
        await yieldTurn('before post');
        const raw = await this.post(body);
        lap(`writer: the desk's reply received (${raw.length} chars)`);
        if (!live()) return;                                                                  // signed out, stopped or let go meanwhile: nothing of the answer is applied
        if (this.applied !== fl.epoch) { console.log(`writer: the desk's ask ${fl.id} answered after a newer one was applied; its answer is dropped`); this.drop(fl); return; }
        const dec = new StretchDecoder();
        const takeById = new Map(picked.map((t) => [t.takeID, t]));
        const look = { clip: clipLookup(items, found), take: (id: string) => { const t = takeById.get(id); return t ? { take_id: t.takeID, publisher: t.publisher, duration: t.duration, title: takeTitle(t.transcript), responds_to: t.respondsTo ? { route: t.respondsTo.route, title: t.respondsTo.title } : undefined } : undefined; } };
        for (const ev of [...dec.feed(raw), ...dec.finish()]) {
          if (ev.type === 'segment') {
            if (!live() || this.applied !== fl.epoch + added) return;          // let go, stopped, or another ask placed entries meanwhile: nothing more of its answer is placed
            const e = entryFrom(ev.segment as Incoming, look as never);
            if (!e) continue;
            if (firstAt === undefined) firstAt = this.d.now().getTime();
            received += 1;
            const r = this.d.rt.director.applyFromDesk(placeOp(e, cause), cause);
            if (r?.applied) {
              if (e.kind === 'story' || e.kind === 'page') addedStories++;
              added++; this.applied++;
            } else dropped++;
            await yieldTurn('after placing an entry');                        // each placement saves the whole sheet: one turn is 100 ms of CPU, and a stretch is dozens of entries
          } else if (ev.type === 'error' && added === 0) failure = { kind: 'other' };
        }
        }
      } catch (err) {
        const k = (err as { kind?: string } | undefined)?.kind;
        if (k === 'unchanged') { unchanged = true; console.log('writer: nothing the desk is given has changed since it had nothing to add; not asked'); }
        else console.log(`writer: the desk's stretch failed (${cause}): ${k ?? 'other'}, status ${(err as { status?: number } | undefined)?.status ?? 'none'}, ${err instanceof Error ? err.message.slice(0, 160) : String(err).slice(0, 160)}`);
        if (!failure && !unchanged) failure = { kind: k === 'signedOut' || k === 'transport' ? k : 'other' };
      }
      if (!live()) return;                                                                   // stop() already cleared the flags; a later ask owns them now
      if (firstAt !== undefined) this.latency = Math.max(0.5, (firstAt - started) / 1000);
      const t = this.nowMs();
      if (listeningDone && added === 0) {
        const morePending = !listeningOffline && deepened && this.d.hasMoreFront?.() === true;
        if (morePending) {
          // Cursor remains after hitting the per-write fetch budget: keep wouldAsk() true even when clock is 0 so the next write continues paginating.
          this.drop(fl); this.dry = false; this.reasked = false;
          this.failures = 0; this.holdUntil = 0; this.dryAt = -1; this.notice = '';
          this.publish(false);
          return;
        }
        // Listening mode exhausted unseen stories cleanly: never show a desk error notice or trigger title-only offlineFill repeats.
        this.drop(fl); this.dry = true; this.reasked = false;
        this.failures = 0; this.holdUntil = 0; this.dryAt = Math.max(0, t); this.dryChecked = this.dryAt; this.notice = '';
        this.publish(false);
        return;
      }
      const out = askOutcome({ added, received, dropped, failed: failure !== undefined && failure.kind !== 'empty', cause, airId });
      this.drop(fl); this.dry = out.dry;
      if (added > 0) this.flights = [];                                                      // answered: any other ask of the spell is older, its answer would be dropped as such
      if (added > 0 || failure) this.reasked = false;
      if (added > 0) { this.failures = 0; this.holdUntil = 0; this.dryAt = -1; this.dryKey = ''; }
      else if (failure) { this.failures += 1; this.holdUntil = Math.max(1, t) + Math.min(BACKOFF_MAX_MS, BACKOFF_BASE_MS * 2 ** (this.failures - 1)); }
      else if (unchanged) { this.dryChecked = Math.max(0, t); }
      else { this.failures = 0; this.holdUntil = 0; this.dryAt = Math.max(0, t); this.dryChecked = this.dryAt; if (sig !== '') this.dryKey = sig; if (fkey !== '') this.dryFrontKey = fkey; }
      // Preserve useful clips and transitions, but do not request another
      // stretch on every pulse when none of them advanced the story floor.
      if (cause === 'extend' && !listeningDone && added > 0 && !addedStories && shortOnStories(store.ahead())) {
        this.dryAt = Math.max(0, t); this.dryChecked = this.dryAt;
        this.dryKey = sig; this.dryFrontKey = fkey;
      }
      if (out.clearQuiet) this.quietOn = undefined; else if (out.quietOn !== undefined) this.quietOn = out.quietOn;
      if (out.notice === 'clear') this.notice = ''; else if (out.notice === 'say') this.notice = plainWords(failure) ?? '';
      this.publish(false);
      // No second ask is started from here (it would run in no answer: the radioWrite that waited for this one has returned, and what a continuation fetches after that is never run). The tick moved
      // (`publish`), so the pulse says write again and a new radioWrite asks, inside its own answer.
      if (added === 0 && failure && this.d.offlineFill && shortOnStories(store.ahead())) {
        const fill = await this.d.offlineFill();
        if (gen !== this.d.generation() || stops !== this.stops) return;                       // another account or a stop while the store was read
        for (const e of fill) {
          const ck = canonicalRoute(e.source?.ref ?? '');
          if (ck !== '' && currentSkipping().has(ck)) continue;
          store.place(e, 'end', { by: 'phone', reason: 'the desk could not be reached: a story held on this phone' });
        }
      }
    })();
  }
  private drop(f: Flight): void { const i = this.flights.indexOf(f); if (i >= 0) this.flights.splice(i, 1); }
  private async post(body: Record<string, unknown>): Promise<string> {
    try { return await this.d.post(body); }
    catch (e) {
      // `ahead_titles` is new on the route; a server that does not know it refuses the whole body (400) before any model call: one more request without it.
      if ((e as { status?: number } | undefined)?.status === 400 && body.ahead_titles !== undefined) { const { ahead_titles: _drop, ...rest } = body; return await this.d.post(rest); }
      throw e;
    }
  }
}
export { AHEAD_FLOOR_SECONDS, candidateJSON };
