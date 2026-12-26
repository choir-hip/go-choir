// The clips pages: Latest Clips, a show's clips and the row actions (Play, Queue, Open episode, Read story). Replaces the Swift HearIt.rows(feed:), ClipActions and
// the Joins module. The clip set is the server's public `GET /api/platform/podcast-clips` (a show's own with `?feed=`).
//
// "Clips play from fingerprinted audio" (owner rule): MET. This file decides WHICH clip and whether the row can offer the clip at all
// (`usable`: the same test as the Swift ClipFingerprintRecord.isUsable), hands the clip's whole server row (fingerprint included) to the deck via
// `clipRecordFor` / `ensureClipRecord`, and clip-play.ts makes the entry from the fingerprint's own bounds (never a repaired clip's stale top-level
// times). The native ClipLocator.swift finds the clip again in the served file by fingerprint (decoding to PCM), cuts the exact measured bytes,
// and the deck plays that file; nothing plays the DAI-shifted stream at the worker's seconds.
// A clip with no usable fingerprint is offered as its episode ("Play episode"); it is never played as a clip.
//
// Ways this can fail:
//  1. A row with no id, no http(s) audio, or an empty or negative range: dropped.        2. A bad body, a 404 or a failure: no rows, silently.
//  3. The same clip twice: held once.         4. A show's feed asked for at most once per session or retry, never on every draw.
//  5. A clip the phone does not have (gone, never fetched): "That clip is not available any more."     6. A clip with no fingerprint: the episode.
//  7. Open episode for a clip with no feed: nothing happens.     8. A show lists at most ten clips, ordered by clip id; a story lists at most three, in the server's order (best first).
//  9. A fetch that lands after the account changed or after forget() is dropped (the generation and forget epoch are taken before the request); an older answer never merges over a newer kept one.
//  10. A fetched clip replaces the held one with the same id (a repaired fingerprint or range is picked up); ids absent from a response are kept.
//  11. The whole set is asked again each time a story page is reached from another page and on a retry tick; a failed ask is retried then.
//  12. Waiting answers on one completed whole-set ask share that flight's single replacement (if any), never join another generation and never loop.

import type { Result } from './app.contract.d.ts';
import { accountGeneration, getJSON } from './api.ts';
import { refusedHere } from './refused.ts';
import { episodeAddress, feedKey, HOME, LEGACY_HOME, parseShow, webURL } from './podcast-model.ts';

export const CLIPS_PATH = '/api/platform/podcast-clips';
export const GONE = 'That clip is not available any more.';
/** The fingerprint's own constants (docs/reference/PODCAST-CLIP-FINGERPRINT.md; Swift ClipFingerprint): version, bands, and 120 frames of head and tail. */
export const FP_VERSION = 1, FP_BANDS = 8, FP_FRAMES = 120;

export type Fingerprint = { version: number; head: string; tail: string; start: number; end: number; bitrateKbps: number; seekable: boolean };
export type Clip = {
  clipID: string; route: string; storyTitle: string; show: string; episodeTitle: string; episodeGUID: string; feedURL: string; audioURL: string;
  start: number; end: number; quote: string; fingerprint: Fingerprint | null;
  /** The server's row as it came: handed whole to the native player, which finds the clip in the served file by its fingerprint. */
  raw: Record<string, unknown>;
  /** The position in the server's answer (best first within a story); the later fetch's order replaces the earlier one's. */
  rank: number;
};

const obj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0);

function packedOK(b64: string): boolean {
  let raw: string;
  try { raw = atob(b64); } catch { return false; }
  if (raw.length < 4 + FP_BANDS || raw.charCodeAt(0) !== FP_VERSION || raw.charCodeAt(1) !== FP_BANDS) return false;
  const n = (raw.charCodeAt(2) << 8) | raw.charCodeAt(3);
  return n === FP_FRAMES && raw.length === 4 + n * FP_BANDS;                // a head or tail is always 12 s: a shorter clip has none
}

/** The phone can find this clip in a served file: both fingerprints decode and the file is seekable by bitrate. */
export function usable(fp: Fingerprint | null): boolean {
  return fp !== null && fp.version === FP_VERSION && fp.seekable && fp.bitrateKbps > 0 && fp.end > fp.start && packedOK(fp.head) && packedOK(fp.tail);
}

export function parseClip(o: unknown): Clip | null {
  if (!obj(o)) return null;
  const id = str(o.clip_id), audio = webURL(str(o.audio_url));
  const start = o.start, end = o.end;
  if (id === '' || audio === '' || typeof start !== 'number' || typeof end !== 'number' || !Number.isFinite(start) || !Number.isFinite(end) || start < 0 || end <= start) return null;
  const story = obj(o.story) ? o.story : {};
  const f = obj(o.fingerprint) ? o.fingerprint : null;
  const fingerprint: Fingerprint | null = f && typeof f.head === 'string' && typeof f.tail === 'string'
    ? { version: num(f.version), head: f.head, tail: f.tail, start: num(f.start), end: num(f.end), bitrateKbps: num(f.bitrate_kbps), seekable: f.seekable_by_bitrate === true } : null;
  return {
    clipID: id, route: str(story.route).replace(/^\//, ''), storyTitle: str(story.title).trim(), show: str(o.show), episodeTitle: str(o.episode_title), episodeGUID: str(o.episode_guid),
    feedURL: webURL(str(o.feed_url)), audioURL: audio, start, end, quote: str(o.quote), fingerprint, raw: o, rank: 0,
  };
}

export function parseClips(body: unknown): Clip[] {
  if (!obj(body) || !Array.isArray(body.clips)) return [];
  return body.clips.map(parseClip).filter((c): c is Clip => c !== null);
}

/** "56 s", "1 min 5 s". */
export function lengthLabel(c: Clip): string {
  const s = Math.round(c.end - c.start);
  return s < 60 ? `${s} s` : s % 60 === 0 ? `${s / 60} min` : `${Math.floor(s / 60)} min ${s % 60} s`;
}

type Rows = Result<'showClips'>;
type Ack = Result<'clipAct'>;

export const STORY_MAX = 3, SHOW_MAX = 10, LATEST_MAX = 12;

const byID = new Map<string, Clip>();
/** Clip ids a fetch of the whole set did not carry, per account generation: no re-fetch on every pump. */
const missedIDs = new Set<string>();
/** `clipID + '\0' + route` pairs a story-route fetch answered without the clip, per account generation. */
const missedRouteIDs = new Set<string>();
/** In-flight story-route fetches, one per (account generation, route). */
const routeFlights = new Map<string, { gen: number; p: Promise<boolean> }>();
const askedFeeds = new Set<string>();
const feedFlights = new Map<string, Promise<void>>();
type WholeOutcome = 'ok' | 'failed' | 'refused' | 'dropped';
type WholeFlight = {
  gen: number; order: number; epoch: number;
  p: Promise<WholeOutcome>;
  outcome?: WholeOutcome;
  /** The single replacement promise (or null for no retry) shared by every waiting answer of this flight. */
  successor?: Promise<WholeOutcome> | null;
};
let asked = false, asking: WholeFlight | null = null;
let clipMiss: { gen: number; p: Promise<boolean> } | null = null;
let lastTick = 0;
let seq = 0;
/** Latest Clips' membership and order: the ids of the newest successful whole answer, apart from the cache (which keeps omitted and partial rows). */
let latest: string[] = [];
/** Whole requests in the order they were sent and the highest order kept: a late answer older than that one is ignored whole, cache rows included. `forget` moves the kept order past every pending request. */
let wholeSent = 0, wholeKept = 0;
/** Incremented by `forget()`: a flight from before it is dropped even in the same account generation. */
let forgetEpoch = 0;
/** Whether Shows → Latest was the page last asked, so coming back to it on the same tick asks the whole set again. */
let latestOn = false;
/** The story page last asked for ('' when the last page asked was not a story): a story reached from another page asks the whole set again. */
let lastStory = '';

/** For the sign-out test: how many clips are held in memory. */
export const remembered = (): number => byID.size;

export function forget(): void { byID.clear(); missedIDs.clear(); missedRouteIDs.clear(); routeFlights.clear(); askedFeeds.clear(); feedFlights.clear(); asked = false; asking = null; clipMiss = null; lastTick = 0; latestOn = false; lastStory = ''; latest = []; forgetEpoch += 1; wholeKept = ++wholeSent; }

/** `whole`: the whole set's answer, whose order is the server's best-first; a part (a show's fetch) keeps the rank a clip already has, and a clip new to us ranks after the whole set. */
function merge(clips: Clip[], whole = false): void { for (const c of clips) { byID.set(c.clipID, { ...c, rank: whole ? ++seq : (byID.get(c.clipID)?.rank ?? ++seq) }); clearMiss(c.clipID); } }

/** A successful answer to a whole-set request (`order`: when it was sent): cached, and its ids become Latest Clips. A body with no clip list is not one, and an answer older than the kept one (or sent before a forget) is ignored whole. Returns false for a malformed body. */
function mergeWhole(body: unknown, order: number): boolean {
  if (order <= wholeKept) return true;
  if (!obj(body) || !Array.isArray(body.clips)) return false;
  const clips = parseClips(body);
  merge(clips, true);
  wholeKept = order;
  latest = [...new Set(clips.map((c) => c.clipID))];
  return true;
}

/** A clip we now hold is no longer a miss, for the whole set or for any story route. */
function clearMiss(clipID: string): void {
  missedIDs.delete(clipID);
  const prefix = clipID + '\0';
  for (const k of missedRouteIDs) if (k.startsWith(prefix)) missedRouteIDs.delete(k);
}

/** A cite ref (`pub:/pub/texture/slug@v226`) as the bare story route (`/pub/texture/slug`) the clips route is asked by; '' when it is not a story route. */
export function normalizeClipRoute(ref: string): string {
  let r = ref.trim();
  if (r.startsWith('pub:')) r = r.slice(4).trim();
  r = r.replace(/(@v\d+|\/v\d+)$/, '');
  if (r === '' || /^[a-z][a-z0-9+.-]*:/i.test(r)) return '';
  if (!r.startsWith('/')) r = '/' + r;
  return r.startsWith('/pub/') && r.length > 5 ? r : '';
}

/** Keep one clip in the in-memory set (a fresh record replaces the held one for the same id; its rank is kept when it had one). */
export function rememberClip(c: Clip): void {
  const cur = byID.get(c.clipID);
  byID.set(c.clipID, { ...c, rank: c.rank !== 0 ? c.rank : (cur?.rank ?? ++seq) });
  clearMiss(c.clipID);
}

/** The clip's server row as JSON (fingerprint included) when the phone holds a usable fingerprint for it, else "". */
export function clipRecordFor(clipID: string): string {
  const c = byID.get(clipID);
  return c && usable(c.fingerprint) ? JSON.stringify(c.raw) : '';
}

/** The clip's row for the deck. A clip whose story left the front page is absent from the whole set, so when the story's route is known it is asked first
 * (`?route=<story>&limit=20`, deduped per route, generation-checked); the whole set (`?limit=200`, once, deduped) is the fall back. */
export async function ensureClipRecord(clipID: string, route?: string): Promise<string> {
  const have = clipRecordFor(clipID);
  if (have !== '' || byID.has(clipID)) return have;
  const gen = accountGeneration();
  const r = route ? normalizeClipRoute(route) : '';
  if (r !== '' && !missedRouteIDs.has(clipID + '\0' + r)) {
    let flight = routeFlights.get(r);
    if (!flight || flight.gen !== gen) {
      const f = { gen, p: undefined as unknown as Promise<boolean> };
      f.p = (async () => {
        let fetched = false;
        try {
          const body = (await getJSON(CLIPS_PATH, { route: r, limit: 20 })).body;
          fetched = true;
          if (gen === accountGeneration()) merge(parseClips(body), false);
        } catch { /* the route is missing or down: nothing, silently */ }
        finally { if (routeFlights.get(r) === f) routeFlights.delete(r); }
        return fetched;
      })();
      routeFlights.set(r, f);
      flight = f;
    }
    const fetched = await flight.p;
    const rec = clipRecordFor(clipID);
    if (rec !== '' || byID.has(clipID)) return rec;
    // The story's own clips did not carry it: a confirmed miss for this (clip, route); a failed fetch proves nothing and stays retryable.
    if (fetched && gen === accountGeneration()) missedRouteIDs.add(clipID + '\0' + r);
  }
  if (gen !== accountGeneration()) return '';
  if (missedIDs.has(clipID)) return '';
  if (!clipMiss || clipMiss.gen !== gen) {
    let mine!: Promise<boolean>;
    const flight = { gen, p: undefined as unknown as Promise<boolean> };
    mine = (async () => {
      let fetched = false;
      const order = ++wholeSent;
      try {
        const body = (await getJSON(CLIPS_PATH, { limit: 200 })).body;
        fetched = true;
        if (gen === accountGeneration()) mergeWhole(body, order);
      } catch { /* the route is missing or down: nothing, silently */ }
      finally { if (clipMiss === flight) clipMiss = null; }
      return fetched;
    })();
    flight.p = mine;
    clipMiss = flight;
  }
  const fetched = await clipMiss.p;
  const rec = clipRecordFor(clipID);
  // A fetch that carried no such clip (a server-attached programme clip the phone has never seen): remember the miss for this account generation.
  // A transient fetch failure proves nothing about the clip: leave it unremembered so a later retry can succeed.
  if (fetched && gen === accountGeneration() && !byID.has(clipID)) missedIDs.add(clipID);
  return rec;
}

/** A retry resets what was asked, so the next draw asks again. */
function tickOver(tick: number): void { if (tick !== lastTick) { lastTick = tick; askedFeeds.clear(); feedFlights.clear(); asked = false; } }

/** Start one whole-set request. A refusal is not an answer: clearing `asked` lets the next answer ask again; a server or network failure stays once per tick/page until a retry tick or a return to the page. */
function startWhole(gen: number): WholeFlight {
  const order = ++wholeSent;
  const flight: WholeFlight = { gen, order, epoch: forgetEpoch, p: Promise.resolve('failed') };
  asking = flight;
  flight.p = (async (): Promise<WholeOutcome> => {
    let result: WholeOutcome = 'failed';
    const stale = (): boolean => gen !== accountGeneration() || flight.epoch !== forgetEpoch;
    try {
      const body = (await getJSON(CLIPS_PATH, { limit: 200 })).body;
      if (stale()) result = 'dropped';
      else if (order <= wholeKept) result = 'ok';                   // a newer whole answer is already kept
      else result = mergeWhole(body, order) ? 'ok' : 'failed';
    } catch (e) {
      if (stale()) result = 'dropped';
      else if (order <= wholeKept) result = 'ok';                   // a newer whole answer is already kept
      else result = refusedHere(e) ? 'refused' : 'failed';
    } finally {
      flight.outcome = result;
      if (asking === flight) {
        asking = null;
        if (result === 'refused') asked = false;
      }
    }
    return result;
  })();
  return flight;
}

/** The one replacement promise (or null) shared by every waiting answer of a completed flight: a refusal or a failure after a return/tick cleared `asked` retries once; a same-page failure stays put. */
function successorFor(shared: WholeFlight, gen: number): Promise<WholeOutcome> | null {
  const outcome = shared.outcome;
  if (outcome !== 'refused' && outcome !== 'failed') return null;
  if (outcome === 'failed' && asked) return null;
  let flight = asking;
  if (flight && (flight.gen !== gen || flight.epoch !== forgetEpoch)) flight = null;
  if (!flight) {
    if (asked) return null;                                          // another ask already owns the slot
    asked = true;
    flight = startWhole(gen);
  }
  return flight.p;
}

/** The whole set (`GET /api/platform/podcast-clips?limit=200`): one request for every page, never one per story. (A data source has no clock: a pull to refresh is what asks again.) */
async function ensureAll(): Promise<void> {
  const gen = accountGeneration();                                   // a clip set that lands after the account changed is not kept
  if (asking && (asking.gen !== gen || asking.epoch !== forgetEpoch)) asking = null;
  const shared = asking;
  if (shared) {
    const outcome = await shared.p;
    if (gen !== accountGeneration() || shared.gen !== gen || shared.epoch !== forgetEpoch) return;
    if (outcome === 'ok') { asked = true; return; }
    if (outcome === 'dropped') return;
    if (shared.successor === undefined) shared.successor = successorFor(shared, gen);
    const replacement = shared.successor;
    if (replacement) await replacement;                             // every waiter awaits the same single replacement, then returns
    return;
  }
  if (asked) return;
  asked = true;                                                      // once a page or retry: a failure is asked again on the next return or tick, never on every draw
  await startWhole(gen).p;
}

/** The whole set as held, the server's best-first order: what the desk's writer copies a story's clips from (programme route `candidates[].clips`). One request for everything, shared with the story page. */
export async function heldClips(): Promise<Clip[]> { await ensureAll(); return [...byID.values()].sort((a, b) => a.rank - b.rank); }

export function row(c: Clip): Rows['rows'][number] {
  return { clipID: c.clipID, show: c.show, episode: c.episodeTitle, length: lengthLabel(c), quote: c.quote, story: c.storyTitle, episodeOnly: !usable(c.fingerprint), readStory: c.storyTitle.trim() !== '' && normalizeClipRoute(c.route) !== '' };
}

/** Shows → Latest shares the public set with story pages, including when no shows are followed. */
export async function latestClips(address: string, tab: number, tick: number): Promise<Rows> {
  tickOver(tick);
  const onLatest = (address === HOME || address === LEGACY_HOME) && tab === 0;
  if (onLatest && !latestOn) asked = false;                           // back on Shows → Latest on the same tick: ask the whole set once more
  latestOn = onLatest;
  if (!onLatest) return { rows: [] };
  await ensureAll();
  return { rows: latest.slice(0, LATEST_MAX).map((id) => row(byID.get(id)!)) };
}

/** The clips found for a show (a podcast show page's address): its own fetch once per session or retry; none for any other address. */
export async function showClips(address: string, tick: number): Promise<Rows> {
  const feed = parseShow(address) ?? '';
  tickOver(tick);
  if (feed === '') return { rows: [] };
  const k = feedKey(feed);
  if (!askedFeeds.has(k)) {
    askedFeeds.add(k);
    const gen = accountGeneration();
    let flight!: Promise<void>;
    flight = (async () => { try { const body = (await getJSON(CLIPS_PATH, { feed, limit: 50 })).body; if (gen === accountGeneration()) merge(parseClips(body)); } catch { /* the route is missing or down: nothing, silently */ } finally { if (feedFlights.get(k) === flight) feedFlights.delete(k); } })();
    feedFlights.set(k, flight);
  }
  const flight = feedFlights.get(k);
  if (flight) await flight;
  const mine = [...byID.values()].filter((c) => c.feedURL !== '' && feedKey(c.feedURL) === k).sort((a, b) => (a.clipID < b.clipID ? -1 : a.clipID > b.clipID ? 1 : 0));
  return { rows: mine.slice(0, SHOW_MAX).map(row) };
}

/** "Hear it": the clips cut for the story at a `pub:<route>[/vN]` address (a version has the story's clips), at most three; none for any other page. */
export async function storyClips(address: string, tick: number): Promise<Rows> {
  tickOver(tick);
  if (!address.startsWith('pub:')) { lastStory = ''; return { rows: [] }; }
  if (lastStory === '') asked = false;                               // a story page came to the top from another page: the clips are asked for again (once), so a clip matched since, or a failed ask, shows now
  lastStory = address;                                               // (a swipe from one story to the next asks nothing more)
  const route = address.slice(4).replace(/^\//, '');
  await ensureAll();
  const all = [...byID.values()].sort((a, b) => a.rank - b.rank);   // the server's order: the best quote of a story first
  let found = all.filter((c) => c.route === route);
  if (found.length === 0) { const bare = route.replace(/\/v[1-9][0-9]*$/, ''); found = all.filter((c) => c.route === bare); }
  return { rows: found.slice(0, STORY_MAX).map(row) };
}

async function find(id: string): Promise<Clip | null> {
  if (!byID.has(id)) await ensureAll();
  return byID.get(id) ?? null;
}

const NONE = { op: '', id: '', url: '', title: '', show: '', start: 0, clip: '', feed: '', record: '' };
const ack = (message: string, extra: Partial<Ack> = {}): Ack => ({ status: 'ok', message, play: NONE, open: '', openTitle: '', ...extra });

/** What a clip row's Play, Queue, Open episode and Read story do. Play and Queue answer `play.clip`: the page hands the clip's id and row to `radioPlayClip`
 *  (clip-play.ts then makes the entry from the fingerprint bounds; the deck relocates it by fingerprint with the row handed in `clipRecord`). */
export async function clipAct(op: string, id: string): Promise<Ack> {
  const c = await find(id);
  if (!c) return ack(GONE);
  switch (op) {
    case 'play': return ack('', { play: { ...NONE, op: 'play', clip: c.clipID, feed: c.feedURL, record: JSON.stringify(c.raw) } });
    case 'queue': return ack('Added to the queue.', { play: { ...NONE, op: 'queue', clip: c.clipID, feed: c.feedURL, record: JSON.stringify(c.raw) } });
    case 'story': {
      const r = normalizeClipRoute(c.route);
      if (r === '') return ack('');
      return ack('', { open: 'pub:' + r, openTitle: c.storyTitle === '' ? 'Story' : c.storyTitle });
    }
    case 'open': {
      if (c.feedURL === '') return ack('');
      const guid = c.episodeGUID !== '' ? c.episodeGUID : c.audioURL;           // no guid: the audio address is the id (the feed's own rule)
      return ack('', { open: episodeAddress(c.feedURL, guid, { enclosure: c.audioURL, start: c.start, title: c.episodeTitle, show: c.show }), openTitle: c.episodeTitle === '' ? 'Episode' : c.episodeTitle });
    }
    default: return ack('');
  }
}
