// (Named api.ts, not server.ts: Exact reads a server.ts beside app.ts as the test backend.)
// The one place that knows where the paper's server is and how a request to it is made.
// Staging and production are the same host today (https://choir.news); a second host is a second constant, never a
// literal elsewhere. The constant lives in app.ts because the build reads the grant `net.fetch ${ORIGIN}` there without running modules.
// Every request goes to apiOrigin() (origin.ts): API_BASE_URL when baked, else the page's own origin on web (same-origin on
// choir.news and its previews), else ORIGIN as before (native hosts and unit tests).
//
// The routes the shared pages call are public: no sign-in, no token, so nothing here reads the secret store.
// Logs written from here carry counts and ids only, never a title.

import { ORIGIN } from './app.ts';
import { configuredOrigin, webCookieEligible } from './origin.ts';
import type { WebSession } from './app-signin.ts';
export type { WebSession };
import { COMPUTER_ID_NAME, KEY_ID_NAME, KEY_NAME } from './app-signin.ts';
import type { Storage } from './app.contract.d.ts';
import { WORDS } from './words.ts';
import { clock } from './clock.ts';
import { recordHttp } from './telemetry.ts';

export { ORIGIN };

/** The origin every request uses: the baked API_BASE_URL, else the page's origin on web, else ORIGIN (native/tests). */
export function apiOrigin(): string { return configuredOrigin(ORIGIN); }

/** One HTTP telemetry mark: route template, method, status and latency from the passed clock fact only (never a URL query, header, key or body). */
function noteHttp(method: string, path: string, status: number, started: number, outcome: 'ok' | 'http_error' | 'network' | 'timeout' | 'not_json', reqGen: number): void {
  if (reqGen !== generation) return;
  try {
    const end = clock.ms;
    const latency = started > 0 && end >= started ? end - started : 0;
    recordHttp({ method, path, status, latencyMs: latency, outcome, at: end > 0 ? end : started });
  } catch { /* telemetry never breaks a request */ }
}
const timedOut = (e: unknown): boolean => (e as { kind?: string } | null)?.kind === 'Timeout' || (e as { name?: string } | null)?.name === 'TimeoutError';

/** How long a request may take before it fails (milliseconds). A deadline, not a rate limit. */
export const TIMEOUT_MS = 15000;

export type Query = Record<string, string | number>;

export function url(path: string, query: Query = {}): string {
  const origin = apiOrigin();
  const keys = Object.keys(query);
  if (keys.length === 0) return origin + path;
  return origin + path + '?' + keys.map((k) => `${encodeURIComponent(k)}=${encodeURIComponent(String(query[k]))}`).join('&');
}

/** GET a public route as text, for a body too large to parse whole (a published story's bundle). */
export async function getText(path: string, query: Query = {}): Promise<string> {
  const started = clock.ms > 0 ? clock.ms : 0;
  const reqGen = generation;
  let response: Response;
  try { response = await fetch(url(path, query), { method: 'GET', headers: { accept: 'application/json' }, exactTimeout: TIMEOUT_MS } as RequestInit); }
  catch (e) { noteHttp('GET', path, 0, started, timedOut(e) ? 'timeout' : 'network', reqGen); throw e; }
  noteHttp('GET', path, response.status, started, response.ok ? 'ok' : 'http_error', reqGen);
  if (!response.ok) throw new Error(`${path} answered ${response.status}`);
  return response.text();
}

/** A JSON reply and the server's own clock (the `Date` header, as epoch milliseconds; null when it sent none). */
export type Reply = { youtubeOwner?: string; body: unknown; serverTime: number | null; raw: string };

/** GET a public route. Throws on a transport error, a status outside 200 to 299 or a body that is not JSON. */
export async function getJSON(path: string, query: Query = {}, timeoutMs?: number): Promise<Reply> {
  const started = clock.ms > 0 ? clock.ms : 0;
  const reqGen = generation;
  let response: Response;
  try { response = await fetch(url(path, query), { method: 'GET', headers: { accept: 'application/json' }, exactTimeout: timeoutMs ?? TIMEOUT_MS } as RequestInit); }
  catch (e) { noteHttp('GET', path, 0, started, timedOut(e) ? 'timeout' : 'network', reqGen); throw e; }
  if (!response.ok) {
    noteHttp('GET', path, response.status, started, 'http_error', reqGen);
    throw new Error(`${path} answered ${response.status}`);
  }
  const raw = await response.text();
  // A large reply (a story bundle was 1.6 MB): its text and its JSON are not decoded in one turn (Exact gives a turn about 100 ms of CPU; Bun has no scheduler).
  if (raw.length > 200_000) { const sc = (globalThis as { scheduler?: { yield?: () => Promise<void> } }).scheduler; if (sc?.yield) await sc.yield(); }
  let body: unknown;
  try { body = JSON.parse(raw); } catch {
    noteHttp('GET', path, response.status, started, 'not_json', reqGen);
    throw new Error(`${path} answered a body that is not JSON`);
  }
  noteHttp('GET', path, response.status, started, 'ok', reqGen);
  const date = response.headers.get('date');
  const parsed = date ? Date.parse(date) : NaN;
  return { body, serverTime: Number.isFinite(parsed) ? parsed : null, raw };
}

// ---------------------------------------------------------------------------------------------------------------------
// Signed-in requests: the listener's own computer. The one seam every page calls (the lane `exact-signin` owns it).
//
// What sign-in keeps (app-signin.ts writes it; the voice code in Swift reads the same Keychain items):
//   the Exact secrets `choir.key` (the bearer key, a secret), `choir.key-id` (not a secret; revokes the key at sign-out) and `choir.computer-id`
//   (not a secret; the listener's computer), granted `secret.keep` in app.ts. On Apple they are Keychain generic passwords, service = the app's
//   bundle id, account = the name, AfterFirstUnlockThisDeviceOnly, not synchronizable (docs/reference/exact/passkeys.md).
// They are read through the store an answer is handed (`bindStore`, called at every answer in app.ts). The key is read for
// each request, held in no state, and is in no log, no error and no page. A key another account signs in with is simply read next time.
// The reads go through one small interface (`get`, `session`, `keystate`: the credential source). Production's is `storeSource`; a test, or a host with no store,
// binds the same interface with `bindNative`.
// Where the key goes: only to ORIGIN (a path that is not a plain absolute path on it is refused before the key is read).
// There is no refresh: the key is long-lived and the server answers 401 when it is revoked (the Swift client did the same).
//
// Exact Web in a browser has no key: a page on the API's own origin (origin.ts `webCookieEligible`) with no kept key is signed in by the web
// client's HttpOnly cookies, which no code here can read. Such a request carries `credentials: 'include'` and no Authorization. The access cookie
// lasts five minutes, so a 401 asks GET /auth/session once (it rotates the cookies) and repeats the request, as frontend/src/lib/auth.js does.

/** The listener has no usable session: nothing was kept, or the server refused the key (401). Pages answer their sign-in state. */
/** Why there is no session: `none` (no key), `locked` (the key exists but cannot be read yet: before the first unlock), `refused` (the server refused the key, a 401). Pages say a different thing for each. */
export type SignedOutReason = 'none' | 'locked' | 'refused' | 'unknown';
export class SignedOutError extends Error {
  reason: SignedOutReason;
  /** The refusal came from Exact's "no store here" (an answer that was let go, or background work): the work of that answer stops quietly (refused.ts `refusedHere`). */
  noStore: boolean;
  constructor(message = 'not signed in', reason: SignedOutReason = 'none', noStore = false) { super(message); this.name = 'SignedOutError'; this.reason = reason; this.noStore = noStore; }
}

/** Exact's refusal of a store read between answers: its message contains "no store here" (door.rs `no_store`). The ONE place the message is read; everything else carries the flag. Works on a copy that is not an Error. */
export const isNoStore = (e: unknown): boolean => /no store here/.test(String((e && typeof e === 'object' ? (e as { message?: unknown }).message : e) ?? ''));
/** True when the key could not be READ (`locked`, `unknown`): the listener may well be signed in. A page must not say sign in or sign out for it, and must not treat it as a 401. `none` and `refused` are the only reasons that mean signing in. */
/** A SignedOutError by name, so an error that crossed a boundary as a copy (same name and reason) is classed as the original. The ONE test every site uses. */
export const isSignedOut = (e: unknown): e is SignedOutError => !!e && typeof e === 'object' && (e as { name?: unknown }).name === 'SignedOutError';
export const isUnreadable = (e: unknown): e is SignedOutError => isSignedOut(e) && (e.reason === 'locked' || e.reason === 'unknown');
/** The words for a key that could not be read (`WORDS.locked` or `WORDS.unknown`), or null for any other failure: the ONE place a page learns what to say for it. Every `SignedOutError` site asks this first. */
export const unreadableWords = (e: unknown): string | null => (isUnreadable(e) ? (e.reason === 'locked' ? WORDS.locked : WORDS.unknown) : null);
/** The status a request seam reports for a SignedOutError: 401 only when signing in is the answer; 503 ("could not do this just now, try again") for a key that could not be read. */
export const signedOutStatus = (e: unknown): number => (isUnreadable(e) ? 503 : 401);

/** The server answered a status outside 200 to 299 (other than 401). `message` is only the server's own short `error` string. */
export class HTTPError extends Error {
  status: number;
  retryAfter: number | null;
  constructor(status: number, message: string, retryAfter: number | null = null) { super(message); this.name = 'HTTPError'; this.status = status; this.retryAfter = retryAfter; }
}

export type Authed = { method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'; query?: Query; body?: unknown; headers?: Record<string, string>; timeoutMs?: number };

/** The three accounts the sign-in keeps (their secret names are in app-signin.ts); the credential source answers no other name. */
export const KEYCHAIN_ACCOUNTS = ['api-key', 'key-id', 'computer-id'] as const;
type Account = (typeof KEYCHAIN_ACCOUNTS)[number];
const SECRET_OF: Record<Account, string> = { 'api-key': KEY_NAME, 'key-id': KEY_ID_NAME, 'computer-id': COMPUTER_ID_NAME };

/** The secret store of an answer (`Store` in app.contract.d.ts), as far as the credentials use it. */
export type SecretStore = { get(name: string): string | null; set(name: string, value: string): void; forget(name: string): void };
let secrets: SecretStore | undefined;
/** app.ts hands the store over at every answer. */
export function bindStore(store: SecretStore | null | undefined): void { if (store) secrets = store; }
/** Remove the three items (sign-out and a refused key): the native half deletes the same Keychain items, and this makes the store's own state agree. */
export function forgetCredentials(): void {
  invalidateWebSessionCache();
  if (!secrets) return;
  for (const name of [KEY_NAME, KEY_ID_NAME, COMPUTER_ID_NAME]) { try { secrets.forget(name); } catch { /* absent */ } }
}

/** All three Exact secrets are absent (a sign-out's verification). A read that throws is not absent. */
export async function credentialsAbsent(): Promise<boolean> {
  const r = credentials();
  if (!r || r.available === false) return false;
  for (const account of KEYCHAIN_ACCOUNTS) {
    try {
      const answer = (await r.later({ op: 'get', account })) as { found?: unknown; unreadable?: unknown } | null;
      if (answer?.found !== false || answer.unreadable === true) return false;   // a store that could not be read is not "absent"
    } catch { return false; }
  }
  return true;
}

/** The credential source over the secret store: the three ops the readers below use. A read that throws (a Keychain that is locked before the first unlock) is `unreadable`, never "absent". */
function storeSource(store: SecretStore): NativeReader {
  const read = (name: string): string | null => { const v = store.get(name); return typeof v === 'string' && v !== '' ? v : null; };
  return {
    available: true,
    later: async (r: { op: string; account?: Account }) => {
      try {
        if (r.op === 'keystate') return { state: read(KEY_NAME) === null ? 'absent' : 'present' };
        if (r.op === 'session') { const k = read(KEY_NAME); return k === null ? { found: false } : { found: true, value: k, computerId: read(COMPUTER_ID_NAME) ?? '' }; }   // a read outside an answer throws (Exact door.rs:45-53); the catch says so
        if (r.op === 'get' && r.account && r.account in SECRET_OF) { const v = read(SECRET_OF[r.account]); return v === null ? { found: false } : { found: true, value: v }; }
        return { found: false };
      } catch (e) {
        // Exact refuses a read between answers with a message that says "no store here" (door.rs `no_store`, LLP 1146 D3); a Keychain failure carries its own error name. The distinction is made HERE, once, and travels as a flag.
        const noStore = isNoStore(e);
        return r.op === 'keystate' ? { state: 'unreadable', noStore } : { found: false, unreadable: true, noStore };       // session and get alike: a refused read is never "absent"
      }
    },
  };
}
/** Where the key is read from: the store of the last answer, else what `bindNative` was given (tests). */
const credentials = (): NativeReader | undefined => (secrets ? storeSource(secrets) : reader);

/** The data module's one native module, as far as this file uses it. */
export type NativeReader = { available?: boolean; later(request: { op: string; account?: Account; b64?: string; aad?: string; [key: string]: unknown }): Promise<unknown> };
/** app.ts hands over the module's native handle at every answer (adoptNative). */
let reader: NativeReader | undefined;
let readerUsable = false;
/** True once ANY app-module op has answered (a key read, a key state): the native module is there, and the host decision (host.ts) can no longer say "no native". */
let nativeAnswered = false;
export const nativeHasAnswered = (): boolean => nativeAnswered;
export function bindNative(native: NativeReader | null | undefined): void { reader = native ?? undefined; readerUsable = !!reader && reader.available !== false; }
let lastNative = '';
/** What app.ts calls at every answer: a handle that is missing or not available NEVER replaces a usable one (the first real run showed Settings, Files and Mail signed out for a whole
 * launch although the key answered: a source answered without a usable native handle, and the next source's call found none). Logged on change, with the source's name. */
export function adoptNative(native: NativeReader | null | undefined, source = ''): void {
  const usable = !!native && native.available !== false;
  const state = usable ? 'usable' : native ? 'unavailable' : 'missing';
  if (state !== lastNative) { lastNative = state; console.log(`api: native handle ${state} (answering ${source})`); }
  if (usable && (!readerUsable || native !== reader)) invalidateWebSessionCache();
  if (usable) { reader = native!; readerUsable = true; }
  else if (!reader) { reader = native ?? undefined; readerUsable = false; }
  else if (native === reader) { readerUsable = false; }
}

/** The native handle tests adopted (the deck package's fallback under `bun test` reads it). */
export function adoptedNative(): NativeReader | undefined { return reader; }

/** The app module's `later`, for the native pair that seals mail (mail-seal.ts); null when there is no module. */
export function nativeLater(): ((request: { op: string; account?: Account; b64?: string; aad?: string; [key: string]: unknown }) => Promise<unknown>) | null {
  if (!reader || reader.available === false) return null;
  const native = reader;
  // The first native call of a JS context announces this context's generation, as a BOOT (the native module instance lives per session, a reload of the bundle does not restart it: docs/reference/exact/native-modules.md "Threading and lifecycle"), before anything else
  // goes over: native adopts a boot even when it is below the newest generation it saw in an earlier context, so a restart at 0 is not refused for the life of the process (AutoradioKit `SharedGeneration.boot`).
  // Sent first, not waited for: native takes its calls in the order they arrive, and a native that never answers the announcement must not stop every call behind it.
  return (r) => {
    if (r.op !== 'generation' && !bootSent) bootSent = Promise.resolve(native.later({ op: 'generation', gen: generation, boot: true })).then(() => undefined, (e: unknown) => { console.log(`api: the boot announcement failed (${e instanceof Error ? e.message : 'threw'}): native keeps the generation it last saw`); });
    return native.later(r);
  };
}
let bootSent: Promise<void> | null = null;
/** For tests: a fresh JS context (the boot is announced again). */
export function resetBootForTest(): void { bootSent = null; }
/** Tell native the generation shared code is at NOW (a floor: native refuses what is stamped below it from here on). The wipe's last act, so nothing computed before it can land after it. */
/** A deadline, not a limit: a native that does not answer must not hold the sign-out; the failure is said in the log (the proof reads it) and native keeps refusing by the generation it last knew. */
let announceDeadlineMs = 5000;
export function setAnnounceDeadlineForTest(ms: number | undefined): void { announceDeadlineMs = ms ?? 5000; }
export async function announceGeneration(): Promise<void> {
  const later = nativeLater();
  if (!later) return;
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const out = await Promise.race([later({ op: 'generation', gen: generation }).then(() => 'ok', (e: unknown) => `threw: ${e instanceof Error ? e.message : String(e)}`), new Promise<string>((res) => { timer = setTimeout(() => res(`no answer in ${announceDeadlineMs} ms`), announceDeadlineMs); })]);
    if (out !== 'ok') console.log(`account: the generation floor ${generation} was not announced to native (${out}); native refuses by the generation it last knew`);
  } catch (e) { console.log(`account: the generation floor ${generation} was not announced to native (${e instanceof Error ? e.message : 'threw'})`); }
  finally { if (timer !== undefined) clearTimeout(timer); }
}

/** One kept item. `null` only when the source answered `found: false`. A refusal, a throw or an answer that is not a clear yes or no is a SignedOutError `unknown`: a failed read is not "absent". Display-only callers (keptComputerId) catch it. */
async function keptItem(account: Account): Promise<string | null> {
  const source = credentials();
  if (!source || source.available === false) return null;
  type Item = { found?: unknown; value?: unknown; unreadable?: unknown };
  let r = null as Item | null;
  try { r = (await source.later({ op: 'get', account })) as Item | null; } catch { throw new SignedOutError('the item could not be read', 'unknown'); }
  if (!r || typeof r !== 'object' || r.unreadable === true || typeof r.found !== 'boolean') throw new SignedOutError('the item could not be read', 'unknown');
  if (r.found === false) return null;
  if (typeof r.value !== 'string' || r.value === '') throw new SignedOutError('the item could not be read', 'unknown');
  return r.value;
}

/** No session: is the key absent, or only unreadable (locked)? One read-only native question. */
async function noSessionReason(): Promise<SignedOutReason> {
  const source = credentials();
  if (!source) return 'none';                                // no source at all: the host has no key store; the page says there is nothing signed in (the card says whether signing in exists)
  try { const r = (await source.later({ op: 'keystate' })) as { state?: unknown; noStore?: unknown } | null | undefined; return r && r.state === 'unreadable' ? (r.noStore === true ? 'unknown' : 'locked') : r && r.state === 'absent' ? 'none' : 'unknown'; } catch { return 'unknown'; }       // a bridge that throws or says nothing: say so, never "sign in"
}

// ---- the browser's cookie session (Exact Web)

/** The discovery key and the refused mark of the cookie session: never a SHA-256, so it can never equal a key's digest. */
const WEB_SESSION = 'web-cookie';
const WEB_TIMEOUT_MS = 8000;
/** The last account the cookie answered for (a digest, memory only), and how often it has become another one. */
let webAccount = '';
let webChanges = 0;
/** Moves when the browser's session becomes another account's: account.ts then reconciles again. */
export const webAccountChanges = (): number => webChanges;
const webDigest = async (userId: string): Promise<string> => `${WEB_SESSION}:${await digestOf(`user:${userId}`)}`;

/** True when requests are signed by the browser's cookie: a same-origin web page with no kept key. A store that cannot be read is not "no key". */
export async function webCookieMode(): Promise<boolean> {
  if (!webCookieEligible(apiOrigin())) return false;
  try { return (await keptSession()) === null; } catch { return false; }
}

// A WEB FINISH THAT MAY SET COOKIES (app-signin.ts, the head of the file). One at most; a newer one takes its place. While any watch is active a resource-side account read answers "not known",
// never logging out from a resource answer that Exact can cancel on a re-ask. Once the attempt is not wanted, a session of its address is ended by the dedicated `signInClean` mutation (or the next
// `signInSessionRead` from sign-in itself). While `out` is true the watch has a send-based upper bound (`WATCH_SEND_MS`); once `answered()` runs, cleanup gets `WATCH_CLEAN_MS` from `answeredAt`,
// and never expires mid-`endUnwanted`. After that window a sign-in of the same address elsewhere in this browser is not ours to end.
const WATCH_SEND_MS = 30000;
const WATCH_CLEAN_MS = 16000;
type Watch = { email: string; since: number; answeredAt: number | null; wanted: () => boolean; out: boolean };
let watch: Watch | null = null;
let cleaningWatch: Watch | null = null;
let cleanFlight: { w: Watch; wasOut: boolean; p: Promise<WebSession> } | null = null;
const watched = (): Watch | null => {
  if (!watch) return null;
  if (cleaningWatch === watch) return watch;
  if (watch.out) {
    if (Date.now() - watch.since > WATCH_SEND_MS) watch = null;
  } else if (watch.answeredAt !== null && Date.now() - watch.answeredAt > WATCH_CLEAN_MS) {
    watch = null;
  }
  return watch;
};
export function openWebSignIn(email: string, wanted: () => boolean): { answered(): void; close(): void } {
  invalidateWebSessionCache();
  const mine: Watch = { email: email.toLowerCase(), since: Date.now(), answeredAt: null, wanted, out: true };
  watch = mine;
  return {
    answered: () => { if (mine.out) { mine.out = false; mine.answeredAt = Date.now(); } invalidateWebSessionCache(); },
    close: () => { if (watch === mine) watch = null; invalidateWebSessionCache(); },
  };
}
export const webSignInOutstanding = (): boolean => watched()?.out === true;
/** True while a cancelled/superseded browser finish still has an active cleanup watch within its window. */
export const webSignInCleaning = (): boolean => { const w = watched(); return w !== null && !w.wanted(); };

const NO_SESSION: WebSession = { authenticated: false, reason: 'none' };
const TRANSIENT: WebSession = { authenticated: false, transient: true };

/** How long a definitive cookie-session answer is reused (ms): short, so cross-tab sign-in and expiry are noticed promptly; every credential/session boundary clears it. */
const WEB_SESSION_CACHE_MS = 2000;
let webSessionCache: { sess: WebSession; at: number; origin: string } | null = null;
let webSessionEpoch = 0;
let webCacheEpoch = 0;
let webSessionOrigin = '';
let sessionFlight: { origin: string; p: Promise<WebSession> } | null = null;
let freshSessionFlight: { origin: string; p: Promise<WebSession> } | null = null;
let webSessionNow = (): number => Date.now();
/** For tests: the clock the short session cache reads (reset by resetSeam). */
export function setWebSessionClockForTest(now?: () => number): void { webSessionNow = now ?? (() => Date.now()); }
function dropWebSessionCache(): void { webSessionCache = null; sessionFlight = null; freshSessionFlight = null; webCacheEpoch += 1; }
function invalidateWebSessionCache(): void { webSessionEpoch += 1; dropWebSessionCache(); }

/** GET /auth/session and nothing else. Only an explicit answer signs out: anything else (a deploy's 5xx, 429, no network, a body that is no answer) is `transient`. */
async function readWebSession(origin = apiOrigin()): Promise<WebSession> {
  if (!webCookieEligible(origin)) return NO_SESSION;
  let status = 0;
  let body: { authenticated?: unknown; user?: { id?: unknown; email?: unknown } | null } | null = null;
  try {
    const r = await fetch(`${origin}/auth/session`, { method: 'GET', headers: { Accept: 'application/json' }, credentials: 'include', redirect: 'manual', exactTimeout: WEB_TIMEOUT_MS } as RequestInit);
    status = r.status;
    if (status === 200) body = JSON.parse(await r.text());
  } catch { return TRANSIENT; }
  if (status === 401 || status === 403 || (status === 200 && body?.authenticated === false)) return NO_SESSION;
  const userId = body?.authenticated === true && typeof body.user?.id === 'string' ? body.user.id : '';
  if (userId === '') return TRANSIENT;
  return { authenticated: true, userId, email: typeof body?.user?.email === 'string' ? body.user.email : '' };
}

/** End the session an unwanted attempt set, if this browser holds one of its address. */
async function endUnwanted(w: Watch, wasOut: boolean): Promise<WebSession> {
  cleaningWatch = w;
  try {
    const s = await readWebSession();
    if (watch !== w) return s;                                   // a newer finish was sent meanwhile: its session is not ours
    if (!s.authenticated) {
      if (!('transient' in s)) {
        if (!wasOut && watch === w) watch = null;
        else if (wasOut && !w.out) return TRANSIENT;             // pre-reply NO_SESSION arrived after answered(): never return stale NO_SESSION
      }
      return s;
    }
    if (s.email.toLowerCase() !== w.email) return s;
    if (!(await logoutWebSession())) return TRANSIENT;           // still on record: the next cleanup mutation tries again
    if (watch === w) watch = null;
    if (discovered?.digest === WEB_SESSION) discovered = null;
    nextGeneration(); resetSession();                            // a reply asked under that session is dropped
    console.log('api: the session of a sign-in that was given up is ended');
    return NO_SESSION;
  } finally {
    if (cleaningWatch === w) cleaningWatch = null;
  }
}

async function runEndUnwanted(w: Watch): Promise<WebSession> {
  while (cleanFlight && cleanFlight.w === w) {
    if (!cleanFlight.wasOut || w.out) return cleanFlight.p;
    await cleanFlight.p;
    if (watch !== w) return readWebSession();
  }
  const wasOut = w.out;
  const p = endUnwanted(w, wasOut).finally(() => { if (cleanFlight?.p === p) cleanFlight = null; });
  cleanFlight = { w, wasOut, p };
  return p;
}

/** The session as the sign-in asks for it: its own wanted finish does not hide it. Always reads fresh and clears the short cache. */
export async function signInSessionRead(): Promise<WebSession> {
  invalidateWebSessionCache();
  const w = watched();
  return w && !w.wanted() ? runEndUnwanted(w) : readWebSession();
}

/** Dedicated mutation entry point to end a cancelled/superseded browser finish outside resource polling. */
export async function cleanUnwantedWebSignIn(): Promise<boolean> {
  invalidateWebSessionCache();
  const w = watched();
  if (w && !w.wanted()) await runEndUnwanted(w);
  invalidateWebSessionCache();
  return webSignInCleaning();
}

async function recordWebSession(s: WebSession, _origin: string, epoch: number, cacheEpoch: number): Promise<WebSession> {
  if (epoch !== webSessionEpoch) return s;
  if (!s.authenticated) {
    if (!('transient' in s) && cacheEpoch === webCacheEpoch && discovered?.digest === WEB_SESSION) discovered = null;
    return s;
  }
  const account = await webDigest(s.userId);
  if (epoch !== webSessionEpoch) return s;
  if (webAccount !== '' && webAccount !== account) { webChanges += 1; nextGeneration(); resetSession(); }
  webAccount = account;
  return s;
}

function cachedWebSession(origin: string): WebSession | null {
  if (!webSessionCache) return null;
  if (webSessionCache.origin !== origin) { invalidateWebSessionCache(); return null; }
  const age = webSessionNow() - webSessionCache.at;
  if (age < 0 || age >= WEB_SESSION_CACHE_MS) { webSessionCache = null; return null; }
  return webSessionCache.sess;
}

/** The session as the rest of the app reads it. Concurrent probes share one in-flight GET /auth/session, and a definitive answer (NO_SESSION or authenticated, never TRANSIENT) is reused for at most WEB_SESSION_CACHE_MS.
 * `fresh` bypasses and invalidates any older cache/flight while coalescing concurrent fresh callers (e.g. simultaneous 401 cookie rotations) into one GET /auth/session; `signInSessionRead` always asks fresh and clears it. Every credential/session boundary clears it.
 * While any finish watch is active (wanted or unwanted), return TRANSIENT and never call POST /auth/logout from a resource read that Exact may cancel on re-ask. */
export async function probeWebSession(fresh = false): Promise<WebSession> {
  const origin = apiOrigin();
  if (!webCookieEligible(origin)) return NO_SESSION;
  if (webSessionOrigin !== '' && webSessionOrigin !== origin) invalidateWebSessionCache();
  webSessionOrigin = origin;
  if (watched()) return TRANSIENT;
  if (fresh) {
    if (freshSessionFlight && freshSessionFlight.origin === origin) return freshSessionFlight.p;
    dropWebSessionCache();
  } else {
    const hit = cachedWebSession(origin);
    if (hit) return hit;
    if (sessionFlight && sessionFlight.origin === origin) return sessionFlight.p;
  }
  const epoch = webSessionEpoch;
  const cacheEpoch = webCacheEpoch;
  const run = (async (): Promise<WebSession> => {
    const s = await recordWebSession(await readWebSession(origin), origin, epoch, cacheEpoch);
    if (epoch === webSessionEpoch && cacheEpoch === webCacheEpoch) {
      if ('transient' in s) webSessionCache = null;
      else webSessionCache = { sess: s, at: webSessionNow(), origin };
    }
    return s;
  })();
  const flight = { origin, p: run };
  sessionFlight = flight;
  if (fresh) freshSessionFlight = flight;
  const clear = () => {
    if (sessionFlight === flight) sessionFlight = null;
    if (freshSessionFlight === flight) freshSessionFlight = null;
  };
  run.then(clear, clear);
  return run;
}

/** POST /auth/logout: the server ends this browser's session and clears the cookies. False when it did not answer that it did. */
export async function logoutWebSession(): Promise<boolean> {
  invalidateWebSessionCache();
  const origin = apiOrigin();
  if (!webCookieEligible(origin)) return false;
  try {
    const r = await fetch(`${origin}/auth/logout`, { method: 'POST', headers: { Accept: 'application/json' }, credentials: 'include', redirect: 'manual', exactTimeout: WEB_TIMEOUT_MS } as RequestInit);
    return r.ok;
  } catch { return false; }
  finally { invalidateWebSessionCache(); }
}

/** The key and the computer id in ONE native read: a sign-out or a new sign-in between two reads cannot pair an old key with a new computer.
 * `null` means the source answered and there is no key. A read that is refused (the source says `unreadable`, or throws: a store read outside an answer, a Keychain locked before the first unlock) THROWS a
 * SignedOutError of reason `locked` or `unknown`, never `none`: a failed read is not "signed out". Callers that must not act on an unknown catch it and do nothing. */
let lastFlags = '';
async function keptSession(): Promise<{ key: string; computerId: string } | null> {
  const source = credentials();
  if (!source || source.available === false) return null;
  type Kept = { found?: boolean; value?: unknown; computerId?: unknown; unreadable?: unknown; noStore?: unknown };
  let r = null as Kept | null;
  let refused = false, malformed = false, threw = false, thrownNoStore = false;
  try { r = (await source.later({ op: 'session' })) as Kept | null; } catch (e) { refused = true; threw = true; thrownNoStore = isNoStore(e); }
  if (!refused && r && typeof r === 'object' && r.unreadable === true) refused = true;
  if (!refused && (!r || typeof r !== 'object' || typeof r.found !== 'boolean' || (r.found === true && (typeof r.value !== 'string' || r.value === '')))) { refused = true; malformed = true; }      // malformed is unknown, not "no key": null means only found:false
  if (!refused && r && typeof r === 'object' && typeof r.found === 'boolean') nativeAnswered = true;
  const flags = `found=${String(refused ? undefined : r?.found)} key=${!refused && typeof r?.value === 'string' && r.value !== ''} computer=${!refused && typeof r?.computerId === 'string' && r.computerId !== ''} refused=${refused}`;   // flags only, never a value
  if (flags !== lastFlags) { lastFlags = flags; console.log(`api: session ${flags}`); }              // on change only: one line per request is volume
  if (refused) {
    // The reason comes from the failing read itself (one snapshot): no-store is `unknown` (and stops quietly), any other refusal the source reports is `locked`, a malformed answer is `unknown`.
    // Only a source that threw with nothing to say asks the key state.
    const noStore = thrownNoStore || (!threw && !malformed && r?.noStore === true);
    const reason: SignedOutReason = malformed || noStore ? 'unknown' : threw ? ((await noSessionReason()) === 'locked' ? 'locked' : 'unknown') : 'locked';
    throw new SignedOutError('the key could not be read', reason, noStore);
  }
  if (!r || r.found !== true) return null;
  return { key: r.value as string, computerId: typeof r.computerId === 'string' ? r.computerId : '' };
}


// ACCOUNT GENERATION (finding 5). Bumped by sign-out before the wipes. A reply that started under an older generation is dropped as signed out,
// so a request in flight at sign-out can never write the old account's data back into a store the wipe just emptied.
let generation = 0;
export const accountGeneration = (): number => generation;
export function nextGeneration(): number { invalidateWebSessionCache(); generation += 1; return generation; }

// A SIGN-OUT UNDER WAY (review 2026-11-19, mail seat 1, finding 2). `beginSignOut` runs BEFORE the native sign-out: the generation moves at once (a store write
// that began under the old one refuses itself, mail-store.ts), and sealing is off until a NEW session is established (a key whose digest is not the one that
// was signed out) or the sign-out is given up (`abortSignOut`). The native side also makes no mail key once the sign-in key is gone (MailSeal.swift).
let blockedDigest: string | null = null;      // null: not signing out. '' or a digest: a sign-out began; sealing waits for a session whose key is another one.
export const sealingBlocked = (): boolean => blockedDigest !== null;
/** Things that must stop the moment a sign-out BEGINS (the Texture editor kills its instance): run synchronously, first, by `beginSignOut`. */
const signOutHooks: (() => void)[] = [];
export function onSignOutBegin(fn: () => void): void { signOutHooks.push(fn); }
export async function beginSignOut(): Promise<void> {
  for (const f of signOutHooks) { try { f(); } catch { /* a hook must not stop a sign-out */ } }
  nextGeneration(); resetSession();
  blockedDigest = '';                                    // the block first, before the awaits below: while the key is being read a pulse must not see a sign-out that is not blocked
  let d = '';
  try { const s = await keptSession(); if (s) d = await digestOf(s.key); } catch { /* no key to name */ }
  blockedDigest = d;
}
/** `certain` false: native threw, so whether the key and its stores went is unknown: the radio is NOT handed the new generation (it keeps the old stamp and native refuses it) until the account is settled. */
export function abortSignOut(certain = true): void { blockedDigest = null; uncertainAbort = !certain; }
let uncertainAbort = false;
export const signOutUncertain = (): boolean => uncertainAbort;
/** A new session clears the block explicitly: called before sealing is judged, so the first sync of the next session is not answered idle. */
export async function refreshSealBlock(): Promise<void> {
  if (blockedDigest === null) return;
  try { const sess = await keptSession(); if (sess && (await digestOf(sess.key)) !== blockedDigest) blockedDigest = null; } catch { /* still signed out */ }
}

/** The ONE stable id of the signed-in account, or null when it is not known now: a digest of its computer id (the key's own computer, or the one already discovered for this key). NO fallback to a digest of the
 * key: a key is not an account (a rotated key keeps its computer), and a store that must tell accounts apart waits until this is known. Never asks the network. */
export async function accountId(): Promise<string | null> {
  try {
    const s = await keptSession();
    if (!s && !webCookieEligible(apiOrigin())) return null;
    const digest = s ? await digestOf(s.key) : WEB_SESSION;
    const id = s && s.computerId !== '' ? s.computerId : (discovered?.digest === digest ? discovered.id : '');
    return id === '' ? null : (await digestOf(`computer:${id}`)).slice(0, 24);
  } catch { return null; }
}

/** ONE rule for every moved store's file write (review 2026-11-19): `gen` is the account generation the SOURCE started under (`accountGeneration()` before its request). The write is
 * refused if a sign-out has moved the generation, and a file that lands after the generation moved is removed again. True when the file is there. */
export async function writeCurrent(gen: number, storage: Storage | undefined, path: string, bytes: Uint8Array): Promise<boolean> {
  if (!storage || gen !== generation) return false;
  try { await storage.fs.atomicWriteFile(path, bytes); } catch { return false; }
  if (gen !== generation) { try { await storage.fs.rm(path); } catch { /* the wipe will */ } return false; }
  return true;
}

/** An id as one path segment (Swift PathSegment.encode): everything but unreserved characters is escaped; "." and ".." too. */
export function segment(id: string): string {
  if (id === '.') return '%2E';
  if (id === '..') return '%2E%2E';
  return encodeURIComponent(id).replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase());
}

/** The URL of a signed-in route: the query is sorted by name and escaped as the Swift client did (`/ : @ ,` stay). */
export function authedURL(path: string, query: Query = {}): string {
  const origin = apiOrigin();
  const keys = Object.keys(query).sort();
  if (keys.length === 0) return origin + path;
  const enc = (s: string) => encodeURIComponent(s).replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase()).replace(/%2F/g, '/').replace(/%3A/g, ':').replace(/%40/g, '@').replace(/%2C/g, ',');
  return origin + path + '?' + keys.map((k) => `${enc(k)}=${enc(String(query[k]))}`).join('&');
}

/** A deadline for a signed-in call, not a rate limit: the Swift client had only a 60 s idle timeout, and a model turn may be slow. */
export const AUTHED_TIMEOUT_MS = 120000;
const STATUS_PATH = '/api/compute/status';

function plainPath(path: string): boolean {
  return path.startsWith('/') && !path.startsWith('//') && !/[\\\s#]/.test(path) && !path.split('?')[0].split('/').some((s) => s === '.' || s === '..') && !path.includes('?');
}

// The computer discovered for a key (memory only; today's sign-in keeps the id in the Keychain and that is read first). Only a SHA-256 of the
// key is kept, never the key (finding 6); the discovery in flight is keyed by that digest too, so another account's key never receives it.
let discovered: { digest: string; id: string } | null = null;
let discovering: { digest: string; p: Promise<string> } | null = null;
async function digestOf(key: string): Promise<string> {
  const d = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(key) as unknown as BufferSource));
  return Array.from(d, (x) => x.toString(16).padStart(2, '0')).join('');
}

function scrub(text: string, key: string): string { return key ? text.split(key).join('[key]') : text; }

/** `key` is the Bearer key, or '' for the browser's cookie session (a kept key is never empty). */
async function send(path: string, opts: Authed, accept: string, extra: Record<string, unknown> = {}): Promise<{ r: Response; key: string }> {
  if (!plainPath(path)) throw new Error('refused: a signed-in path is a plain absolute path on the server');
  const origin = apiOrigin();
  const sess = await keptSession();
  if (!sess && !webCookieEligible(origin)) throw new SignedOutError('not signed in', await noSessionReason());
  if (!sess) {
    const preEpoch = webSessionEpoch;
    const preCacheEpoch = webCacheEpoch;
    const preGen = generation;
    const s = await probeWebSession();
    if (generation !== preGen) throw new SignedOutError('signed out while the request was in flight');
    if (webSessionEpoch !== preEpoch) throw new SignedOutError('the session could not be checked', 'unknown');
    if (!s.authenticated) {
      if ('transient' in s || webCacheEpoch !== preCacheEpoch) throw new SignedOutError('the session could not be checked', 'unknown');
      webSessionRefused();                               // known signed out: refuse without firing /api/compute/status or the route (0 401s)
    }
  }
  const key = sess?.key ?? '';
  if (sess && blockedDigest !== null && (await digestOf(key)) !== blockedDigest) blockedDigest = null;      // another account signed in: a new session
  const headers: Record<string, string> = { ...(opts.headers ?? {}), Accept: accept };
  if (sess) headers.Authorization = `Bearer ${key}`;
  else { delete headers.Authorization; delete headers.authorization; }
  const method = opts.method ?? 'GET';
  let body: string | undefined;
  if (opts.body instanceof Uint8Array) {
    // Raw bytes go as they are (a file added to the listener's computer: PUT /api/files/{path}); the caller names the type.
    body = opts.body as unknown as string; headers['Content-Type'] = headers['content-type'] ?? headers['Content-Type'] ?? 'application/octet-stream'; delete headers['content-type'];
  } else if (opts.body !== undefined) { body = JSON.stringify(opts.body); headers['Content-Type'] = 'application/json'; }
  if (!path.startsWith('/auth/') && path !== STATUS_PATH) {
    try { headers['X-Choir-Computer'] = await computerId(key, sess?.computerId ?? ''); } catch (e) { console.log(`api: computer id failed: ${e instanceof Error ? e.name : 'error'}`); throw e; }
  }
  const reqGen = generation;
  const ask = async (): Promise<Response> => {
    const started = clock.ms > 0 ? clock.ms : 0;
    try {
      const r = await fetch(authedURL(path, opts.query), { method, headers, body, exactTimeout: opts.timeoutMs ?? AUTHED_TIMEOUT_MS, redirect: 'manual', ...(sess ? {} : { credentials: 'include' }), ...extra } as RequestInit);
      noteHttp(method, path, r.status, started, r.ok ? 'ok' : 'http_error', reqGen);
      return r;
    } catch (e) {
      const timed = timedOut(e);
      noteHttp(method, path, 0, started, timed ? 'timeout' : 'network', reqGen);
      throw new Error(scrub(`${timed ? 'timeout' : 'network'}: ${e instanceof Error ? e.message : 'request failed'}`, key));
    }
  };
  let r = await ask();
  if (!sess && r.status === 401 && (await youtubeCode(path, r.clone())) === '') {
    const renewEpoch = webSessionEpoch;
    const s = await probeWebSession(true);
    if (reqGen !== generation) throw new SignedOutError('signed out while the request was in flight');
    if (webSessionEpoch !== renewEpoch || (!s.authenticated && 'transient' in s)) throw new SignedOutError('the session could not be checked', 'unknown');
    if (s.authenticated) r = await ask();       // once: the cookies were rotated
  }
  return { r, key };
}

/** A 401 that carries a `youtube_*` code (revoked, expired, not connected) is the Google grant's answer on /api/platform/youtube/*, not a refusal of the Choir session. */
async function youtubeCode(path: string, r: Response): Promise<string> {
  if (!path.startsWith('/api/platform/youtube/')) return '';
  try { const o = JSON.parse(await r.text()); return o && typeof o.error === 'string' && /^youtube_[a-z_]{1,40}$/.test(o.error) ? o.error : ''; } catch { return ''; }
}

async function computerId(key: string, kept: string): Promise<string> {
  if (kept) return kept;
  const digest = key === '' ? WEB_SESSION : await digestOf(key);
  if (discovered && discovered.digest === digest) return discovered.id;
  if (discovering && discovering.digest !== digest) discovering = null;
  if (!discovering) {
    const gen = generation;
    let mine!: Promise<string>;
    mine = (async () => {
      try {
        const { r, key: used } = await send(STATUS_PATH, {}, 'application/json');
        if (used !== key) throw new SignedOutError();       // the account changed while this was asked
        await check(r, STATUS_PATH, key);
        const o = (await r.json()) as { computers?: { computer_id?: string; kind?: string; current?: boolean }[]; warnings?: string[] };
        const list = (o.computers ?? []).filter((c) => (c.kind ?? 'interactive') === 'interactive' && !!c.computer_id);
        const pick = list.find((c) => c.current === true) ?? list[0];
        if (!pick || !pick.computer_id) {
          const warn = (o.warnings ?? [])[0] ?? '';
          throw new Error('the account has no computer yet' + (warn ? ` (${warn.slice(0, 120)})` : '') + '; try again in a moment');
        }
        if (gen !== generation) throw new SignedOutError();
        discovered = { digest, id: pick.computer_id };
        return pick.computer_id;
      } finally { const cur = discovering as { p: Promise<string> } | null; if (cur && cur.p === mine) discovering = null; }
    })();
    discovering = { digest, p: mine };
  }
  return discovering.p;
}

/** The digest of the key the server last refused (a 401): the account state says "rejected" while that key is the stored one, and another key clears it. */
let rejected = '';
let rejectedSeq = 0;
/** A known signed-out cookie session refuses exactly as a refused 401 would (rejected digest set, SignedOutError `refused`), with no network round trip. */
function webSessionRefused(): never {
  if (rejected !== WEB_SESSION) { rejected = WEB_SESSION; rejectedSeq += 1; }
  throw new SignedOutError('not signed in', 'refused');
}
export const rejectedDigest = (): string => rejected;
/** Monotonic counter bumped whenever `rejected` transitions between empty and a refused key digest (used by account.contract to distinguish real 200 recovery from initial empty state). */
export const refusalSequence = (): number => rejectedSeq;
export const hasNativeHandle = (): boolean => !!reader && reader.available !== false;
/** Is there anywhere to read a key from (the secret store, or a bound reader)? Signing in needs only this. */
export const hasCredentialSource = (): boolean => { const c = credentials(); return !!c && c.available !== false; };
async function check(r: Response, path: string, key: string): Promise<void> {
  if (r.ok) { if (rejected !== '') { rejected = ''; rejectedSeq += 1; } return; }                                // the server took the key again: it is no longer refused
  // The Google grant's 401 never marks the key or the session refused.
  if (r.status === 401 && path.startsWith('/api/platform/youtube/')) {
    const code = await youtubeCode(path, r);
    if (code !== '') throw new HTTPError(401, `HTTP 401: ${code}`);
  }
  if (r.status === 401) {
    try { const d = key === '' ? WEB_SESSION : await digestOf(key); if (d !== rejected) { rejected = d; rejectedSeq += 1; } } catch { /* the digest is a convenience */ }
    throw new SignedOutError(key === '' ? 'not signed in' : 'the key was refused; sign in again', 'refused');
  }
  let msg = '';
  try { const o = JSON.parse(await r.text()); if (o && typeof o.error === 'string') msg = scrub(o.error, key).slice(0, 200); } catch { /* the server's string only; never the body */ }
  const retry = Number(r.headers.get('retry-after'));
  if (r.status >= 300 && r.status < 400) throw new HTTPError(r.status, 'redirect refused: the key goes only to the server it was made for');
  const reason = r.status === 403 ? `403: the key lacks the scope for ${path}` : r.status === 429 ? '429: rate limited' : `HTTP ${r.status}`;
  throw new HTTPError(r.status, scrub(reason + (msg ? `: ${msg}` : ''), key), r.status === 429 && Number.isFinite(retry) && r.headers.get('retry-after') ? retry : null);
}

/** A signed-in JSON request to the listener's own computer. Throws SignedOutError when there is no session. */
export async function authedJSON(path: string, opts: Authed = {}): Promise<Reply> {
  const gen = generation;
  const { r, key } = await send(path, opts, 'application/json');
  await check(r, path, key);
  const raw = await r.text();
  if (gen !== generation) throw new SignedOutError('signed out while the request was in flight');
  let body: unknown = null;
  if (raw !== '') { try { body = JSON.parse(raw); } catch { throw new Error(`${path} answered a body that is not JSON`); } }
  const date = r.headers.get('date');
  const parsed = date ? Date.parse(date) : NaN;
  const youtubeOwner = r.headers.get('X-Choir-YouTube-Owner');
  return { body, serverTime: Number.isFinite(parsed) ? parsed : null, raw, ...(youtubeOwner ? { youtubeOwner } : {}) };
}

/** The whole answer as text, whatever its type (the programme route's event stream, read when it has ended: Exact's `exactStream` is not shown to take a POST, docs/reference/exact/gaps.md 36). */
export async function authedText(path: string, opts: Authed = {}, accept = 'text/event-stream'): Promise<string> {
  const gen = generation;
  const { r, key } = await send(path, opts, accept);
  await check(r, path, key);
  const raw = await r.text();
  if (gen !== generation) throw new SignedOutError('signed out while the request was in flight');
  return raw;
}

/** The same, for bytes (a file, a PDF, audio). */
export async function authedBytes(path: string, opts: Authed = {}): Promise<{ bytes: Uint8Array; contentType: string }> {
  const gen = generation;
  const { r, key } = await send(path, opts, '*/*');
  await check(r, path, key);
  const bytes = new Uint8Array(await r.arrayBuffer());
  if (gen !== generation) throw new SignedOutError('signed out while the request was in flight');
  return { bytes, contentType: r.headers.get('content-type') ?? '' };
}

/** A signed-in GET whose body the HOST writes to an app file as it arrives (`exactBodyTo`, reference.md, fetch row): the bytes never enter JavaScript, so
 * a 300 MB recording costs neither the engine's 64 MiB heap nor the turn's 100 ms. The file appears whole or not at all (the host stages it beside the
 * target); a reply that is not 2xx writes nothing and is an error as in `authedBytes`. `dest` is under `app:/cache/`, plain. A sign-out in flight
 * removes the file and drops the reply; a host that wrote nothing (it read the body into memory) is an error and the file is removed. */
export async function authedToFile(path: string, dest: string, storage: Storage | undefined, opts: Authed = {}): Promise<{ bytes: number; contentType: string }> {
  if (!/^app:\/cache\/[^\s?#\\]+$/.test(dest) || dest.split('/').some((s) => s === '.' || s === '..')) throw new Error('refused: a download goes to a plain file under app:/cache/');
  const gen = generation;
  const drop = async () => { try { await storage?.fs.rm(dest); } catch { /* absent */ } };
  const { r, key } = await send(path, opts, '*/*', { exactBodyTo: dest });
  try { await check(r, path, key); } catch (e) { await drop(); throw e; }
  const wrote = (r as unknown as { exactBodyTo?: { bytes?: unknown } | null }).exactBodyTo;
  if (gen !== generation) { await drop(); throw new SignedOutError('signed out while the request was in flight'); }
  if (!wrote || typeof wrote.bytes !== 'number') { await drop(); throw new Error('the host did not write the file'); }
  return { bytes: wrote.bytes, contentType: r.headers.get('content-type') ?? '' };
}

export type KeyState = 'present' | 'absent' | 'unreadable';
/** The stored sign-in key as THREE answers (review 2026-11-19, auth round 2): `present` (with the SHA-256 of the key), `absent` (the Keychain answered item-not-found) or
 * `unreadable` (locked before the first unlock, any other status, no native module, a bridge error). Read only. `unreadable` is never "signed out".
 * On a same-origin web page with no kept key the same three answers come from the cookie session: authenticated, not, or could not be asked. */
export async function keyState(): Promise<{ state: KeyState; digest: string; error?: boolean; noStore?: boolean }> {
  const kept = await storedKeyState();
  if (kept.state === 'present') { invalidateWebSessionCache(); return kept; }   // a kept key (adoptKey) wins over any cookie answer
  if (!webCookieEligible(apiOrigin())) return kept;
  const source = credentials();
  if (kept.state === 'unreadable' && source && source.available !== false) return kept;
  const s = await probeWebSession();
  if (s.authenticated) return { state: 'present', digest: await webDigest(s.userId) };
  return 'transient' in s ? { state: 'unreadable', digest: '', error: true } : { state: 'absent', digest: '' };
}

async function storedKeyState(): Promise<{ state: KeyState; digest: string; error?: boolean; noStore?: boolean }> {
  const none = { state: 'unreadable' as KeyState, digest: '' };
  const source = credentials();
  if (!source || source.available === false) return none;
  try {
    const r = (await source.later({ op: 'keystate' })) as { state?: unknown; found?: unknown; noStore?: unknown } | null;
    if (r && typeof r.state === 'string') nativeAnswered = true;
    const st = r && (r.state === 'present' || r.state === 'absent' || r.state === 'unreadable') ? r.state : r && r.found === true ? 'present' : 'unreadable';
    if (st !== 'present') return { state: st, digest: '', ...(r?.noStore === true ? { noStore: true } : {}) };
    const sess = await keptSession();
    return sess ? { state: 'present', digest: await digestOf(sess.key) } : none;
  } catch (e) { return { ...none, error: true, ...((isSignedOut(e) && e.noStore) || isNoStore(e) ? { noStore: true } : {}) }; }
}

/** For tests: forget what was discovered. */
export function resetSession(): void { discovered = null; discovering = null; invalidateWebSessionCache(); }
/** For tests: the generation and the rest as a fresh process has them. */
export function resetSeam(): void { resetSession(); webSessionOrigin = ''; webSessionNow = () => Date.now(); bootSent = null; uncertainAbort = false; generation = 0; reader = undefined; readerUsable = false; secrets = undefined; blockedDigest = null; lastNative = ''; lastFlags = ''; nativeAnswered = false; rejected = ''; rejectedSeq = 0; webAccount = ''; webChanges = 0; watch = null; cleaningWatch = null; cleanFlight = null; }

/** The computer id today's sign-in kept in the Keychain, or null when there is none (the Account screen names it when the key answers none). REJECTS with a SignedOutError `unknown` when the read was refused or malformed: its one caller (settings.ts settingsAccount) catches that and shows no id. */
export async function keptComputerId(): Promise<string | null> { return keptItem('computer-id'); }
