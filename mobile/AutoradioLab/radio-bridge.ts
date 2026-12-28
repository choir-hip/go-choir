// The radio, as the app's sources and sends: the one place shared code assembles the runtime (radio-runtime.ts), its writer (radio-writer.ts) and the real deck (deck-native.ts), and answers the
// names the contracts use for it (queueView, queueAdd, queueAct, radioPageFacts, barRun, radioPlayPause, radioPlayStory, radioStart, radioListen, radioMove, radioPulse).
// What stays native and why: the deck (the audio), a few facts only the audio code knows (`radioFacts`: a turn is open, what is left of the spoken entry, the place in it), the book text (the
// shelf is native until it moves) and the voice turn's queue snapshot and server ops (`radioSet`, and the inbox in `radioFacts`): the turn engine is native and Exact has no call from native into shared code,
// so shared code PUSHES the snapshot and native hands back the server's `queue_ops` text, which the pump applies (the retrieval lane's pattern).
import { authedText, authedToFile, getJSON, nativeLater, accountGeneration, rejectedDigest, refusalSequence, sealingBlocked, signOutUncertain, type NativeReader } from './api.ts';
import { effectiveDeckState, deckPort } from './deck-native.ts';
import { unlockWebAudio } from './deck-web.ts';
import { embedStateOf, installWebEmbed, type EmbedState } from './web-embed.ts';
import { ensureVoiceChoice } from './voice-choice.ts';
import { currentWebSpeed } from './web-speed.ts';
import { refusedHere } from './refused.ts';
import { RadioRuntime, NO_FACTS, type NativeFacts, type Resolvers } from './radio-runtime.ts';
import { BACKOFF_BASE_MS, BACKOFF_MAX_MS, Writer, ASK_DEADLINE_MS, phoneOpening, PROGRAMME_PATH, FILL_STORIES, frontFill, validRoute } from './radio-writer.ts';
import { canonicalRoute, toldCanonicalRoutes } from './programme-model.ts';
import { freshTaste, markSeenOnly, predictMetaEngagement, rankStoriesForListening, readTasteStrict, recordSignal, seenRouteSet, storyMetaOf, wipeTaste, writeTaste, type SeenOutcome, type SignalEvent, type SignalKind, type StoryMeta, type TasteState } from './radio-taste.ts';
import { parseSurvey, SURVEY_FILE, surveyWriteSeq, type Pick as SurveyPick } from './onboarding-survey.ts';
import { applyTurnOps, resetTurnLog, turnQueueJSON } from './voice-queue.ts';
import { routePoster, signedInRequester } from './runsheet-store.ts';
import { authedJSON, isSignedOut, isUnreadable } from './api.ts';

/** The `kind` a failed programme post carries (radio-writer.ts). A key that could not be read is `transport` ("the desk can't be reached right now", asked again), never `signedOut` ("Sign in to hear the desk"). */
export const programmeFailKind = (e: unknown): 'signedOut' | 'transport' | 'other' => {
  const s = (e as { status?: number } | null)?.status;
  return isSignedOut(e) && !isUnreadable(e) ? 'signedOut' : s === undefined ? 'transport' : 'other';
};
import { audioSpec, audio as audioEntry, book as bookEntry, filesAudio, mintId, paperStory, readAloud, webPage, estimateSeconds, heldStory, forgetLongURLs, setVideoPublished, setVideoTwin, videoEntry, videoPublishedOf } from './runsheet-entries.ts';
import { findAudioTwin } from './shows-normalize.ts';
import { isVideoId } from './shows-youtube-model.ts';
import { offlineStories, contentAt } from './content-run.ts';
import { getText } from './api.ts';
import { storyWords, storyParagraphs, type StoryWords } from './story-text.ts';
import { firstImageOf, type StoryImage } from './artwork.ts';
import { stripCitations } from './citation-text.ts';
import { fileOpen } from './files.ts';
import { importedWords } from './imported.ts';
import { lapYield, lap, resetLapClock } from './lap.ts';
import { firstRunOver } from './onboarding.ts';
import { deskMode } from './consent.ts';
import { perform } from './radio-model.ts';
import { voiceFacts, respondsOf, airAddressOf } from './voice-facts.ts';
import { nowOf, runOf } from './radio-follow.ts';
import { htmlToText } from './mail-model.ts';
import { parseList, rankStoriesForRadio, FRONT_LIMIT, LIST_LIMIT, MAGAZINE, type Story } from './paper-model.ts';
import { listing, heldFront, fetchFrontPage, clearFrontCache } from './paper.ts';
import { parseEpisodeKey, episodeAddress } from './podcast-model.ts';
import { cachedCandidates, episodeArtwork } from './podcast.ts';
import { loadKept, takesOf, without, type Kept, type Take } from './takes.ts';
import { seamNet } from './takes.ts';
import { clock, now as clockNow } from './clock.ts';
import { ensureClipRecord, clipRecordFor, heldClips, type Clip } from './clips.ts';
import { recordCache, recordPlayback } from './telemetry.ts';
import { radioPiPStop, stopPiPForWipe, takePublished } from './pip-bridge.ts';
import { resolvePiPPlan } from './pip-plan.ts';
import { decodeEntry, decodeSheet, onAirEntry, type Entry, type Sheet } from './runsheet-model.ts';
import type { AirReport, Storage as RunStorage } from './runsheet-store.ts';
import type { RadioFacts } from './radio-page.ts';

type Store = { fs: { readFile(p: string): Promise<Uint8Array>; atomicWriteFile(p: string, b: Uint8Array): Promise<void>; rm(p: string): Promise<void>; rename?(from: string, to: string): Promise<void> } };
export const SHEET_FILE = 'app:/data/runsheet.json';
/** Where a sheet file that cannot be read is moved (kept, never deleted), so the radio can start with an empty sheet. */
export const SHEET_BAD_FILE = 'app:/data/runsheet.bad.json';
/** The listener's place beside the sheet (listen-place.ts): what was on air, where, and whether the listener had paused it. The account's, wiped with the sheet. */
export const PLACE_FILE = 'app:/data/listening.json';
/** Failed reads of the sheet (not Exact's refusals: those are an answer let go, and pass) before the radio gives the file up and starts empty: one a second while the hold is due. */
export const RESTORE_TRIES = 5;

const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0);

/** A mutation in flight (or called for): `due` is a pulse that said the work is due and the mutation not started yet, `running` the mutation's body. Each goes stale (WORK_STALE_MS) so a continuation that never ends cannot stop the radio. */
type Flag = { phase: 'due' | 'running'; at: number; key?: string };
type Archive = { stories: Story[]; byRoute: Map<string, Story>; newsCursor: string; newsExhausted: boolean; newsInitialized: boolean; magCursor: string; magExhausted: boolean; morePending: boolean };
type PendingSeen = { key: string; outcome: SeenOutcome; now: number };
export type Radio = { frontFresh: boolean; frontTriedAt: number; writeFlag?: Flag; holdFlag?: Flag; lastRadioTick: number; lastHoldDone?: { sig: string; dsSeq: number; at: number }; restoreFails: number; restoreTold: boolean; pulses: number; beatHalfSec: number; gen: number; setKey: string; rt: RadioRuntime; writer: Writer; storage: Store | undefined; web: { url: string }; inbox: string[]; front: { at: number; published: Record<string, number>; versions: Record<string, number>; lines: { title: string; dek: string }[]; images: Map<string, StoryImage>; stories: { route: string; title: string }[] }; archive: Archive; taste: TasteState; tasteLoaded: boolean; tasteReadFails: number; tasteRetryAt: number; surveyLoaded: boolean; surveySeq: number; surveyReadGen: number; tasteDirty: boolean; tasteRev: number; tasteFlushChain: Promise<void>; forecasts: Map<string, number>; frontOrderDirty: boolean; pendingSignals: SignalEvent[]; pendingSeen: PendingSeen[]; surveyPicks: SurveyPick[]; tick: number; beat: number; takeList: Take[]; started: boolean; ready: boolean; readySince: number; fetchFront(timeoutMs?: number): Promise<unknown>; native?: NativeReader; bootPreview?: { gen: number; raw: string; sheet: Sheet }; bootPreviewMissing?: number; launchBootNoted: boolean; launchContentNoted: boolean; launchRestoredNoted: boolean };
let radio: Radio | undefined;

/** Test-only timeout overrides (production defaults are preserved verbatim when unset). */
export type RadioTestTimeouts = { settlePendingMs?: number; frontWaitMs?: number; writerFetchMs?: number };
let testTimeouts: RadioTestTimeouts | undefined;
export function setRadioTimeoutsForTest(t: RadioTestTimeouts | undefined): void { testTimeouts = t; }
const cappedStores = new WeakSet<object>();
function applySettleCapForTest(r: Radio): void {
  if (testTimeouts?.settlePendingMs === undefined) return;
  const store = r.rt.store;
  if (cappedStores.has(store)) return;
  cappedStores.add(store);
  const orig = store.settlePending.bind(store);
  store.settlePending = (ms: number) => {
    const cap = testTimeouts?.settlePendingMs;
    return orig(cap !== undefined ? Math.min(ms, cap) : ms);
  };
}

/** Fresh state (tests; a sign-out wipes through `wipeRadio`). */
export function resetRadio(): void { radio = undefined; storyInflight.clear(); clearFrontCache(); }
export async function wipeRadio(storage: Store | undefined): Promise<void> {
  const r = radio; radio = undefined; storyInflight.clear(); wordCache.clear(); clearFrontCache();
  resetTurnLog();                                                                            // the lists sent with the old account's turns and its turn ids
  forgetLongURLs();                                                                          // the long web addresses of this account's entries (runsheet-entries.ts)
  try { if (r) { r.writer.stop(); applySettleCapForTest(r); await r.rt.signOut(); } }
  finally {
    // Close the disposable PiP visual track first: it never affects audio and must not outlive the account's sheet/deck.
    await stopPiPForWipe();
    // The package owns the native current/held items, journal and synthesized-audio cache. This is an explicit account-boundary send, not an overloaded stop; on a host without the package it is the empty state.
    await deckPort().wipe();
    // The old account's sheet file goes whatever the wipe did (a throw above must not leave it for the next radio to restore); a removal that fails is remembered and tried again before any radio restores.
    if (storage) { try { await storage.fs.rm(SHEET_FILE); sheetFileStuck = false; } catch (e) { if (!/ENOENT|no such file|not found/i.test(String((e as Error)?.message ?? e))) sheetFileStuck = true; } }
    if (storage) { try { await storage.fs.rm(SHEET_BAD_FILE); } catch { /* absent; a set-aside sheet is the old account's too */ } }
    if (storage) { try { await storage.fs.rm(PLACE_FILE); } catch { /* absent; the place names the old account's entry, and without its sheet it is never used */ } }
    if (storage) { try { await wipeTaste(storage as never); } catch { /* absent or removed by account wipe */ } }
  }
}
/** The sheet file could not be removed by the last wipe: the next radio removes it again and starts EMPTY (a sheet that outlived a sign-out is not the next account's). */
let sheetFileStuck = false;

const absent = (e: unknown): boolean => (e as { code?: unknown } | null)?.code === 'ENOENT' || /ENOENT|no such file|not found/i.test(String((e as Error)?.message ?? e));
function runStorage(s: Store | undefined): RunStorage | undefined {
  if (!s) return undefined;
  return {
    // Only an absent file is "no sheet". Any other failure (a read Exact refused because its answer was let go, a disk error) throws: the radio stays not restored and the next hold reads again.
    read: async () => { try { return new TextDecoder().decode(await s.fs.readFile(SHEET_FILE)); } catch (e) { if (absent(e)) return undefined; throw e; } },
    write: async (t) => { await s.fs.atomicWriteFile(SHEET_FILE, new TextEncoder().encode(t)); },
    remove: async () => { try { await s.fs.rm(SHEET_FILE); } catch { /* absent */ } },
  };
}
/** The listener's place, as the runtime's `place` storage: an absent file is no place; any other failed read throws (the restore tries again, as for the sheet). */
function placeStorage(s: Store | undefined): RunStorage | undefined {
  if (!s) return undefined;
  return {
    read: async () => { try { return new TextDecoder().decode(await s.fs.readFile(PLACE_FILE)); } catch (e) { if (absent(e)) return undefined; throw e; } },
    write: async (t) => { await s.fs.atomicWriteFile(PLACE_FILE, new TextEncoder().encode(t)); },
    remove: async () => { try { await s.fs.rm(PLACE_FILE); } catch { /* absent */ } },
  };
}

/** The native facts, over the app module's `radioFacts` op: the audio's own facts and the inbox of what native callers and the voice turn handed over. */
async function readFacts(r: { inbox: string[] } & Partial<Radio>): Promise<NativeFacts> {
  const later = nativeLater();
  if (!later) return { ...NO_FACTS, speed: currentWebSpeed() };
  try {
    const o = obj(await later({ op: 'radioFacts' }));
    if (num(o.at) > 0) clock.ms = num(o.at);
    r.ready = o.ready === true;
    if (Array.isArray(o.inbox)) for (const m of o.inbox) if (typeof m === 'string') r.inbox.push(m);
    const pos = obj(o.position), a = obj(o.audio), rem = obj(o.remote);
    return {
      turnOpen: o.turnOpen === true, remainder: str(o.remainder), position: { block: num(pos.block), seconds: num(pos.seconds) }, wants: o.wants === true,
      // A host that gives no `foreground` (Android has no native module in this repo, a host with no native package, the web) is taken as IN FRONT: shared code cannot tell otherwise, and the page's own visibility
      // (spine.contract `posKey`) still gates there. The cost of being wrong is one more read a second, never a frozen position.
      foreground: o.foreground !== false,
      speed: num(o.speed) > 0 ? Math.min(3, Math.max(0.5, num(o.speed))) : 1,
      voicePreference: str(o.voicePreference) || undefined,
      voiceAvailable: Array.isArray(o.voiceAvailable) ? o.voiceAvailable.filter((v): v is string => typeof v === 'string') : undefined,
      voiceCompact: o.voiceCompact === true,
      audio: str(a.url) !== '' ? { url: str(a.url), title: str(a.title), show: str(a.show), start: num(a.start), end: a.end === undefined ? undefined : num(a.end), episode_id: str(a.episode_id) || undefined, elapsed: num(a.elapsed) } : undefined,
      remote: rem.duration !== undefined ? { elapsed: num(rem.elapsed), duration: num(rem.duration) } : undefined,
    };
  } catch { return NO_FACTS; }
}

/** The story words the desk's writer has already fetched, by route: the deck's start uses them, so a
 *  pump never waits on the network (an answer that waits is let go and its deck call with it). */
const wordCache = new Map<string, StoryWords>();
/** Coalesce concurrent /publications/resolve calls for the same story route (let-go safe). */
const storyInflight = new Map<string, { gen: number; p: Promise<StoryWords | undefined> }>();
const cacheWords = (route: string, words: StoryWords): void => {
  wordCache.delete(route); wordCache.set(route, words);
  while (wordCache.size > 48) { const first = wordCache.keys().next().value as string | undefined; if (first === undefined) break; wordCache.delete(first); }
};

/** A story's words from its resolve bundle without parsing the bundle: one JSON.parse of a 1.4 MB
 *  bundle is over Exact's turn budget on the phone and the radio is refused (`story-text.ts`).
 *  The reader page still parses it for its blocks and citations. */
async function storyText(route: string, storage?: Store): Promise<StoryWords | undefined> {
  // The server's route (`/pub/texture/…`), not the app's address (`pub:…`): the plan hands the
  // route, and a caller that hands the address loses its scheme here.
  const path = route.startsWith('pub:') ? route.slice(4) : route;
  const held = wordCache.get(path);
  if (held) { recordCache('story_words', true); return held; }
  // The story the phone already holds whole (the content store's sync, content.ts): spoken from the phone, with no request. A relaunch whose queue is paper stories starts at once, and offline.
  const kept = await heldWords(path, storage);
  if (kept) { recordCache('story_words', true); cacheWords(path, kept); return kept; }
  const gen = accountGeneration();
  const shared = storyInflight.get(path);
  if (shared && shared.gen === gen) {
    try { return await shared.p; }
    catch (e) { if (!refusedHere(e)) throw e; /* starter answer was let go: fetch inside this answer */ }
  }
  recordCache('story_words', false);
  let mine!: Promise<StoryWords | undefined>;
  mine = getText('/api/platform/publications/resolve', { route: path })
    .then((raw) => {
      const words = storyWords(raw);
      if (words && gen === accountGeneration()) cacheWords(path, words);
      return words;
    })
    .finally(() => { if (storyInflight.get(path)?.p === mine) storyInflight.delete(path); });
  storyInflight.set(path, { gen, p: mine });
  return mine;
}

/** A story's words from the content store (`pub:<route>`), or undefined when the phone does not hold it (or the store cannot be read: the network is asked then). */
async function heldWords(path: string, storage: Store | undefined): Promise<StoryWords | undefined> {
  if (!storage) return undefined;
  let it: Awaited<ReturnType<typeof contentAt>>;
  try { it = await contentAt(storage as never, 'pub:' + path); } catch (e) { if (refusedHere(e)) throw e; return undefined; }
  if (!it || it.kind !== 'story' || it.text.trim() === '') return undefined;
  const paragraphs = storyParagraphs(it.text.split('\n').join('\n\n'));          // the store keeps one readable line per paragraph (content.ts `storyText`)
  if (paragraphs.length === 0) return undefined;
  const artwork = firstImageOf(it.text);
  return artwork === '' ? { title: it.title, paragraphs } : { title: it.title, paragraphs, artwork };
}

function resolvers(state: Radio): Partial<Resolvers> {
  const storage = state.storage;
  return {
    story: async (route) => {
      const words = await storyText(route, storage);
      const image = state.front.images.get(route);
      return words && !words.image && image ? { ...words, artwork: image.url, image } : words;
    },
    artwork: (episodeId, show) => episodeArtwork(episodeId, show),
    clipRecordSync: (clipId) => clipRecordFor(clipId),
    clipRecord: (clipId, route) => ensureClipRecord(clipId, route),
    // The same show's podcast episode for a queued YouTube video, from the episodes already in memory (shows-normalize.ts); the lock-screen audio for it, never a request.
    twin: (v) => findAudioTwin({ title: v.title, channel: v.channel, publishedAt: v.publishedAt ?? videoPublishedOf(v.entryId, v.videoId) }, cachedCandidates()) ?? undefined,
    webPage: async (url, title) => {
      const res = await fetch(url, { method: 'GET', headers: { accept: 'text/html' } } as RequestInit);
      if (!res.ok) return undefined;
      const text = htmlToText(await res.text()).split(/\n{2,}/).map((p) => p.replace(/\s+/g, ' ').trim()).filter((p) => p !== '');
      return text.length ? { title, paragraphs: text } : undefined;
    },
    // A book's words normally come inline via radioHandWords (`provided`), and this fallback resolves persisted/queued `document` entries after a relaunch or cross-device sync.
    book: async (id, at) => importedWords(id, at, storage as never),
    take: async (id) => {
      const dest = `app:/cache/files/take-${id}/audio.m4a`;
      try { await authedToFile(`/api/platform/takes/${encodeURIComponent(id)}/audio`, dest, storage as never); return { url: dest }; } catch { return undefined; }
    },
    file: async (address) => {
      // Files audio is brought to the phone by the Files page's own open (the cache folder `app:/cache/files/<key>/<name>`); the deck turns that address into the file.
      const info = await fileOpen({ address }, storage as never);
      return info.status === 'ready' && info.local.startsWith('app:/cache/files/') ? { url: info.local } : undefined;
    },
  };
}

function mergeArchive(archive: Archive, incoming: Story[]): number {
  if (incoming === archive.stories) return 0;
  let added = 0;
  let idxByKey: Map<string, number> | undefined;
  for (const s of incoming) {
    const ck = canonicalRoute(s.route);
    if (ck === '') continue;
    const prev = archive.byRoute.get(ck);
    if (!prev) {
      if (idxByKey) idxByKey.set(ck, archive.stories.length);
      archive.stories.push(s);
      added += 1;
    } else if (prev !== s) {
      if (!idxByKey) {
        idxByKey = new Map();
        for (let i = 0; i < archive.stories.length; i++) idxByKey.set(canonicalRoute(archive.stories[i].route), i);
      }
      const idx = idxByKey.get(ck);
      if (idx !== undefined) archive.stories[idx] = s;
    }
    archive.byRoute.set(ck, s);
  }
  return added;
}

function recentSectionsOf(state: Radio): string[] {
  const out: string[] = [];
  const entries = state.rt.store.sheet.entries;
  for (let i = entries.length - 1; i >= 0 && out.length < 2; i--) {
    const e = entries[i];
    if (e.kind === 'opening' || e.kind === 'transition' || e.kind === 'answer' || e.kind === 'result') continue;
    const ref = e.source?.ref ?? '';
    if (!ref.startsWith('pub:')) continue;
    const s = state.archive.byRoute.get(canonicalRoute(ref));
    if (s && s.section !== '') out.unshift(s.section);
  }
  return out;
}

function refreshFrontOrder(state: Radio): void {
  if (state.archive.stories.length === 0) return;
  const now = clock.ms;
  const ranked = rankStoriesForListening(state.archive.stories, now, state.taste, state.surveyPicks, recentSectionsOf(state));
  state.front.stories = ranked.map((s) => ({ route: s.route, title: s.title }));
}

function storyMetaOfEntry(state: Radio, entry: Entry): StoryMeta | null {
  if (entry.kind === 'opening' || entry.kind === 'transition' || entry.kind === 'answer' || entry.kind === 'result') return null;
  if (entry.kind === 'clip' || entry.source?.clip_id) {
    const id = entry.source?.clip_id?.trim() || (entry.source?.ref.startsWith('clip:') ? entry.source.ref.slice(5).split('#')[0].trim() : '');
    if (id === '') return null;
    const pubCite = (entry.cites ?? []).find((c) => c.ref.startsWith('pub:'));
    const story = pubCite ? state.archive.byRoute.get(canonicalRoute(pubCite.ref)) : undefined;
    return {
      key: 'clip:' + id,
      ...(story?.section ? { section: story.section } : {}),
      ...(story?.sections.length ? { sections: story.sections } : {}),
      ...(story?.entities.length ? { entities: story.entities } : {}),
      kind: 'clip',
      ...(entry.source?.label ? { show: entry.source.label } : {}),
    };
  }
  const ref = entry.source?.ref ?? '';
  if (ref.startsWith('pub:')) {
    const ck = canonicalRoute(ref);
    const story = state.archive.byRoute.get(ck);
    if (story) return storyMetaOf(story);
    return ck === '' ? null : { key: ck, kind: 'news' };
  }
  const pubCite = (entry.cites ?? []).find((c) => c.ref.startsWith('pub:'));
  if (pubCite) {
    const ck = canonicalRoute(pubCite.ref);
    const story = state.archive.byRoute.get(ck);
    if (story) return storyMetaOf(story);
    return ck === '' ? null : { key: ck, kind: 'news' };
  }
  if (entry.kind === 'episode' || entry.kind === 'video' || entry.kind === 'take') {
    const key = ref.trim();
    if (key === '') return null;
    return { key, kind: entry.kind, ...(entry.source?.label ? { show: entry.source.label } : {}) };
  }
  return null;
}

function refreshFrontOrderIfDirty(state: Radio): void {
  if (!state.frontOrderDirty) return;
  state.frontOrderDirty = false;
  refreshFrontOrder(state);
}

const MAX_PENDING_SIGNALS = 200;
const MAX_FORECASTS = 200;

function recordStartForecast(state: Radio, entry: Entry): void {
  if (!state.tasteLoaded || entry.id === '' || entry.id === state.rt.tookUp || state.forecasts.has(entry.id)) return;
  const meta = storyMetaOfEntry(state, entry);
  if (!meta) return;
  const p = predictMetaEngagement(meta, state.taste, state.surveyPicks, clock.ms);
  state.forecasts.set(entry.id, p);
  while (state.forecasts.size > MAX_FORECASTS) {
    const oldest = state.forecasts.keys().next().value as string | undefined;
    if (oldest === undefined) break;
    state.forecasts.delete(oldest);
  }
}

function recordRadioSignal(state: Radio, kind: SignalKind, entry: Entry | undefined, report?: AirReport): void {
  if (!entry) return;
  let predictedProb: number | undefined;
  let skipCalibration = false;
  if (kind === 'heard' || kind === 'skipped') {
    const f = state.forecasts.get(entry.id);
    state.forecasts.delete(entry.id);
    if (f !== undefined) predictedProb = f;
    else skipCalibration = true;
  } else if (kind === 'failed' || kind === 'cut' || kind === 'removed' || kind === 'cleared') {
    state.forecasts.delete(entry.id);
  }
  const meta = storyMetaOfEntry(state, entry);
  if (!meta) return;
  const ev: SignalEvent = {
    kind,
    meta,
    now: clock.ms,
    seconds: report?.seconds,
    block: report?.block,
    estSeconds: entry.est_seconds,
    survey: state.surveyPicks,
    ...(predictedProb !== undefined ? { predictedProb } : {}),
    ...(skipCalibration ? { skipCalibration: true } : {}),
  };
  state.taste = recordSignal(state.taste, ev);
  if (!state.tasteLoaded) {
    state.pendingSignals.push(ev);
    if (state.pendingSignals.length > MAX_PENDING_SIGNALS) state.pendingSignals.splice(0, state.pendingSignals.length - MAX_PENDING_SIGNALS);
  }
  state.tasteRev += 1;
  state.tasteDirty = true;
  state.frontOrderDirty = true;
}

/** Ledger-only seen update (no scores, no calibration): adds absent canonical keys without double-counting on relaunch or colliding with synchronous director hooks. */
function recordSeenOnly(state: Radio, entry: Entry | undefined, outcome: SeenOutcome): void {
  if (!entry) return;
  const meta = storyMetaOfEntry(state, entry);
  if (!meta || meta.key === '') return;
  const now = clock.ms;
  const next = markSeenOnly(state.taste, meta.key, outcome, now);
  if (next === state.taste) return;
  state.taste = next;
  if (!state.tasteLoaded) {
    state.pendingSeen.push({ key: meta.key, outcome, now });
    if (state.pendingSeen.length > MAX_PENDING_SIGNALS) state.pendingSeen.splice(0, state.pendingSeen.length - MAX_PENDING_SIGNALS);
  } else {
    state.tasteRev += 1;
    state.tasteDirty = true;
  }
  state.frontOrderDirty = true;
}

/** Catch heard/skipped/cut/failed entries that bypassed director hooks (relaunch journal recovery, playNow cuts, voice-queue ops) before trimTail evicts them. Updates seen ledger only (zero score/calibration inflation). */
function syncSeenFromSheet(state: Radio): void {
  for (const e of state.rt.store.sheet.entries) {
    if (e.state !== 'heard' && e.state !== 'skipped') continue;
    const endedOutcome = e.ended?.outcome;
    if (endedOutcome === 'cut' || endedOutcome === 'left') state.forecasts.delete(e.id);
    const outcome: SeenOutcome = endedOutcome === 'failed'
      ? 'failed'
      : e.state === 'skipped' || endedOutcome === 'cut' || endedOutcome === 'left'
        ? 'skipped'
        : 'heard';
    recordSeenOnly(state, e, outcome);
  }
}

async function ensureTasteLoaded(r: Radio, storage: Store | undefined, force = false): Promise<void> {
  const curSurveySeq = surveyWriteSeq();
  const needSurvey = !r.surveyLoaded || r.surveySeq !== curSurveySeq;
  const canTryTaste = !r.tasteLoaded && (force || (r.tasteReadFails < RESTORE_TRIES && (r.tasteRetryAt === 0 || flagNow(r) >= r.tasteRetryAt)));
  if (!canTryTaste && !needSurvey) return;
  const gen = accountGeneration();
  if (canTryTaste) {
    const res = await readTasteStrict(storage as never);
    if (radio !== r || gen !== accountGeneration()) return;
    if (res.ok && !r.tasteLoaded) {
      const pending = r.pendingSignals.splice(0);
      const pendingSeen = r.pendingSeen.splice(0);
      let merged = res.state;
      let dirty = false;
      for (const ev of pending) { merged = recordSignal(merged, ev); dirty = true; }
      for (const s of pendingSeen) {
        const next = markSeenOnly(merged, s.key, s.outcome, s.now);
        if (next !== merged) { merged = next; dirty = true; }
      }
      r.taste = merged;
      r.tasteReadFails = 0;
      r.tasteRetryAt = 0;
      r.tasteLoaded = true;
      r.frontOrderDirty = true;
      r.writer?.listenerActed();
      if (dirty) { r.tasteRev += 1; r.tasteDirty = true; }
    } else if (!res.ok && !r.tasteLoaded) {
      const now = flagNow(r);
      if (res.refused) {
        r.tasteRetryAt = 0;
      } else if (r.tasteRetryAt === 0 || now >= r.tasteRetryAt) {
        r.tasteReadFails += 1;
        r.tasteRetryAt = now + Math.min(BACKOFF_MAX_MS, BACKOFF_BASE_MS * 2 ** (r.tasteReadFails - 1));
      }
    }
  }
  if (needSurvey) {
    if (!storage) {
      r.surveyLoaded = true;
      r.surveySeq = curSurveySeq;
    } else {
      const readGen = ++r.surveyReadGen;
      const readSeq = surveyWriteSeq();
      try {
        const raw = new TextDecoder().decode(await storage.fs.readFile(SURVEY_FILE));
        if (radio !== r || gen !== accountGeneration() || readGen !== r.surveyReadGen || readSeq !== surveyWriteSeq()) return;
        const picks = parseSurvey(raw).picks;
        const changed = picks.length !== r.surveyPicks.length || picks.some((p, i) => p.label !== r.surveyPicks[i]?.label || p.level !== r.surveyPicks[i]?.level);
        r.surveyPicks = picks;
        r.surveyLoaded = true;
        r.surveySeq = readSeq;
        if (changed) r.frontOrderDirty = true;
      } catch (e) {
        if (radio !== r || gen !== accountGeneration() || readGen !== r.surveyReadGen || readSeq !== surveyWriteSeq()) return;
        if (absent(e)) {
          if (r.surveyPicks.length > 0) { r.surveyPicks = []; r.frontOrderDirty = true; }
          r.surveyLoaded = true;
          r.surveySeq = readSeq;
        }
      }
    }
  }
  refreshFrontOrderIfDirty(r);
}

async function flushTaste(r: Radio): Promise<void> {
  syncSeenFromSheet(r);
  refreshFrontOrderIfDirty(r);
  if (!r.tasteLoaded || !r.tasteDirty || !r.storage) return;
  const run = async (): Promise<void> => {
    while (radio === r && r.tasteLoaded && r.storage && r.tasteDirty) {
      const rev = r.tasteRev;
      const snap = r.taste;
      r.tasteDirty = false;
      const ok = await writeTaste(r.gen, r.storage as never, snap);
      if (!ok) {
        if (radio === r) r.tasteDirty = true;
        return;
      }
      if (r.tasteRev === rev) return;
      r.tasteDirty = true;
    }
  };
  const next = r.tasteFlushChain.then(run, run);
  r.tasteFlushChain = next.catch(() => undefined);
  await next;
}

const MAX_ARCHIVE_STORIES = 2500;
const MAX_DEEPEN_FETCHES = 5;
function pruneArchive(archive: Archive, skip: ReadonlySet<string>, front?: Radio['front']): void {
  if (archive.stories.length <= MAX_ARCHIVE_STORIES) return;
  const unseen: Story[] = [];
  const seen: Story[] = [];
  for (const s of archive.stories) {
    const ck = canonicalRoute(s.route);
    if (ck === '') continue;
    if (skip.has(ck)) seen.push(s);
    else unseen.push(s);
  }
  let kept: Story[];
  if (unseen.length >= MAX_ARCHIVE_STORIES) {
    unseen.sort((a, b) => (b.updated ?? 0) - (a.updated ?? 0));
    kept = unseen.slice(0, MAX_ARCHIVE_STORIES);
  } else {
    kept = [...unseen, ...seen.slice(-(MAX_ARCHIVE_STORIES - unseen.length))];
  }
  archive.stories = kept;
  archive.byRoute = new Map(kept.map((s) => [canonicalRoute(s.route), s]));
  if (front) {
    for (const k of Object.keys(front.published)) if (!archive.byRoute.has(canonicalRoute(k))) delete front.published[k];
    for (const k of Object.keys(front.versions)) if (!archive.byRoute.has(canonicalRoute(k))) delete front.versions[k];
    for (const k of front.images.keys()) if (!archive.byRoute.has(canonicalRoute(k))) front.images.delete(k);
  }
}

async function makeRadio(storage: Store | undefined, native: NativeReader | undefined): Promise<Radio> {
  const archive: Archive = { stories: [], byRoute: new Map(), newsCursor: '', newsExhausted: false, newsInitialized: false, magCursor: '', magExhausted: false, morePending: false };
  const state: Radio = { frontFresh: false, frontTriedAt: -1, lastRadioTick: 0, restoreFails: 0, restoreTold: false, pulses: 0, beatHalfSec: -1, gen: accountGeneration(), setKey: '', rt: undefined as never, writer: undefined as never, storage, web: { url: '' }, inbox: [], takeList: [], front: { at: 0, published: {}, versions: {}, lines: [], images: new Map(), stories: [] }, archive, taste: freshTaste(), tasteLoaded: !storage, tasteReadFails: 0, tasteRetryAt: 0, surveyLoaded: !storage, surveySeq: surveyWriteSeq(), surveyReadGen: 0, tasteDirty: false, tasteRev: 0, tasteFlushChain: Promise.resolve(), forecasts: new Map(), frontOrderDirty: false, pendingSignals: [], pendingSeen: [], surveyPicks: [], tick: 0, beat: 0, started: false, ready: false, readySince: 0, fetchFront: undefined as never, native, launchBootNoted: false, launchContentNoted: false, launchRestoredNoted: false };
  const rt = new RadioRuntime({
    deck: deckPort(), storage: runStorage(storage), poster: routePoster(signedInRequester(authedJSON)), generation: accountGeneration, backoffNow: () => flagNow(state), resolvers: resolvers(state), hasWords: (route) => wordCache.has(route), prefetchWords: async (route) => { await storyText(route, storage); }, place: placeStorage(storage),
    native: { facts: () => readFacts(state) },
    fill: (removed) => {
      if (!state.tasteLoaded) return [];
      syncSeenFromSheet(state);
      refreshFrontOrderIfDirty(state);
      return frontFill(state.front.stories, state.rt.store.sheet.entries, undefined, removed, seenRouteSet(state.taste));
    },
    onListenerSignal: (ev) => { recordRadioSignal(state, ev.kind, ev.entry, ev.report); },
    onEntryStarted: (entry) => { armWriter(state); recordStartForecast(state, entry); },
    onChange: () => { state.tick += 1; },
  });
  state.rt = rt;
  applySettleCapForTest(state);
  if (!storage) rt.markRestored();                                // no storage (a host without app storage, a test): there is no file to read
  const front = async (timeoutMs?: number): Promise<unknown> => {
    let body: unknown, stories: Story[];
    try {
      const page = await fetchFrontPage({ limit: LIST_LIMIT, timeoutMs });
      body = page.body;
      await yieldTurn('front list received');
      stories = page.stories;
      state.archive.newsCursor = state.archive.newsInitialized ? state.archive.newsCursor : page.nextCursor;
      if (!state.archive.newsInitialized) {
        state.archive.newsExhausted = page.nextCursor === '';
        state.archive.newsInitialized = true;
      }
      state.frontFresh = true;
    } catch (e) {
      // Offline: the radio opens from the paper's last good front list (paper.ts keeps it for an offline start) and the desk is not asked; the error stands for the caller.
      stories = (await listing('', storage as never)).stories;
      if (stories.length === 0) throw e;
      body = undefined;
    }
    useStories(state, stories);
    if (body === undefined) throw new Error('offline: the last front page');
    return body;
  };
  const moreFront = async (minUnseen: number): Promise<Story[]> => {
    state.archive.morePending = false;
    let fetchFailed = false;
    const skipNow = (): Set<string> => {
      const skip = toldCanonicalRoutes(rt.store.sheet.entries);
      for (const k of seenRouteSet(state.taste)) skip.add(canonicalRoute(k));
      return skip;
    };
    const countUnseen = (): number => {
      const skip = skipNow();
      let n = 0;
      for (const s of state.archive.stories) {
        if (s.title.trim() === '' || s.dek.trim() === '') continue;
        const ck = canonicalRoute(s.route);
        if (ck === '' || !validRoute(s.route)) continue;
        if (!skip.has(ck)) n += 1;
      }
      return n;
    };
    for (let fetches = 0; fetches < MAX_DEEPEN_FETCHES && countUnseen() < minUnseen; fetches++) {
      if (!state.archive.newsExhausted && state.archive.newsCursor !== '') {
        const prev = state.archive.newsCursor;
        try {
          const page = await fetchFrontPage({ limit: LIST_LIMIT, cursor: prev });
          mergeArchive(state.archive, page.stories);
          state.archive.newsCursor = page.nextCursor;
          if (page.nextCursor === '' || page.nextCursor === prev) state.archive.newsExhausted = true;
        } catch { fetchFailed = true; break; }
      } else if (!state.archive.magExhausted) {
        const prev = state.archive.magCursor;
        try {
          const page = await fetchFrontPage({ limit: LIST_LIMIT, section: MAGAZINE, cursor: prev || undefined });
          mergeArchive(state.archive, page.stories);
          state.archive.magCursor = page.nextCursor;
          if (page.nextCursor === '' || page.nextCursor === prev) state.archive.magExhausted = true;
        } catch { fetchFailed = true; break; }
      } else break;
    }
    state.archive.morePending = !fetchFailed && countUnseen() < minUnseen && ((!state.archive.newsExhausted && state.archive.newsCursor !== '') || !state.archive.magExhausted);
    pruneArchive(state.archive, skipNow(), state.front);
    useStories(state, state.archive.stories, false);
    return state.archive.stories;
  };
  state.fetchFront = front;
  state.writer = new Writer({
    rt, front,
    texts: async (routes) => {
      // the writer sends the first 8 KB of each: the rest of a 1.6 MB story is not read
      const out: Record<string, string[]> = {};
      const limitMs = testTimeouts?.writerFetchMs ?? 3000;
      let timer: ReturnType<typeof setTimeout> | undefined;
      try {
        await Promise.race([Promise.all(routes.map(async (r) => { try { const w = await storyText(r, storage); if (!w) return; const ps: string[] = []; let n = 0; for (const p of w.paragraphs) { ps.push(p); n += p.length; if (n > 24 * 1024) break; } out[r] = ps; } catch { /* goes without text */ } })), new Promise((res) => { timer = setTimeout(res, limitMs); })]);
      } finally { if (timer !== undefined) clearTimeout(timer); }
      return out;
    },
    clips: async () => {
      const limitMs = testTimeouts?.writerFetchMs ?? 3000;
      let timer: ReturnType<typeof setTimeout> | undefined;
      try {
        return await Promise.race([heldClips(), new Promise<Clip[]>((res) => { timer = setTimeout(() => res([]), limitMs); })]);     // a late set is merged for the next ask; this one goes without
      } finally { if (timer !== undefined) clearTimeout(timer); }
    },
    takes: async () => {
      let takes: Take[] = []; let kept: Kept = await loadKept(storage as never);
      try { takes = takesOf((await seamNet('GET', '/api/platform/takes', { query: { limit: 50 } })).json); } catch { /* none offered */ }
      state.takeList = takes;                                      // what the page shows of a take on air (its transcript and its record)
      return { takes, kept };
    },
    edition: async () => '',
    mode: () => deskMode(),                                          // no account: the paper plays in its own order and nothing goes to a model (consent.ts)
    seenRoutes: () => { syncSeenFromSheet(state); return seenRouteSet(state.taste); },
    seenReady: () => state.tasteLoaded,
    rankListening: (stories, now) => rankStoriesForListening(stories, now, state.taste, state.surveyPicks, recentSectionsOf(state)),
    moreFront,
    hasMoreFront: () => state.archive.morePending,
    // The offline story fill: the stories the phone holds whole (content-run.ts), as the Swift LocalStories gave them; the entry builder is runsheet-entries.ts.
    offlineFill: async () => {
      const entries = rt.store.sheet.entries;
      const told = entries.filter((e) => e.state !== 'ahead').map((e) => e.title), held = new Set(entries.map((e) => e.id));
      const skip = toldCanonicalRoutes(entries);
      for (const k of seenRouteSet(state.taste)) skip.add(canonicalRoute(k));
      return (await offlineStories(storage as never, { told, held, limit: FILL_STORIES, skip: (addr) => { const ck = canonicalRoute(addr); return ck !== '' && skip.has(ck); } }))
        .map((l) => heldStory(l.id, l.title, l.text, l.address));
    },
    post: async (body) => {
      try { return await authedText(PROGRAMME_PATH, { method: 'POST', body }); }
      catch (e) { throw Object.assign(e as Error, { kind: programmeFailKind(e) }); }
    },
    now: clockNow, tz: () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC', requestId: () => 'radio-' + mintId('').slice(0, 12), generation: accountGeneration,
  });
  // The writer is asked from the pulse (radioPulse awaits it): a fetch started from a hook inside some other answer, and carried on after that answer ended, is never run (Exact: "fetch() called outside an answer").
  return state;
}

/** The radio's copy of a front list: the opening's headlines, the fill (what plays when nothing is ahead: taste-ranked for listening, cold-start identical to the paper's weight), and the voice's candidates. */
function useStories(state: Radio, stories: Story[], updateLines = true): void {
  const now = clock.ms;
  mergeArchive(state.archive, stories);
  if (state.archive.stories.length > MAX_ARCHIVE_STORIES) {
    const skip = toldCanonicalRoutes(state.rt.store.sheet.entries);
    for (const k of seenRouteSet(state.taste)) skip.add(canonicalRoute(k));
    pruneArchive(state.archive, skip, state.front);
  }
  if (updateLines) {
    state.front.at = now / 1000;
    state.front.lines = stories.slice(0, 10).map((s) => ({ title: s.title, dek: s.dek }));
  }
  for (const story of stories) {
    if (story.updated !== null) state.front.published[story.route] = story.updated / 1000;
    state.front.versions[story.route] = story.versions;
    if (story.image) state.front.images.set(story.route, story.image);
  }
  refreshFrontOrder(state);
}

/** The front list the phone already holds (the paper's last good one, paper.ts), with no request: what the radio starts from. A fresh one comes in the background (`radioWrite`). */
async function useHeldFront(r: Radio): Promise<void> {
  if (r.front.lines.length > 0) return;
  let stories: Story[] = [];
  try { stories = await heldFront(r.storage as never); } catch { /* none held */ }
  if (stories.length > 0 && r.front.lines.length === 0) useStories(r, stories);
}

/** A fresh front list is wanted (the radio started from the held one, or from none) and not asked lately: `radioWrite` asks it, off the path to the first sound. Device time; once a minute at most. */
export const FRONT_RETRY_MS = 60_000;
const frontDue = (r: Radio): boolean => r.started && !r.frontFresh && (r.frontTriedAt < 0 || (clock.ms > 0 && clock.ms - r.frontTriedAt >= FRONT_RETRY_MS));

/** Ends the turn (Exact gives one about 100 ms of CPU; Bun has no scheduler). */
const yieldTurn = (label: string): Promise<void> => lapYield(`bridge: ${label}`);

/** The radio of this process, made once. It is NOT restored here: a source (the pulse, the screens' reads) only reads, and an answer that is let go must not start the once-a-launch restore
 *  (docs/problems/radio-restore-empty-after-let-go-2026-11-25.md). Mutations take it through `workRadio`, which restores first.
 *  `read` false: the screens' reads (the queue, the bar's run, the page's facts) need what the pulse just read, not their own native call for it. Mutations and the pulse read (the device's time first). */
export async function getRadio(storage: Store | undefined, native: NativeReader | undefined, read = true): Promise<Radio> {
  if (!radio) radio = await makeRadio(storage, native);
  const r = radio;                                          // held locally: a sign-out (`wipeRadio`) clears the module's variable at any await below
  if (read) { const f = await readFacts(r); if (f !== NO_FACTS) r.rt.useFacts(f); }      // the device's time first: nothing below may run on a stale clock; the runtime keeps what was read
  if (radio !== r) {                                          // signed out meanwhile: this radio is the old account's. What native handed over in that read was drained from native: it goes to the radio that replaced this one, not into the one discarded (review B1-10)
    const next = await getRadio(storage, native, read); next.inbox.unshift(...r.inbox); r.inbox = []; return next;
  }
  return r;
}

/** Pure read-only fast-boot preview of SHEET_FILE before `radioHold` finishes restoring: lets `radioPage` paint the saved on-air card and Up next queue on the very first frame without mutating store/deck state. Never shares an in-flight promise across Exact answers (`docs/reference/exact/answers-let-go.md`): only resolved values (or `ENOENT` negative cache) are kept on `Radio`. */
async function peekBootSheet(r: Radio, storage: Store | undefined): Promise<Sheet | undefined> {
  if (r.rt.restored || !storage || sheetFileStuck) return undefined;
  const gen = accountGeneration();
  if (r.bootPreview && r.bootPreview.gen === gen) return r.bootPreview.sheet;
  if (r.bootPreviewMissing === gen) return undefined;
  try {
    const raw = new TextDecoder().decode(await storage.fs.readFile(SHEET_FILE));
    if (!raw || radio !== r || r.rt.restored || gen !== accountGeneration()) return undefined;
    const parsed = JSON.parse(raw) as { sheet?: unknown };
    const sheet = decodeSheet(parsed.sheet);
    if (radio === r && !r.rt.restored && gen === accountGeneration()) r.bootPreview = { gen, raw, sheet };
    return sheet;
  } catch (e) {
    if (absent(e) && !refusedHere(e) && radio === r && gen === accountGeneration()) r.bootPreviewMissing = gen;
    return undefined;
  }
}

/** The sheet from its file, once per radio, in the mutation that asks (a mutation is not let go by the next pulse). The outcome is the runtime's value (`rt.restored`); a read that fails leaves it
 *  false, and the pulse keeps saying `hold` until a hold restores it. Never a kept promise: another answer's refusal must not become this one's empty sheet. */
async function restoreOf(r: Radio, storage: Store | undefined): Promise<boolean> {
  if (r.rt.restored) return true;
  if (sheetFileStuck) { r.bootPreview = undefined; try { await storage?.fs.rm(SHEET_FILE); sheetFileStuck = false; } catch { /* still there: not read either */ } r.rt.markRestored(); await ensureTasteLoaded(r, storage); return true; }
  const preloaded = r.bootPreview && r.bootPreview.gen === accountGeneration() ? r.bootPreview.raw : undefined;
  try {
    await r.rt.restore(preloaded);
    r.bootPreview = undefined;
    syncSeenFromSheet(r);
    await ensureTasteLoaded(r, storage);
    syncSeenFromSheet(r);
    if (!r.launchRestoredNoted) { r.launchRestoredNoted = true; recordPlayback('recover', { reason: 'launch_restored', at: clock.ms }); }
    return true;
  }
  catch (e) {
    r.bootPreview = undefined;
    const why = e instanceof Error ? e.message : String(e);
    // A refusal is this answer let go, not the file: it passes, and is not counted. A read that fails as the disk's own failure is counted, and a refusal of the grant itself (`denied`, `unsupported`,
    // `bake`: storage.js `storageError`) will not pass: then, or after RESTORE_TRIES failures, the file is moved aside (kept for a person to look at) and the radio starts with an empty sheet. One line
    // when it first fails and one when it gives up, not one a second.
    const permanent = !refusedHere(e) && ['denied', 'unsupported', 'bake'].includes(String((e as { code?: unknown } | null)?.code ?? ''));
    if (!refusedHere(e)) r.restoreFails += 1;
    if (!permanent && (refusedHere(e) || r.restoreFails < RESTORE_TRIES)) {
      if (!r.restoreTold) { r.restoreTold = true; console.log(`radio: restore: the run sheet could not be read yet (${why}); the next hold reads it again`); }
      return false;
    }
    let kept = 'it could not be moved aside, and the next save replaces it';
    if (storage?.fs.rename) {
      try { await storage.fs.rename(SHEET_FILE, SHEET_BAD_FILE); kept = `it is kept as ${SHEET_BAD_FILE}`; }
      catch (m) { if (refusedHere(m)) return false; /* the next hold gives up again, as itself */ }
    }
    r.rt.markRestored();
    await ensureTasteLoaded(r, storage);
    console.log(`radio: restore: the run sheet could not be read (${why}; ${r.restoreFails} failed read${r.restoreFails === 1 ? '' : 's'}): ${kept}, and the radio starts with an empty sheet`);
    return true;
  }
}

/** The radio for a mutation that changes the sheet or acts on it: restored first, so an act never lands on an empty sheet the file then replaces. A sheet that cannot be read yet refuses the act. */
async function workRadio(storage: Store | undefined, native: NativeReader | undefined): Promise<Radio> {
  const r = await getRadio(storage, native);
  if (!(await restoreOf(r, storage))) throw new Error('The radio is still reading its list. Try again in a moment.');
  await ensureTasteLoaded(r, storage, true);
  await ensureVoiceChoice(r.storage as never);                                // the saved Reading Voice before any speech starts (persisted across a page reload)
  await turnEnd();
  return radio === r ? r : workRadio(storage, native);
}

/** Ends the turn before the expensive half of a mutation: Exact allows about 100 ms of CPU per turn, and a
 *  first tap restores and parses the sheet (over 100 ms on the phone). The mutation still completes; it needs
 *  its own turn rather than being refused. */
const turnEnd = async (): Promise<void> => {
  const sc = (globalThis as { scheduler?: { yield?: () => Promise<void> } }).scheduler;
  if (sc?.yield) { await sc.yield(); resetLapClock(); }
};

// ---- the entries the screens ask for ----

/** An entry from the words a screen sends: `kind` story (ref a route or a pub: address), page (a web address), file (an address in Files). */
export function requestEntry(kind: string, ref: string, title: string): Entry | undefined {
  switch (kind) {
    case 'story': { const r = ref.startsWith('pub:') ? ref.slice(4) : ref; return r === '' ? undefined : paperStory(r, title); }
    case 'page': return ref === '' ? undefined : webPage(ref, title);
    case 'file': return ref.startsWith('file:') ? filesAudio(ref, title === '' ? decodeURIComponent(ref.split('/').pop() ?? '').replace(/\.[^.]+$/, '') : title) : undefined;
    default: return undefined;
  }
}

/** Words for a page's own text: paragraphs split on blank lines, the headline read first. */
export function listenWords(title: string, text: string): StoryWords | undefined {
  const ps = stripCitations(text).split(/\n\s*\n/).map((p) => p.replace(/\s+/g, ' ').trim()).filter((p) => p !== '');
  if (ps.length === 0) return undefined;
  const head = stripCitations(title).trim();
  if (head !== '' && ps[0].toLowerCase() !== head.toLowerCase()) ps.unshift(head);
  return { title: head, paragraphs: ps };
}

// ---- the sources and sends ----

export type Ack = { ok: boolean; message: string };
const ACK: Ack = { ok: true, message: '' };
/** Exactly queue-types.contract's QueueInfo: a field the shape does not name empties the page. */
export type QueueAnswer = { current: string; currentKind: string; audio: boolean; playing: boolean; clip: boolean; keepTitle: string; canOpenEpisode: boolean; elapsed: number; duration: number; elapsedLabel: string; remainingLabel: string; fraction: number; message: string; notice: string; writing: boolean; dry: boolean; webUrl: string; webHost: string };
const host = (u: string): string => { try { return new URL(u).host; } catch { return u; } };

/** What the screens read (queue.contract's QueueInfo): the runtime's view and the page the bar opened. */
export async function queueView(storage: Store | undefined, native: NativeReader | undefined): Promise<QueueAnswer> {
  const r = await getRadio(storage, native, false);
  const v = r.rt.view();
  return { current: v.current, currentKind: v.currentKind, audio: v.audio, playing: v.audio && v.playing, clip: v.clip, keepTitle: v.keepTitle, canOpenEpisode: v.canOpenEpisode, elapsed: v.elapsed, duration: v.duration, elapsedLabel: v.elapsedLabel, remainingLabel: v.remainingLabel, fraction: v.fraction,
    message: v.message, notice: v.notice, writing: v.writing, dry: v.dry, webUrl: r.web.url, webHost: r.web.url === '' ? '' : host(r.web.url) };
}

/** What the screens ask again on, and WHICH WORK IS DUE. The pulse only reads (the facts; the deck's state is the contract's `ds`, handed in) and says: it is asked again every second and an ask is let go when the next one comes
 *  (Exact: js/src/fetch.js "the answer was let go before this fetch"; host/web-js/ts-fetch.js `letGo`), so a pulse that began work with several native calls or a fetch lost it half done.
 *  The work is in mutations, which stay until they are done: `radioHold` (the sheet's restore from its file, what the voice handed over, the radio's start, the deck's journal and held list) and `radioWrite` (the desk's ask, the sheet's post).
 *  docs/reference/exact/answers-let-go.md; radio-pulse-rule.test.ts fails when this body fetches or pumps. */
export type Pulse = { tick: number; write: boolean; hold: boolean; live: boolean; beat: number; slow: boolean; refused: boolean; refusalSeq: number };
/** `deck`: the deck's state as the contract read it (spine.contract `ds`, the package source `deckState`, read once per radio tick): the pulse makes no deck call of its own. `radioTick`: the contract's tick so `holdFlag` keeps `hold: true` across same-tick `ds`/`rnote` arrivals without cancelling `holdKick`. */
export async function radioPulse(storage: Store | undefined, native: NativeReader | undefined, deck?: unknown, radioTick = 0): Promise<Pulse> {
  const r = await getRadio(storage, native);
  if (!r.launchBootNoted && clock.ms > 0) { r.launchBootNoted = true; recordPlayback('recover', { reason: 'launch_boot', at: clock.ms }); }
  const st = effectiveDeckState(deck);
  if (st) r.rt.seeDeck(st);                                                // the contract's placeholder (not read yet) leaves what was last known
  // The generation this RADIO was made under, not the one the pulse happens to read: a pulse that begins after the sign-out began reads the new generation while the radio still holds the old account's sheet, and
  // would carry a stamp native takes. A sign-out under way keeps the radio's own; one that was given up (or never wiped this radio) leaves it the same account's, so it takes the current one.
  if (!sealingBlocked() && !signOutUncertain() && r.gen !== accountGeneration()) r.gen = accountGeneration();
  const gen = r.gen;
  if (!r.ready) r.ready = await firstRunOver(storage as never);          // native's `ready` is only what a page's ask of `ob` told it: the start must not wait for that (set after getRadio: reading the facts sets it from native)
  if (startDue(r) && r.readySince === 0) r.readySince = clock.ms;
  const restored = r.rt.restored;                                          // until a hold has read the sheet, nothing is pushed or written from the empty one
  // the turn route's queue: pushed to native, which sends it with every turn (one call; the next pulse sets it again if this one is let go)
  const later = nativeLater();
  // Sent when it changed (the sheet's version, its length, what is on air): the whole sheet crossed the bridge every second, paused, idle or locked, for state that had not moved (review B2-1). A failed or let-go call leaves the key, so the next pulse sends again.
  const candidates = r.front.stories.slice(0, 40);                       // the paper's list the desk may add from (the turn's `candidates`: native sends it with every turn)
  const setKey = `${gen}|${r.rt.store.sheet.version}|${r.rt.store.sheet.entries.length}|${r.rt.store.onAir()?.id ?? ''}|${candidates.length}:${candidates.map((c) => c.route).join(',')}`;
  const responds = respondsOf(r.rt.store.onAir());
  if (later && restored && setKey !== r.setKey) { try { const ans = await later({ op: 'radioSet', gen, snapshot: turnQueueJSON(r.rt, 0), facts: voiceFacts(r.rt.store.sheet.entries), respondsRoute: responds?.route ?? '', respondsTitle: responds?.title ?? '', candidates }); if ((ans as { ok?: unknown } | null)?.ok !== false) r.setKey = setKey; else console.log(`radio: native refused the radioSet push (stamped ${gen}, the account moved on); it is sent again with the next pulse's stamp`); } catch { /* the next pulse sets it */ } }       // a push native refused (ok: false: stamped for an account that moved on) is not recorded as sent: the next pulse sends it again with that pulse's stamp
  const posting = r.rt.store.canPost;                                     // pending ops and not backing off (the route's Retry-After, or 30 s doubling): the pulse does not call for a post it would not make
  // `live`: something is sounding and the app is in front (native's `foreground`: with the screen off or the app away the audio plays on and nothing here asks again), so the position is moving and the screens that show it are asked again smoothly (spine.contract `posKey`). `beat` moves once per 500 ms bucket while it is, and not otherwise:
  // the key is the beat, so the screens are asked after THIS pulse's read of the deck (they never read a position older than the pulse that said so), and a pause or a hidden page leaves the key still.
  const seeing = r.rt.view();
  const live = (seeing.playing || seeing.starting) && r.rt.inFront();       // `starting` is read as often: sound beginning, or never coming, is seen here
  const halfSec = Math.floor(clock.ms / 500);
  if (live && (halfSec !== r.beatHalfSec || clock.ms <= 0)) { r.beat += 1; r.beatHalfSec = halfSec; }
  r.pulses += 1;
  const awaitingWords = r.rt.wantsWords();
  // A host with no player (Exact Web) never gets the entry on air into a deck, so `needsWork` would stay true and hold after hold be sent: nothing there asks for a pump or a programme.
  const noPlayer = r.rt.noPlayer();
  const writeDue = restored && !flagBusy(r, r.writeFlag) && (posting || frontDue(r) || (!noPlayer && (r.writer.wouldAsk() || awaitingWords)));
  if (writeDue) r.writeFlag = { phase: 'due', at: flagNow(r) };            // marked by the pulse that calls for it: a pulse computed before the mutation's body starts cannot call for a second send (the gate closing cancels the first's pending `after`)
  r.lastRadioTick = radioTick;
  const dsSeq = st?.seq ?? r.rt.deckSeq();
  const holdSig = `${r.tick}|${radioTick}`;
  const holdBusy = flagBusy(r, r.holdFlag, HOLD_DUE_STALE_MS, HOLD_RUNNING_STALE_MS);
  // Prevent a tight 1 ms hold loop when `radioHold` just finished on the exact same (r.tick, radioTick, ds.seq) with no unread journal lines, no new inbox, and no pending start (e.g. web host where deckPlay is NotSupportedError, or fire-and-forget deckPlay before native state updates).
  const holdDoneThisTick = r.lastHoldDone !== undefined && r.lastHoldDone.sig === holdSig && r.lastHoldDone.dsSeq === dsSeq && (flagNow(r) - r.lastHoldDone.at < 500) && r.inbox.length === 0 && !startDue(r) && !r.rt.hasUnreadJournal();
  // Keep `hold: true` while `holdFlag` is still `due` for the SAME `holdKey` (`rpulse.tick|radioTick`): when `ds` or `rnote` resolves milliseconds after boot, flipping `hold` to `false` cancelled `holdKick`'s pending `after(1, holdNow)` and stalled cold launch for HOLD_DUE_STALE_MS (2 s+). Once `radioHold` starts (`phase: 'running'`) or `holdKey` advances, `hold` turns `false` so no duplicate hold is sent.
  const holdSameDue = holdBusy && r.holdFlag?.phase === 'due' && r.holdFlag.key === holdSig;
  const tasteRetryDue = !r.tasteLoaded && r.storage !== undefined && r.tasteReadFails < RESTORE_TRIES && (r.tasteRetryAt === 0 || flagNow(r) >= r.tasteRetryAt);
  const holdDue = !holdDoneThisTick && (holdSameDue || (!holdBusy && (!restored || tasteRetryDue || r.inbox.length > 0 || startDue(r) || (!noPlayer && (r.rt.needsWork() || r.rt.placeDue())))));
  if (holdDue && !holdSameDue) r.holdFlag = { phase: 'due', at: flagNow(r), key: holdSig };
  const out = { tick: r.tick, write: writeDue, hold: holdDue, live, beat: r.beat, slow: false, refused: rejectedDigest() !== '', refusalSeq: refusalSequence() };
  // Never arm the 5 s idle clock (`radioClockSlow`) before restore + startup are complete: only once started (or already on air) and genuinely idle/paused/locked.
  const startupDone = restored && (r.started || r.rt.store.onAir() !== undefined);
  out.slow = startupDone && !out.live && !out.write && !out.hold && !r.writer.inFlight;          // nothing sounds in front, nothing is due: the clock asks again in five seconds, not one (what native has to say wakes it at once: the deck's seq and the radio note are keys of the pulse)
  const state = `restored=${restored} ready=${r.ready} started=${r.started} onAir=${r.rt.store.onAir() ? 'yes' : 'no'} write=${out.write} hold=${out.hold} ahead=${r.rt.store.ahead().length} inFlight=${r.writer.inFlight} lost=${r.rt.store.lostPending}`;
  if (state !== lastPulse) { lastPulse = state; console.log(`radio: pulse ${state}`); }
  return out;
}

/** The radio starts by itself when Autoradio opens (onboarding complete, no other audio on the phone), once a launch, from what the phone holds: it waits for no request. An entry the restore took up
 *  (on air at the kill) is that start already (`holdInner`). */
const startDue = (r: Radio): boolean => !r.started && r.ready && r.rt.restored && !r.rt.store.onAir();

/** The work the pulse says is due: the voice's messages, the radio's start, the pump (starts, the journal, the held list). A mutation: it is not let go when the next pulse is asked. */
let lastPulse = '';
/** The flags are the RADIO's (a sign-out replaces the radio and its flags go with it), and they go stale: a body whose continuation never runs (an answer let go) must not stop the radio for good. `running` after 260 s (just over the
 *  240 s at which a writer abandons its ask), `due` (called for, the mutation not started: the gate closed, the send never came) after 5 s. Device time; with none known, one pulse counts as a second. */
export const WORK_STALE_MS = 260_000, DUE_STALE_MS = 5_000;
/** A hold whose answer was let go must not stop the radio for the write's 260 s: it starts audio in the
 *  background and normally finishes in well under a second, so a running flag older than this is stale. */
export const HOLD_RUNNING_STALE_MS = 8_000;
/** A hold called for and not begun goes stale sooner than a write: the pulse that marked it may itself be let go (launch re-asks it often), and the restore and the start wait on the hold. */
export const HOLD_DUE_STALE_MS = 2_000;
const flagNow = (r: Radio): number => (clock.ms > 0 ? clock.ms : r.pulses * 1000);
const flagBusy = (r: Radio, f: Flag | undefined, dueStale = DUE_STALE_MS, runningStale = WORK_STALE_MS): boolean => f !== undefined && flagNow(r) - f.at < (f.phase === 'running' ? runningStale : dueStale);
// one radioHold at a time: a second send would take the first's place, and the first would be let go
export async function radioHold(storage: Store | undefined, native: NativeReader | undefined): Promise<Pulse> {
  const r = await getRadio(storage, native);
  const mine: Flag = { phase: 'running', at: flagNow(r) }; r.holdFlag = mine;
  try { return await holdInner(r, storage); } finally { if (r.holdFlag === mine) r.holdFlag = undefined; }
}
const EMPTY_PULSE: Pulse = { tick: 0, write: false, hold: false, live: false, beat: 0, slow: false, refused: false, refusalSeq: 0 };
async function holdInner(r: Radio, storage: Store | undefined): Promise<Pulse> {
  // A sign-out (wipeRadio) can run while this answer is yielded: its radio is discarded, and
  // nothing more may start on it (a deck play after the wipe would speak the old account's entry).
  const gone = (): boolean => radio !== r;
  resetLapClock();
  lap('hold: start');
  const wasRestored = r.rt.restored;
  const wasTasteLoaded = r.tasteLoaded;
  if (!(await restoreOf(r, storage))) return { tick: r.tick, write: false, hold: false, live: false, beat: 0, slow: false, refused: rejectedDigest() !== '', refusalSeq: refusalSequence() };       // not read yet: the pulse says hold again
  await ensureTasteLoaded(r, storage);
  lap('hold: restored');
  if (gone()) return EMPTY_PULSE;
  await ensureVoiceChoice(r.storage as never);                                // speaking starts from the listener's saved voice, loaded before the first deck play
  if (gone()) return EMPTY_PULSE;
  if (!r.started && r.rt.tookUp !== undefined && r.rt.store.onAir()?.id === r.rt.tookUp) {
    // The restore took up the entry that was on air at the kill (playing, or waiting for Play): the radio is on as it was, with no opening, and the desk is asked from now on.
    armWriter(r);
  }

  await r.rt.pump({ freshFacts: true });
  lap('hold: pumped');
  if (gone()) return EMPTY_PULSE;

  if (!r.ready) {
    await turnEnd();
    if (gone()) return EMPTY_PULSE;
    r.ready = await firstRunOver(storage as never);
    lap('hold: first run checked');
    if (gone()) return EMPTY_PULSE;
  }

  const hadInbox = r.inbox.length > 0;
  if (hadInbox) {
    await turnEnd();
    if (gone()) return EMPTY_PULSE;
    lap('hold: inbox drain begins');
    while (r.inbox.length > 0) { if (gone()) return EMPTY_PULSE; await handle(r, r.inbox.shift() as string); }
  }
  lap('hold: inbox drained');

  await turnEnd();
  if (gone()) return EMPTY_PULSE;
  // Replay only after the turn's own messages (a `turnEnded` advances an entry that ended while the
  // listener was speaking): otherwise a finished entry is sent to the deck again from its start.
  await r.rt.replayOnAir({ freshDeck: !hadInbox });
  lap('hold: on-air replayed');
  if (gone()) return EMPTY_PULSE;

  let startedHere = false;
  if (startDue(r)) {
    await turnEnd();
    if (gone()) return EMPTY_PULSE;
    startedHere = true;
    if (r.readySince === 0) r.readySince = clock.ms;
    // The radio starts from what the phone holds, with no request on the way to the first sound: the entry left on air (the restore took it up), else the saved queue in its order, else the
    // opening from the front list the phone kept (or none: "I don't have the front page yet"). A fresh front list and the desk come afterwards, in `radioWrite`.
    await useHeldFront(r);
    lap('hold: held front list read');
    if (gone()) return EMPTY_PULSE;

    await turnEnd();
    if (gone()) return EMPTY_PULSE;
    await startRadioOf(r);
    lap('hold: radio started');
    if (gone()) return EMPTY_PULSE;
  }

  if (hadInbox || startedHere) {
    await turnEnd();
    if (gone()) return EMPTY_PULSE;
  }
  let advancedHere = false;
  if (!wasTasteLoaded && r.tasteLoaded && r.started && !r.rt.store.onAir() && r.rt.director.wants) {
    r.rt.director.advanceIfIdle();
    advancedHere = true;
    await r.rt.pump({ freshFacts: true });
    if (gone()) return EMPTY_PULSE;
  }
  await r.rt.peek({ skipFacts: true, skipDeck: !hadInbox && !startedHere && !advancedHere });
  lap('hold: peeked');
  if (gone()) return EMPTY_PULSE;
  await r.rt.savePlace();                                          // the listener's place, when it moved (listen-place.ts): what a relaunch takes up
  await flushTaste(r);

  r.lastHoldDone = { sig: `${r.tick}|${r.lastRadioTick}`, dsSeq: r.rt.deckSeq(), at: flagNow(r) };
  console.log(`radio: hold: ${r.rt.store.ahead().length} ahead on the sheet, the deck holds ${r.rt.deckLine().held}, playing ${r.rt.deckLine().item || 'nothing'}`);
  return { tick: r.tick, write: false, hold: false, live: false, beat: 0, slow: false, refused: rejectedDigest() !== '', refusalSeq: refusalSequence() };
}

/** The desk's ask and the sheet's post, in one answer that waits for both. */
// one radioWrite at a time, like radioHold: a mutation sent again REPLACES the first, which is let go, and the first is the one waiting for the desk's reply (its stretch then fails after the first entry it places)
export async function radioWrite(storage: Store | undefined, native: NativeReader | undefined): Promise<Pulse> {
  const r = await getRadio(storage, native);
  const mine: Flag = { phase: 'running', at: flagNow(r) }; r.writeFlag = mine;
  try { return await writeInner(r, storage); } finally { if (r.writeFlag === mine) r.writeFlag = undefined; }
}
async function writeInner(r: Radio, storage: Store | undefined): Promise<Pulse> {
  resetLapClock();
  lap('radioWrite: start');
  if (!(await restoreOf(r, storage))) throw new Error('The radio is still reading its list. Try again in a moment.');
  await ensureTasteLoaded(r, storage);
  await turnEnd();
  if (radio !== r) return EMPTY_PULSE;
  lap('radioWrite: radio ready');
  await r.rt.prefetchOnAir();                                      // the words the deck's next start needs, fetched here (not in a pump)
  if (frontDue(r)) {                                               // a fresh front list, off the path to the first sound: the radio started from the one the phone held
    r.frontTriedAt = clock.ms > 0 ? clock.ms : 0;
    try { await r.fetchFront(); } catch { /* offline: the held list stands; asked again in a minute */ }
    if (radio !== r) return EMPTY_PULSE;
  }
  r.rt.store.flush();
  const asked = r.writer.checkAhead(), mine = r.writer.lastId;     // the ask THIS answer started: it waits for that one and abandons only that one
  const waits: Promise<unknown>[] = [];
  if (asked) waits.push(r.writer.settleWithin(2 * ASK_DEADLINE_MS, mine));
  if (r.rt.store.flushTask) waits.push(r.rt.store.flushTask);
  await Promise.all(waits.map((t) => t.catch(() => undefined)));
  await flushTaste(r);
  return { tick: r.tick, write: false, hold: false, live: false, beat: 0, slow: false, refused: rejectedDigest() !== '', refusalSeq: refusalSequence() };
}


/** One message from native (a verb from the voice turn or a handler that has not moved): `{verb, ...}` as text. */
async function handle(r: Radio, text: string): Promise<void> {
  let m: Record<string, unknown>;
  try { m = obj(JSON.parse(text)); } catch { return; }
  switch (m.verb) {
    case 'turnOps': {
      applyTurnOps(r.rt, str(m.json), (ev) => {
        if (ev.kind === 'skipped') recordRadioSignal(r, 'skipped', ev.entry, ev.report);
        else recordRadioSignal(r, ev.kind, ev.entry);
      });
      syncSeenFromSheet(r);
      break;
    }
    case 'turnEnded': await r.rt.turnEnded(); break;
    case 'stopAll': {
      await r.rt.signOut();
      const later = nativeLater();                                            // native waits for this before the key goes (ChoirApp.signOut): the wait is for the answer, not a guess
      if (later) { try { await later({ op: 'radioSet', signedOut: true }); } catch { /* native stops waiting at its deadline */ } }
      break;
    }
    case 'place': {
      const e = (() => { try { return decodeEntry(m.entry); } catch { return undefined; } })();
      if (!e) break;
      r.writer.listenerActed();                                               // a podcast or a clip added from the native side is the listener's act like every verb of the screens
      const w = obj(m.words), words = Array.isArray(w.paragraphs) ? { title: str(w.title), paragraphs: w.paragraphs.filter((p): p is string => typeof p === 'string') } : undefined;
      if (m.mode === 'now') r.rt.play(e, words); else if (m.mode === 'next') r.rt.playNext(e, words); else r.rt.queue(e, words);
      break;
    }
    default: break;
  }
}

export async function queueAdd(storage: Store | undefined, native: NativeReader | undefined, mode: string, kind: string, ref: string, title: string, local: string): Promise<QueueAnswer> {
  unlockWebAudio();
  const r = await workRadio(storage, native); r.writer.listenerActed();
  const e = requestEntry(kind, ref, title);
  if (e) {
    if (mode === 'now') { r.rt.play(e); recordRadioSignal(r, 'played', e); }
    else if (mode === 'next') { r.rt.playNext(e); recordRadioSignal(r, 'queued', e); }
    else { r.rt.queue(e); recordRadioSignal(r, 'queued', e); }
  }
  await r.rt.pump({ freshFacts: true });
  await flushTaste(r);
  return queueView(storage, native);
}

export async function queueAct(storage: Store | undefined, native: NativeReader | undefined, op: string, arg: string): Promise<QueueAnswer> {
  unlockWebAudio();
  const r = await workRadio(storage, native); r.writer.listenerActed();
  const rt = r.rt;
  switch (op) {
    case 'toggle': await radioPlayPauseOf(r); break;
    case 'pause': await rt.pauseIfPlaying(); break;                       // the Shows page's YouTube player: one audible source (nothing playing: nothing happens)
    case 'back15': await rt.seekBy(-15); break;
    case 'fwd15': await rt.seekBy(15); break;
    case 'seek': { const f = Number(arg), d = rt.view().duration; if (Number.isFinite(f) && d > 0) await rt.seekTo(Math.min(Math.max(f, 0), 1) * d); break; }
    case 'remove': { const i = Number(arg); if (Number.isInteger(i)) rt.remove(i); break; }
    case 'playAt': { const i = Number(arg); if (Number.isInteger(i)) { const target = rt.store.ahead(i + 1)[i]; rt.playUpcoming(i); if (target) recordRadioSignal(r, 'played', target); } break; }
    case 'skip': rt.skip(); break;
    case 'clear': rt.clear(); break;
    case 'keep': await rt.keepEnd(); break;
    case 'openEpisode': await openEpisodeOf(r); break;
    case 'openWeb': r.web.url = typeof arg === 'string' && /^https?:\/\/[^\s]+$/i.test(arg) ? arg : ''; break;
    case 'closeWeb': r.web.url = ''; break;
    default: break;
  }
  await rt.pump({ freshFacts: true });
  await flushTaste(r);
  return queueView(storage, native);
}

/** "Open episode": the page of the episode on air, at the clip's time. Opening a page is the shell's (native `openPage`); shared code names the address. */
async function openEpisodeOf(r: Radio): Promise<void> {
  const air = r.rt.store.onAir(), spec = air ? audioSpec(air) : undefined, k = spec?.episode_id ? parseEpisodeKey(spec.episode_id) : null;
  const later = nativeLater();
  if (!spec || !k || !later) return;
  const address = episodeAddress(k.feed, k.id, { enclosure: spec.url, start: spec.start ?? null, title: spec.title, show: spec.show });
  try { await later({ op: 'openPage', address, title: 'Episode' }); } catch { /* the page did not open */ }
}

// Every new on-air item reaches the director's start hook, including queue
// gestures and native commands. A resume can keep the same item and skip it.
function armWriter(r: Radio): void {
  if (radio !== r || r.started) return;
  r.started = true;
  r.writer.openAhead(false);
}

async function radioPlayPauseOf(r: Radio): Promise<void> {
  const how = await r.rt.toggle();
  if (radio !== r) return;
  if (how === 'nothing') await openRadioOf(r);
  else if (how === 'resumed') armWriter(r);
}

/** The launch's start (`radioHold`): a programme the last launch left (on air or ahead) goes on, in its order, with no opening put in front of it; with none, the radio opens. */
async function startRadioOf(r: Radio): Promise<void> {
  const air = r.rt.store.onAir();
  if (!air && r.rt.store.ahead().length === 0) { await openRadioOf(r); return; }
  armWriter(r);
  if (!air) r.rt.director.advanceIfIdle();                   // the saved queue's first entry goes on air (a transition whose neighbours are gone is dropped on the way)
  await r.rt.pump({ freshFacts: true });
}

/** With nothing at all held (a first launch, no front list kept), the opening waits this long at most for the front list it names headlines from: there is nothing else to play meanwhile. A real bound
 *  (the old wait was the request's own 15 s), and never taken when the phone holds a list or a programme. */
export const FRONT_WAIT_MS = 2000;
async function frontWithin(r: Radio, ms: number): Promise<void> {
  let timer: ReturnType<typeof setTimeout> | undefined, late: Promise<void>;
  try { late = new Promise<void>((res) => { timer = setTimeout(res, ms); }); } catch { return; }      // no timer here (an answer that has replied): no wait, the opening goes without
  r.frontTriedAt = clock.ms > 0 ? clock.ms : 0;
  // Pass `ms` as `exactTimeout` too so worker-placed Hermes (where setTimeout does not preempt an awaited fetch) enforces the same 2 s bound natively.
  await Promise.race([r.fetchFront(ms).then(() => undefined, () => undefined), late]);
  if (timer !== undefined) clearTimeout(timer);
}

/** The radio opens: the phone's opening plays at once from the front titles it holds; with none held, after the front list or FRONT_WAIT_MS, whichever is first. The desk is asked for more. */
async function openRadioOf(r: Radio): Promise<void> {
  await useHeldFront(r);
  if (radio !== r) return;                                   // a sign-out ran while the held list was read
  if (r.front.lines.length === 0) await frontWithin(r, testTimeouts?.frontWaitMs ?? FRONT_WAIT_MS);
  if (radio !== r) return;
  const lines = r.front.lines;
  r.rt.director.open(phoneOpening(lines, clockNow(), -clockNow().getTimezoneOffset(), mintId('p-')));
  armWriter(r);
  await r.rt.pump({ freshFacts: true });
}

/** Play or queue one audio address (an episode, a clip's episode): the podcast page's Play and Add to queue. The audio is the deck's; the entry and the order are the sheet's. */
export async function radioPlayAudio(storage: Store | undefined, native: NativeReader | undefined, op: string, id: string, url: string, title: string, show: string, start: number): Promise<{ status: string; message: string }> {
  unlockWebAudio();
  if (op === 'keep') {                                  // "Keep listening" to a clip: the clip no longer ends, the episode goes on from where it is (the deck's act, the player's own rule)
    const k = await workRadio(storage, native); k.writer.listenerActed();
    await k.rt.keepEnd(id);
    await flushTaste(k);
    return { status: 'ok', message: '' };
  }
  if (url === '') return { status: 'error', message: 'This episode has no audio to play.' };
  const r = await workRadio(storage, native); r.writer.listenerActed();
  const e = audioEntry({ url, title: title === '' ? 'Episode' : title, show, ...(start > 0 ? { start } : {}), ...(id !== '' ? { episode_id: id } : {}) });
  if (op === 'queue') { r.rt.queue(e); recordRadioSignal(r, 'queued', e); } else { r.rt.play(e); recordRadioSignal(r, 'played', e); }
  await r.rt.pump({ freshFacts: true });
  await flushTaste(r);
  return { status: 'ok', message: '' };
}

/** Play or queue one YouTube video as an Autoradio segment (Shows: a row's tap and its +, the video page's Play in Autoradio and Queue). `mode` is now | next | queued.
 *  The entry is a `video` on the run sheet: the official YouTube player shows on the radio stage, and the deck makes no sound of YouTube's. NOW cuts what is on air, stops the deck (one audible source) and Picture in Picture
 *  (YouTube's own takes over) and answers `ok` (the page then opens the radio stage); next and queued place it ahead, play nothing, and answer `queued` so the Shows page stays where it is. While the phone is locked YouTube's player
 *  cannot run: a video with a podcast twin (the same show's episode, from what the phone holds) plays that audio, and one without is placed next and says so, rather than going silent. */
export async function radioPlayVideo(storage: Store | undefined, native: NativeReader | undefined, mode: string, videoId: string, title: string, channel: string, startSec: number, published = ''): Promise<{ status: string; message: string }> {
  unlockWebAudio();
  const e = videoEntry({ videoId, title: typeof title === 'string' ? title : '', channel: typeof channel === 'string' ? channel : '', startSec: typeof startSec === 'number' ? startSec : 0, estSeconds: 0 });
  if (!e) return { status: 'error', message: 'That is not a YouTube video the radio can play.' };
  const r = await workRadio(storage, native); r.writer.listenerActed();
  const pub = typeof published === 'string' ? published.trim() : '';
  if (pub !== '') setVideoPublished(e.id, videoId, pub);
  const twin = findAudioTwin({ title: e.title, channel: e.source?.label ?? '', publishedAt: pub || undefined }, cachedCandidates());
  if (twin) setVideoTwin(e.id, twin);
  const front = await r.rt.facing();
  let m = mode === 'now' ? 'now' : mode === 'next' ? 'next' : 'queued';
  const downgraded = m === 'now' && !front && !twin;
  if (downgraded) m = 'next';
  if (m === 'now') {
    r.rt.play(e);
    try { await radioPiPStop(storage as never, native as never, ''); } catch { /* no picture-in-picture to stop */ }
  } else if (m === 'next') r.rt.playNext(e); else r.rt.queue(e);
  await r.rt.pump({ freshFacts: true });
  if (m === 'now') return { status: 'ok', message: '' };
  return { status: 'queued', message: downgraded ? 'YouTube plays when the app is open. It is next in your Autoradio queue.' : 'Added to the Autoradio queue.' };
}

/** "Queue all" on a list: up to 15 of its playable videos, in order, after what the listener already queued. Ids are joined by commas, titles/channels/publish times by U+001F (the contract's own join). */
export async function radioQueueVideos(storage: Store | undefined, native: NativeReader | undefined, ids: string, titles: string, channels: string, publisheds = ''): Promise<{ status: string; message: string }> {
  unlockWebAudio();
  const vs = String(ids ?? '').split(',').filter((x) => x !== ''), ts = String(titles ?? '').split('\u001F'), cs = String(channels ?? '').split('\u001F'), ps = String(publisheds ?? '').split('\u001F');
  const items = vs.slice(0, 15).flatMap((id, i) => {
    if (!isVideoId(id)) return [];
    const e = videoEntry({ videoId: id, title: ts[i] ?? '', channel: cs[i] ?? '', startSec: 0, estSeconds: 0 });
    return e ? [{ entry: e, videoId: id, published: (ps[i] ?? '').trim() }] : [];
  });
  if (items.length === 0) return { status: 'error', message: 'There are no videos here to queue.' };
  const r = await workRadio(storage, native); r.writer.listenerActed();
  for (const { entry: e, videoId: id, published: pub } of items) {
    if (pub !== '') setVideoPublished(e.id, id, pub);
    const twin = findAudioTwin({ title: e.title, channel: e.source?.label ?? '', publishedAt: pub || undefined }, cachedCandidates());
    if (twin) setVideoTwin(e.id, twin);
    r.rt.queue(e);
  }
  await r.rt.pump({ freshFacts: true });
  return { status: 'queued', message: items.length === 1 ? 'Added 1 video to the Autoradio queue.' : `Added ${items.length} videos to the Autoradio queue.` };
}

/** Play or queue one entry that shared code made (a clip row's Play and Queue: clip-play.ts). */
export async function radioPlayEntry(storage: Store | undefined, native: NativeReader | undefined, op: string, e: Entry): Promise<void> {
  unlockWebAudio();
  const r = await workRadio(storage, native); r.writer.listenerActed();
  if (op === 'queue') { r.rt.queue(e); recordRadioSignal(r, 'queued', e); } else { r.rt.play(e); recordRadioSignal(r, 'played', e); }
  await r.rt.pump({ freshFacts: true });
  await flushTaste(r);
}

/** Read an imported document aloud (or queue it): the words are the document's own, one line per block from block `at`; the entry is the sheet's book entry. */
export async function radioHandWords(storage: Store | undefined, native: NativeReader | undefined, op: string, id: string, title: string, at: number, text: string): Promise<{ ok: boolean; message: string }> {
  unlockWebAudio();
  const paragraphs = text.split('\n').filter((p) => p !== '');
  if (id === '' || paragraphs.length === 0) return { ok: false, message: 'This document has nothing to read.' };
  const r = await workRadio(storage, native); r.writer.listenerActed();
  const e = bookEntry(id, title, at), words = { title, paragraphs };
  if (op === 'queue') { r.rt.queue(e, words); await r.rt.pump({ freshFacts: true }); return { ok: true, message: 'Added to the queue.' }; }
  r.rt.play(e, words);
  await r.rt.pump({ freshFacts: true });
  return { ok: true, message: '' };
}

export async function radioPlayPause(storage: Store | undefined, native: NativeReader | undefined): Promise<Ack> { unlockWebAudio(); const r = await workRadio(storage, native); r.writer.listenerActed(); await radioPlayPauseOf(r); return ACK; }
export async function radioStart(storage: Store | undefined, native: NativeReader | undefined): Promise<Ack> { unlockWebAudio(); const r = await workRadio(storage, native); r.writer.listenerActed(); await openRadioOf(r); return ACK; }
export async function radioPlayStory(storage: Store | undefined, native: NativeReader | undefined, route: string, title: string): Promise<Ack> {
  unlockWebAudio();
  const r = await workRadio(storage, native); r.writer.listenerActed();
  if (route !== '') { const e = paperStory(route, title); r.rt.play(e); recordRadioSignal(r, 'played', e); }
  await turnEnd();
  await r.rt.pump({ freshFacts: true });
  await flushTaste(r);
  const air = r.rt.store.onAir();
  console.log(`radio: play story ${route === '' ? '(no route)' : route.slice(0, 60)}: on air ${air ? air.id + ' ' + air.state : 'nothing'}, ahead ${r.rt.store.ahead().length}, director playing ${r.rt.director.playingId ?? 'none'}, message "${r.rt.director.message}"`);
  return ACK;
}
export async function radioListen(storage: Store | undefined, native: NativeReader | undefined, address: string, title: string, text: string): Promise<Ack> {
  unlockWebAudio();
  const r = await workRadio(storage, native); r.writer.listenerActed();
  const w = listenWords(title, text);
  if (w) { const e = readAloud(address, title); e.est_seconds = estimateSeconds(w.paragraphs.join(' ')); r.rt.play(e, w); }
  await r.rt.pump({ freshFacts: true }); return ACK;
}
export async function radioMove(storage: Store | undefined, native: NativeReader | undefined, move: string): Promise<Ack> {
  unlockWebAudio();
  const r = await workRadio(storage, native); r.writer.listenerActed();
  if (move === 'previous') await r.rt.previous(); else r.rt.skip();
  await r.rt.pump({ freshFacts: true }); await flushTaste(r); return ACK;
}

/** The gestures on the Autoradio page: reorder (one `move`), remove (a swipe), play (a tap on a row), replay (a tap on Heard). */
export async function radioPageAct(storage: Store | undefined, native: NativeReader | undefined, op: string, arg: string, to: string): Promise<Ack> {
  unlockWebAudio();
  const r = await workRadio(storage, native); r.writer.listenerActed();
  const g = op === 'reorder' ? { kind: 'reorder' as const, id: arg, before: to === '' ? undefined : to } : op === 'remove' ? { kind: 'remove' as const, id: arg } : op === 'play' ? { kind: 'playNow' as const, id: arg } : op === 'replay' ? { kind: 'replay' as const, id: arg } : undefined;
  if (g) {
    const a = perform(r.rt.store.sheet, g, r.rt.store.mintOpId());
    if (a.kind === 'op') r.rt.store.apply(a.op);
    else if (a.kind === 'remove') {
      const target = r.rt.store.entry(a.id);
      const res = r.rt.store.remove(a.id);
      if (res.applied && target) recordRadioSignal(r, 'removed', target);
    } else if (a.kind === 'playUpcoming') {
      const target = r.rt.store.ahead(a.index + 1)[a.index];
      r.rt.playUpcoming(a.index);
      if (target) recordRadioSignal(r, 'played', target);
    } else if (a.kind === 'placeNow') {
      r.rt.play(a.entry);
      recordRadioSignal(r, 'replayed', a.entry);
    }
  }
  await r.rt.pump({ freshFacts: true }); await flushTaste(r); return ACK;
}

/** A reported take, or every take of a blocked publisher (Apple Guideline 1.2), leaves the radio at once: the held list the page and the desk read, the entries waiting in Up next, and, if one is on air, the radio goes
 *  on to the next (a skip, the listener's own gesture). The server already hides them from this listener; this is the phone not waiting for its next list. Heard history stays as it was. */
export async function hideTakes(storage: Store | undefined, native: NativeReader | undefined, h: { ids: string[]; handles: string[] }): Promise<void> {
  unlockWebAudio();
  const r = await workRadio(storage, native); r.writer.listenerActed();
  const ids = new Set(h.ids), handles = new Set(h.handles);
  for (const t of r.takeList) if (handles.has(t.publisher)) ids.add(t.takeID);
  r.takeList = without(r.takeList, [...ids], [...handles]);
  const theirs = (e: Entry): boolean => e.kind === 'take' && ((e.source?.ref.startsWith('take:') === true && ids.has(e.source.ref.slice(5))) || handles.has(e.source?.label ?? ''));
  for (const e of r.rt.store.ahead()) if (theirs(e)) r.rt.store.remove(e.id);
  const air = r.rt.store.onAir();
  if (air && theirs(air)) r.rt.skip();
  await r.rt.pump({ freshFacts: true });
  await flushTaste(r);
}

/** What the bar shows of what plays, for both phones: a pure function of the deck's state and the on-air entry (radio-follow.ts `runOf`), both arguments (the contract's `ds` and `rair`). It reads no runtime state. */
export async function barRun(_storage: Store | undefined, _native: NativeReader | undefined, deck: unknown, air: unknown): Promise<Record<string, unknown>> {
  return runOf(effectiveDeckState(deck) ?? deck, air);
}

/** The sheet as the page's facts carry it. The facts are asked again every second while the radio sounds (spine.contract `posKey`), and the sheet can be a megabyte: it is written out when it moved
 *  (a new object from the reducer, or a version or a length that changed: the store's own splice keeps the object) and the same text is handed over while it did not (radio-position.test.ts P8). */
let sheetSeen: { sheet: Sheet; version: number; length: number; text: string } | undefined;
function sheetText(sheet: Sheet): string {
  if (sheetSeen && sheetSeen.sheet === sheet && sheetSeen.version === sheet.version && sheetSeen.length === sheet.entries.length) return sheetSeen.text;
  const text = JSON.stringify({ ...sheet, applied_ops: [] });
  sheetSeen = { sheet, version: sheet.version, length: sheet.entries.length, text };
  return text;
}

/** The entry on air as the contract needs it for the sentence follow (members-radio.contract `rair`): its id, its page's address, and what was last handed to the deck under that id. Asked on the pulse and the beat. */
export async function radioAir(storage: Store | undefined, native: NativeReader | undefined): Promise<{ id: string; address: string; handedId: string; handedText: string; title: string; audio: boolean }> {
  const r = await getRadio(storage, native, false);
  const preview = !r.rt.restored ? await peekBootSheet(r, storage) : undefined;
  const e = r.rt.restored ? r.rt.store.onAir() : (preview ? onAirEntry(preview) : undefined);
  const v = r.rt.view();
  const h = e && r.rt.restored ? r.rt.handed(e.id) : { id: '', text: '' };
  // the title and the audio flag are the entry's own, read in the same step as its id and its handed text: the bar's run (`runOf`) is a function of this and the deck's state, nothing else
  return { id: e?.id ?? '', address: airAddressOf(e), handedId: h.id, handedText: h.text, title: e ? (r.rt.restored ? v.current : e.title) : '', audio: e ? (r.rt.restored ? v.audio : audioSpec(e) !== undefined) : false };
}

export async function radioPageFacts(storage: Store | undefined, native: NativeReader | undefined, deck?: unknown, air?: unknown): Promise<RadioFacts> {
  const r = await getRadio(storage, native, false);
  const preview = !r.rt.restored ? await peekBootSheet(r, storage) : undefined;
  const sheet = r.rt.restored ? r.rt.store.sheet : (preview ?? r.rt.store.sheet);
  if (!r.launchContentNoted && sheet.entries.length > 0) {
    r.launchContentNoted = true;
    recordPlayback('recover', { reason: r.rt.restored ? 'launch_content_restored' : 'launch_content_preview', at: clock.ms });
  }
  const v = r.rt.view();
  const now = nowOf(effectiveDeckState(deck) ?? deck, air);
  const prog = r.rt.programme(), route = prog.route;
  const airEntry = r.rt.restored ? r.rt.store.onAir() : onAirEntry(sheet);
  const takeRef = airEntry?.kind === 'take' && airEntry.source?.ref.startsWith('take:') ? airEntry.source.ref.slice(5) : '';
  const take = takeRef !== '' ? r.takeList.find((t) => t.takeID === takeRef) : undefined;
  const published = route !== '' ? r.front.published[route] ?? 0 : 0;
  const versions = Object.entries(r.front.versions);
  const airObj = obj(air);
  const handedText = str(airObj.handedText) || (airEntry && r.rt.restored ? r.rt.handed(airEntry.id).text : '');
  const spokenDuration = !v.audio && airEntry ? r.rt.spokenDuration1x(airEntry.id, handedText) : 0;
  // Would the player's Picture in Picture hold a picture (the same plan and privacy rules it draws from)? Episode art is not on the stage.
  const airRaw = obj(airEntry);
  const pipArt = !!airEntry && resolvePiPPlan({ entry: {
    id: airEntry.id, kind: airEntry.kind, sourceRef: airEntry.source?.ref, sourceUrl: airEntry.source?.ref, privacy: airRaw.privacy,
    published: airEntry.kind === 'take' ? takePublished(airRaw, take) : undefined, image_url: airRaw.image_url, artworkUrl: r.rt.deckItemFor(airEntry.id)?.artwork,
  } }).artworkUrl !== '';
  const webSpeed = !nativeLater();
  return {
    pipArt, at: clock.ms / 1000, sheet: sheetText(sheet), playing: v.playing, starting: v.starting, sentence: v.audio ? '' : now.sentence, progress: v.audio ? v.fraction : now.progress,
    ready: r.rt.restored || sheet.entries.length > 0 || storage === undefined, onAir: r.rt.restored ? v.onAir : airEntry !== undefined, waiting: v.waiting, remoteAudio: r.rt.restored ? v.audio : (airEntry ? audioSpec(airEntry) !== undefined : false), remoteElapsed: v.elapsed, spokenElapsed: v.spokenElapsed, spokenDuration, speed: webSpeed ? currentWebSpeed() : r.rt.speed(), webSpeed, remoteDuration: v.duration, wants: r.rt.director.wants, message: v.message, notice: v.notice, writing: v.writing, dry: v.dry,
    airTitle: prog.title, airRoute: route, publishedAt: published, versionRoutes: versions.map(([k]) => k), versionNumbers: versions.map(([, n]) => n),
    stale: r.rt.restored ? r.rt.store.ahead().filter((e) => r.rt.store.isStale(e)).map((e) => e.id) : [], takeTranscript: take?.transcript ?? '', takeRecord: take?.record?.summary ?? '',
  };
}

export { audioEntry, bookEntry };

// The landing page's hook into this app (web-embed.ts): state, play and pause over the bridge
// window.choirWeb; play/pause press the bar's own Play control (radioPlay -> radioPlayPause), never
// a search by visible words. No bridge (native, Bun) leaves nothing behind.
function webEmbedState(): EmbedState {
  const r = radio;
  if (!r) return embedStateOf(undefined, false);
  return embedStateOf(r.rt.view(), r.rt.restored);
}
function attachWebEmbed(): void {
  try {
    const bridge = (globalThis as { choirWeb?: { press?: (id: string) => boolean } }).choirWeb;
    if (bridge) installWebEmbed(bridge, webEmbedState);
  } catch { /* no bridge here */ }
}
attachWebEmbed();
