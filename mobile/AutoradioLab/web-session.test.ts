// Exact Web's browser cookie session (api.ts, account.ts, account-state.ts): a page on the API's own origin with no kept key is signed in by the
// HttpOnly `choir_access` cookie, as the web client is. Failure list, written before the code (each line has a test below):
//  C1 a host with no web page (phone, Bun) keeps its behaviour: no key is SignedOutError, nothing is sent, and no request carries `credentials`.
//  C2 a kept key on a web page is still the Bearer flow, with no `credentials`.
//  C3 cookie mode: `credentials: 'include'`, no Authorization; the computer comes from one /api/compute/status (also with the cookie), kept until the seam is reset.
//  C4 a page whose origin is not a valid http(s) page (file:, no page) falls back to choir.news and never sends the cookie;
//     a valid page origin (preview, localhost, an https page) is the API's own origin, so its cookie request stays same-origin.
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
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { accountId, authedJSON, bindNative, bindStore, resetSeam, resetSession, probeWebSession, keyState, rejectedDigest, accountGeneration, ORIGIN, HTTPError, SignedOutError } from './api.ts';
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
const headers = (c: Call) => c.init.headers as Record<string, string>;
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
  resetSeam(); resetSettled(); calls = []; logged = [];
  bindNative(noKey);
  page('https://choir.news/exact/');
  session = signedIn();
  ended = false;
  route = () => json({ ok: true });
  console.log = (...a: unknown[]) => { logged.push(a.join(' ')); };
  globalThis.fetch = (async (u: string, init: RequestInit) => {
    const c = { url: String(u), init }; calls.push(c);
    let path: string;
    try { const parsed = new URL(c.url); path = `${parsed.pathname}${parsed.search}`; } catch { path = c.url.replace(ORIGIN, ''); }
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
    expect(paths()).toEqual(['/api/compute/status', '/api/x?a=1', '/api/y']);
    for (const c of calls) {
      expect(c.init.credentials).toBe('include');
      expect(c.init.redirect).toBe('manual');
      expect(headers(c).Authorization).toBeUndefined();
    }
    expect(headers(calls[0])['X-Choir-Computer']).toBeUndefined();
    expect(headers(calls[2])['X-Choir-Computer']).toBe('c-web');
    expect(await accountId()).toMatch(/^[0-9a-f]{24}$/);
    resetSession();
    expect(await accountId()).toBeNull();
    calls = []; await authedJSON('/api/z');
    expect(paths()).toEqual(['/api/compute/status', '/api/z']);
  });
  test('C3b a host with no credential source at all still uses the cookie on the web', async () => {
    resetSeam();
    await authedJSON('/api/x');
    expect(calls.at(-1)!.init.credentials).toBe('include');
  });
  test('C4 a page with no valid web origin never sends the cookie; a valid page origin is the API origin', async () => {
    for (const href of ['file:///x', 'not a url', undefined]) {
      page(href);
      await expect(authedJSON('/api/x')).rejects.toBeInstanceOf(SignedOutError);
      expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    }
    expect(calls.length).toBe(0);
    for (const origin of ['https://preview.choir.news', 'http://localhost:4173']) {
      page(`${origin}/exact/`);
      calls = [];
      const session = await probeWebSession();
      expect(session).toEqual({ authenticated: true, userId: 'user-a', email: EMAIL });
      expect(calls[0].url.startsWith(`${origin}/auth/session`)).toBe(true);
      expect(calls[0].init.credentials).toBe('include');
    }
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
      session = s; expect(await probeWebSession()).toEqual({ authenticated: false, reason: 'none' });
    }
    const transient = [() => json({}, 429), () => json({}, 500), () => json({}, 503), () => new Response('', { status: 302 }), () => new Response('<html>', { status: 200 }),
      () => json({}), () => json({ authenticated: true }), () => { throw new Error('offline'); }];
    for (const s of transient) { session = s as () => Response; expect(await probeWebSession()).toEqual({ authenticated: false, transient: true }); }
  });
  test('C7 an expired access cookie is renewed once and the request asked again', async () => {
    let n = 0;
    route = () => (++n === 1 ? json({ error: 'expired' }, 401) : json({ ok: 2 }));
    expect((await authedJSON('/api/x')).body).toEqual({ ok: 2 });
    expect(paths()).toEqual(['/api/compute/status', '/api/x', '/auth/session', '/api/x']);
    expect(rejectedDigest()).toBe('');
  });
  test('C7b no session is refused; a renewal that could not be checked is unknown', async () => {
    route = () => json({ error: 'no' }, 401);
    session = signedOut;
    const e = await authedJSON('/api/x').catch((x) => x);
    expect(e).toBeInstanceOf(SignedOutError); expect(e.reason).toBe('refused'); expect(e.message).toBe('not signed in');
    expect(rejectedDigest()).not.toBe('');
    session = () => json({}, 503);
    const t = await authedJSON('/api/x').catch((x) => x);
    expect(t).toBeInstanceOf(SignedOutError); expect(t.reason).toBe('unknown');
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
    expect(paths()).not.toContain('/auth/session');
  });
  test('C8 403 stays HTTPError', async () => {
    route = () => json({ error: 'nope' }, 403);
    await expect(authedJSON('/api/x')).rejects.toBeInstanceOf(HTTPError);
    expect(paths()).not.toContain('/auth/session');
  });
});

describe('the account card', () => {
  test('C9 signed in, signed out, unknown', async () => {
    expect(await accountState('t', '', 'none', 'web')).toEqual({ state: 'signedIn', message: '', action: '' });
    expect(await choirAuthState()).toMatchObject({ signedIn: true, status: 'idle' });
    session = signedOut;
    expect(await accountState('t', '', 'none', 'web')).toMatchObject({ state: 'signedOut', action: 'signIn' });
    expect(await choirAuthState()).toMatchObject({ signedIn: false, status: 'idle' });
    session = () => json({}, 503);
    expect(await accountState('t', '', 'none', 'web')).toEqual({ state: 'unknown', message: '', action: '' });
    expect(await choirAuthState()).toMatchObject({ signedIn: false, status: 'unknown' });
    resetSeam(); session = signedIn();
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
    const { signInSessionRead } = await import('./api.ts');
    const results = await Promise.all([
      probeWebSession(), probeWebSession(), probeWebSession(), probeWebSession(), probeWebSession(),
    ]);
    expect(hits).toBe(1);
    for (const r of results) expect(r).toEqual({ authenticated: false, reason: 'none' });
    // After it settles, a new probe asks again (no stale cache).
    await probeWebSession();
    expect(hits).toBe(2);
    // signInSessionRead never reuses an in-flight probeWebSession.
    const slow = probeWebSession();
    const fresh = signInSessionRead();
    await Promise.all([slow, fresh]);
    expect(hits).toBe(4);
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
    await settle(m); resetSettled(); session = () => json({}, 503);
    expect(await settle(m)).toEqual({ action: 'nothing', failed: [] });
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(true);
    expect(accountSettled()).toBe(false);
  });
  test('C11c an ended session finishes as a sign-out', async () => {
    const m = seedA();
    await settle(m); resetSettled(); session = signedOut;
    expect(await settle(m)).toEqual({ action: 'finish', failed: [] });
    expect(m.files.has(VOICE_CHOICE_FILE)).toBe(false); expect(m.files.has(STAMP_FILE)).toBe(false);
  });
  test('C11d another account signing in mid-run unsettles the launch and drops the computer', async () => {
    const m = seedA();
    await authedJSON('/api/x');
    await settle(m);
    expect(accountSettled()).toBe(true);
    const gen = accountGeneration();
    session = signedIn('user-b');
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
