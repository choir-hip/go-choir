// Shows, the YouTube half: the list of recently opened videos (`app:/data/shows-youtube-recents.json`), the answers the video page and the YouTube tab read, and the paste field's answer.
// Shared Exact code. A link the person pastes or opens is parsed here (shows-youtube-model.ts) and shown in YouTube's own player; what is kept is the video id and its start second, nothing YouTube sent.
// Slice 2 (flat Shows) adds the Latest and Search reads, the smart bar's answer (`youtubeSubmit`), the local channel filter and the pure recommendations; a list is a page of its own (`youtube:list/<id>`).
// Slice 1c adds the live account: the signed-in routes /api/platform/youtube/* (internal/proxy/youtube.go) for the connection's status, connecting, disconnecting, the subscriptions, the playlists and a
// playlist's videos. The Google grant lives only on the server: the phone holds no Google token, writes no file for it and keeps nothing YouTube sent beyond this process's memory, which every
// sign-out, account change and disconnect empties (the server deletes its own copy at 30 days). The only secret held, in memory and for a few minutes, is the session binding the server hands the starting client.
//
// Ways this can fail, and what each does:
//  1. The file missing or damaged: an empty list, never a crash; a stranger's field is dropped; a repeat is one row; 50 at most.
//  2. A write that began before a sign-out: refused, and a file that lands after it is removed again (api.ts writeCurrent). The list in memory is the account's: another generation reads the file again.
//  3. Opening the video that is already first, at the same start, writes nothing.
//  4. A bad address or a bad pasted link: a plain sentence, nothing recorded, nothing opened.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, authedJSON, HTTPError, isSignedOut, unreadableWords, writeCurrent } from './api.ts';
import {
  isShowsHome, noteRecent, decodeRecents, embedUrl, parseYouTubeAddress, parseYouTubeListAddress, parseYouTubeUrl, startLabel, watchUrl, youtubeAddress, type Recent,
  YT_BASE, authorizeOk, connectErrorMessage, dateOf, decodeLatest, decodePlaylistItems, decodePlaylists, decodeSearch, decodeStatus, decodeSubscriptions, failureOf, handleFailure, readHandle, recommend,
  type YtFailure, type YtPage, type YtRow, type YtState,
} from './shows-youtube-model.ts';

export const RECENTS_FILE = 'app:/data/shows-youtube-recents.json';

const enc = new TextEncoder(), dec = new TextDecoder();

let recents: Recent[] | null = null;
let recentsGen = -1;                       // the account generation the list in memory was read under
let loading: Promise<Recent[]> | null = null;
let epoch = 0;                             // raised by a wipe: a read that began before it is the old account's and is dropped

export function forget(): void { epoch++; recents = null; recentsGen = -1; loading = null; forgetLive(); }

/** Sign-out: the list in memory and the file. Called by the sign-out wipe (account.ts). */
export async function wipe(storage: Storage | undefined): Promise<void> {
  forget();
  if (!storage) return;
  try { await storage.fs.rm(RECENTS_FILE); } catch { /* none */ }
}

function load(storage: Storage | undefined): Promise<Recent[]> {
  const g = accountGeneration();
  if (recents && recentsGen === g) return Promise.resolve(recents);
  if (loading) return loading;
  const mine = epoch;
  const p: Promise<Recent[]> = (async () => {
    let list: Recent[] = [];
    if (storage) { try { list = decodeRecents(JSON.parse(dec.decode(await storage.fs.readFile(RECENTS_FILE)))); } catch { /* none kept yet, or damaged: empty */ } }
    if (mine !== epoch || g !== accountGeneration()) return [];            // signed out while reading: the old account's file is not kept
    recents = list; recentsGen = g;
    return list;
  })().finally(() => { if (loading === p) loading = null; });
  loading = p;
  return p;
}

/** Opening a video: it goes first (once), and the file is written for the account that opened it. */
async function record(videoId: string, start: number, storage: Storage | undefined): Promise<void> {
  const g = accountGeneration(), mine = epoch;
  const list = await load(storage);
  if (g !== accountGeneration() || mine !== epoch) return;
  if (list[0]?.id === videoId && list[0].start === start) return;
  recents = noteRecent(list, { id: videoId, start, at: (list[0]?.at ?? 0) + 1 });
  recentsGen = g;
  await writeCurrent(g, storage, RECENTS_FILE, enc.encode(JSON.stringify({ items: recents })));
}

// ---- what the pages read

export type RecentRow = { videoId: string; startSec: number; address: string; title: string; detail: string; watchUrl: string };
export type RecentsView = { rows: RecentRow[] };
export type RecentsArgs = { address: string; tab: string; tick: number };

/** The recently opened videos, for the Latest and YouTube tabs of the Shows home; nothing is read for any other page or tab. */
export async function youtubeRecents(a: RecentsArgs, storage: Storage | undefined): Promise<RecentsView> {
  if (!isShowsHome(a.address) || (a.tab !== 'latest' && a.tab !== 'youtube')) return { rows: [] };
  const list = await load(storage);
  return {
    rows: list.map((r) => ({
      videoId: r.id, startSec: r.start, address: youtubeAddress(r.id, r.start), title: `youtu.be/${r.id}`,
      detail: r.start > 0 ? `Opened from a link you pasted · from ${startLabel(r.start)}` : 'Opened from a link you pasted',
      watchUrl: watchUrl(r.id, r.start) ?? '',
    })),
  };
}

export type VideoView = { status: string; message: string; videoId: string; startSec: number; startLabel: string; embedUrl: string; watchUrl: string };
const noVideo = (status: string, message = ''): VideoView => ({ status, message, videoId: '', startSec: 0, startLabel: '', embedUrl: '', watchUrl: '' });

/** The page `youtube:video/<id>[@<sec>]`: the official player's address and the link to the same second on YouTube. Opening it is what puts the video in the recent list. */
export async function youtubeVideo(a: { address: string; tick: number }, storage: Storage | undefined): Promise<VideoView> {
  if (typeof a.address !== 'string' || !a.address.startsWith('youtube:') || parseYouTubeListAddress(a.address) !== null) return noVideo('');      // a list page (youtube:list/<id>) is not a video page
  const p = parseYouTubeAddress(a.address);
  if (!p) return noVideo('invalid', 'This YouTube link is not one the app can open. Paste a youtube.com or youtu.be video link on the Shows page.');
  const embed = embedUrl(p.videoId, p.startSec), watch = watchUrl(p.videoId, p.startSec);
  if (!embed || !watch) return noVideo('invalid', 'This YouTube link is not one the app can open.');
  const v: VideoView = { status: 'ready', message: '', videoId: p.videoId, startSec: p.startSec, startLabel: p.startSec > 0 ? startLabel(p.startSec) : '', embedUrl: embed, watchUrl: watch };
  await record(p.videoId, p.startSec, storage);
  return v;
}

export type LinkAck = { status: string; message: string; open: string; openTitle: string };

/** The paste field's Open: the page to open for a pasted link, or a plain sentence. Nothing is fetched. */
export async function youtubeOpenLink(text: string): Promise<LinkAck> {
  const raw = typeof text === 'string' ? text.trim() : '';
  if (raw === '') return { status: 'error', message: 'Paste a YouTube link to watch it here.', open: '', openTitle: '' };
  const p = parseYouTubeUrl(raw);
  if (!p) return { status: 'error', message: 'That is not a YouTube video link. Paste a youtube.com or youtu.be link to a video, a Short or a live stream.', open: '', openTitle: '' };
  return { status: 'ok', message: '', open: youtubeAddress(p.videoId, p.startSec), openTitle: 'YouTube video' };
}

/** What the one bar on the YouTube tab answers: `link` (open this page), `search` (ask YouTube for this text, on an explicit submit only) or `error` (a sentence). Deciding is local; nothing is asked here. */
export type SubmitAck = { status: string; message: string; open: string; openTitle: string; search: string };
export const SEARCH_MAX = 200;
export async function youtubeSubmit(text: string): Promise<SubmitAck> {
  const raw = typeof text === 'string' ? text.trim() : '';
  if (raw === '') return { status: 'error', message: 'Paste a YouTube link, or type what to search for.', open: '', openTitle: '', search: '' };
  const p = parseYouTubeUrl(raw);
  if (p) return { status: 'link', message: '', open: youtubeAddress(p.videoId, p.startSec), openTitle: 'YouTube video', search: '' };
  return { status: 'search', message: '', open: '', openTitle: '', search: raw.slice(0, SEARCH_MAX) };
}

// ---- the live account (Slice 1c)
//
// Ways this can fail, and what each does:
//  L1. The server is not configured (status answers configured:false, the other routes 503 not_configured): "not set up", no login is faked.
//  L2. A sign-in that cannot hold a Google grant (the proxy answers 403 "a signed-in session is required" to a key): said plainly, nothing is connected.
//  L3. The grant ended (401 youtube_revoked, youtube_expired): the state says so and offers Connect again; the server has already deleted its copy.
//  L4. Quota (429 youtube_quota) or Google unreachable (502): a sentence; when the server has a saved copy it answers it marked stale, and the page says so.
//  L5. A sign-out or another account while a call is in flight: the answer is dropped, never shown to the next account.
//  L6. Disconnect: the memory is emptied first, then the server revokes and deletes; a failed call leaves the person told, and nothing of the account in memory.
//  L7. The connection link: only the paste field or a return address with `youtube_connect=` holds the handle; it is useless without this process's session binding, which a restart loses.

const SIGNED_OUT = 'Sign in to connect YouTube.';

/** What the Shows page reads about the connection. */
export type YtStatusView = { owner: string; state: YtState; message: string; channelTitle: string; connectedAt: string; expiresAt: string; pendingTitle: string };
const noStatus = (state: YtState, message = ''): YtStatusView => ({ owner: '', state, message, channelTitle: '', connectedAt: '', expiresAt: '', pendingTitle: '' });

type Pending = { handle: string; binding: string; channelId: string; channelTitle: string };
let started: { binding: string; gen: number } | null = null;     // the session binding of a connect begun here (memory only)
let pending: Pending | null = null;                               // a channel inspected and waiting for the person's yes
let ended: '' | 'revoked' | 'expired' = '';                       // why the last grant ended, read from a refusal (the server's status cannot tell)
type Cache = { gen: number; tick: number; pages: YtPage[]; next: string; stale: boolean };
const caches = new Map<string, Cache>();
const inflight = new Map<string, Promise<unknown>>();

/** Memory only: every cached answer, the binding and the pending channel. Called by `forget` (sign-out wipe) and by Disconnect. */
function forgetLive(): void { started = null; pending = null; ended = ''; caches.clear(); inflight.clear(); }

type Called = { ok: true; owner: string; body: Record<string, unknown> } | { ok: false; fail: YtFailure; dropped: boolean };

async function call(route: string, opts: { owner?: string; method?: 'GET' | 'POST'; query?: Record<string, string>; body?: unknown } = {}): Promise<Called> {
  const g = accountGeneration(), mine = epoch;
  try {
    const r = await authedJSON(YT_BASE + route, { method: opts.method ?? 'GET', query: opts.query, body: opts.body, headers: opts.owner ? { 'X-Choir-Expected-Owner': opts.owner } : undefined });
    if (g !== accountGeneration() || mine !== epoch) return { ok: false, fail: { state: 'signed_out', message: SIGNED_OUT, code: '' }, dropped: true };
    const b = r.body;
    if (typeof b !== 'object' || b === null || Array.isArray(b)) return { ok: false, fail: failureOf(0, 'bad', false), dropped: false };
    return { ok: true, owner: r.youtubeOwner ?? '', body: b as Record<string, unknown> };
  } catch (e) {
    const dropped = g !== accountGeneration() || mine !== epoch;
    if (isSignedOut(e)) {
      const unreadable = unreadableWords(e);
      if (unreadable) return { ok: false, fail: { state: 'unavailable', message: unreadable, code: '' }, dropped };
      return { ok: false, fail: failureOf(401, '', true), dropped };
    }
    if (e instanceof HTTPError) return { ok: false, fail: failureOf(e.status, e.message), dropped };
    return { ok: false, fail: failureOf(0, ''), dropped };
  }
}

const noteEnded = (f: YtFailure): void => { if (f.state === 'revoked' || f.state === 'expired') { ended = f.state; caches.clear(); } };

const onLiveTab = (a: { address: string; tab: string }, tabs: string[]): boolean => isShowsHome(a.address) && tabs.includes(a.tab);
/** A list page (`youtube:list/<id>`) reads the account on any tab: the page is its own. */
const onListPage = (a: { address: string }): boolean => parseYouTubeListAddress(a.address) !== null;

/** The connection, for the Latest, YouTube, Playlists and Subscriptions tabs and the list pages: one GET status. */
export async function youtubeStatus(a: { address: string; tab: string; tick: number }): Promise<YtStatusView> {
  if (!onLiveTab(a, ['latest', 'youtube', 'playlists', 'subscriptions']) && !onListPage(a)) return noStatus('idle');
  const pendingTitle = pending?.channelTitle ?? '';
  const c = await call('status');
  if (!c.ok) {
    if (c.dropped) return noStatus('idle');
    noteEnded(c.fail);
    return { ...noStatus(c.fail.state === 'quota' || c.fail.state === 'not_found' ? 'error' : c.fail.state, c.fail.message), pendingTitle };
  }
  const st = decodeStatus(c.body);
  if (!st) return { ...noStatus('error', 'YouTube did not answer as expected. Try again in a moment.'), pendingTitle };
  if (!st.configured) { forgetLive(); return noStatus('not_configured', failureOf(503, 'not_configured').message); }
  if (st.connected) {
    ended = '';
    return { owner: c.owner, state: 'connected', message: '', channelTitle: st.channelTitle, connectedAt: dateOf(st.connectedAt), expiresAt: dateOf(st.expiresAt), pendingTitle: '' };
  }
  caches.clear();
  if (ended === 'revoked' || ended === 'expired') return { ...noStatus(ended, failureOf(401, ended === 'revoked' ? 'youtube_revoked' : 'youtube_expired').message), pendingTitle };
  return { ...noStatus('disconnected', 'YouTube is not connected. Connect it to see your subscriptions and playlists here. Choir only reads; it never changes anything on YouTube.'), pendingTitle };
}

// ---- the lists

/** What a list shows. status: idle (not for this page or not connected), ready, empty, or the failure's state. */
export type YtListView = { status: string; message: string; rows: YtRow[]; more: boolean; stale: boolean };
const idleList: YtListView = { status: 'idle', message: '', rows: [], more: false, stale: false };
const failList = (f: YtFailure): YtListView => ({ status: f.state, message: f.message, rows: [], more: false, stale: false });

async function paged(kind: string, id: string, route: string, query: Record<string, string>, decode: (raw: unknown) => YtPage | null, tick: number, wanted: number): Promise<YtListView> {
  const g = accountGeneration();
  const key = `${kind}|${id}`;
  const want = Math.max(1, Math.min(Math.floor(wanted) || 1, 20));
  const flight = `${key}|${tick}|${want}|${g}`;
  const running = inflight.get(flight);
  if (running) return running as Promise<YtListView>;
  const p = (async (): Promise<YtListView> => {
    let c = caches.get(key);
    if (!c || c.gen !== g || c.tick !== tick) { c = { gen: g, tick, pages: [], next: '', stale: false }; caches.set(key, c); }
    while (c.pages.length < want && (c.pages.length === 0 || c.next !== '')) {
      const r = await call(route, { query: c.next === '' ? query : { ...query, page_token: c.next } });
      if (!r.ok) {
        if (r.dropped) return idleList;
        noteEnded(r.fail);
        if (c.pages.length > 0 && (r.fail.state === 'quota' || r.fail.state === 'unavailable')) break;      // the pages already read stay
        return failList(r.fail);
      }
      const page = decode(r.body);
      if (!page) return failList(failureOf(0, ''));
      c.pages.push(page); c.next = page.next; c.stale = c.stale || page.stale;
    }
    const seen = new Set<string>();
    const out = c.pages.flatMap((x) => x.rows).filter((x) => (seen.has(x.key) ? false : (seen.add(x.key), true)));
    return { status: out.length === 0 ? 'empty' : 'ready', message: '', rows: out, more: c.next !== '', stale: c.stale };
  })().finally(() => { if (inflight.get(flight) === p) inflight.delete(flight); });
  inflight.set(flight, p);
  return p;
}

export type ListArgs = { address: string; tab: string; connected: boolean; tick: number; pages: number };

/** The channels the person subscribes to (read-only), on the Subscriptions tab while connected. `filter` narrows the rows already read (a local, instant filter: nothing is asked of YouTube for it). */
export async function youtubeSubscriptions(a: ListArgs & { filter?: string }): Promise<YtListView> {
  if (!onLiveTab(a, ['subscriptions']) || !a.connected) return idleList;
  const v = await paged('subscriptions', '', 'subscriptions', {}, decodeSubscriptions, a.tick, a.pages);
  const f = typeof a.filter === 'string' ? a.filter.trim().toLowerCase() : '';
  if (f === '' || v.status !== 'ready') return v;
  const rows = v.rows.filter((r) => r.title.toLowerCase().includes(f));
  return { ...v, rows, status: rows.length === 0 ? 'empty' : 'ready' };
}
/** The person's playlists, on the Playlists tab while connected (and on the YouTube tab, whose pinned Liked videos row is the first of them). */
export function youtubePlaylists(a: ListArgs): Promise<YtListView> {
  if (!onLiveTab(a, ['playlists', 'youtube']) || !a.connected) return Promise.resolve(idleList);
  return paged('playlists', '', 'playlists', {}, decodePlaylists, a.tick, a.pages);
}
/** The videos of a playlist (Liked videos is `LL`) or of a channel's uploads, on its own page `youtube:list/<id>` (the id in the address is the list asked for). */
export function youtubePlaylistItems(a: ListArgs & { playlist: string }): Promise<YtListView> {
  const id = parseYouTubeListAddress(a.address) ?? a.playlist;
  if ((!onListPage(a) && !onLiveTab(a, ['playlists', 'subscriptions'])) || !a.connected || !/^[A-Za-z0-9_-]{2,64}$/.test(id)) return Promise.resolve(idleList);
  return paged('items', id, 'playlist-items', { playlist_id: id }, decodePlaylistItems, a.tick, a.pages);
}

/** The newest videos of the channels subscribed to, for the Latest and YouTube tabs while connected. One list serves both tabs. `refresh` is the listener's own Refresh (the server then asks YouTube again); otherwise the server's saved copy answers. */
export function youtubeLatest(a: { address: string; tab: string; connected: boolean; tick: number; refresh: boolean }): Promise<YtListView> {
  if (!onLiveTab(a, ['latest', 'youtube']) || !a.connected) return Promise.resolve(idleList);
  return paged('latest', '', 'latest', a.refresh ? { refresh: '1' } : {}, decodeLatest, a.tick, 1);
}

/** Search, for a SUBMITTED query only (the bar's Go or Enter: never as the listener types, so the daily quota is not spent on half a word). Pages by the server's own token. */
export function youtubeSearch(a: { address: string; tab: string; connected: boolean; query: string; tick: number; pages: number }): Promise<YtListView> {
  const q = typeof a.query === 'string' ? a.query.trim().slice(0, SEARCH_MAX) : '';
  if (!onLiveTab(a, ['youtube']) || !a.connected || q === '') return Promise.resolve(idleList);
  return paged('search', q, 'search', { q }, decodeSearch, a.tick, a.pages);
}

/** Recommended from your subscriptions: the latest rows already read, ranked by what is queued and on air (`topics`) and by recency. Pure: no call is made. */
export async function youtubeRecommended(latest: { status?: string; message?: string; rows?: YtRow[]; stale?: boolean }, topics: string): Promise<YtListView> {
  const rows = Array.isArray(latest?.rows) ? recommend(latest.rows, [typeof topics === 'string' ? topics : ''], 8) : [];
  if (rows.length === 0) return { status: latest?.status === 'ready' ? 'empty' : (latest?.status ?? 'idle'), message: latest?.message ?? '', rows: [], more: false, stale: false };
  return { status: 'ready', message: '', rows, more: false, stale: latest.stale === true };
}

// ---- connecting and disconnecting

/** What a connect, confirm or disconnect answers: a sentence, and an address to open outside the app (Google's consent screen) when there is one. */
export type YtAck = { status: string; message: string; openUrl: string };
const ack = (status: string, message = '', openUrl = ''): YtAck => ({ status, message, openUrl });
const TRY_AGAIN = 'YouTube could not be connected just now. Try again in a moment.';

type AuthSession = (url: string, options: { callback: string; state: string }) => Promise<string>;

/** Exact checks the callback and its state. Only the server can redeem the separate binding. */
export async function youtubeConnect(authSession: AuthSession | undefined = typeof openAuthSession === 'function' ? openAuthSession : undefined): Promise<YtAck> {
  const g = accountGeneration(), mine = epoch;
  const state = crypto.randomUUID();
  const stale = () => g !== accountGeneration() || mine !== epoch;
  let r = await call('connect/start', { method: 'POST', body: { return_target: 'app', client_state: state } });
  if (stale()) return ack('');
  if (!r.ok && r.fail.code === 'youtube_bad_return_target') {
    authSession = undefined;
    r = await call('connect/start', { method: 'POST', body: { return_target: 'web' } });
  }
  if (!r.ok) return r.dropped ? ack('') : ack('error', ['session_required', 'not_configured', 'signed_out'].includes(r.fail.state) ? r.fail.message : TRY_AGAIN);
  const url = r.body.authorize_url, binding = r.body.session_binding;
  if (!authorizeOk(url) || typeof binding !== 'string' || !/^[A-Za-z0-9._~\/-]{1,128}$/.test(binding)) return ack('error', TRY_AGAIN);
  if (stale()) return ack('');
  const attempt = { binding, gen: g };
  started = attempt; pending = null;
  if (authSession) {
    let back: string | undefined;
    try {
      back = await authSession(url, { callback: 'https://choir.news/app/shows', state });
    } catch (error) {
      if (stale() || started !== attempt) return ack('');
      const failure = error as { status?: number; code?: string } | null;
      if (failure?.status !== 501) {
        started = null;
        if (failure?.status === 499 || failure?.code === 'cancelled') return ack('cancelled', 'YouTube sign-in was cancelled.');
        return ack('error', 'The YouTube sign-in window could not finish. Tap Connect YouTube to try again.');
      }
    }
    if (stale() || started !== attempt) return ack('');
    if (back !== undefined) {
      const result = await youtubeHandle(back);
      if (started === attempt && result.status === 'error') started = null;
      return result;
    }
  }
  return ack('opened', "Google's page is open. When you come back, paste the address you landed on here, or tap Refresh.", url);
}

/** The connection link, pasted or arrived: asks which channel it would attach, and holds the answer for the person's yes. */
export async function youtubeHandle(text: string): Promise<YtAck> {
  const h = readHandle(text);
  if (h.error !== '') return ack('error', connectErrorMessage(h.error));
  if (h.handle === '') return ack('error', typeof text === 'string' && text.trim() === '' ? 'Paste the address you landed on after Google, or tap Connect YouTube.' : 'That is not a connection link. Paste the whole address you landed on after Google.');
  if (!started || started.gen !== accountGeneration()) return ack('error', 'This connection was not started on this device (or the app restarted). Tap Connect YouTube to start again.');
  const attempt = started, binding = attempt.binding;
  const r = await call('connect/inspect', { method: 'POST', body: { handle: h.handle, session_binding: binding } });
  if (started !== attempt) return ack('');
  if (!r.ok) { if (r.dropped) return ack(''); if (r.fail.code.startsWith('youtube_handle') || r.fail.code === 'youtube_bad_request') started = null; return ack('error', handleFailure(r.fail)); }
  const id = r.body.channel_id, title = r.body.channel_title;
  if (typeof id !== 'string' || id === '' || id.length > 128 || typeof title !== 'string') return ack('error', 'YouTube did not answer as expected. Tap Connect YouTube to start again.');
  pending = { handle: h.handle, binding, channelId: id, channelTitle: title.slice(0, 200) || 'your channel' };
  return ack('pending', `Connect ${pending.channelTitle}? Choir will only read your subscriptions and playlists.`);
}

/** The person's yes: attaches the inspected channel. */
export async function youtubeConfirm(): Promise<YtAck> {
  const p = pending;
  if (!p) return ack('error', 'There is nothing to confirm. Tap Connect YouTube to start.');
  const r = await call('connect/redeem', { method: 'POST', body: { handle: p.handle, session_binding: p.binding, confirm_channel_id: p.channelId } });
  pending = null;
  if (!r.ok) { if (r.dropped) return ack(''); started = null; return ack('error', handleFailure(r.fail)); }
  started = null; ended = ''; caches.clear();
  return ack('connected', `${p.channelTitle} is connected. Choir only reads; it never changes anything on YouTube.`);
}

/** Not this channel: the held handle is dropped (the server's copy expires by itself in minutes). */
export async function youtubeCancel(): Promise<YtAck> { pending = null; started = null; return ack('cancelled', 'Nothing was connected.'); }

/** Disconnect: the view is emptied first; the server then revokes at Google, deletes the grant and every saved copy. */
export async function youtubeDisconnect(owner = ''): Promise<YtAck> {
  forgetLive();
  const r = await call('disconnect', { owner, method: 'POST', body: {} });
  if (!r.ok) return r.dropped ? ack('') : ack('error', r.fail.state === 'disconnected' ? 'YouTube is not connected.' : `YouTube could not be disconnected just now. ${r.fail.message} Your YouTube lists were removed from this screen; tap Disconnect again.`);
  return ack('disconnected', 'YouTube is disconnected. Google was told to end the connection and Choir deleted what it had saved.');
}
