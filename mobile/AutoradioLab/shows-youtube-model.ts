// Shows and YouTube, the pure part: the addresses (`shows:` and `youtube:video/<id>[@<sec>]`), the strict reader of a pasted YouTube link, the two official player addresses built from a
// validated id, the five tabs, and the list of recently opened videos (newest first, one per video, at most 50). No file, no network, no clock: shows-youtube.ts keeps the file.
// Slice 2 (flat Shows) adds the list page address (`youtube:list/<id>`), the strict readers of the latest and search answers, and the pure ranking of recommendations.
// Shared Exact code on every host. Nothing here asks YouTube for anything: the page shows YouTube's own player and links to YouTube (App Store guideline 5.2.3: YouTube's player is shown whole,
// and none of its media is ever taken into the app's own audio or speech paths).

/** The one home of the Shows page. `podcasts:` (the old home: saved links, tests, the voice) resolves to it. */
export const SHOWS_HOME = 'shows:';
export const LEGACY_HOME = 'podcasts:';
export const canonicalShows = (address: string): string => (address === LEGACY_HOME ? SHOWS_HOME : address);
export const isShowsHome = (address: string): boolean => address === SHOWS_HOME || address === LEGACY_HOME;

export const SHOWS_TABS: { key: string; label: string }[] = [
  { key: 'latest', label: 'Latest' }, { key: 'podcasts', label: 'Podcasts' }, { key: 'youtube', label: 'YouTube' }, { key: 'playlists', label: 'Playlists' }, { key: 'subscriptions', label: 'Subscriptions' },
];

/** A video's start, whole seconds, held to a day: a pasted `t=99999999999` is a link that opens at the start of a day-long video's last hour, never a number the player is handed raw. */
export const MAX_START = 86400;
export const RECENTS_MAX = 50;
export const MAX_LINK = 2048;

const ID = /^[A-Za-z0-9_-]{11}$/;
export const isVideoId = (s: unknown): s is string => typeof s === 'string' && ID.test(s);

/** The exact hosts of YouTube's own sites. A host is compared whole, as written: a look-alike (youtube.com.evil.example, evilyoutube.com, a punycode or a lookalike letter) is not in the list. */
const HOSTS = new Set(['youtube.com', 'www.youtube.com', 'm.youtube.com', 'music.youtube.com', 'youtu.be']);

const clampStart = (n: number): number => (Number.isFinite(n) && n > 0 ? Math.min(Math.floor(n), MAX_START) : n === Infinity ? MAX_START : 0);

/** `95`, `95s`, `1m30s`, `1h2m3s`, `2m`: whole seconds. Anything else (a sign, a fraction, an exponent, a repeated unit, words) is no time, which is the start of the video. */
export function parseStart(raw: string | undefined): number {
  if (raw === undefined) return 0;
  if (/^\d+$/.test(raw)) return clampStart(Number(raw));
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(raw);
  if (!m || (m[1] === undefined && m[2] === undefined && m[3] === undefined)) return 0;
  return clampStart(Number(m[1] ?? 0) * 3600 + Number(m[2] ?? 0) * 60 + Number(m[3] ?? 0));
}

/** The official player's address for a validated id: YouTube's own embed, inline, with its controls and full screen, playing as it loads (the web view allows that: YouTubeEmbedModule.swift). */
export function embedUrl(videoId: string, startSec = 0, autoplay = true): string | null {
  if (!isVideoId(videoId)) return null;
  return `https://www.youtube.com/embed/${videoId}?playsinline=1&controls=1&enablejsapi=1&rel=0&fs=1&autoplay=${autoplay ? 1 : 0}&start=${clampStart(startSec)}`;
}
/** The page on YouTube itself (a restricted embed, a player that cannot picture-in-picture): the canonical link, at the same second. */
export function watchUrl(videoId: string, startSec = 0): string | null {
  if (!isVideoId(videoId)) return null;
  const s = clampStart(startSec);
  return `https://www.youtube.com/watch?v=${videoId}${s > 0 ? `&t=${s}s` : ''}`;
}

export type YouTubeLink = { videoId: string; startSec: number; watchUrl: string; embedUrl: string };

function queryOf(q: string | undefined): Map<string, string> {
  const out = new Map<string, string>();
  if (!q) return out;
  for (const pair of q.split('&')) {
    const eq = pair.indexOf('=');
    const k = eq < 0 ? pair : pair.slice(0, eq), v = eq < 0 ? '' : pair.slice(eq + 1);
    if (k !== '' && !out.has(k)) out.set(k, v);
  }
  return out;
}

/**
 * A pasted link as a video, or null. Strict on purpose: the scheme is http or https (or none), the host is one of YouTube's own written exactly, no port, no credentials, the path is one of the
 * video forms (watch?v=, youtu.be/, shorts/, live/, embed/) and the id is exactly 11 of A-Z a-z 0-9 - _. No URL parser: the text is read as written, so no host is rewritten (punycode, case folding
 * of a lookalike, a userinfo) into one that passes. The start comes from t= or start= (or a #t= fragment).
 */
export function parseYouTubeUrl(raw: string): YouTubeLink | null {
  if (typeof raw !== 'string') return null;
  const text = raw.trim();
  if (text === '' || text.length > MAX_LINK) return null;
  let rest = text;
  if (/^[A-Za-z][A-Za-z0-9+.-]*:/.test(rest)) {
    const s = /^https?:\/\//i.exec(rest);
    if (!s) return null;                                                    // javascript:, data:, file:, ftp:, vbscript: and a host with a port and no scheme (youtube.com:443/x)
    rest = rest.slice(s[0].length);
  } else if (rest.startsWith('//')) return null;
  const m = /^([^/?#\s]*)([^?#\s]*)(?:\?([^#\s]*))?(?:#(\S*))?$/.exec(rest);
  if (!m) return null;                                                      // a space anywhere, or text after the link
  const host = m[1].toLowerCase();
  if (!HOSTS.has(host)) return null;                                        // also refuses `user@host`, `host:port` and an empty host
  let path = m[2];
  if (path.endsWith('/')) path = path.slice(0, -1);
  const segs = path === '' ? [] : path.slice(1).split('/');
  if (path !== '' && !path.startsWith('/')) return null;
  const query = queryOf(m[3]);
  let id: string | undefined;
  if (host === 'youtu.be') { if (segs.length === 1) id = segs[0]; }
  else if (segs.length === 1 && segs[0] === 'watch') id = query.get('v');
  else if (segs.length === 2 && (segs[0] === 'shorts' || segs[0] === 'live' || segs[0] === 'embed')) id = segs[1];
  if (!isVideoId(id)) return null;
  const fragment = m[4] !== undefined ? queryOf(m[4].startsWith('t=') || m[4].startsWith('start=') ? m[4] : '') : new Map<string, string>();
  const startSec = parseStart(query.get('t') ?? query.get('start') ?? fragment.get('t') ?? fragment.get('start'));
  return { videoId: id, startSec, watchUrl: watchUrl(id, startSec) as string, embedUrl: embedUrl(id, startSec) as string };
}

// ---- the address of a video page

/** `youtube:video/<id>` and, from a second on, `youtube:video/<id>@<sec>`. Empty when the id is not a video id. */
export function youtubeAddress(videoId: string, startSec = 0): string {
  if (!isVideoId(videoId)) return '';
  const s = clampStart(startSec);
  return `youtube:video/${videoId}${s > 0 ? `@${s}` : ''}`;
}
export function parseYouTubeAddress(address: string): { videoId: string; startSec: number } | null {
  if (typeof address !== 'string') return null;
  const m = /^youtube:video\/([A-Za-z0-9_-]{11})(?:@(\d{1,12}))?$/.exec(address);
  return m ? { videoId: m[1], startSec: m[2] === undefined ? 0 : clampStart(Number(m[2])) } : null;
}

// ---- the address of a list page (a playlist, Liked videos, or a channel's uploads): one flat page of videos, never a fold-out under a row

const LIST_ID = /^[A-Za-z0-9_-]{2,64}$/;
/** `youtube:list/<id>`: the id is a playlist id (Liked videos is `LL`) or a channel's uploads list. Empty when the id is not one. */
export const youtubeListAddress = (id: string): string => (typeof id === 'string' && LIST_ID.test(id) ? `youtube:list/${id}` : '');
export function parseYouTubeListAddress(address: string): string | null {
  if (typeof address !== 'string') return null;
  const m = /^youtube:list\/([A-Za-z0-9_-]{2,64})$/.exec(address);
  return m ? m[1] : null;
}

/** `1:30`, `1:02:03`: a start for a line of text. */
export function startLabel(sec: number): string {
  const s = clampStart(sec);
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
  const two = (n: number): string => String(n).padStart(2, '0');
  return h > 0 ? `${h}:${two(m)}:${two(r)}` : `${m}:${two(r)}`;
}

// ---- the recent videos

export type Recent = { id: string; start: number; at: number };

/** The list with this video first: the same video is one row (the newer start wins), and no more than 50 are kept. */
export function noteRecent(list: Recent[], e: Recent): Recent[] {
  if (!isVideoId(e.id)) return list;
  return [{ id: e.id, start: clampStart(e.start), at: e.at }, ...list.filter((r) => r.id !== e.id)].slice(0, RECENTS_MAX);
}

/** What a stored file holds, entry by entry: a stranger's field is dropped, a bad entry is skipped, the first of a repeated video stays; a damaged file is nothing. */
export function decodeRecents(raw: unknown): Recent[] {
  const items = typeof raw === 'object' && raw !== null && Array.isArray((raw as { items?: unknown }).items) ? (raw as { items: unknown[] }).items : [];
  const out: Recent[] = []; const seen = new Set<string>();
  for (const q of items) {
    if (typeof q !== 'object' || q === null) continue;
    const e = q as { id?: unknown; start?: unknown; at?: unknown };
    if (!isVideoId(e.id) || seen.has(e.id)) continue;
    seen.add(e.id);
    out.push({ id: e.id, start: typeof e.start === 'number' ? clampStart(e.start) : 0, at: typeof e.at === 'number' && Number.isFinite(e.at) ? e.at : 0 });
    if (out.length >= RECENTS_MAX) break;
  }
  return out;
}

// ---- the live YouTube account (Slice 1c): what the server's /api/platform/youtube/* routes answer, read strictly. The server holds the Google grant; nothing here is a credential.

export const YT_BASE = '/api/platform/youtube/';
/** The one place the consent screen may be. The server builds the address; the app opens it only when it is Google's own. */
export const authorizeOk = (u: unknown): u is string => typeof u === 'string' && u.length <= 4096 && /^https:\/\/accounts\.google\.com\/[^\s]*$/.test(u);

/** A completion handle (an opaque word: letters, digits, - _ . / ~) or the return address that carries it as `youtube_connect=`; the second answer is the error code of `youtube_connect_error=`. */
export function readHandle(text: string): { handle: string; error: string } {
  const t = typeof text === 'string' ? text.trim() : '';
  if (t === '' || t.length > 4096 || /\s/.test(t)) return { handle: '', error: '' };
  const q = /[?&#]youtube_connect=([^&#\s]*)/.exec(t), e = /[?&#]youtube_connect_error=([^&#\s]*)/.exec(t);
  if (e) { let c = ''; try { c = decodeURIComponent(e[1]); } catch { /* raw */ } return { handle: '', error: /^[a-z_]{1,32}$/.test(c) ? c : 'failed' }; }
  let h = t;
  if (q) { try { h = decodeURIComponent(q[1]); } catch { return { handle: '', error: '' }; } }
  else if (/^[A-Za-z][A-Za-z0-9+.-]*:|\/\//.test(t) || /[?&=#]/.test(t)) return { handle: '', error: '' };      // an address with no handle in it
  return /^[A-Za-z0-9._~\/-]{1,128}$/.test(h) ? { handle: h, error: '' } : { handle: '', error: '' };
}

/** The sentence for the consent screen's own refusal, named by the return address's code. */
export const connectErrorMessage = (code: string): string =>
  code === 'access_denied' ? 'YouTube was not connected: access was not granted. Nothing was changed.' : 'YouTube could not be connected this time. Try Connect YouTube again.';

export type YtState = '' | 'idle' | 'not_configured' | 'disconnected' | 'connected' | 'revoked' | 'expired' | 'signed_out' | 'session_required' | 'unavailable' | 'error';

export type YtFailure = { state: YtState | 'quota' | 'not_found'; message: string; code: string };

const CODE = /(youtube_[a-z_]{1,40}|not_configured|sign_in_required)/;
/** An error from a signed-in call as the state the page shows. `status` is the HTTP status (0 for none), `text` the HTTPError message (only the server's own short `error` string is in it). */
export function failureOf(status: number, text: string, signedOut = false): YtFailure {
  const code = CODE.exec(text)?.[1] ?? '';
  if (signedOut) return { state: 'signed_out', message: 'Sign in to connect YouTube.', code };
  if (status === 403 && /signed-in session/.test(text)) return { state: 'session_required', message: 'Sign out and sign back in with your passkey to connect YouTube.', code: 'session_required' };
  if (code === 'not_configured' || status === 503) return { state: 'not_configured', message: 'YouTube connection is not set up on this server yet. Pasted links still play, and podcasts never need Google.', code: 'not_configured' };
  if (code === 'youtube_revoked') return { state: 'revoked', message: 'Google ended the YouTube connection (access was removed there). Your saved YouTube data was deleted. Connect YouTube again to continue.', code };
  if (code === 'youtube_expired') return { state: 'expired', message: 'The YouTube connection ended after 30 days without use, and its saved data was deleted. Connect YouTube again to continue.', code };
  if (code === 'youtube_not_connected' || (status === 401 && code === '')) return { state: 'disconnected', message: 'YouTube is not connected.', code: code || 'youtube_not_connected' };
  if (code === 'youtube_quota' || status === 429) return { state: 'quota', message: 'YouTube\'s daily limit was reached, so nothing newer can be shown. Try again later.', code: code || 'youtube_quota' };
  if (code === 'youtube_not_found' || status === 404) return { state: 'not_found', message: 'YouTube does not have that any more.', code };
  if (code === 'youtube_unavailable' || status === 502 || status === 0) return { state: 'unavailable', message: 'YouTube could not be reached just now. Try again in a moment.', code: code || 'youtube_unavailable' };
  return { state: 'error', message: 'YouTube did not answer as expected. Try again in a moment.', code };
}

/** The connect step's refusals, named: the handle's own codes. */
export function handleFailure(f: YtFailure): string {
  switch (f.code) {
    case 'youtube_handle_expired': return 'That connection link has expired. Tap Connect YouTube to start again.';
    case 'youtube_handle_invalid': return 'That connection link is not one this account started. Tap Connect YouTube to start again.';
    case 'youtube_handle_forbidden': return 'That connection link belongs to another sign-in, so it was cancelled. Tap Connect YouTube to start again.';
    case 'youtube_channel_mismatch': return 'The channel changed since you looked at it, so nothing was connected. Tap Connect YouTube to start again.';
    case 'youtube_bad_request': return 'That is not a connection link. Paste the whole address you landed on after Google, or tap Connect YouTube again.';
    default: return f.message;
  }
}

export type YtStatus = { configured: boolean; connected: boolean; channelId: string; channelTitle: string; connectedAt: string; expiresAt: string };
const str = (v: unknown, max = 500): string => (typeof v === 'string' ? v.slice(0, max) : '');
const obj = (v: unknown): Record<string, unknown> | null => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : null);

export function decodeStatus(raw: unknown): YtStatus | null {
  const o = obj(raw);
  if (!o || typeof o.configured !== 'boolean') return null;
  return { configured: o.configured, connected: o.connected === true, channelId: str(o.channel_id, 128), channelTitle: str(o.channel_title, 200), connectedAt: str(o.connected_at, 40), expiresAt: str(o.expires_at, 40) };
}

/** `2026-12-19T10:00:00Z` as `2026-12-19`: a date for a line of text (the phone's clock is never read). */
export const dateOf = (s: string): string => (/^\d{4}-\d{2}-\d{2}/.test(s) ? s.slice(0, 10) : '');

/** 999, 1.5K, 2.3M. */
export function compact(n: unknown): string {
  if (typeof n !== 'number' || !Number.isFinite(n) || n < 0) return '';
  const r = (x: number): string => String(Math.round(x * 10) / 10);
  return n >= 1e9 ? `${r(n / 1e9)}B` : n >= 1e6 ? `${r(n / 1e6)}M` : n >= 1e3 ? `${r(n / 1e3)}K` : String(Math.floor(n));
}

/** One line of a list. A channel or a playlist has `id` (what it opens); a video has `videoId`, its `channel`, its `published` time (the server's own RFC 3339 text) and a `thumb` that is https or nothing. */
export type YtRow = { key: string; id: string; title: string; detail: string; address: string; playable: boolean; videoId: string; channel: string; published: string; thumb: string };
const channelRow = (r: { key: string; id: string; title: string; detail: string }): YtRow => ({ ...r, address: '', playable: false, videoId: '', channel: '', published: '', thumb: '' });
export type YtPage = { rows: YtRow[]; next: string; stale: boolean };
const plural = (n: unknown, one: string, many: string): string => { const c = compact(n); return c === '' ? '' : `${c} ${n === 1 ? one : many}`; };
const join = (...p: string[]): string => p.filter((x) => x !== '').join(' · ');

const PLAYLIST_ID = /^[A-Za-z0-9_-]{2,64}$/;
const pageOf = (o: Record<string, unknown>, rows: YtRow[]): YtPage => ({ rows, next: typeof o.next_page_token === 'string' && /^[A-Za-z0-9_\-=%.]{1,512}$/.test(o.next_page_token) ? o.next_page_token : '', stale: o.stale === true });
const items = (o: Record<string, unknown>): Record<string, unknown>[] => (Array.isArray(o.items) ? o.items.map(obj).filter((x): x is Record<string, unknown> => x !== null) : []);

export function decodeSubscriptions(raw: unknown): YtPage | null {
  const o = obj(raw); if (!o || !Array.isArray(o.items)) return null;
  const rows = items(o).flatMap((s): YtRow[] => {
    const key = str(s.subscription_id, 128) || str(s.channel_id, 128), title = str(s.title, 200);
    if (key === '' || title === '') return [];
    const up = str(s.uploads_playlist_id, 64);
    return [channelRow({ key, id: PLAYLIST_ID.test(up) ? up : '', title, detail: join(plural(s.subscriber_count, 'subscriber', 'subscribers'), plural(s.video_count, 'video', 'videos')) })];
  });
  return pageOf(o, rows);
}

export function decodePlaylists(raw: unknown): YtPage | null {
  const o = obj(raw); if (!o || !Array.isArray(o.items)) return null;
  const rows = items(o).flatMap((p): YtRow[] => {
    const id = str(p.playlist_id, 64), title = str(p.title, 200);
    if (!PLAYLIST_ID.test(id) || title === '') return [];
    const priv = str(p.privacy_status, 20);
    return [channelRow({ key: id, id, title, detail: join(plural(p.item_count, 'video', 'videos'), priv === 'private' ? 'Private' : priv === 'unlisted' ? 'Unlisted' : '') })];
  });
  return pageOf(o, rows);
}

/** A playlist's videos. Keyed by the playlist item (a video can be in a list twice); an unavailable entry stays a row, said plainly, and opens nothing. A tap opens `youtube:video/<id>`. */
export function decodePlaylistItems(raw: unknown): YtPage | null {
  const o = obj(raw); if (!o || !Array.isArray(o.items)) return null;
  const rows = items(o).flatMap((v): YtRow[] => {
    const key = str(v.playlist_item_id, 128); if (key === '') return [];
    const vid = typeof v.video_id === 'string' ? v.video_id : '';
    const ok = v.available !== false && isVideoId(vid);
    const title = str(v.title, 200);
    const channel = ok ? str(v.channel_title, 120) : '';
    return [{ key, id: ok ? vid : '', title: ok ? (title || 'Untitled video') : 'Unavailable video', detail: ok ? channel : 'Private, deleted or hidden by its owner', address: ok ? youtubeAddress(vid) : '', playable: ok,
      videoId: ok ? vid : '', channel, published: ok ? stamp(v.published_at) : '', thumb: ok ? safeThumb(v.thumbnail) : '' }];
  });
  return pageOf(o, rows);
}

// ---- Slice 2: the latest and search answers (GET latest, GET search), read strictly

/** A picture address: https, a plain host, a path, no whitespace or quote, short. Anything else is no picture (the row has a blank tile). */
export function safeThumb(u: unknown): string {
  return typeof u === 'string' && u.length <= 512 && /^https:\/\/[A-Za-z0-9.-]+\/[^\s"'<>\\]*$/.test(u) ? u : '';
}
/** The server's time text, kept only when it looks like one. */
const stamp = (v: unknown): string => { const t = str(v, 40); return /^\d{4}-\d{2}-\d{2}(?:T[\d:.+\-Z]*)?$/.test(t) ? t : ''; };

/** A video the latest or the search answers: keyed by its id (one row per video), opening `youtube:video/<id>`. `live_broadcast_content` (search) puts Live / Upcoming before the channel. */
function videoRows(o: Record<string, unknown>): YtRow[] {
  const seen = new Set<string>();
  return items(o).flatMap((v): YtRow[] => {
    const id = typeof v.video_id === 'string' ? v.video_id : '', title = str(v.title, 200);
    if (!isVideoId(id) || title === '' || seen.has(id)) return [];
    seen.add(id);
    const channel = str(v.channel_title, 120), published = stamp(v.published_at), live = str(v.live_broadcast_content, 12);
    const state = live === 'live' ? 'Live' : live === 'upcoming' ? 'Upcoming' : '';
    return [{ key: id, id: '', title, detail: join(state, channel, dateOf(published)), address: youtubeAddress(id), playable: true, videoId: id, channel, published, thumb: safeThumb(v.thumbnail) }];
  });
}
/** What GET latest answers: the newest uploads of the channels subscribed to. */
export function decodeLatest(raw: unknown): YtPage | null {
  const o = obj(raw); if (!o || !Array.isArray(o.items)) return null;
  return pageOf(o, videoRows(o));
}
/** What GET search answers: a page of videos for the submitted query. */
export function decodeSearch(raw: unknown): YtPage | null {
  const o = obj(raw); if (!o || !Array.isArray(o.items)) return null;
  return pageOf(o, videoRows(o));
}

/** The Latest tab's filter words. */
export const SHOWS_LATEST_FILTERS: { key: string; label: string }[] = [{ key: 'all', label: 'All' }, { key: 'podcasts', label: 'Podcasts' }, { key: 'youtube', label: 'YouTube' }];

// ---- recommendations: a ranking over rows already held, never a call

const STOP = new Set(['the', 'and', 'for', 'with', 'that', 'this', 'from', 'are', 'was', 'you', 'your', 'how', 'why', 'what', 'new', 'about']);
const wordsOf = (s: string): string[] => s.toLowerCase().replace(/[^\p{L}\p{N}\s]+/gu, ' ').split(/\s+/).filter((w) => w.length >= 3 && !STOP.has(w));
/**
 * The latest videos ranked for the listener: a video that shares words (in its title or its channel) with what is in the queue and on air ranks higher, then the newer one, then the one that came first.
 * Only playable rows, one per video, at most `limit`. Pure: the rows and the topics in, the rows out. Nothing is asked of YouTube.
 */
export function recommend(rows: readonly YtRow[], topics: readonly string[], limit = 8): YtRow[] {
  const want = new Set(topics.flatMap((t) => (typeof t === 'string' ? wordsOf(t) : [])));
  const seen = new Set<string>();
  const scored = rows.flatMap((r, i) => {
    if (!r.playable || r.videoId === '' || seen.has(r.videoId)) return [];
    seen.add(r.videoId);
    const have = new Set(wordsOf(`${r.title} ${r.channel}`));
    let score = 0;
    for (const w of want) if (have.has(w)) score++;
    const t = Date.parse(r.published);
    return [{ r, score, t: Number.isFinite(t) ? t : 0, i }];
  });
  scored.sort((a, b) => b.score - a.score || b.t - a.t || a.i - b.i);
  return scored.slice(0, Math.max(0, limit)).map((x) => x.r);
}
