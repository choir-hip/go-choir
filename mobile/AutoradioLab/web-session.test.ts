// Exact Web's browser cookie session (api.ts, account.ts, account-state.ts): a page on the API's own origin with no kept key is signed in by the
// HttpOnly `choir_access` cookie, as the web client is. Failure list, written before the code (each line has a test below):
//  C1 a host with no web page (phone, Bun) keeps its behaviour: no key is SignedOutError, nothing is sent, and no request carries `credentials`.
//  C2 a kept key on a web page is still the Bearer flow, with no `credentials`.
//  C3 cookie mode: `credentials: 'include'`, no Authorization; the computer comes from one /api/compute/status (also with the cookie), kept until the seam is reset.
//  C4 a page whose origin is not the API's origin (preview, localhost, third party, file:, no page) never sends the cookie.
//  C5 a path that is not a plain path on the server is refused before anything is sent.
//  C6 the probe: 200 authenticated; 200 not, 401, 403 are signed out; 429, 5xx, a redirect, a transport error and a body that is not an answer are transient.
//  C7 the access cookie lasts five minutes: a 401 renews once through /auth/session and asks again; no session is SignedOutError `refused`; a renewal that
//     could not be checked is `unknown`, never a sign-out.
//  C8 403 is HTTPError as before, with no probe.
//  C9 the account card and choirAuth follow the probe: signedIn; signed out offers the sign-in (web-signin.test.ts); transient is unknown, never "locked".
//  C10 sign-out: POST /auth/logout with the cookie, then every store is wiped (no native module needed), the generation moves, the marker goes; a logout that
//      did not happen wipes nothing.
//  C11 another account's cookie wipes the last account's data, at launch and mid-run; a transient answer never wipes; an ended session does.
//  C12 no email, user id, cookie or key is written to a file or the log.
//  C13 the cookie probe keeps a short 2 s cache of definitive answers only (never transient); probeWebSession(true) and signInSessionRead bypass it, and every credential/session boundary clears it.
//  C14 cookie-mode send refuses a known signed-out session with 0 /api/compute/status requests, transient throws unknown without wiping, and a 401 renewal always probes fresh.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { accountId, authedJSON, bindNative, bindStore, resetSeam, resetSession, probeWebSession, keyState, rejectedDigest, refusalSequence, accountGeneration, webAccountChanges, ORIGIN, HTTPError, SignedOutError, setWebSessionClockForTest, signInSessionRead, logoutWebSession, openWebSignIn, nextGeneration, adoptNative, cleanUnwantedWebSignIn, forgetCredentials } from './api.ts';
import { accountState, choirAuthState } from './account-state.ts';
import { accountSignOut, accountSettled, resetSettled, settleAccount, PENDING_FILE, STAMP_FILE } from './account.ts';
import { VOICE_CHOICE_FILE } from './voice-choice.ts';

const KEY = 'test-key-web-not-real';
const EMAIL = 'someone@example.test';
type Call = { url: string; init: RequestInit & { credentials?: string } };
let calls: Call[] = [];
let session: () => Response;
let route: (path: string, c: Call) => Response;
let ended = false;      // the server after a logout: every signed-in route answers 401
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });
const signedIn = (id = 'user-a') => () => json({ authenticated: true, user: { id, email: EMAIL } });
const signedOut = () => json({ authenticated: false });
const paths = () => calls.map((c) => c.url.replace(ORIGIN, ''));
const count = (p: string) => paths().filter((x) => x === p).length;
const headers = (c: Call) => c.init.headers as Record<string, string>;
let nowMs = 1_000_000;
const advance = (ms: number) => { nowMs += ms; };
const status = () => json({ computers: [{ computer_id: 'c-web', current: true }] });
const noKey = { available: true, later: async (r: { op: string }) => (r.op === 'keystate' ? { state: 'absent' } : { found: false }) } as never;

const page = (href: string | undefined): void => {
  if (href === undefined) delete (globalThis as { choirWeb?: unknown }).choirWeb;
  else (globalThis as { choirWeb?: unknown }).choirWeb = { href: () => href };
};
const realFetch = globalThis.fetch;
const realLog = console.log;
let logged: string[] = [];

function memFs(seed: Record<string, string> = {}) {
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
  return { files, text: () => [...files.values()].map((b) => new TextDecoder().decode(b)).join('\n'), storage: { fs, sqlite: {} } as never };
}

beforeEach(() => {
  resetSeam(); resetSettled(); calls = []; logged = []; nowMs = 1_000_000;
  setWebSessionClockForTest(() => nowMs);
  bindNative(noKey);
  page('https://choir.news/exact/');
  session = signedIn();
  ended = false;
  route = () => json({ ok: true });
  console.log = (...a: unknown[]) => { logged.push(a.join(' ')); };
  globalThis.fetch = (async (u: string, init: RequestInit) => {
    const c = { url: String(u), init }; calls.push(c);
    const path = c.url.replace(ORIGIN, '');
    if (path === '/auth/session') return session();
    if (path === '/api/compute/status') return ended ? json({}, 401) : status();
    return route(path, c);
  }) as never;
});
afterEach(() => { page(undefined); globalThis.fetch = realFetch; console.log = realLog; resetSeam(); resetSettled(); });

describe('who uses the cookie', () => {
  test('C1 no web page: no key is SignedOutError, nothing sent', async () => {
    page(undefined);
    await expect(authedJSON('/api/x')).rejects.toBeInstanceOf(SignedOutError);
    expect(await keyState()).toMatchObject({ state: 'absent' });
    expect(calls.length).toBe(0);
  });
  test('C2 a kept key on a web page is Bearer and sends no cookie flag', async () => {
    bindNative({ available: true, later: async (r: { op: string }) => (r.op === 'keystate' ? { state: 'present' } : { found: true, value: KEY, computerId: 'comp-1' }) } as never);
    await authedJSON('/api/x');
    expect(calls.length).toBe(1);
    expect(headers(calls[0]).Authorization).toBe(`Bearer ${KEY}`);
    expect('credentials' in calls[0].init).toBe(false);
  });
  test('C3 cookie mode: include, no Authorization, one discovery until the seam is reset', async () => {
    await authedJSON('/api/x', { query: { a: 1 } }); await authedJSON('/api/y');
    expect(paths()).toEqual(['/auth/session', '/api/compute/status', '/api/x?a=1', '/api/y']);
    expect(count('/api/compute/status')).toBe(1);
    for (const c of calls) {
      expect(c.init.credentials).toBe('include');
      expect(c.init.redirect).toBe('manual');
      expect(headers(c).Authorization).toBeUndefined();
    }
    expect(headers(calls[0])['X-Choir-Computer']).toBeUndefined();
    expect(headers(calls[1])['X-Choir-Computer']).toBeUndefined();
    expect(headers(calls[3])['X-Choir-Computer']).toBe('c-web');
    expect(await accountId()).toMatch(/^[0-9a-f]{24}$/);
    resetSession();
    expect(await accountId()).toBeNull();
    calls = []; await authedJSON('/api/z');
    expect(paths()).toEqual(['/auth/session', '/api/compute/status', '/api/z']);
  });
  test('C3b a host with no credential source at all still uses the cookie on the web', async () => {
    resetSeam();
    await authedJSON('/api/x');
    expect(calls.at(-1)!.init.credentials).toBe('include');
  });
  test('C4 a page on any other origin never sends it', async () => {
    for (const href of ['https://preview.choir.news/exact/', 'http://localhost:4173/', 'https://evil.example.com/', 'http://choir.news/', 'file:///x', 'not a url', undefined]) {
      page(href);
      await expect(authedJSON('/api/x')).rejects.toBeInstanceOf(SignedOutError);
      expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    }
    expect(calls.length).toBe(0);
  });
  test('C5 a path that could aim elsewhere is refused first', async () => {
    for (const p of ['https://evil.example.com/x', '//evil.example.com/x', 'api/x', '/a/../x', '/x\\y']) await expect(authedJSON(p)).rejects.toThrow('refused');
    expect(calls.length).toBe(0);
  });
});

describe('the probe and the 401', () => {
  test('C6 every answer of /auth/session', async () => {
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    expect(calls[0].init.credentials).toBe('include');
    for (const s of [signedOut, () => json({}, 401), () => json({}, 403), () => json({ authenticated: false, reason: 'account_switched' })]) {
      session = s; expect(await probeWebSession(true)).toEqual({ authenticated: false, reason: 'none' });
    }
    const transient = [() => json({}, 429), () => json({}, 500), () => json({}, 503), () => new Response('', { status: 302 }), () => new Response('<html>', { status: 200 }),
      () => json({}), () => json({ authenticated: true }), () => { throw new Error('offline'); }];
    for (const s of transient) { session = s as () => Response; expect(await probeWebSession(true)).toEqual({ authenticated: false, transient: true }); }
  });
  test('C7 an expired access cookie is renewed once and the request asked again', async () => {
    let n = 0;
    route = () => (++n === 1 ? json({ error: 'expired' }, 401) : json({ ok: 2 }));
    expect((await authedJSON('/api/x')).body).toEqual({ ok: 2 });
    expect(paths()).toEqual(['/auth/session', '/api/compute/status', '/api/x', '/auth/session', '/api/x']);
    expect(rejectedDigest()).toBe('');
  });
  test('C7b no session is refused; a renewal that could not be checked is unknown', async () => {
    route = () => json({ error: 'no' }, 401);
    session = signedOut;
    const e = await authedJSON('/api/x').catch((x) => x);
    expect(e).toBeInstanceOf(SignedOutError); expect(e.reason).toBe('refused'); expect(e.message).toBe('not signed in');
    expect(rejectedDigest()).not.toBe('');
    expect(paths()).toEqual(['/auth/session']);
    // A renewal that cannot be checked is unknown, never a sign-out.
    resetSession();
    session = () => json({}, 503);
    const t = await authedJSON('/api/x').catch((x) => x);
    expect(t).toBeInstanceOf(SignedOutError); expect(t.reason).toBe('unknown');
    expect(count('/api/x')).toBe(0);
  });
  test('C7c a session that still answers 401 is asked once, not in a loop', async () => {
    route = () => json({}, 401);
    await expect(authedJSON('/api/x')).rejects.toBeInstanceOf(SignedOutError);
    expect(paths().filter((p) => p === '/api/x').length).toBe(2);
  });
  test('C7d a youtube_ 401 is the Google grant, not the session', async () => {
    route = () => json({ error: 'youtube_revoked' }, 401);
    const e = await authedJSON('/api/platform/youtube/subscriptions').catch((x) => x);
    expect(e).toBeInstanceOf(HTTPError); expect(e.message).toBe('HTTP 401: youtube_revoked');
    expect(count('/api/platform/youtube/subscriptions')).toBe(1);
    expect(count('/auth/session')).toBe(1);         // the initial check only: no renewal probe after the Google grant's 401
  });
  test('C8 403 stays HTTPError', async () => {
    route = () => json({ error: 'nope' }, 403);
    await expect(authedJSON('/api/x')).rejects.toBeInstanceOf(HTTPError);
    expect(count('/api/x')).toBe(1);
    expect(count('/auth/session')).toBe(1);         // no renewal probe after a 403
  });
});

describe('the account card', () => {
  test('C9 signed in, signed out, unknown', async () => {
    expect(await accountState('t', '', 'none', 'web')).toEqual({ state: 'signedIn', message: '', action: '' });
    expect(await choirAuthState()).toMatchObject({ signedIn: true, status: 'idle' });
    advance(2001); session = signedOut;
    expect(await accountState('t', '', 'none', 'web')).toMatchObject({ state: 'signedOut', action: 'signIn' });
    expect(await choirAuthState()).toMatchObject({ signedIn: false, status: 'idle' });
    advance(2001); session = () => json({}, 503);
    expect(await accountState('t', '', 'none', 'web')).toEqual({ state: 'unknown', message: '', action: '' });
    expect(await choirAuthState()).toMatchObject({ signedIn: false, status: 'unknown' });
    resetSeam(); bindNative(noKey); session = signedIn();
    expect((await accountState('t', '', '', 'web')).state).toBe('signedIn');
  });
  test('C9b a refused request does not leave the card "rejected"', async () => {
    route = () => json({}, 401); session = signedOut;
    await authedJSON('/api/x').catch(() => undefined);
    expect((await accountState('t', '', 'none', 'web')).state).toBe('signedOut');
  });
  test('C6b concurrent probeWebSession calls coalesce to one GET /auth/session, while signInSessionRead stays fresh', async () => {
    const gate = new Promise<void>((r) => { setTimeout(r, 25); });
    let hits = 0;
    session = async () => { hits += 1; await gate; return json({ authenticated: false }); };
    const results = await Promise.all([
      probeWebSession(), probeWebSession(), probeWebSession(), probeWebSession(), probeWebSession(),
    ]);
    expect(hits).toBe(1);
    for (const r of results) expect(r).toEqual({ authenticated: false, reason: 'none' });
    // The definitive NO_SESSION is cached briefly: no new request inside WEB_SESSION_CACHE_MS.
    await probeWebSession();
    advance(1999);
    await probeWebSession();
    expect(hits).toBe(1);
    // After WEB_SESSION_CACHE_MS elapses, a probe asks again.
    advance(1);
    await probeWebSession();
    expect(hits).toBe(2);
    // signInSessionRead never reuses an in-flight probeWebSession nor the cache.
    resetSession();
    const slow = probeWebSession();
    const fresh = signInSessionRead();
    await Promise.all([slow, fresh]);
    expect(hits).toBe(4);
    // signInSessionRead cleared the cache; the next probe asks again.
    await probeWebSession();
    expect(hits).toBe(5);
  });
  test('C13 definitive answers cache 2 s, transient never caches, probeWebSession(true) bypasses and refreshes', async () => {
    session = signedOut;
    expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    expect(count('/auth/session')).toBe(1);
    advance(1999);
    expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    expect(count('/auth/session')).toBe(1);
    advance(1);
    expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    expect(count('/auth/session')).toBe(2);
    // Authenticated is cached too; fresh bypasses the cached NO_SESSION and refreshes the cache.
    calls = []; session = signedIn();
    expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    expect(count('/auth/session')).toBe(0);
    expect(await probeWebSession(true)).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    expect(count('/auth/session')).toBe(1);
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    expect(count('/auth/session')).toBe(1);
    // A fresh probe sees another account immediately and refreshes the cache.
    session = signedIn('user-b');
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    expect(await probeWebSession(true)).toEqual({ authenticated: true, userId: 'user-b', email: EMAIL });
    expect(count('/auth/session')).toBe(2);
    // The account switch invalidated the cache: the next probe reads fresh once, then caches the new account.
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-b', email: EMAIL });
    expect(count('/auth/session')).toBe(3);
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-b', email: EMAIL });
    expect(count('/auth/session')).toBe(3);
    // Transient never caches (and clears a stale definitive answer).
    calls = []; session = () => json({}, 503);
    expect(await probeWebSession(true)).toEqual({ authenticated: false, transient: true });
    expect(await probeWebSession()).toEqual({ authenticated: false, transient: true });
    expect(await probeWebSession()).toEqual({ authenticated: false, transient: true });
    expect(count('/auth/session')).toBe(3);
  });
  test('C13b every credential and session boundary clears the cookie cache', async () => {
    const hooks: [string, () => void | Promise<void>][] = [
      ['openWebSignIn', () => { const w = openWebSignIn('a@b.example', () => false); w.close(); }],
      ['cleanUnwantedWebSignIn', async () => { await cleanUnwantedWebSignIn(); }],
      ['logoutWebSession', async () => { await logoutWebSession(); }],
      ['nextGeneration', () => { nextGeneration(); }],
      ['resetSession', () => { resetSession(); }],
      ['resetSeam', () => { resetSeam(); setWebSessionClockForTest(() => nowMs); bindNative(noKey); }],
      ['adoptNative', () => { adoptNative({ available: true, later: async (r: { op: string }) => (r.op === 'keystate' ? { state: 'absent' } : { found: false }) } as never, 'x'); }],
      ['forgetCredentials', () => { forgetCredentials(); }],
    ];
    for (const [label, hook] of hooks) {
      resetSession(); session = signedOut; calls = [];
      await probeWebSession();
      await probeWebSession();
      expect([label, count('/auth/session')]).toEqual([label, 1]);
      await hook();
      await probeWebSession();
      expect([label, count('/auth/session')]).toEqual([label, 2]);
    }
  });
  test('C13c a stored key (adoptKey) clears the cookie cache and in-flight flight', async () => {
    session = signedOut;
    await probeWebSession();
    expect(count('/auth/session')).toBe(1);
    bindNative({ available: true, later: async (r: { op: string }) => (r.op === 'keystate' ? { state: 'present' } : { found: true, value: KEY, computerId: 'comp-1' }) } as never);
    expect((await keyState()).state).toBe('present');
    bindNative(noKey);
    await probeWebSession();
    expect(count('/auth/session')).toBe(2);
    // An in-flight probe started before keyState() returned present is discarded and its sessionFlight slot is cleared immediately.
    resetSession(); calls = [];
    const releases: ((r: Response) => void)[] = [];
    session = () => new Promise<Response>((r) => { releases.push(r); }) as unknown as Response;
    const inflight = probeWebSession();
    expect(count('/auth/session')).toBe(1);
    bindNative({ available: true, later: async (r: { op: string }) => (r.op === 'keystate' ? { state: 'present' } : { found: true, value: KEY, computerId: 'comp-1' }) } as never);
    expect((await keyState()).state).toBe('present');
    bindNative(noKey);
    const second = probeWebSession();
    expect(count('/auth/session')).toBe(2);
    releases[0](signedOut());
    releases[1](signedIn()());
    await Promise.all([inflight, second]);
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    expect(count('/auth/session')).toBe(2);
  });
  test('C13d fresh probe supersedes older slow probe in both orders without cache corruption', async () => {
    // Case 1: fresh returns authenticated, then older slow probe returns signedOut -> cache keeps authenticated.
    resetSession(); calls = [];
    let releaseOld!: (r: Response) => void;
    let n = 0;
    session = () => {
      n += 1;
      if (n === 1) return new Promise<Response>((r) => { releaseOld = r; }) as unknown as Response;
      return signedIn('user-fresh')();
    };
    const oldP = probeWebSession();
    const freshP = probeWebSession(true);
    expect(await freshP).toEqual({ authenticated: true, userId: 'user-fresh', email: EMAIL });
    releaseOld(signedOut());
    await oldP;
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-fresh', email: EMAIL });
    expect(count('/auth/session')).toBe(2);
    // Case 2: fresh returns signedOut, then older slow probe returns authenticated -> cache keeps signedOut.
    resetSeam(); bindNative(noKey); calls = []; n = 0;
    let releaseOldAuth!: (r: Response) => void;
    session = () => {
      n += 1;
      if (n === 1) return new Promise<Response>((r) => { releaseOldAuth = r; }) as unknown as Response;
      return signedOut();
    };
    const oldAuthP = probeWebSession();
    const freshOutP = probeWebSession(true);
    expect(await freshOutP).toEqual({ authenticated: false, reason: 'none' });
    releaseOldAuth(signedIn('user-stale')());
    await oldAuthP;
    expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    expect(count('/auth/session')).toBe(2);
  });
  test('C13e invalidation discards in-flight probe, same-object adoptNative transition clears cache, and origin change misses cache', async () => {
    // 1. In-flight probe resolving after invalidation neither populates cache nor records an account switch.
    await authedJSON('/api/x');
    expect(await accountId()).toMatch(/^[0-9a-f]{24}$/);
    const genBefore = accountGeneration();
    advance(2500);
    calls = [];
    let release!: (r: Response) => void;
    session = () => new Promise<Response>((r) => { release = r; }) as unknown as Response;
    const oldP = probeWebSession();
    const w = openWebSignIn('a@b.example', () => true);
    w.answered();
    w.close();
    release(signedIn('user-b')());
    await oldP;
    expect(webAccountChanges()).toBe(0);
    expect(accountGeneration()).toBe(genBefore);
    session = signedIn();
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    expect(count('/auth/session')).toBe(2);
    // 2. adoptNative transitioning the same handle object from available:false to available:true clears cache.
    resetSeam(); setWebSessionClockForTest(() => nowMs); calls = []; session = signedOut;
    const handle = { available: false, later: async (r: { op: string }) => (r.op === 'keystate' ? { state: 'absent' } : { found: false }) };
    adoptNative(handle as never, 'test-init');
    await probeWebSession();
    expect(count('/auth/session')).toBe(1);
    handle.available = true;
    adoptNative(handle as never, 'test-ready');
    await probeWebSession();
    expect(count('/auth/session')).toBe(2);
    bindNative(noKey);
    // 3. Origin change misses the cached answer from the prior origin.
    resetSession(); calls = []; session = signedIn('user-a');
    expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    expect(count('/auth/session')).toBe(1);
    const g = globalThis as { location?: unknown };
    const origLoc = g.location;
    const origFetch = globalThis.fetch;
    let previewHits = 0;
    try {
      g.location = { origin: 'https://preview.choir.news' };
      page('https://preview.choir.news/exact/');
      globalThis.fetch = (async (u: string, init: RequestInit) => {
        if (String(u) === 'https://preview.choir.news/auth/session') {
          previewHits += 1;
          return signedIn('user-preview')();
        }
        return origFetch(u, init);
      }) as never;
      expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-preview', email: EMAIL });
      expect(previewHits).toBe(1);
    } finally {
      if (origLoc === undefined) delete g.location;
      else g.location = origLoc;
      page('https://choir.news/exact/');
      globalThis.fetch = origFetch;
    }
  });
  test('C13f stale signed-out probe resolving after session boundary preserves newly discovered computer', async () => {
    resetSeam(); setWebSessionClockForTest(() => nowMs); bindNative(noKey); calls = [];
    let releaseStale!: (r: Response) => void;
    session = () => new Promise<Response>((r) => { releaseStale = r; }) as unknown as Response;
    const staleP = probeWebSession();
    await new Promise((r) => setTimeout(r, 10));
    const w = openWebSignIn('a@b.example', () => true);
    w.answered();
    w.close();
    session = signedIn('user-a');
    await authedJSON('/api/x');
    expect(count('/api/compute/status')).toBe(1);
    releaseStale(signedOut());
    await staleP;
    calls = [];
    advance(2500);
    await authedJSON('/api/x');
    expect(count('/api/compute/status')).toBe(0);
  });
  test('C13g origin switch while cache is null invalidates in-flight old-origin probe', async () => {
    resetSeam(); setWebSessionClockForTest(() => nowMs); bindNative(noKey); calls = [];
    let releaseOld!: (r: Response) => void;
    session = () => new Promise<Response>((r) => { releaseOld = r; }) as unknown as Response;
    const oldP = probeWebSession();
    await new Promise((r) => setTimeout(r, 10));
    const g = globalThis as { location?: unknown };
    const origLoc = g.location;
    const origFetch = globalThis.fetch;
    try {
      g.location = { origin: 'https://preview.choir.news' };
      page('https://preview.choir.news/exact/');
      globalThis.fetch = (async (u: string, init: RequestInit) => {
        if (String(u) === 'https://preview.choir.news/auth/session') return signedIn('user-preview')();
        return origFetch(u, init);
      }) as never;
      expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-preview', email: EMAIL });
      releaseOld(signedIn('user-a')());
      await oldP;
      expect(webAccountChanges()).toBe(0);
      let hits = 0;
      globalThis.fetch = (async (u: string, init: RequestInit) => {
        if (String(u) === 'https://preview.choir.news/auth/session') { hits += 1; return signedIn('user-preview')(); }
        return origFetch(u, init);
      }) as never;
      expect(await probeWebSession()).toEqual({ authenticated: true, userId: 'user-preview', email: EMAIL });
      expect(hits).toBe(0);
    } finally {
      if (origLoc === undefined) delete g.location;
      else g.location = origLoc;
      page('https://choir.news/exact/');
      globalThis.fetch = origFetch;
    }
  });
  test('C13h same-object adoptNative going usable -> unavailable -> usable invalidates cookie cache', async () => {
    resetSeam(); setWebSessionClockForTest(() => nowMs); calls = []; session = signedOut;
    const handle = { available: true, later: async (r: { op: string }) => (r.op === 'keystate' ? { state: 'absent' } : { found: false }) };
    adoptNative(handle as never, 'test-up');
    await probeWebSession();
    expect(count('/auth/session')).toBe(1);
    handle.available = false;
    adoptNative(handle as never, 'test-down');
    handle.available = true;
    adoptNative(handle as never, 'test-back');
    await probeWebSession();
    expect(count('/auth/session')).toBe(2);
  });
});

const seedA = () => memFs({ [VOICE_CHOICE_FILE]: 'x', 'app:/data/takes.json': '[]' });
const settle = (m: ReturnType<typeof memFs>) => settleAccount(m.storage, undefined, { signOut: async () => false, wipe: async () => false });

describe('sign-out', () => {
  test('C10 logout with the cookie, then the wipes, with no native module', async () => {
    const m = seedA();
    await authedJSON('/api/x'); calls = [];
    const gen = accountGeneration();
    route = (path) => { if (path === '/auth/logout') { session = signedOut; ended = true; } return json({ authenticated: false }); };
    const r = await accountSignOut(m.storage, undefined, undefined, { platform: 'web' });
    expect(r).toMatchObject({ done: true, failed: '', message: '' });
    const logout = calls.find((c) => c.url === `${ORIGIN}/auth/logout`)!;
    expect(logout.init.method).toBe('POST');
    expect(logout.init.credentials).toBe('include');
    expect(headers(logout).Authorization).toBeUndefined();
    expect(accountGeneration()).toBeGreaterThan(gen);
    for (const p of [VOICE_CHOICE_FILE, 'app:/data/takes.json', PENDING_FILE, STAMP_FILE]) expect(m.files.has(p)).toBe(false);
    expect(await accountId()).toBeNull();
  });
  test('C10b a logout that did not happen wipes nothing and says so', async () => {
    for (const fail of [() => json({}, 500), () => { throw new Error('offline'); }]) {
      const m = seedA();
      route = fail as () => Response;
      const r = await accountSignOut(m.storage, undefined, undefined, { platform: 'web' });
      expect(r.done).toBe(false); expect(r.message).toContain('did not finish');
      expect(m.files.has(VOICE_CHOICE_FILE)).toBe(true);
      // the next launch decides by the session: still signed in, so the marker goes and nothing is wiped
      resetSettled(); route = () => json({});
      await settle(m);
      expect(m.files.has(PENDING_FILE)).toBe(false); expect(m.files.has(VOICE_CHOICE_FILE)).toBe(true);
    }
  });
});

describe('another account, no answer, an ended session', () => {
  test('C11 launch: adopt, keep, wipe for another account; no native failure', async () => {
    const m = seedA();
    expect(await settle(m)).toEqual({ action: 'adopt', failed: [] });
    resetSeam(); bindNative(noKey); resetSettled();
    expect(await settle(m)).toEqual({ action: 'nothing', failed: [] });
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(true);
    resetSeam(); bindNative(noKey); resetSettled(); session = signedIn('user-b');
    expect(await settle(m)).toEqual({ action: 'account-change', failed: [] });
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(false);
    expect(m.files.has(STAMP_FILE)).toBe(true);
  });
  test('C11b a transient answer never wipes and is asked again', async () => {
    const m = seedA();
    await settle(m); resetSettled(); advance(2001); session = () => json({}, 503);
    expect(await settle(m)).toEqual({ action: 'nothing', failed: [] });
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(true);
    expect(accountSettled()).toBe(false);
  });
  test('C11c an ended session finishes as a sign-out', async () => {
    const m = seedA();
    await settle(m); resetSettled(); advance(2001); session = signedOut;
    expect(await settle(m)).toEqual({ action: 'finish', failed: [] });
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(false); expect(m.files.has(STAMP_FILE)).toBe(false);
  });
  test('C11d another account signing in mid-run unsettles the launch and drops the computer', async () => {
    const m = seedA();
    await authedJSON('/api/x');
    await settle(m);
    expect(accountSettled()).toBe(true);
    const gen = accountGeneration();
    advance(2001); session = signedIn('user-b');
    await choirAuthState();
    expect(accountGeneration()).toBeGreaterThan(gen);
    expect(accountSettled()).toBe(false);
    expect(await accountId()).toBeNull();
    expect((await settle(m)).action).toBe('account-change');
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(false);
  });
  test('C12 nothing about the person is written or logged', async () => {
    const m = seedA();
    await settle(m); await authedJSON('/api/x');
    for (const secret of [EMAIL, 'user-a', KEY]) {
      expect(m.text()).not.toContain(secret);
      expect(logged.join('\n')).not.toContain(secret);
    }
    bindStore(null);
  });
});

describe('signed-out cookie boot', () => {
  test('C14 signed-out cookie send never fires /api/compute/status or the route', async () => {
    session = signedOut;
    const e = await authedJSON('/api/x').catch((x) => x);
    expect(e).toBeInstanceOf(SignedOutError);
    expect(e.reason).toBe('refused');
    expect(paths()).toEqual(['/auth/session']);
    expect(count('/api/compute/status')).toBe(0);
    expect(count('/api/x')).toBe(0);
    // Boot-like repeated account reads share the one session probe.
    await keyState(); await keyState(); await probeWebSession(); await keyState();
    expect(count('/auth/session')).toBe(1);
    expect(count('/api/compute/status')).toBe(0);
  });
  test('C14b transient cookie session throws unknown, fires no route, never caches and never wipes', async () => {
    const m = seedA();
    session = () => json({}, 503);
    const e = await authedJSON('/api/x').catch((x) => x);
    expect(e).toBeInstanceOf(SignedOutError);
    expect(e.reason).toBe('unknown');
    expect(paths()).toEqual(['/auth/session']);
    expect(count('/api/compute/status')).toBe(0);
    // Transient is not cached: the next read asks again.
    const t = await authedJSON('/api/x').catch((x) => x);
    expect(t).toBeInstanceOf(SignedOutError); expect(t.reason).toBe('unknown');
    expect(count('/auth/session')).toBe(2);
    // A transient session read never wipes.
    resetSettled(); bindNative(noKey);
    expect(await settle(m)).toEqual({ action: 'nothing', failed: [] });
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(true);
  });
  test('C14c a 401 on an authenticated cookie request rotates cookies through a fresh probeWebSession(true)', async () => {
    let probes = 0;
    const answer = signedIn();
    session = () => { probes += 1; return answer(); };
    route = () => json({ error: 'expired' }, 401);
    const e = await authedJSON('/api/x').catch((x) => x);
    expect(e).toBeInstanceOf(SignedOutError);
    expect(probes).toBe(2);                          // precheck + fresh renewal probe, never served from cache
    expect(count('/api/x')).toBe(2);
  });
  test('C14d six concurrent 401s share one fresh renewal probe and all succeed on retry', async () => {
    await authedJSON('/api/x');
    calls = [];
    const seen = new Map<string, number>();
    let releaseRenew!: (r: Response) => void;
    const renewGate = new Promise<Response>((r) => { releaseRenew = r; });
    let renewals = 0;
    session = () => { renewals += 1; return renewGate as unknown as Response; };
    route = (path) => {
      const n = (seen.get(path) ?? 0) + 1;
      seen.set(path, n);
      return n === 1 ? json({ error: 'expired' }, 401) : json({ ok: path });
    };
    const pending = Promise.all(['/api/a', '/api/b', '/api/c', '/api/d', '/api/e', '/api/f'].map((p) => authedJSON(p)));
    // Wait a tick for all 6 initial 401s to arrive and enter probeWebSession(true).
    await new Promise((r) => setTimeout(r, 20));
    expect(renewals).toBe(1);
    releaseRenew(signedIn()());
    const out = await pending;
    expect(out.map((r) => r.body)).toEqual(['/api/a', '/api/b', '/api/c', '/api/d', '/api/e', '/api/f'].map((ok) => ({ ok })));
    expect(count('/auth/session')).toBe(1);
    expect(calls.filter((c) => c.url.startsWith(`${ORIGIN}/api/`)).length).toBe(12);
  });
  test('C14e late signed-out precheck after concurrent sign-in throws unknown without refusing', async () => {
    let release!: (r: Response) => void;
    session = () => new Promise<Response>((r) => { release = r; }) as unknown as Response;
    const seqBefore = refusalSequence();
    const p = authedJSON('/api/x').catch((x) => x);
    await new Promise((r) => setTimeout(r, 10));
    const w = openWebSignIn('a@b.example', () => true);
    w.close();
    release(signedOut());
    const e = await p;
    expect(e).toBeInstanceOf(SignedOutError);
    expect(e.reason).toBe('unknown');
    expect(rejectedDigest()).toBe('');
    expect(refusalSequence()).toBe(seqBefore);
  });
  test('C14f cross-tab account switch after TTL expiry is caught in precheck before sending old account request', async () => {
    await authedJSON('/api/x');
    calls = [];
    advance(2500);
    session = signedIn('user-b');
    const e = await authedJSON('/api/write', { method: 'POST', body: { a: 1 } }).catch((x) => x);
    expect(e).toBeInstanceOf(SignedOutError);
    expect(e.message).toBe('signed out while the request was in flight');
    expect(count('/auth/session')).toBe(1);
    expect(count('/api/write')).toBe(0);
    expect(count('/api/compute/status')).toBe(0);
    expect(accountGeneration()).toBeGreaterThan(0);
    expect(webAccountChanges()).toBe(1);
  });
  test('C14f2 boundary mid-precheck with stale authenticated answer throws unknown without sending', async () => {
    await authedJSON('/api/x');
    calls = [];
    advance(2500);
    let release!: (r: Response) => void;
    session = () => new Promise<Response>((r) => { release = r; }) as unknown as Response;
    const p = authedJSON('/api/write', { method: 'POST', body: { a: 1 } }).catch((x) => x);
    await new Promise((r) => setTimeout(r, 10));
    const w = openWebSignIn('a@b.example', () => true);
    w.close();
    release(signedIn('user-b')());
    const e = await p;
    expect(e).toBeInstanceOf(SignedOutError);
    expect(e.reason).toBe('unknown');
    expect(count('/api/write')).toBe(0);
  });
  test('C14g transient /auth/session after TTL fails closed without wiping or sending, recovers on 200, and restores refusal after 401 signed-out', async () => {
    await authedJSON('/api/x');
    expect(count('/auth/session')).toBe(1);
    // Past WEB_SESSION_CACHE_MS, 429 and 503 on /auth/session fail closed with unknown, send 0 /api/x, and never wipe.
    calls = [];
    session = () => json({}, 429);
    advance(2500);
    const e429 = await authedJSON('/api/x').catch((x) => x);
    expect(e429).toBeInstanceOf(SignedOutError);
    expect(e429.reason).toBe('unknown');
    expect(count('/api/x')).toBe(0);
    expect(rejectedDigest()).toBe('');
    calls = [];
    session = () => json({}, 503);
    advance(2500);
    const e503 = await authedJSON('/api/x').catch((x) => x);
    expect(e503).toBeInstanceOf(SignedOutError);
    expect(e503.reason).toBe('unknown');
    expect(count('/api/x')).toBe(0);
    expect(rejectedDigest()).toBe('');
    // Recovers immediately once /auth/session answers 200.
    calls = [];
    session = signedIn();
    expect((await authedJSON('/api/x')).body).toEqual({ ok: true });
    expect(count('/auth/session')).toBe(1);
    // Real 401 where /auth/session returns NO_SESSION restores refused and caches NO_SESSION for 2 s.
    calls = [];
    session = signedOut;
    route = () => json({ error: 'expired' }, 401);
    const e1 = await authedJSON('/api/x').catch((x) => x);
    expect(e1).toBeInstanceOf(SignedOutError);
    expect(count('/api/x')).toBe(1);
    expect(count('/auth/session')).toBe(1);
    calls = [];
    const e2 = await authedJSON('/api/x').catch((x) => x);
    expect(e2).toBeInstanceOf(SignedOutError);
    expect(e2.reason).toBe('refused');
    expect(count('/api/x')).toBe(0);
    expect(count('/auth/session')).toBe(0); // served from cached NO_SESSION within 2 s
  });
  test('C14h late signed-out 401 renewal after concurrent sign-in throws unknown without refusing', async () => {
    await authedJSON('/api/x');
    calls = [];
    let release!: (r: Response) => void;
    session = () => new Promise<Response>((r) => { release = r; }) as unknown as Response;
    route = () => json({ error: 'expired' }, 401);
    const seqBefore = refusalSequence();
    const p = authedJSON('/api/x').catch((x) => x);
    await new Promise((r) => setTimeout(r, 20));
    const w = openWebSignIn('a@b.example', () => true);
    w.close();
    release(signedOut());
    const e = await p;
    expect(e).toBeInstanceOf(SignedOutError);
    expect(e.reason).toBe('unknown');
    expect(rejectedDigest()).toBe('');
    expect(refusalSequence()).toBe(seqBefore);
  });
  test('C14i cross-tab account switch during /auth/session 503 fails closed with zero X-Choir-Computer bleed', async () => {
    await authedJSON('/api/x');
    calls = [];
    advance(2500);
    session = () => json({}, 503);
    const e = await authedJSON('/api/write', { method: 'POST', body: { a: 1 } }).catch((x) => x);
    expect(e).toBeInstanceOf(SignedOutError);
    expect(e.reason).toBe('unknown');
    expect(paths()).toEqual(['/auth/session']);
    expect(count('/api/write')).toBe(0);
    expect(rejectedDigest()).toBe('');
  });
  test('C14j concurrent 401 renewal does not abort unrelated precheck, and stale pre-401 NO_SESSION throws unknown without refusing', async () => {
    // Subcase 1: Request B precheck returns authenticated while Request A triggers a fresh 401 renewal -> both succeed.
    await authedJSON('/api/x');
    calls = [];
    advance(2500);
    let releaseB!: (r: Response) => void;
    let sessionCall = 0;
    let bHit = 0;
    session = () => {
      sessionCall += 1;
      if (sessionCall === 1) return new Promise<Response>((r) => { releaseB = r; }) as unknown as Response;
      return signedIn('user-a')();
    };
    route = (path) => {
      if (path === '/api/a') {
        bHit += 1;
        return bHit === 1 ? json({ error: 'expired' }, 401) : json({ ok: 'a' });
      }
      return json({ ok: 'b' });
    };
    const pB = authedJSON('/api/b');
    await new Promise((r) => setTimeout(r, 10));
    // Trigger A using the cached authenticated path first? Use an independent fresh 401 directly via cache warm:
    // B is waiting on sessionCall 1; simulate A's 401 firing probeWebSession(true) concurrently.
    const aRenew = probeWebSession(true);
    releaseB(signedIn('user-a')());
    expect(await aRenew).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    expect((await pB).body).toEqual({ ok: 'b' });
    expect(count('/api/b')).toBe(1);
    // Subcase 2: B's pre-renewal probe resolves NO_SESSION after probeWebSession(true) bumped webCacheEpoch -> throws unknown, no refusal.
    resetSeam(); setWebSessionClockForTest(() => nowMs); bindNative(noKey); calls = [];
    await authedJSON('/api/x');
    calls = [];
    advance(2500);
    let releaseStaleOut!: (r: Response) => void;
    let n2 = 0;
    session = () => {
      n2 += 1;
      if (n2 === 1) return new Promise<Response>((r) => { releaseStaleOut = r; }) as unknown as Response;
      return signedIn('user-a')();
    };
    const seqBefore = refusalSequence();
    const pB2 = authedJSON('/api/write', { method: 'POST', body: { a: 1 } }).catch((x) => x);
    await new Promise((r) => setTimeout(r, 10));
    const renew2 = probeWebSession(true);
    releaseStaleOut(signedOut());
    expect(await renew2).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
    const eB2 = await pB2;
    expect(eB2).toBeInstanceOf(SignedOutError);
    expect(eB2.reason).toBe('unknown');
    expect(count('/api/write')).toBe(0);
    expect(rejectedDigest()).toBe('');
    expect(refusalSequence()).toBe(seqBefore);
  });
});
