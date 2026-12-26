// Sign-out, orchestrated from shared code. The Account screen's "Sign out" sends `accountSignOut` (app.ts), which:
//   1. asks the native side to sign out: ONE native call, `{op: 'signOut'}` on the app module (modules/apple/ModelsEntry.swift). Only native
//      code can meet it: the sign-in key is a Keychain item the Swift sign-in wrote, and the Swift stores (AccountWipe) still hold the voice's
//      and the not-yet-moved pages' data. The native side stops playback, tells shared code's run sheet to post what it holds with the OLD key (and waits for its answer, five seconds at most),
//      deletes the key, runs its own wipe, and answers `{done: true}` when it has finished.
//   2. only then wipes every store the shared modules keep (WIPES below), each on its own: one that throws is named and does not stop the rest.
// Why this order and this direction: Exact has no call from native code into `app.ts` (the only ways back are `context.changed`, which asks a
// source again, and a declared event on a Contract node: docs/reference/exact/native-modules.md, "Out (Swift to the UI)"). Sign-out is
// started by a Contract action, so shared code can lead and call native once; no hook is needed, and no shared store can be missed by a
// native list. The drift guard in account.test.ts (S4) fails when a shared module keeps a path no wipe here covers.
// A browser's cookie session (Exact Web, api.ts `webCookieMode`) has no native half: its sign-out is POST /auth/logout and the same shared wipes, and the
// session answers the same three states, so `reconcile` wipes on another account or an ended session and never on a transient answer.
// Signing in is shared code (app-signin.ts); the key is an Exact secret that this module reads only at sign-out (to revoke the key it lets go of, never logged or moved).
//
// ONE FUNCTION decides what a launch and the end of every sign-out do about the account's data (`reconcile`, below): three facts in, one action out.
//   key state (native, THREE answers: present with a digest / absent = the Keychain said item-not-found / unreadable = locked or anything else),
//   stamp (the SHA-256 of the key of the account whose data the shared stores hold: none / same / other), marker (`signout-pending`: none / pending).
// Rules (proved by the table in account.test.ts): an unreadable key never wipes and never adopts. A key present with a pending marker means the native half never
// deleted the key: the marker goes, nothing is wiped. A key absent with a stamp or a marker means a sign-out is unfinished: finish it (the native sign-out, which is
// idempotent and reruns the Swift wipe, THEN the shared wipe, THEN the stamp and the marker go). A key present whose digest is not the stamp's is another account: wipe
// both halves, THEN write the new stamp. A stamp or marker is advanced or removed ONLY when every wipe succeeded; otherwise it stays, the next launch tries again, and
// the page is told which stores failed. A native call that outlives its deadline keeps its continuation, and the marker stays until it answers or the next launch reconciles.
import type { Storage, Store } from './app.contract.d.ts';
import * as podcast from './podcast.ts';
import * as showsYouTube from './shows-youtube.ts';
import { wipeMail } from './mail.ts';
import { wipeFiles } from './files.ts';
import { wipeImported, PLACES_FILE as IMPORTED_PLACES } from './imported.ts';
import { wipePaper, CACHE_FILE as PAPER_FRONT } from './paper.ts';
import { wipeKept, KEPT_FILE } from './takes.ts';
import { forgetTakesOverlay } from './take-session.ts';
import { wipeTextureEdit, PENDING_DIR as TEXTURE_PENDING } from './texture-edit.ts';
import { MARKER as TOPICS_MARKER, forgetTopicsWrite } from './notebook-topics.ts';
import { wipeNotebook, CACHE_FILE as NOTEBOOK_CACHE } from './notebook.ts';
import { VECTORS_DIR, wipeLiveVectors } from './search.ts';
import { CONTENT_DB, wipeLiveContent } from './content.ts';
import { forget as forgetClips } from './clips.ts';
import { forgetNotebook } from './notebook-run.ts';
import { resetReaderForTest as forgetReader } from './reader.ts';
import { wipePages, PAGES_FILE } from './pages.ts';
import { wipeDeskFrames, DESK_FRAMES_FILE } from './desk-layout.ts';
import { DESK_SYNC_DELTA_FILE, DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE, markAccountTransition, wipeDesktopSync } from './desktop-sync.ts';
import { wipeTold, TOLD_FILE } from './cards.ts';
import { wipeRecent, RECENT_FILE } from './recent-pages.ts';
import { wipeSteer, STEER_FILE } from './steer.ts';
import { wipeRadio, SHEET_FILE, SHEET_BAD_FILE, PLACE_FILE } from './radio-bridge.ts';
import { wipeTaste, TASTE_FILE } from './radio-taste.ts';
import { DEMO_MARKER } from './demo-leftovers.ts';
import { lap } from './lap.ts';
import { credentialsAbsent, accountGeneration, announceGeneration, authedJSON, authedURL, forgetCredentials, nextGeneration, resetSession, beginSignOut, abortSignOut, keyState, webCookieMode, logoutWebSession, webAccountChanges, nativeLater, HTTPError, type KeyState } from './api.ts';
import { forgetOldCopy } from './mail-store.ts';
import { keepKey, KEY_ID_NAME, KEY_NAME } from './app-signin.ts';
import { wipePicks, PICKS_FILE } from './edition-picks.ts';
import { wipeOnboarding, PROGRESS_FILE as ONBOARDING_FILE } from './onboarding.ts';
import { forgetChoirDesk } from './choir-desk.ts';
import { forgetChoirTelemetry } from './choir-desk-telemetry.ts';
import { forgetChoirDeskV4 } from './choir-desk-v4.ts';
import { wipeConsent, CONSENT_FILE } from './consent.ts';
import { forgetModelTests } from './models.ts';
import { wipeLearn } from './voicelearn.ts';
import { TELEMETRY_FILE } from './telemetry.ts';
import { wipeDiagnostics } from './telemetry-report.ts';
import { wipeChatDrafts, DRAFTS_FILE } from './chat.ts';
import { wipeSkillsCache, SKILLS_CACHE_FILE } from './skill-macros.ts';
import { wipeDictation } from './composer.ts';
import { wipeReprompt, REPROMPT_CACHE_FILE } from './reprompt.ts';
import { wipeSurvey, SURVEY_FILE } from './onboarding-survey.ts';
import { wipeCarry, CARRY_FILE } from './state-carry.ts';
import { wipeVoiceChoice, VOICE_CHOICE_FILE } from './voice-choice.ts';
import { wipeWebSpeed, WEB_SPEED_FILE } from './web-speed.ts';

/** Written (a one-word file) BEFORE the native sign-out and removed only after every wipe succeeded. A kill in between leaves it, and the next
 * launch (`settleAccount`) finishes the wipe before any source answers. (Review 2026-11-19, finding 2.) */
export const PENDING_FILE = 'app:/data/signout-pending';
/** The SHA-256 of the key of the account whose data the shared stores hold. A different account seen at launch wipes them first. */
export const STAMP_FILE = 'app:/data/account-stamp';
/** The id (never the key) of a key whose revoke could not be sent when the person signed out; retried at the next launch and the next sign-in, and kept through the sign-out wipe on purpose. */
export const PENDING_REVOKE_FILE = 'app:/data/pending-revoke';

export type Wipe = { name: string; run(storage: Storage | undefined, store: Store | undefined): Promise<unknown> };

const rmAll = async (storage: Storage | undefined, paths: string[]): Promise<void> => {
  if (!storage) return;
  for (const p of paths) { try { await storage.fs.rm(p); } catch { /* absent */ } }
};

/** Every store the shared modules keep. A module that moves in adds one line here (and its path to WIPED_PATHS). */
export const WIPES: Wipe[] = [
  { name: 'podcasts', run: (s) => podcast.wipe(s) },
  { name: 'shows-youtube', run: (s) => showsYouTube.wipe(s) },                                                      // the recently opened YouTube links (shows-youtube.ts): memory and the file
  { name: 'mail', run: (s) => wipeMail(s) },
  { name: 'files', run: (s) => wipeFiles(s) },
  { name: 'imported-documents', run: (s) => wipeImported(s) },
  { name: 'paper-front', run: (s) => wipePaper(s) },
  { name: 'takes', run: async (s) => { forgetTakesOverlay(); await wipeKept(s); } },
  { name: 'notebook', run: (s) => wipeNotebook(s) },
  { name: 'notebook-topics', run: async (s) => { forgetTopicsWrite(); await rmAll(s, [TOPICS_MARKER]); } },                // the marker that says the topics are in the notebook
  { name: 'texture-edit', run: (s) => wipeTextureEdit(s) },                                                        // the unsent text of the Texture editor (texture-edit.ts): memory and the kept file
  { name: 'notebook-page', run: async () => forgetNotebook() },                                                       // the page's memo and the pushed text, in memory only
  { name: 'edition-picks', run: (s) => wipePicks(s) },                                                            // the listener's topics (edition-picks.ts): memory, the file, and the native copy
  { name: 'onboarding', run: (s) => wipeOnboarding(s) },                                                           // the first run's progress (onboarding.ts): memory, the file, and the voice side
  { name: 'onboarding-survey', run: (s) => wipeSurvey(s) },                                                        // the interest and intensity picks (onboarding-survey.ts): the file, and a write in flight
  { name: 'state-carry', run: (s) => wipeCarry(s) },                                                              // the signed-out copy waiting for a sign-in (state-carry.ts): the file, and a delivery in flight
  { name: 'learn-voice', run: () => wipeLearn() },                                                                  // the learn-your-voice page's state, and native's takes in memory (voicelearn.ts)
  { name: 'model-tests', run: async () => { forgetModelTests(); } },                                                   // the test lines on Voice and models (models.ts)
  { name: 'consent', run: (s) => wipeConsent(s) },                                                                 // what the person agreed to (consent.ts): memory, the file, and native's copy
  { name: 'vectors', run: async (s) => { await wipeLiveVectors(s); await rmAll(s, [VECTORS_DIR]); } },       // the live in-memory store first, then the files
  { name: 'content', run: async (s) => { await wipeLiveContent(); await rmAll(s, [CONTENT_DB, `${CONTENT_DB}-wal`, `${CONTENT_DB}-shm`]); } },  // stops a running sync (generation), empties the open db
  { name: 'radio', run: (s) => wipeRadio(s as never) },                                                        // the run sheet and the deck (radio-bridge.ts): the sheet's file, its pending ops, what was on air
  { name: 'radio-taste', run: (s) => wipeTaste(s) },                                                           // local seen-route ledger and listening taste model (radio-taste.ts)
  { name: 'pages', run: (s) => wipePages(s) },                                                                  // the deck's open set (pages.ts): only the radio stays
  { name: 'desk-frames', run: (s) => wipeDeskFrames(s) },                                                       // the desk's window geometry (desk-layout.ts)
  { name: 'desktop-sync', run: (s) => wipeDesktopSync(s) },                                                      // remote desktop snapshot, passthrough Svelte windows, persisted pending delta (desktop-sync.ts)
  { name: 'told-paper', run: (s) => wipeTold(s) },                                                                 // what the listener told the paper (cards.ts)
  { name: 'recent-pages', run: (s) => wipeRecent(s) },                                                           // the launcher's recent pages (recent-pages.ts)
  { name: 'steer', run: (s) => wipeSteer(s) },                                                                   // the waiting more / less taps (steer.ts)
  { name: 'clips', run: async () => forgetClips() },                                                              // in memory only (public clips, but another account's page asked for them)
  { name: 'reader', run: async () => forgetReader() },                                                              // the held stories and documents, in memory only (also dropped by the account generation)
  { name: 'demo-leftovers', run: (s) => rmAll(s, [DEMO_MARKER]) },                                                  // a marker, not data: it only lets the one-time pass run again
  { name: 'chat-drafts', run: async (s) => { await wipeChatDrafts(s); await rmAll(s, [DRAFTS_FILE]); } },                 // per-target chat drafts (chat.ts)
  { name: 'skills-cache', run: async (s) => { await wipeSkillsCache(s); await rmAll(s, [SKILLS_CACHE_FILE]); } },   // the cached skill list (skill-macros.ts)
  { name: 'reprompt-cache', run: async (s) => { await wipeReprompt(s); await rmAll(s, [REPROMPT_CACHE_FILE]); } },       // the cached learned reprompt placeholder (reprompt.ts)
  { name: 'choir-desk', run: async () => forgetChoirDesk() },                                                     // the server snapshot and last live front page, in memory only (choir-desk.ts)
  { name: 'choir-desk-telemetry', run: async () => forgetChoirTelemetry() },                                      // the last live telemetry reading, in memory only (choir-desk-telemetry.ts)
  { name: 'choir-desk-v4', run: async () => forgetChoirDeskV4() },                                                // the cached v4 Choir Desk bundles, in memory only (choir-desk-v4.ts)
  { name: 'dictation', run: async () => { await wipeDictation(); } },                                               // the composer's dictation state and native cancel
  { name: 'voice-choice', run: (s) => wipeVoiceChoice(s) },                                                     // the speaking voice the listener chose (voice-choice.ts)
  { name: 'web-speed', run: (s) => wipeWebSpeed(s) },                                                           // the web Autoradio playback speed (web-speed.ts)
  { name: 'account-stamp', run: (s) => rmAll(s, [STAMP_FILE]) },
  { name: 'telemetry', run: (s) => wipeDiagnostics(s as never) },                                                   // playback/loading ring buffer, status and pending native crash/audio events
];

/** (A function, not a constant: api.ts imports app.ts, which imports this, so a constant read at load can meet a module not yet initialised.)
 * The paths the wipes above cover (account.test.ts S4 compares them with every `app:/` literal in the shared modules). `app:/tmp/picked` is files'. */
export const wipedPaths = (): string[] => [
  podcast.LIBRARY_FILE, podcast.FEED_DIR, showsYouTube.RECENTS_FILE, 'app:/data/mail', 'app:/data/recent-files.json', 'app:/cache/files', 'app:/tmp/picked', IMPORTED_PLACES, PAPER_FRONT, KEPT_FILE, NOTEBOOK_CACHE, PICKS_FILE, SHEET_FILE, SHEET_BAD_FILE, PLACE_FILE, ONBOARDING_FILE, CONSENT_FILE,
  VECTORS_DIR, CONTENT_DB, PAGES_FILE, DESK_FRAMES_FILE, DESK_SYNC_DELTA_FILE, DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE, TOLD_FILE, RECENT_FILE, STEER_FILE, DEMO_MARKER, PENDING_FILE, STAMP_FILE, PENDING_REVOKE_FILE, TEXTURE_PENDING, TOPICS_MARKER, TELEMETRY_FILE, SURVEY_FILE, CARRY_FILE,
  DRAFTS_FILE, SKILLS_CACHE_FILE, REPROMPT_CACHE_FILE, VOICE_CHOICE_FILE, WEB_SPEED_FILE, TASTE_FILE,
];

/** Run each wipe; the names of the ones that threw. Logs ids, never content. The signed-in seam is reset first: a new account generation (a reply
 * still in flight is dropped as signed out) and no remembered computer. */
/** Counts every completed wipe, the late continuation's too: the shared sources that keep state in memory are asked again when it changes (signedOutTick). */
let wipes = 0;
export const wipeEpoch = (): number => wipes;
export async function wipeAll(storage: Storage | undefined, store: Store | undefined, wipes_: Wipe[] = WIPES): Promise<string[]> {
  nextGeneration(); resetSession(); wipes += 1;
  const failed: string[] = [];
  for (const w of wipes_) {
    lap(`signout: wipe ${w.name}`);
    try { await w.run(storage, store); lap(`signout: wiped ${w.name}`); } catch { failed.push(w.name); console.log(`account: wipe ${w.name} failed`); }
  }
  // The last act: a generation newer than anything computed before the wipe, told to native. A pulse that began after the sign-out began read the generation the sign-out announced, with the old account's sheet
  // still in the store; native accepts equality, so only a floor above it keeps that pulse out. What is computed from here on (the public paper, signed out) carries the new one and is accepted.
  nextGeneration(); lap('signout: announce generation'); await announceGeneration(); lap('signout: generation announced');
  return failed;
}

export type SignOutNative = { available?: boolean; later?(request: { op: 'signOut' | 'wipe' | 'accountStores'; gen?: number; keyId?: string }): Promise<unknown> };
export type SignOutResult = { done: boolean; failed: string; message: string; epoch: number };
/** A deadline, not a limit: a native sign-out that never answers leaves the page retryable. */
export const NATIVE_DEADLINE_MS = 30000;

const timeout = (ms: number): Promise<'timeout'> => new Promise((r) => setTimeout(() => r('timeout'), ms));
/** A token for one sign-out, written into its marker: a late answer from another sign-out is told apart by it. */
const signoutToken = (): string => Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');      // 16 random bytes, hex (getRandomValues is the call already used on the device, runsheet-entries.ts)
/** Fails closed: no storage, or a write that fails, is not a marker. */
const mark = async (storage: Storage | undefined, path: string, text: string): Promise<boolean> => {
  if (!storage) return false;
  try { await storage.fs.atomicWriteFile(path, new TextEncoder().encode(text)); return true; } catch { return false; }
};
const readText = async (storage: Storage, path: string): Promise<string | null> => { try { return new TextDecoder().decode(await storage.fs.readFile(path)); } catch { return null; } };
const exists = async (storage: Storage, path: string): Promise<boolean> => { try { await storage.fs.stat(path); return true; } catch { return false; } };
const removeFile = async (storage: Storage | undefined, path: string): Promise<boolean> => {
  if (!storage) return true;
  try { await storage.fs.rm(path); } catch { /* absent */ }
  return !(await exists(storage, path));
};

/** The stores of the wipe list WITHOUT the stamp: the stamp is advanced or removed only after every one of these succeeded. */
export const DATA_WIPES: Wipe[] = WIPES.filter((w) => w.name !== 'account-stamp');

// ---- the decision (pure)

export type StampFact = 'none' | 'same' | 'other';
export type MarkerFact = 'none' | 'pending';
export type Facts = { key: KeyState; stamp: StampFact; marker: MarkerFact };
export type Action = 'nothing' | 'adopt' | 'clear-marker' | 'finish' | 'account-change';

export function decide(f: Facts): Action {
  if (f.key === 'unreadable') return 'nothing';                       // never wipes, never adopts
  if (f.key === 'present') {
    if (f.marker === 'pending') return 'clear-marker';                // the native half did not delete the key: nothing was signed out
    return f.stamp === 'none' ? 'adopt' : f.stamp === 'same' ? 'nothing' : 'account-change';
  }
  return f.marker === 'pending' || f.stamp !== 'none' ? 'finish' : 'nothing';   // absent
}

// ---- the native half, under a deadline

export type Native = { signOut(onLate?: () => void): Promise<boolean>; wipe(onLate?: () => void): Promise<boolean> };
/** The app module's two ops as booleans. A call that outlives `ms` answers false NOW, but keeps its continuation: `onLate` runs if it answers done:true afterwards. */
export function nativeOf(later: ((r: { op: string; gen?: number }) => Promise<unknown>) | null, ms = NATIVE_DEADLINE_MS): Native {
  const call = (op: 'signOut' | 'wipe', onLate?: () => void): Promise<boolean> => {
    if (!later) return Promise.resolve(false);
    let timedOut = false;
    const p: Promise<boolean> = later({ op, gen: accountGeneration() }).then((r) => !!r && (r as { done?: unknown }).done === true, () => false);
    void p.then((ok) => { if (timedOut && ok) onLate?.(); });
    return Promise.race([p, timeout(ms).then(() => { timedOut = true; return false; })]);
  };
  return { signOut: (l) => call('signOut', l), wipe: (l) => call('wipe', l) };
}

/** Whether the app module keeps native account stores. Apple's does (voice takes, open pages, mail key);
 *  Android's answers `accountStores: {available: false}` because Exact's secrets are the whole account.
 *  Only an explicit false chooses the shared-only path; a module that cannot answer is treated as
 *  keeping them, so an unavailable Apple module still refuses rather than silently skipping its wipe. */
export async function accountStores(native: SignOutNative | null | undefined): Promise<boolean> {
  if (!native?.later) return true;
  try {
    const a = (await native.later({ op: 'accountStores' })) as { available?: unknown } | null;
    return a?.available !== false;
  } catch { return true; }
}

/** Reconcile's native half. A missing handle still refuses. The caller has already read the key state:
 *  finish keeps it absent, account-change keeps the new key. */
export async function accountNative(native: SignOutNative | null | undefined, platform = ''): Promise<Native> {
  if (!native) return nativeOf(null);
  if (platform === 'android') return { signOut: async () => true, wipe: async () => true };   // this host has no native account stores: Exact's secrets are the whole account
  if (!(await accountStores(native))) return { signOut: async () => true, wipe: async () => true };
  return nativeOf(native.later ? (r) => native.later!({ op: r.op as 'signOut' | 'wipe', gen: r.gen }) : null);
}

/** Shared-only sign-out has no native answer to verify the Keychain/Keystore delete. Forget all three Exact secrets and read each one back; anything other than absent fails closed. */
async function sharedCredentialsGone(): Promise<boolean> {
  forgetCredentials();
  return await credentialsAbsent();
}

export type Reconciled = { action: Action; failed: string[] };

async function stampFact(storage: Storage, digest: string): Promise<StampFact> {
  let stamp = '';
  try { stamp = new TextDecoder().decode(await storage.fs.readFile(STAMP_FILE)); } catch { /* none */ }
  return stamp === '' ? 'none' : stamp === digest ? 'same' : 'other';
}

/** Most wipes swallow "absent", so a wipe that did nothing looks like one that worked. After the wipes, every path they cover is looked at: a survivor is a failure. */
async function leftovers(storage: Storage | undefined): Promise<string[]> {
  if (!storage) return [];
  const out: string[] = [];
  // The paper's cache is the PUBLIC front page: a signed-out phone shows the paper and caches it again within seconds, so a copy that is back after the wipe is not the old account's (the drill showed "could not be cleared yet: paper-front.json").
  for (const p of wipedPaths()) if (p !== STAMP_FILE && p !== PENDING_FILE && p !== PENDING_REVOKE_FILE && p !== PAPER_FRONT && (await exists(storage, p))) out.push(p.slice(p.lastIndexOf('/') + 1) || p);
  return out;
}

/** Wipe every shared store; then, ONLY if every one succeeded and nothing is left, run `after`. Returns the names that failed. */
async function sharedWipeThen(storage: Storage | undefined, store: Store | undefined, after: () => Promise<void>): Promise<string[]> {
  const failed = [...(await wipeAll(storage, store, DATA_WIPES)), ...(await leftovers(storage))];
  lap('signout: shared wipes and leftovers done');
  if (failed.length === 0) { await after(); lap('signout: after-step done'); }
  return failed;
}

/** The one function: read the three facts, decide, act. Run at launch (`settleAccount`) and at the end of every sign-out attempt. */
export async function reconcile(storage: Storage | undefined, store: Store | undefined, native: Native, seen?: { keyError: boolean }): Promise<Reconciled> {
  if (!storage) return { action: 'nothing', failed: [] };
  // A browser has no native account stores: the shared stores are the whole account.
  if (await webCookieMode()) native = { signOut: async () => true, wipe: async () => true };
  for (let round = 0; round < 2; round++) {
    const k = await keyState();
    if (k.error && seen) seen.keyError = true;          // the native read threw (a let-go answer's call is refused so): the caller does not take "nothing" as this launch's answer
    const marker: MarkerFact = (await exists(storage, PENDING_FILE)) ? 'pending' : 'none';
    const stamp: StampFact = k.state === 'present' ? await stampFact(storage, k.digest) : (await exists(storage, STAMP_FILE)) ? 'other' : 'none';
    const action = decide({ key: k.state, stamp, marker });
    if (action === 'clear-marker') { await removeFile(storage, PENDING_FILE); continue; }     // then the stamp rules apply to the same key
    if (action === 'adopt') { await mark(storage, STAMP_FILE, k.digest); return { action, failed: [] }; }
    if (action === 'finish') {
      // BOUND to this sign-out: its marker's content (a token written by accountSignOut) and its stamp are captured now; the bookkeeping clears them only if they are still those.
      // A later sign-out (sign in, sign out again) writes its own marker and stamp, and a stale answer must not delete them.
      const was = { marker: await readText(storage, PENDING_FILE), stamp: await readText(storage, STAMP_FILE) };
      const done = async (): Promise<void> => {
        if ((await readText(storage, PENDING_FILE)) !== was.marker || (await readText(storage, STAMP_FILE)) !== was.stamp) return;
        await removeFile(storage, STAMP_FILE); await removeFile(storage, PENDING_FILE);
      };
      // A late native answer never wipes the shared stores again (they are wiped below, once): it only finishes the bookkeeping that waited on it, and only if the key is still absent.
      let shared: Promise<string[]> | null = null;
      const nativeOk = await native.signOut(() => { void (async () => { if ((await keyState()).state === 'absent' && shared && (await shared).length === 0) await done(); })(); });
      // The shared wipe does not DEPEND on the native answer: the key is gone, so the previous account's shared stores must not stay readable because the native half failed or hung.
      // (It starts after the native call has answered or passed its deadline, at most NATIVE_DEADLINE_MS later; only the stamp and marker wait for both results.)
      shared = sharedWipeThen(storage, store, nativeOk ? done : async () => undefined);
      if (nativeOk) forgetCredentials();
      const failed = [...(await shared)];       // a copy: the late continuation reads the wipe's own result
      if (!nativeOk) failed.push('native');
      console.log(`account: finished an interrupted sign-out, ${failed.length} failed`);
      return { action, failed };
    }
    if (action === 'account-change') {
      const stamp2 = async (): Promise<void> => { await mark(storage, STAMP_FILE, k.digest); };
      // The late answer finishes only the stamp (the new account IS signed in: re-wiping would delete its fresh stores), and only if the same key is still stored and the wipe below was clean.
      let shared: Promise<string[]> | null = null;
      const nativeOk = await native.wipe(() => { void (async () => { const n = await keyState(); if (n.state === 'present' && n.digest === k.digest && shared && (await shared).length === 0) await stamp2(); })(); });
      shared = sharedWipeThen(storage, store, nativeOk ? stamp2 : async () => undefined);       // shared stores go regardless; the old stamp stays unless both succeeded
      const failed = [...(await shared)];       // a copy: the late continuation reads the wipe's own result
      if (!nativeOk) failed.push('native');
      console.log(`account: another account signed in, ${failed.length} failed`);
      return { action, failed };
    }
    return { action, failed: [] };
  }
  return { action: 'nothing', failed: [] };
}

// ---- sign-out

/** The key a sign-out is about to let go of, read before native clears it. */
const heldKey = (store: Store | undefined): HeldKey | null => { if (!store) return null; let key = ''; try { key = store.get(KEY_NAME) ?? ''; } catch { return null; } if (!key) return null; let id = ''; try { id = store.get(KEY_ID_NAME) ?? ''; } catch { /* revoke looks the id up from the key */ } return { key, id }; };   // a locked store: the sign-out continues without an id and fails closed at the read-back
export type HeldKey = { key: string; id: string };
/** How the server revoke ended: revoked (or the server says it is gone), not reached (the id is kept to retry), or no id could be found. */
export type RevokeResult = 'revoked' | 'pending' | 'noid';
export type RevokeHeld = (held: HeldKey) => Promise<RevokeResult>;
const REVOKE_DEADLINE_MS = 8000;
const PENDING_REVOKE_KEEP_TRIES = 60;      // launches or sign-ins that answered "not yours" before the file is dropped (data sources have no clock)
export const REVOKE_PENDING_NOTE = 'Signed out on this phone. The server could not be reached, so the key is not yet revoked: it is revoked the next time you sign in to this account. To revoke it now, use Settings on the web.';
export const REVOKE_NOID_NOTE = 'Signed out on this phone. This key has no id on the phone and the server could not be reached, so it is not revoked: revoke it from Settings on the web.';

async function bearer(key: string, path: string, method: 'GET' | 'DELETE'): Promise<{ status: number; body: unknown }> {
  const r = await fetch(authedURL(path), { method, headers: { Accept: 'application/json', Authorization: `Bearer ${key}` }, redirect: 'manual', exactTimeout: REVOKE_DEADLINE_MS } as RequestInit);
  let body: unknown = null;
  try { body = JSON.parse(await r.text()); } catch { /* the status says enough */ }
  return { status: r.status, body };
}

/** Revoke, on the server, the key the phone held, with that key (the phone's own copy is already gone). A key with no id is looked up first (GET /auth/whoami names the key that asks). */
export const revokeDirect: RevokeHeld = async (held) => {
  let id = held.id;
  const run = async (): Promise<RevokeResult> => {
    try {
      if (!id) id = idOf((await bearer(held.key, '/auth/whoami', 'GET')).body);
      if (!id) return 'noid';
      const r = await bearer(held.key, `/auth/api-keys/${encodeURIComponent(id)}`, 'DELETE');
      if (r.status === 401 || r.status === 404 || (r.status >= 200 && r.status < 300)) return 'revoked';       // revoked, or the server already refuses the key
      return 'pending';
    } catch { return id ? 'pending' : 'noid'; }
  };
  const r = await Promise.race([run(), timeout(REVOKE_DEADLINE_MS)]);
  return r === 'timeout' ? (id ? 'pending' : 'noid') : r;
};
const idOf = (body: unknown): string => (body && typeof body === 'object' && typeof (body as Record<string, unknown>).key_id === 'string' ? (body as { key_id: string }).key_id : '');

/** The pending-revoke file: a list (at most 8) of {id, tries}: the ids of keys the phone has let go of and the server has not yet revoked, each with how many retries answered "not this key's". An id is written (atomically) BEFORE the key is
 * deleted, so a kill or a timeout at any later step leaves it; a later sign-out adds its id and never replaces one that is unresolved. When the list is full the entry that has answered "not yours" most goes (a tie drops the oldest). */
export type PendingEntry = { id: string; tries: number };
const PENDING_REVOKE_MAX = 8;
const parsePending = (text: string | null): PendingEntry[] => {
  try {
    const o = JSON.parse(text ?? '');
    const list: unknown[] = Array.isArray(o) ? o : [o];                       // a file of the first form held one object
    return list.filter((e): e is { id: string; tries?: unknown } => !!e && typeof (e as { id?: unknown }).id === 'string' && (e as { id: string }).id !== '').map((e) => ({ id: e.id, tries: Number(e.tries) || 0 }));
  } catch { return []; }
};
const readPending = async (storage: Storage | undefined): Promise<PendingEntry[]> => (storage ? parsePending(await readText(storage, PENDING_REVOKE_FILE)) : []);
const writePending = async (storage: Storage | undefined, list: PendingEntry[]): Promise<boolean> => (list.length === 0 ? removeFile(storage, PENDING_REVOKE_FILE) : mark(storage, PENDING_REVOKE_FILE, JSON.stringify(list)));
// Every change to the file is one read-modify-write inside this queue (one promise chain): the retry's network calls run outside it, and its result is applied inside it against a fresh read.
let pendingQueue: Promise<unknown> = Promise.resolve();
const serialPending = <T>(f: () => Promise<T>): Promise<T> => { const r = pendingQueue.then(f, f); pendingQueue = r.then(() => undefined, () => undefined); return r; };
const addPending = (storage: Storage | undefined, id: string): Promise<boolean> => serialPending(async () => {
  const list = await readPending(storage);
  if (list.some((e) => e.id === id)) return true;
  if (list.length >= PENDING_REVOKE_MAX) {
    let worst = 0;
    list.forEach((e, i) => { if (e.tries > list[worst].tries) worst = i; });      // the most-answered "not yours"; a tie drops the oldest
    list.splice(worst, 1);
  }
  list.push({ id, tries: 0 });
  return writePending(storage, list);
});
const dropPending = (storage: Storage | undefined, id: string): Promise<void> => serialPending(async () => { await writePending(storage, (await readPending(storage)).filter((e) => e.id !== id)); });

/** Retry the revokes of the list, signed in (at launch, and after a sign-in): with the key held now, each entry in turn. 2xx: done, the entry goes. 404 or 403: this key cannot revoke it (another account's key, or a narrower one): the entry stays,
 * since the account it belongs to may sign in later, and goes after 60 such answers. A phone that cannot reach the server stops and keeps what is left. An entry that is the key the phone holds is stale (the sign-out did not happen) and goes.
 * The answers are applied to a fresh read inside the queue, so an id a sign-out added while this waited on the network is kept. */
export async function retryPendingRevoke(storage: Storage | undefined, store: Store | undefined, opts: { budgetMs?: number } = {}): Promise<void> {
  if (!storage || !store) return;
  const list = await readPending(storage);
  if (list.length === 0 || (await keyState()).state !== 'present') return;
  // A budget is split among the requests as their own deadlines (a timer here would belong to whichever answer started the launch's settle); a request that runs out counts as not reachable.
  const timeoutMs = opts.budgetMs ? Math.max(1, Math.floor(opts.budgetMs / list.length)) : undefined;
  const gone = new Set<string>(); const answered = new Set<string>();
  let reachable = true;
  for (const p of list) {
    if (!reachable) break;
    if ((store.get(KEY_ID_NAME) ?? '') === p.id) { gone.add(p.id); continue; }          // the key is still this phone's: the sign-out did not happen, and this must not end it
    try { await authedJSON(`/auth/api-keys/${encodeURIComponent(p.id)}`, { method: 'DELETE', timeoutMs }); gone.add(p.id); }
    catch (e) {
      if (e instanceof HTTPError && (e.status === 404 || e.status === 403)) answered.add(p.id);
      else reachable = false;
    }
  }
  await serialPending(async () => {
    const now = await readPending(storage);
    const next: PendingEntry[] = [];
    for (const e of now) {
      if (gone.has(e.id)) continue;
      if (answered.has(e.id)) { if (e.tries + 1 < PENDING_REVOKE_KEEP_TRIES) next.push({ id: e.id, tries: e.tries + 1 }); continue; }
      next.push(e);
    }
    await writePending(storage, next);
  });
}

/** The sign-out: the result carries the wipe counter (a monotonic value the contract passes on to the sources that keep state in memory). */
export async function accountSignOut(
  storage: Storage | undefined, store: Store | undefined, native: SignOutNative | null | undefined,
  opts: { wipes?: Wipe[]; deadlineMs?: number; crash?: (step: string) => void; revoke?: RevokeHeld; held?: HeldKey | null; platform?: string } = {},
): Promise<SignOutResult> {
  const r = await signOutInner(storage, store, native, opts);
  return { ...r, epoch: wipes };
}

async function signOutInner(
  storage: Storage | undefined, store: Store | undefined, native: SignOutNative | null | undefined,
  opts: { wipes?: Wipe[]; deadlineMs?: number; crash?: (step: string) => void; revoke?: RevokeHeld; held?: HeldKey | null; platform?: string } = {},
): Promise<Omit<SignOutResult, 'epoch'>> {
  if (await webCookieMode()) return webSignOut(storage, store, opts.wipes);
  if (!native || native.available === false) return { done: false, failed: '', message: 'Sign-out needs the app’s own module, which is not here. Nothing was changed.' };
  const sharedOnly = opts.platform === 'android' || !(await accountStores(native));
  const step = opts.crash ?? ((): void => undefined);
  // The marker first: if the app dies after the key is gone and before the wipes are finished, the next launch finishes them (and if the key is still there, it clears it).
  const token = signoutToken();
  if (!(await mark(storage, PENDING_FILE, token))) return { done: false, failed: '', message: 'Sign-out did not start. Try again.' };
  step('marker');
  // What the phone holds is read now, before native lets go of it. Its id goes into the pending-revoke file BEFORE anything is deleted (a kill, a timeout or a failed step later cannot lose it); the server revoke is made
  // after native has flushed the run sheet (it posts under the key, so the key must still work) and cleared the phone.
  const held = opts.held !== undefined ? opts.held : heldKey(store);
  if (held && held.id && !(await addPending(storage, held.id))) {
    await removeFile(storage, PENDING_FILE);
    return { done: false, failed: '', message: 'Sign-out did not start. Try again.' };
  }
  step('revoke-recorded');
  // The generation moves and sealing stops BEFORE the native call: a write in flight that would land after the key is gone refuses itself.
  await beginSignOut();
  step('begun');
  let late = false;
  let nativeDone: Promise<unknown>;
  if (sharedOnly) {
    if (!(await sharedCredentialsGone())) {
      abortSignOut(true);
      return { done: false, failed: '', message: 'Sign-out did not finish. Try again.' };
    }
    nativeDone = Promise.resolve({ done: true });
  } else {
    try { nativeDone = native.later ? native.later({ op: 'signOut', gen: accountGeneration(), keyId: held?.id || undefined }) : Promise.resolve({ done: false }); } catch { nativeDone = Promise.resolve({ done: false }); }
  }
  const wipes = opts.wipes ?? DATA_WIPES;
  // A native call that outlives the deadline keeps its continuation: if it answers done:true later, the shared stores are wiped then and the marker goes.
  nativeDone.then(async (r) => {
    if (!late || !r || (r as { done?: unknown }).done !== true) return;
    if ((await keyState()).state === 'present') return;                          // a sign-in finished inside the window: its key and stores are its own
    await sharedWipeThen(storage, store, async () => { if (storage && (await readText(storage, PENDING_FILE)) !== token) return; await removeFile(storage, STAMP_FILE); await removeFile(storage, PENDING_FILE); });
    // The key was let go of late: the server revoke is made now, with the key that was held, and its id forgotten only when the server has answered.
    if (held && (await (opts.revoke ?? revokeDirect)(held)) === 'revoked' && held.id) await dropPending(storage, held.id);
  }, () => undefined);
  const r = await Promise.race([nativeDone.then((x) => x, () => ({ done: false, threw: true })), timeout(opts.deadlineMs ?? NATIVE_DEADLINE_MS)]);
  if (r === 'timeout') { late = true; return { done: false, failed: '', message: 'Sign-out is taking long. The phone finishes clearing by itself; if the key was already let go of, the server revokes it the next time you sign in to this account, or revoke it now from Settings on the web.' }; }   // the marker stays; sealing stays off
  const ans = r as { done?: unknown; threw?: boolean };
  if (ans.done !== true) {
    // Not signed out (the key may still be there). An explicit "not done" means the key remains: the marker goes. A throw is unknown: the marker stays and the next
    // reconcile decides by the key (present: the marker is cleared and nothing is wiped).
    abortSignOut(!ans.threw);                                                    // a throw is unknown: the radio is not handed the new generation (api.ts)
    if (!ans.threw) { await removeFile(storage, PENDING_FILE); if (!(ans as { superseded?: boolean }).superseded && held?.id) await dropPending(storage, held.id); }      // a superseded sign-out left a newer key: the old id stays to be revoked
    return { done: false, failed: '', message: 'Sign-out did not finish. Try again.' };
  }
  step('native');
  const result: RevokeResult | 'none' = held ? await (opts.revoke ?? revokeDirect)(held) : 'none';
  let note = '';
  if (result === 'revoked' && held?.id) await dropPending(storage, held.id);
  else if (result === 'pending') note = REVOKE_PENDING_NOTE;
  else if (result === 'noid') note = REVOKE_NOID_NOTE;
  if (!sharedOnly) forgetCredentials();                                           // the native half deleted the Keychain items; shared-only already forgot and verified them before the revoke
  const run = wipes.map((w) => ({ ...w, run: async (s: Storage | undefined, st: Store | undefined) => { step('wipe:' + w.name); return w.run(s, st); } }));
  const failed = [...(await wipeAll(storage, store, run)), ...(opts.wipes ? [] : await leftovers(storage))];
  step('wiped');
  if (failed.length === 0) { await removeFile(storage, STAMP_FILE); await removeFile(storage, PENDING_FILE); return { done: true, failed: '', message: note }; }
  // Signed out, but not everything could be cleared: the marker and the stamp stay, the next launch tries again, and the page says which stores.
  return { done: true, failed: failed.join(','), message: `Signed out, but these could not be cleared yet: ${failed.join(', ')}. They will be cleared the next time the app starts.${note ? ' ' + note : ''}` };
}

/** Sign-out of a browser's cookie session: the marker, the server's logout, then the shared wipes. A logout that did not answer keeps the marker and
 * wipes nothing; the next launch decides by the session (still there: the marker goes; gone: the wipe is finished). */
async function webSignOut(storage: Storage | undefined, store: Store | undefined, wipes_?: Wipe[]): Promise<Omit<SignOutResult, 'epoch'>> {
  if (!(await mark(storage, PENDING_FILE, signoutToken()))) return { done: false, failed: '', message: 'Sign-out did not start. Try again.' };
  await beginSignOut();
  if (!(await logoutWebSession())) { abortSignOut(true); return { done: false, failed: '', message: 'Sign-out did not finish. Try again.' }; }
  const failed = [...(await wipeAll(storage, store, wipes_ ?? DATA_WIPES)), ...(wipes_ ? [] : await leftovers(storage))];
  abortSignOut(true);        // the cookies are gone: nothing is left to hold sealing off for
  if (failed.length === 0) { await removeFile(storage, STAMP_FILE); await removeFile(storage, PENDING_FILE); return { done: true, failed: '', message: '' }; }
  return { done: true, failed: failed.join(','), message: `Signed out, but these could not be cleared yet: ${failed.join(', ')}. They will be cleared the next time the app starts.` };
}

// The launch's settle is shared as a VALUE, never as a kept promise (docs/problems/shared-settle-promise-fails-every-request-2026-11-25.md). Exact resumes every step of an async function under the answer that
// called it, and refuses a timer, a fetch or a native call once that answer is let go (asked again with new arguments): a run another answer started can end refused, and a kept promise would carry
// that refusal to every later answer for the life of the process. So: a run that rejects is not kept, a run whose key read threw is not taken by another answer as the launch's answer, and the run
// arms no timer of its own (the pending-revoke retry is bounded by its requests' `exactTimeout`). While a run is in flight a later answer waits on it (one reconcile at a time: the wipes run once).
type SettleRun = { result: Reconciled; sure: boolean; counted?: boolean };
let settledValue: Reconciled | null = null;
let settledChanges = 0;                             // the browser-session account the held value was made under (api.ts `webAccountChanges`)
let settlingKnown: boolean | null = null;   // whether the in-flight settle run knew the platform
let settling: Promise<SettleRun> | null = null;
let settleEpoch = 0;
let unsureRuns = 0;
/** A run whose key read threw is taken as the launch's answer after this many (a bridge that always throws: the launch then does nothing, as an unreadable key does). */
const UNSURE_RUNS_KEPT = 3;
/** The pending-revoke retry at launch: its requests share this deadline (each its share, as `exactTimeout`), so the first answer is never held longer by it. */
export const LAUNCH_REVOKE_BUDGET_MS = 3000;

async function settleRun(storage: Storage | undefined, store: Store | undefined, native: Native): Promise<SettleRun> {
  await forgetOldCopy(storage);
  const seen = { keyError: false };
  const result = await reconcile(storage, store, native, seen);
  await retryPendingRevoke(storage, store, { budgetMs: LAUNCH_REVOKE_BUDGET_MS }).catch(() => undefined);
  return { result, sure: !seen.keyError };
}

/** The first answer after a launch waits for this: it is `reconcile` with the app module's native ops, once per launch (and again after `adoptKey`). */
export async function settleAccount(storage: Storage | undefined, store: Store | undefined, native: Native = nativeOf(nativeLater()), opts: { platformKnown?: boolean } = {}): Promise<Reconciled> {
  for (;;) {
    if (accountSettled()) return settledValue!;
    const epoch = settleEpoch;
    // A caller that knows the platform does not join a run that started without it; otherwise the run's
    // own knowledge decides whether a native failure may be cached.
    const mine = !settling || (opts.platformKnown !== false && settlingKnown === false);
    if (mine) { settling = settleRun(storage, store, native); settlingKnown = opts.platformKnown !== false; }
    const run = settling as Promise<SettleRun>;
    const known = settlingKnown !== false;
    let out: SettleRun;
    try { out = await run; } catch (e) {
      if (settling === run) { settling = null; settlingKnown = null; }                                    // not kept: the next answer reconciles again
      if (mine) throw e;
      continue;                                                                  // another answer's run failed: this answer runs its own
    }
    if (settling === run) { settling = null; settlingKnown = null; }
    if (epoch !== settleEpoch) return out.result;                               // a sign-in reset it meanwhile: this answer goes on with what it saw, the next one reconciles the new key
    if (!out.sure && !out.counted) { out.counted = true; unsureRuns += 1; }
    if (out.sure || unsureRuns >= UNSURE_RUNS_KEPT) {
      // A native half that failed before the platform was known may be Android's absent app module: do not
      // cache it; the next answer, after an account source names the platform, reconciles again.
      if (!known && out.result.failed.includes('native')) { if (mine) return out.result; continue; }
      settledValue = out.result; settledChanges = webAccountChanges(); unsureRuns = 0; return out.result;
    }
    if (mine) return out.result;                                                 // its own run, as before; not kept for the others
  }
}
/** Whether the launch's reconcile is held (settledValue set): app.ts then skips the per-answer native capability probe. */
export const accountSettled = (): boolean => settledValue !== null && settledChanges === webAccountChanges();
/** For tests. */
export function resetSettled(): void { settledValue = null; settling = null; settlingKnown = null; unsureRuns = 0; settleEpoch += 1; }

/** Keep the key a sign-in made and have the account reconciled again at the next answer: the new key may be another account's (the old one was refused), and `settleAccount` runs once per launch otherwise, so the old account's stored data would be read under the new key. `reconcile` then sees a stamp that is not this key's and wipes. */
export function adoptKey(store: { set(n: string, v: string): void; forget(n: string): void }, key: string, keyId: string): void {
  markAccountTransition();
  keepKey(store, key, keyId);
  resetSettled();
}
