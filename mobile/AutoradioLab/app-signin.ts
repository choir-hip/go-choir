// Sign-in and account creation with the platform's passkey screen, inside the app (owner, 2026-11-23: "native passkey account creation and sign in"; a new account first proves its email address with a mailed code, docs/problems/passkey-claims-an-unproved-address-2026-11-24.md).
// One attempt is one small state machine with one owner (this file). Every event names its attempt; an event of another attempt, or after an end, changes nothing; a new
// press while one is running makes the newest win; and a late answer of an old attempt never writes a key (a key it minted is revoked).
//
//   create:  POST /auth/register/mail {email, binding} -> (the person types the 8-digit code from the email) -> POST /auth/register/begin {email, attempt_id, code, binding}
//            -> the passkey screen (passkey-ceremony.ts) -> POST /auth/app/register/finish {app, credential} -> an account, its passkey and a key, made together
//   sign in: POST /auth/app/login/begin        -> the passkey screen, no email typed    -> POST /auth/app/login/finish    {app, credential} -> a key
//
// In a browser (`env.web`, web-signin.ts) the same machine runs over the web client's routes and ends in the server's HttpOnly cookies:
//   create:  /auth/register/mail -> /auth/register/begin -> the passkey screen -> POST /auth/register/finish  (the credential itself)
//   sign in: POST /auth/login/begin {email}              -> the passkey screen -> POST /auth/login/finish     (the credential itself)
// No key is asked for, answered, kept or logged there, and `keep` and `revoke` are never called. Success is only a following GET /auth/session that answers authenticated.
// A cookie cannot be taken back by ignoring an answer, so a finish is guarded (`webFinish`):
//  - it is sent only when the server has just said this browser is signed out, so there is no older session it could replace or end;
//  - from the send until it is confirmed it is on record (api.ts `openWebSignIn`, with the address), and an account read answers "not known";
//  - if its attempt is no longer wanted (cancelled, superseded), the session is ended through /auth/logout, by its own continuation or by the dedicated `signInClean` mutation (never from a resource
//    read that Exact can cancel on re-ask); only a session of that address, never after a newer finish was sent (the newer one takes the record over), within WATCH_SEND_MS (30 s) while out and
//    WATCH_CLEAN_MS (16 s) after `answered()`;
//  - a newer finish is not sent while an older one is out and its cookies have not been seen: the answers could arrive in either order.
//
// The key: the finish route answers a bearer key with the grant a device approval gives. It is kept as the Exact secrets `choir.key` and `choir.key-id` (grant `secret.keep`,
// the Keychain on Apple, AfterFirstUnlockThisDeviceOnly). It never leaves this file's data layer: not a log line, not an answer, not a contract resource. The answer of a press
// is `{phase, rev}` and the view is `{phase, pending, mode, message, rev}`; no word of either can hold a key. The native voice code reads the same Keychain items (they are
// the one place the key lives) and writes none of them at sign-in.
import passkeyApps from './passkey-apps.json';
import { CeremonyError, ceremonyMessage, createCeremony, getCeremony, postPublic, refusal, sendRegisterCode, type CeremonyEnv, type Proof, type Reply } from './passkey-ceremony.ts';
import { plainDate } from './account-delete.ts';

/** The server answers a passkey sign-in of an account whose deletion is pending with 403 `account_deletion_pending` and a one-use cancel token (internal/auth/deletion_handlers.go); no key is made. */
export const CANCEL_DELETION_PATH = '/auth/account/delete/cancel';
class DeletionPending extends Error { constructor(readonly token: string, readonly purgeOn: string) { super('account_deletion_pending'); } }
/** The browser's sign-in could not be checked or finished; `unsent` marks refusals before any finish request left the browser (so a deletion-cancel token is kept). */
class WebRefused extends Error { constructor(message: string, readonly unsent = false) { super(message); } }
class DeletionPurging extends Error { constructor() { super('account_deletion_purging'); } }
let offer: { token: string; purgeOn: string; email: string } | null = null;

export type Mode = 'create' | 'signin' | 'reviewer';
type CeremonyMode = Exclude<Mode, 'reviewer'>;
/** `code`: the mail was sent and the screen waits for the code the person types (a resting phase, not an end). */
export type Phase = 'idle' | 'working' | 'code' | 'done' | 'failed' | 'cancelled';
export type Attempt = { id: string; mode: Mode; phase: Phase; message: string };
export type Event = { t: 'code'; id: string } | { t: 'done'; id: string } | { t: 'failed'; id: string; message: string } | { t: 'cancel'; id: string };

/** The names the app's key is kept under (grants `secret.keep <name>` in app.ts). The computer id is not a secret, kept beside the key so the voice code and shared code read one place. */
export const KEY_NAME = 'choir.key';
export const KEY_ID_NAME = 'choir.key-id';
export const COMPUTER_ID_NAME = 'choir.computer-id';

/** The apps that can make passkeys for choir.news: the ones the server accepts and its association files name (passkey-apps.json; internal/appids must equal it, tested in Go). The first lab app, `news.choir.autoradio.lab`, is signed by a
 * free developer team, which cannot carry Associated Domains, so no passkey can be made in it. Android trusts the Play release package (`news.choir.autoradio`) and the A0 lab-one package (`news.choir.autoradio.lab.one`). */
export const PASSKEY_APP_IDS: string[] = (passkeyApps.apps as { bundle: string }[]).map((a) => a.bundle);
export const ANDROID_PASSKEY_APP_IDS: string[] = passkeyApps.android as string[];
/** '' when this app on this host can sign in with a passkey; 'app' for an unlisted Apple build; 'android' for an unlisted Android package. `platform` is `exactPage().platform`; the web build and an
 * undecided host are not gated here. This is an identity refusal, not a feature switch. */
export function passkeySupport(appId: string, platform: string): '' | 'app' | 'android' {
  if (platform === 'android') return ANDROID_PASSKEY_APP_IDS.includes(appId) ? '' : 'android';
  if ((platform === 'ios' || platform === 'macos') && !PASSKEY_APP_IDS.includes(appId)) return 'app';
  return '';
}

/** Write the key and its id to the secret store; a refusal leaves neither. Forgetting the old computer id is bookkeeping outside that scope: a store that throws on an absent item must not undo the key. */
export function keepKey(store: { set(n: string, v: string): void; forget(n: string): void }, key: string, keyId: string): void {
  try { store.set(KEY_NAME, key); store.set(KEY_ID_NAME, keyId); }
  catch (e) { for (const n of [KEY_NAME, KEY_ID_NAME]) { try { store.forget(n); } catch { /* absent */ } } throw e; }
  try { store.forget(COMPUTER_ID_NAME); } catch { /* absent: nothing to forget */ }
}

export const isTerminal = (p: Phase): boolean => p === 'done' || p === 'failed' || p === 'cancelled';
export const begin = (id: string, mode: Mode): Attempt => ({ id, mode, phase: 'working', message: '' });

/** The whole table. Pure. */
export function step(a: Attempt, e: Event): Attempt {
  if (e.id !== a.id || a.phase !== 'working') return a;
  switch (e.t) {
    case 'code': return { ...a, phase: 'code' };
    case 'done': return { ...a, phase: 'done' };
    case 'failed': return { ...a, phase: 'failed', message: e.message };
    case 'cancel': return { ...a, phase: 'cancelled' };
  }
}

export type View = { phase: Phase; pending: boolean; mode: string; message: string; /** Cancel deletion is on offer (the account was found pending). Never the token. */ offer: boolean; rev: number };
export function view(a: Attempt | null, rev = 0): View {
  if (!a) return { phase: 'idle', pending: false, mode: '', message: '', offer: false, rev };
  return { phase: a.phase, pending: a.phase === 'working', mode: a.mode, message: a.phase === 'failed' ? a.message : '', offer: offer !== null && a.phase !== 'working', rev };
}

/** What the browser's sign-in needs (web-signin.ts). */
export type WebSession = { authenticated: true; userId: string; email: string } | { authenticated: false; reason: 'none' } | { authenticated: false; transient: true };
export type WebSignIn = {
  /** This page's origin is the API's: the one place the server's cookies are sent. */
  eligible: boolean;
  /** The browser's apiOrigin(), used only when eligible is true so native ceremony.origin stays pinned to ORIGIN. */
  origin?: string;
  /** The browser's session now. A session an unwanted earlier attempt set is ended first. */
  session(): Promise<WebSession>;
  /** A finish of `email` is about to be sent; `wanted` says whether its attempt still is. `answered`: its reply arrived. `close`: nothing is left to watch. */
  sending(email: string, wanted: () => boolean): { answered(): void; close(): void };
  /** An older finish is out and its cookies have not been seen. */
  outstanding(): boolean;
  /** A confirmed sign-in: a stale kept key is forgotten and the account is reconciled again. */
  adopt(): void;
};
const NOT_HERE = 'Signing in is not available on this page.';
const SIGNED_IN_ALREADY = 'This browser is already signed in to Choir. Sign out first to create another account.';

export type SignInEnv = {
  ceremony: CeremonyEnv;
  /** The app's id: one of the server's fixed list (internal/appids), never typed by anyone. */
  appId: string;
  /** Write the key and its id to the secret store; throws when the store refuses. Called only for the live attempt, with no await before it. */
  keep(key: string, keyId: string): void;
  /** Revoke a key this attempt minted but may not keep (best effort; the key is unusable by anyone without the text this call is handed). */
  revoke(key: string, keyId: string): Promise<void>;
  newId(): string;
  log(line: string): void;
  /** Present in a browser, absent on a phone. */
  web?: WebSignIn;
  /** Told the view after every accepted change; the screen reads `signInView`. */
  publish?(view: View): void;
};

/** The code asked for an address, and the secret this client made when asking: memory only, gone with the process. */
let pendingProof: { email: string; proof: Proof; } | null = null;
let cur: Attempt | null = null;
let rev = 0;
export const resetAttempt = (): void => { cur = null; rev = 0; pendingProof = null; offer = null; };
export const signInView = (): View => view(cur, rev);
const left = (id: string): { phase: Phase; rev: number } => ({ phase: cur && cur.id === id ? cur.phase : 'cancelled', rev });
const live = (id: string): boolean => cur !== null && cur.id === id && cur.phase === 'working';

function adopt(env: SignInEnv, next: Attempt): void {
  const was = cur?.phase;
  cur = next;
  rev += 1;
  if (next.phase !== was) env.log(`signin: attempt ${next.id.slice(0, 6)} ${next.mode} ${next.phase}`);
  env.publish?.(view(cur, rev));
}
function dispatch(env: SignInEnv, e: Event): void {
  if (!cur) return;
  const next = step(cur, e);
  if (next !== cur) adopt(env, next);
}

type Minted = { key: string; keyId: string };
const str = (o: unknown, k: string): string => (o && typeof o === 'object' && typeof (o as Record<string, unknown>)[k] === 'string' ? ((o as Record<string, unknown>)[k] as string) : '');

async function finish(env: SignInEnv, mode: CeremonyMode, credential: unknown): Promise<Minted> {
  const path = mode === 'create' ? '/auth/app/register/finish' : '/auth/app/login/finish';
  const r = await postPublic(env.ceremony, path, { app: env.appId, credential });
  if (r.status === 403 && str(r.body, 'error') === 'account_deletion_pending' && str(r.body, 'cancel_token') !== '') {
    throw new DeletionPending(str(r.body, 'cancel_token'), plainDate(str(r.body, 'purge_after')));
  }
  // The 72 hours are over and the removal has begun: no key, no cancel, and the words say so.
  if (r.status === 403 && str(r.body, 'error') === 'account_deletion_purging') throw new DeletionPurging();
  if (r.status !== 200) throw refusal(r);
  const key = str(r.body, 'api_key'), keyId = str(r.body, 'key_id');
  if (!key.startsWith('choir_sk_') || keyId === '') throw new CeremonyError('failed', 'the server sent no key');
  return { key, keyId };
}

const sameRefusals = (r: Reply): void => {
  if (r.status === 403 && str(r.body, 'error') === 'account_deletion_pending' && str(r.body, 'cancel_token') !== '') {
    throw new DeletionPending(str(r.body, 'cancel_token'), plainDate(str(r.body, 'purge_after')));
  }
  if (r.status === 403 && str(r.body, 'error') === 'account_deletion_purging') throw new DeletionPurging();
};

const UNCHECKED = 'Could not check your sign-in just now. Try again in a moment.';
const UNCONFIRMED = 'The sign-in could not be confirmed. Reload the page to see whether you are signed in.';

/** Send the request that sets the session cookies, and end at a confirmed session (the head of this file). `done`: signed in; `gone`: this attempt is no longer wanted and nothing of it is left
 * signed in; otherwise the server's refusal, which set no cookie. `{ already }`: the browser was already signed in as that email before anything was sent. */
async function webFinish(env: SignInEnv, web: WebSignIn, id: string, email: string, send: () => Promise<Reply>): Promise<'done' | { already: string } | 'gone' | { refused: Reply }> {
  const before = await web.session();                              // also ends what an unwanted earlier attempt set
  if (!live(id)) return 'gone';
  if (before.authenticated) return { already: before.email };
  if ('transient' in before) throw new WebRefused(UNCHECKED, true);
  if (web.outstanding()) throw new WebRefused('Choir is still finishing your last try. Try again in a moment.', true);
  const watch = web.sending(email, () => live(id));
  let reply: Reply | null = null, failure: unknown = null;
  try { reply = await send(); } catch (e) { failure = e; } finally { watch.answered(); }
  if (reply && reply.status !== 200) { watch.close(); return live(id) ? { refused: reply } : 'gone'; }
  if (!live(id)) {
    const late = await web.session();
    if (!late.authenticated && !('transient' in late)) watch.close();
    return 'gone';
  }
  let now = await web.session();
  if (!now.authenticated && 'transient' in now) now = await web.session();
  if (!live(id)) {
    const late = await web.session();
    if (!late.authenticated && !('transient' in late)) watch.close();
    return 'gone';
  }
  watch.close();                                                    // wanted: whatever is set is the person's, and the account card shows it
  if (now.authenticated) return 'done';
  if (failure) throw failure;
  throw new WebRefused(UNCONFIRMED);
}

/** End an attempt on webFinish's answer. */
function webEnd(env: SignInEnv, web: WebSignIn, id: string, mode: CeremonyMode, email: string, out: 'done' | { already: string }): void {
  if (typeof out === 'object') {
    if (mode === 'create') throw new WebRefused(SIGNED_IN_ALREADY, true);
    if (out.already.toLowerCase() !== email.trim().toLowerCase()) {
      throw new WebRefused('This browser is already signed in to another account. Sign out first to switch accounts.', true);
    }
  }
  web.adopt();
  dispatch(env, { t: 'done', id });
}

/** Start an attempt and run it to its end. A running attempt is superseded (the newest wins; its late answer is ignored, and a key it mints is revoked, never kept). Returns the phase it ended in. */
export async function signInRun(env: SignInEnv, mode: CeremonyMode, email = '', code = ''): Promise<{ phase: Phase; rev: number }> {
  if (cur && cur.phase === 'working') dispatch(env, { t: 'cancel', id: cur.id });
  const id = env.newId();
  offer = null;
  adopt(env, begin(id, mode));
  let minted: Minted | null = null;
  const web = env.web;
  const ceremony: CeremonyEnv = web ? { ...env.ceremony, origin: web.origin ?? env.ceremony.origin, cookies: true } : env.ceremony;
  try {
    if (web && !web.eligible) throw new WebRefused(NOT_HERE, true);                              // never the phone's path in a browser
    if (web && mode === 'signin' && email.trim() === '') throw new WebRefused('Enter your email address, then sign in.');
    if (mode === 'create' && email.trim() === '') throw new CeremonyError('email');
    let credential: unknown;
    if (mode === 'create') {
      const address = email.trim();
      const held = pendingProof && pendingProof.email === address ? pendingProof : null;
      if (!held || code.trim() === '') {
        // No code asked for this address yet, or none typed: mail one, and wait for it. No account is made, and nothing is stored on the server for the address.
        const binding = env.newId();
        const attemptId = await sendRegisterCode(ceremony, address, binding);
        pendingProof = { email: address, proof: { attemptId, code: '', binding } };
        if (!live(id)) return left(id);
        dispatch(env, { t: 'code', id });
        return left(id);
      }
      // The code is spent by this call whether or not the passkey screen then finishes: a second try asks for a new one.
      const proof: Proof = { ...held.proof, code: code.trim() };
      pendingProof = null;
      credential = await createCeremony(ceremony, address, proof);
    } else {
      credential = web ? await getCeremony(ceremony, '/auth/login/begin', { email: email.trim() }) : await getCeremony(ceremony);
    }
    if (!live(id)) return left(id);                          // replaced or cancelled while the passkey screen was up: nothing is sent
    if (web) {
      const path = mode === 'create' ? '/auth/register/finish' : '/auth/login/finish';
      const out = await webFinish(env, web, id, email.trim(), () => postPublic(ceremony, path, credential));
      if (out === 'gone') return left(id);
      if (typeof out === 'object' && 'refused' in out) { sameRefusals(out.refused); throw refusal(out.refused); }
      webEnd(env, web, id, mode, email, out);
      return left(id);
    }
    minted = await finish(env, mode, credential);
    if (!live(id)) { await env.revoke(minted.key, minted.keyId).catch(() => undefined); return left(id); }     // a late answer of an old attempt: never written, revoked
    env.keep(minted.key, minted.keyId);                       // no await between the check above and this write
    minted = null;
    dispatch(env, { t: 'done', id });
  } catch (e) {
    if (minted) await env.revoke(minted.key, minted.keyId).catch(() => undefined);       // minted and not kept (the store refused): revoked
    let message = e instanceof WebRefused ? e.message : ceremonyMessage(e, mode, !!web);
    if (e instanceof DeletionPurging) message = 'This account is being removed now. The removal has begun and cannot be cancelled.';
    if (e instanceof DeletionPending) {
      if (live(id)) offer = { token: e.token, purgeOn: e.purgeOn, email: email.trim() };
      message = `This account is scheduled for deletion${e.purgeOn ? `; the removal begins after ${e.purgeOn}` : ''}. It has not begun. Cancel the deletion to keep it.`;
    }
    env.log(`signin: attempt ${id.slice(0, 6)} ${mode} ended: ${e instanceof DeletionPending ? 'deletion-pending' : e instanceof DeletionPurging ? 'deletion-purging' : e instanceof CeremonyError ? e.kind : 'error'}`);
    dispatch(env, { t: 'failed', id, message });
  }
  return left(id);
}

/** "Cancel deletion", pressed on the offer a sign-in of a pending account left. The token is one-use and goes once; the answer is the app's key, kept like a sign-in's. */
export async function signInCancelDeletion(env: SignInEnv): Promise<{ phase: Phase; rev: number }> {
  if (!offer || (cur && cur.phase === 'working')) return { phase: cur ? cur.phase : 'idle', rev };
  const { token, purgeOn, email } = offer;
  offer = null;                                                     // spent on this press, whatever the answer
  const id = env.newId();
  adopt(env, begin(id, 'signin'));
  let minted: Minted | null = null;
  const web = env.web;
  try {
    let r: Reply;
    if (web) {
      // With no `app` the cancel route issues the web session (internal/auth/deletion_handlers.go), so it is a finish like the others.
      if (!web.eligible) throw new WebRefused(NOT_HERE, true);
      const out = await webFinish(env, web, id, email, () => postPublic({ ...env.ceremony, origin: web.origin ?? env.ceremony.origin, cookies: true }, CANCEL_DELETION_PATH, { cancel_token: token }));
      if (out === 'gone') return left(id);
      if (typeof out === 'object' && 'already' in out) throw new WebRefused('This browser is already signed in. Sign out first to cancel the deletion.', true);
      if (out === 'done') { webEnd(env, web, id, 'signin', email, out); return left(id); }
      r = out.refused;
    } else r = await postPublic(env.ceremony, CANCEL_DELETION_PATH, { cancel_token: token, app: env.appId });
    if (r.status === 409) throw new CeremonyError('failed', 'begun');
    if (r.status === 503 || r.status === 0) { offer = { token, purgeOn, email }; throw refusal(r); }       // nothing happened server-side: the offer stays
    if (r.status !== 200) throw new CeremonyError('failed', 'expired');
    const key = str(r.body, 'api_key'), keyId = str(r.body, 'key_id');
    if (!key.startsWith('choir_sk_') || keyId === '') throw new CeremonyError('failed', 'the server sent no key');
    minted = { key, keyId };
    if (!live(id)) { await env.revoke(key, keyId).catch(() => undefined); return left(id); }
    env.keep(key, keyId);
    minted = null;
    dispatch(env, { t: 'done', id });
  } catch (e) {
    if (minted) await env.revoke(minted.key, minted.keyId).catch(() => undefined);
    if (((e instanceof CeremonyError && e.kind === 'offline') || (e instanceof WebRefused && e.unsent)) && !offer) offer = { token, purgeOn, email };   // no answer came, or nothing was sent: the token may be unspent
    const why = e instanceof CeremonyError ? e.message : '';
    const message = why === 'begun' ? 'The removal has begun and cannot be undone.'
      : why === 'expired' ? 'The offer to cancel ran out. Please sign in again.'
      : e instanceof WebRefused ? e.message
      : ceremonyMessage(e, 'signin', !!web);
    env.log(`signin: cancel deletion ended: ${why === 'begun' ? 'begun' : why === 'expired' ? 'expired' : e instanceof CeremonyError ? e.kind : 'error'}`);
    dispatch(env, { t: 'failed', id, message });
  }
  return left(id);
}

/** The screen's Cancel: the machine moves first, so any later answer is ignored (and a key that answer minted is revoked). */
export function signInCancel(env: SignInEnv): { phase: Phase; rev: number } {
  if (cur && cur.phase === 'working') dispatch(env, { t: 'cancel', id: cur.id });
  return { phase: cur ? cur.phase : 'idle', rev };
}

export const REVIEWER_PATH = '/auth/app/demo/login';
const REVIEWER_WORDS: Record<number, string> = {
  401: 'That name or secret is not right.',
  404: 'Signing in with a name is not available.',
  429: 'Too many tries. Try again in a few minutes.',
  503: 'Choir is busy. Try again in a moment.',
};

/** The reviewer sign-in (docs/ship/demo-account.md): a user name and a password, for Apple's reviewers, who cannot hold a passkey for this site. The same attempt machine and the same `keep` as the
 * passkey flow; the server answers a key for one account with a narrow grant. Nothing here logs the user name or the password, and neither is kept: they live in this call's arguments only. */
export async function reviewerRun(env: SignInEnv, username: string, password: string): Promise<{ phase: Phase; rev: number }> {
  if (cur && cur.phase === 'working') dispatch(env, { t: 'cancel', id: cur.id });
  offer = null;
  const id = env.newId();
  adopt(env, begin(id, 'reviewer'));
  let minted: Minted | null = null;
  try {
    // The route answers a bearer key, which a browser must never hold.
    if (env.web) { dispatch(env, { t: 'failed', id, message: NOT_HERE }); return left(id); }
    if (username.trim() === '' || password === '') { dispatch(env, { t: 'failed', id, message: REVIEWER_WORDS[401] }); return left(id); }
    const r = await postPublic(env.ceremony, REVIEWER_PATH, { app: env.appId, username: username.trim(), password });
    if (r.status !== 200) { dispatch(env, { t: 'failed', id, message: REVIEWER_WORDS[r.status] ?? 'Something went wrong. Try again.' }); return left(id); }
    const key = str(r.body, 'api_key'), keyId = str(r.body, 'key_id');
    if (!key.startsWith('choir_sk_') || keyId === '') throw new CeremonyError('failed', 'the server sent no key');
    minted = { key, keyId };
    if (!live(id)) { await env.revoke(key, keyId).catch(() => undefined); return left(id); }
    env.keep(key, keyId);                                     // no await between the check above and this write
    minted = null;
    dispatch(env, { t: 'done', id });
  } catch (e) {
    if (minted) await env.revoke(minted.key, minted.keyId).catch(() => undefined);
    env.log(`signin: attempt ${id.slice(0, 6)} reviewer ended: ${e instanceof CeremonyError ? e.kind : 'error'}`);
    dispatch(env, { t: 'failed', id, message: e instanceof CeremonyError && e.kind === 'offline' ? ceremonyMessage(e, 'signin') : 'Something went wrong. Try again.' });
  }
  return left(id);
}

/** Opening the screen again after an end starts clean: an old "failed" or "done" is not shown to the next person. */
export function signInReset(env: SignInEnv): { phase: Phase; rev: number } {
  if (cur && cur.phase === 'working') return { phase: cur.phase, rev };
  if (cur) { cur = null; offer = null; rev += 1; env.publish?.(view(null, rev)); }
  return { phase: 'idle', rev };
}
