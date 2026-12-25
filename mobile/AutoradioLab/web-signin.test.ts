// Passkey sign-in, account creation and sign-out in the browser (Exact Web): the server's web routes, the HttpOnly cookies, never a bearer key.
// The real app-signin.ts, api.ts and account-state.ts run against a stand-in server with a cookie jar. Failure list, written before the code:
//  W1  a bearer key is asked for, answered, stored or logged on the web (an /auth/app/ route, `app` in a body, a store write, `choir_sk_` in a log or view);
//  W2  a cookie request without `credentials: 'include'`, or a finish body that is not the credential itself (`{app, credential}`);
//  W3  success said before GET /auth/session answered authenticated (a 200 finish with no session, a probe that could not be asked);
//  W4  a cookie set for a cancelled attempt stays (the finish answered after Cancel), so the person is signed in unseen;
//  W5  two attempts: a superseded finish ends the newer attempt's session, or is left signed in; a newer finish sent while an older one is out;
//  W6  an older, still-valid session is replaced or ended: a finish is sent when the browser is already signed in, or could not be asked;
//  W7  no answer from finish: said failed although the cookies arrived, or said done although they did not;
//  W8  the answer of a superseded attempt was let go (Exact refuses its later steps): nobody ends its session;
//  W9  a page on another origin (preview, localhost) or a phone takes the web path, or a browser page takes the phone's key path;
//  W10 server refusals are worded as the phone's or wrongly: waitlist, unproved address, rate limit, unknown address, deletion pending, purging;
//  W11 the deletion cancel sends `app`, asks for a key, or says done with no session;
//  W12 another account: the store keeps the last account's data, or the launch is not reconciled again after sign-in; a stale kept key outlives it;
//  W13 the reviewer (name and secret) sign-in is sent from a browser;
//  W14 the account card offers no sign-in when signed out in a browser, or offers one on another origin; a phone's words ("this phone") in a browser.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { resetAttempt, signInCancel, signInCancelDeletion, signInRun, signInView, reviewerRun, type SignInEnv } from './app-signin.ts';
import { authedJSON, bindNative, bindStore, cleanUnwantedWebSignIn, keyState, probeWebSession, resetSeam, webSignInCleaning, webSignInOutstanding, ORIGIN } from './api.ts';
import { webSignInEnv } from './web-signin.ts';
import { accountState } from './account-state.ts';
import { accountSettled, resetSettled, settleAccount, STAMP_FILE } from './account.ts';
import { VOICE_CHOICE_FILE } from './voice-choice.ts';

type Init = { method?: string; body?: string; credentials?: string; redirect?: string };
type Call = { path: string; init: Init; body: any };
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });
const deferred = <T>() => { let resolve!: (v: T) => void, reject!: (e: unknown) => void; const promise = new Promise<T>((a, b) => { resolve = a; reject = b; }); return { promise, resolve, reject }; };

/** The browser's cookie jar and the server behind it: finish and cancel set the cookie, /auth/session reads it, /auth/logout ends it. */
let jar: { id: string; email: string } | null = null;
let calls: Call[] = [];
let logouts = 0;
let sessionDown = false;
/** A finish route's answer; 'set' sets the cookie for the account as the server would. */
let finish: (c: Call) => Promise<Response> | Response;
let beginAnswer: (c: Call) => Response;
const set = (id: string, email: string) => { jar = { id, email }; return json(200, { ok: true, user: { id, email } }); };
const paths = () => calls.map((c) => c.path);
const sent = (p: string) => calls.filter((c) => c.path === p);

const serve = async (url: string, init: Init = {}): Promise<Response> => {
  const c = { path: String(url).replace(ORIGIN, ''), init, body: init.body ? JSON.parse(init.body) : undefined };
  calls.push(c);
  if (c.path === '/auth/session') { if (sessionDown) return json(503, {}); return json(200, jar ? { authenticated: true, user: jar } : { authenticated: false }); }
  if (c.path === '/auth/logout') { logouts++; jar = null; return json(200, { authenticated: false }); }
  if (c.path === '/auth/register/mail') return json(200, { attempt_id: 'att-1' });
  if (c.path === '/auth/register/begin' || c.path === '/auth/login/begin') return beginAnswer(c);
  if (c.path === '/auth/register/finish' || c.path === '/auth/login/finish' || c.path === '/auth/account/delete/cancel') return finish(c);
  if (c.path === '/api/compute/status') return json(200, { computers: [{ computer_id: 'c-web', current: true }] });
  return json(200, { ok: true });
};

const kept = new Map<string, string>();
const store = { get: (n: string) => kept.get(n) ?? null, set: (n: string, v: string) => void kept.set(n, v), forget: (n: string) => void kept.delete(n) };
let logs: string[] = [];
let keeps = 0, revokes = 0, passkeyOpens = 0, n = 0;
let get: () => Promise<unknown>;

const env = (): SignInEnv => ({
  ceremony: { origin: ORIGIN, fetch: serve as never, passkeys: { create: async () => { passkeyOpens++; return { id: 'made', response: {} }; }, get: () => { passkeyOpens++; return get(); } } },
  appId: 'news.choir.autoradio',
  keep: () => { keeps++; },
  revoke: async () => { revokes++; },
  newId: () => `attempt-${++n}`,
  log: (l) => logs.push(l),
  web: webSignInEnv(),
});

const page = (href: string | undefined) => {
  if (href === undefined) delete (globalThis as { choirWeb?: unknown }).choirWeb;
  else (globalThis as { choirWeb?: unknown }).choirWeb = { href: () => href };
};
const realFetch = globalThis.fetch, realLog = console.log;

beforeEach(() => {
  resetSeam(); resetAttempt(); resetSettled(); kept.clear(); jar = null; calls = []; logs = []; logouts = 0; sessionDown = false; keeps = 0; revokes = 0; passkeyOpens = 0;
  page('https://choir.news/exact/');
  bindStore(store);
  beginAnswer = () => json(200, { publicKey: { challenge: 'c' } });
  finish = () => set('user-a', 'a@b.example');
  get = async () => ({ id: 'got', response: {} });
  console.log = (...a: unknown[]) => { logs.push(a.join(' ')); };
  globalThis.fetch = serve as never;
});
afterEach(() => { page(undefined); globalThis.fetch = realFetch; console.log = realLog; resetSeam(); resetAttempt(); resetSettled(); });

const CODE = '12345678';
const create = async (email = 'a@b.example') => { await signInRun(env(), 'create', email); return signInRun(env(), 'create', email, CODE); };
const login = (email = 'a@b.example') => signInRun(env(), 'signin', email);
const noKey = () => {
  expect(keeps).toBe(0); expect(kept.size).toBe(0); expect(revokes).toBe(0);
  expect(paths().filter((p) => p.startsWith('/auth/app/') || p.startsWith('/auth/api-keys'))).toEqual([]);
  expect(logs.join('\n') + JSON.stringify(signInView())).not.toContain('choir_sk_');
};
const tick = () => new Promise((r) => setTimeout(r, 0));

describe('the web routes', () => {
  test('W1 W2 sign in: begin with the address, the credential itself to finish, cookies on every call, success from the session', async () => {
    expect((await login(' a@b.example ')).phase).toBe('done');
    expect(sent('/auth/login/begin')[0].body).toEqual({ email: 'a@b.example' });
    expect(sent('/auth/login/finish')[0].body).toEqual({ id: 'got', response: {} });
    for (const c of calls) { expect(c.init.credentials).toBe('include'); expect(c.init.redirect).toBe('manual'); }
    expect(paths().indexOf('/auth/session', paths().indexOf('/auth/login/finish'))).toBeGreaterThan(0);
    expect(jar?.id).toBe('user-a');
    expect(logouts).toBe(0);
    noKey();
  });
  test('W1 W2 create account: mail, begin, finish with the credential itself', async () => {
    expect((await create()).phase).toBe('done');
    expect(paths().filter((p) => p !== '/auth/session')).toEqual(['/auth/register/mail', '/auth/register/begin', '/auth/register/finish']);
    expect(sent('/auth/register/finish')[0].body).toEqual({ id: 'made', response: {} });
    noKey();
  });
  test('W2 an empty address sends nothing and opens no screen', async () => {
    expect((await signInRun(env(), 'signin', '  ')).phase).toBe('failed');
    expect(calls).toEqual([]); expect(passkeyOpens).toBe(0);
    expect(signInView().message).toContain('email address');
  });
  test('W3 a 200 finish with no session is not success', async () => {
    finish = () => json(200, { ok: true, user: { id: 'user-a' } });
    expect((await login()).phase).toBe('failed');
  });
  test('W3 a session that cannot be asked after finish is not success, and the session is left for the account card to show', async () => {
    finish = (c) => { const r = set('user-a', 'a@b.example'); sessionDown = true; return r; };
    expect((await login()).phase).toBe('failed');
    expect(signInView().message).toContain('Reload');
    sessionDown = false;
    expect((await probeWebSession()).authenticated).toBe(true);
    expect(logouts).toBe(0);
  });
});

describe('cancel and two attempts', () => {
  test('W4 cancel while finish is out: the session it sets is ended', async () => {
    const answer = deferred<void>();
    finish = async () => { await answer.promise; return set('user-a', 'a@b.example'); };
    const run = login();
    while (!sent('/auth/login/finish').length) await tick();
    signInCancel(env());
    answer.resolve();
    expect((await run).phase).toBe('cancelled');
    expect(jar).toBeNull(); expect(logouts).toBe(1);
    noKey();
  });
  test('W4 an account read while finish is out answers unknown, never signed in', async () => {
    const answer = deferred<void>();
    finish = async () => { const r = set('user-a', 'a@b.example'); await answer.promise; return r; };
    const run = login();
    while (!sent('/auth/login/finish').length) await tick();
    expect((await accountState('', '', 'none', 'web')).state).toBe('unknown');
    answer.resolve();
    expect((await run).phase).toBe('done');
    expect((await accountState('', '', 'none', 'web')).state).toBe('signedIn');
    expect(logouts).toBe(0);
  });
  test('W4 cancel before the passkey screen answers: no finish is sent', async () => {
    const pk = deferred<unknown>();
    get = () => pk.promise;
    const run = login();
    while (!passkeyOpens) await tick();
    signInCancel(env());
    pk.resolve({ id: 'late' });
    expect((await run).phase).toBe('cancelled');
    expect(sent('/auth/login/finish')).toEqual([]);
  });
  test('W5 a newer press while the first finish is out sends no second finish, and the first one\'s session is ended', async () => {
    const answer = deferred<void>();
    finish = async () => { await answer.promise; return set('user-a', 'a@b.example'); };
    const first = login();
    while (!sent('/auth/login/finish').length) await tick();
    const second = await login();
    expect(second.phase).toBe('failed');
    expect(signInView().message).toContain('Try again');
    expect(sent('/auth/login/finish').length).toBe(1);
    answer.resolve();
    await first;
    expect(jar).toBeNull(); expect(logouts).toBe(1);
  });
  test('W5 the first finish landed, the first answer not yet: the newer attempt ends it, then signs in, and the old continuation ends nothing', async () => {
    const answer = deferred<void>();
    finish = async () => { const r = set('user-a', 'a@b.example'); await answer.promise; return r; };
    const first = login();
    while (!sent('/auth/login/finish').length) await tick();
    finish = () => set('user-a', 'a@b.example');
    const second = await login();
    expect(second.phase).toBe('done');
    expect(logouts).toBe(1);
    answer.resolve();
    await first;
    expect(logouts).toBe(1); expect(jar?.id).toBe('user-a');
    expect(signInView().phase).toBe('done');
  });
  test('W6 already signed in as the same address: no finish is sent and nothing is ended', async () => {
    jar = { id: 'user-a', email: 'a@b.example' };
    expect((await login('a@b.example')).phase).toBe('done');
    expect(sent('/auth/login/finish')).toEqual([]);
    expect(logouts).toBe(0); expect(jar?.id).toBe('user-a');
  });
  test('W6 already signed in as another address: no finish is sent, old session kept, refused', async () => {
    jar = { id: 'user-old', email: 'old@b.example' };
    expect((await login('b@b.example')).phase).toBe('failed');
    expect(signInView().message).toContain('another account');
    expect(sent('/auth/login/finish')).toEqual([]);
    expect(logouts).toBe(0); expect(jar?.id).toBe('user-old');
  });
  test('W6 already signed in while creating: said so, no account made', async () => {
    await signInRun(env(), 'create', 'a@b.example');
    jar = { id: 'user-old', email: 'old@b.example' };
    expect((await signInRun(env(), 'create', 'a@b.example', CODE)).phase).toBe('failed');
    expect(sent('/auth/register/finish')).toEqual([]);
    expect(logouts).toBe(0);
  });
  test('W6 a session that cannot be asked before finish: nothing is sent', async () => {
    get = async () => { sessionDown = true; return { id: 'got' }; };
    expect((await login()).phase).toBe('failed');
    expect(sent('/auth/login/finish')).toEqual([]);
  });
  test('W6 cancel does not end a session of another address that appeared meanwhile', async () => {
    const answer = deferred<void>();
    finish = async () => { await answer.promise; return json(400, { error: 'no' }); };
    const run = login();
    while (!sent('/auth/login/finish').length) await tick();
    signInCancel(env());
    jar = { id: 'user-other', email: 'other@b.example' };
    answer.resolve();
    await run;
    expect(logouts).toBe(0); expect(jar?.id).toBe('user-other');
  });
  test('W7 no answer from finish: failed when no cookie came, done when it did', async () => {
    finish = () => { throw new Error('offline'); };
    expect((await login()).phase).toBe('failed');
    expect(signInView().message).toContain('No connection');
    finish = () => { set('user-a', 'a@b.example'); throw new Error('dropped'); };
    expect((await login()).phase).toBe('done');
    expect(logouts).toBe(0);
  });
  test('W8 the superseded answer is let go and never resumes: resource reads stay transient and the cleanup mutation ends its session', async () => {
    finish = () => { set('user-a', 'a@b.example'); return new Promise<Response>(() => {}); };
    void login();
    while (!sent('/auth/login/finish').length) await tick();
    signInCancel(env());
    // Resource-side probes never log out (Exact can abort them on re-ask).
    expect(await probeWebSession()).toEqual({ authenticated: false, transient: true });
    expect(await keyState()).toMatchObject({ state: 'unreadable' });
    expect((await accountState('', '', 'none', 'web')).state).toBe('unknown');
    expect(logouts).toBe(0);
    expect(jar?.id).toBe('user-a');
    // The dedicated cleanup mutation reads the session and ends it.
    expect(await cleanUnwantedWebSignIn()).toBe(false);
    expect(jar).toBeNull(); expect(logouts).toBe(1);
    expect(await keyState()).toMatchObject({ state: 'absent' });
  });
  test('W8b late cookie after cancel and dropped continuation is cleaned up by the dedicated signInClean mutation', async () => {
    finish = () => new Promise<Response>(() => {});
    void login('a@b.example');
    while (!sent('/auth/login/finish').length) await tick();
    signInCancel(env());
    expect(webSignInCleaning()).toBe(true);
    // Resource-side probe stays transient and never touches logout.
    expect(await probeWebSession()).toEqual({ authenticated: false, transient: true });
    expect(logouts).toBe(0);
    // Cleanup tick before cookie landed keeps the watch while the finish is still out.
    expect(await cleanUnwantedWebSignIn()).toBe(true);
    expect(logouts).toBe(0);
    expect(webSignInCleaning()).toBe(true);
    // Cookie lands later while the superseded continuation never resumes.
    jar = { id: 'user-a', email: 'a@b.example' };
    expect(await probeWebSession()).toEqual({ authenticated: false, transient: true });
    expect(logouts).toBe(0);
    expect(await cleanUnwantedWebSignIn()).toBe(false);
    expect(jar).toBeNull();
    expect(logouts).toBe(1);
    expect(webSignInCleaning()).toBe(false);
    const acct = await Bun.file(new URL('./account.contract', import.meta.url)).text();
    const types = await Bun.file(new URL('./account-types.contract', import.meta.url)).text();
    expect(types).toContain('cleaning: bool');
    expect(acct).toContain('mutation signedClean as shape SignInEnd then bumpClean');
    expect(acct).toContain('task webSignInClean when siv.cleaning and not pending(signedClean)');
    expect(acct).toContain('send signedClean = signInClean()');
  });
  test('W8c watch expiry runs from answered() for cleanup, never mid-endUnwanted, with a 30 s send bound while out', async () => {
    const realNow = Date.now;
    let now = 1_000_000;
    Date.now = () => now;
    try {
      // 1. Finish takes 14.6 s; cleanup window begins at answeredAt (14.6 s), so at +25 s after send (10.4 s after reply) it still logs out.
      const answer = deferred<void>();
      finish = async () => { await answer.promise; return set('user-a', 'a@b.example'); };
      const run = login('a@b.example');
      while (!sent('/auth/login/finish').length) await tick();
      now += 1000;
      signInCancel(env());
      now += 13600;
      // Hold the cleanup GET in flight so we can verify the watch does not expire mid-endUnwanted.
      const origFetch = globalThis.fetch;
      const holdSession = deferred<void>();
      let firstSession = true;
      globalThis.fetch = (async (url: string, init: Init = {}) => {
        if (String(url).endsWith('/auth/session') && firstSession) {
          firstSession = false;
          await holdSession.promise;
        }
        return serve(url, init);
      }) as never;
      try {
        answer.resolve();
        await tick();
        now += 10400;                                         // 25 s after send, 10.4 s after answered()
        expect(webSignInCleaning()).toBe(true);
        now += 20000;                                         // past answeredAt + 16 s while endUnwanted is active
        expect(webSignInCleaning()).toBe(true);               // never expires mid-endUnwanted
        holdSession.resolve();
        await run;
      } finally {
        globalThis.fetch = origFetch;
      }
      expect(jar).toBeNull();
      expect(logouts).toBe(1);

      // 2. While idle after answered(), the watch expires after WATCH_CLEAN_MS (16 s).
      resetSeam(); resetAttempt(); calls = []; logouts = 0; jar = null;
      const idleAnswer = deferred<void>();
      finish = async () => { await idleAnswer.promise; return json(200, { ok: true }); };
      const idleRun = login('a@b.example');
      while (!sent('/auth/login/finish').length) await tick();
      signInCancel(env());
      now += 29000;
      expect(webSignInOutstanding()).toBe(true);              // still within 30 s send bound
      idleAnswer.resolve();
      await idleRun;
      // Now answered() ran at `now` with `session` returning NO_SESSION; test idle expiry separately when session is transient after send.
      resetSeam(); resetAttempt(); calls = []; logouts = 0; jar = null;
      const expAnswer = deferred<void>();
      finish = async () => { await expAnswer.promise; return json(200, { ok: true }); };
      const expRun = login('a@b.example');
      while (!sent('/auth/login/finish').length) await tick();
      sessionDown = true;
      signInCancel(env());
      expAnswer.resolve();
      await expRun;
      expect(webSignInCleaning()).toBe(true);                 // transient session left watch active
      now += 15000;
      expect(webSignInCleaning()).toBe(true);                 // within WATCH_CLEAN_MS (16 s) of answeredAt
      now += 2000;
      expect(webSignInCleaning()).toBe(false);                // expired past WATCH_CLEAN_MS (16 s) of answeredAt
      sessionDown = false;

      // 3. While out === true, expires past WATCH_SEND_MS (30 s).
      resetSeam(); resetAttempt(); calls = []; logouts = 0; jar = null;
      const slow = deferred<void>();
      finish = async () => { await slow.promise; return json(200, { ok: true }); };
      void login('a@b.example');
      while (!sent('/auth/login/finish').length) await tick();
      signInCancel(env());
      now += 29000;
      expect(webSignInOutstanding()).toBe(true);              // still within 30 s send bound
      now += 2000;
      expect(webSignInOutstanding()).toBe(false);             // expired past WATCH_SEND_MS (30 s)
      slow.resolve();
    } finally {
      Date.now = realNow;
    }
  });
  test('W8d a pre-reply NO_SESSION read returning after answered() never clears the watch or coalesces a post-reply read', async () => {
    const finishAnswer = deferred<void>();
    const holdPreReply = deferred<void>();
    let firstSession = true;
    finish = async () => { await finishAnswer.promise; return set('user-a', 'a@b.example'); };
    const origFetch = globalThis.fetch;
    try {
      const run = login('a@b.example');
      while (!sent('/auth/login/finish').length) await tick();
      signInCancel(env());
      // Intercept GET /auth/session: first cleanup read starts while w.out === true and resolves NO_SESSION after answered().
      globalThis.fetch = (async (url: string, init: Init = {}) => {
        if (String(url).endsWith('/auth/session') && firstSession) {
          firstSession = false;
          await holdPreReply.promise;
          return json(200, { authenticated: false });
        }
        return serve(url, init);
      }) as never;
      const clean = cleanUnwantedWebSignIn();
      await tick();
      // Now the finish arrives, sets the cookie, runs answered() (flipping w.out = false), and calls signInSessionRead().
      finishAnswer.resolve();
      await tick();
      holdPreReply.resolve();
      await Promise.all([clean, run]);
    } finally {
      globalThis.fetch = origFetch;
    }
    expect(jar).toBeNull();
    expect(logouts).toBe(1);
    expect(webSignInCleaning()).toBe(false);
  });
  test('W4b thrown cancelled finish clears webSignInOutstanding so the next sign-in proceeds immediately', async () => {
    const answer = deferred<void>();
    finish = async () => { await answer.promise; throw new Error('network reset'); };
    const run = login('a@b.example');
    while (!sent('/auth/login/finish').length) await tick();
    signInCancel(env());
    answer.resolve();
    expect((await run).phase).toBe('cancelled');
    expect(webSignInOutstanding()).toBe(false);
    finish = () => set('user-a', 'a@b.example');
    expect((await login('a@b.example')).phase).toBe('done');
    expect(jar?.id).toBe('user-a');
  });
});

describe('where the web path is taken', () => {
  test('W9 another origin: nothing is sent, no key path', async () => {
    for (const href of ['http://localhost:4173/', 'https://preview.choir.news/exact/']) {
      page(href); resetAttempt(); calls = [];
      expect((await login()).phase).toBe('failed');
      expect((await create()).phase).toBe('failed');
      expect(calls).toEqual([]); expect(passkeyOpens).toBe(0);
      expect(signInView().message).toContain('not available');
    }
    noKey();
  });
  test('W9 a phone has no web environment', () => {
    page(undefined);
    expect(webSignInEnv()).toBeUndefined();
  });
  test('W9b platform web without window.choirWeb fails closed instead of calling /auth/app/*', async () => {
    page(undefined);
    const failClosed = webSignInEnv('web');
    expect(failClosed).toBeDefined();
    expect(failClosed?.eligible).toBe(false);
    const webOnlyEnv: SignInEnv = { ...env(), web: failClosed };
    expect((await signInRun(webOnlyEnv, 'signin', 'a@b.example')).phase).toBe('failed');
    expect(signInView().message).toContain('not available');
    expect((await signInCancelDeletion(webOnlyEnv)).phase).toBe('failed');
    expect((await reviewerRun(webOnlyEnv, 'reviewer', 'secret')).phase).toBe('failed');
    expect(calls).toEqual([]);
    noKey();
  });
  test('W13 the reviewer sign-in is not sent from a browser', async () => {
    expect((await reviewerRun(env(), 'reviewer', 'secret')).phase).toBe('failed');
    expect(calls).toEqual([]);
    noKey();
  });
});

describe('refusals', () => {
  test('W10 each is said plainly, with no key and no session', async () => {
    const cases: [number, unknown, string][] = [
      [403, { code: 'address_unproved', error: 'x' }, 'Recover'],
      [429, { error: 'slow' }, 'busy'],
      [503, { error: 'x' }, 'busy'],
      [403, { error: 'account_deletion_purging' }, 'cannot be cancelled'],
    ];
    for (const [status, body, words] of cases) {
      resetAttempt(); finish = () => json(status, body);
      expect((await login()).phase).toBe('failed');
      expect(signInView().message).toContain(words);
    }
    resetAttempt(); beginAnswer = () => json(404, { error: 'user not found' });
    await login();
    expect(signInView().message).toContain('Create an account');
    resetAttempt(); beginAnswer = () => json(200, { publicKey: {} }); finish = () => json(403, { code: 'registration_waitlist', error: 'full' });
    await create();
    expect(signInView().message).toContain('waiting list');
    expect(jar).toBeNull(); noKey();
  });
  test('W14 the words are the browser\'s', async () => {
    get = async () => { throw Object.assign(new Error('x'), { name: 'NotAllowedError' }); };
    await login();
    expect(signInView().message).not.toMatch(/phone|iCloud/i);
    expect(signInView().message).toContain('passkey');
  });
  test('W10 W11 deletion pending offers cancel; the cancel sends no app and ends in a session, not a key', async () => {
    finish = (c) => (c.path === '/auth/login/finish' ? json(403, { error: 'account_deletion_pending', cancel_token: 'tok', purge_after: '2027-01-02T00:00:00Z' }) : set('user-a', 'a@b.example'));
    expect((await login()).phase).toBe('failed');
    expect(signInView()).toMatchObject({ offer: true });
    expect((await signInCancelDeletion(env())).phase).toBe('done');
    expect(sent('/auth/account/delete/cancel')[0].body).toEqual({ cancel_token: 'tok' });
    expect(jar?.id).toBe('user-a');
    noKey();
  });
  test('W11 a cancel that did not happen keeps the offer when no answer came', async () => {
    finish = () => json(403, { error: 'account_deletion_pending', cancel_token: 'tok', purge_after: '' });
    await login();
    finish = () => json(503, {});
    expect((await signInCancelDeletion(env())).phase).toBe('failed');
    expect(signInView().offer).toBe(true);
  });
  test('W11b pre-send refusals in signInCancelDeletion keep the offer unspent and never report done when already signed in', async () => {
    // 1. web.outstanding() blocks sending
    finish = () => json(403, { error: 'account_deletion_pending', cancel_token: 'tok-out', purge_after: '' });
    await login();
    calls = [];
    const outEnv: SignInEnv = { ...env(), web: { ...env().web!, outstanding: () => true } };
    expect((await signInCancelDeletion(outEnv)).phase).toBe('failed');
    expect(signInView().offer).toBe(true);
    expect(sent('/auth/account/delete/cancel')).toEqual([]);

    // 2. already signed in fails and keeps the offer
    resetAttempt();
    finish = () => json(403, { error: 'account_deletion_pending', cancel_token: 'tok-in', purge_after: '' });
    await login();
    calls = [];
    jar = { id: 'user-a', email: 'a@b.example' };
    expect((await signInCancelDeletion(env())).phase).toBe('failed');
    expect(signInView().offer).toBe(true);
    expect(sent('/auth/account/delete/cancel')).toEqual([]);

    // 3. !web.eligible fails and keeps the offer
    resetAttempt(); jar = null;
    finish = () => json(403, { error: 'account_deletion_pending', cancel_token: 'tok-orig', purge_after: '' });
    await login();
    calls = [];
    const origEnv: SignInEnv = { ...env(), web: { ...env().web!, eligible: false } };
    expect((await signInCancelDeletion(origEnv)).phase).toBe('failed');
    expect(signInView().offer).toBe(true);
    expect(sent('/auth/account/delete/cancel')).toEqual([]);

    // 4. UNCHECKED (/auth/session down) fails and keeps the offer
    resetAttempt(); jar = null;
    finish = () => json(403, { error: 'account_deletion_pending', cancel_token: 'tok-chk', purge_after: '' });
    await login();
    calls = [];
    sessionDown = true;
    expect((await signInCancelDeletion(env())).phase).toBe('failed');
    expect(signInView().offer).toBe(true);
    expect(sent('/auth/account/delete/cancel')).toEqual([]);
  });
});

describe('the account after sign-in', () => {
  function memFs(seed: Record<string, string>) {
    const files = new Map<string, Uint8Array>(Object.entries(seed).map(([p, t]) => [p, new TextEncoder().encode(t)]));
    const kids = (p: string) => [...files.keys()].filter((k) => k.startsWith(p + '/'));
    const fs = {
      directories: { data: 'app:/data', cache: 'app:/cache', temporary: 'app:/tmp' },
      atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
      readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b; },
      stat: async (p: string) => { if (files.has(p) || kids(p).length) return { size: 1, modifiedMs: 0 }; throw new Error('ENOENT'); },
      rm: async (p: string) => { files.delete(p); for (const k of kids(p)) files.delete(k); },
      mkdir: async () => undefined,
      readdir: async (p: string) => [...new Set(kids(p).map((k) => k.slice(p.length + 1).split('/')[0]))],
    };
    return { files, storage: { fs, sqlite: {} } as never };
  }
  const settle = (m: ReturnType<typeof memFs>) => settleAccount(m.storage, store, { signOut: async () => false, wipe: async () => false });

  test('W12 sign-in settles again: another account\'s stored data is wiped', async () => {
    const m = memFs({ [STAMP_FILE]: 'web-cookie:someone-else', [VOICE_CHOICE_FILE]: 'x' });
    // The launch saw no session and held that answer.
    const before = memFs({});
    await settle(before);
    expect(accountSettled()).toBe(true);
    expect((await login()).phase).toBe('done');
    expect(accountSettled()).toBe(false);
    expect((await settle(m)).action).toBe('account-change');
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(false);
  });
  test('W12 a stale kept key does not outlive a web sign-in', async () => {
    kept.set('choir.key', 'choir_sk_old-not-real'); kept.set('choir.key-id', 'ak_old');
    bindNative(null);
    expect((await login()).phase).toBe('done');
    expect(kept.has('choir.key')).toBe(false);
    expect((await authedJSON('/api/x')).body).toEqual({ ok: true });
    expect(calls.at(-1)!.init.credentials).toBe('include');
    expect(logs.join('\n')).not.toContain('choir_sk_');
  });
  test('W14 the card: a sign-in in a browser on the API\'s origin, none elsewhere', async () => {
    expect(await accountState('', '', 'none', 'web')).toMatchObject({ state: 'signedOut', action: 'signIn' });
    expect(await accountState('', 'radio:', 'none', 'web')).toMatchObject({ state: 'signedOut', action: 'signIn' });
    page('http://localhost:4173/');
    expect(await accountState('', '', 'none', 'web')).toEqual({ state: 'noSignIn', message: '', action: '' });
    kept.set('choir.key', 'choir_sk_old-not-real');
    expect((await accountState('', '', 'none', 'web')).action).toBe('');
  });
  test('W9 web sign-in and deletion cancel post to web.origin (apiOrigin()) while app.ts keeps native ceremony.origin at ORIGIN', async () => {
    const src = await Bun.file(new URL('./app.ts', import.meta.url)).text();
    expect(src).toContain('ceremony: { origin: ORIGIN, passkeys: credentials as never }');
    expect(process.env.API_BASE_URL ?? '').toBe('');
    const customOrigin = 'https://choir.news:54321';
    const hadLoc = Object.prototype.hasOwnProperty.call(globalThis, 'location');
    const prevLoc = (globalThis as { location?: unknown }).location;
    const fullUrls: string[] = [];
    const customServe = async (url: string, init: Init = {}): Promise<Response> => {
      const u = String(url);
      fullUrls.push(u);
      const p = u.startsWith(customOrigin) ? u.slice(customOrigin.length) : u;
      if (p === '/auth/session') return json(200, jar ? { authenticated: true, user: jar } : { authenticated: false });
      if (p === '/auth/login/begin') return beginAnswer({ path: p, init, body: init.body ? JSON.parse(init.body) : undefined });
      if (p === '/auth/login/finish') {
        jar = { id: 'user-p', email: 'a@b.example' };
        return json(200, { ok: true, user: jar });
      }
      if (p === '/auth/account/delete/cancel') {
        jar = { id: 'user-p', email: 'a@b.example' };
        return json(200, { ok: true, user: jar });
      }
      return json(404, { error: `unexpected ${u}` });
    };
    try {
      Object.defineProperty(globalThis, 'location', { value: { origin: customOrigin, href: `${customOrigin}/` }, configurable: true, writable: true });
      page(`${customOrigin}/`);
      globalThis.fetch = customServe as never;
      const web = webSignInEnv();
      expect(web?.eligible).toBe(true);
      expect(web?.origin).toBe(customOrigin);
      const localEnv: SignInEnv = { ...env(), ceremony: { ...env().ceremony, origin: ORIGIN, fetch: customServe as never }, web };
      expect((await signInRun(localEnv, 'signin', 'a@b.example')).phase).toBe('done');
      expect(fullUrls.some((u) => u === `${customOrigin}/auth/login/begin`)).toBe(true);
      expect(fullUrls.some((u) => u === `${customOrigin}/auth/login/finish`)).toBe(true);
      expect(fullUrls.some((u) => u.startsWith(`${ORIGIN}/`))).toBe(false);

      // Also cover deletion-pending cancel routing to web.origin.
      resetAttempt(); jar = null; fullUrls.length = 0;
      const delServe = async (url: string, init: Init = {}): Promise<Response> => {
        const u = String(url);
        fullUrls.push(u);
        const p = u.startsWith(customOrigin) ? u.slice(customOrigin.length) : u;
        if (p === '/auth/session') return json(200, jar ? { authenticated: true, user: jar } : { authenticated: false });
        if (p === '/auth/login/begin') return json(200, { publicKey: { challenge: 'c' } });
        if (p === '/auth/login/finish') return json(403, { error: 'account_deletion_pending', cancel_token: 'tok-1', purge_after: '2026-12-30T00:00:00Z' });
        if (p === '/auth/account/delete/cancel') { jar = { id: 'user-p', email: 'a@b.example' }; return json(200, { ok: true, user: jar }); }
        return json(404, { error: `unexpected ${u}` });
      };
      globalThis.fetch = delServe as never;
      const delEnv: SignInEnv = { ...localEnv, ceremony: { ...localEnv.ceremony, fetch: delServe as never }, web: webSignInEnv() };
      expect((await signInRun(delEnv, 'signin', 'a@b.example')).phase).toBe('failed');
      expect((await signInCancelDeletion(delEnv)).phase).toBe('done');
      expect(fullUrls.some((u) => u === `${customOrigin}/auth/account/delete/cancel`)).toBe(true);
      expect(fullUrls.some((u) => u.startsWith(`${ORIGIN}/`))).toBe(false);
    } finally {
      if (hadLoc) Object.defineProperty(globalThis, 'location', { value: prevLoc, configurable: true, writable: true });
      else delete (globalThis as { location?: unknown }).location;
    }
  });
  test('W15 cancelSignIn and closeAuth supersede signedRun so Exact cancels the passkey request', async () => {
    const src = await Bun.file(new URL('./account.contract', import.meta.url)).text();
    expect(src).not.toContain('mutation signedCancel ');
    expect(src).not.toContain('signedCancel =');
    const cancelBlock = src.match(/action cancelSignIn\n([\s\S]*?)(?=\n  \/\/|\n  action )/)?.[1] ?? '';
    const closeBlock = src.match(/action closeAuth\n([\s\S]*?)(?=\n  \/\/|\n  action )/)?.[1] ?? '';
    expect(cancelBlock).toContain('send signedRun = signInCancel(hpg.platform)');
    expect(closeBlock).toContain('send signedRun = signInCancel(hpg.platform)');
  });
});
