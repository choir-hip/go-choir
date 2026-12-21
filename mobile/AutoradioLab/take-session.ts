// The take session, in shared code. It was TakeSession.swift's publish, refresh, delete and notice half plus TakesPage.swift, AutoradioModule+Takes.swift's `takesAct` and the Swift stores of the
// listener's own ids and muted voices (Choir/Takes.swift). What stays native is the RECORDER (TakeSession.swift, on the voice list): it holds the microphone and the radio's gate, writes the
// file, reads it with the on-device recogniser, plays it back for review and stops itself at the ceiling. It is handed the numbers (`limits()`) and answers one snapshot (`Native`):
// a phase, the seconds, a transcript, and `ended`, a CODE for why a take ended without a recording. The WORDS for every code are here.
//
// The split in one line: native = a device that makes a file and a transcript; shared = whether to publish it, to whom, with what words, and everything the listener keeps.
// Native calls (the app module, ModelsEntry.swift, each with the reason only native code can meet):
//   takeState / takeStart / takeStop / takePreview / takeDiscard / takeDone   the recorder (microphone, gate, file, recogniser, player)
//   takeAudio                      the file's bytes, base64 (the file is native's: the preview plays it)
// Nothing is carried from the pre-release build: the old Swift files (takes-own.json, takes-muted.json) are never read here (docs/reference/AUTORADIO-TAKES.md)
// A take in review belongs to the recorder, not to this module: a restart of the shared code finds it (`takeState`) and can publish it; a failed publish never drops it.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, nativeLater, SignedOutError, unreadableWords, isSignedOut } from './api.ts';

/** What a take's publish or delete says when the key was refused: the unreadable words for a key that could not be read, else the sign-in line. */
export const signInNotice = (e: SignedOutError, what: 'publish a take' | 'delete a take'): string => unreadableWords(e) ?? `Sign in to ${what}.`;
import { enqueue as steerEnqueue, flush as steerFlush, mute as steerTap } from './steer.ts';
import {
  BOUNDS, addOwn, client, cut, isReason, loadKept, mp4Seconds, mute as muteIn, owns, page, removeOwn, saveKept, seamNet, sha256Hex, unmute as unmuteIn,
  TakesModeration, TakesRefused, TakesUnavailable, type Block, type Kept, type MyTake, type Net, type Record_, type Recorder, type TakesPageInfo,
} from './takes.ts';

export type Ended = '' | 'mic' | 'gate' | 'open' | 'short' | 'empty' | 'large' | 'ceiling';
export type Native = {
  /** idle | recording | transcribing | review */
  phase: 'idle' | 'recording' | 'transcribing' | 'review';
  /** While recording, the seconds so far; after it, the length of the take. */
  elapsed: number; seconds: number; transcript: string; previewing: boolean;
  /** Shared code is sending the take: only here so the page is asked again (the recorder's snapshot moves). It is never read as a fact (a restart of the shared code leaves it stale). */
  publishing: boolean;
  /** Why the last take ended without a recording (or `ceiling`: it stopped itself at the limit and the take is in review). Cleared by the next start. */
  ended: Ended; detail: string;
  respondsTitle: string; respondsRoute: string;
};
export const IDLE: Native = { phase: 'idle', elapsed: 0, seconds: 0, transcript: '', previewing: false, publishing: false, ended: '', detail: '', respondsTitle: '', respondsRoute: '' };
/** The numbers the recorder enforces (it stops itself at `maxSeconds`, keeps nothing under `minSeconds` or over `maxBytes`). */
export const limits = () => ({ minSeconds: BOUNDS.minSeconds, maxSeconds: BOUNDS.maxSeconds - BOUNDS.stopEarly, maxBytes: BOUNDS.maxBytes });

const PHASES = new Set(['idle', 'recording', 'transcribing', 'review']);
const ENDED = new Set(['', 'mic', 'gate', 'open', 'short', 'empty', 'large', 'ceiling']);
const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? Math.max(0, v) : 0);
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
/** The recorder's snapshot, read defensively: anything it does not say is idle. */
export function parseNative(v: unknown): Native {
  if (v === null || typeof v !== 'object') return { ...IDLE };
  const o = v as Record<string, unknown>;
  return {
    phase: typeof o.phase === 'string' && PHASES.has(o.phase) ? (o.phase as Native['phase']) : 'idle', elapsed: num(o.elapsed), seconds: num(o.seconds),
    transcript: str(o.transcript), previewing: o.previewing === true, publishing: o.publishing === true, ended: typeof o.ended === 'string' && ENDED.has(o.ended) ? (o.ended as Ended) : '', detail: str(o.detail),
    respondsTitle: str(o.respondsTitle), respondsRoute: str(o.respondsRoute),
  };
}

export type Device = {
  state(): Promise<Native>;
  start(l: ReturnType<typeof limits>): Promise<Native>;
  stop(): Promise<Native>;
  /** null toggles. */
  preview(on: boolean | null): Promise<Native>;
  discard(): Promise<Native>;
  audio(): Promise<Uint8Array | null>;
  /** Tell the recorder a publish is under way (or over): the snapshot moves, so the page is asked again. */
  publishing(on: boolean): Promise<Native>;
  /** The take is published: drop the file and give the radio back. */
  done(): Promise<Native>;
  steerMute(handle: string): Promise<void>;
};

/** The device over the app module's `later`, or null when there is no module (Android today, the web). */
export function nativeDevice(storage?: Storage): Device | null {
  const raw = nativeLater();
  if (!raw) return null;
  const later = raw as unknown as (r: Record<string, unknown>) => Promise<unknown>;
  const snap = async (r: Record<string, unknown>): Promise<Native> => parseNative(await later(r));
  const strs = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);
  return {
    state: () => snap({ op: 'takeState' }),
    start: (l) => snap({ op: 'takeStart', ...l }),
    stop: () => snap({ op: 'takeStop' }),
    preview: (on) => snap({ op: 'takePreview', mode: on === null ? 'toggle' : on ? 'on' : 'off' }),
    discard: () => snap({ op: 'takeDiscard' }),
    done: () => snap({ op: 'takeDone' }),
    publishing: (on) => snap({ op: 'takePublishing', on }),
    async audio() {
      const r = (await later({ op: 'takeAudio' })) as { b64?: unknown } | null;
      if (!r || typeof r.b64 !== 'string' || r.b64 === '') return null;
      const s = atob(r.b64); const out = new Uint8Array(s.length);
      for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i);
      return out;
    },
    async steerMute(handle) { await steerEnqueue(storage, steerTap(handle)); await steerFlush(storage); },       // the steer queue is shared code's (steer.ts)
  };
}

// ---------------------------------------------------------------------------------------------------------------- what this module keeps between answers

export type Overlay = {
  /** A line this module says (a failed publish, a server without takes); the recorder's own words come from its `ended` code. */
  notice: string;
  published: string; mine: MyTake[]; myRecord: Record_ | null; publishing: boolean;
  kept: Kept | null;
  /** The publishers this listener blocked (the server's list; Settings shows it), and the plain line the last report, block or unblock left. Memory only: they are the account's, and `sync` drops them with the rest. */
  blocks: Block[]; moderation: string; moderating: boolean;
  /** Every change of the kept data is queued here (mutate): two at the same time are applied one after the other, each to the data the one before left. */
  queue: Promise<unknown>;
  /** The account generation this overlay belongs to (api.ts accountGeneration); null until first used. */
  gen: number | null;
};
const liveOverlays = new Set<Overlay>();
const blankOverlay = (): Overlay => ({ notice: '', published: '', mine: [], myRecord: null, publishing: false, kept: null, blocks: [], moderation: '', moderating: false, queue: Promise.resolve(), gen: null });
export const newOverlay = (): Overlay => {
  const o = blankOverlay();
  liveOverlays.add(o);
  return o;
};
/** Eagerly wipe every live in-memory overlay on sign-out / account change (called by account.ts WIPES alongside wipeKept). */
export function forgetTakesOverlay(): void {
  const g = accountGeneration();
  for (const o of liveOverlays) Object.assign(o, blankOverlay(), { gen: g });
}
/** `hide` is the radio's side of a report or a block: the take (or every take of the handle) leaves the held list and the run sheet, and what is on air is skipped (app.ts wires it to radio-bridge `hideTakes`). */
export type Hide = { ids: string[]; handles: string[] };
export type Env = { device: Device | null; storage: Storage | undefined; net: Net; hide?: (h: Hide) => Promise<void> };
export const liveEnv = (storage: Storage | undefined): Env => ({ device: nativeDevice(storage), storage, net: seamNet });

/** Everything this module holds in memory belongs to ONE account. When the generation moved (a sign-out, an account change: account.ts bumps it before the wipes) the overlay is dropped whole,
 * the recorder's take is discarded, and the native programme's copy is emptied at once, even if the native wipe had failed. */
async function sync(env: Env, o: Overlay): Promise<boolean> {
  const g = accountGeneration();
  if (o.gen === g) return false;
  const had = o.gen !== null;
  Object.assign(o, blankOverlay(), { gen: g });
  if (had) {
    try { await env.device?.discard(); } catch { /* the sign-out path discards it natively before the sign-out; this is the second path */ }
  }
  return had;
}
async function keptOf(env: Env, o: Overlay): Promise<Kept> { return (o.kept ??= await loadKept(env.storage)); }
/** Keep it (the write is held to the generation `gen` the data belongs to). */
async function keep(env: Env, o: Overlay, k: Kept, gen: number): Promise<boolean> {
  if (!(await saveKept(env.storage, k, gen))) return false;
  o.kept = k;
  return true;
}
/** The ONE way the kept data changes: `f` is applied to the data as the change before it left it (changes are queued, so none is lost), and nothing is written for an account that is no longer
 * the overlay's. `kept: null` means no change. */
async function mutate<T>(env: Env, o: Overlay, f: (k: Kept) => { kept: Kept | null; out: T }, skipped: T): Promise<{ out: T; ok: boolean }> {
  const gen = o.gen;
  const run = async (): Promise<{ out: T; ok: boolean }> => {
    if (gen === null || o.gen !== gen || accountGeneration() !== gen) return { out: skipped, ok: false };
    const r = f(await keptOf(env, o));
    if (r.kept === null) return { out: r.out, ok: true };
    return { out: r.out, ok: await keep(env, o, r.kept, gen) };
  };
  const p = o.queue.then(run, run);
  o.queue = p.catch(() => undefined);
  return p;
}

// ---------------------------------------------------------------------------------------------------------------- words

const why = (e: unknown): string => (e instanceof TakesUnavailable || e instanceof TakesRefused ? e.message.replace(/\.$/, '') : 'the connection failed');
/** The recorder's own words, from its code. */
function nativeNotice(n: Native): string {
  switch (n.ended) {
    case 'mic': return 'The microphone is not allowed. Allow it in Settings to record a take.';
    case 'gate': return `Could not start: ${n.detail}`;
    case 'open': return 'Could not record: the microphone could not be opened.';
    case 'short': return `A take is at least ${BOUNDS.minSeconds} seconds. Nothing was kept.`;
    case 'empty': return 'Nothing was recorded.';
    case 'large': return 'That take is too large to publish. Record a shorter one.';
    case 'ceiling': break;
    default: break;
  }
  const lead = n.ended === 'ceiling' ? `Stopped at ${BOUNDS.maxSeconds} seconds, the longest a take can be.` : '';
  const blank = n.phase === 'review' && n.transcript.trim() === '' ? 'Nothing was recognised. Record it again.' : '';
  return [lead, blank].filter((x) => x !== '').join(' ');
}
const reviewable = (n: Native): boolean => n.phase === 'review' && n.transcript.trim() !== '';
const canPublish = (n: Native, o: Overlay): boolean => reviewable(n) && !o.publishing;

function recorderOf(n: Native, o: Overlay): Recorder {
  return {
    state: n.phase === 'review' && o.publishing ? 'publishing' : n.phase, elapsed: n.elapsed, transcript: cut(n.transcript, BOUNDS.maxTranscriptBytes), previewing: n.previewing,
    notice: o.notice !== '' ? o.notice : nativeNotice(n), respondsTitle: n.respondsTitle, canPublish: canPublish(n, o),
  };
}

/** The page for a recorder snapshot (the native source `takesRecorder`). */
export async function pageFor(env: Env, o: Overlay, rec: unknown): Promise<TakesPageInfo> {
  const reset = await sync(env, o);
  const kept = await keptOf(env, o);
  // the snapshot the page was asked with may predate the discard of the old account's take: read it again
  const snap = reset && env.device ? await env.device.state() : rec;
  return page(recorderOf(parseNative(snap), o), { mine: o.mine, kept, myRecord: o.myRecord, justPublished: o.published, blocks: o.blocks, moderation: o.moderation });
}

// ---------------------------------------------------------------------------------------------------------------- the acts

/** The signed-in session's first work: the programme's copy is this account's state (empty when unknown) before anything else, then the listener's own takes from the server (`mine`), whose ids are
 * learned as own. Nothing is carried from the pre-release build: its old files (takes-own.json, takes-muted.json) carry no proof of whose they are and are never read here, so muted voices and the ids of
 * takes that are no longer live start empty on an upgraded phone. */
async function refresh(env: Env, o: Overlay): Promise<void> {
  const gen = o.gen;
  const live = (): boolean => accountGeneration() === gen && o.gen === gen;
  await keptOf(env, o);
  if (!live()) return;
  const c = client(env.net);
  let m: MyTake[];
  try { m = await c.mine(); }
  catch (e) {
    if (live() && (e instanceof TakesUnavailable || e instanceof TakesRefused)) o.notice = e.message;
    await refreshBlocks(c, o, live);
    return;                                            // signed out, no server, an error: nothing is decided
  }
  if (!live()) return;
  o.mine = m; o.notice = '';
  await mutate(env, o, (k) => {
    let n = k;
    for (const t of m) n = addOwn(n, t.takeID, t.publisher);
    return { kept: n.handle === k.handle && n.ids.length === k.ids.length ? null : n, out: undefined };
  }, undefined);
  const h = (await keptOf(env, o)).handle;
  if (h !== '' && live()) { try { o.myRecord = await c.record(h); } catch { /* the last record stays */ } }
  await refreshBlocks(c, o, live);
}
/** The blocked publishers, from the server (Settings lists them). A failure leaves the list as it was. */
async function refreshBlocks(c: ReturnType<typeof client>, o: Overlay, live: () => boolean): Promise<void> {
  if (!live()) return;
  try { const b = await c.blocks(); if (live()) o.blocks = b; } catch { /* signed out, no server, an error: the list stays as it was */ }
}

async function publish(env: Env, o: Overlay): Promise<void> {
  const dev = env.device;
  if (!dev || o.publishing) return;
  o.publishing = true;                           // before the first await: two presses in the same window are one publish
  const gen = accountGeneration();
  const same = (): boolean => accountGeneration() === gen && o.gen === gen;       // this publish still belongs to the overlay's account
  let told = false, sent = false;
  try {
    const n = await dev.state();
    if (!reviewable(n)) return;
    o.notice = ''; o.published = '';
    told = true; await dev.publishing(true);     // the recorder's snapshot moves: the page is asked again and shows "publishing" with nothing to press
    await dev.preview(false);                    // stops the playback
    const audio = await dev.audio();
    if (!same()) return;                          // a sign-in completing here would upload the old account's audio under the new key
    if (!audio) { o.notice = 'Could not publish: the recording is gone. Your recording is kept; try again.'; return; }
    // The server reads the length from the file's own header and holds the claim to within 2 s of it: claim what the file says.
    const header = mp4Seconds(audio);
    const claimed = Math.min(Math.max(header !== null && Number.isFinite(header) && header > 0 ? header : n.seconds, BOUNDS.minSeconds), BOUNDS.maxSeconds);
    const responds = n.respondsRoute !== '' ? { route: n.respondsRoute, title: n.respondsTitle } : null;
    const digest = await sha256Hex(audio);
    const boundary = 'choir-take-' + digest.slice(0, 24);       // no randomness in shared code: the audio's own hash names the parts
    let t;
    try { t = await client(env.net).publish({ audio, sha256: digest, transcript: cut(n.transcript, BOUNDS.maxTranscriptBytes), duration: claimed, respondsTo: responds }, boundary); }
    catch (e) {
      // The recording is kept (the recorder still holds it): nothing is lost when the server is not there yet or refuses.
      if (!same()) return;                       // and what it says is not the next account's page's business
      if (isSignedOut(e)) o.notice = signInNotice(e, 'publish a take');
      else if (e instanceof TakesUnavailable) o.notice = 'Takes are not available yet. Your recording is kept; publish it again later.';
      else if (e instanceof TakesRefused) o.notice = `${e.message} Your recording is kept.`;
      else o.notice = `Could not publish: ${why(e)}. Your recording is kept; try again.`;
      console.log(`takes: publish failed (${e instanceof Error ? e.name : 'error'})`);
      return;
    }
    await mutate(env, o, (k) => ({ kept: addOwn(k, t.takeID, t.publisher), out: undefined }), undefined);
    if (accountGeneration() !== gen || o.gen !== gen) return;     // the account changed meanwhile: its write was refused, and what the recorder holds now is the next account's
    o.published = t.publisher;
    try { await dev.done(); } catch { try { await dev.discard(); } catch { /* the recorder keeps the file; the server derives the id from the audio, so a second publish is the same take */ } }
    console.log(`takes: published id=${t.takeID}`);
    sent = true;
  } finally {
    if (same()) {                                // another account's overlay and recorder are not ours to release
      o.publishing = false;
      if (told) { try { await dev.publishing(false); } catch { /* the next snapshot says it */ } }
    }
  }
  if (sent) await refresh(env, o);
}

async function del(env: Env, o: Overlay, id: string): Promise<void> {
  const gen = accountGeneration();
  const same = (): boolean => accountGeneration() === gen && o.gen === gen;       // the answer is still for the account that asked
  try {
    await client(env.net).remove(id);
    if (!same()) return;
    await mutate(env, o, (k) => ({ kept: removeOwn(k, id), out: undefined }), undefined);
    if (!same()) return;
    o.mine = o.mine.filter((t) => t.takeID !== id); o.notice = '';
  } catch (e) { if (same()) o.notice = isSignedOut(e) ? signInNotice(e, 'delete a take') : `Could not delete: ${why(e)}.`; }
}

// ---------------------------------------------------------------------------------------------------------------- report and block (Apple Guideline 1.2)

const ownTake = 'That is your own take, so it cannot be reported or blocked.';
/** What a failed report, block or unblock says: the server's plain refusal, the sign-in line, or the connection. */
function moderationWords(e: unknown, did: string): string {
  if (isSignedOut(e)) return unreadableWords(e) ?? `Sign in to ${did}.`;
  if (e instanceof TakesModeration || e instanceof TakesRefused) return e.message;
  return `Could not ${did}: the connection failed. Try again.`;
}
/** The radio's side, never fatal: the take is hidden on the server already. */
async function hide(env: Env, h: Hide): Promise<void> { try { await env.hide?.(h); } catch { /* the next list the server answers leaves it out */ } }

/** Report a take: the server hides it from this listener at once, and so does the phone (it leaves the held list and the run sheet; if it is on air, the radio goes on). A take that is already gone
 * (404, 409) is hidden all the same; the listener's own take (403) is not touched. */
async function reportTake(env: Env, o: Overlay, id: string, reason: string, note: string): Promise<void> {
  if (o.moderating) return;
  const gen = accountGeneration();
  const same = (): boolean => accountGeneration() === gen && o.gen === gen;
  if (!isReason(reason)) { o.moderation = 'Choose a reason for the report.'; return; }
  o.moderating = true;
  try {
    const k = await keptOf(env, o);
    if (!same()) return;
    if (owns(k, { takeID: id, publisher: '' })) { o.moderation = ownTake; return; }
    await client(env.net).report(id, reason, note);
    if (!same()) return;
    await hide(env, { ids: [id], handles: [] });
    if (!same()) return;
    o.moderation = 'Thank you. That take is reported and hidden.';
    console.log(`takes: reported id=${id}`);
  } catch (e) {
    if (!same()) return;
    if (e instanceof TakesModeration && (e.status === 404 || e.status === 409)) await hide(env, { ids: [id], handles: [] });
    if (!same()) return;
    o.moderation = moderationWords(e, 'report a take');
    console.log(`takes: report failed (${e instanceof TakesModeration ? e.status : e instanceof Error ? e.name : 'error'})`);
  } finally { if (same()) o.moderating = false; }
}

/** Block the publisher of a take. Only the TAKE's id goes to the server, which finds the publisher: the phone never holds or sends a publisher key. Every take by that handle leaves at once. */
/** The Report sheet's submit: the page after it. */
export async function report(env: Env, o: Overlay, id: string, reason: string, note: string): Promise<TakesPageInfo> {
  await sync(env, o);
  await reportTake(env, o, id, reason, note);
  return pageFor(env, o, env.device ? await env.device.state() : IDLE);
}

async function blockPublisher(env: Env, o: Overlay, id: string): Promise<void> {
  if (o.moderating) return;
  const gen = accountGeneration();
  const same = (): boolean => accountGeneration() === gen && o.gen === gen;
  o.moderating = true;
  try {
    const k = await keptOf(env, o);
    if (!same()) return;
    if (owns(k, { takeID: id, publisher: '' })) { o.moderation = ownTake; return; }
    const c = client(env.net);
    const b = await c.block(id);
    if (!same()) return;
    o.blocks = [b, ...o.blocks.filter((x) => x.blockID !== b.blockID && x.handle !== b.handle)];
    await hide(env, { ids: [id], handles: [b.handle] });
    if (!same()) return;
    o.moderation = `Blocked ${b.handle}. Their takes are hidden. You can unblock them in Settings.`;
    console.log('takes: blocked a publisher');
    try { const all = await c.blocks(); if (same() && all.some((x) => x.blockID === b.blockID)) o.blocks = all; } catch { /* the block just made stays listed */ }
  } catch (e) {
    if (!same()) return;
    if (e instanceof TakesModeration && (e.status === 404 || e.status === 409)) await hide(env, { ids: [id], handles: [] });
    if (!same()) return;
    o.moderation = moderationWords(e, 'block a publisher');
    console.log(`takes: block failed (${e instanceof TakesModeration ? e.status : e instanceof Error ? e.name : 'error'})`);
  } finally { if (same()) o.moderating = false; }
}

async function unblockPublisher(env: Env, o: Overlay, blockID: string): Promise<void> {
  if (o.moderating) return;
  const gen = accountGeneration();
  const same = (): boolean => accountGeneration() === gen && o.gen === gen;
  const was = o.blocks.find((b) => b.blockID === blockID);
  o.moderating = true;
  try {
    await client(env.net).unblock(blockID);
    if (!same()) return;
    o.blocks = o.blocks.filter((b) => b.blockID !== blockID);
    o.moderation = was ? `Unblocked ${was.handle}. Their takes can be offered again.` : 'Unblocked.';
  } catch (e) {
    if (!same()) return;
    if (e instanceof TakesModeration && e.status === 404) o.blocks = o.blocks.filter((b) => b.blockID !== blockID);       // already gone on the server
    o.moderation = moderationWords(e, 'unblock a publisher');
  } finally { if (same()) o.moderating = false; }
}

const RECORDER_OPS = new Set(['record', 'rerecord', 'stop', 'preview', 'discard']);
/** One press on the Takes section (or the on-air Take control, the radio's mute). Every answer is the page, read after the act. */
export async function act(env: Env, o: Overlay, op: string, arg: string): Promise<TakesPageInfo> {
  await sync(env, o);
  const dev = env.device;
  // While a take is being sent the recorder is not touched: a discard would delete the file under the upload and a re-record would be cancelled by the publish's own `done`.
  if (o.publishing && RECORDER_OPS.has(op)) return pageFor(env, o, dev ? await dev.state() : IDLE);
  switch (op) {
    case 'record': case 'rerecord':
      o.notice = ''; o.published = ''; o.moderation = '';
      if (!dev) { o.notice = 'Recording is not available on this phone yet.'; break; }
      await dev.start(limits());
      break;
    case 'stop': await dev?.stop(); break;
    case 'preview': await dev?.preview(null); break;
    case 'discard': o.notice = ''; await dev?.discard(); break;
    case 'publish': await publish(env, o); break;
    case 'delete': await del(env, o, arg); break;
    case 'mute': {
      const gen = o.gen;
      const r = await mutate(env, o, (k) => { const x = muteIn(k, arg); return { kept: x.added ? x.kept : null, out: x.added }; }, false);
      if (r.out && accountGeneration() === gen && o.gen === gen) { try { await dev?.steerMute(arg); } catch { /* the steer queue keeps what it has */ } }
      break;
    }
    case 'unmute': {
      await mutate(env, o, (k) => { const x = unmuteIn(k, arg); return { kept: x.had ? x.kept : null, out: x.had }; }, false);
      break;
    }
    case 'block': await blockPublisher(env, o, arg); break;
    case 'unblock': await unblockPublisher(env, o, arg); break;
    case 'moderation-clear': o.moderation = ''; break;
    case 'refresh': await refresh(env, o); break;
    default: break;
  }
  return pageFor(env, o, dev ? await dev.state() : IDLE);
}

